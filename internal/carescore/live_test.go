//go:build carescore_live

// A read-only dry run on real data, for the owner to see real scores before
// the feature goes live. It reads the CRM (GOCLAW_ANTCRM_BASE_URL/API_KEY as
// CARESCORE_AS) and the rotation and hand-out log exported from the system
// config store into CARESCORE_DIR/leads.groups and leads.log. It writes
// nothing anywhere and sends nothing.
//
//	go test -c -tags carescore_live -o carescore-live ./internal/carescore/
//	CARESCORE_DIR=… CARESCORE_AS=HS0001 ./carescore-live -test.run Live -test.v
package carescore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
)

type fileKV struct{ dir string }

func (k fileKV) Get(_ context.Context, key string) (string, error) {
	b, err := os.ReadFile(filepath.Join(k.dir, key))
	if os.IsNotExist(err) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func (fileKV) Set(context.Context, string, string) error { return nil } // read-only

func TestLiveDryRun(t *testing.T) {
	ctx := context.Background()
	crm := antcrm.NewClient(os.Getenv("GOCLAW_ANTCRM_BASE_URL"), os.Getenv("GOCLAW_ANTCRM_API_KEY"))
	st := leads.NewStore(fileKV{os.Getenv("CARESCORE_DIR")})
	zone := antcrm.Zone
	hours := leads.Hours{Start: 7*60 + 30, End: 23*60 + 30}

	s := New(crm, &memKV{m: map[string]string{}}, os.Getenv("CARESCORE_AS"), zone)
	s.Clock = func(t time.Time, d time.Duration) time.Time { return hours.Add(t, d, zone) }
	s.Sales = func(ctx context.Context) ([]Sale, error) {
		groups, err := st.Groups(ctx)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		var out []Sale
		for _, g := range groups {
			for _, m := range g.Members {
				if !seen[m.UserID] {
					seen[m.UserID] = true
					out = append(out, Sale{UserID: m.UserID, Name: m.Name, Paused: m.Paused, PausedOn: m.PausedOn})
				}
			}
		}
		return out, nil
	}
	s.Handouts = func(ctx context.Context) ([]Handout, error) {
		list, err := st.Assignments(ctx)
		if err != nil {
			return nil, err
		}
		var out []Handout
		for _, a := range list {
			out = append(out, Handout{CustomerID: a.CustomerID, SaleUserID: a.SaleUserID, At: a.At, Rotated: a.Rotated})
		}
		return out, nil
	}

	now := time.Now()
	today := s.dayStart(now)
	var days []time.Time
	for i := 7; i >= 0; i-- {
		days = append(days, today.AddDate(0, 0, -i))
	}
	out, err := s.scoreDays(ctx, days, true)
	if err != nil {
		t.Fatal(err)
	}
	pt := func(m Metric) string {
		if !m.Has() {
			return "  -  "
		}
		return fmt.Sprintf("%3.0f/%d", m.Score, m.N)
	}
	for _, d := range out {
		fmt.Printf("\n== %s (final=%v)\n", d.Date, d.Final)
		for _, r := range d.Results {
			score := "  -"
			if r.Scored {
				score = fmt.Sprintf("%3.0f", r.Score)
			}
			if r.Off {
				score = "off"
			}
			fmt.Printf("%-24s %s | speed %s | rhythm %s | notes %s | stages %s | progress %s | held %d overdue %d stuck %d\n",
				r.Name, score, pt(r.Speed), pt(r.Rhythm), pt(r.Notes), pt(r.Stages), pt(r.Progress), r.Customers, len(r.Overdue), len(r.Stuck))
		}
	}
	if err := s.save(ctx, out); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range out[len(out)-1].Results {
		ids = append(ids, r.UserID)
	}
	sec, err := s.EveningSection(ctx, ids)
	fmt.Printf("\n== 20:00 section\n%s\n(err=%v)\n", sec, err)
	week, err := s.WeeklyReport(ctx)
	fmt.Printf("\n== weekly table\n%s\n(err=%v)\n", week, err)
	last := out[len(out)-1]
	fmt.Println("\n== overdue today (customer numbers)")
	for _, r := range last.Results {
		var nos []string
		for _, c := range r.Overdue {
			nos = append(nos, fmt.Sprintf("#%d %s", c.No, c.Stage))
		}
		fmt.Printf("%-24s %s\n", r.Name, strings.Join(nos, ", "))
	}
}
