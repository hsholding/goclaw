package tools

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/bootstrap"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// effectiveWorkspace returns the per-user workspace from ctx if available,
// falling back to the interceptor's base workspace.
// This ensures memory path detection and normalization work correctly
// for per-user workspaces (e.g. workspace/channel/userID/).
func effectiveWorkspace(ctx context.Context, baseWorkspace string) string {
	if ws := ToolWorkspaceFromCtx(ctx); ws != "" {
		return ws
	}
	return baseWorkspace
}

// isMemoryDir checks if a path refers to the memory directory itself.
// Handles "memory", "./memory", "/workspace/memory" etc.
func isMemoryDir(path, workspace string) bool {
	clean := filepath.Clean(path)
	if clean == "memory" {
		return true
	}
	if workspace != "" && filepath.IsAbs(clean) {
		expected := filepath.Join(filepath.Clean(workspace), "memory")
		return clean == expected
	}
	return false
}

// isMemoryPath checks if a path refers to a memory file (MEMORY.md, memory.md, memory/*).
// Handles both relative and absolute paths (when workspace is provided).
func isMemoryPath(path, workspace string) bool {
	clean := filepath.Clean(path)
	base := filepath.Base(clean)

	// Root-level MEMORY.md or memory.md
	dir := filepath.Dir(clean)
	if (dir == "." || dir == "/" || dir == "") && (base == bootstrap.MemoryFile || base == bootstrap.MemoryAltFile) {
		return true
	}

	// Anything under memory/ directory (relative)
	if strings.HasPrefix(clean, "memory/") || strings.HasPrefix(clean, "memory\\") {
		return true
	}

	// Absolute path at workspace root or under workspace/memory/
	if workspace != "" && filepath.IsAbs(clean) {
		cleanWS := filepath.Clean(workspace)
		if filepath.Dir(clean) == cleanWS && (base == bootstrap.MemoryFile || base == bootstrap.MemoryAltFile) {
			return true
		}
		memDir := filepath.Join(cleanWS, "memory")
		if strings.HasPrefix(clean, memDir+string(filepath.Separator)) {
			return true
		}
	}

	return false
}

// KGExtractFunc is a callback invoked after a memory write to extract KG entities.
// agentID, userID, content are passed from the write context.
type KGExtractFunc func(ctx context.Context, agentID, userID, content string)

// MemoryInterceptor routes memory file reads/writes to the MemoryStore.
// Keeps MEMORY.md and memory/* in Postgres.
type MemoryInterceptor struct {
	memStore    store.MemoryStore
	workspace   string
	kgExtractFn KGExtractFunc
	permStore   store.ConfigPermissionStore
	appendOnly  []string // extra memory paths (globs) everyone may add to
}

// MemoryReviewQueuePath is where proposals wait for the owner when the person
// in the chat may not change the agent's knowledge or lessons themselves.
const MemoryReviewQueuePath = store.MemoryReviewQueuePath

// dailyNotePath matches the dated notes written on behalf of whoever is
// chatting: memory/2026-11-15.md (the pre-compaction flush) and
// memory/2026-11-11-1127.md (a session saved at a given time). Nothing else:
// a free suffix would let anyone file "memory/2026-11-17-price-list.md" as
// searchable knowledge.
var dailyNotePath = regexp.MustCompile(`^memory/\d{4}-\d{2}-\d{2}(-\d{4})?\.md$`)

// SetConfigPermStore wires the per-person memory gate. Without it every
// caller may change every memory file, as before.
func (m *MemoryInterceptor) SetConfigPermStore(s store.ConfigPermissionStore) {
	m.permStore = s
}

// SetAppendOnlyPaths adds memory paths (filepath.Match globs relative to the
// workspace, e.g. "memory/cau-hoi-chua-tra-loi.md") that people without the
// memory grant may add to, like the review queue: logs the agent keeps while
// talking to anyone, such as unanswered questions. Read from
// GOCLAW_MEMORY_APPEND_ONLY at startup.
func (m *MemoryInterceptor) SetAppendOnlyPaths(globs []string) {
	m.appendOnly = nil
	for _, g := range globs {
		if g = strings.TrimSpace(g); g != "" {
			m.appendOnly = append(m.appendOnly, filepath.ToSlash(filepath.Clean(g)))
		}
	}
}

func (m *MemoryInterceptor) openToAll(clean string) bool {
	if clean == MemoryReviewQueuePath || dailyNotePath.MatchString(clean) {
		return true
	}
	for _, g := range m.appendOnly {
		if ok, _ := filepath.Match(g, clean); ok {
			return true
		}
	}
	return false
}

// cleanMemoryRel returns relPath in the "memory/x.md" form used for the
// path rules below, whatever "./" or separator the caller used.
func cleanMemoryRel(relPath string) string {
	return filepath.ToSlash(filepath.Clean(relPath))
}

// checkMemoryWrite applies the memory gate. A person who may change memory
// writes anywhere. Anyone else may only ADD to the review queue, daily notes
// and the configured append-only logs — the existing text must stay a prefix
// of what they write — and may not touch curated knowledge, lessons or
// MEMORY.md.
func (m *MemoryInterceptor) checkMemoryWrite(ctx context.Context, agentStr, userID, relPath, content string, appendMode bool) error {
	gateErr := store.CheckMemoryPermission(ctx, m.permStore)
	if gateErr == nil {
		return nil
	}
	clean := cleanMemoryRel(relPath)
	if !m.openToAll(clean) {
		slog.Warn("security.memory_write_denied", "path", clean, "sender", store.SenderIDFromContext(ctx))
		return fmt.Errorf("cannot change %s: %w. Do not retry. Append the proposal to %s instead "+
			"(who proposed it, what, why), and tell the person it is waiting for the owner's approval",
			clean, gateErr, MemoryReviewQueuePath)
	}
	if appendMode {
		return nil
	}
	existing, err := m.memStore.GetDocument(ctx, agentStr, userID, relPath)
	if err == nil && existing != "" && !strings.HasPrefix(content, existing) {
		slog.Warn("security.memory_write_denied", "path", clean, "sender", store.SenderIDFromContext(ctx), "reason", "would remove existing text")
		return fmt.Errorf("cannot rewrite %s: this person may only add to it, not change or remove what is already there. "+
			"Use write_file with append=true", clean)
	}
	return nil
}

// NewMemoryInterceptor creates an interceptor backed by the given memory store.
func NewMemoryInterceptor(ms store.MemoryStore, workspace string) *MemoryInterceptor {
	return &MemoryInterceptor{memStore: ms, workspace: workspace}
}

// SetKGExtractFunc sets the callback for KG extraction after memory writes.
func (m *MemoryInterceptor) SetKGExtractFunc(fn KGExtractFunc) {
	m.kgExtractFn = fn
}

// ReadFile attempts to read a memory file from the DB.
// Returns (content, true, nil) if handled, or ("", false, nil) if not a memory path.
func (m *MemoryInterceptor) ReadFile(ctx context.Context, path string) (string, bool, error) {
	ws := effectiveWorkspace(ctx, m.workspace)
	if !isMemoryPath(path, ws) {
		return "", false, nil
	}

	agentID := store.AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return "", false, nil // no agent context
	}

	// Normalize absolute path to workspace-relative for DB storage
	relPath := normalizeToRelative(path, ws)

	userID := store.MemoryUserID(ctx)
	agentStr := agentID.String()

	// Try per-user first, then global
	content, err := m.memStore.GetDocument(ctx, agentStr, userID, relPath)
	if err != nil && userID != "" {
		content, err = m.memStore.GetDocument(ctx, agentStr, "", relPath)
	}
	if err != nil {
		// Not found in own memory — try leader's memory as fallback (team members only).
		if leaderID := LeaderAgentIDFromCtx(ctx); leaderID != "" && leaderID != agentStr {
			leaderContent, lerr := m.memStore.GetDocument(ctx, leaderID, userID, relPath)
			if lerr != nil && userID != "" {
				leaderContent, lerr = m.memStore.GetDocument(ctx, leaderID, "", relPath)
			}
			if lerr == nil && leaderContent != "" {
				return leaderContent, true, nil
			}
		}
		slog.Debug("memory interceptor: document not found", "path", path, "agent", agentStr)
		return "", true, nil
	}

	return content, true, nil
}

// MemoryWriteResult holds the outcome of a memory write operation.
type MemoryWriteResult struct {
	Handled         bool
	KGTriggered     bool
	PreviousContent string // non-empty if an existing document was overwritten (non-append)
}

// WriteFile attempts to write a memory file to the DB (+ re-index chunks for .md files).
// When appendMode is true, new content is appended to the existing document with a separator.
// When appendMode is false and an existing document is overwritten with different content,
// PreviousContent is populated in the result to allow callers to warn the agent.
func (m *MemoryInterceptor) WriteFile(ctx context.Context, path, content string, appendMode bool) (MemoryWriteResult, error) {
	ws := effectiveWorkspace(ctx, m.workspace)
	if !isMemoryPath(path, ws) {
		return MemoryWriteResult{}, nil
	}

	agentID := store.AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return MemoryWriteResult{}, nil // no agent context
	}

	// Block memory writes for team members — memory is leader-only.
	agentStr := agentID.String()
	if leaderID := LeaderAgentIDFromCtx(ctx); leaderID != "" && leaderID != agentStr {
		return MemoryWriteResult{Handled: true}, fmt.Errorf(
			"memory is read-only for team members — only the team leader can save memory files")
	}

	// Normalize absolute path to workspace-relative for DB storage
	relPath := normalizeToRelative(path, ws)

	userID := store.MemoryUserID(ctx)

	if err := m.checkMemoryWrite(ctx, agentStr, userID, relPath, content, appendMode); err != nil {
		return MemoryWriteResult{Handled: true}, err
	}
	inReviewQueue := cleanMemoryRel(relPath) == MemoryReviewQueuePath

	var previousContent string

	if appendMode {
		// Append: read existing content and merge with separator.
		existing, err := m.memStore.GetDocument(ctx, agentStr, userID, relPath)
		if err == nil && existing != "" {
			content = existing + "\n\n---\n\n" + content
		}
	} else {
		// Replace: capture previous content for overwrite warning.
		oldContent, err := m.memStore.GetDocument(ctx, agentStr, userID, relPath)
		if err == nil && oldContent != "" && oldContent != content {
			previousContent = oldContent
		}
	}

	// Write document to DB
	if err := m.memStore.PutDocument(ctx, agentStr, userID, relPath, content); err != nil {
		return MemoryWriteResult{Handled: true}, err
	}

	// Only index .md files (chunk + embed). The review queue stays out of the
	// index and the knowledge graph until the owner approves its entries.
	if strings.HasSuffix(relPath, ".md") && !inReviewQueue {
		if err := m.memStore.IndexDocument(ctx, agentStr, userID, relPath); err != nil {
			slog.Warn("memory interceptor: index failed after write", "path", path, "error", err)
			// Non-fatal: document was saved, indexing will catch up
		}
	}

	// Trigger KG extraction in background if configured.
	// Use KGUserID (not MemoryUserID) so shared KG entities go into agent-level scope.
	kgTriggered := false
	if m.kgExtractFn != nil && content != "" && !inReviewQueue {
		kgUserID := store.KGUserID(ctx)
		go m.kgExtractFn(context.WithoutCancel(ctx), agentStr, kgUserID, content)
		kgTriggered = true
	}

	return MemoryWriteResult{Handled: true, KGTriggered: kgTriggered, PreviousContent: previousContent}, nil
}

// ListFiles lists memory documents from the DB when path is the memory directory.
// Returns (listing, true, nil) if handled, or ("", false, nil) if not a memory path.
func (m *MemoryInterceptor) ListFiles(ctx context.Context, path string) (string, bool, error) {
	ws := effectiveWorkspace(ctx, m.workspace)
	if !isMemoryDir(path, ws) {
		return "", false, nil
	}

	agentID := store.AgentIDFromContext(ctx)
	if agentID == uuid.Nil {
		return "", false, nil
	}

	userID := store.MemoryUserID(ctx)
	agentStr := agentID.String()
	docs, err := m.memStore.ListDocuments(ctx, agentStr, userID)
	if err != nil {
		return "", true, err
	}

	// Merge leader's documents for team members (fallback, deduplicate by path).
	if leaderID := LeaderAgentIDFromCtx(ctx); leaderID != "" && leaderID != agentStr {
		seen := make(map[string]bool, len(docs))
		for _, d := range docs {
			seen[d.Path] = true
		}
		leaderDocs, _ := m.memStore.ListDocuments(ctx, leaderID, userID)
		// Also try global scope if per-user returned nothing.
		if len(leaderDocs) == 0 && userID != "" {
			leaderDocs, _ = m.memStore.ListDocuments(ctx, leaderID, "")
		}
		for _, d := range leaderDocs {
			if !seen[d.Path] {
				docs = append(docs, d)
			}
		}
	}

	if len(docs) == 0 {
		return "", true, nil
	}

	var sb strings.Builder
	for _, doc := range docs {
		fmt.Fprintf(&sb, "[FILE] %s\n", doc.Path)
	}
	return sb.String(), true, nil
}
