package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// API is the Go port of the zca-js API surface (the @softtynet/zca-js domains
// plus the extras of the Ant CRM fork). Every method takes a typed params
// struct and returns the decrypted response `data` as raw JSON, mirroring the
// object zca-js resolves with.
//
// Methods live in zca_<domain>.go files, one per zca-js domain. Each method
// is also registered by its zca-js name so it can be invoked dynamically
// through Call.
type API struct {
	sess *Session
	ln   *Listener // may be nil; required only by calls that wait for socket events
}

// NewAPI binds the API to an authenticated session. ln may be nil.
func NewAPI(sess *Session, ln *Listener) *API { return &API{sess: sess, ln: ln} }

// Session returns the bound session.
func (a *API) Session() *Session { return a.sess }

// Raw is the decrypted `data` of a Zalo response.
type Raw = json.RawMessage

// req describes one request made by an API method.
type req struct {
	Op       string         // zca-js method name, used in errors
	Service  string         // zpw_service_map_v3 key: chat, group, profile, friend, ...
	Path     string         // "/api/..."
	Method   string         // "GET" (params in query) or "POST" (params in form body)
	Payload  map[string]any // encrypted into `params`; nil values are dropped
	Query    map[string]any // extra plain query params
	NoParams bool           // endpoint takes no encrypted params
	Plain    bool           // response data is not encrypted
	BaseURL  string         // absolute base URL instead of a service-map key
}

// do performs a request. nil values in Payload are removed first, which is
// what zca-js does with undefined keys.
func (a *API) do(ctx context.Context, r req) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return callAPI(ctx, a.sess, apiCall{
		Op: r.Op, Service: r.Service, Path: r.Path, Method: r.Method,
		Payload: compact(r.Payload), Query: r.Query,
		NoParams: r.NoParams, PlainResponse: r.Plain, BaseURL: r.BaseURL,
	})
}

// get / post are shorthands for the two common request shapes.
func (a *API) get(ctx context.Context, op, service, path string, payload map[string]any) (Raw, error) {
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodGet, Payload: payload})
}

func (a *API) post(ctx context.Context, op, service, path string, payload map[string]any) (Raw, error) {
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost, Payload: payload})
}

// upload describes a multipart request (avatar / photo uploads).
type upload struct {
	Op        string
	Service   string
	Path      string
	Payload   map[string]any // encrypted into the `params` QUERY parameter
	Query     map[string]any
	FieldName string // multipart field, e.g. "fileContent"
	FileName  string
	MimeType  string // defaults to application/octet-stream
	Data      []byte
}

// doUpload posts a multipart body with the encrypted params in the query
// string, the shape zca-js uses for avatar and product-photo uploads.
func (a *API) doUpload(ctx context.Context, u upload) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	base := getServiceURL(a.sess, u.Service)
	if base == "" {
		return nil, fmt.Errorf("zalo_personal: no service URL for %s", u.Service)
	}
	enc, err := encryptPayload(a.sess, compact(u.Payload))
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: encrypt %s payload: %w", u.Op, err)
	}
	query := map[string]any{"params": enc}
	for k, v := range u.Query {
		query[k] = v
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	mime := u.MimeType
	if mime == "" {
		mime = "application/octet-stream"
	}
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name=%q; filename=%q`, u.FieldName, u.FileName)}
	h["Content-Type"] = []string{mime}
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(u.Data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, makeURL(a.sess, base+u.Path, query, true), &buf)
	if err != nil {
		return nil, err
	}
	setDefaultHeaders(hr, a.sess)
	hr.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", u.Op, err)
	}
	defer resp.Body.Close()
	return readAPIResponse(a.sess, resp, u.Op, false)
}

// compact returns a copy of m without nil values.
func compact(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		out[k] = v
	}
	return out
}

// jsonString marshals v to a JSON string, the Go counterpart of
// JSON.stringify(v) for payload fields Zalo expects as stringified JSON.
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// isGroupThread reports whether t is a group thread.
func isGroupThread(t ThreadType) bool { return t == ThreadTypeGroup }

// --- dynamic registry ---

type apiEntry struct {
	Domain string
	Invoke func(ctx context.Context, a *API, params json.RawMessage) (Raw, error)
}

var (
	apiRegistryMu sync.RWMutex
	apiRegistry   = map[string]apiEntry{}
)

// register exposes an API method under its zca-js name. Call it from an
// init() in the domain file:
//
//	register("getUserInfo", "profile", (*API).GetUserInfo)
func register[P any](name, domain string, fn func(*API, context.Context, P) (Raw, error)) {
	apiRegistryMu.Lock()
	defer apiRegistryMu.Unlock()
	if _, dup := apiRegistry[name]; dup {
		panic("zalo_personal: duplicate API registration: " + name)
	}
	apiRegistry[name] = apiEntry{
		Domain: domain,
		Invoke: func(ctx context.Context, a *API, params json.RawMessage) (Raw, error) {
			var p P
			if len(params) > 0 && string(params) != "null" {
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, fmt.Errorf("zalo_personal: %s: invalid params: %w", name, err)
				}
			}
			return fn(a, ctx, p)
		},
	}
}

// Call invokes an API by its zca-js name with JSON params.
func (a *API) Call(ctx context.Context, name string, params json.RawMessage) (Raw, error) {
	apiRegistryMu.RLock()
	entry, ok := apiRegistry[name]
	apiRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("zalo_personal: unknown API %q", name)
	}
	return entry.Invoke(ctx, a, params)
}

// APINames lists every registered API name, sorted.
func APINames() []string {
	apiRegistryMu.RLock()
	defer apiRegistryMu.RUnlock()
	names := make([]string, 0, len(apiRegistry))
	for n := range apiRegistry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// APIDomains returns registered API names grouped by zca-js domain.
func APIDomains() map[string][]string {
	apiRegistryMu.RLock()
	defer apiRegistryMu.RUnlock()
	out := map[string][]string{}
	for n, e := range apiRegistry {
		out[e.Domain] = append(out[e.Domain], n)
	}
	for d := range out {
		sort.Strings(out[d])
	}
	return out
}

// stripVersion removes a "_<n>" suffix from a user ID.
func stripVersion(id string) string {
	if i := strings.IndexByte(id, '_'); i > 0 {
		return id[:i]
	}
	return id
}
