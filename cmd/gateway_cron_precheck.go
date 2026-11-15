package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const (
	cronPrecheckMaxFileBytes = 2 << 20
	cronPrecheckTimeLayout   = "2006-01-02 15:04"
)

// cronPrecheckNothingToDo reports whether the job's precheck positively found
// no work, so the agent turn can be skipped. It returns false (run the job)
// when there is no precheck, when work is due, and on every error — the
// returned error is only for logging.
func cronPrecheckNothingToDo(job *store.CronJob, now time.Time) (bool, error) {
	pc := job.Payload.Precheck
	if pc == nil {
		return false, nil
	}
	if pc.Kind != store.CronPrecheckDueRows {
		return false, fmt.Errorf("unknown precheck kind %q", pc.Kind)
	}
	loc := time.Local
	if tz := job.Schedule.TZ; tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			return false, fmt.Errorf("timezone %q: %w", tz, err)
		}
		loc = l
	}
	due, err := markdownTableHasDueRow(pc.Path, pc.Heading, pc.Column, now.In(loc), loc)
	if err != nil {
		return false, err
	}
	return !due, nil
}

// markdownTableHasDueRow scans the first table under the given heading and
// reports whether any row's time cell is at or before now. A time cell that
// does not parse counts as due, so a malformed row still reaches the agent.
func markdownTableHasDueRow(path, heading, column string, now time.Time, loc *time.Location) (bool, error) {
	if !filepath.IsAbs(path) || heading == "" || column == "" {
		return false, errors.New("precheck needs an absolute path, a heading and a column")
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > cronPrecheckMaxFileBytes {
		return false, fmt.Errorf("%s is not a regular file under %d bytes", path, cronPrecheckMaxFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}

	inSection, col, sawHeader := false, -1, false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "#") {
			if inSection {
				break // next section: the table, if any, is over
			}
			inSection = strings.TrimSpace(strings.TrimLeft(line, "#")) == heading
			continue
		}
		if !inSection {
			continue
		}
		if !strings.HasPrefix(line, "|") {
			if sawHeader && col >= 0 && line == "" {
				continue // blank lines after the table
			}
			if sawHeader {
				break // prose after the table ends it
			}
			continue // prose between the heading and the table
		}
		cells := splitMarkdownRow(line)
		if !sawHeader {
			sawHeader = true
			for i, c := range cells {
				if c == column {
					col = i
				}
			}
			if col < 0 {
				return false, fmt.Errorf("column %q not found under heading %q", column, heading)
			}
			continue
		}
		if isMarkdownSeparatorRow(cells) {
			continue
		}
		if col >= len(cells) {
			return true, nil // short row: let the agent look at it
		}
		at, err := time.ParseInLocation(cronPrecheckTimeLayout, cells[col], loc)
		if err != nil || !at.After(now) {
			return true, nil
		}
	}
	if !sawHeader {
		return false, fmt.Errorf("no table under heading %q", heading)
	}
	return false, nil
}

func splitMarkdownRow(line string) []string {
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isMarkdownSeparatorRow(cells []string) bool {
	for _, c := range cells {
		if strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return len(cells) > 0
}
