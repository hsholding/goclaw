package tools

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/carescore"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type careFakeCRM struct{}

func (careFakeCRM) ListCustomers(context.Context, string, antcrm.CustomerQuery) (*antcrm.CustomerPage, error) {
	entered := time.Now().Add(-72 * time.Hour)
	return &antcrm.CustomerPage{Items: []antcrm.CRMCustomer{
		{ID: "c1", FullName: "Khách Một", InCRM: true, CRMEnteredAt: &entered, Assignee: &antcrm.Person{UserID: "u-vy"},
			CRMStatus: &antcrm.Stage{Name: "Ấm"}},
		{ID: "c2", FullName: "Khách Hai", InCRM: true, CRMEnteredAt: &entered, Assignee: &antcrm.Person{UserID: "u-long"},
			CRMStatus: &antcrm.Stage{Name: "Nóng"}},
	}}, nil
}

func (careFakeCRM) Timeline(context.Context, string, string, int) ([]antcrm.TimelineEntry, error) {
	return nil, nil
}

type careKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *careKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}

func (k *careKV) Set(_ context.Context, key, v string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.m[key] = v
	return nil
}

func TestCareScoreShowsEachPersonOnlyTheirOwn(t *testing.T) {
	s := carescore.New(careFakeCRM{}, &careKV{m: map[string]string{}}, "HS0001", time.FixedZone("ICT", 7*3600))
	s.Gap = 0
	s.Sales = func(context.Context) ([]carescore.Sale, error) {
		return []carescore.Sale{{UserID: "u-vy", Name: "Đặng Văn Vỹ", Code: "HS0017"}, {UserID: "u-long", Name: "Lương Văn Long", Code: "HS0016"}}, nil
	}
	tool := NewCareScoreTool(CareScoreDeps{Scorer: s, Leaders: []string{"HS0008"}})

	ctx := store.WithAgentID(store.WithTenantID(context.Background(), store.MasterTenantID), uuid.New())
	as := func(p *store.VerifiedPerson) context.Context {
		return store.WithVerifiedPerson(store.WithSenderID(ctx, "1234567890"), p)
	}
	vy := as(&store.VerifiedPerson{UserID: "HS0017", Level: "nhan-vien"})
	leader := as(&store.VerifiedPerson{UserID: "HS0008", Level: "quan-ly"})
	stranger := as(nil)

	res := tool.Execute(vy, map[string]any{"action": "mine"})
	if res.IsError || !strings.Contains(res.ForLLM, "Đặng Văn Vỹ") || strings.Contains(res.ForLLM, "Lương Văn Long") {
		t.Fatalf("a salesperson's own score: %+v", res)
	}
	if !strings.Contains(res.ForLLM, "Khách Một") {
		t.Errorf("their overdue customer should be listed: %s", res.ForLLM)
	}
	for _, action := range []string{"team", "person"} {
		if res := tool.Execute(vy, map[string]any{"action": action, "person": "Long"}); !res.IsError {
			t.Errorf("a salesperson must not see %s: %s", action, res.ForLLM)
		}
	}
	if res := tool.Execute(leader, map[string]any{"action": "team"}); res.IsError || !strings.Contains(res.ForLLM, "Lương Văn Long") {
		t.Errorf("a leader sees the team: %+v", res)
	}
	if res := tool.Execute(leader, map[string]any{"action": "person", "person": "Long"}); res.IsError || !strings.Contains(res.ForLLM, "Khách Hai") {
		t.Errorf("a leader sees one person with their list: %+v", res)
	}
	if res := tool.Execute(stranger, map[string]any{"action": "mine"}); !res.IsError {
		t.Errorf("an unverified sender must be refused: %s", res.ForLLM)
	}
	notSale := as(&store.VerifiedPerson{UserID: "HS0009", Level: "nhan-vien"})
	if res := tool.Execute(notSale, map[string]any{"action": "mine"}); res.IsError || !strings.Contains(res.ForLLM, "no_score") {
		t.Errorf("staff outside the rotations have no score: %+v", res)
	}
}

// The scores are a snapshot of up to three hours. On 27/11/2026 the owner was
// told about "overdue" customers whose notes had been written since it was
// taken, so every answer now says when the snapshot was taken and where a
// single customer can be read live.
func TestCareScoreAnswersSayWhenTheScoresWereWorkedOut(t *testing.T) {
	s := carescore.New(careFakeCRM{}, &careKV{m: map[string]string{}}, "HS0001", time.FixedZone("ICT", 7*3600))
	s.Gap = 0
	s.Sales = func(context.Context) ([]carescore.Sale, error) {
		return []carescore.Sale{{UserID: "u-vy", Name: "Đặng Văn Vỹ", Code: "HS0017"}}, nil
	}
	tool := NewCareScoreTool(CareScoreDeps{Scorer: s})
	ctx := store.WithAgentID(store.WithTenantID(context.Background(), store.MasterTenantID), uuid.New())
	ctx = store.WithVerifiedPerson(store.WithSenderID(ctx, "1234567890"), &store.VerifiedPerson{UserID: "HS0017", Level: "nhan-vien"})

	res := tool.Execute(ctx, map[string]any{"action": "mine"})
	if res.IsError {
		t.Fatalf("mine failed: %s", res.ForLLM)
	}
	for _, want := range []string{"Số liệu lúc ", "refresh=true", "crm_customers action=get"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the answer is missing %q:\n%s", want, res.ForLLM)
		}
	}
}
