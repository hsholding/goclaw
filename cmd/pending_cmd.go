package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/spf13/cobra"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// goclaw pending — what is waiting for the owner's decision on one agent: the
// review queue the agent fills when someone who may not change its knowledge
// or lessons proposes something, pending improvement suggestions, failing
// cron jobs, errors and stuck runs, pairing requests and a filling disk.
//
// It only reads. On a quiet day it prints NO_REPLY, so a daily command cron
// running it sends nothing; --always prints a short "nothing waiting" line
// instead, for when the owner asks.

const (
	pendingMaxItems     = 5
	pendingMaxItemRunes = 110
	pendingStuckAfter   = time.Hour
	pendingErrorWindow  = 24 * time.Hour
	pendingDiskWarnPct  = 85
)

type pendingCount struct {
	N    int
	Text string
}

type pendingDigest struct {
	Queue      []string // headings of review-queue entries still waiting
	Evolution  []string
	SkillIdeas []string
	CronErrors []string // "name: error"
	ErrorRuns  int
	Errors     []pendingCount // most frequent error texts
	StuckRuns  int
	Pairing    int
	DiskPct    int // 0 when unknown or below the warning level
	DiskFree   string
}

func (d pendingDigest) empty() bool {
	return len(d.Queue) == 0 && len(d.Evolution) == 0 && len(d.SkillIdeas) == 0 &&
		len(d.CronErrors) == 0 && d.ErrorRuns == 0 && d.StuckRuns == 0 && d.Pairing == 0 && d.DiskPct == 0
}

func pendingCmd() *cobra.Command {
	var agentKey, locale, tz, diskPath string
	var always bool
	cmd := &cobra.Command{
		Use:   "pending",
		Short: "List what waits for the owner's decision on an agent (review queue, suggestions, failing jobs, errors)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if agentKey == "" {
				return errors.New("--agent is required")
			}
			loc, err := time.LoadLocation(tz)
			if err != nil {
				return fmt.Errorf("--tz: %w", err)
			}
			cfg, err := config.Load(resolveConfigPath())
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			if cfg.Database.PostgresDSN == "" {
				return errors.New("no database configured (set GOCLAW_POSTGRES_DSN)")
			}
			if diskPath == "" {
				diskPath = config.ExpandHome(cfg.Agents.Defaults.Workspace)
			}
			db, err := sql.Open("pgx", cfg.Database.PostgresDSN)
			if err != nil {
				return err
			}
			defer db.Close()

			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			now := time.Now()
			d, err := collectPendingDigest(ctx, db, agentKey, now)
			if err != nil {
				return err
			}
			if pct, free, ok := diskUsage(diskPath); ok && pct >= pendingDiskWarnPct {
				d.DiskPct, d.DiskFree = pct, free
			}
			switch {
			case !d.empty():
				fmt.Println(formatPendingDigest(d, locale, now.In(loc)))
			case always:
				fmt.Println(i18n.T(locale, i18n.MsgPendingNothing))
			default:
				fmt.Println("NO_REPLY")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&agentKey, "agent", "", "agent key (required)")
	cmd.Flags().StringVar(&locale, "locale", "en", "message language (en, vi, zh)")
	cmd.Flags().StringVar(&tz, "tz", "Local", "time zone for the heading, e.g. Asia/Ho_Chi_Minh")
	cmd.Flags().StringVar(&diskPath, "disk-path", "", "path whose disk is checked (default: the agents workspace)")
	cmd.Flags().BoolVar(&always, "always", false, "print a line even when nothing is waiting (instead of NO_REPLY)")
	return cmd
}

func collectPendingDigest(ctx context.Context, db *sql.DB, agentKey string, now time.Time) (pendingDigest, error) {
	var d pendingDigest
	var agentID, tenantID string
	rows, err := db.QueryContext(ctx, `SELECT id, tenant_id FROM agents WHERE agent_key = $1 AND deleted_at IS NULL`, agentKey)
	if err != nil {
		return d, err
	}
	n := 0
	for rows.Next() {
		n++
		if err := rows.Scan(&agentID, &tenantID); err != nil {
			rows.Close()
			return d, err
		}
	}
	rows.Close()
	switch n {
	case 0:
		return d, fmt.Errorf("agent %q not found", agentKey)
	case 1:
	default:
		return d, fmt.Errorf("agent key %q exists in %d tenants", agentKey, n)
	}

	docs, err := queryStrings(ctx, db, `SELECT content FROM memory_documents WHERE agent_id = $1 AND path = $2`, agentID, tools.MemoryReviewQueuePath)
	if err != nil {
		return d, fmt.Errorf("review queue: %w", err)
	}
	for _, doc := range docs {
		d.Queue = append(d.Queue, parseReviewQueue(doc)...)
	}

	if d.Evolution, err = queryStrings(ctx, db,
		`SELECT suggestion FROM agent_evolution_suggestions WHERE agent_id = $1 AND status = 'pending' ORDER BY created_at DESC`, agentID); err != nil {
		return d, fmt.Errorf("evolution suggestions: %w", err)
	}
	if d.SkillIdeas, err = queryStrings(ctx, db,
		`SELECT skill_slug || ': ' || COALESCE(reason, '') FROM skill_improvement_suggestions
		  WHERE status = 'pending' AND skill_id IN (SELECT skill_id FROM skill_agent_grants WHERE agent_id = $1)
		  ORDER BY created_at DESC`, agentID); err != nil {
		return d, fmt.Errorf("skill suggestions: %w", err)
	}
	if d.CronErrors, err = queryStrings(ctx, db,
		`SELECT name || ': ' || COALESCE(last_error, '') FROM cron_jobs
		  WHERE agent_id = $1 AND enabled AND last_status = 'error' ORDER BY name`, agentID); err != nil {
		return d, fmt.Errorf("cron jobs: %w", err)
	}

	// Runs cut by a restart were already marked "recovered: …"; they are not
	// news for the owner. created_at (set with start_time) is the indexed
	// column (idx_traces_agent_time).
	errRows, err := db.QueryContext(ctx,
		`SELECT COALESCE(error, ''), count(*) FROM traces
		  WHERE agent_id = $1 AND status = 'error' AND created_at >= $2 AND COALESCE(error, '') NOT LIKE 'recovered:%'
		  GROUP BY 1 ORDER BY 2 DESC`, agentID, now.Add(-pendingErrorWindow))
	if err != nil {
		return d, fmt.Errorf("errors: %w", err)
	}
	for errRows.Next() {
		var c pendingCount
		if err := errRows.Scan(&c.Text, &c.N); err != nil {
			errRows.Close()
			return d, err
		}
		d.ErrorRuns += c.N
		d.Errors = append(d.Errors, c)
	}
	errRows.Close()

	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM traces WHERE agent_id = $1 AND status = 'running' AND created_at < $2`,
		agentID, now.Add(-pendingStuckAfter)).Scan(&d.StuckRuns); err != nil {
		return d, fmt.Errorf("stuck runs: %w", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM pairing_requests WHERE tenant_id = $1 AND expires_at > $2`,
		tenantID, now).Scan(&d.Pairing); err != nil {
		return d, fmt.Errorf("pairing requests: %w", err)
	}
	return d, nil
}

func queryStrings(ctx context.Context, db *sql.DB, q string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

var reviewStatusLine = regexp.MustCompile(`(?i)^\s*[-*]?\s*(?:\*\*)?(?:trạng thái|status)(?:\*\*)?\s*:\s*(.*)$`)

// parseReviewQueue returns the headings of the entries still waiting. An entry
// starts at a "## " heading; it waits while its status line says "chờ" or
// "pending", or when it has no status line yet.
func parseReviewQueue(doc string) []string {
	var out []string
	heading, status := "", ""
	flush := func() {
		if heading == "" {
			return
		}
		s := strings.ToLower(status)
		if s == "" || strings.Contains(s, "chờ") || strings.Contains(s, "pending") {
			out = append(out, heading)
		}
	}
	for line := range strings.SplitSeq(doc, "\n") {
		if h, ok := strings.CutPrefix(strings.TrimSpace(line), "## "); ok {
			flush()
			heading, status = strings.TrimSpace(h), ""
			continue
		}
		if m := reviewStatusLine.FindStringSubmatch(line); m != nil && heading != "" {
			status = strings.TrimSpace(m[1])
		}
	}
	flush()
	return out
}

func formatPendingDigest(d pendingDigest, locale string, now time.Time) string {
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgPendingTitle, now.Format("02/01 15:04")))
	section := func(title string, items []string) {
		b.WriteString("\n\n")
		b.WriteString(title)
		for i, it := range items {
			if i == pendingMaxItems {
				b.WriteString("\n" + i18n.T(locale, i18n.MsgPendingMore, len(items)-pendingMaxItems))
				break
			}
			b.WriteString("\n• " + shortLine(it))
		}
	}
	if len(d.Queue) > 0 {
		section(i18n.T(locale, i18n.MsgPendingQueue, len(d.Queue)), d.Queue)
	}
	if len(d.Evolution) > 0 {
		section(i18n.T(locale, i18n.MsgPendingEvolution, len(d.Evolution)), d.Evolution)
	}
	if len(d.SkillIdeas) > 0 {
		section(i18n.T(locale, i18n.MsgPendingSkillIdeas, len(d.SkillIdeas)), d.SkillIdeas)
	}
	if len(d.CronErrors) > 0 {
		section(i18n.T(locale, i18n.MsgPendingCronErrors, len(d.CronErrors)), d.CronErrors)
	}
	if d.ErrorRuns > 0 {
		var items []string
		for _, c := range d.Errors {
			items = append(items, fmt.Sprintf("%d× %s", c.N, c.Text))
		}
		section(i18n.T(locale, i18n.MsgPendingErrors, d.ErrorRuns), items)
	}
	if d.StuckRuns > 0 {
		section(i18n.T(locale, i18n.MsgPendingStuck, d.StuckRuns), nil)
	}
	if d.Pairing > 0 {
		section(i18n.T(locale, i18n.MsgPendingPairing, d.Pairing), nil)
	}
	if d.DiskPct > 0 {
		section(i18n.T(locale, i18n.MsgPendingDisk, d.DiskPct, d.DiskFree), nil)
	}
	b.WriteString("\n\n" + i18n.T(locale, i18n.MsgPendingFooter))
	return b.String()
}

// shortLine keeps one line of at most pendingMaxItemRunes runes.
func shortLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "(?)"
	}
	if utf8.RuneCountInString(s) <= pendingMaxItemRunes {
		return s
	}
	r := []rune(s)
	return string(r[:pendingMaxItemRunes-1]) + "…"
}

// humanBytes renders a byte count as "12.3 GB".
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
