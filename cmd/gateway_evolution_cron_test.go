package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// evoTenantStore implements only ListTenants; any other call panics on the nil embed.
type evoTenantStore struct {
	store.TenantStore
	tenants []store.TenantData
	err     error
}

func (f *evoTenantStore) ListTenants(context.Context) ([]store.TenantData, error) {
	return f.tenants, f.err
}

// evoAgentStore mimics the real AgentStore.List: tenant-scoped and fail-closed,
// returning nothing when the context carries no tenant.
type evoAgentStore struct {
	store.AgentStore
	byTenant   map[uuid.UUID][]store.AgentData
	failTenant uuid.UUID
	bareCalls  int
}

func (f *evoAgentStore) List(ctx context.Context, _ string) ([]store.AgentData, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		f.bareCalls++
		return nil, nil
	}
	if tid == f.failTenant {
		return nil, errors.New("boom")
	}
	return f.byTenant[tid], nil
}

func evoAgent(tenant uuid.UUID, key, status, otherConfig string) store.AgentData {
	ag := store.AgentData{AgentKey: key, Status: status}
	ag.ID = uuid.New()
	ag.TenantID = tenant
	if otherConfig != "" {
		ag.OtherConfig = json.RawMessage(otherConfig)
	}
	return ag
}

const evoBothOn = `{"self_evolution_metrics":true,"self_evolution_suggestions":true}`

func evoKeys(agents []store.AgentData) []string {
	keys := make([]string, 0, len(agents))
	for _, ag := range agents {
		keys = append(keys, ag.AgentKey)
	}
	sort.Strings(keys)
	return keys
}

func TestEvolutionAgents_ListsPerTenantAndFilters(t *testing.T) {
	master := store.MasterTenantID
	other := uuid.New()
	suspended := uuid.New()

	tenants := &evoTenantStore{tenants: []store.TenantData{
		{ID: master, Status: store.TenantStatusActive},
		{ID: other, Status: store.TenantStatusActive},
		{ID: suspended, Status: "suspended"},
	}}
	agents := &evoAgentStore{byTenant: map[uuid.UUID][]store.AgentData{
		master: {
			evoAgent(master, "khoi-tam", store.AgentStatusActive, evoBothOn),
			evoAgent(master, "metrics-only", store.AgentStatusActive, `{"self_evolution_metrics":true}`),
			evoAgent(master, "no-config", store.AgentStatusActive, ""),
			evoAgent(master, "inactive", "inactive", evoBothOn),
		},
		other: {
			evoAgent(other, "other-tenant-bot", store.AgentStatusActive, evoBothOn),
		},
		suspended: {
			evoAgent(suspended, "suspended-tenant-bot", store.AgentStatusActive, evoBothOn),
		},
	}}

	got, err := evolutionAgents(context.Background(), tenants, agents)
	if err != nil {
		t.Fatalf("evolutionAgents: %v", err)
	}
	want := []string{"khoi-tam", "other-tenant-bot"}
	if keys := evoKeys(got); len(keys) != len(want) || keys[0] != want[0] || keys[1] != want[1] {
		t.Fatalf("agents = %v, want %v", keys, want)
	}
	if agents.bareCalls != 0 {
		t.Fatalf("List called %d time(s) without a tenant; the store fails closed on that", agents.bareCalls)
	}
}

func TestEvolutionAgents_NilTenantStoreFallsBackToMaster(t *testing.T) {
	agents := &evoAgentStore{byTenant: map[uuid.UUID][]store.AgentData{
		store.MasterTenantID: {evoAgent(store.MasterTenantID, "khoi-tam", store.AgentStatusActive, evoBothOn)},
	}}

	got, err := evolutionAgents(context.Background(), nil, agents)
	if err != nil {
		t.Fatalf("evolutionAgents: %v", err)
	}
	if keys := evoKeys(got); len(keys) != 1 || keys[0] != "khoi-tam" {
		t.Fatalf("agents = %v, want [khoi-tam]", keys)
	}
}

func TestEvolutionAgents_OneTenantFailingDoesNotStopOthers(t *testing.T) {
	bad := uuid.New()
	tenants := &evoTenantStore{tenants: []store.TenantData{
		{ID: bad, Status: store.TenantStatusActive},
		{ID: store.MasterTenantID, Status: store.TenantStatusActive},
	}}
	agents := &evoAgentStore{
		failTenant: bad,
		byTenant: map[uuid.UUID][]store.AgentData{
			store.MasterTenantID: {evoAgent(store.MasterTenantID, "khoi-tam", store.AgentStatusActive, evoBothOn)},
		},
	}

	got, err := evolutionAgents(context.Background(), tenants, agents)
	if err != nil {
		t.Fatalf("evolutionAgents: %v", err)
	}
	if keys := evoKeys(got); len(keys) != 1 || keys[0] != "khoi-tam" {
		t.Fatalf("agents = %v, want [khoi-tam]", keys)
	}
}

func TestEvolutionAgents_TenantListErrorIsReturned(t *testing.T) {
	tenants := &evoTenantStore{err: errors.New("db down")}
	if _, err := evolutionAgents(context.Background(), tenants, &evoAgentStore{}); err == nil {
		t.Fatal("expected the ListTenants error to be returned")
	}
}
