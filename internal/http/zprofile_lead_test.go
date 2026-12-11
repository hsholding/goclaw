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

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

type zpKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *zpKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}
func (k *zpKV) Set(_ context.Context, key, v string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = v
	return nil
}
func (k *zpKV) Delete(_ context.Context, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}
func (k *zpKV) List(_ context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]string{}
	for a, b := range k.m {
		out[a] = b
	}
	return out, nil
}

const zpBody = `{
  "thread_id": "61592996250140",
  "thread_link": "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&selected_item_id=61592996250140&thread_type=FB_MESSAGE",
  "name_inbox": "Thanh Thủy", "name_fb": "Thanh Thủy", "uid": "61592996250140",
  "fb_link": "https://www.facebook.com/profile.php?id=61592996250140",
  "phone": PHONE, "carrier": "MobiFone",
  "customer_messages": ["Chị cho em xin bảng giá"],
  "page_last_message": "Dạ em gửi chị ạ",
  "timestamp": "2026-12-11T10:35:00"
}`

func zpBodyWith(phone string) string { return strings.Replace(zpBody, "PHONE", phone, 1) }

func zpPost(h *ZProfileLeadHandler, path, auth, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

const zpLead = "/v1/integrations/zprofile/lead"

func zpHandler(t *testing.T, send ZProfileSend) (*ZProfileLeadHandler, *fbsales.Store, *[]time.Time) {
	t.Helper()
	st := fbsales.NewStore(&zpKV{})
	h := NewZProfileLeadHandler("k1", newHSLedger())
	var seen []time.Time
	h.SetProcessor(st, func(context.Context) string { return "310948635434048" }, send, func(at time.Time) { seen = append(seen, at) })
	return h, st, &seen
}

func TestZProfileLeadLinkThenNumberThenNothing(t *testing.T) {
	var kinds []string
	h, st, seen := zpHandler(t, func(_ context.Context, kind string, _ *fbsales.ZOutcome) error {
		kinds = append(kinds, kind)
		return nil
	})
	if rec := zpPost(h, zpLead, "", zpBodyWith("null")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", rec.Code)
	}
	if rec := zpPost(h, zpLead, "Bearer nope", zpBodyWith("null")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", rec.Code)
	}
	rec := zpPost(h, zpLead, "Bearer k1", zpBodyWith("null"))
	if !strings.Contains(rec.Body.String(), `"reported_link"`) {
		t.Fatalf("no number: %d %s", rec.Code, rec.Body)
	}
	if rec = zpPost(h, zpLead, "Bearer k1", zpBodyWith("null")); !strings.Contains(rec.Body.String(), `"saved"`) {
		t.Fatalf("poll again: %s", rec.Body)
	}
	if rec = zpPost(h, zpLead, "Bearer k1", zpBodyWith(`"0937595586"`)); !strings.Contains(rec.Body.String(), `"reported_phone"`) {
		t.Fatalf("number: %s", rec.Body)
	}
	if rec = zpPost(h, zpLead, "Bearer k1", zpBodyWith(`"+84937595586"`)); !strings.Contains(rec.Body.String(), `"saved"`) {
		t.Fatalf("number again: %s", rec.Body)
	}
	if len(kinds) != 2 || kinds[0] != fbsales.ZReportLink || kinds[1] != fbsales.ZReportPhone {
		t.Fatalf("reports: %v", kinds)
	}
	c, _ := st.Get(context.Background(), "310948635434048", "zp_61592996250140")
	if c == nil || c.ReportedAt.IsZero() || c.LinkReportedAt.IsZero() || c.PhoneSource != fbsales.PhoneFromZProfile || c.Carrier != "MobiFone" {
		t.Fatalf("table: %+v", c)
	}
	if len(*seen) != 4 {
		t.Fatalf("watch saw %d deliveries", len(*seen))
	}
}

func TestZProfileLeadFailedSendIsRetried(t *testing.T) {
	fail := true
	h, st, _ := zpHandler(t, func(context.Context, string, *fbsales.ZOutcome) error {
		if fail {
			return errors.New("queue full")
		}
		return nil
	})
	if rec := zpPost(h, zpLead, "Bearer k1", zpBodyWith("null")); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed send: %d", rec.Code)
	}
	c, _ := st.Get(context.Background(), "310948635434048", "zp_61592996250140")
	if c == nil || !c.LinkReportedAt.IsZero() {
		t.Fatalf("kept but must not be marked reported: %+v", c)
	}
	fail = false
	if rec := zpPost(h, zpLead, "Bearer k1", zpBodyWith("null")); !strings.Contains(rec.Body.String(), `"reported_link"`) {
		t.Fatalf("retry: %s", rec.Body)
	}
}

func TestZProfileLeadRejectsBadIDsAndAnswersPing(t *testing.T) {
	h, _, seen := zpHandler(t, func(context.Context, string, *fbsales.ZOutcome) error { return nil })
	body := strings.Replace(zpBodyWith("null"), `"thread_id": "61592996250140"`, `"thread_id": "../x"`, 1)
	if rec := zpPost(h, zpLead, "Bearer k1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
	if rec := zpPost(h, "/v1/integrations/zprofile/ping", "Bearer k1", ""); rec.Code != http.StatusOK || len(*seen) != 1 {
		t.Fatalf("ping: %d %d", rec.Code, len(*seen))
	}
	if rec := zpPost(h, "/v1/integrations/zprofile/ping", "Bearer x", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("ping wrong key: %d", rec.Code)
	}
}

func TestZProfileLeadReadsTheFirstPayloadShape(t *testing.T) {
	var got *fbsales.ZOutcome
	h, _, _ := zpHandler(t, func(_ context.Context, _ string, out *fbsales.ZOutcome) error {
		got = out
		return nil
	})
	old := `{"name_inbox":"Thạch Thủy","uid":"100072761557265","fb_link":"https://www.facebook.com/x/","phone":null,
	  "first_message":"Chị cho em xin sdt","last_messages":[{"from":"customer","text":"Số chị 0979 671 867"},{"from":"page","text":"Dạ em gọi"}],
	  "timestamp":"2026-12-11T10:35:00"}`
	if rec := zpPost(h, zpLead, "Bearer k1", old); !strings.Contains(rec.Body.String(), `"reported_phone"`) {
		t.Fatalf("old shape: %s", rec.Body)
	}
	if got.Conv.Phone != "0979671867" || got.Conv.PhoneSource != fbsales.PhoneFromCustomer || got.Conv.ZPageLast != "Dạ em gọi" {
		t.Fatalf("got %+v", got.Conv)
	}
}

func TestZProfileLeadWithoutKeyIsNotReady(t *testing.T) {
	if rec := zpPost(NewZProfileLeadHandler("", newHSLedger()), zpLead, "Bearer x", zpBodyWith("null")); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", rec.Code)
	}
}
