package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// antcrmWebhookPath is the one path exposed to the Internet for this
// integration. The gateway's other routes stay on the internal port.
const antcrmWebhookPath = "POST /v1/integrations/ant-crm/webhook"

// maxWebhookBody bounds what the endpoint will read. The signature covers
// the whole body, so a caller cannot make the gateway buy an unbounded read
// before the first check runs.
const maxWebhookBody = 2 << 20 // 2 MiB

// AntCRMWebhookHandler receives customer events from Ant CRM.
//
// The order of checks is deliberate and is the whole security of this path:
// read a bounded body → verify the signature and freshness → claim the
// delivery id → answer 2xx → do the work in the background. Nothing before
// the signature check touches a store, and nothing after the claim runs
// twice for the same delivery.
type AntCRMWebhookHandler struct {
	secret     string
	deliveries store.AntCRMDeliveryStore
	// process does the real work once a delivery is accepted. It runs
	// detached from the request so Ant CRM's worker is never held waiting,
	// and may be nil while the handler is only acknowledging deliveries.
	process func(ctx context.Context, event string, payload []byte)
	// started is when this process began accepting deliveries; Recover only
	// touches what arrived before it.
	started time.Time
}

func NewAntCRMWebhookHandler(secret string, deliveries store.AntCRMDeliveryStore) *AntCRMWebhookHandler {
	return &AntCRMWebhookHandler{secret: secret, deliveries: deliveries, started: time.Now()}
}

// How far back Recover looks, and how long the ledger keeps a row.
//
// A notice about a hand-over is worth passing on half an hour late and not a
// day late. The ledger only has to outlast Ant CRM's retries and an
// operator's "Gửi lại"; the payloads hold customers' names and phone numbers,
// which is a reason to keep them no longer than that.
const (
	recoverWindow   = 30 * time.Minute
	ledgerRetention = 30 * 24 * time.Hour
)

// Recover finishes deliveries a restart interrupted.
//
// A delivery is claimed, answered, and then worked on in the background. If
// the gateway stops in between, Ant CRM has its 2xx and will never resend —
// and the salesperson is never told about the customer they were just given.
// Only deliveries accepted before this process started are picked up, so
// nothing the current process is already working on is done twice. A
// delivery cut off half-way through a bulk change may repeat a message; a
// repeat is the better of the two failures.
func (h *AntCRMWebhookHandler) Recover(ctx context.Context) int {
	if h == nil || h.process == nil || h.deliveries == nil {
		return 0
	}
	rows, err := h.deliveries.ListUnprocessed(ctx, h.started.Add(-recoverWindow), h.started, 0)
	if err != nil {
		slog.Warn("antcrm webhook: cannot look for interrupted deliveries", "error", err)
		return 0
	}
	for _, d := range rows {
		h.process(ctx, d.Event, d.Payload)
		if err := h.deliveries.MarkProcessed(ctx, d.DeliveryID); err != nil {
			slog.Warn("antcrm webhook: could not mark processed", "delivery", d.DeliveryID, "error", err)
		}
	}
	if len(rows) > 0 {
		slog.Info("antcrm webhook: finished deliveries a restart interrupted", "count", len(rows))
	}
	return len(rows)
}

// Sweep drops ledger rows past their retention. Returns how many went.
func (h *AntCRMWebhookHandler) Sweep(ctx context.Context) int64 {
	if h == nil || h.deliveries == nil {
		return 0
	}
	n, err := h.deliveries.PurgeBefore(ctx, time.Now().Add(-ledgerRetention))
	if err != nil {
		slog.Warn("antcrm webhook: cannot sweep the delivery ledger", "error", err)
		return 0
	}
	if n > 0 {
		slog.Info("antcrm webhook: swept old deliveries", "count", n)
	}
	return n
}

// SetProcessor wires what happens after a delivery is accepted.
func (h *AntCRMWebhookHandler) SetProcessor(fn func(ctx context.Context, event string, payload []byte)) {
	h.process = fn
}

func (h *AntCRMWebhookHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(antcrmWebhookPath, h.handle)
}

// envelope is only the part of a delivery this handler needs to decide what
// to do. The rest is handed to the processor untouched.
type envelope struct {
	// DeliveryID is the delivery's id inside the signed body. The header of
	// the same name is outside the signature, so this is the one to trust.
	// Empty on deliveries from a CRM that does not send it yet.
	DeliveryID string `json:"deliveryId"`
	Event      string `json:"event"`
	Data       struct {
		OccurredAt time.Time `json:"occurredAt"`
	} `json:"data"`
}

func (h *AntCRMWebhookHandler) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeWebhookError(w, http.StatusBadRequest, "could not read the body")
		return
	}

	delivery := r.Header.Get(antcrm.HeaderDelivery)
	event := r.Header.Get(antcrm.HeaderEvent)

	if err := antcrm.Verify(h.secret, r.Header.Get(antcrm.HeaderSignature),
		r.Header.Get(antcrm.HeaderTimestamp), body, time.Now()); err != nil {
		// The reason is logged, never returned: an unauthenticated caller
		// must not learn which check it failed.
		slog.Warn("security.antcrm_webhook.rejected",
			"reason", err.Error(), "delivery", delivery, "event", event, "remote", r.RemoteAddr)
		status := http.StatusUnauthorized
		if errors.Is(err, antcrm.ErrNoSecret) {
			// Nothing is wrong with the caller; this gateway is not ready.
			status = http.StatusServiceUnavailable
		}
		writeWebhookError(w, status, "rejected")
		return
	}

	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		writeWebhookError(w, http.StatusBadRequest, "body is not JSON")
		return
	}
	// The signed id wins. A header that disagrees with it means somebody
	// changed the header on the way — the only reason to do that is to get a
	// delivery past the ledger a second time.
	if env.DeliveryID != "" {
		if delivery != "" && delivery != env.DeliveryID {
			slog.Warn("security.antcrm_webhook.delivery_id_mismatch",
				"header", delivery, "signed", env.DeliveryID, "event", event, "remote", r.RemoteAddr)
			writeWebhookError(w, http.StatusBadRequest, "rejected")
			return
		}
		delivery = env.DeliveryID
	}
	if delivery == "" {
		writeWebhookError(w, http.StatusBadRequest, "missing "+antcrm.HeaderDelivery)
		return
	}
	if env.Event != "" {
		event = env.Event
	}

	// A test delivery proves the path works. It carries no customer, so it is
	// acknowledged without being recorded or acted on.
	if event == antcrm.EventTest {
		slog.Info("antcrm webhook: test delivery accepted", "delivery", delivery)
		writeWebhookOK(w)
		return
	}

	rec := store.AntCRMDelivery{
		DeliveryID: delivery,
		Event:      event,
		ReceivedAt: time.Now(),
		Payload:    body,
	}
	if !env.Data.OccurredAt.IsZero() {
		t := env.Data.OccurredAt
		rec.OccurredAt = &t
	}

	first, err := h.deliveries.Claim(r.Context(), rec)
	if err != nil {
		// Answer 5xx so Ant CRM retries: losing an event is worse than
		// handling it a little late, and the ledger is what makes the retry
		// safe.
		slog.Error("antcrm webhook: cannot record the delivery",
			"delivery", delivery, "event", event, "error", err)
		writeWebhookError(w, http.StatusInternalServerError, "could not record the delivery")
		return
	}
	if !first {
		// Ant CRM retried, or an operator pressed "Gửi lại". Already done.
		slog.Info("antcrm webhook: delivery already handled, ignoring",
			"delivery", delivery, "event", event)
		writeWebhookOK(w)
		return
	}

	// The delivery id travels in a header the signature does not cover. A
	// captured delivery replayed inside the replay window under a made-up id
	// is validly signed and has never been seen — so the body is claimed as
	// well. Every event carries its own time, so two real events never share
	// a body; the same body under a second id is a replay.
	sum := sha256.Sum256(body)
	bodyKey := "body:" + hex.EncodeToString(sum[:])
	fresh, err := h.deliveries.Claim(r.Context(), store.AntCRMDelivery{
		DeliveryID: bodyKey, Event: event, ReceivedAt: rec.ReceivedAt,
	})
	switch {
	case err != nil:
		// The delivery itself is recorded, so a retry would be ignored and
		// the event lost. This second check is hardening; carry on without it.
		slog.Warn("antcrm webhook: cannot record the body hash, continuing",
			"delivery", delivery, "error", err)
	case !fresh:
		slog.Warn("security.antcrm_webhook.replayed_body",
			"delivery", delivery, "event", event, "remote", r.RemoteAddr)
		if err := h.deliveries.MarkProcessed(r.Context(), delivery); err != nil {
			slog.Warn("antcrm webhook: could not mark processed", "delivery", delivery, "error", err)
		}
		writeWebhookOK(w)
		return
	}

	// Answer first, work after: Ant CRM gives a delivery 15 seconds, and a
	// slow reply would make it retry something already in hand.
	if h.process != nil {
		payload := body
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
			defer cancel()
			h.process(ctx, event, payload)
			if err := h.deliveries.MarkProcessed(ctx, delivery); err != nil {
				slog.Warn("antcrm webhook: could not mark processed",
					"delivery", delivery, "error", err)
			}
		}()
	}

	slog.Info("antcrm webhook: accepted", "delivery", delivery, "event", event)
	writeWebhookOK(w)
}

func writeWebhookOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func writeWebhookError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
}
