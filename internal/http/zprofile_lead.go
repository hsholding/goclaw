package http

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// zProfileLeadPath is where the zProfile machine (a Windows PC running
// browser profiles) reports a customer who left a phone number. It is
// reached over the tailnet only; it is not opened to the Internet.
const zProfileLeadPath = "POST /v1/integrations/zprofile/lead"

const (
	zProfileMaxBody = 64 << 10
	// A number reported once is not reported again for as long as the
	// delivery ledger keeps it (30 days).
	ZProfileLedgerPrefix = "zprofile:"
	zProfileWorkTimeout  = 15 * time.Second
	zProfileMaxLines     = 12
)

// ZProfileLine is one message of the conversation, oldest first.
type ZProfileLine struct {
	// From is "customer" or "page" (whoever answered from the page).
	From string `json:"from"`
	Text string `json:"text"`
}

// ZProfileLead is what the zProfile machine sends for one Facebook inbox
// conversation (field names are zProfile's).
type ZProfileLead struct {
	NameInbox string `json:"name_inbox"`
	NameFB    string `json:"name_fb"`
	UID       string `json:"uid"`
	FBLink    string `json:"fb_link"`
	// Phone may be null; the first Vietnamese mobile number in the
	// customer's messages is used then.
	Phone        *string        `json:"phone"`
	FirstMessage string         `json:"first_message"`
	LastMessages []ZProfileLine `json:"last_messages"`
	// Timestamp is local Vietnam time without a zone, e.g.
	// "2026-12-11T10:35:00"; a zone is accepted too.
	Timestamp string `json:"timestamp"`
}

// IsCustomer reports whether a line is the customer's.
func (l ZProfileLine) IsCustomer() bool {
	f := strings.ToLower(strings.TrimSpace(l.From))
	return f == "customer" || f == "khach"
}

// ZProfileLeadHandler receives leads from the zProfile machine.
type ZProfileLeadHandler struct {
	key    string
	ledger store.AntCRMDeliveryStore
	// process sends the lead to the group. It returns an error only when
	// nothing went out and a retry could help.
	process func(ctx context.Context, lead *ZProfileLead) error
	// known reports whether this number was already reported some other way
	// (the Facebook page bot).
	known func(ctx context.Context, phone string) bool
}

// NewZProfileLeadHandler mounts with the shared key. With no key every call
// is refused with 503.
func NewZProfileLeadHandler(key string, ledger store.AntCRMDeliveryStore) *ZProfileLeadHandler {
	return &ZProfileLeadHandler{key: key, ledger: ledger}
}

// SetProcessor wires the group report and the check against numbers the
// Facebook bot already reported.
func (h *ZProfileLeadHandler) SetProcessor(process func(context.Context, *ZProfileLead) error, known func(context.Context, string) bool) {
	h.process, h.known = process, known
}

func (h *ZProfileLeadHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(zProfileLeadPath, h.handle)
}

func (h *ZProfileLeadHandler) handle(w http.ResponseWriter, r *http.Request) {
	if h.key == "" {
		writeWebhookError(w, http.StatusServiceUnavailable, "receiver has no key yet")
		return
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(h.key)) != 1 {
		slog.Warn("security.zprofile_lead.rejected", "remote", r.RemoteAddr)
		writeWebhookError(w, http.StatusUnauthorized, "rejected")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, zProfileMaxBody))
	if err != nil {
		writeWebhookError(w, http.StatusBadRequest, "could not read the body")
		return
	}
	var lead ZProfileLead
	if err := json.Unmarshal(body, &lead); err != nil {
		writeWebhookError(w, http.StatusBadRequest, "body is not JSON")
		return
	}
	phone := ""
	if lead.Phone != nil {
		phone = fbsales.FindPhone(*lead.Phone)
	}
	if phone == "" {
		texts := []string{lead.FirstMessage}
		for _, m := range lead.LastMessages {
			if m.IsCustomer() {
				texts = append(texts, m.Text)
			}
		}
		for _, t := range texts {
			if phone = fbsales.FindPhone(t); phone != "" {
				break
			}
		}
	}
	if phone == "" {
		writeWebhookError(w, http.StatusBadRequest, "no Vietnamese mobile number in phone or the customer's messages")
		return
	}
	lead.Phone = &phone
	if len(lead.LastMessages) > zProfileMaxLines {
		lead.LastMessages = lead.LastMessages[len(lead.LastMessages)-zProfileMaxLines:]
	}
	if h.process == nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "not ready, try again")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), zProfileWorkTimeout)
	defer cancel()
	if h.known != nil && h.known(ctx, phone) {
		writeZProfileStatus(w, "already_reported_by_facebook_bot")
		return
	}
	id := ZProfileLedgerPrefix + phone
	first, err := h.ledger.Claim(ctx, store.AntCRMDelivery{
		DeliveryID: id, Event: ZProfileLedgerPrefix + "lead", ReceivedAt: time.Now(),
	})
	if err != nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "try again")
		return
	}
	if !first {
		writeZProfileStatus(w, "already_reported")
		return
	}
	if err := h.process(ctx, &lead); err != nil {
		if rerr := h.ledger.Release(context.WithoutCancel(ctx), id); rerr != nil {
			slog.Warn("zprofile lead: cannot forget a failed report", "error", rerr)
		}
		slog.Warn("zprofile lead: not reported, caller will retry", "error", err)
		writeWebhookError(w, http.StatusServiceUnavailable, "not sent, try again")
		return
	}
	if err := h.ledger.MarkProcessed(context.WithoutCancel(ctx), id); err != nil {
		slog.Warn("zprofile lead: cannot mark processed", "error", err)
	}
	writeZProfileStatus(w, "reported")
}

func writeZProfileStatus(w http.ResponseWriter, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": status})
}
