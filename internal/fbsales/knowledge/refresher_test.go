package knowledge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestRefresherCallsOnChangeOnlyOnNewHash(t *testing.T) {
	src := newFake()
	var got []Pack
	r := NewRefresher(src, time.Hour, func(p Pack) error { got = append(got, p); return nil })
	ctx := context.Background()

	for i, want := range []bool{true, false} {
		changed, err := r.Refresh(ctx)
		if err != nil || changed != want {
			t.Fatalf("refresh %d: changed=%v err=%v, want %v", i, changed, err, want)
		}
	}
	src.set(pQA, fxQA+"\n- Hỏi: Có hầm xe không? Đáp: có.\n")
	if changed, _ := r.Refresh(ctx); !changed {
		t.Fatalf("content change not seen")
	}
	if len(got) != 2 || got[0].Hash == got[1].Hash || r.Current().Hash != got[1].Hash {
		t.Fatalf("onChange calls = %d", len(got))
	}

	// A failed build keeps the last pack and calls nothing.
	src.err = errors.New("db down")
	if _, err := r.Refresh(ctx); err == nil {
		t.Fatalf("want error")
	}
	if len(got) != 2 || r.Current().Hash != got[1].Hash {
		t.Fatalf("failed build disturbed the pack")
	}
}

func TestRefresherRunStopsOnCancel(t *testing.T) {
	src := newFake()
	var mu sync.Mutex
	calls := 0
	r := NewRefresher(src, 5*time.Millisecond, func(Pack) error { mu.Lock(); calls++; mu.Unlock(); return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	deadline := time.Now().Add(2 * time.Second)
	for r.Current().Hash == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond) // several ticks, same content
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("onChange called %d times for unchanged content, want 1", calls)
	}
}

// Store fakes for the adapter.

type fakeConfigs map[string]string

func (f fakeConfigs) Get(ctx context.Context, key string) (string, error) {
	if store.TenantIDFromContext(ctx) != store.MasterTenantID {
		return "", errors.New("not the master tenant")
	}
	v, ok := f[key]
	if !ok {
		return "", store.ErrSystemConfigNotFound
	}
	return v, nil
}

type fakeMemory struct {
	agentID string
	docs    []store.DocumentInfo
	content map[string]string
}

func (f fakeMemory) GetDocument(_ context.Context, agentID, userID, path string) (string, error) {
	if agentID != f.agentID || userID != "" {
		return "", errors.New("wrong agent or user")
	}
	c, ok := f.content[path]
	if !ok {
		return "", sql.ErrNoRows
	}
	return c, nil
}

func (f fakeMemory) ListDocuments(_ context.Context, agentID, userID string) ([]store.DocumentInfo, error) {
	if agentID != f.agentID || userID != "" {
		return nil, errors.New("wrong agent or user")
	}
	return f.docs, nil
}

type fakeAgents struct {
	tenant uuid.UUID
	agent  store.AgentData
}

func (f fakeAgents) GetByKey(ctx context.Context, key string) (*store.AgentData, error) {
	if key != f.agent.AgentKey || store.TenantIDFromContext(ctx) != f.tenant {
		return nil, errors.New("agent not found")
	}
	a := f.agent
	return &a, nil
}

func TestStoreSource(t *testing.T) {
	ctx := context.Background()
	id := uuid.New()
	agents := fakeAgents{tenant: store.MasterTenantID}
	agents.agent.ID, agents.agent.AgentKey = id, "khoi-tam"
	mem := fakeMemory{
		agentID: id.String(),
		docs: []store.DocumentInfo{
			{Path: pQA}, {Path: pChinhSach}, {Path: "memory/khac.md"},
			{Path: pQA, UserID: "u1"}, // per-user copy, not ours
		},
		content: map[string]string{pQA: fxQA, pChinhSach: fxChinhSach},
	}

	// No approved version yet.
	src := NewStoreSource(fakeConfigs{}, mem, agents, uuid.Nil, "khoi-tam")
	if _, err := src.GetApproved(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetApproved with no key: %v", err)
	}

	state, _ := json.Marshal(map[string]any{"approved": map[string]any{"no": 7, "md": fxApproved}})
	src = NewStoreSource(fakeConfigs{"hsstudio.kienthuc.ak-tower": string(state)}, mem, agents, uuid.Nil, "khoi-tam")
	md, err := src.GetApproved(ctx)
	if err != nil || md != fxApproved {
		t.Fatalf("GetApproved = %.40q, %v", md, err)
	}
	list, err := src.ListDocs(ctx, MemoryPrefix)
	if err != nil || len(list) != 2 || list[0] != pChinhSach || list[1] != pQA {
		t.Fatalf("ListDocs = %v, %v", list, err)
	}
	if _, err := src.GetDoc(ctx, pGia); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing doc: %v", err)
	}
	p, err := Build(ctx, src)
	if err != nil {
		t.Fatalf("Build over stores: %v", err)
	}
	if len(p.Sources) != 3 {
		t.Errorf("sources = %v", p.Sources)
	}

	// Wrong agent key fails loudly rather than building an empty pack.
	src = NewStoreSource(fakeConfigs{"hsstudio.kienthuc.ak-tower": string(state)}, mem, agents, uuid.Nil, "nobody")
	if _, err := Build(ctx, src); err == nil {
		t.Fatalf("want error for unknown agent")
	}
}

// A pack the sink could not take (the agent did not exist yet) is offered
// again on the next run instead of being remembered as delivered.
func TestAFailedHandOverIsRetried(t *testing.T) {
	src := newFake()
	fail := true
	var delivered int
	r := NewRefresher(src, time.Hour, func(Pack) error {
		if fail {
			return errors.New("agent not found")
		}
		delivered++
		return nil
	})
	if _, err := r.Refresh(context.Background()); err == nil {
		t.Fatal("the failed hand-over was not reported")
	}
	fail = false
	if changed, err := r.Refresh(context.Background()); err != nil || !changed || delivered != 1 {
		t.Fatalf("want the same pack delivered on the next run, changed=%v err=%v delivered=%d", changed, err, delivered)
	}
}
