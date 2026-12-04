package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

const (
	// TaiLieuCatalogFile is the catalogue's default name in the agent workspace.
	TaiLieuCatalogFile = "tai-lieu-gui-khach.json"
	taiLieuMaxPerCall  = 4
	taiLieuMaxEntries  = 200
)

// taiLieuEntry is one approved asset the sales agent may send.
type taiLieuEntry struct {
	Key   string   `json:"key"`
	Title string   `json:"title"`
	Kind  string   `json:"kind"`           // image | video | file
	Path  string   `json:"path,omitempty"` // relative to the workspace
	URL   string   `json:"url,omitempty"`  // alternative to path: a public link
	When  string   `json:"when"`           // one-line hint for the model
	Tags  []string `json:"tags,omitempty"`
}

type taiLieuCatalog struct {
	entries []taiLieuEntry
	byKey   map[string]taiLieuEntry
	err     error
}

// SendDocumentsTool ("gui_tai_lieu") sends approved project documents —
// floor plans, licences, brochures — to the customer in the current chat.
// Only files listed in the catalogue JSON can be sent, and only from inside
// the workspace; the model picks by key, never by path.
type SendDocumentsTool struct {
	workspace   string
	catalogPath string

	mu      sync.Mutex
	stamp   string // size|mtime of the catalogue last loaded
	catalog *taiLieuCatalog
}

// NewSendDocumentsTool creates the tool. catalogPath may be empty for
// "<workspace>/tai-lieu-gui-khach.json"; a relative path is taken from the
// workspace.
func NewSendDocumentsTool(workspace, catalogPath string) *SendDocumentsTool {
	switch {
	case catalogPath == "":
		catalogPath = filepath.Join(workspace, TaiLieuCatalogFile)
	case !filepath.IsAbs(catalogPath):
		catalogPath = filepath.Join(workspace, catalogPath)
	}
	return &SendDocumentsTool{workspace: workspace, catalogPath: catalogPath}
}

func (t *SendDocumentsTool) Name() string { return "gui_tai_lieu" }

func (t *SendDocumentsTool) Description() string {
	var b strings.Builder
	b.WriteString("Send approved project documents (floor-plan images, legal papers, videos, brochures) to the customer in this chat. ")
	b.WriteString("Use it when the customer asks for a document or when one clearly helps; pick by key from the list below — nothing else can be sent. ")
	fmt.Fprintf(&b, "At most %d per call. The files are delivered automatically after your reply — do NOT send them again, and do not paste file paths. ", taiLieuMaxPerCall)
	b.WriteString("Put a short line for the customer in your reply (or in note).\n\nAvailable documents:")
	cat := t.load()
	switch {
	case cat.err != nil:
		b.WriteString("\n(the catalogue cannot be read right now)")
	case len(cat.entries) == 0:
		b.WriteString("\n(none yet)")
	}
	for _, e := range cat.entries {
		fmt.Fprintf(&b, "\n- %s: %s", e.Key, e.Title)
		if e.When != "" {
			b.WriteString(" — " + e.When)
		}
	}
	return b.String()
}

func (t *SendDocumentsTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"key": map[string]any{
				"type":        "array",
				"description": fmt.Sprintf("Document keys from the list (1-%d).", taiLieuMaxPerCall),
				"items":       map[string]any{"type": "string"},
			},
			"note": map[string]any{
				"type":        "string",
				"description": "Optional short caption sent just before the first file.",
			},
		},
		"required": []string{"key"},
	}
}

func (t *SendDocumentsTool) Execute(ctx context.Context, args map[string]any) *Result {
	if IsDelegationArtifactRun(ctx) {
		return ErrorResult("documents can only be sent from the customer conversation")
	}
	keys := taiLieuKeys(args["key"])
	if len(keys) == 0 {
		return ErrorResult("key is required: one or more document keys from the list")
	}
	if len(keys) > taiLieuMaxPerCall {
		return ErrorResult(fmt.Sprintf("at most %d documents per call; send the most useful ones first", taiLieuMaxPerCall))
	}
	note, _ := args["note"].(string)
	note = strings.TrimSpace(note)

	cat := t.load()
	if cat.err != nil {
		return ErrorResult("the document list cannot be read: " + cat.err.Error())
	}
	var unknown []string
	for _, k := range keys {
		if _, ok := cat.byKey[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		return ErrorResult(fmt.Sprintf("unknown document key(s): %s. Use only keys from the list: %s",
			strings.Join(unknown, ", "), strings.Join(cat.keys(), ", ")))
	}

	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		workspace = t.workspace
	}
	if workspace == "" {
		return ErrorResult("no workspace to read documents from")
	}

	var media []bus.MediaFile
	var links, fileKeys, sent []string
	for _, k := range keys {
		e := cat.byKey[k]
		if e.Path == "" {
			links = append(links, fmt.Sprintf("%s: %s", e.Title, e.URL))
			sent = append(sent, k)
			continue
		}
		p, err := taiLieuResolve(e.Path, workspace)
		if err != nil {
			slog.Warn("gui_tai_lieu: document refused", "key", k, "path", e.Path, "error", err)
			return ErrorResult(fmt.Sprintf("document %q cannot be sent: %v", k, err))
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			slog.Warn("gui_tai_lieu: document file missing", "key", k, "path", e.Path)
			return ErrorResult(fmt.Sprintf("document %q is missing on disk; tell the customer a colleague will send it", k))
		}
		mf := bus.MediaFile{Path: p, Filename: filepath.Base(p), MimeType: taiLieuMime(e.Kind, p)}
		if len(media) == 0 && note != "" {
			mf.Caption = note
		}
		media = append(media, mf)
		fileKeys = append(fileKeys, k)
		sent = append(sent, k)
	}

	slog.Info("gui_tai_lieu: documents sent", "keys", strings.Join(sent, ","), "files", len(media), "links", len(links))

	var msg strings.Builder
	if len(media) > 0 {
		fmt.Fprintf(&msg, "%d document(s) queued and will be delivered automatically after your reply — do NOT send them again: %s.",
			len(media), strings.Join(fileKeys, ", "))
	}
	if len(links) > 0 {
		if msg.Len() > 0 {
			msg.WriteString(" ")
		}
		msg.WriteString("These are links, not files — put them in your reply as written:\n" + strings.Join(links, "\n"))
	}
	res := SilentResult(msg.String())
	res.Media = media
	return res
}

// taiLieuKeys accepts an array of keys or a comma-separated string, trims
// and de-duplicates them, keeping the model's order.
func taiLieuKeys(v any) []string {
	var raw []string
	switch x := v.(type) {
	case string:
		for s := range strings.SplitSeq(x, ",") {
			raw = append(raw, s)
		}
	case []any:
		for _, it := range x {
			if s, ok := it.(string); ok {
				raw = append(raw, s)
			}
		}
	case []string:
		raw = x
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// taiLieuResolve validates a catalogue path: relative, no "..", and inside
// the workspace after symlinks (the same check the filesystem tools use).
func taiLieuResolve(rel, workspace string) (string, error) {
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", fmt.Errorf("path must be relative to the workspace")
	}
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if part == ".." {
			slog.Warn("security.path_escape", "path", rel, "workspace", workspace, "tool", "gui_tai_lieu")
			return "", fmt.Errorf("access denied: path outside workspace")
		}
	}
	return resolvePath(rel, workspace, true)
}

func taiLieuMime(kind, path string) string {
	if mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); mt != "" {
		return mt
	}
	switch kind {
	case "image":
		return "image/jpeg"
	case "video":
		return "video/mp4"
	}
	return "application/octet-stream"
}

func (c *taiLieuCatalog) keys() []string {
	out := make([]string, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.Key)
	}
	return out
}

// load returns the catalogue, re-reading the file when its size or mtime
// changed since the last read.
func (t *SendDocumentsTool) load() *taiLieuCatalog {
	t.mu.Lock()
	defer t.mu.Unlock()
	info, err := os.Stat(t.catalogPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.stamp, t.catalog = "", &taiLieuCatalog{byKey: map[string]taiLieuEntry{}}
			return t.catalog
		}
		return &taiLieuCatalog{err: err}
	}
	stamp := fmt.Sprintf("%d|%d", info.Size(), info.ModTime().UnixNano())
	if t.catalog != nil && stamp == t.stamp {
		return t.catalog
	}
	cat := parseTaiLieuCatalog(t.catalogPath)
	if cat.err != nil {
		slog.Warn("gui_tai_lieu: catalogue not loaded", "path", t.catalogPath, "error", cat.err)
	}
	t.stamp, t.catalog = stamp, cat
	return cat
}

func parseTaiLieuCatalog(path string) *taiLieuCatalog {
	data, err := os.ReadFile(path)
	if err != nil {
		return &taiLieuCatalog{err: err}
	}
	var list []taiLieuEntry
	if err := json.Unmarshal(data, &list); err != nil {
		// Also accept {"items": [...]}.
		var wrapped struct {
			Items []taiLieuEntry `json:"items"`
		}
		if err2 := json.Unmarshal(data, &wrapped); err2 != nil || wrapped.Items == nil {
			return &taiLieuCatalog{err: fmt.Errorf("invalid JSON: %w", err)}
		}
		list = wrapped.Items
	}
	cat := &taiLieuCatalog{byKey: map[string]taiLieuEntry{}}
	for i, e := range list {
		e.Key = strings.TrimSpace(e.Key)
		e.Kind = strings.ToLower(strings.TrimSpace(e.Kind))
		e.Path = strings.TrimSpace(e.Path)
		e.URL = strings.TrimSpace(e.URL)
		switch {
		case e.Key == "":
			slog.Warn("gui_tai_lieu: catalogue entry without key skipped", "index", i)
			continue
		case (e.Path == "") == (e.URL == ""):
			slog.Warn("gui_tai_lieu: catalogue entry needs exactly one of path or url", "key", e.Key)
			continue
		case e.URL != "" && !strings.HasPrefix(e.URL, "https://") && !strings.HasPrefix(e.URL, "http://"):
			slog.Warn("gui_tai_lieu: catalogue url must be http(s)", "key", e.Key)
			continue
		}
		switch e.Kind {
		case "image", "video", "file":
		case "":
			e.Kind = "file"
		default:
			slog.Warn("gui_tai_lieu: unknown kind, treated as file", "key", e.Key, "kind", e.Kind)
			e.Kind = "file"
		}
		if e.Title == "" {
			e.Title = e.Key
		}
		if _, dup := cat.byKey[e.Key]; dup {
			slog.Warn("gui_tai_lieu: duplicate key skipped", "key", e.Key)
			continue
		}
		if len(cat.entries) >= taiLieuMaxEntries {
			break
		}
		cat.byKey[e.Key] = e
		cat.entries = append(cat.entries, e)
	}
	return cat
}
