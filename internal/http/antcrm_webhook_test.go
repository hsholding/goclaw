package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const hookSecret = "whsec_test"

// ledger is an in-memory stand-in for the delivery table. The real one is
// backed by a database precisely so it survives a restart; this one only has
// to prove the handler asks it the right question.
type ledger struct {
	mu        sync.Mutex
	claimed   map[string]int
	processed []string
	failClaim error
	// unprocessed is what ListUnprocessed hands back.
	unprocessed []store.AntCRMDelivery
}

func newLedger() *ledger { return &ledger{claimed: map[string]int{}} }

func (l *ledger) Claim(_ context.Context, d store.AntCRMDelivery) (bool, error) {
	if l.failClaim != nil {
		return false, l.failClaim
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.claimed[d.DeliveryID]++
	return l.claimed[d.DeliveryID] == 1, nil
}

func (l *ledger) MarkProcessed(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.processed = append(l.processed, id)
	return nil
}

func (l *ledger) PurgeBefore(context.Context, time.Time) (int64, error) { return 0, nil }

func (l *ledger) ListUnprocessed(context.Context, time.Time, time.Time, int) ([]store.AntCRMDelivery, error) {
	return l.unprocessed, nil
}

func (l *ledger) Release(context.Context, string) error { return nil }

func post(t *testing.T, h *AntCRMWebhookHandler, delivery, event, body string, sign bool, at time.Time) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/v1/integrations/ant-crm/webhook", strings.NewReader(body))
	req.Header.Set(antcrm.HeaderDelivery, delivery)
	req.Header.Set(antcrm.HeaderEvent, event)
	if sign {
		ts := at.Unix()
		req.Header.Set(antcrm.HeaderTimestamp, strconv.FormatInt(ts, 10))
		req.Header.Set(antcrm.HeaderSignature, antcrm.Sign(hookSecret, ts, []byte(body)))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func assignedBody(occurred string) string {
	return `{"event":"crm.assigned","data":{"occurredAt":"` + occurred + `","customer":{"id":"c1"}}}`
}

func TestASignedDeliveryIsAcceptedAndProcessedOnce(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)

	var mu sync.Mutex
	var seen []string
	done := make(chan struct{}, 4)
	h.SetProcessor(func(_ context.Context, event string, _ []byte) {
		mu.Lock()
		seen = append(seen, event)
		mu.Unlock()
		done <- struct{}{}
	})

	rec := post(t, h, "d-1", "crm.assigned", assignedBody("2026-11-13T09:12:03.418Z"), true, time.Now())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	<-done

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "crm.assigned" {
		t.Errorf("processed %v, want one crm.assigned", seen)
	}
}

// The behaviour the whole ledger exists for: Ant CRM retries, and an operator
// can press "Gửi lại" on a delivery that already succeeded. Both arrive with
// the same id, and must not reach the part that messages people twice.
func TestARedeliveryIsAcknowledgedButNotProcessedAgain(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)

	var runs int
	var mu sync.Mutex
	done := make(chan struct{}, 4)
	h.SetProcessor(func(context.Context, string, []byte) {
		mu.Lock()
		runs++
		mu.Unlock()
		done <- struct{}{}
	})

	body := assignedBody("2026-11-13T09:12:03.418Z")
	for i := range 3 {
		rec := post(t, h, "d-same", "crm.assigned", body, true, time.Now())
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: status = %d, want 200", i+1, rec.Code)
		}
	}
	<-done // only the first may run

	mu.Lock()
	defer mu.Unlock()
	if runs != 1 {
		t.Errorf("the work ran %d times for one delivery id, want 1", runs)
	}
}

func TestAnUnsignedOrForgedDeliveryIsRefusedAndNeverRecorded(t *testing.T) {
	cases := map[string]func() *httptest.ResponseRecorder{}
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)
	h.SetProcessor(func(context.Context, string, []byte) {
		t.Error("work ran for a delivery that was not verified")
	})

	body := assignedBody("2026-11-13T09:12:03.418Z")
	cases["no signature at all"] = func() *httptest.ResponseRecorder {
		return post(t, h, "d-2", "crm.assigned", body, false, time.Now())
	}
	cases["signed too long ago"] = func() *httptest.ResponseRecorder {
		return post(t, h, "d-3", "crm.assigned", body, true, time.Now().Add(-30*time.Minute))
	}

	for name, run := range cases {
		rec := run()
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
	if len(l.claimed) != 0 {
		t.Errorf("a refused delivery reached the ledger: %v", l.claimed)
	}
}

// A body altered after signing must fail, or the signature guarantees nothing.
func TestABodyChangedAfterSigningIsRefused(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)

	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	original := assignedBody("2026-11-13T09:12:03.418Z")
	ts := time.Now().Unix()

	req := httptest.NewRequest(http.MethodPost, "/v1/integrations/ant-crm/webhook",
		strings.NewReader(strings.Replace(original, `"c1"`, `"c2"`, 1)))
	req.Header.Set(antcrm.HeaderDelivery, "d-4")
	req.Header.Set(antcrm.HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(antcrm.HeaderSignature, antcrm.Sign(hookSecret, ts, []byte(original)))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

// Before the secret is handed over the endpoint must exist and refuse, so the
// other side can see it is there without it falling open.
func TestWithNoSecretTheEndpointRefusesEverything(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler("", l)
	rec := post(t, h, "d-5", "crm.assigned", assignedBody("2026-11-13T09:12:03.418Z"), true, time.Now())
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

// The "Gửi thử" button. It carries no customer, so it is acknowledged and
// nothing else — in particular it must not fill the ledger.
func TestTheTestDeliveryIsAcknowledgedWithoutBeingRecorded(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)
	h.SetProcessor(func(context.Context, string, []byte) {
		t.Error("the test delivery was processed as a real event")
	})

	rec := post(t, h, "d-test", antcrm.EventTest, `{"event":"webhook.test","data":{}}`, true, time.Now())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if len(l.claimed) != 0 {
		t.Errorf("the test delivery was recorded: %v", l.claimed)
	}
}

// If the ledger is unreachable the gateway must NOT pretend success: losing
// an event is worse than handling it late, and Ant CRM only retries on non-2xx.
func TestWhenTheLedgerFailsAntCRMIsAskedToRetry(t *testing.T) {
	l := newLedger()
	l.failClaim = context.DeadlineExceeded
	h := NewAntCRMWebhookHandler(hookSecret, l)
	h.SetProcessor(func(context.Context, string, []byte) {
		t.Error("work ran although the delivery could not be recorded")
	})

	rec := post(t, h, "d-6", "crm.assigned", assignedBody("2026-11-13T09:12:03.418Z"), true, time.Now())
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500 so Ant CRM retries", rec.Code)
	}
}

// The refusal must not say which check failed.
func TestARefusalDoesNotExplainItself(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)
	rec := post(t, h, "d-7", "crm.assigned", assignedBody("2026-11-13T09:12:03.418Z"), false, time.Now())

	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	msg, _ := got["error"].(string)
	for _, leak := range []string{"signature", "timestamp", "secret", "replay", "stale"} {
		if strings.Contains(strings.ToLower(msg), leak) {
			t.Errorf("the refusal mentions %q: %q", leak, msg)
		}
	}
}

// The delivery id is a header the signature does not cover. The same signed
// body sent again under a new id must not reach the people it names twice.
func TestAReplayUnderANewDeliveryIDIsNotProcessedAgain(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)
	var runs int
	var mu sync.Mutex
	done := make(chan struct{}, 4)
	h.SetProcessor(func(context.Context, string, []byte) {
		mu.Lock()
		runs++
		mu.Unlock()
		done <- struct{}{}
	})

	body := assignedBody("2026-11-13T09:12:03.418Z")
	now := time.Now()
	if rec := post(t, h, "d-real", "crm.assigned", body, true, now); rec.Code != http.StatusOK {
		t.Fatalf("first delivery: status %d", rec.Code)
	}
	<-done
	if rec := post(t, h, "d-forged", "crm.assigned", body, true, now); rec.Code != http.StatusOK {
		t.Fatalf("replay: status %d, want 200 so nothing is retried", rec.Code)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if runs != 1 {
		t.Errorf("the same signed body was processed %d times, want 1", runs)
	}
}

// A restart between "accepted" and "done" must not swallow the notice: Ant
// CRM has its 2xx and will never send it again.
func TestDeliveriesARestartInterruptedAreFinished(t *testing.T) {
	l := newLedger()
	l.unprocessed = []store.AntCRMDelivery{
		{DeliveryID: "d-cut-1", Event: "crm.assigned", Payload: []byte(`{"event":"crm.assigned"}`)},
		{DeliveryID: "d-cut-2", Event: "crm.care_changed", Payload: []byte(`{"event":"crm.care_changed"}`)},
	}
	h := NewAntCRMWebhookHandler(hookSecret, l)
	var seen []string
	h.SetProcessor(func(_ context.Context, event string, _ []byte) { seen = append(seen, event) })

	if n := h.Recover(context.Background()); n != 2 {
		t.Fatalf("recovered %d deliveries, want 2", n)
	}
	if len(seen) != 2 || len(l.processed) != 2 {
		t.Errorf("processed %v and marked %v, want both deliveries done", seen, l.processed)
	}
}

// The id inside the signed body is the one that counts. A header that says
// otherwise has been changed on the way, and the delivery is refused.
func TestAHeaderThatDisagreesWithTheSignedIDIsRefused(t *testing.T) {
	l := newLedger()
	h := NewAntCRMWebhookHandler(hookSecret, l)
	ran := make(chan struct{}, 2)
	h.SetProcessor(func(context.Context, string, []byte) { ran <- struct{}{} })

	body := `{"deliveryId":"dlv-signed","event":"crm.assigned","data":{"occurredAt":"2026-11-15T03:00:00.123Z","customer":{"id":"c1"}}}`
	if rec := post(t, h, "dlv-forged", "crm.assigned", body, true, time.Now()); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(l.claimed) != 0 {
		t.Errorf("a refused delivery was recorded: %v", l.claimed)
	}

	// With a matching header it is accepted, and recorded under the signed id.
	if rec := post(t, h, "dlv-signed", "crm.assigned", body, true, time.Now()); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	<-ran
	if l.claimed["dlv-signed"] != 1 {
		t.Errorf("claimed %v, want the signed id", l.claimed)
	}
}
