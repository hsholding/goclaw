package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// apiCall describes one encrypted Zalo API request. It is the Go counterpart
// of zca-js's `api.custom`: every regular endpoint follows the same shape
// (AES-encrypted `params`, encrypted response envelope), so new endpoints are
// a few lines on top of this.
type apiCall struct {
	Op      string         // label used in errors
	Service string         // key of zpw_service_map_v3
	Path    string         // e.g. "/api/group/getgi/v2"
	Method  string         // http.MethodGet or http.MethodPost
	Payload map[string]any // encrypted into `params`
	Query   map[string]any // extra plain query params (e.g. nretry)

	// NoParams sends no encrypted `params` at all (endpoints that take none).
	NoParams bool
	// PlainResponse marks endpoints whose response `data` is NOT encrypted
	// (zca-js utils.resolve(response, cb, false)).
	PlainResponse bool
	// BaseURL overrides the service-map lookup with an absolute base URL.
	BaseURL string
}

// callAPI performs the request and returns the decrypted inner `data` field.
// GET sends `params` in the query string; POST sends it as a form body —
// matching what zca-js does for each verb.
func callAPI(ctx context.Context, sess *Session, c apiCall) (json.RawMessage, error) {
	base := c.BaseURL
	if base == "" {
		base = getServiceURL(sess, c.Service)
	}
	if base == "" {
		return nil, fmt.Errorf("zalo_personal: no service URL for %s", c.Service)
	}
	var (
		encData string
		err     error
	)
	if !c.NoParams {
		payload := c.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		encData, err = encryptPayload(sess, payload)
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: encrypt %s payload: %w", c.Op, err)
		}
	}

	query := make(map[string]any, len(c.Query)+1)
	for k, v := range c.Query {
		query[k] = v
	}

	var req *http.Request
	switch {
	case c.Method == http.MethodGet:
		if !c.NoParams {
			query["params"] = encData
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, makeURL(sess, base+c.Path, query, true), nil)
	case c.NoParams:
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, makeURL(sess, base+c.Path, query, true), nil)
	default:
		form := buildFormBody(map[string]string{"params": encData})
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, makeURL(sess, base+c.Path, query, true), form)
	}
	if err != nil {
		return nil, err
	}
	setDefaultHeaders(req, sess)

	resp, err := sess.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", c.Op, err)
	}
	defer resp.Body.Close()

	return readAPIResponse(sess, resp, c.Op, c.PlainResponse)
}

// readAPIResponse parses a Zalo response envelope and returns its data:
// decrypted and unwrapped for normal endpoints, verbatim for plain ones.
func readAPIResponse(sess *Session, resp *http.Response, op string, plain bool) (json.RawMessage, error) {
	var envelope Response[json.RawMessage]
	if err := readJSON(resp, &envelope); err != nil {
		return nil, fmt.Errorf("zalo_personal: parse %s response: %w", op, err)
	}
	if envelope.ErrorCode != 0 {
		return nil, &APIError{Op: op, Code: envelope.ErrorCode, Message: envelope.ErrorMessage}
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil, nil
	}
	if plain {
		return envelope.Data, nil
	}
	var enc string
	if err := json.Unmarshal(envelope.Data, &enc); err != nil {
		// Some endpoints answer with a plain object even though the request
		// was encrypted; hand it back as-is rather than failing.
		return envelope.Data, nil
	}
	return decryptData(sess, op, enc)
}

// decryptData decrypts an encrypted response `data` string and unwraps the
// inner envelope, returning an *APIError for a non-zero inner error_code.
func decryptData(sess *Session, op, data string) (json.RawMessage, error) {
	key := SecretKey(sess.SecretKey).Bytes()
	if key == nil {
		return nil, fmt.Errorf("zalo_personal: invalid session secret key")
	}
	unescaped, err := url.PathUnescape(data)
	if err != nil {
		return nil, err
	}
	plain, err := DecodeAESCBC(key, unescaped)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: decrypt %s response: %w", op, err)
	}
	var inner Response[json.RawMessage]
	if err := json.Unmarshal(plain, &inner); err != nil {
		return nil, fmt.Errorf("zalo_personal: unwrap %s response: %w", op, err)
	}
	if inner.ErrorCode != 0 {
		return nil, &APIError{Op: op, Code: inner.ErrorCode, Message: inner.ErrorMessage}
	}
	return inner.Data, nil
}
