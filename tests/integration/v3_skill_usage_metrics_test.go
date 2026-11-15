//go:build integration

package integration

import (
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
)

// RecordUsage used to bind agent_id as NULLIF($6, $16); Postgres types that as
// text and agent_id is UUID, so every insert failed and the table stayed empty.
func TestSkillUsageMetrics_RecordUsageWithAndWithoutAgent(t *testing.T) {
	db := testDB(t)
	tenantID, agentID := seedTenantAgent(t, db)
	ctx := tenantCtx(tenantID)
	skillID := seedSkill(t, newSkillStore(t), ctx, "usage-"+tenantID.String()[:8], "Usage Metrics")
	evo := pg.NewPGSkillEvolutionStore(db)

	withAgent := store.SkillUsageMetric{
		SkillID:          skillID,
		AgentID:          agentID,
		UserID:           "HS0001",
		SessionKey:       "agent:test:session",
		TraceID:          "run-1",
		InvocationID:     "call-1",
		InvocationSource: "use_skill",
		Status:           store.SkillUsageStatusSucceeded,
		DurationMs:       12,
	}
	if err := evo.RecordUsage(ctx, withAgent); err != nil {
		t.Fatalf("RecordUsage with agent: %v", err)
	}

	noAgent := store.SkillUsageMetric{
		SkillID:          skillID,
		InvocationSource: "slash",
		Status:           store.SkillUsageStatusFailed,
		FailureReason:    "boom",
	}
	if err := evo.RecordUsage(ctx, noAgent); err != nil {
		t.Fatalf("RecordUsage without agent: %v", err)
	}

	rows, err := evo.ListUsage(ctx, skillID, 10)
	if err != nil {
		t.Fatalf("ListUsage: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 usage rows, got %d", len(rows))
	}

	var sawAgent, sawNoAgent bool
	for _, r := range rows {
		switch r.InvocationSource {
		case "use_skill":
			sawAgent = true
			if r.AgentID != agentID {
				t.Errorf("use_skill row agent_id = %v, want %v", r.AgentID, agentID)
			}
			if r.Status != store.SkillUsageStatusSucceeded || r.UserID != "HS0001" {
				t.Errorf("use_skill row = %+v", r)
			}
		case "slash":
			sawNoAgent = true
			if r.AgentID != uuid.Nil {
				t.Errorf("slash row agent_id = %v, want nil", r.AgentID)
			}
		}
	}
	if !sawAgent || !sawNoAgent {
		t.Fatalf("missing rows: use_skill=%v slash=%v", sawAgent, sawNoAgent)
	}

	// A missing agent must be stored as SQL NULL, not as the zero UUID
	// (the zero UUID would break the agents foreign key).
	var nulls int
	if err := db.QueryRow(
		`SELECT count(*) FROM skill_usage_metrics WHERE skill_id = $1 AND agent_id IS NULL`, skillID,
	).Scan(&nulls); err != nil {
		t.Fatalf("count null agent rows: %v", err)
	}
	if nulls != 1 {
		t.Fatalf("expected 1 row with NULL agent_id, got %d", nulls)
	}
}
