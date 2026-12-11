package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/crypto"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type fakeFBKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *fakeFBKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}

func (k *fakeFBKV) Set(_ context.Context, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.m[key] = value
	return nil
}

func (k *fakeFBKV) Delete(_ context.Context, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}

func (k *fakeFBKV) List(_ context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make(map[string]string, len(k.m))
	for a, b := range k.m {
		out[a] = b
	}
	return out, nil
}

var fbTestNow = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// newFBTestHandler seeds one customer per status on page "111".
func newFBTestHandler(t *testing.T) (*FBSalesHandler, *http.ServeMux) {
	t.Helper()
	zone := time.FixedZone("ICT", 7*3600)
	rules := fbsales.DefaultRules(zone)
	st := fbsales.NewStore(&fakeFBKV{m: map[string]string{}})
	ctx := context.Background()
	put := func(psid string, fn func(c *fbsales.Conversation)) {
		t.Helper()
		if _, err := st.Update(ctx, "111", psid, func(c *fbsales.Conversation) error { fn(c); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	hour := time.Hour
	put("p-phone", func(c *fbsales.Conversation) {
		c.SetName("Nguyễn Văn Tuấn")
		rules.OnCustomer(c, "số em 0901 234 567", fbTestNow.Add(-3*hour))
		c.MarketingToken = "secret-marketing-token"
	})
	put("p-chase", func(c *fbsales.Conversation) {
		c.SetName("Trần Thị Lan")
		c.Source = "ad"
		c.AdID = "ad-42"
		c.Ad = fbsales.AdInfo{Name: "2 VIDEO KHÁNH 4.12 MES", AdSet: "KH_NAM_TRE_26-35_HCM_", Link: "https://www.facebook.com/reel/1/", Video: true}
		rules.OnCustomer(c, "giá bao nhiêu", fbTestNow.Add(-3*hour))
		c.Note("Bot", "Dạ anh chị cần căn mấy phòng ạ?")
		rules.OnBot(c, fbTestNow.Add(-3*hour))
	})
	put("p-wait", func(c *fbsales.Conversation) {
		c.SetName("Lê Khoa")
		rules.OnCustomer(c, "anh cần hỏi giá", fbTestNow.Add(-50*time.Minute))
		rules.OnHuman(c, fbTestNow.Add(-40*time.Minute))
		rules.OnCustomer(c, "còn căn không", fbTestNow.Add(-time.Minute))
	})
	put("p-stop", func(c *fbsales.Conversation) {
		c.SetName("Phạm D")
		rules.OnCustomer(c, "đừng nhắn nữa", fbTestNow.Add(-2*hour))
	})
	put("p-old", func(c *fbsales.Conversation) {
		c.SetName("Cún Con")
		rules.OnCustomer(c, "hello", fbTestNow.Add(-3*24*hour))
	})
	h := NewFBSalesHandler(st, rules, func(context.Context) []FBSalesPage {
		return []FBSalesPage{{PageID: "111", Name: "HS Holding"}}
	})
	h.now = func() time.Time { return fbTestNow }
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	return h, mux
}

func fbAdminGet(t *testing.T, mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	t.Helper()
	setupTestCache(t, nil)
	setupTestToken(t, "gw-token")
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer gw-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

type fbListBody struct {
	PageID    string         `json:"page_id"`
	Customers []fbCustomer   `json:"customers"`
	Counts    map[string]int `json:"counts"`
}

func TestFBSalesCustomers_List(t *testing.T) {
	_, mux := newFBTestHandler(t)
	w := fbAdminGet(t, mux, "/v1/fbsales/customers")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret-marketing-token") {
		t.Fatal("marketing token leaked")
	}
	var body fbListBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.PageID != "111" || len(body.Customers) != 5 {
		t.Fatalf("page %q, %d customers", body.PageID, len(body.Customers))
	}
	want := map[string]string{
		"p-phone": fbStatusHasPhone,
		"p-chase": fbStatusChasing,
		"p-wait":  fbStatusWaitingStaff,
		"p-stop":  fbStatusStopped,
		"p-old":   fbStatusOutOfWindow,
	}
	for _, c := range body.Customers {
		if c.Status != want[c.PSID] {
			t.Errorf("%s: status %q, want %q", c.PSID, c.Status, want[c.PSID])
		}
		if c.Persona == "" {
			t.Errorf("%s: no persona", c.PSID)
		}
		if c.Transcript != nil {
			t.Errorf("%s: list must not carry the transcript", c.PSID)
		}
	}
	for _, s := range fbStatuses {
		if body.Counts[s] != 1 {
			t.Errorf("count %s = %d, want 1", s, body.Counts[s])
		}
	}
	if body.Counts["all"] != 5 {
		t.Errorf("count all = %d", body.Counts["all"])
	}
	// Newest activity first: the customer waiting for staff wrote a minute ago.
	if body.Customers[0].PSID != "p-wait" {
		t.Errorf("first row %s, want p-wait", body.Customers[0].PSID)
	}
	for _, c := range body.Customers {
		switch c.PSID {
		case "p-chase":
			if !c.InWindow || c.NextChaseAt == nil || c.Phone != "" {
				t.Errorf("chasing customer: in_window=%v next=%v", c.InWindow, c.NextChaseAt)
			}
			if c.CallName != "chị Lan" || c.Gender != "nữ" || c.GenderSource != "tên" || c.GivenName != "Lan" {
				t.Errorf("chasing customer name: %+v", c)
			}
			if c.CustomerMsgs != 1 || c.BotMsgs != 1 || c.StaffMsgs != 0 || c.PageMsgs != 1 {
				t.Errorf("chasing customer counts: %d/%d/%d/%d", c.CustomerMsgs, c.BotMsgs, c.StaffMsgs, c.PageMsgs)
			}
		case "p-phone":
			if c.Phone != "0901234567" || !c.MarketingOptIn || c.NextChaseAt != nil {
				t.Errorf("phone customer: %+v", c)
			}
			if c.CallName != "anh Tuấn" || c.GenderSource != "tên" {
				t.Errorf("phone customer name: %q %q", c.CallName, c.GenderSource)
			}
		case "p-wait":
			if c.Gender != "nam" || c.GenderSource != "khách tự xưng" || c.CallName != "anh Khoa" {
				t.Errorf("self-stated gender: %+v", c)
			}
			if c.CustomerMsgs != 2 || c.StaffMsgs != 1 || c.PageMsgs != 1 {
				t.Errorf("waiting customer counts: %d/%d/%d", c.CustomerMsgs, c.StaffMsgs, c.PageMsgs)
			}
		case "p-old":
			if c.InWindow {
				t.Error("3-day-old inbox customer is out of the window")
			}
			if c.CallName != "anh/chị" || c.Gender != "" {
				t.Errorf("unknown gender: %q %q", c.CallName, c.Gender)
			}
		}
	}
}

func TestFBSalesCustomers_Filters(t *testing.T) {
	_, mux := newFBTestHandler(t)
	var body fbListBody

	w := fbAdminGet(t, mux, "/v1/fbsales/customers?status=chasing")
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body.Customers) != 1 || body.Customers[0].PSID != "p-chase" || body.Counts["all"] != 5 {
		t.Fatalf("status filter: %s", w.Body.String())
	}

	body = fbListBody{}
	w = fbAdminGet(t, mux, "/v1/fbsales/customers?q=0901+234")
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body.Customers) != 1 || body.Customers[0].PSID != "p-phone" || body.Counts["all"] != 1 {
		t.Fatalf("phone search: %s", w.Body.String())
	}

	body = fbListBody{}
	w = fbAdminGet(t, mux, "/v1/fbsales/customers?q=tr%E1%BA%A7n")
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body.Customers) != 1 || body.Customers[0].PSID != "p-chase" {
		t.Fatalf("name search: %s", w.Body.String())
	}
	body = fbListBody{}
	w = fbAdminGet(t, mux, "/v1/fbsales/customers?q=video+kh%C3%A1nh")
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body.Customers) != 1 || body.Customers[0].PSID != "p-chase" {
		t.Fatalf("ad name search: %s", w.Body.String())
	}

	for _, tc := range []struct {
		gender string
		want   []string
	}{
		{"nam", []string{"p-phone", "p-wait"}},
		{"nu", []string{"p-chase"}},
		{"unknown", []string{"p-old", "p-stop"}},
	} {
		body = fbListBody{}
		w = fbAdminGet(t, mux, "/v1/fbsales/customers?gender="+tc.gender)
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		var got []string
		for _, c := range body.Customers {
			got = append(got, c.PSID)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) || body.Counts["all"] != len(tc.want) {
			t.Errorf("gender=%s: %v (all=%d)", tc.gender, got, body.Counts["all"])
		}
	}
	if w := fbAdminGet(t, mux, "/v1/fbsales/customers?gender=x"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad gender: %d", w.Code)
	}

	if w := fbAdminGet(t, mux, "/v1/fbsales/customers?status=bogus"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad status: %d", w.Code)
	}
	body = fbListBody{}
	w = fbAdminGet(t, mux, "/v1/fbsales/customers?page_id=222")
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusOK || len(body.Customers) != 0 {
		t.Fatalf("other page: %d %s", w.Code, w.Body.String())
	}
}

func TestFBSalesCustomers_One(t *testing.T) {
	_, mux := newFBTestHandler(t)
	w := fbAdminGet(t, mux, "/v1/fbsales/customers/p-chase?page_id=111")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var c fbCustomer
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if c.Ad == nil || c.Ad.Name != "2 VIDEO KHÁNH 4.12 MES" || c.Ad.AdSet != "KH_NAM_TRE_26-35_HCM_" || !c.Ad.Video {
		t.Fatalf("ad by name: %+v", c.Ad)
	}
	if c.AdID != "ad-42" || c.Source != "ad" || len(c.Transcript) != 2 ||
		c.Transcript[0] != "Khách: giá bao nhiêu" || !strings.HasPrefix(c.Transcript[1], "Bot: ") {
		t.Fatalf("record: %+v", c)
	}
	if c.CallName != "chị Lan" || c.Gender != "nữ" || c.CustomerMsgs != 1 || c.PageMsgs != 1 {
		t.Fatalf("detail name/counts: %+v", c)
	}
	if w := fbAdminGet(t, mux, "/v1/fbsales/customers/p-phone"); strings.Contains(w.Body.String(), "secret-marketing-token") {
		t.Fatal("marketing token leaked")
	}
	if w := fbAdminGet(t, mux, "/v1/fbsales/customers/nobody"); w.Code != http.StatusNotFound {
		t.Fatalf("missing customer: %d", w.Code)
	}
}

func TestFBSalesCustomers_PageRequiredWhenSeveral(t *testing.T) {
	h, mux := newFBTestHandler(t)
	h.pages = func(context.Context) []FBSalesPage {
		return []FBSalesPage{{PageID: "111"}, {PageID: "222"}}
	}
	if w := fbAdminGet(t, mux, "/v1/fbsales/customers"); w.Code != http.StatusBadRequest {
		t.Fatalf("want 400 without page_id, got %d", w.Code)
	}
	if w := fbAdminGet(t, mux, "/v1/fbsales/customers?page_id=111"); w.Code != http.StatusOK {
		t.Fatalf("want 200 with page_id, got %d", w.Code)
	}
	w := fbAdminGet(t, mux, "/v1/fbsales/pages")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"222"`) {
		t.Fatalf("pages: %d %s", w.Code, w.Body.String())
	}
}

func TestFBSalesCustomers_Auth(t *testing.T) {
	_, mux := newFBTestHandler(t)
	setupTestToken(t, "gw-token")
	tenantID := uuid.New()
	setupTestCache(t, map[string]*store.APIKeyData{
		crypto.HashAPIKey("viewer-key"):       {ID: uuid.New(), Scopes: []string{"operator.read"}},
		crypto.HashAPIKey("tenant-admin-key"): {ID: uuid.New(), Scopes: []string{"operator.admin"}, TenantID: tenantID},
	})
	cases := []struct {
		name, bearer string
		want         int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"viewer", "viewer-key", http.StatusForbidden},
		{"tenant admin", "tenant-admin-key", http.StatusForbidden},
	}
	for _, tc := range cases {
		for _, path := range []string{"/v1/fbsales/customers", "/v1/fbsales/customers/p-chase", "/v1/fbsales/pages"} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			if tc.bearer != "" {
				r.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("%s %s: %d, want %d", tc.name, path, w.Code, tc.want)
			}
			if strings.Contains(w.Body.String(), "Trần Thị Lan") {
				t.Errorf("%s %s: data leaked", tc.name, path)
			}
		}
	}
}

func fbAdminPut(t *testing.T, mux *http.ServeMux, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	setupTestCache(t, nil)
	setupTestToken(t, "gw-token")
	r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer gw-token")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestFBSalesCustomers_FBLink(t *testing.T) {
	h, mux := newFBTestHandler(t)
	inbox := fbsales.InboxURL("111")

	// Before a link: only the inbox.
	var c fbCustomer
	w := fbAdminGet(t, mux, "/v1/fbsales/customers/p-chase")
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	if c.InboxURL != inbox || c.ChatURL != "" || c.ProfileURL != "" || c.FBUserID != "" {
		t.Fatalf("before: %+v", c)
	}

	link := "https://business.facebook.com/latest/inbox/all?asset_id=111&business_id=9&mailbox_id=111&selected_item_id=100006033552285&thread_type=FB_MESSAGE"
	w = fbAdminPut(t, mux, "/v1/fbsales/customers/p-chase/fb-link", `{"page_id":"111","link":"`+link+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set: %d %s", w.Code, w.Body.String())
	}
	c = fbCustomer{}
	_ = json.Unmarshal(w.Body.Bytes(), &c)
	if c.FBUserID != "100006033552285" || c.FBLink != link ||
		c.ChatURL != link || c.ProfileURL != "https://www.facebook.com/100006033552285" {
		t.Fatalf("after set: %+v", c)
	}
	// Only the two fields changed; everything else is kept.
	got, _ := h.store.Get(context.Background(), "111", "p-chase")
	if got.AdID != "ad-42" || got.Name != "Trần Thị Lan" || len(got.Transcript) != 2 || got.FBUserID != "100006033552285" {
		t.Fatalf("record after set: %+v", got)
	}
	// The list shows it too.
	var body fbListBody
	_ = json.Unmarshal(fbAdminGet(t, mux, "/v1/fbsales/customers?q=Lan").Body.Bytes(), &body)
	if len(body.Customers) != 1 || body.Customers[0].ChatURL == "" || body.Customers[0].InboxURL != inbox {
		t.Fatalf("list: %+v", body.Customers)
	}

	// Invalid links are refused and nothing changes.
	for _, bad := range []string{"https://evil.example.com/100006033552285", "https://www.facebook.com/some.name", "not a link"} {
		w = fbAdminPut(t, mux, "/v1/fbsales/customers/p-chase/fb-link", `{"link":"`+bad+`"}`)
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad link %q: %d", bad, w.Code)
		}
	}
	if got, _ := h.store.Get(context.Background(), "111", "p-chase"); got.FBLink != link {
		t.Fatalf("a refused link changed the record: %+v", got)
	}
	if w = fbAdminPut(t, mux, "/v1/fbsales/customers/p-chase/fb-link", `{`); w.Code != http.StatusBadRequest {
		t.Errorf("bad JSON: %d", w.Code)
	}

	// Empty clears (page from the default).
	w = fbAdminPut(t, mux, "/v1/fbsales/customers/p-chase/fb-link", `{"link":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", w.Code, w.Body.String())
	}
	if got, _ := h.store.Get(context.Background(), "111", "p-chase"); got.FBLink != "" || got.FBUserID != "" {
		t.Fatalf("not cleared: %+v", got)
	}

	// A customer that does not exist is not created.
	w = fbAdminPut(t, mux, "/v1/fbsales/customers/nobody/fb-link", `{"page_id":"111","link":"https://www.facebook.com/100006033552285"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing customer: %d", w.Code)
	}
	if got, _ := h.store.Get(context.Background(), "111", "nobody"); got != nil {
		t.Fatalf("a record was created: %+v", got)
	}
	if w = fbAdminPut(t, mux, "/v1/fbsales/customers/p-chase/fb-link", `{"page_id":"bad page","link":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad page id: %d", w.Code)
	}
}

func TestFBSalesCustomers_FBLinkAuth(t *testing.T) {
	h, mux := newFBTestHandler(t)
	setupTestToken(t, "gw-token")
	tenantID := uuid.New()
	setupTestCache(t, map[string]*store.APIKeyData{
		crypto.HashAPIKey("viewer-key"):       {ID: uuid.New(), Scopes: []string{"operator.read"}},
		crypto.HashAPIKey("tenant-admin-key"): {ID: uuid.New(), Scopes: []string{"operator.admin"}, TenantID: tenantID},
	})
	for _, tc := range []struct {
		name, bearer string
		want         int
	}{
		{"no token", "", http.StatusUnauthorized},
		{"viewer", "viewer-key", http.StatusForbidden},
		{"tenant admin", "tenant-admin-key", http.StatusForbidden},
	} {
		r := httptest.NewRequest(http.MethodPut, "/v1/fbsales/customers/p-chase/fb-link",
			strings.NewReader(`{"page_id":"111","link":"https://www.facebook.com/100006033552285"}`))
		if tc.bearer != "" {
			r.Header.Set("Authorization", "Bearer "+tc.bearer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, w.Code, tc.want)
		}
	}
	if got, _ := h.store.Get(context.Background(), "111", "p-chase"); got.FBUserID != "" {
		t.Fatalf("an unauthorised write went through: %+v", got)
	}
}
