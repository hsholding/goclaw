package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// fakeDrive serves a folder "Dự án" holding a PDF, a Google Doc, a video, a
// form and a subfolder with one more file.
type fakeDrive struct {
	*httptest.Server
	downloads atomic.Int32
	pdfMD5    atomic.Value
}

func newFakeDrive(t *testing.T) *fakeDrive {
	t.Helper()
	f := &fakeDrive{}
	f.pdfMD5.Store("aaa")
	items := map[string]map[string]any{
		"1RootFolder": {"id": "1RootFolder", "name": "Dự án", "mimeType": gdrive.MimeFolder},
		"1SubFolder":  {"id": "1SubFolder", "name": "Pháp lý", "mimeType": gdrive.MimeFolder},
		"1PdfFile":    {"id": "1PdfFile", "name": "Bảng giá.pdf", "mimeType": "application/pdf", "size": "11"},
		"1GDoc":       {"id": "1GDoc", "name": "Chính sách", "mimeType": "application/vnd.google-apps.document"},
		"1Video":      {"id": "1Video", "name": "Phim.mp4", "mimeType": "video/mp4", "size": "900000000"},
		"1Form":       {"id": "1Form", "name": "Khảo sát", "mimeType": "application/vnd.google-apps.form"},
		"1Permit":     {"id": "1Permit", "name": "GPXD.pdf", "mimeType": "application/pdf", "size": "6", "md5Checksum": "ppp"},
	}
	children := map[string][]string{
		"1RootFolder": {"1SubFolder", "1PdfFile", "1GDoc", "1Video", "1Form"},
		"1SubFolder":  {"1Permit"},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/files")
		switch {
		case path == "" || path == "/":
			q := r.URL.Query().Get("q")
			parent := strings.Trim(strings.SplitN(q, " ", 2)[0], "'")
			var files []map[string]any
			for _, id := range children[parent] {
				files = append(files, f.item(items[id]))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"files": files})
		case strings.HasSuffix(path, "/export"):
			f.downloads.Add(1)
			_, _ = w.Write([]byte("docx-bytes"))
		case r.URL.Query().Get("alt") == "media":
			f.downloads.Add(1)
			_, _ = w.Write([]byte("pdf-content"))
		default:
			it, ok := items[strings.TrimPrefix(path, "/")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"message":"File not found"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(f.item(it))
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeDrive) item(it map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range it {
		out[k] = v
	}
	if it["id"] == "1PdfFile" {
		out["md5Checksum"] = f.pdfMD5.Load()
	}
	return out
}

func driveTool(t *testing.T, f *fakeDrive) (*DriveReadTool, context.Context, string) {
	t.Helper()
	ws := t.TempDir()
	tool := NewDriveReadTool(ws)
	tool.SetDriveReaderFactory(func(ctx context.Context) ([]*gdrive.Client, error) {
		c, err := gdrive.NewTestClient(ctx, f.Client(), f.URL, f.URL)
		return []*gdrive.Client{c}, err
	})
	return tool, WithToolWorkspace(context.Background(), ws), ws
}

func TestDriveFolderIsDownloadedAndOnlyChangesAreFetchedAgain(t *testing.T) {
	f := newFakeDrive(t)
	tool, ctx, ws := driveTool(t, f)
	link := "https://drive.google.com/drive/folders/1RootFolder?usp=sharing"

	res := tool.Execute(ctx, map[string]any{"action": "download", "link": link})
	if res.IsError {
		t.Fatalf("download: %s", res.ForLLM)
	}
	root := filepath.Join(ws, "dulieu", "drive", "Dự án")
	for _, rel := range []string{"Bảng giá.pdf", "Chính sách.docx", filepath.Join("Pháp lý", "GPXD.pdf")} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("%s was not saved: %v\n%s", rel, err, res.ForLLM)
		}
	}
	for _, want := range []string{"Downloaded 3 file(s)", "Phim.mp4", "include_media", "form cannot be downloaded"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("summary misses %q:\n%s", want, res.ForLLM)
		}
	}
	if got := f.downloads.Load(); got != 3 {
		t.Errorf("downloads = %d, want 3", got)
	}

	// Nothing changed: nothing is fetched. The PDF changes: only it is.
	res = tool.Execute(ctx, map[string]any{"action": "download", "link": link})
	if !strings.Contains(res.ForLLM, "Downloaded 0 file(s)") {
		t.Errorf("second run fetched again:\n%s", res.ForLLM)
	}
	f.pdfMD5.Store("bbb")
	before := f.downloads.Load()
	res = tool.Execute(ctx, map[string]any{"action": "download", "link": link})
	if got := f.downloads.Load() - before; got != 1 { // only the PDF; the Doc kept its modified time
		t.Errorf("fetched %d files after one changed:\n%s", got, res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "Bảng giá.pdf") {
		t.Errorf("the changed PDF was not fetched again:\n%s", res.ForLLM)
	}
}

func TestDriveDownloadStopsAtTheLimitAndResumes(t *testing.T) {
	f := newFakeDrive(t)
	tool, ctx, _ := driveTool(t, f)
	args := map[string]any{"action": "download", "link": "1RootFolder", "max_files": float64(1)}
	res := tool.Execute(ctx, args)
	if !strings.Contains(res.ForLLM, "STOPPED EARLY") || !strings.Contains(res.ForLLM, "Downloaded 1 file(s)") {
		t.Fatalf("got:\n%s", res.ForLLM)
	}
	args["max_files"] = float64(10)
	res = tool.Execute(ctx, args)
	if !strings.Contains(res.ForLLM, "Downloaded 2 file(s)") || !strings.Contains(res.ForLLM, "1 unchanged") {
		t.Fatalf("resume:\n%s", res.ForLLM)
	}
}

func TestDriveListShowsWhatIsThere(t *testing.T) {
	f := newFakeDrive(t)
	tool, ctx, _ := driveTool(t, f)
	res := tool.Execute(ctx, map[string]any{"action": "list", "link": "https://drive.google.com/drive/folders/1RootFolder"})
	for _, want := range []string{"1 folders and 4 files", "[folder] Pháp lý", "saved as .docx", "cannot be downloaded"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("list misses %q:\n%s", want, res.ForLLM)
		}
	}
	if f.downloads.Load() != 0 {
		t.Error("list downloaded something")
	}
}

func TestDriveReadIsOnlyForTheCompanysOwnPeople(t *testing.T) {
	f := newFakeDrive(t)
	tool, ctx, _ := driveTool(t, f)
	ctx = store.WithAgentID(store.WithTenantID(ctx, store.MasterTenantID), uuid.New())
	ctx = store.WithUserID(ctx, "group:zlkhoitam:1")
	asSender := func(p *store.VerifiedPerson) context.Context {
		c := store.WithSenderID(ctx, "1597724360621656952")
		if p != nil {
			c = store.WithVerifiedPerson(c, p)
		}
		return c
	}
	args := map[string]any{"action": "list", "link": "1RootFolder"}
	for name, c := range map[string]context.Context{
		"a stranger":          asSender(nil),
		"a friend (external)": asSender(&store.VerifiedPerson{UserID: "HS0012", ExternalGroup: "ban-be"}),
		"a former colleague":  asSender(&store.VerifiedPerson{UserID: "HS0020", Level: "nghi-viec"}),
	} {
		res := tool.Execute(c, args)
		if !res.IsError || !strings.Contains(res.ForLLM, "only for the company's own staff") {
			t.Errorf("%s was let in: %s", name, res.ForLLM)
		}
	}
	// A salesperson is staff.
	if res := tool.Execute(asSender(&store.VerifiedPerson{UserID: "HS0016", Level: "nhan-vien"}), args); res.IsError {
		t.Fatalf("staff refused: %s", res.ForLLM)
	}
	// A background job has no person behind it.
	if res := tool.Execute(ctx, args); res.IsError {
		t.Fatalf("background run refused: %s", res.ForLLM)
	}
}

func TestDriveReadExplainsMissingAccess(t *testing.T) {
	tool := NewDriveReadTool(t.TempDir())
	tool.SetDriveReaderFactory(func(context.Context) ([]*gdrive.Client, error) { return nil, gdrive.ErrNoReadAccess })
	res := tool.Execute(context.Background(), map[string]any{"action": "list", "link": "1RootFolder"})
	if !res.IsError || !strings.Contains(res.ForLLM, "connect Google Drive again") {
		t.Errorf("got %q", res.ForLLM)
	}
	f := newFakeDrive(t)
	tool, ctx, _ := driveTool(t, f)
	res = tool.Execute(ctx, map[string]any{"action": "list", "link": "1MissingMissing"})
	if !res.IsError || !strings.Contains(res.ForLLM, "could not be opened") {
		t.Errorf("got %q", res.ForLLM)
	}
	res = tool.Execute(ctx, map[string]any{"action": "list", "link": "https://example.com/x"})
	if !res.IsError {
		t.Error("a non-Drive link was accepted")
	}
}

func TestDriveSafeNameStaysOneSegment(t *testing.T) {
	for in, want := range map[string]string{
		"a/b\\c":  "a-b-c",
		"..":      "id1",
		" .hid ":  "hid",
		"x\x00y":  "x-y",
		"Dự án 1": "Dự án 1",
	} {
		if got := driveSafeName(in, "id1"); got != want {
			t.Errorf("driveSafeName(%q) = %q, want %q", in, got, want)
		}
	}
}
