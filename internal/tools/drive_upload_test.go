package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
)

// fakeDriveAPI answers the few Drive calls the tool makes.
func fakeDriveAPI(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/upload/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "drive-id-1", "name": "bao-gia.pdf", "size": "12"})
		case strings.Contains(r.URL.Path, "/permissions"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "perm"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"files": []any{}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &paths
}

func newDriveTool(t *testing.T, workspace string, factory DriveClientFactory) *DriveUploadTool {
	t.Helper()
	tool := NewDriveUploadTool(workspace, true)
	tool.SetDriveClientFactory(factory)
	return tool
}

func TestDriveUploadReturnsAShareableLink(t *testing.T) {
	srv, calls := fakeDriveAPI(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "bao-gia.pdf"), []byte("hello báo giá"), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := newDriveTool(t, ws, func(ctx context.Context) (*gdrive.Client, error) {
		return gdrive.NewTestClient(ctx, srv.Client(), srv.URL+"/drive/v3", srv.URL+"/upload/drive/v3")
	})

	res := tool.Execute(context.Background(), map[string]any{"path": "bao-gia.pdf"})
	if res.IsError {
		t.Fatalf("upload failed: %s", res.ForLLM)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &out); err != nil {
		t.Fatal(err)
	}
	if out["link"] != "https://drive.google.com/file/d/drive-id-1/view" {
		t.Errorf("link = %v", out["link"])
	}
	if out["download_link"] != "https://drive.google.com/uc?export=download&id=drive-id-1" {
		t.Errorf("download link = %v", out["download_link"])
	}
	// The file must have been shared, otherwise the link opens for nobody.
	shared := false
	for _, c := range *calls {
		if strings.Contains(c, "/permissions") {
			shared = true
		}
	}
	if !shared {
		t.Errorf("file was not shared: %v", *calls)
	}
}

func TestDriveUploadRefusesPathsOutsideTheWorkspace(t *testing.T) {
	srv, _ := fakeDriveAPI(t)
	ws := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := newDriveTool(t, ws, func(ctx context.Context) (*gdrive.Client, error) {
		return gdrive.NewTestClient(ctx, srv.Client(), srv.URL+"/drive/v3", srv.URL+"/upload/drive/v3")
	})

	for name, path := range map[string]string{
		"absolute outside": outside,
		"traversal":        "../../etc/passwd",
		"missing":          "khong-co.pdf",
	} {
		res := tool.Execute(context.Background(), map[string]any{"path": path})
		if !res.IsError {
			t.Errorf("%s: expected refusal, got %s", name, res.ForLLM)
		}
	}
}

func TestDriveUploadExplainsWhenNoAccountIsConnected(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := newDriveTool(t, ws, func(context.Context) (*gdrive.Client, error) {
		return nil, gdrive.ErrNotConnected
	})
	res := tool.Execute(context.Background(), map[string]any{"path": "a.txt"})
	if !res.IsError || !strings.Contains(res.ForLLM, "no Google account is connected") {
		t.Errorf("result = %s", res.ForLLM)
	}

	// With no factory at all the tool is simply unavailable.
	bare := NewDriveUploadTool(ws, true)
	if res := bare.Execute(context.Background(), map[string]any{"path": "a.txt"}); !res.IsError {
		t.Error("expected an error when Drive is not wired")
	}
}
