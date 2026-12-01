package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const hsKey = "khoa-thu-hs-studio"

type hsLedger struct {
	mu        sync.Mutex
	rows      map[string]bool
	processed map[string]bool
	failClaim bool
}

func newHSLedger() *hsLedger {
	return &hsLedger{rows: map[string]bool{}, processed: map[string]bool{}}
}

func (l *hsLedger) Claim(_ context.Context, d store.AntCRMDelivery) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failClaim {
		return false, errors.New("db down")
	}
	if len(d.Payload) != 0 {
		panic("HS Studio rows must carry no payload, or Ant CRM's recovery would pick them up")
	}
	if l.rows[d.DeliveryID] {
		return false, nil
	}
	l.rows[d.DeliveryID] = true
	return true, nil
}

func (l *hsLedger) MarkProcessed(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.processed[id] = true
	return nil
}

func (l *hsLedger) PurgeBefore(context.Context, time.Time) (int64, error) { return 0, nil }

func (l *hsLedger) ListUnprocessed(context.Context, time.Time, time.Time, int) ([]store.AntCRMDelivery, error) {
	return nil, nil
}

func (l *hsLedger) Release(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.rows, id)
	return nil
}

var hsNow = time.Date(2026, 11, 26, 14, 30, 0, 0, time.FixedZone("ICT", 7*3600))

func hsBody(id, kind, at string) string {
	return `{"ma_su_kien":"` + id + `","su_kien":"` + kind + `","luc":"` + at + `",` +
		`"nguoi":{"ma_nhan_su":"HS0008","ten_hien":"Mai"},"viec":{"tieu_de":"T"},` +
		`"drive":{"thu_muc":"https://drive.google.com/drive/folders/x"},"loi_nhan":"x"}`
}

func newHS(t *testing.T, process func(context.Context, *hsstudio.Event) error) (*HSStudioWebhookHandler, *hsLedger) {
	t.Helper()
	l := newHSLedger()
	h := NewHSStudioWebhookHandler(hsKey, l)
	h.now = func() time.Time { return hsNow }
	h.SetProcessor(process)
	return h, l
}

func postHS(h *HSStudioWebhookHandler, body, auth, sig string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/integrations/hs-studio/webhook", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if sig != "" {
		req.Header.Set(hsstudio.HeaderSignature, sig)
	}
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func postSignedHS(h *HSStudioWebhookHandler, body string) *httptest.ResponseRecorder {
	return postHS(h, body, "Bearer "+hsKey, hsstudio.Sign(hsKey, []byte(body)))
}

func TestHSStudioAPublishedVideoIsSentOnceThenRepeatsAreAcknowledged(t *testing.T) {
	calls := 0
	h, l := newHS(t, func(_ context.Context, ev *hsstudio.Event) error {
		calls++
		if ev.Person.Code != "HS0008" {
			t.Errorf("person = %q", ev.Person.Code)
		}
		return nil
	})
	body := hsBody("ev-1", "xuat-xong", "2026-11-26T14:26:20+0700")
	for i := 0; i < 3; i++ {
		if rec := postSignedHS(h, body); rec.Code != http.StatusOK {
			t.Fatalf("try %d: status %d %s", i, rec.Code, rec.Body)
		}
	}
	if calls != 1 {
		t.Fatalf("processed %d times, want once", calls)
	}
	if !l.processed["hs-studio:ev-1"] {
		t.Fatal("the event should be marked done under the prefixed key")
	}
}

func TestHSStudioWhenNothingCouldBeSentTheClaimIsDroppedAndHSStudioRetries(t *testing.T) {
	fail := true
	calls := 0
	h, _ := newHS(t, func(context.Context, *hsstudio.Event) error {
		calls++
		if fail {
			return errors.New("zalo offline")
		}
		return nil
	})
	body := hsBody("ev-2", "xuat-xong", "2026-11-26T14:26:20+0700")
	if rec := postSignedHS(h, body); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 so HS Studio resends", rec.Code)
	}
	fail = false
	if rec := postSignedHS(h, body); rec.Code != http.StatusOK {
		t.Fatalf("retry status %d", rec.Code)
	}
	if calls != 2 {
		t.Fatalf("the retry must be processed, calls = %d", calls)
	}
}

func TestHSStudioUnsignedOrForgedDeliveriesAreRefusedUntouched(t *testing.T) {
	h, l := newHS(t, func(context.Context, *hsstudio.Event) error {
		t.Error("a refused delivery reached the processor")
		return nil
	})
	body := hsBody("ev-3", "xuat-xong", "2026-11-26T14:26:20+0700")
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"nothing":        postHS(h, body, "", ""),
		"bearer only":    postHS(h, body, "Bearer "+hsKey, ""),
		"signature only": postHS(h, body, "", hsstudio.Sign(hsKey, []byte(body))),
		"wrong key":      postHS(h, body, "Bearer khac", hsstudio.Sign("khac", []byte(body))),
		"body changed":   postHS(h, body+" ", "Bearer "+hsKey, hsstudio.Sign(hsKey, []byte(body))),
	} {
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
		if got := rec.Body.String(); strings.Contains(got, "signature") || strings.Contains(got, "authorization") {
			t.Errorf("%s: the refusal explains itself: %s", name, got)
		}
	}
	if len(l.rows) != 0 {
		t.Fatal("a refused delivery was recorded")
	}
}

func TestHSStudioWithNoKeyEverythingIsRefusedAsNotReady(t *testing.T) {
	h := NewHSStudioWebhookHandler("", newHSLedger())
	body := hsBody("ev-4", "xuat-xong", "2026-11-26T14:26:20+0700")
	if rec := postHS(h, body, "Bearer ", hsstudio.Sign("", []byte(body))); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", rec.Code)
	}
}

func TestHSStudioOldOrFutureEventsAreRefused(t *testing.T) {
	h, l := newHS(t, func(context.Context, *hsstudio.Event) error { return nil })
	for _, at := range []string{"2026-11-10T09:00:00+0700", "2026-11-26T18:00:00+0700", ""} {
		if rec := postSignedHS(h, hsBody("ev-"+at, "xuat-xong", at)); rec.Code != http.StatusBadRequest {
			t.Errorf("luc %q: status %d, want 400", at, rec.Code)
		}
	}
	if len(l.rows) != 0 {
		t.Fatal("a refused event was recorded")
	}
}

func TestHSStudioDraftsAreAcknowledgedAndLeftAlone(t *testing.T) {
	h, l := newHS(t, func(context.Context, *hsstudio.Event) error {
		t.Error("a draft reached the processor")
		return nil
	})
	if rec := postSignedHS(h, hsBody("ev-5", "nhap-xong", "2026-11-26T14:26:20+0700")); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if len(l.rows) != 0 {
		t.Fatal("a draft was recorded")
	}
}

func TestHSStudioATestWithoutAnIDIsHandledOncePerBody(t *testing.T) {
	calls := 0
	h, _ := newHS(t, func(_ context.Context, ev *hsstudio.Event) error {
		calls++
		if ev.Kind != hsstudio.EventTest {
			t.Errorf("kind = %q", ev.Kind)
		}
		return nil
	})
	body := `{"su_kien":"thu","luc":"2026-11-26T14:29:00+0700","nguoi":{"ten_dang_nhap":"thanh"},"loi_nhan":"HS Studio gửi thử"}`
	for i := 0; i < 2; i++ {
		if rec := postSignedHS(h, body); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("the same test body twice is one delivery, calls = %d", calls)
	}
}

func TestHSStudioWhenTheLedgerFailsHSStudioIsAskedToRetry(t *testing.T) {
	h, l := newHS(t, func(context.Context, *hsstudio.Event) error {
		t.Error("processed without a record")
		return nil
	})
	l.failClaim = true
	if rec := postSignedHS(h, hsBody("ev-6", "xuat-xong", "2026-11-26T14:26:20+0700")); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
}
