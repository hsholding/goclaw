package cmd

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/carescore"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// Settings for the customer-care score ("điểm chăm khách"), chosen by the
// owner on 2026-11-26. It scores the salespeople in the marketing-number
// rotations, so it needs sharing out numbers (GOCLAW_LEADS) to be on.
const (
	// CareScoreEnv turns scoring on.
	CareScoreEnv = "GOCLAW_CARESCORE"
	// CareScoreAsEnv is the HS code the CRM is read as. It must be somebody
	// who sees every customer (the owner): a narrower view would make the
	// customers it cannot see look neglected.
	CareScoreAsEnv = "GOCLAW_CARESCORE_AS"
	// CareScoreReportToEnv lists the HS codes that get the Monday table.
	CareScoreReportToEnv = "GOCLAW_CARESCORE_REPORT_TO"
)

var careScorer atomic.Pointer[carescore.Scorer]

func codeList(raw string) []string {
	var out []string
	for c := range strings.SplitSeq(raw, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// newCareScoreTool builds the scorer on top of the marketing-number
// watcher and returns its tool, or nil when scoring is off.
func newCareScoreTool(configs store.SystemConfigStore, crm *antcrm.Client) *tools.CareScoreTool {
	if !envIsTrue(CareScoreEnv) || configs == nil || crm == nil {
		return nil
	}
	w := leadsWatcher.Load()
	if w == nil {
		slog.Warn("carescore: needs sharing out numbers (GOCLAW_LEADS) on; scoring is off")
		return nil
	}
	actAs := strings.TrimSpace(os.Getenv(CareScoreAsEnv))
	if actAs == "" {
		slog.Warn("carescore: " + CareScoreAsEnv + " (an HS code that sees every customer) is not set; scoring is off")
		return nil
	}
	s := carescore.New(crm, leadsKV{configs}, actAs, antcrm.Zone)
	hours := w.Hours
	s.Clock = func(t time.Time, d time.Duration) time.Time { return hours.Add(t, d, antcrm.Zone) }
	s.Sales = func(ctx context.Context) ([]carescore.Sale, error) { return careSales(ctx, w.Store, crm) }
	s.Handouts = func(ctx context.Context) ([]carescore.Handout, error) {
		list, err := w.Store.Assignments(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]carescore.Handout, 0, len(list))
		for _, a := range list {
			out = append(out, carescore.Handout{CustomerID: a.CustomerID, SaleUserID: a.SaleUserID, At: a.At, Rotated: a.Rotated})
		}
		return out, nil
	}
	s.SendPerson = func(ctx context.Context, code, text string) error {
		if w.SendPerson == nil {
			return errLeadsNotUp
		}
		return w.SendPerson(ctx, code, text)
	}
	s.ReportTo = codeList(os.Getenv(CareScoreReportToEnv))
	w.CareSection = func(ctx context.Context, g leads.Group) (string, error) {
		ids := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			ids = append(ids, m.UserID)
		}
		return s.EveningSection(ctx, ids)
	}
	careScorer.Store(s)
	slog.Info("carescore: customer-care scoring is on (trial)", "read_as", actAs,
		"weekly_to", strings.Join(s.ReportTo, ","))
	return tools.NewCareScoreTool(tools.CareScoreDeps{Scorer: s, Leaders: codeList(os.Getenv(LeadsLeadersEnv))})
}

// careSales lists the salespeople to score: everybody in a rotation, once,
// with the HS code the CRM has linked to them. Somebody in several groups is
// off only on a day every one of their groups has them off.
func careSales(ctx context.Context, st *leads.Store, crm *antcrm.Client) ([]carescore.Sale, error) {
	groups, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	codes := map[string]string{}
	if staff, err := crm.Staff(ctx); err == nil {
		for _, m := range staff {
			if m.PersonCode != "" {
				codes[m.UserID] = m.PersonCode
			}
		}
	} else {
		slog.Warn("carescore: staff list unreadable; scores will lack HS codes", "error", err)
	}
	// A person in several groups is off on a day only when every one of
	// their groups has them off that day.
	type membership struct {
		paused bool
		on     string
	}
	names := map[string]string{}
	of := map[string][]membership{}
	var order []string
	for _, g := range groups {
		for _, m := range g.Members {
			if _, ok := of[m.UserID]; !ok {
				order = append(order, m.UserID)
				names[m.UserID] = m.Name
			}
			of[m.UserID] = append(of[m.UserID], membership{paused: m.Paused, on: m.PausedOn})
		}
	}
	out := make([]carescore.Sale, 0, len(order))
	for _, id := range order {
		ms := of[id]
		sale := carescore.Sale{UserID: id, Name: names[id], Code: codes[id], Paused: true}
		for _, m := range ms {
			sale.Paused = sale.Paused && m.paused
		}
		for _, m := range ms {
			if m.on == "" || sale.Paused {
				continue
			}
			all := true
			for _, o := range ms {
				if !o.paused && o.on != m.on {
					all = false
					break
				}
			}
			if all {
				sale.PausedOn = m.on
				break
			}
		}
		out = append(out, sale)
	}
	return out, nil
}

// startCareScore gives the scorer the "already sent" ledger and starts it.
// Called once the marketing-number watcher is running.
func startCareScore(ctx context.Context, w *leads.Watcher) {
	s := careScorer.Load()
	if s == nil || w == nil {
		return
	}
	s.Claim = w.Claim
	s.Release = w.Release
	go s.Run(ctx)
	slog.Info("carescore: scheduler started")
}
