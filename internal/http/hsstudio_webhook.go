package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// hsStudioWebhookPath is where HS Studio sends its notices. Like the Ant CRM
// path, it is opened to the Internet on its own; nothing else on this port is.
const hsStudioWebhookPath = "POST /v1/integrations/hs-studio/webhook"

const (
	// A notice is a few kilobytes. The bound keeps an unauthenticated caller
	// from making the gateway read without limit before the first check.
	hsStudioMaxBody = 1 << 20
	// HS Studio retries for about four and a half hours and its admin can
	// resend by hand. A week covers both; an older event is stale news, and
	// refusing it is what stops a copied delivery from being replayed after
	// the ledger has forgotten it (the ledger keeps rows 30 days).
	hsStudioMaxAge = 7 * 24 * time.Hour
	// How far ahead of this clock an event may be dated.
	hsStudioMaxAhead = time.Hour
	// HS Studio waits 30 seconds for an answer. The work is done before
	// answering, so it has to fit well inside that.
	hsStudioWorkTimeout = 20 * time.Second
	// Keys in the shared delivery ledger start with this, so they can never
	// collide with Ant CRM's.
	HSStudioLedgerPrefix = "hs-studio:"
)

// HSStudioWebhookHandler receives HS Studio's notices.
//
// Unlike the Ant CRM receiver, it does the work before answering. HS Studio
// resends anything that did not get a 2xx, so when the bot cannot send yet —
// Zalo offline, the send queue full — the claim is dropped and HS Studio is
// told to try again. That is the whole of the recovery: nothing is accepted
// and then lost to a restart.
type HSStudioWebhookHandler struct {
	key    string
	ledger store.AntCRMDeliveryStore
	// process passes one event on. It returns an error only when nothing
	// went out and a retry could help.
	process func(ctx context.Context, ev *hsstudio.Event) error
	now     func() time.Time
}

// NewHSStudioWebhookHandler mounts with the shared key. With no key every
// delivery is refused with 503: the route is there, this gateway is not ready.
func NewHSStudioWebhookHandler(key string, ledger store.AntCRMDeliveryStore) *HSStudioWebhookHandler {
	return &HSStudioWebhookHandler{key: key, ledger: ledger, now: time.Now}
}

// SetProcessor wires what happens to an accepted event.
func (h *HSStudioWebhookHandler) SetProcessor(fn func(ctx context.Context, ev *hsstudio.Event) error) {
	h.process = fn
}

// Ledger is the store that remembers which events were handled.
func (h *HSStudioWebhookHandler) Ledger() store.AntCRMDeliveryStore { return h.ledger }

func (h *HSStudioWebhookHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc(hsStudioWebhookPath, h.handle)
}

func (h *HSStudioWebhookHandler) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hsStudioMaxBody))
	if err != nil {
		writeWebhookError(w, http.StatusBadRequest, "could not read the body")
		return
	}
	if err := hsstudio.Verify(h.key, r.Header.Get("Authorization"), r.Header.Get(hsstudio.HeaderSignature), body); err != nil {
		// Logged, never returned: the caller learns only "rejected". The
		// headers themselves are not logged — one of them is the key.
		slog.Warn("security.hs_studio_webhook.rejected",
			"reason", err.Error(), "event", r.Header.Get(hsstudio.HeaderEvent), "remote", r.RemoteAddr)
		status := http.StatusUnauthorized
		if errors.Is(err, hsstudio.ErrNoKey) {
			status = http.StatusServiceUnavailable
		}
		writeWebhookError(w, status, "rejected")
		return
	}

	// Everything below reads the signed body, never the headers: X-HS-Su-Kien
	// is outside the signature.
	ev, err := hsstudio.Parse(body)
	if err != nil {
		writeWebhookError(w, http.StatusBadRequest, "body is not JSON")
		return
	}
	at, err := ev.Time()
	if err != nil {
		writeWebhookError(w, http.StatusBadRequest, "luc is missing or unreadable")
		return
	}
	now := h.now()
	if now.Sub(at) > hsStudioMaxAge || at.Sub(now) > hsStudioMaxAhead {
		slog.Warn("security.hs_studio_webhook.stale",
			"event_id", ev.ID, "kind", ev.Kind, "at", at, "remote", r.RemoteAddr)
		writeWebhookError(w, http.StatusBadRequest, "event is too old or dated in the future")
		return
	}

	switch ev.Kind {
	case hsstudio.EventPublished, hsstudio.EventFailed, hsstudio.EventTest:
	default:
		// Drafts and anything newer are acknowledged and left alone, so HS
		// Studio does not retry them for hours.
		slog.Info("hs studio webhook: event not handled, acknowledged", "kind", ev.Kind, "event_id", ev.ID)
		writeWebhookOK(w)
		return
	}
	if h.process == nil || h.ledger == nil {
		writeWebhookError(w, http.StatusServiceUnavailable, "not ready")
		return
	}

	key := ev.ID
	if key == "" || len(key) > 200 {
		// The test event has no id. Its body has a time, so the same body
		// twice is the same delivery.
		sum := sha256.Sum256(body)
		key = "body:" + hex.EncodeToString(sum[:])
	}
	key = HSStudioLedgerPrefix + key
	occurred := at
	// No payload is stored: HS Studio resends what failed, so there is
	// nothing to recover from the ledger. A row without a payload is also
	// one the Ant CRM receiver's recovery never picks up.
	first, err := h.ledger.Claim(r.Context(), store.AntCRMDelivery{
		DeliveryID: key, Event: HSStudioLedgerPrefix + ev.Kind, OccurredAt: &occurred, ReceivedAt: now,
	})
	if err != nil {
		slog.Error("hs studio webhook: cannot record the event", "event_id", ev.ID, "error", err)
		writeWebhookError(w, http.StatusInternalServerError, "could not record the event")
		return
	}
	if !first {
		slog.Info("hs studio webhook: event already handled, ignoring", "event_id", ev.ID, "kind", ev.Kind)
		writeWebhookOK(w)
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), hsStudioWorkTimeout)
	defer cancel()
	if err := h.process(ctx, ev); err != nil {
		slog.Warn("hs studio webhook: nothing could be sent yet, asking HS Studio to retry",
			"event_id", ev.ID, "kind", ev.Kind, "error", err)
		relCtx, relCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer relCancel()
		if rErr := h.ledger.Release(relCtx, key); rErr != nil {
			// The retry will be taken for a repeat and dropped. Loud,
			// because the person never gets their video.
			slog.Error("hs studio webhook: cannot drop the claim, the retry will be ignored",
				"event_id", ev.ID, "error", rErr)
		}
		writeWebhookError(w, http.StatusServiceUnavailable, "could not deliver yet")
		return
	}
	if err := h.ledger.MarkProcessed(ctx, key); err != nil {
		slog.Warn("hs studio webhook: could not mark processed", "event_id", ev.ID, "error", err)
	}
	slog.Info("hs studio webhook: handled", "event_id", ev.ID, "kind", ev.Kind)
	writeWebhookOK(w)
}
