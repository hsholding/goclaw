package antcrm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Client calls the Ant CRM customer API.
//
// Every call that reads or writes customer data carries the person it is
// acting for. That person's own permissions decide what comes back — the API
// key alone grants nothing. The code is passed in by the caller, which takes
// it from the verified sender; it is never a parameter a model can fill.
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client

	// apiKeyID is this gateway's own key, read from /me at start-up and used
	// to recognise the gateway's own work in webhooks. Matching by key id
	// rather than by the key's display name matters: the name is editable in
	// the CRM's settings screen, and an edit would silently break the match.
	apiKeyID string
}

// defaultTimeout is 30s on Ant CRM's instruction: creating a member of staff
// waits for a Zalo friend request to propagate before the login message can
// be sent, which it measured at up to ~15s. A shorter deadline would abandon
// a call that was about to succeed — and the person would still be created.
const defaultTimeout = 30 * time.Second

func NewClient(baseURL, apiKey string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:  strings.TrimSpace(apiKey),
		HTTP: &http.Client{
			Timeout: defaultTimeout,
			// Never follow a redirect. Go forwards custom headers to wherever
			// a redirect points, and X-Api-Key is a custom header: a redirect
			// to another host would hand that host the key. The API has no
			// reason to redirect, so one is treated as a refusal.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// SafeBaseURL reports whether a base URL may carry the API key: https
// anywhere, plain http only to this machine. Anything else would send the key
// across the network in the clear.
func SafeBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

// Configured reports whether the client has somewhere to call and a key.
func (c *Client) Configured() bool {
	return c != nil && c.BaseURL != "" && c.APIKey != ""
}

// APIKeyID returns this gateway's key id, or "" before Probe has run.
func (c *Client) APIKeyID() string { return c.apiKeyID }

// APIError is a refusal the CRM explained. The code is what callers branch
// on; the message is Vietnamese and written for a person.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *APIError) Error() string {
	return fmt.Sprintf("antcrm: %s (%d): %s", e.Code, e.Status, e.Message)
}

// Error codes worth branching on. The rest are reported as they come.
const (
	CodeActorNotLinked     = "actor_not_linked"
	CodeActingPersonNeeded = "acting_person_required"
	CodeForbiddenActor     = "forbidden_actor"
	CodeForbiddenScope     = "forbidden_scope"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeValidationFailed   = "validation_failed"
)

// IsCode reports whether err is an APIError with the given code.
func IsCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

// DetailReason returns details.reason, which distinguishes the several things
// forbidden_actor and conflict can mean.
func DetailReason(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		if r, ok := ae.Details["reason"].(string); ok {
			return r
		}
	}
	return ""
}

// do performs one request. actingPerson is the HS code of the person the call
// is made for; empty means the endpoint does not need one.
func (c *Client) do(ctx context.Context, method, path, actingPerson string, query url.Values, body any, out any) error {
	return c.doOnce(ctx, method, path, actingPerson, query, body, out, false)
}

// doOnce is do, optionally marking the request so that sending it twice is
// recorded once. A write that timed out may have landed; the retry carries
// the same key, so a CRM that honours Idempotency-Key files one note rather
// than two. The key is derived from who, where and what, in ten-minute
// buckets — the same words said again an hour later are a new note.
func (c *Client) doOnce(ctx context.Context, method, path, actingPerson string, query url.Values, body any, out any, idempotent bool) error {
	err := c.send(ctx, method, path, actingPerson, query, body, out, idempotent)
	// The CRM is still working on an earlier attempt carrying this key. That
	// attempt will finish; asking once more after the pause it names returns
	// its result instead of an error about our own first try.
	if idempotent && InProgress(err) {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(retryAfter(err)):
		}
		err = c.send(ctx, method, path, actingPerson, query, body, out, idempotent)
	}
	return err
}

// InProgress reports whether the CRM refused because an earlier attempt with
// the same idempotency key has not finished yet.
func InProgress(err error) bool {
	return IsCode(err, "request_in_progress") || DetailReason(err) == "request_in_progress"
}

// retryAfter is how long the CRM asked to wait, kept within sensible bounds.
func retryAfter(err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) {
		if s, ok := ae.Details["retry_after"].(string); ok {
			if n, convErr := strconv.Atoi(strings.TrimSpace(s)); convErr == nil && n > 0 && n <= 10 {
				return time.Duration(n) * time.Second
			}
		}
	}
	return 5 * time.Second
}

func (c *Client) send(ctx context.Context, method, path, actingPerson string, query url.Values, body any, out any, idempotent bool) error {
	if !c.Configured() {
		return errors.New("antcrm: no base URL or API key configured")
	}
	endpoint := c.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reader io.Reader
	idemKey := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("antcrm: encode body: %w", err)
		}
		reader = strings.NewReader(string(raw))
		if idempotent {
			sum := sha256.Sum256(fmt.Appendf(nil, "%s\x1f%s\x1f%s\x1f%s\x1f%d\x1f%s",
				actingPerson, method, path, raw, time.Now().Unix()/600, idempotencySalt(ctx)))
			idemKey = hex.EncodeToString(sum[:16])
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return fmt.Errorf("antcrm: build request: %w", err)
	}
	req.Header.Set("X-Api-Key", c.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if actingPerson != "" {
		req.Header.Set("X-Ant-Acting-Person", actingPerson)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("antcrm: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("antcrm: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp, raw)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("antcrm: decode response: %w", err)
	}
	return nil
}

func parseAPIError(resp *http.Response, raw []byte) error {
	var wrapper struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	ae := &APIError{Status: resp.StatusCode}
	if json.Unmarshal(raw, &wrapper) == nil && wrapper.Error.Code != "" {
		ae.Code = wrapper.Error.Code
		ae.Message = wrapper.Error.Message
		ae.Details = wrapper.Error.Details
	} else {
		ae.Code = "http_" + strconv.Itoa(resp.StatusCode)
		// Not the CRM's own error shape — a proxy's error page, most likely.
		// It goes to the model, so it is cut down to a line rather than
		// passed on whole.
		ae.Message = Clean(string(raw), 300)
	}
	// Rate limiting is the one refusal worth retrying unchanged, so it is
	// reported with how long to wait rather than as a flat failure.
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusConflict {
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if ae.Details == nil {
				ae.Details = map[string]any{}
			}
			ae.Details["retry_after"] = ra
		}
	}
	return ae
}

// Probe reads /me, confirming the key works and learning its id and scopes.
func (c *Client) Probe(ctx context.Context) (*Identity, error) {
	var id Identity
	if err := c.do(ctx, http.MethodGet, "/me", "", nil, nil, &id); err != nil {
		return nil, err
	}
	c.apiKeyID = id.APIKey.ID
	return &id, nil
}

// Identity is what /me returns about the calling key.
type Identity struct {
	APIKey struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"apiKey"`
	Org struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"org"`
	Scopes []string `json:"scopes"`
}

// HasScope reports whether the key carries a scope.
func (i *Identity) HasScope(scope string) bool {
	return slices.Contains(i.Scopes, scope)
}

// asAPIError is errors.As for *APIError, kept here so helpers elsewhere in
// the package do not each need the errors import.
func asAPIError(err error, target **APIError) bool { return errors.As(err, target) }
