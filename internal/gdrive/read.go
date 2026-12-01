package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Reading. Uploading needs only drive.file, which keeps the bot away from
// everything it did not create. Reading the folders people hand the bot needs
// more: either drive.readonly granted by the connected account, or a service
// account the folder was shared with. Readers returns whichever of those the
// gateway has, so a caller can try each in turn.

// MimeFolder and MimeShortcut are Drive's own types for a folder and a link
// to another file.
const (
	MimeFolder   = "application/vnd.google-apps.folder"
	MimeShortcut = "application/vnd.google-apps.shortcut"
	googleApps   = "application/vnd.google-apps."
)

// ErrNoReadAccess means a Google account is connected but nothing is allowed
// to read files the bot did not create.
var ErrNoReadAccess = errors.New("gdrive: the connected Google account has not granted read access to Drive — connect it again to grant it")

// ErrNotFound is Drive's 404: the id is wrong, or this credential cannot see it.
var ErrNotFound = errors.New("gdrive: file not found, or not shared with this account")

// Item is a file or folder as listed by Drive.
type Item struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	MimeType     string `json:"mimeType"`
	SizeRaw      string `json:"size"`
	ModifiedTime string `json:"modifiedTime"`
	MD5          string `json:"md5Checksum"`
	ViewLink     string `json:"webViewLink"`
	ResourceKey  string `json:"resourceKey"`
	Shortcut     *struct {
		TargetID       string `json:"targetId"`
		TargetMimeType string `json:"targetMimeType"`
	} `json:"shortcutDetails"`
}

const itemFields = "id,name,mimeType,size,modifiedTime,md5Checksum,webViewLink,resourceKey,shortcutDetails"

// IsFolder reports whether the item is a folder.
func (i *Item) IsFolder() bool { return i.MimeType == MimeFolder }

// Size is the byte size Drive reports; 0 for Google-native documents.
func (i *Item) Size() int64 {
	var n int64
	_, _ = fmt.Sscan(i.SizeRaw, &n)
	return n
}

// Version identifies the content, so an unchanged file is not fetched again.
func (i *Item) Version() string {
	if i.MD5 != "" {
		return "md5:" + i.MD5
	}
	return "mtime:" + i.ModifiedTime
}

// Export is how a Google-native document is turned into a file. Google caps
// an export at 10 MB.
type Export struct {
	MimeType string
	Ext      string
}

var exports = map[string]Export{
	googleApps + "document":     {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"},
	googleApps + "spreadsheet":  {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"},
	googleApps + "presentation": {"application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"},
	googleApps + "drawing":      {"application/pdf", ".pdf"},
}

// Downloadable says whether the item can be saved as a file, and how. A
// Google-native type without an export (forms, sites, maps) cannot.
func (i *Item) Downloadable() (export *Export, ok bool) {
	if !strings.HasPrefix(i.MimeType, googleApps) {
		return nil, true
	}
	if e, found := exports[i.MimeType]; found {
		return &e, true
	}
	return nil, false
}

var (
	linkPathID  = regexp.MustCompile(`/(?:folders|d|file/d|document/d|spreadsheets/d|presentation/d|drawings/d)/([A-Za-z0-9_-]{10,})`)
	bareID      = regexp.MustCompile(`^[A-Za-z0-9_-]{10,}$`)
	googleHosts = []string{"drive.google.com", "docs.google.com"}
)

// ParseLink takes a Drive or Docs link, or a bare id, and returns the id and
// the resource key older shared links carry.
func ParseLink(link string) (id, resourceKey string, ok bool) {
	link = strings.TrimSpace(link)
	if bareID.MatchString(link) {
		return link, "", true
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	known := false
	for _, h := range googleHosts {
		if host == h {
			known = true
		}
	}
	if !known {
		return "", "", false
	}
	resourceKey = u.Query().Get("resourcekey")
	if m := linkPathID.FindStringSubmatch(u.Path); m != nil {
		return m[1], resourceKey, true
	}
	if q := u.Query().Get("id"); bareID.MatchString(q) {
		return q, resourceKey, true
	}
	return "", "", false
}

// Readers returns the clients that can read files the bot did not create, in
// the order to try them: the connected account when it granted read access,
// then a service account files may have been shared with.
func Readers(ctx context.Context, s Settings) ([]*Client, error) {
	var out []*Client
	if s.RefreshToken != "" && s.CanReadAll() {
		c, err := New(ctx, Config{ClientID: s.ClientID, ClientSecret: s.ClientSecret, RefreshToken: s.RefreshToken})
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if s.ServiceAcct != "" {
		c, err := New(ctx, Config{ServiceAccountJSON: []byte(s.ServiceAcct)})
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		if s.Connected() {
			return nil, ErrNoReadAccess
		}
		return nil, ErrNotConnected
	}
	return out, nil
}

// getJSON runs a metadata request. keyedID and resourceKey name the file an
// old shared link's resource key belongs to.
func (c *Client) getJSON(ctx context.Context, path string, params url.Values, keyedID, resourceKey, op string, out any) error {
	params.Set("supportsAllDrives", "true")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase+path+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	setResourceKey(req, keyedID, resourceKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("gdrive: %s: %w", op, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainClose(resp)
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return apiError(resp, op)
	}
	defer drainClose(resp)
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("gdrive: parse %s: %w", op, err)
	}
	return nil
}

// setResourceKey attaches the resource key old shared links need.
func setResourceKey(req *http.Request, id, resourceKey string) {
	if id != "" && resourceKey != "" {
		req.Header.Set("X-Goog-Drive-Resource-Keys", id+"/"+resourceKey)
	}
}

// Get returns one file or folder. A shortcut is followed to its target.
func (c *Client) Get(ctx context.Context, id, resourceKey string) (*Item, error) {
	var it Item
	if err := c.getJSON(ctx, "/files/"+url.PathEscape(id), url.Values{"fields": {itemFields}}, id, resourceKey, "get", &it); err != nil {
		return nil, err
	}
	if it.MimeType == MimeShortcut && it.Shortcut != nil && it.Shortcut.TargetID != "" {
		return c.Get(ctx, it.Shortcut.TargetID, "")
	}
	return &it, nil
}

// maxListed bounds one folder listing; past this the folder is not one a
// chat-driven tool should be walking.
const maxListed = 2000

// List returns the folder's direct children, folders first, then by name.
// The bool is true when the folder held more than maxListed items.
func (c *Client) List(ctx context.Context, folderID, resourceKey string) ([]Item, bool, error) {
	var out []Item
	page := ""
	for {
		params := url.Values{
			"q":                         {fmt.Sprintf("'%s' in parents and trashed=false", strings.ReplaceAll(folderID, "'", ""))},
			"fields":                    {"nextPageToken,files(" + itemFields + ")"},
			"pageSize":                  {"1000"},
			"orderBy":                   {"folder,name"},
			"includeItemsFromAllDrives": {"true"},
		}
		if page != "" {
			params.Set("pageToken", page)
		}
		var resp struct {
			NextPageToken string `json:"nextPageToken"`
			Files         []Item `json:"files"`
		}
		if err := c.getJSON(ctx, "/files", params, folderID, resourceKey, "list", &resp); err != nil {
			return nil, false, err
		}
		out = append(out, resp.Files...)
		if len(out) >= maxListed {
			return out[:maxListed], true, nil
		}
		if resp.NextPageToken == "" {
			return out, false, nil
		}
		page = resp.NextPageToken
	}
}

// ErrTooLarge means a download went past the limit the caller set.
var ErrTooLarge = errors.New("gdrive: file is larger than the limit")

// Download writes the item's bytes to w, exporting a Google-native document
// with export. It stops with ErrTooLarge past maxBytes.
func (c *Client) Download(ctx context.Context, it *Item, export *Export, w io.Writer, maxBytes int64) (int64, error) {
	var u string
	if export != nil {
		u = fmt.Sprintf("%s/files/%s/export?mimeType=%s", c.apiBase, url.PathEscape(it.ID), url.QueryEscape(export.MimeType))
	} else {
		u = fmt.Sprintf("%s/files/%s?alt=media&supportsAllDrives=true", c.apiBase, url.PathEscape(it.ID))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	setResourceKey(req, it.ID, it.ResourceKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("gdrive: download: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		drainClose(resp)
		return 0, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return 0, apiError(resp, "download")
	}
	defer drainClose(resp)
	n, err := io.Copy(w, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return n, fmt.Errorf("gdrive: download: %w", err)
	}
	if n > maxBytes {
		return n, ErrTooLarge
	}
	return n, nil
}
