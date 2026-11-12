package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
)

// memSecrets is an in-memory ConfigSecretsStore.
type memSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func newMemSecrets(kv map[string]string) *memSecrets {
	m := map[string]string{}
	for k, v := range kv {
		m[k] = v
	}
	return &memSecrets{m: m}
}

func (s *memSecrets) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[key], nil
}

func (s *memSecrets) Set(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = value
	return nil
}

func (s *memSecrets) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}

func (s *memSecrets) GetAll(_ context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.m {
		out[k] = v
	}
	return out, nil
}

func TestGDriveRedirectURIFollowsTheGatewayAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		host, proto string
		want        string
	}{
		"plain":      {"localhost:18790", "", "http://localhost:18790/v1/integrations/gdrive/callback"},
		"behind tls": {"bot.example.com", "https", "https://bot.example.com/v1/integrations/gdrive/callback"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/v1/integrations/gdrive", nil)
		r.Host = tc.host
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if got := redirectURI(r); got != tc.want {
			t.Errorf("%s: redirectURI = %q, want %q", name, got, tc.want)
		}
	}
}

func TestGDriveCallbackRejectsUnknownOrReusedState(t *testing.T) {
	h := NewGDriveHandler(newMemSecrets(map[string]string{
		gdrive.SecretClientID: "app-id", gdrive.SecretClientSecret: "app-secret",
	}))

	// A code arriving with a state nobody started must be refused.
	rec := httptest.NewRecorder()
	h.handleCallback(rec, httptest.NewRequest(http.MethodGet,
		"/v1/integrations/gdrive/callback?state=forged&code=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("forged state: status = %d, want 400", rec.Code)
	}
	if _, err := h.secrets.Get(context.Background(), gdrive.SecretRefreshToken); err == nil {
		if v, _ := h.secrets.Get(context.Background(), gdrive.SecretRefreshToken); v != "" {
			t.Error("a forged callback stored a token")
		}
	}

	// A state consumed once cannot be replayed.
	ctx := context.Background()
	state := gdrive.NewState()
	if err := h.rememberState(ctx, state, "http://localhost:18790/v1/integrations/gdrive/callback"); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.takeState(ctx, state); !ok {
		t.Fatal("a freshly started state should be accepted")
	}
	if _, ok := h.takeState(ctx, state); ok {
		t.Error("state was accepted twice")
	}

	// Starting a second flow invalidates the first, so an old link in a chat
	// history cannot be redeemed after a newer one was issued.
	first, second := gdrive.NewState(), gdrive.NewState()
	_ = h.rememberState(ctx, first, "http://localhost:18790/v1/integrations/gdrive/callback")
	_ = h.rememberState(ctx, second, "http://localhost:18790/v1/integrations/gdrive/callback")
	if _, ok := h.takeState(ctx, first); ok {
		t.Error("the superseded link was still accepted")
	}

	// Google reporting a denial is surfaced, not treated as success.
	rec = httptest.NewRecorder()
	h.handleCallback(rec, httptest.NewRequest(http.MethodGet,
		"/v1/integrations/gdrive/callback?error=access_denied", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "access_denied") {
		t.Errorf("denied consent: status %d body %q", rec.Code, rec.Body.String())
	}
}

func TestGDriveStatusNeverLeaksSecrets(t *testing.T) {
	h := NewGDriveHandler(newMemSecrets(map[string]string{
		gdrive.SecretClientID:     "app-id",
		gdrive.SecretClientSecret: "app-secret-value",
		gdrive.SecretRefreshToken: "refresh-token-value",
		gdrive.SecretAccount:      "anh@example.com",
	}))
	rec := httptest.NewRecorder()
	h.handleStatus(rec, httptest.NewRequest(http.MethodGet, "/v1/integrations/gdrive", nil))

	body := rec.Body.String()
	for _, secret := range []string{"app-secret-value", "refresh-token-value"} {
		if strings.Contains(body, secret) {
			t.Errorf("status response leaked %q", secret)
		}
	}
	if !strings.Contains(body, `"connected":true`) || !strings.Contains(body, "anh@example.com") {
		t.Errorf("status body = %s", body)
	}
}

func TestGDriveConnectNeedsAppCredentialsFirst(t *testing.T) {
	h := NewGDriveHandler(newMemSecrets(nil))
	rec := httptest.NewRecorder()
	h.handleConnect(rec, httptest.NewRequest(http.MethodPost, "/v1/integrations/gdrive/connect", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}

	// With credentials saved, connect returns a Google consent URL.
	h = NewGDriveHandler(newMemSecrets(map[string]string{
		gdrive.SecretClientID: "app-id", gdrive.SecretClientSecret: "app-secret",
	}))
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/integrations/gdrive/connect", nil)
	req.Host = "localhost:18790"
	h.handleConnect(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"accounts.google.com", "access_type=offline", "prompt=consent",
		"drive.file", "localhost%3A18790%2Fv1%2Fintegrations%2Fgdrive%2Fcallback",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("auth URL missing %q: %s", want, body)
		}
	}
	if v, _ := h.secrets.Get(context.Background(), gdrive.SecretPendingAuth); v == "" {
		t.Error("the pending consent flow was not persisted, so a restart would strand it")
	}
}

func TestGDriveDisconnectKeepsAppCredentials(t *testing.T) {
	secrets := newMemSecrets(map[string]string{
		gdrive.SecretClientID: "app-id", gdrive.SecretClientSecret: "app-secret",
		gdrive.SecretRefreshToken: "token", gdrive.SecretAccount: "anh@example.com",
	})
	h := NewGDriveHandler(secrets)
	rec := httptest.NewRecorder()
	h.handleDisconnect(rec, httptest.NewRequest(http.MethodDelete, "/v1/integrations/gdrive", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	all, _ := secrets.GetAll(context.Background())
	if all[gdrive.SecretRefreshToken] != "" || all[gdrive.SecretAccount] != "" {
		t.Error("account was not forgotten")
	}
	if all[gdrive.SecretClientID] == "" || all[gdrive.SecretClientSecret] == "" {
		t.Error("app credentials should survive a disconnect so reconnecting is one click")
	}
}

// The pending state lives in the secrets store, so a consent screen opened
// before a deploy still completes afterwards.
func TestGDrivePendingStateSurvivesRestart(t *testing.T) {
	secrets := newMemSecrets(map[string]string{
		gdrive.SecretClientID: "app-id", gdrive.SecretClientSecret: "app-secret",
	})
	ctx := context.Background()

	before := NewGDriveHandler(secrets)
	state := gdrive.NewState()
	if err := before.rememberState(ctx, state, "http://localhost:18790/v1/integrations/gdrive/callback"); err != nil {
		t.Fatal(err)
	}

	// A fresh handler, as after a gateway restart, shares only the store.
	after := NewGDriveHandler(secrets)
	redirect, ok := after.takeState(ctx, state)
	if !ok || redirect != "http://localhost:18790/v1/integrations/gdrive/callback" {
		t.Fatalf("state lost across restart: %q %v", redirect, ok)
	}
}
