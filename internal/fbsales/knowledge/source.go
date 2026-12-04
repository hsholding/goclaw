package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// The parts of the stores the adapter uses. store.SystemConfigStore,
// store.MemoryStore and store.AgentStore satisfy them.
type (
	ConfigReader interface {
		Get(ctx context.Context, key string) (string, error)
	}
	MemoryReader interface {
		GetDocument(ctx context.Context, agentID, userID, path string) (string, error)
		ListDocuments(ctx context.Context, agentID, userID string) ([]store.DocumentInfo, error)
	}
	AgentLookup interface {
		GetByKey(ctx context.Context, agentKey string) (*store.AgentData, error)
	}
)

// StoreSource reads the real stores: the approved document from the master
// tenant's system config (through kienthuc, the package that writes it) and
// the agent-level memory documents (user_id NULL) of one agent.
type StoreSource struct {
	configs  ConfigReader
	memory   MemoryReader
	agents   AgentLookup
	tenantID uuid.UUID
	agentKey string
}

// NewStoreSource reads the notes of agentKey (e.g. "khoi-tam") in tenantID;
// uuid.Nil means the master tenant.
func NewStoreSource(configs ConfigReader, memory MemoryReader, agents AgentLookup, tenantID uuid.UUID, agentKey string) *StoreSource {
	if tenantID == uuid.Nil {
		tenantID = store.MasterTenantID
	}
	return &StoreSource{configs: configs, memory: memory, agents: agents, tenantID: tenantID, agentKey: agentKey}
}

// masterKV is kienthuc's view of the config store, as the gateway wires it:
// the master tenant, a missing key reading as "".
type masterKV struct{ inner ConfigReader }

func (k masterKV) Get(ctx context.Context, key string) (string, error) {
	v, err := k.inner.Get(store.WithTenantID(ctx, store.MasterTenantID), key)
	if errors.Is(err, store.ErrSystemConfigNotFound) {
		return "", nil
	}
	return v, err
}

func (masterKV) Set(context.Context, string, string) error {
	return errors.New("knowledge: the project document is read-only here")
}

// GetApproved is the markdown of the version the owner approved last.
func (s *StoreSource) GetApproved(ctx context.Context) (string, error) {
	d := kienthuc.New(masterKV{s.configs}, "", time.Local)
	if err := d.Load(ctx); err != nil {
		return "", err
	}
	v := d.Served()
	if v == nil || strings.TrimSpace(v.MD) == "" {
		return "", ErrNotFound
	}
	return v.MD, nil
}

func (s *StoreSource) agentID(ctx context.Context) (context.Context, string, error) {
	ctx = store.WithTenantID(ctx, s.tenantID)
	a, err := s.agents.GetByKey(ctx, s.agentKey)
	if err != nil {
		return nil, "", fmt.Errorf("knowledge: agent %s: %w", s.agentKey, err)
	}
	return ctx, a.ID.String(), nil
}

// GetDoc reads one agent-level memory document.
func (s *StoreSource) GetDoc(ctx context.Context, path string) (string, error) {
	ctx, id, err := s.agentID(ctx)
	if err != nil {
		return "", err
	}
	text, err := s.memory.GetDocument(ctx, id, "", path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return text, err
}

// ListDocs lists the agent-level memory documents under prefix, sorted.
func (s *StoreSource) ListDocs(ctx context.Context, prefix string) ([]string, error) {
	ctx, id, err := s.agentID(ctx)
	if err != nil {
		return nil, err
	}
	docs, err := s.memory.ListDocuments(ctx, id, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range docs {
		if d.UserID == "" && strings.HasPrefix(d.Path, prefix) {
			out = append(out, d.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
