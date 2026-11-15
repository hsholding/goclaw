package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// stubAgentStore embeds the interface so any method this test does not set
// panics rather than quietly returning a zero value.
type stubAgentStore struct {
	store.AgentStore
	ag *store.AgentData
}

func (s *stubAgentStore) GetByID(context.Context, uuid.UUID) (*store.AgentData, error) {
	return s.ag, nil
}

func (s *stubAgentStore) GetByKey(context.Context, string) (*store.AgentData, error) {
	return s.ag, nil
}

// A chat command's context carries only the tenant. The staff task container
// is resolved per agent, so /viec without an agent in context cannot find the
// list at all — and reported the feature as switched off, sending the owner to
// check configuration that was already correct.
func TestTheWorkCommandCarriesTheAnsweringAgent(t *testing.T) {
	agentID := store.GenNewID()
	deps := &ConsumerDeps{AgentStore: &stubAgentStore{
		ag: &store.AgentData{BaseModel: store.BaseModel{ID: agentID}, AgentKey: "khoi-tam"},
	}}

	ctx := commandAgentContext(store.WithTenantID(context.Background(), store.MasterTenantID), deps, "khoi-tam")
	if got := store.AgentIDFromContext(ctx); got != agentID {
		t.Errorf("agent in context = %v, want %v", got, agentID)
	}
}

func TestTheWorkCommandContextSurvivesAnUnknownAgent(t *testing.T) {
	// A lookup that finds nothing must leave the context alone rather than
	// writing a nil UUID over it.
	deps := &ConsumerDeps{AgentStore: &stubAgentStore{ag: nil}}
	base := store.WithTenantID(context.Background(), store.MasterTenantID)

	ctx := commandAgentContext(base, deps, "nobody")
	if got := store.AgentIDFromContext(ctx); got != uuid.Nil {
		t.Errorf("agent in context = %v, want none", got)
	}
	if store.TenantIDFromContext(ctx) != store.MasterTenantID {
		t.Error("the tenant was lost")
	}
}

// Telling somebody to run the command they just ran is noise, so the footer
// offers the other two lists and never the current one.
func TestTheHintNeverSuggestsTheCommandJustRun(t *testing.T) {
	cases := map[workView]string{
		workViewMine:    "/viec —",
		workViewGiven:   "/viecgiao",
		workViewOverdue: "/viectre",
	}
	for current, selfRef := range cases {
		hint := workCommandHint("vi", current)
		if hint == "" {
			t.Errorf("view %d produced no footer at all", current)
			continue
		}
		if strings.Contains(hint, selfRef) {
			t.Errorf("view %d suggests itself: %q", current, hint)
		}
		// The other two must both be offered.
		for other, ref := range cases {
			if other == current {
				continue
			}
			if !strings.Contains(hint, ref) {
				t.Errorf("view %d does not offer %q: %q", current, ref, hint)
			}
		}
	}
}

func TestTheWordAfterViecPicksTheList(t *testing.T) {
	cases := map[string]workView{
		"":          workViewMine,
		"  ":        workViewMine,
		"giao":      workViewGiven,
		"GIAO":      workViewGiven,
		"given":     workViewGiven,
		"tre":       workViewOverdue,
		"Tre":       workViewOverdue,
		"overdue":   workViewOverdue,
		"linh tinh": workViewMine, // unknown falls back to the person's own list
	}
	for in, want := range cases {
		if got := workViewOf("viec", in); got != want {
			t.Errorf("workViewOf(%q) = %d, want %d", in, got, want)
		}
	}
}

// A bar that disagrees with the number printed beside it is worse than no bar:
// the reader trusts the picture over the digits.
func TestTheProgressBarNeverContradictsTheNumber(t *testing.T) {
	if got := progressBar(0); got != "" {
		t.Errorf("progressBar(0) = %q, want nothing drawn", got)
	}
	for _, pct := range []int{-5, -1} {
		if got := progressBar(pct); got != "" {
			t.Errorf("progressBar(%d) = %q, want nothing drawn", pct, got)
		}
	}
	// Started work always shows at least one filled cell.
	for _, pct := range []int{1, 2, 4, 5} {
		bar := progressBar(pct)
		if strings.Count(bar, "▬") < 1 {
			t.Errorf("progressBar(%d) = %q, want at least one filled cell", pct, bar)
		}
	}
	// Unfinished work never shows a full bar.
	for _, pct := range []int{96, 97, 99} {
		bar := progressBar(pct)
		if strings.Count(bar, "▭") < 1 {
			t.Errorf("progressBar(%d) = %q, want it to still look unfinished", pct, bar)
		}
	}
	if bar := progressBar(100); strings.Count(bar, "▬") != progressCells {
		t.Errorf("progressBar(100) = %q, want a full bar", bar)
	}
	// Every bar is the same width, or the list will not line up.
	for pct := 1; pct <= 100; pct++ {
		bar := progressBar(pct)
		if n := strings.Count(bar, "▬") + strings.Count(bar, "▭"); n != progressCells {
			t.Fatalf("progressBar(%d) is %d cells wide, want %d", pct, n, progressCells)
		}
	}
}

// Only a status worth interrupting for gets a word and a colour. Ordinary
// progress says nothing here, because the bar beside it already does.
func TestOnlyExceptionalStatusesAreCalledOut(t *testing.T) {
	for _, status := range []string{store.TeamTaskStatusBlocked, store.TeamTaskStatusFailed} {
		if got := workStatusLabel("vi", status); !strings.Contains(got, "{red}") {
			t.Errorf("status %q = %q, want it flagged red", status, got)
		}
	}
	if got := workStatusLabel("vi", store.TeamTaskStatusInReview); !strings.Contains(got, "{orange}") {
		t.Errorf("in_review = %q, want orange", got)
	}
	for _, status := range []string{
		store.TeamTaskStatusPending,
		store.TeamTaskStatusInProgress,
		store.TeamTaskStatusCompleted,
	} {
		if got := workStatusLabel("vi", status); got != "" {
			t.Errorf("status %q = %q, want no call-out", status, got)
		}
	}
}
