package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const (
	driveReadToolName   = "drive_read"
	driveInboxDir       = "dulieu/drive"
	driveManifestFile   = ".drive-manifest.json"
	driveDefaultFiles   = 100
	driveMaxFiles       = 500
	driveMaxDepth       = 6
	driveDefaultFileMB  = 100
	driveMaxFileMB      = 300
	driveMaxTotalBytes  = 2 << 30
	driveTimeBudget     = 8 * time.Minute
	driveListShown      = 80
	driveDownloadsShown = 40
)

// DriveReaderFactory returns the clients that may read Drive links, in the
// order to try them (see gdrive.Readers). Built per call, so connecting or
// reconnecting an account takes effect without a restart.
type DriveReaderFactory func(ctx context.Context) ([]*gdrive.Client, error)

// DriveReadAware tools receive the reader factory after construction.
type DriveReadAware interface {
	SetDriveReaderFactory(DriveReaderFactory)
}

// DriveReadTool lists and downloads what a Google Drive link points at, so a
// folder somebody shares can be read without them sending every file.
//
// Who may use it: the company's current people (store.CheckInternalStaff).
// The connected account is the company's shared Drive account, so what it can
// see is meant for staff; people filed as external, strangers and former
// colleagues are refused. Background jobs, which have no person behind them,
// may. The tool only lists and downloads: it never changes or deletes a file
// in Drive.
//
// Files land in the workspace under dulieu/drive/. A manifest there records
// what was fetched, so asking again only fetches what changed and a download
// cut short by a limit resumes where it stopped.
type DriveReadTool struct {
	workspace string
	readers   DriveReaderFactory
	now       func() time.Time
}

func NewDriveReadTool(workspace string) *DriveReadTool {
	return &DriveReadTool{workspace: workspace, now: time.Now}
}

func (t *DriveReadTool) SetDriveReaderFactory(f DriveReaderFactory) { t.readers = f }

func (t *DriveReadTool) Name() string { return driveReadToolName }

func (t *DriveReadTool) Description() string {
	return "Read a Google Drive or Google Docs link: list what a folder holds, or download the files into the workspace " +
		"(dulieu/drive/…) so they can be read with read_document. Google Docs become .docx, Sheets .xlsx, Slides .pptx. " +
		"Use it for EVERY drive.google.com / docs.google.com link — never web_fetch or a shell command for those. " +
		"Start with action=list on a folder to see its size, then action=download. Downloading again fetches only what changed."
}

func (t *DriveReadTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type":        "string",
				"enum":        []string{"list", "download"},
				"description": "list: what the link points at (a folder's contents, with sizes). download: save the file, or the folder's files, into the workspace.",
			},
			"link": map[string]any{
				"type":        "string",
				"description": "The Drive / Docs link exactly as sent, or a bare file or folder id.",
			},
			"recursive": map[string]any{
				"type":        "boolean",
				"description": "download of a folder: include subfolders (default true, up to 6 levels).",
			},
			"max_files": map[string]any{
				"type":        "number",
				"description": fmt.Sprintf("download: stop after this many files are fetched (default %d, at most %d). Call again to continue.", driveDefaultFiles, driveMaxFiles),
			},
			"max_file_mb": map[string]any{
				"type":        "number",
				"description": fmt.Sprintf("download: skip files larger than this, in MB (default %d, at most %d).", driveDefaultFileMB, driveMaxFileMB),
			},
			"include_media": map[string]any{
				"type":        "boolean",
				"description": "download: also fetch video and audio files. Off by default — they are listed, not downloaded.",
			},
		},
		"required": []string{"action", "link"},
	}
}

func (t *DriveReadTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.readers == nil {
		return ErrorResult("drive_read: Google Drive is not available on this gateway")
	}
	if err := store.CheckInternalStaff(ctx); err != nil {
		slog.Warn("security.drive_read.denied", "sender", store.SenderIDFromContext(ctx))
		return ErrorResult("fetching from Google Drive is only for the company's own staff, and the system does not recognise this person as one. " +
			"Tell them plainly that you cannot open the link for them; do not retry, and do not try web_fetch or a shell command on the link instead.")
	}
	action := strings.ToLower(strings.TrimSpace(asString(args["action"])))
	if action != "list" && action != "download" {
		return ErrorResult("drive_read: action must be list or download")
	}
	id, resourceKey, ok := gdrive.ParseLink(asString(args["link"]))
	if !ok {
		return ErrorResult("drive_read: that is not a Google Drive or Google Docs link. Say you do not recognise it as one.")
	}

	readers, err := t.readers(ctx)
	switch {
	case errors.Is(err, gdrive.ErrNotConnected):
		return ErrorResult("no Google account is connected to the bot yet. Tell the owner it has to be connected in the dashboard first; do not try other ways.")
	case errors.Is(err, gdrive.ErrNoReadAccess):
		return ErrorResult("Google Drive is connected for uploading only: the bot has not been given permission to read Drive. " +
			"Tell the owner he needs to connect Google Drive again once and allow reading files; do not try web_fetch or shell commands instead.")
	case err != nil:
		return ErrorResult("drive_read: " + err.Error())
	}

	client, item, err := firstReadable(ctx, readers, id, resourceKey)
	if err != nil {
		if errors.Is(err, gdrive.ErrNotFound) {
			return ErrorResult("that file or folder could not be opened: the link is wrong, or the Google account connected to the bot has no access to it. " +
				"Ask the owner to check the link, or to share it with the connected account, then try again.")
		}
		if gdrive.IsAuthExpired(err) {
			return ErrorResult("the Google authorisation has expired. Tell the owner to connect Google Drive again in the dashboard.")
		}
		return ErrorResult("drive_read: " + err.Error())
	}

	if action == "list" {
		return t.list(ctx, client, item)
	}
	return t.download(ctx, client, item, args)
}

// firstReadable returns the first reader that can open the id.
func firstReadable(ctx context.Context, readers []*gdrive.Client, id, resourceKey string) (*gdrive.Client, *gdrive.Item, error) {
	var lastErr error
	for _, c := range readers {
		item, err := c.Get(ctx, id, resourceKey)
		if err == nil {
			if item.ResourceKey == "" {
				item.ResourceKey = resourceKey
			}
			return c, item, nil
		}
		lastErr = err
		if !errors.Is(err, gdrive.ErrNotFound) && !strings.Contains(err.Error(), "HTTP 403") {
			return nil, nil, err
		}
	}
	return nil, nil, lastErr
}

func (t *DriveReadTool) list(ctx context.Context, c *gdrive.Client, item *gdrive.Item) *Result {
	var b strings.Builder
	if !item.IsFolder() {
		fmt.Fprintf(&b, "A single file: %s\n", describeDriveItem(item))
		b.WriteString("To read it: drive_read action=download with the same link, then read_document on the saved file.\n")
		return NewResult(b.String())
	}
	children, truncated, err := c.List(ctx, item.ID, item.ResourceKey)
	if err != nil {
		return ErrorResult("drive_read: " + err.Error())
	}
	folders, files, bytes := 0, 0, int64(0)
	for i := range children {
		if children[i].IsFolder() {
			folders++
		} else {
			files++
			bytes += children[i].Size()
		}
	}
	fmt.Fprintf(&b, "Folder %q: %d folders and %d files directly inside (%s, not counting subfolders).\n",
		item.Name, folders, files, humanBytes(bytes))
	if truncated {
		b.WriteString("The folder holds more items than one listing returns; only the first ones are counted.\n")
	}
	for i := range children {
		if i == driveListShown {
			fmt.Fprintf(&b, "… and %d more.\n", len(children)-driveListShown)
			break
		}
		if children[i].IsFolder() {
			fmt.Fprintf(&b, "- [folder] %s\n", children[i].Name)
			continue
		}
		fmt.Fprintf(&b, "- %s\n", describeDriveItem(&children[i]))
	}
	b.WriteString("To fetch: drive_read action=download with the same link (subfolders included). Tell the person how much there is before a large download.\n")
	return NewResult(b.String())
}

func describeDriveItem(it *gdrive.Item) string {
	parts := []string{it.Name}
	export, ok := it.Downloadable()
	switch {
	case !ok:
		parts = append(parts, "cannot be downloaded ("+strings.TrimPrefix(it.MimeType, "application/vnd.google-apps.")+")")
	case export != nil:
		parts = append(parts, "Google "+strings.TrimPrefix(it.MimeType, "application/vnd.google-apps.")+", saved as "+export.Ext)
	default:
		parts = append(parts, humanBytes(it.Size()))
	}
	if len(it.ModifiedTime) >= 10 {
		parts = append(parts, "changed "+it.ModifiedTime[:10])
	}
	return strings.Join(parts, " · ")
}

// --- download ---

type driveManifestEntry struct {
	Path    string `json:"path"` // relative to the download root
	Version string `json:"version"`
}

type driveRun struct {
	ctx          context.Context
	client       *gdrive.Client
	root         string // absolute folder files are saved under
	workspace    string
	manifest     map[string]driveManifestEntry
	usedPaths    map[string]string // relative path → drive id, this run and earlier ones
	maxFiles     int
	maxFileBytes int64
	includeMedia bool
	deadline     time.Time
	now          func() time.Time

	fetched    []string
	fetchedB   int64
	unchanged  int
	skipped    []string
	failed     []string
	stopReason string
}

func (t *DriveReadTool) download(ctx context.Context, c *gdrive.Client, item *gdrive.Item, args map[string]any) *Result {
	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		workspace = t.workspace
	}
	if workspace == "" {
		return ErrorResult("drive_read: no workspace to save files in")
	}

	maxFiles := driveDefaultFiles
	if n, ok := akNumber(args["max_files"]); ok && n >= 1 {
		maxFiles = min(int(n), driveMaxFiles)
	}
	fileMB := driveDefaultFileMB
	if n, ok := akNumber(args["max_file_mb"]); ok && n >= 1 {
		fileMB = min(int(n), driveMaxFileMB)
	}
	recursive := true
	if v, ok := args["recursive"].(bool); ok {
		recursive = v
	}

	inbox := filepath.Join(workspace, filepath.FromSlash(driveInboxDir))
	root := inbox
	if item.IsFolder() {
		root = filepath.Join(inbox, driveSafeName(item.Name, item.ID))
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return ErrorResult("drive_read: cannot create " + driveInboxDir + ": " + err.Error())
	}

	run := &driveRun{
		ctx: ctx, client: c, root: root, workspace: workspace,
		manifest: loadDriveManifest(root), usedPaths: map[string]string{},
		maxFiles: maxFiles, maxFileBytes: int64(fileMB) << 20,
		includeMedia: asBool(args["include_media"]),
		deadline:     t.now().Add(driveTimeBudget), now: t.now,
	}
	for id, e := range run.manifest {
		run.usedPaths[e.Path] = id
	}

	if item.IsFolder() {
		run.walk(item, "", 0, recursive)
	} else {
		run.fetch(item, "")
	}
	if err := saveDriveManifest(root, run.manifest); err != nil {
		slog.Warn("drive_read: manifest not saved", "error", err)
	}
	slog.Info("drive_read.download", "item", item.ID, "fetched", len(run.fetched), "unchanged", run.unchanged,
		"skipped", len(run.skipped), "failed", len(run.failed), "bytes", run.fetchedB, "stopped", run.stopReason)
	return NewResult(run.summary(item))
}

func (r *driveRun) stop() bool {
	switch {
	case r.stopReason != "":
	case r.ctx.Err() != nil:
		r.stopReason = "the request was cancelled"
	case len(r.fetched) >= r.maxFiles:
		r.stopReason = fmt.Sprintf("reached max_files=%d", r.maxFiles)
	case r.fetchedB >= driveMaxTotalBytes:
		r.stopReason = "reached " + humanBytes(driveMaxTotalBytes) + " for one call"
	case r.now().After(r.deadline):
		r.stopReason = "ran for " + driveTimeBudget.String()
	}
	return r.stopReason != ""
}

func (r *driveRun) walk(folder *gdrive.Item, rel string, depth int, recursive bool) {
	if r.stop() {
		return
	}
	children, truncated, err := r.client.List(r.ctx, folder.ID, folder.ResourceKey)
	if err != nil {
		r.failed = append(r.failed, displayPath(rel, folder.Name)+": could not list ("+err.Error()+")")
		return
	}
	if truncated {
		r.skipped = append(r.skipped, displayPath(rel, folder.Name)+": holds more items than one listing returns; only the first were read")
	}
	var subfolders []*gdrive.Item
	for i := range children {
		if children[i].IsFolder() {
			subfolders = append(subfolders, &children[i])
			continue
		}
		if r.stop() {
			return
		}
		r.fetch(&children[i], rel)
	}
	for _, sub := range subfolders {
		subRel := filepath.Join(rel, driveSafeName(sub.Name, sub.ID))
		switch {
		case !recursive:
			r.skipped = append(r.skipped, displayPath(rel, sub.Name)+"/: subfolder (recursive=false)")
		case depth+1 >= driveMaxDepth:
			r.skipped = append(r.skipped, displayPath(rel, sub.Name)+"/: deeper than "+fmt.Sprint(driveMaxDepth)+" levels")
		default:
			r.walk(sub, subRel, depth+1, recursive)
		}
		if r.stopReason != "" {
			return
		}
	}
}

func (r *driveRun) fetch(it *gdrive.Item, rel string) {
	shown := displayPath(rel, it.Name)
	export, ok := it.Downloadable()
	if !ok {
		r.skipped = append(r.skipped, shown+": "+strings.TrimPrefix(it.MimeType, "application/vnd.google-apps.")+" cannot be downloaded")
		return
	}
	if !r.includeMedia && (strings.HasPrefix(it.MimeType, "video/") || strings.HasPrefix(it.MimeType, "audio/")) {
		r.skipped = append(r.skipped, shown+": "+strings.SplitN(it.MimeType, "/", 2)[0]+", "+humanBytes(it.Size())+" — not downloaded (include_media=true to fetch)")
		return
	}
	if it.Size() > r.maxFileBytes {
		r.skipped = append(r.skipped, fmt.Sprintf("%s: %s, larger than %s", shown, humanBytes(it.Size()), humanBytes(r.maxFileBytes)))
		return
	}

	name := driveSafeName(it.Name, it.ID)
	if export != nil && !strings.EqualFold(filepath.Ext(name), export.Ext) {
		name += export.Ext
	}
	relPath := r.pathFor(it.ID, filepath.Join(rel, name))
	abs := filepath.Join(r.root, relPath)

	if prev, ok := r.manifest[it.ID]; ok && prev.Version == it.Version() && prev.Path == relPath {
		if st, err := os.Stat(abs); err == nil && st.Mode().IsRegular() {
			r.unchanged++
			return
		}
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		r.failed = append(r.failed, shown+": "+err.Error())
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".drive-*")
	if err != nil {
		r.failed = append(r.failed, shown+": "+err.Error())
		return
	}
	n, err := r.client.Download(r.ctx, it, export, tmp, r.maxFileBytes)
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		// CreateTemp makes the file private; a saved document is an
		// ordinary workspace file like any other.
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), abs)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		switch {
		case errors.Is(err, gdrive.ErrTooLarge):
			r.skipped = append(r.skipped, shown+": larger than "+humanBytes(r.maxFileBytes))
		case strings.Contains(err.Error(), "exportSizeLimitExceeded"):
			r.skipped = append(r.skipped, shown+": Google will not export a document this large (10 MB limit); ask for it to be downloaded by hand")
		default:
			r.failed = append(r.failed, shown+": "+err.Error())
		}
		return
	}
	r.manifest[it.ID] = driveManifestEntry{Path: relPath, Version: it.Version()}
	r.fetched = append(r.fetched, fmt.Sprintf("%s (%s)", r.workspaceRel(abs), humanBytes(n)))
	r.fetchedB += n
}

// pathFor keeps a file at the path it had before, and gives a new one a path
// no other file of this download holds.
func (r *driveRun) pathFor(id, want string) string {
	if prev, ok := r.manifest[id]; ok && filepath.Dir(prev.Path) == filepath.Dir(want) {
		return prev.Path
	}
	path := want
	ext := filepath.Ext(want)
	base := strings.TrimSuffix(want, ext)
	for n := 2; ; n++ {
		owner, taken := r.usedPaths[path]
		if !taken || owner == id {
			break
		}
		path = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	r.usedPaths[path] = id
	return path
}

func (r *driveRun) workspaceRel(abs string) string {
	if rel, err := filepath.Rel(r.workspace, abs); err == nil {
		return filepath.ToSlash(rel)
	}
	return abs
}

func (r *driveRun) summary(item *gdrive.Item) string {
	var b strings.Builder
	where := r.workspaceRel(r.root) + "/"
	if item.IsFolder() {
		fmt.Fprintf(&b, "Folder %q → saved under %s\n", item.Name, where)
	} else {
		fmt.Fprintf(&b, "File %q → saved under %s\n", item.Name, where)
	}
	fmt.Fprintf(&b, "Downloaded %d file(s) (%s); %d unchanged since the last download; %d skipped; %d failed.\n",
		len(r.fetched), humanBytes(r.fetchedB), r.unchanged, len(r.skipped), len(r.failed))
	writeCapped(&b, "New or changed:", r.fetched, driveDownloadsShown)
	writeCapped(&b, "Skipped:", r.skipped, 25)
	writeCapped(&b, "Failed:", r.failed, 15)
	if r.stopReason != "" {
		fmt.Fprintf(&b, "\nSTOPPED EARLY: %s. Call drive_read action=download with the same link again to continue — files already saved are not fetched twice.\n", r.stopReason)
	}
	b.WriteString("\nNext: read the saved files one at a time with read_document (or read_file for text), following the ingest skill. " +
		"Do not paste their contents back in full.\n")
	return b.String()
}

func writeCapped(b *strings.Builder, title string, lines []string, limit int) {
	if len(lines) == 0 {
		return
	}
	b.WriteString("\n" + title + "\n")
	for i, l := range lines {
		if i == limit {
			fmt.Fprintf(b, "… and %d more.\n", len(lines)-limit)
			return
		}
		b.WriteString("- " + l + "\n")
	}
}

func displayPath(rel, name string) string {
	if rel == "" {
		return name
	}
	return filepath.ToSlash(rel) + "/" + name
}

func loadDriveManifest(root string) map[string]driveManifestEntry {
	m := map[string]driveManifestEntry{}
	data, err := os.ReadFile(filepath.Join(root, driveManifestFile))
	if err != nil {
		return m
	}
	if json.Unmarshal(data, &m) != nil {
		return map[string]driveManifestEntry{}
	}
	// A manifest path is relative and stays inside the root; anything else
	// is ignored rather than trusted.
	for id, e := range m {
		clean := filepath.Clean(e.Path)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			delete(m, id)
		}
	}
	return m
}

func saveDriveManifest(root string, m map[string]driveManifestEntry) error {
	data, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(root, driveManifestFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(root, driveManifestFile))
}

// driveSafeName turns a Drive name into one path segment: no separators, no
// control characters, no leading dots, at most 150 bytes. An empty result
// falls back to the id.
func driveSafeName(name, id string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == 0:
			return '-'
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, name)
	cleaned = strings.TrimLeft(strings.TrimSpace(cleaned), ".")
	cleaned = strings.TrimSpace(cleaned)
	for len(cleaned) > 150 {
		_, size := utf8.DecodeLastRuneInString(cleaned)
		cleaned = cleaned[:len(cleaned)-size]
	}
	if cleaned == "" {
		return id
	}
	return cleaned
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
