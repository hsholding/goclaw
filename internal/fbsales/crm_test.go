package fbsales

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

type fakeCRM struct {
	mu     sync.Mutex
	enters []map[string]any
	notes  []map[string]any
	actors []string
	fail   bool
}

func (f *fakeCRM) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.actors = append(f.actors, r.Header.Get("X-Ant-Acting-Person"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/crm/customers/enter-by-phone":
			if f.fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":"boom","message":"down"}}`))
				return
			}
			f.enters = append(f.enters, body)
			_, _ = w.Write([]byte(`{"changed":true,"result":"created","customer":{"id":"cus-1","profileUrl":"https://crm.example.vn/k/101"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/crm/customers/cus-1/ghi-chu":
			f.notes = append(f.notes, body)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func capturedConv(t *testing.T, s *Store) *Conversation {
	t.Helper()
	r := DefaultRules(zone)
	c, err := s.Update(context.Background(), "page1", "psid1", func(c *Conversation) error {
		c.Source, c.AdID, c.Name = "ad", "ad-77", "Trần Bình"
		r.OnCustomer(c, "Cho em hỏi giá căn 2PN", at("2026-12-05 09:00"))
		c.Note("Bot", "Dạ anh để lại số em gửi bảng giá ạ")
		r.OnCustomer(c, "0912 345 678", at("2026-12-05 09:05"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCRMEntryEntersOnceWithSourceAndNote(t *testing.T) {
	f := &fakeCRM{}
	srv := f.server(t)
	s := NewStore(&mapKV{})
	c := capturedConv(t, s)
	e := &CRMEntry{Client: antcrm.NewClient(srv.URL, "k"), Actor: "HS0001", Source: "Facebook Messenger", Zone: zone,
		Now: func() time.Time { return at("2026-12-05 09:06") }}

	link, err := e.Enter(context.Background(), s, c)
	if err != nil || link != "https://crm.example.vn/k/101" {
		t.Fatalf("enter: %q %v", link, err)
	}
	if len(f.enters) != 1 || len(f.notes) != 1 {
		t.Fatalf("calls: enters=%d notes=%d", len(f.enters), len(f.notes))
	}
	in := f.enters[0]
	if in["phone"] != "0912345678" || in["fullName"] != "Trần Bình" {
		t.Errorf("enter body = %v", in)
	}
	if prof, _ := in["profile"].(map[string]any); prof["source"] != "Facebook Messenger" {
		t.Errorf("source = %v", in["profile"])
	}
	for _, a := range f.actors {
		if a != "HS0001" {
			t.Errorf("acting person = %q", a)
		}
	}
	note, _ := f.notes[0]["noiDung"].(string)
	for _, want := range []string{"Trần Bình", "Quảng cáo Messenger — mã QC ad-77", "09:00 05/12/2026", "Khách: Cho em hỏi giá căn 2PN", "Khách: 0912 345 678"} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}

	stored, _ := s.Get(context.Background(), "page1", "psid1")
	if stored.CRMCustomerID != "cus-1" || stored.CRMLink != link || stored.CRMEnteredAt.IsZero() || !stored.CRMClaimAt.IsZero() {
		t.Fatalf("not marked: %+v", stored)
	}

	// A second capture or a retried report: no new call, same link.
	again, err := e.Enter(context.Background(), s, stored)
	if err != nil || again != link {
		t.Fatalf("second enter: %q %v", again, err)
	}
	// Even from a stale copy of the conversation.
	stale := *c
	stale.CRMCustomerID = ""
	if again, err := e.Enter(context.Background(), s, &stale); err != nil || again != link {
		t.Fatalf("stale enter: %q %v", again, err)
	}
	if len(f.enters) != 1 || len(f.notes) != 1 {
		t.Fatalf("re-entered: enters=%d notes=%d", len(f.enters), len(f.notes))
	}
}

func TestCRMEntryWithoutActorIsSkipped(t *testing.T) {
	f := &fakeCRM{}
	srv := f.server(t)
	s := NewStore(&mapKV{})
	c := capturedConv(t, s)
	e := &CRMEntry{Client: antcrm.NewClient(srv.URL, "k"), Source: "Facebook Messenger", Zone: zone}
	if _, err := e.Enter(context.Background(), s, c); !errors.Is(err, ErrNoCRMActor) {
		t.Fatalf("want ErrNoCRMActor, got %v", err)
	}
	if len(f.actors) != 0 {
		t.Fatalf("the CRM was called %d times", len(f.actors))
	}
	// Off (no entry at all) does nothing either.
	var off *CRMEntry
	if link, err := off.Enter(context.Background(), s, c); link != "" || err != nil {
		t.Fatalf("off: %q %v", link, err)
	}
}

func TestCRMEntryFailureReleasesTheClaim(t *testing.T) {
	f := &fakeCRM{fail: true}
	srv := f.server(t)
	s := NewStore(&mapKV{})
	c := capturedConv(t, s)
	e := &CRMEntry{Client: antcrm.NewClient(srv.URL, "k"), Actor: "HS0001", Zone: zone}
	if _, err := e.Enter(context.Background(), s, c); err == nil {
		t.Fatal("want an error")
	}
	stored, _ := s.Get(context.Background(), "page1", "psid1")
	if stored.CRMCustomerID != "" || !stored.CRMClaimAt.IsZero() {
		t.Fatalf("a failed entry must leave the customer free to retry: %+v", stored)
	}
	f.fail = false
	if link, err := e.Enter(context.Background(), s, stored); err != nil || link == "" {
		t.Fatalf("retry: %q %v", link, err)
	}
}
