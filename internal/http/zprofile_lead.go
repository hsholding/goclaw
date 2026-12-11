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

// zProfileLeadPath is where the zProfile machine (a Windows PC that watches
// the page inbox in a browser) sends each conversation it sees. It is
// reached over the tailnet only; it is not opened to the Internet.
const zProfileLeadPath = "POST /v1/integrations/zprofile/lead"

const (
	zProfileMaxBody = 64 << 10
	// ZProfileLedgerPrefix starts this receiver's rows in the shared
	// delivery ledger. The rows are locks against two deliveries of the same
	// customer reporting twice; the customer table keeps what was reported.
	// They carry no payload, or Ant CRM's recovery would pick them up.
	ZProfileLedgerPrefix = "zprofile:"
	zProfileWorkTimeout  = 20 * time.Second
	zProfileMaxMessages  = 12
)

// ZProfileLine is one message in zProfile's older payload shape.
type ZProfileLine struct {
	From string `json:"from"`
	Text string `json:"text"`
}

// ZProfileLead is what the zProfile machine sends (field names are
// zProfile's). FirstMessage and LastMessages are its first payload shape,
// still read.
type ZProfileLead struct {
	ThreadID         string         `json:"thread_id"`
	ThreadLink       string         `json:"thread_link"`
	NameInbox        string         `json:"name_inbox"`
	NameFB           string         `json:"name_fb"`
	UID              string         `json:"uid"`
	FBLink           string         `json:"fb_link"`
	Phone            *string        `json:"phone"`
	Carrier          string         `json:"carrier"`
	CustomerMessages []string       `json:"customer_messages"`
	PageLastMessage  string         `json:"page_last_message"`
	Timestamp        string         `json:"timestamp"`
	FirstMessage     string         `json:"first_message"`
	LastMessages     []ZProfileLine `json:"last_messages"`
}

// ZProfileSend tells the group about a customer. kind is one of the
// fbsales.ZReport* values. It returns an error only when nothing went out
// and a retry could help.
type ZProfileSend func(ctx context.Context, kind string, out *fbsales.ZOutcome) error

// ZProfileLeadHandler receives zProfile's deliveries: every customer is kept
// in the Facebook customer table, merged with the bot's record when it is
// surely the same person, and the group hears about each customer once
// (plus once more when a number arrives, and when they come back after a
// month).
type ZProfileLeadHandler struct {
	key    string
	ledger store.AntCRMDeliveryStore
	store  *fbsales.Store
	// page is the default page when the thread link names none.
	page func(ctx context.Context) string
	send ZProfileSend
	// seen is told about each accepted delivery (the "is zProfile alive"
	// watch).
	seen func(time.Time)
	now  func() time.Time
	zone *time.Location
}

// NewZProfileLeadHandler mounts with the shared key. With no key every call
// is refused with 503.
func NewZProfileLeadHandler(key string, ledger store.AntCRMDeliveryStore) *ZProfileLeadHandler {
	return &ZProfileLeadHandler{key: key, ledger: ledger, now: time.Now, zone: time.FixedZone("ICT", 7*3600)}
}

// SetProcessor wires the customer table, the default page and the group
// report. Until it is called every delivery gets 503.
func (h *ZProfileLeadHandler) SetProcessor(st *fbsales.Store, page func(context.Context) string, send ZProfileSend, seen func(time.Time)) {
	h.store, h.page, h.send, h.seen = st, page, send, seen
}

func (h *ZProfileLeadHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(zProfileLeadPath, h.handle)
	mux.HandleFunc(zProfilePingPath, h.handlePing)
}

// zProfilePingPath is zProfile's "I am running" call, every few minutes, so
// a quiet inbox is not mistaken for a machine that stopped.
const zProfilePingPath = "POST /v1/integrations/zprofile/ping"

func (h *ZProfileLeadHandler) authorized(w http.ResponseWriter, r *http.Request) bool {
	if h.key == "" {
		writeWebhookError(w, http.StatusServiceUnavailable, "receiver has no key yet")
		return false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(h.key)) != 1 {
		slog.Warn("security.zprofile_lead.rejected", "remote", r.RemoteAddr)
		writeWebhookError(w, http.StatusUnauthorized, "rejected")
		return false
	}
	return true
}

func (h *ZProfileLeadHandler) handlePing(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r) {
		return
	}
	if h.seen != nil {
		h.seen(h.now())
	}
	writeWebhookOK(w)
}

// input checks and normalises a delivery.
func (h *ZProfileLeadHandler) input(l *ZProfileLead) (fbsales.ZInput, string) {
	in := fbsales.ZInput{
		ThreadID: strings.TrimSpace(l.ThreadID), ThreadLink: strings.TrimSpace(l.ThreadLink),
		UID: strings.TrimSpace(l.UID), FBLink: strings.TrimSpace(l.FBLink),
		Name: strings.TrimSpace(l.NameInbox), NameFB: strings.TrimSpace(l.NameFB),
		Carrier: clip(l.Carrier, 40), PageLastMessage: clip(l.PageLastMessage, 500),
	}
	if in.ThreadID == "" {
		in.ThreadID = in.UID
	}
	if !zIDOK(in.ThreadID) || (in.UID != "" && !zIDOK(in.UID)) {
		return in, "thread_id (or uid) must be the numeric Facebook id"
	}
	if in.ThreadLink != "" && !strings.HasPrefix(in.ThreadLink, "https://business.facebook.com/") {
		in.ThreadLink = ""
	}
	if in.FBLink != "" && !strings.HasPrefix(in.FBLink, "https://www.facebook.com/") && !strings.HasPrefix(in.FBLink, "https://facebook.com/") {
		in.FBLink = ""
	}
	if in.Name == "" {
		in.Name = in.NameFB
	}
	in.Name = clip(in.Name, 120)

	msgs := l.CustomerMessages
	if len(msgs) == 0 {
		if l.FirstMessage != "" {
			msgs = append(msgs, l.FirstMessage)
		}
		for _, m := range l.LastMessages {
			switch f := strings.ToLower(strings.TrimSpace(m.From)); f {
			case "customer", "khach":
				if m.Text != l.FirstMessage {
					msgs = append(msgs, m.Text)
				}
			default:
				in.PageLastMessage = clip(m.Text, 500)
			}
		}
	}
	if len(msgs) > zProfileMaxMessages {
		msgs = msgs[len(msgs)-zProfileMaxMessages:]
	}
	for _, m := range msgs {
		if m = clip(m, 500); m != "" {
			in.CustomerMessages = append(in.CustomerMessages, m)
		}
	}
	if l.Phone != nil {
		in.Phone = fbsales.FindPhone(*l.Phone)
	}
	if in.Phone == "" {
		for _, m := range in.CustomerMessages {
			if in.Phone = fbsales.FindPhone(m); in.Phone != "" {
				break
			}
		}
	}
	now := h.now()
	ts := strings.TrimSpace(l.Timestamp)
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		in.At = t
	} else if t, err := time.ParseInLocation("2006-01-02T15:04:05", ts, h.zone); err == nil {
		in.At = t
	} else {
		in.At = now
	}
	if in.At.After(now.Add(time.Hour)) {
		in.At = now
	}
	return in, ""
}

func (h *ZProfileLeadHandler) handle(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r) {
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
	in, bad := h.input(&lead)
	if bad != "" {
		writeWebhookError(w, http.StatusBadRequest, bad)
		return
	}
	if h.store == nil || h.send == nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "not ready, try again")
		return
	}
	ctx, cancel := context.WithTimeout(store.WithTenantID(r.Context(), store.MasterTenantID), zProfileWorkTimeout)
	defer cancel()
	now := h.now()
	if h.seen != nil {
		h.seen(now)
	}
	page := fbsales.ZPageID(in.ThreadLink)
	if page == "" && h.page != nil {
		page = h.page(ctx)
	}
	if page == "" {
		writeWebhookError(w, http.StatusServiceUnavailable, "no Facebook page with sales on")
		return
	}

	out, err := h.store.IngestZProfile(ctx, page, in, now)
	if err != nil {
		slog.Warn("zprofile lead: not stored", "error", err)
		writeWebhookError(w, http.StatusServiceUnavailable, "not stored, try again")
		return
	}
	if out.Report == "" {
		writeZProfileStatus(w, "saved", out)
		return
	}
	// The ledger row is the lock: a second delivery of the same customer
	// arriving while this one sends is told "already reported".
	// Keyed by thread (zProfile's own key), so it holds when the customer is
	// later merged into the bot's record.
	lock := ZProfileLedgerPrefix + out.Report + ":" + in.ThreadID
	switch out.Report {
	case fbsales.ZReportPhone:
		lock = ZProfileLedgerPrefix + "phone:" + out.Conv.AnyPhone()
	case fbsales.ZReportReturned:
		lock += ":" + in.At.In(h.zone).Format("20060102")
	}
	first, err := h.ledger.Claim(ctx, store.AntCRMDelivery{
		DeliveryID: lock, Event: ZProfileLedgerPrefix + out.Report, ReceivedAt: now,
	})
	if err != nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "try again")
		return
	}
	if !first {
		// Reported by an earlier delivery whose mark did not reach the
		// table: mark it now, so the table says so.
		if err := h.store.MarkZReported(context.WithoutCancel(ctx), page, out.PSID, out.Report, now); err != nil {
			slog.Warn("zprofile lead: cannot mark an earlier report", "psid", out.PSID, "error", err)
		}
		writeZProfileStatus(w, "already_reported", out)
		return
	}
	if err := h.send(ctx, out.Report, out); err != nil {
		if rerr := h.ledger.Release(context.WithoutCancel(ctx), lock); rerr != nil {
			slog.Warn("zprofile lead: cannot forget a failed report", "error", rerr)
		}
		slog.Warn("zprofile lead: not reported, caller will retry", "kind", out.Report, "error", err)
		writeWebhookError(w, http.StatusServiceUnavailable, "not sent, try again")
		return
	}
	if err := h.store.MarkZReported(context.WithoutCancel(ctx), page, out.PSID, out.Report, h.now()); err != nil {
		slog.Warn("zprofile lead: reported but not marked in the table", "psid", out.PSID, "error", err)
	}
	if err := h.ledger.MarkProcessed(context.WithoutCancel(ctx), lock); err != nil {
		slog.Warn("zprofile lead: cannot mark processed", "error", err)
	}
	writeZProfileStatus(w, "reported_"+out.Report, out)
}

func zIDOK(id string) bool {
	if l := len(id); l < 5 || l > 20 {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}

func writeZProfileStatus(w http.ResponseWriter, status string, out *fbsales.ZOutcome) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok": true, "status": status, "merged_with_bot": out.Merged, "customer": out.PSID,
	})
}
