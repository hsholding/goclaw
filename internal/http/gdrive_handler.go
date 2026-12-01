package http

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// GDriveHandler connects a Google account so the bot can upload files to
// Drive and hand out links that outlive the chat platform's own copy.
//
// Connecting is a browser consent flow (see internal/gdrive/oauth.go). The
// app credentials and the resulting refresh token are kept in the encrypted
// secrets store; the refresh token is never returned by any endpoint.
type GDriveHandler struct {
	secrets store.ConfigSecretsStore

	// mu serialises the read-modify-write of the stored pending state, so two
	// consent flows started at once cannot both be redeemed.
	mu sync.Mutex
}

// pendingAuth is the consent flow in progress. It is persisted, so a redirect
// still works after the gateway restarts.
type pendingAuth struct {
	State       string    `json:"state"`
	RedirectURI string    `json:"redirect_uri"`
	StartedAt   time.Time `json:"started_at"`
}

// pendingAuthTTL bounds how long a started consent flow stays valid.
const pendingAuthTTL = 15 * time.Minute

func NewGDriveHandler(secrets store.ConfigSecretsStore) *GDriveHandler {
	return &GDriveHandler{secrets: secrets}
}

// RegisterRoutes mounts the Drive endpoints.
func (h *GDriveHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/integrations/gdrive", requireAuth(permissions.RoleAdmin, h.handleStatus))
	mux.HandleFunc("PUT /v1/integrations/gdrive/app", requireAuth(permissions.RoleAdmin, h.handleSaveApp))
	mux.HandleFunc("POST /v1/integrations/gdrive/connect", requireAuth(permissions.RoleAdmin, h.handleConnect))
	mux.HandleFunc("DELETE /v1/integrations/gdrive", requireAuth(permissions.RoleAdmin, h.handleDisconnect))
	// The callback carries Google's one-time code and is opened by the
	// person's browser, which holds no API token — the unguessable state
	// started by an authenticated admin is what authorises it.
	mux.HandleFunc("GET /v1/integrations/gdrive/callback", h.handleCallback)
}

// handleStatus reports whether a Google account is connected, and its quota.
func (h *GDriveHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	settings, err := gdrive.LoadSettings(r.Context(), h.secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	out := map[string]any{
		"connected":  settings.Connected(),
		"account":    settings.Account,
		"folder_id":  settings.FolderID,
		"app_ready":  settings.ClientID != "" && settings.ClientSecret != "",
		"has_app_id": settings.ClientID != "",
		"redirect_uri": redirectURI(r),
		"can_read":     settings.CanReadAll() || settings.ServiceAcct != "", // may fetch Drive links it did not create
	}
	if settings.Connected() {
		if client, err := gdrive.NewFromSettings(r.Context(), settings); err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			defer cancel()
			if about, err := client.About(ctx); err == nil {
				out["account"] = about.Email
				out["storage_limit"] = about.Limit
				out["storage_used"] = about.Usage
				out["can_upload"] = about.Limit > 0
			} else if gdrive.IsAuthExpired(err) {
				out["connected"] = false
				out["needs_reconnect"] = true
				out["error"] = gdrive.ErrAuthExpired.Error()
			} else {
				out["error"] = err.Error()
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSaveApp stores the Google Cloud OAuth client credentials. They
// identify the app, not the person; the account is chosen during consent.
func (h *GDriveHandler) handleSaveApp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		FolderID     string `json:"folder_id"`
	}
	if !bindJSON(w, r, extractLocale(r), &body) {
		return
	}
	body.ClientID = strings.TrimSpace(body.ClientID)
	body.ClientSecret = strings.TrimSpace(body.ClientSecret)
	if body.ClientID == "" || body.ClientSecret == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "client_id and client_secret are required")
		return
	}
	for key, value := range map[string]string{
		gdrive.SecretClientID:     body.ClientID,
		gdrive.SecretClientSecret: body.ClientSecret,
		gdrive.SecretFolderID:     strings.TrimSpace(body.FolderID),
	} {
		if err := h.secrets.Set(r.Context(), key, value); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "saved", "redirect_uri": redirectURI(r)})
}

// handleConnect starts the consent flow and returns the URL to open.
func (h *GDriveHandler) handleConnect(w http.ResponseWriter, r *http.Request) {
	settings, err := gdrive.LoadSettings(r.Context(), h.secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	if settings.ClientID == "" || settings.ClientSecret == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST",
			"save the Google OAuth client_id and client_secret first")
		return
	}
	redirect := redirectURI(r)
	state := gdrive.NewState()
	if state == "" {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "could not generate a state token")
		return
	}
	authURL, err := gdrive.AuthURL(settings.ClientID, settings.ClientSecret, redirect, state)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	if err := h.rememberState(r.Context(), state, redirect); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_url":     authURL,
		"redirect_uri": redirect,
		"expires_in":   int(pendingAuthTTL.Seconds()),
	})
}

// handleCallback finishes the consent flow. It renders a plain page because
// the person lands here from Google, in a browser tab.
func (h *GDriveHandler) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if errMsg := q.Get("error"); errMsg != "" {
		h.renderCallback(w, http.StatusBadRequest, "Kết nối bị huỷ", errMsg)
		return
	}
	state, code := q.Get("state"), q.Get("code")
	redirect, ok := h.takeState(r.Context(), state)
	if !ok {
		h.renderCallback(w, http.StatusBadRequest, "Yêu cầu không hợp lệ",
			"Phiên kết nối đã hết hạn hoặc không khớp. Hãy bấm kết nối lại từ dashboard.")
		return
	}

	settings, err := gdrive.LoadSettings(r.Context(), h.secrets)
	if err != nil {
		h.renderCallback(w, http.StatusInternalServerError, "Lỗi", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	refreshToken, scopes, err := gdrive.ExchangeCode(ctx, settings.ClientID, settings.ClientSecret, redirect, code)
	if err != nil {
		slog.Warn("gdrive.connect.exchange_failed", "error", err)
		h.renderCallback(w, http.StatusBadGateway, "Không lấy được quyền truy cập", err.Error())
		return
	}
	if err := h.secrets.Set(ctx, gdrive.SecretRefreshToken, refreshToken); err != nil {
		h.renderCallback(w, http.StatusInternalServerError, "Lỗi", err.Error())
		return
	}
	if err := h.secrets.Set(ctx, gdrive.SecretScopes, scopes); err != nil {
		slog.Warn("gdrive.connect.scopes_not_saved", "error", err)
	}
	settings.Scopes = scopes

	// Record which account was connected, and confirm it can actually store files.
	settings.RefreshToken = refreshToken
	account, detail := "", ""
	if client, err := gdrive.NewFromSettings(ctx, settings); err == nil {
		if about, err := client.About(ctx); err == nil {
			account = about.Email
			_ = h.secrets.Set(ctx, gdrive.SecretAccount, account)
			if about.Limit > 0 {
				detail = formatQuota(about.Usage, about.Limit)
			} else {
				detail = "Tài khoản này không có dung lượng lưu trữ riêng, bot sẽ không tải file lên được."
			}
		}
	}
	slog.Info("gdrive.connected", "account", account, "can_read", settings.CanReadAll())
	if !settings.CanReadAll() {
		detail += " Bot chưa được quyền đọc Drive (ô quyền xem tệp chưa được chọn), nên chưa tải được thư mục qua link."
	} else {
		detail += " Bot đã được quyền đọc Drive để tải thư mục qua link."
	}
	h.renderCallback(w, http.StatusOK, "Đã kết nối Google Drive",
		strings.TrimSpace(account+" "+detail))
}

// handleDisconnect forgets the connected account. The app credentials stay,
// so reconnecting does not need them entered again.
func (h *GDriveHandler) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	for _, key := range []string{gdrive.SecretRefreshToken, gdrive.SecretAccount, gdrive.SecretScopes} {
		if err := h.secrets.Delete(r.Context(), key); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
	}
	slog.Info("gdrive.disconnected")
	writeJSON(w, http.StatusOK, map[string]any{"status": "disconnected"})
}

// --- helpers ---

func (h *GDriveHandler) rememberState(ctx context.Context, state, redirect string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	blob, err := json.Marshal(pendingAuth{State: state, RedirectURI: redirect, StartedAt: time.Now()})
	if err != nil {
		return err
	}
	// Only the newest consent flow is valid; starting a new one abandons the
	// previous, so an old link in a chat history cannot be redeemed later.
	return h.secrets.Set(ctx, gdrive.SecretPendingAuth, string(blob))
}

// takeState consumes the pending state, so a code can be redeemed only once.
func (h *GDriveHandler) takeState(ctx context.Context, state string) (string, bool) {
	if state == "" {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	raw, err := h.secrets.Get(ctx, gdrive.SecretPendingAuth)
	if err != nil || raw == "" {
		return "", false
	}
	var p pendingAuth
	if json.Unmarshal([]byte(raw), &p) != nil {
		return "", false
	}
	_ = h.secrets.Delete(ctx, gdrive.SecretPendingAuth)
	if p.State == "" || p.State != state || time.Since(p.StartedAt) > pendingAuthTTL {
		return "", false
	}
	return p.RedirectURI, true
}

// redirectURI builds the callback URL for this gateway. It must match one of
// the redirect URIs registered on the Google Cloud OAuth client.
func redirectURI(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		host = fwd
	}
	return scheme + "://" + host + "/v1/integrations/gdrive/callback"
}

func (h *GDriveHandler) renderCallback(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8">` +
		`<title>` + htmlEscape(title) + `</title>` +
		`<body style="font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem">` +
		`<h1 style="font-size:1.25rem">` + htmlEscape(title) + `</h1>` +
		`<p style="color:#555">` + htmlEscape(detail) + `</p>` +
		`<p style="color:#888;font-size:.875rem">Anh có thể đóng tab này và quay lại dashboard.</p>` +
		`</body>`))
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}

func formatQuota(used, limit int64) string {
	const gb = 1 << 30
	return fmt.Sprintf("— đã dùng %.1f GB / %.0f GB.", float64(used)/gb, float64(limit)/gb)
}
