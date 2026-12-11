package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const zpBody = `{
  "name_inbox": "Thạch Thủy", "name_fb": "Thạch Thủy", "uid": "100072761557265",
  "fb_link": "https://www.facebook.com/x/", "phone": null,
  "first_message": "Chị cho em xin sdt bên em gửi bảng giá cho ah",
  "last_messages": [
    {"from": "customer", "text": "Số chị 0979 671 867 nhé"},
    {"from": "page", "text": "Dạ em gọi chị ngay"}
  ],
  "timestamp": "2026-12-11T10:35:00"
}`

func zpPost(h *ZProfileLeadHandler, auth, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/v1/integrations/zprofile/lead", strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestZProfileLeadReportsOncePerNumber(t *testing.T) {
	l := newHSLedger()
	h := NewZProfileLeadHandler("k1", l)
	var got []*ZProfileLead
	h.SetProcessor(func(_ context.Context, lead *ZProfileLead) error {
		got = append(got, lead)
		return nil
	}, nil)

	if rec := zpPost(h, "", zpBody); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", rec.Code)
	}
	if rec := zpPost(h, "Bearer nope", zpBody); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", rec.Code)
	}
	rec := zpPost(h, "Bearer k1", zpBody)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reported"`) {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if len(got) != 1 || got[0].Phone == nil || *got[0].Phone != "0979671867" {
		t.Fatalf("phone from the customer's message not used: %+v", got)
	}
	rec = zpPost(h, "Bearer k1", strings.Replace(zpBody, `"phone": null`, `"phone": "+84979671867"`, 1))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"already_reported"`) || len(got) != 1 {
		t.Fatalf("same number again: %d %s", rec.Code, rec.Body)
	}
	if !l.processed["zprofile:0979671867"] {
		t.Error("not marked processed")
	}
}

func TestZProfileLeadWithoutNumberIsRefused(t *testing.T) {
	h := NewZProfileLeadHandler("k1", newHSLedger())
	h.SetProcessor(func(context.Context, *ZProfileLead) error { t.Fatal("must not report"); return nil }, nil)
	body := strings.Replace(zpBody, "Số chị 0979 671 867 nhé", "Giá bao nhiêu", 1)
	if rec := zpPost(h, "Bearer k1", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestZProfileLeadFailedSendCanBeRetried(t *testing.T) {
	l := newHSLedger()
	h := NewZProfileLeadHandler("k1", l)
	fail := true
	h.SetProcessor(func(context.Context, *ZProfileLead) error {
		if fail {
			return errors.New("queue full")
		}
		return nil
	}, nil)
	if rec := zpPost(h, "Bearer k1", zpBody); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed send: %d", rec.Code)
	}
	fail = false
	if rec := zpPost(h, "Bearer k1", zpBody); !strings.Contains(rec.Body.String(), `"reported"`) {
		t.Fatalf("retry: %s", rec.Body)
	}
}

func TestZProfileLeadAlreadyReportedByTheFacebookBot(t *testing.T) {
	h := NewZProfileLeadHandler("k1", newHSLedger())
	h.SetProcessor(func(context.Context, *ZProfileLead) error { t.Fatal("must not report"); return nil },
		func(_ context.Context, phone string) bool { return phone == "0979671867" })
	if rec := zpPost(h, "Bearer k1", zpBody); !strings.Contains(rec.Body.String(), "already_reported_by_facebook_bot") {
		t.Fatalf("got %s", rec.Body)
	}
}

func TestZProfileLeadWithoutKeyIsNotReady(t *testing.T) {
	if rec := zpPost(NewZProfileLeadHandler("", newHSLedger()), "Bearer x", zpBody); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", rec.Code)
	}
}
