package gdrive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDrive is a stand-in for the Drive v3 API: it records what the client
// sent and answers like Google does, including the resumable-upload dance.
type fakeDrive struct {
	t        *testing.T
	srv      *httptest.Server
	requests []recorded
	// files returned by a search, keyed by the q parameter substring to match.
	searchHits map[string][]map[string]any
	// uploadFail, when set, is returned instead of accepting an upload.
	uploadFail *apiFailure
	chunks     [][]byte
}

type recorded struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
	CType  string
	Range  string
}

type apiFailure struct {
	status  int
	reason  string
	message string
}

func newFakeDrive(t *testing.T) (*fakeDrive, *Client) {
	t.Helper()
	f := &fakeDrive{t: t, searchHits: map[string][]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)

	c, err := New(context.Background(), Config{
		httpClient: f.srv.Client(),
		apiBase:    f.srv.URL + "/drive/v3",
		uploadBase: f.srv.URL + "/upload/drive/v3",
		FolderID:   "folder-root",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeDrive) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, recorded{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(),
		Body: body, CType: r.Header.Get("Content-Type"), Range: r.Header.Get("Content-Range"),
	})
	w.Header().Set("Content-Type", "application/json")

	switch {
	// Resumable session start.
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/upload/") && r.URL.Query().Get("uploadType") == "resumable":
		if f.uploadFail != nil {
			f.writeFailure(w)
			return
		}
		w.Header().Set("Location", f.srv.URL+"/resumable-session")
		w.WriteHeader(http.StatusOK)

	// Resumable chunk.
	case r.Method == http.MethodPut && r.URL.Path == "/resumable-session":
		f.chunks = append(f.chunks, body)
		total := strings.SplitN(r.Header.Get("Content-Range"), "/", 2)
		done := false
		if len(total) == 2 {
			var sent int
			for _, c := range f.chunks {
				sent += len(c)
			}
			done = fmt.Sprint(sent) == total[1]
		}
		if !done {
			w.WriteHeader(308)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "file-big", "name": "big.mp4", "size": total[1]})

	// Multipart upload.
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/upload/"):
		if f.uploadFail != nil {
			f.writeFailure(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "file-small", "name": "note.txt", "size": "5"})

	// Permissions.
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/permissions"):
		writeJSON(w, http.StatusOK, map[string]any{"id": "perm-1"})

	// Search / list.
	case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/files":
		q := r.URL.Query().Get("q")
		for needle, hits := range f.searchHits {
			if strings.Contains(q, needle) {
				writeJSON(w, http.StatusOK, map[string]any{"files": hits})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"files": []any{}})

	// Create (folder).
	case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
		writeJSON(w, http.StatusOK, map[string]any{"id": "folder-new", "name": "created"})

	case r.URL.Path == "/drive/v3/about":
		writeJSON(w, http.StatusOK, map[string]any{
			"user":         map[string]any{"emailAddress": "anh@example.com"},
			"storageQuota": map[string]any{"limit": "5497558138880", "usage": "1024"},
		})

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeDrive) writeFailure(w http.ResponseWriter) {
	writeJSON(w, f.uploadFail.status, map[string]any{"error": map[string]any{
		"message": f.uploadFail.message,
		"errors":  []any{map[string]any{"reason": f.uploadFail.reason}},
	}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeDrive) find(method, pathSubstr string) *recorded {
	for i := range f.requests {
		if f.requests[i].Method == method && strings.Contains(f.requests[i].Path, pathSubstr) {
			return &f.requests[i]
		}
	}
	return nil
}

func writeTemp(t *testing.T, name string, size int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	data := make([]byte, size)
	for i := range data {
		data[i] = byte('a' + i%26)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUploadSmallFileGoesInOneRequest(t *testing.T) {
	f, c := newFakeDrive(t)
	path := writeTemp(t, "note.txt", 5)

	file, err := c.UploadFile(context.Background(), path, UploadOptions{Public: true})
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != "file-small" || file.Size != 5 {
		t.Fatalf("file = %+v", file)
	}
	// Links a person can use.
	if file.ViewLink != "https://drive.google.com/file/d/file-small/view" {
		t.Errorf("view link = %q", file.ViewLink)
	}
	if file.DownloadLink != "https://drive.google.com/uc?export=download&id=file-small" {
		t.Errorf("download link = %q", file.DownloadLink)
	}

	up := f.find(http.MethodPost, "/upload/")
	if up == nil || up.Query.Get("uploadType") != "multipart" {
		t.Fatalf("expected one multipart upload, got %+v", f.requests)
	}
	if !strings.HasPrefix(up.CType, "multipart/related") {
		t.Errorf("content type = %q", up.CType)
	}
	body := string(up.Body)
	if !strings.Contains(body, `"name":"note.txt"`) || !strings.Contains(body, `"parents":["folder-root"]`) {
		t.Errorf("metadata missing from body: %s", body[:min(300, len(body))])
	}
	if !strings.Contains(body, hashProperty) {
		t.Error("content hash not recorded on the file")
	}
	if !strings.Contains(body, "abcde") {
		t.Error("file content not sent")
	}
	// Sharing happened.
	if f.find(http.MethodPost, "/permissions") == nil {
		t.Error("public upload did not share the file")
	}
}

func TestUploadLargeFileIsChunked(t *testing.T) {
	f, c := newFakeDrive(t)
	size := uploadChunkSize + 1024 // forces two chunks
	path := writeTemp(t, "big.mp4", size)

	file, err := c.UploadFile(context.Background(), path, UploadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != "file-big" {
		t.Fatalf("file = %+v", file)
	}
	if len(f.chunks) != 2 {
		t.Fatalf("want 2 chunks, got %d", len(f.chunks))
	}
	if len(f.chunks[0]) != uploadChunkSize || len(f.chunks[1]) != 1024 {
		t.Errorf("chunk sizes = %d, %d", len(f.chunks[0]), len(f.chunks[1]))
	}
	// Content-Range must describe each chunk's position in the whole file.
	var ranges []string
	for _, r := range f.requests {
		if r.Range != "" {
			ranges = append(ranges, r.Range)
		}
	}
	want := []string{
		fmt.Sprintf("bytes 0-%d/%d", uploadChunkSize-1, size),
		fmt.Sprintf("bytes %d-%d/%d", uploadChunkSize, size-1, size),
	}
	if strings.Join(ranges, " | ") != strings.Join(want, " | ") {
		t.Errorf("content ranges = %v, want %v", ranges, want)
	}
	// Reassembled bytes must equal the original file.
	original, _ := os.ReadFile(path)
	var joined []byte
	for _, c := range f.chunks {
		joined = append(joined, c...)
	}
	if string(joined) != string(original) {
		t.Error("uploaded bytes differ from the file on disk")
	}
	// No sharing was requested.
	if f.find(http.MethodPost, "/permissions") != nil {
		t.Error("file was shared without Public being set")
	}
}

func TestUploadReusesAnIdenticalFile(t *testing.T) {
	f, c := newFakeDrive(t)
	path := writeTemp(t, "note.txt", 5)
	f.searchHits[hashProperty] = []map[string]any{{
		"id": "already-there", "name": "note.txt", "size": "5",
		"webViewLink": "https://drive.google.com/file/d/already-there/view",
	}}

	file, err := c.UploadFile(context.Background(), path, UploadOptions{Reuse: true})
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != "already-there" {
		t.Fatalf("file = %+v", file)
	}
	if f.find(http.MethodPost, "/upload/") != nil {
		t.Error("an identical file was uploaded a second time")
	}
	if f.find(http.MethodPost, "/permissions") != nil {
		t.Error("a reused file was shared without Public being set")
	}

	// Without Reuse the same file is uploaded again.
	if _, err := c.UploadFile(context.Background(), path, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if f.find(http.MethodPost, "/upload/") == nil {
		t.Error("upload skipped even though Reuse was off")
	}
}

// The media archive stores private copies, so the copy a public upload finds
// by hash may be one nobody else can open. It must be shared before its link
// is handed out — and a copy that is already public must not be shared again.
func TestUploadReuseSharesAPrivateCopyOnlyWhenPublicIsAsked(t *testing.T) {
	cases := []struct {
		name      string
		perms     []string
		wantShare bool
	}{
		{"private archive copy", nil, true},
		{"private copy with owner permission", []string{"12345678901234567890"}, true},
		{"already public", []string{"12345678901234567890", "anyoneWithLink"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFakeDrive(t)
			path := writeTemp(t, "note.txt", 5)
			hit := map[string]any{"id": "already-there", "name": "note.txt", "size": "5"}
			if tc.perms != nil {
				hit["permissionIds"] = tc.perms
			}
			f.searchHits[hashProperty] = []map[string]any{hit}

			file, err := c.UploadFile(context.Background(), path, UploadOptions{Public: true, Reuse: true})
			if err != nil {
				t.Fatal(err)
			}
			if file.ID != "already-there" {
				t.Fatalf("file = %+v", file)
			}
			if f.find(http.MethodPost, "/upload/") != nil {
				t.Error("an identical file was uploaded a second time")
			}
			share := f.find(http.MethodPost, "/permissions")
			if tc.wantShare && (share == nil || !strings.Contains(share.Path, "/files/already-there/")) {
				t.Errorf("reused private copy was not shared; requests = %+v", f.requests)
			}
			if !tc.wantShare && share != nil {
				t.Error("an already public copy was shared again")
			}
		})
	}
}

func TestUploadReportsOutOfStorageClearly(t *testing.T) {
	f, c := newFakeDrive(t)
	f.uploadFail = &apiFailure{status: 403, reason: "storageQuotaExceeded",
		message: "Service Accounts do not have storage quota."}
	path := writeTemp(t, "note.txt", 5)

	_, err := c.UploadFile(context.Background(), path, UploadOptions{})
	if err == nil || !strings.Contains(err.Error(), "out of storage") {
		t.Fatalf("error = %v, want a clear out-of-storage message", err)
	}
}

func TestServiceAccountWithoutSharedDriveCannotUpload(t *testing.T) {
	// A key with no Shared Drive: New must not pretend uploads will work.
	key := []byte(`{"type":"service_account","client_email":"x@y.iam.gserviceaccount.com",` +
		`"private_key":"-----BEGIN PRIVATE KEY-----\nMIIBOgIBAAJBAKj34GkxFhD90vcNLYLInFEX6Ppy1tPf9Cnzj4p4WGeKLs1Pt8Qu\nKUpRKfFLfRYC9AIKjbJTWit+CqvjWYzvQwECAwEAAQJAIJLixBy2qpFoS4DSmoEm\no3qGy0t6z09AIJtH+5OeRV1be+N4cDYJKffGzDa88vQENZiRm0GRq6a+HPGQMd2k\nTQIhAKMSvzIBnni7ot/OSie2TmJLY4SwTQAevXysE2RbFDYdAiEBCUEaRQnMnbp7\n9mxDXDf6AU0cN/RPBjb9qSHDcWZHGzUCIG2Es59z8ugGrDY+pxLQnwfotadxd+Uy\nv/Ow5T0q5gIJAiEAyS4RaI9YG8EWx/2w0T67ZUVAw8eOMB6BIUg0Xcu+3okCIBOs\n/5OiPgoTdSy7bcF9IGpSE8ZgGKzgYQVZeN97YE00\n-----END PRIVATE KEY-----\n"}`)
	c, err := New(context.Background(), Config{ServiceAccountJSON: key})
	if err != nil {
		t.Fatal(err)
	}
	if c.CanUpload() {
		t.Fatal("a service account without a Shared Drive must not claim upload capability")
	}
	_, err = c.UploadFile(context.Background(), writeTemp(t, "a.txt", 3), UploadOptions{})
	if err == nil || !strings.Contains(err.Error(), "cannot upload") {
		t.Errorf("error = %v", err)
	}

	withDrive, err := New(context.Background(), Config{ServiceAccountJSON: key, DriveID: "shared-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !withDrive.CanUpload() {
		t.Error("a service account WITH a Shared Drive should be able to upload")
	}
}

func TestEnsureFolderFindsThenCreates(t *testing.T) {
	f, c := newFakeDrive(t)
	f.searchHits["name='Khach hang'"] = []map[string]any{{"id": "folder-existing"}}

	id, err := c.EnsureFolder(context.Background(), "Khach hang", "")
	if err != nil || id != "folder-existing" {
		t.Fatalf("existing folder: %q %v", id, err)
	}
	if f.find(http.MethodPost, "/drive/v3/files") != nil {
		t.Error("an existing folder must not be created again")
	}

	id, err = c.EnsureFolder(context.Background(), "Moi", "")
	if err != nil || id != "folder-new" {
		t.Fatalf("new folder: %q %v", id, err)
	}
	create := f.find(http.MethodPost, "/drive/v3/files")
	if create == nil || !strings.Contains(string(create.Body), "application/vnd.google-apps.folder") {
		t.Errorf("folder create request = %+v", create)
	}
}

func TestAboutReportsQuota(t *testing.T) {
	_, c := newFakeDrive(t)
	about, err := c.About(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if about.Email != "anh@example.com" || about.Limit != 5497558138880 || about.Usage != 1024 {
		t.Fatalf("about = %+v", about)
	}
}

func TestNewRejectsIncompleteCredentials(t *testing.T) {
	for name, cfg := range map[string]Config{
		"nothing":              {},
		"token without app":    {RefreshToken: "r"},
		"token without secret": {RefreshToken: "r", ClientID: "id"},
	} {
		if _, err := New(context.Background(), cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestMimeFromPath(t *testing.T) {
	for path, want := range map[string]string{
		"a.pdf": "application/pdf", "b.PNG": "image/png", "c.unknownext": "application/octet-stream",
	} {
		if got := mimeFromPath(path); got != want {
			t.Errorf("mimeFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestIsAuthExpired(t *testing.T) {
	for msg, want := range map[string]bool{
		"oauth2: cannot fetch token: 400 Bad Request\\nResponse: {\"error\":\"invalid_grant\"}": true,
		"Token has been expired or revoked.":                                                    true,
		"gdrive: upload: HTTP 403: storageQuotaExceeded":                                        false,
		"dial tcp: lookup www.googleapis.com: no such host":                                     false,
	} {
		if got := IsAuthExpired(fmt.Errorf("%s", msg)); got != want {
			t.Errorf("IsAuthExpired(%q) = %v, want %v", msg, got, want)
		}
	}
	if IsAuthExpired(nil) {
		t.Error("nil must not look like an expired authorisation")
	}
}
