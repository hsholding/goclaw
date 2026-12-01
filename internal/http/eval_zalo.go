package http

import (
	"encoding/json"
	"net/http"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
)

// EvalZaloHandler lets an evaluation gateway — one whose Zalo channel runs in
// offline mode — receive test messages as a given Zalo account and read back
// what the agent would have sent. It is only registered when
// GOCLAW_ZALO_OFFLINE=1, and the channel itself refuses unless it is offline,
// so a production gateway has no way to speak as someone else.
type EvalZaloHandler struct {
	mgr *channels.Manager
}

func NewEvalZaloHandler(mgr *channels.Manager) *EvalZaloHandler { return &EvalZaloHandler{mgr: mgr} }

type evalZaloChannel interface {
	EvalInject(senderID, senderName, threadID, kind, chatTitle, text string) error
	EvalDrain(chatID string) []string
}

func (h *EvalZaloHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/eval/zalo/inject", requireAuth(permissions.RoleAdmin, h.handleInject))
	mux.HandleFunc("GET /v1/eval/zalo/outbox", requireAuth(permissions.RoleAdmin, h.handleOutbox))
}

func (h *EvalZaloHandler) channel(w http.ResponseWriter, name string) (evalZaloChannel, bool) {
	ch, ok := h.mgr.GetChannel(name)
	if !ok {
		http.Error(w, "channel not found", http.StatusNotFound)
		return nil, false
	}
	ec, ok := ch.(evalZaloChannel)
	if !ok {
		http.Error(w, "channel does not support evaluation", http.StatusBadRequest)
		return nil, false
	}
	return ec, true
}

func (h *EvalZaloHandler) handleInject(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	var req struct {
		Channel    string `json:"channel"`
		SenderID   string `json:"sender_id"`
		SenderName string `json:"sender_name"`
		ChatID     string `json:"chat_id"`
		Kind       string `json:"kind"`
		ChatTitle  string `json:"chat_title"`
		Text       string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	ec, ok := h.channel(w, req.Channel)
	if !ok {
		return
	}
	if err := ec.EvalInject(req.SenderID, req.SenderName, req.ChatID, req.Kind, req.ChatTitle, req.Text); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (h *EvalZaloHandler) handleOutbox(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	ec, ok := h.channel(w, r.URL.Query().Get("channel"))
	if !ok {
		return
	}
	msgs := ec.EvalDrain(r.URL.Query().Get("chat_id"))
	if msgs == nil {
		msgs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}
