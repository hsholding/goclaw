// Package gdrive uploads files to Google Drive and hands back a shareable
// link, so a file the bot sends over a chat platform stays downloadable after
// the platform expires its own copy (Zalo deletes attachments after a while).
//
// It talks to the Drive v3 REST API directly over net/http: the only
// dependency is golang.org/x/oauth2 for tokens, which the project already has.
//
// Credentials. Two kinds are supported, and the difference matters:
//
//   - OAuth as a real user (client ID + secret + refresh token). Files are
//     owned by that person's account and count against their Drive quota.
//     This is the only way to UPLOAD with a personal Google account.
//   - A service account key. Service accounts have no storage quota of their
//     own (verified: storageQuota.limit = 0), so they can READ files shared
//     with them but every upload fails with storageQuotaExceeded — unless the
//     target is a Workspace Shared Drive, where storage belongs to the
//     organisation. New rejects an upload-capable client built from a service
//     account without a shared drive, rather than letting it fail later.
package gdrive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Scope needed to create files and share them. drive.file restricts the app
// to files it created itself, so connecting the bot cannot expose the rest of
// the person's Drive.
const Scope = "https://www.googleapis.com/auth/drive.file"

// ScopeReadOnly is enough to read files shared with the credential.
const ScopeReadOnly = "https://www.googleapis.com/auth/drive.readonly"

const (
	defaultAPIBase    = "https://www.googleapis.com/drive/v3"
	defaultUploadBase = "https://www.googleapis.com/upload/drive/v3"
	// uploadChunkSize is the resumable-upload chunk size. Drive requires a
	// multiple of 256 KiB for every chunk except the last.
	uploadChunkSize = 8 << 20
	// multipartMaxSize is the size below which a single-request upload is
	// used instead of a resumable session (one round trip instead of three).
	multipartMaxSize = 4 << 20
	// hashProperty carries the content hash so an identical file is linked
	// again instead of uploaded twice.
	hashProperty = "goclawSHA256"
)

// Config describes how to reach Drive.
type Config struct {
	// OAuth user credentials. Preferred: uploads land in this person's Drive.
	ClientID     string
	ClientSecret string
	RefreshToken string

	// ServiceAccountJSON is an alternative credential. Uploading with it only
	// works into a Shared Drive (set DriveID).
	ServiceAccountJSON []byte

	// FolderID is the parent folder for uploads. Empty means the account root.
	FolderID string
	// DriveID names a Workspace Shared Drive, required for service-account uploads.
	DriveID string

	// Timeout bounds a single API call. Zero means 5 minutes, which has to
	// cover one upload chunk on a slow link.
	Timeout time.Duration

	// apiBase / uploadBase / httpClient are overridden by tests.
	apiBase    string
	uploadBase string
	httpClient *http.Client
}

// Client uploads to and queries Drive.
type Client struct {
	http       *http.Client
	folderID   string
	driveID    string
	apiBase    string
	uploadBase string
	// canUpload is false for a service account outside a Shared Drive.
	canUpload bool
}

// File is the subset of Drive file metadata callers need.
type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"-"`
	// ViewLink opens the file in Drive's viewer (what a person should get).
	ViewLink string `json:"webViewLink"`
	// DownloadLink fetches the bytes directly.
	DownloadLink string `json:"-"`

	SizeRaw json.Number `json:"size"`
	// PermissionIDs is filled by FindByHash; it tells a public copy from a
	// private one.
	PermissionIDs []string `json:"permissionIds"`
}

// anyoneCanView reports whether the file is shared with anyone holding the
// link. Drive gives that permission a fixed ID.
func (f *File) anyoneCanView() bool {
	for _, id := range f.PermissionIDs {
		if id == "anyoneWithLink" || id == "anyone" {
			return true
		}
	}
	return false
}

// New builds a client. It does not call Drive; the first API call verifies
// the credentials.
func New(ctx context.Context, cfg Config) (*Client, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	var (
		httpClient *http.Client
		canUpload  bool
	)
	switch {
	case cfg.httpClient != nil: // tests
		httpClient = cfg.httpClient
		canUpload = cfg.ServiceAccountJSON == nil || cfg.DriveID != ""

	case cfg.RefreshToken != "":
		if cfg.ClientID == "" || cfg.ClientSecret == "" {
			return nil, fmt.Errorf("gdrive: refresh token needs client_id and client_secret")
		}
		oauthCfg := &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     google.Endpoint,
			Scopes:       []string{Scope, ScopeReadOnly},
		}
		// An expired access token makes oauth2 refresh immediately on first use.
		token := &oauth2.Token{RefreshToken: cfg.RefreshToken, Expiry: time.Now().Add(-time.Minute)}
		httpClient = oauth2.NewClient(ctx, oauthCfg.TokenSource(ctx, token))
		canUpload = true

	case len(cfg.ServiceAccountJSON) > 0:
		scope := Scope
		if cfg.DriveID == "" {
			// No shared drive: this credential can only read.
			scope = ScopeReadOnly
		}
		jwtCfg, err := google.JWTConfigFromJSON(cfg.ServiceAccountJSON, scope)
		if err != nil {
			return nil, fmt.Errorf("gdrive: service account key: %w", err)
		}
		httpClient = jwtCfg.Client(ctx)
		canUpload = cfg.DriveID != ""

	default:
		return nil, fmt.Errorf("gdrive: no credentials configured")
	}

	httpClient.Timeout = timeout
	c := &Client{
		http:       httpClient,
		folderID:   cfg.FolderID,
		driveID:    cfg.DriveID,
		apiBase:    cmp(cfg.apiBase, defaultAPIBase),
		uploadBase: cmp(cfg.uploadBase, defaultUploadBase),
		canUpload:  canUpload,
	}
	return c, nil
}

// NewTestClient builds a client that talks to a stand-in Drive API. It exists
// so other packages can test code paths that upload, without credentials.
func NewTestClient(ctx context.Context, httpClient *http.Client, apiBase, uploadBase string) (*Client, error) {
	return New(ctx, Config{httpClient: httpClient, apiBase: apiBase, uploadBase: uploadBase})
}

func cmp(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// CanUpload reports whether this credential can create files.
func (c *Client) CanUpload() bool { return c != nil && c.canUpload }

// UploadOptions tunes a single upload.
type UploadOptions struct {
	// Name shown in Drive. Defaults to the file's base name.
	Name string
	// MimeType of the content. Detected from the extension when empty.
	MimeType string
	// FolderID overrides the client's default parent folder.
	FolderID string
	// Public shares the file as "anyone with the link can view" after upload.
	Public bool
	// Reuse returns the existing file when one with the same content hash is
	// already in Drive, instead of uploading a second copy.
	Reuse bool
}

// UploadFile sends a local file to Drive and returns its metadata. With
// opts.Public the returned ViewLink works for anyone holding it.
func (c *Client) UploadFile(ctx context.Context, path string, opts UploadOptions) (*File, error) {
	if !c.canUpload {
		return nil, fmt.Errorf("gdrive: this credential cannot upload (a service account needs a Shared Drive; use a user account instead)")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("gdrive: read file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("gdrive: %s is a directory", path)
	}

	sum, err := hashFile(path)
	if err != nil {
		return nil, err
	}
	if opts.Reuse {
		if found, err := c.FindByHash(ctx, sum); err == nil && found != nil {
			// The copy found may be private — the media archive keeps
			// unshared copies of the same bytes — and handing out its link
			// would give the person a link they cannot open.
			if opts.Public && !found.anyoneCanView() {
				if err := c.Share(ctx, found.ID); err != nil {
					return found, fmt.Errorf("gdrive: reused %s but sharing failed: %w", found.ID, err)
				}
			}
			return found, nil
		}
		// A failed lookup is not fatal: upload a fresh copy instead.
	}

	name := opts.Name
	if name == "" {
		name = filepath.Base(path)
	}
	mimeType := opts.MimeType
	if mimeType == "" {
		mimeType = mimeFromPath(path)
	}
	parent := opts.FolderID
	if parent == "" {
		parent = c.folderID
	}

	meta := map[string]any{
		"name":          name,
		"mimeType":      mimeType,
		"appProperties": map[string]string{hashProperty: sum},
	}
	if parent != "" {
		meta["parents"] = []string{parent}
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("gdrive: open file: %w", err)
	}
	defer f.Close()

	var file *File
	if info.Size() <= multipartMaxSize {
		file, err = c.uploadMultipart(ctx, meta, mimeType, f)
	} else {
		file, err = c.uploadResumable(ctx, meta, mimeType, f, info.Size())
	}
	if err != nil {
		return nil, err
	}

	if opts.Public {
		if err := c.Share(ctx, file.ID); err != nil {
			// The file exists; report the sharing failure so the caller does
			// not hand out a link that nobody else can open.
			return file, fmt.Errorf("gdrive: uploaded %s but sharing failed: %w", file.ID, err)
		}
	}
	file.finish()
	return file, nil
}

// uploadMultipart sends metadata and content in one request.
func (c *Client) uploadMultipart(ctx context.Context, meta map[string]any, mimeType string, r io.Reader) (*File, error) {
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	const boundary = "goclaw-gdrive-boundary"
	var body bytes.Buffer
	fmt.Fprintf(&body, "--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n%s\r\n", boundary, metaJSON)
	fmt.Fprintf(&body, "--%s\r\nContent-Type: %s\r\n\r\n", boundary, mimeType)
	if _, err := io.Copy(&body, r); err != nil {
		return nil, fmt.Errorf("gdrive: read content: %w", err)
	}
	fmt.Fprintf(&body, "\r\n--%s--\r\n", boundary)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.uploadURL("uploadType=multipart"), &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "multipart/related; boundary="+boundary)
	return c.doFile(req, "upload")
}

// uploadResumable opens an upload session and sends the content in chunks, so
// a large video does not ride on a single long request.
func (c *Client) uploadResumable(ctx context.Context, meta map[string]any, mimeType string, r io.Reader, size int64) (*File, error) {
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.uploadURL("uploadType=resumable"), bytes.NewReader(metaJSON))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Type", mimeType)
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: start upload: %w", err)
	}
	session := resp.Header.Get("Location")
	drainClose(resp)
	if resp.StatusCode != http.StatusOK || session == "" {
		return nil, fmt.Errorf("gdrive: start upload: unexpected response %d", resp.StatusCode)
	}

	buf := make([]byte, uploadChunkSize)
	var sent int64
	for sent < size {
		n, readErr := io.ReadFull(r, buf)
		if n == 0 {
			if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
				break
			}
			return nil, fmt.Errorf("gdrive: read content: %w", readErr)
		}
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return nil, fmt.Errorf("gdrive: read content: %w", readErr)
		}

		chunkReq, err := http.NewRequestWithContext(ctx, http.MethodPut, session, bytes.NewReader(buf[:n]))
		if err != nil {
			return nil, err
		}
		chunkReq.ContentLength = int64(n)
		chunkReq.Header.Set("Content-Range",
			fmt.Sprintf("bytes %d-%d/%d", sent, sent+int64(n)-1, size))

		chunkResp, err := c.http.Do(chunkReq)
		if err != nil {
			return nil, fmt.Errorf("gdrive: upload chunk at %d: %w", sent, err)
		}
		sent += int64(n)

		// 308 means Drive wants the next chunk; 200/201 means it was the last.
		switch chunkResp.StatusCode {
		case 308:
			drainClose(chunkResp)
		case http.StatusOK, http.StatusCreated:
			return parseFile(chunkResp)
		default:
			return nil, apiError(chunkResp, "upload chunk")
		}
	}
	return nil, fmt.Errorf("gdrive: upload ended without a final response after %d bytes", sent)
}

// Share makes a file readable by anyone holding its link.
func (c *Client) Share(ctx context.Context, fileID string) error {
	body, err := json.Marshal(map[string]string{"role": "reader", "type": "anyone"})
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/files/%s/permissions?supportsAllDrives=true", c.apiBase, url.PathEscape(fileID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("gdrive: share: %w", err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return apiError(resp, "share")
	}
	drainClose(resp)
	return nil
}

// FindByHash returns a previously uploaded file with the same content, or
// (nil, nil) when there is none.
func (c *Client) FindByHash(ctx context.Context, sha256Hex string) (*File, error) {
	q := fmt.Sprintf("appProperties has { key='%s' and value='%s' } and trashed=false", hashProperty, sha256Hex)
	params := url.Values{
		"q":                         {q},
		"pageSize":                  {"1"},
		"fields":                    {"files(id,name,size,webViewLink,permissionIds)"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
	}
	if c.driveID != "" {
		params.Set("driveId", c.driveID)
		params.Set("corpora", "drive")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase+"/files?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: search: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp, "search")
	}
	defer drainClose(resp)

	var out struct {
		Files []*File `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("gdrive: parse search result: %w", err)
	}
	if len(out.Files) == 0 {
		return nil, nil
	}
	out.Files[0].finish()
	return out.Files[0], nil
}

// EnsureFolder returns the ID of a folder with the given name under parent,
// creating it when it does not exist. An empty parent means the client's
// default folder, then the account root.
func (c *Client) EnsureFolder(ctx context.Context, name, parent string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("gdrive: folder name is required")
	}
	if parent == "" {
		parent = c.folderID
	}

	q := fmt.Sprintf("name='%s' and mimeType='application/vnd.google-apps.folder' and trashed=false",
		strings.ReplaceAll(name, "'", `\'`))
	if parent != "" {
		q += fmt.Sprintf(" and '%s' in parents", parent)
	}
	params := url.Values{
		"q": {q}, "pageSize": {"1"}, "fields": {"files(id,name)"},
		"supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase+"/files?"+params.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("gdrive: find folder: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", apiError(resp, "find folder")
	}
	var found struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	err = json.NewDecoder(resp.Body).Decode(&found)
	drainClose(resp)
	if err != nil {
		return "", fmt.Errorf("gdrive: parse folder search: %w", err)
	}
	if len(found.Files) > 0 {
		return found.Files[0].ID, nil
	}

	meta := map[string]any{"name": name, "mimeType": "application/vnd.google-apps.folder"}
	if parent != "" {
		meta["parents"] = []string{parent}
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	createReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.apiBase+"/files?supportsAllDrives=true&fields=id", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	createReq.Header.Set("Content-Type", "application/json")
	created, err := c.doFile(createReq, "create folder")
	if err != nil {
		return "", err
	}
	return created.ID, nil
}

// About reports the account the credential belongs to and its storage quota.
// A limit of 0 means the credential owns no storage and cannot upload.
type About struct {
	Email string
	// Limit and Usage are bytes. Limit 0 means "no quota of its own".
	Limit int64
	Usage int64
}

// About fetches the account identity and quota — the cheapest way to check
// that a credential works before trusting it with uploads.
func (c *Client) About(ctx context.Context) (*About, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.apiBase+"/about?fields=user(emailAddress),storageQuota(limit,usage)", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: about: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp, "about")
	}
	defer drainClose(resp)

	var out struct {
		User struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"user"`
		StorageQuota struct {
			Limit json.Number `json:"limit"`
			Usage json.Number `json:"usage"`
		} `json:"storageQuota"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("gdrive: parse about: %w", err)
	}
	limit, _ := out.StorageQuota.Limit.Int64()
	usage, _ := out.StorageQuota.Usage.Int64()
	return &About{Email: out.User.EmailAddress, Limit: limit, Usage: usage}, nil
}

// --- helpers ---

func (c *Client) uploadURL(extra string) string {
	u := c.uploadBase + "/files?supportsAllDrives=true&fields=id,name,size,webViewLink"
	if extra != "" {
		u += "&" + extra
	}
	return u
}

// doFile runs a request whose response body is a Drive file resource.
func (c *Client) doFile(req *http.Request, op string) (*File, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gdrive: %s: %w", op, err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, apiError(resp, op)
	}
	return parseFile(resp)
}

func parseFile(resp *http.Response) (*File, error) {
	defer drainClose(resp)
	var f File
	if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
		return nil, fmt.Errorf("gdrive: parse file: %w", err)
	}
	if f.ID == "" {
		return nil, fmt.Errorf("gdrive: response carried no file id")
	}
	f.finish()
	return &f, nil
}

// finish fills the derived fields Drive does not return directly.
func (f *File) finish() {
	if f.SizeRaw != "" {
		f.Size, _ = f.SizeRaw.Int64()
	}
	if f.ViewLink == "" {
		f.ViewLink = "https://drive.google.com/file/d/" + f.ID + "/view"
	}
	f.DownloadLink = "https://drive.google.com/uc?export=download&id=" + f.ID
}

// IsAuthExpired reports whether err means the stored Google authorisation is
// no longer valid — the person revoked it, changed their password, or the
// consent screen is still in "Testing" mode, where Google expires refresh
// tokens after seven days. The cure is always the same: connect again.
func IsAuthExpired(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "token expired") ||
		strings.Contains(msg, "Token has been expired or revoked")
}

// apiError turns a failed response into an error carrying Drive's own message,
// which is what distinguishes "out of quota" from "no permission".
func apiError(resp *http.Response, op string) error {
	defer drainClose(resp)
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	msg := strings.TrimSpace(string(body))
	reason := ""
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
		msg = parsed.Error.Message
		if len(parsed.Error.Errors) > 0 {
			reason = parsed.Error.Errors[0].Reason
		}
	}
	if reason == "storageQuotaExceeded" {
		return fmt.Errorf("gdrive: %s: the Drive account is out of storage (%s)", op, msg)
	}
	return fmt.Errorf("gdrive: %s: HTTP %d: %s", op, resp.StatusCode, msg)
}

// drainClose releases the connection for reuse.
func drainClose(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	_ = resp.Body.Close()
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("gdrive: hash file: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("gdrive: hash file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// mimeFromPath guesses a content type from the extension, falling back to a
// generic one so Drive still accepts the upload.
func mimeFromPath(path string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); t != "" {
		return strings.SplitN(t, ";", 2)[0]
	}
	return "application/octet-stream"
}
