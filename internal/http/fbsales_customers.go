package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
)

// FBSalesPage is a Facebook fan page that runs the selling rules.
type FBSalesPage struct {
	PageID string `json:"page_id"`
	Name   string `json:"name"`
}

// FBSalesHandler lists the fan-page customers the Facebook sales bot knows,
// for the dashboard page "Khách Facebook". The records live in system_configs
// pinned to the master tenant, so every route is admin + master scope.
// It only reads, except for one write: PUT .../fb-link stores the Facebook
// link staff pasted for a customer (FBLink + FBUserID), nothing else.
type FBSalesHandler struct {
	store *fbsales.Store
	rules fbsales.Rules
	pages func(ctx context.Context) []FBSalesPage
	now   func() time.Time
}

// NewFBSalesHandler builds the handler. pages lists the Facebook pages with
// sales turned on; it picks the default page when the caller names none.
func NewFBSalesHandler(s *fbsales.Store, rules fbsales.Rules, pages func(ctx context.Context) []FBSalesPage) *FBSalesHandler {
	return &FBSalesHandler{store: s, rules: rules, pages: pages, now: time.Now}
}

func (h *FBSalesHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/fbsales/pages", requireAuth(permissions.RoleAdmin, h.handlePages))
	mux.HandleFunc("GET /v1/fbsales/customers", requireAuth(permissions.RoleAdmin, h.handleList))
	mux.HandleFunc("GET /v1/fbsales/customers/{psid}", requireAuth(permissions.RoleAdmin, h.handleGet))
	mux.HandleFunc("PUT /v1/fbsales/customers/{psid}/fb-link", requireAuth(permissions.RoleAdmin, h.handleSetFBLink))
}

// Customer statuses, in the order they win when several apply.
const (
	fbStatusHasPhone     = "has_phone"
	fbStatusStopped      = "stopped"
	fbStatusWaitingStaff = "waiting_staff"
	fbStatusChasing      = "chasing"
	fbStatusOutOfWindow  = "out_of_window"
)

var fbStatuses = []string{fbStatusHasPhone, fbStatusChasing, fbStatusWaitingStaff, fbStatusStopped, fbStatusOutOfWindow}

// fbCustomer is one customer as the dashboard shows it. The marketing token
// is never part of it; only whether the customer opted in.
type fbCustomer struct {
	PageID string `json:"page_id"`
	PSID   string `json:"psid"`
	Name   string `json:"name,omitempty"`
	// GivenName is the name the bot calls the customer by; Gender is "nam",
	// "nữ" or "" and GenderSource how it was learnt ("tên" = from the display
	// name, "khách tự xưng" = the customer said "anh"/"chị"). CallName is the
	// form of address the bot uses ("anh Tuấn", "chị Lan", "anh/chị").
	GivenName    string `json:"given_name,omitempty"`
	Gender       string `json:"gender,omitempty"`
	GenderSource string `json:"gender_source,omitempty"`
	CallName     string `json:"call_name"`
	// Message counts: sent by the customer, and by the page (bot + staff).
	CustomerMsgs    int        `json:"customer_msgs"`
	BotMsgs         int        `json:"bot_msgs"`
	StaffMsgs       int        `json:"staff_msgs"`
	PageMsgs        int        `json:"page_msgs"`
	Source          string     `json:"source"`
	AdID            string     `json:"ad_id,omitempty"`
	PostID          string     `json:"post_id,omitempty"`
	CommentID       string     `json:"comment_id,omitempty"`
	PrivateReplyAt  *time.Time `json:"private_reply_at,omitempty"`
	FirstCustomerAt *time.Time `json:"first_customer_at,omitempty"`
	LastCustomerAt  *time.Time `json:"last_customer_at,omitempty"`
	LastHumanAt     *time.Time `json:"last_human_at,omitempty"`
	LastBotAt       *time.Time `json:"last_bot_at,omitempty"`
	AnswerAt        *time.Time `json:"answer_at,omitempty"`
	Phone           string     `json:"phone,omitempty"`
	PhoneAt         *time.Time `json:"phone_at,omitempty"`
	Reported        bool       `json:"reported"`
	Stopped         bool       `json:"stopped"`
	Chases          int        `json:"chases"`
	LastChaseAt     *time.Time `json:"last_chase_at,omitempty"`
	NextChaseAt     *time.Time `json:"next_chase_at,omitempty"`
	InWindow        bool       `json:"in_window"`
	WindowEndsAt    *time.Time `json:"window_ends_at,omitempty"`
	MarketingOptIn  bool       `json:"marketing_opt_in"`
	Status          string     `json:"status"`
	Persona         string     `json:"persona"`
	LastActivityAt  *time.Time `json:"last_activity_at,omitempty"`
	TranscriptLines int        `json:"transcript_lines"`
	// Ad is the clicked ad by name (video, ad set, campaign, link to watch),
	// once Meta has told it.
	Ad *fbsales.AdInfo `json:"ad,omitempty"`

	// Facebook links. InboxURL is the page inbox in Business Suite (always,
	// to search the customer by name); the rest are known once staff pasted
	// the conversation's link (Meta's API only gives the PSID).
	InboxURL   string `json:"inbox_url,omitempty"`
	FBLink     string `json:"fb_link,omitempty"`
	MetaLink   string `json:"meta_link,omitempty"`
	FBUserID   string `json:"fb_user_id,omitempty"`
	ChatURL    string `json:"chat_url,omitempty"`
	ProfileURL string `json:"profile_url,omitempty"`
	// Detail only.
	Transcript []string `json:"transcript,omitempty"`
	Pending    string   `json:"pending,omitempty"`
}

func fbAd(a fbsales.AdInfo) *fbsales.AdInfo {
	if a.Name == "" {
		return nil
	}
	return &a
}

func fbTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// fbCustomerStatus is the one status a customer is shown under.
func fbCustomerStatus(r fbsales.Rules, c *fbsales.Conversation, now time.Time) string {
	switch {
	case c.Phone != "":
		return fbStatusHasPhone
	case c.Stopped:
		return fbStatusStopped
	case !c.AnswerAt.IsZero():
		return fbStatusWaitingStaff
	}
	if ok, _ := r.CanWrite(c, now); ok && r.Chasing(c) {
		return fbStatusChasing
	}
	return fbStatusOutOfWindow
}

func (h *FBSalesHandler) view(c *fbsales.Conversation, now time.Time, detail bool) fbCustomer {
	ok, marketing := h.rules.CanWrite(c, now)
	var windowEnd time.Time
	if !c.LastCustomerAt.IsZero() {
		windowEnd = c.LastCustomerAt.Add(h.rules.StandardWindow)
	}
	if !c.AdStartAt.IsZero() {
		if e := c.AdStartAt.Add(h.rules.AdWindow); e.After(windowEnd) {
			windowEnd = e
		}
	}
	last := c.LastCustomerAt
	for _, t := range []time.Time{c.LastHumanAt, c.LastBotAt} {
		if t.After(last) {
			last = t
		}
	}
	out := fbCustomer{
		PageID:          c.PageID,
		PSID:            c.PSID,
		Name:            c.Name,
		GivenName:       c.GivenName,
		Gender:          c.Gender,
		GenderSource:    c.GenderSource,
		CallName:        c.CallName(),
		CustomerMsgs:    c.CustomerMsgs,
		BotMsgs:         c.BotMsgs,
		StaffMsgs:       c.StaffMsgs,
		PageMsgs:        c.BotMsgs + c.StaffMsgs,
		Source:          c.Source,
		AdID:            c.AdID,
		Ad:              fbAd(c.Ad),
		PostID:          c.PostID,
		CommentID:       c.CommentID,
		PrivateReplyAt:  fbTime(c.PrivateReplyAt),
		FirstCustomerAt: fbTime(c.FirstCustomerAt),
		LastCustomerAt:  fbTime(c.LastCustomerAt),
		LastHumanAt:     fbTime(c.LastHumanAt),
		LastBotAt:       fbTime(c.LastBotAt),
		AnswerAt:        fbTime(c.AnswerAt),
		Phone:           c.Phone,
		PhoneAt:         fbTime(c.PhoneAt),
		Reported:        c.Reported,
		Stopped:         c.Stopped,
		Chases:          c.Chases,
		LastChaseAt:     fbTime(c.LastChaseAt),
		NextChaseAt:     fbTime(h.rules.NextChase(c, now)),
		InWindow:        ok && !marketing,
		WindowEndsAt:    fbTime(windowEnd),
		MarketingOptIn:  c.MarketingToken != "",
		Status:          fbCustomerStatus(h.rules, c, now),
		Persona:         fbsales.PersonaFor(c.PSID).Name,
		LastActivityAt:  fbTime(last),
		TranscriptLines: len(c.Transcript),
		InboxURL:        fbsales.InboxURL(c.PageID),
		FBLink:          c.FBLink,
		MetaLink:        c.MetaLink,
		FBUserID:        c.FBUserID,
		ChatURL:         c.ChatLink(),
		ProfileURL:      fbsales.ProfileURL(c.FBUserID),
	}
	if detail {
		out.Transcript = c.Transcript
		out.Pending = c.Pending
	}
	return out
}

var fbIDRe = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// pageID resolves the page a request is about: the page_id parameter, or the
// only page with sales on. ok is false when a response was written.
func (h *FBSalesHandler) pageID(w http.ResponseWriter, r *http.Request) (string, bool) {
	if p := strings.TrimSpace(r.URL.Query().Get("page_id")); p != "" {
		if !fbIDRe.MatchString(p) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid page_id"})
			return "", false
		}
		return p, true
	}
	var pages []FBSalesPage
	if h.pages != nil {
		pages = h.pages(r.Context())
	}
	switch len(pages) {
	case 1:
		return pages[0].PageID, true
	case 0:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no Facebook page has sales enabled; pass page_id", "pages": []FBSalesPage{}})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "several Facebook pages have sales enabled; pass page_id", "pages": pages})
	}
	return "", false
}

func (h *FBSalesHandler) handlePages(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	pages := []FBSalesPage{}
	if h.pages != nil {
		if p := h.pages(r.Context()); p != nil {
			pages = p
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": pages})
}

// fbMatches reports whether a customer matches the search text: name, PSID,
// phone (digits only, so "090 123" finds 090123…), ad id, ad / ad set /
// campaign name or persona.
func fbMatches(c fbCustomer, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	fields := []string{c.Name, c.PSID, c.AdID, c.Persona, c.Phone}
	if c.Ad != nil {
		fields = append(fields, c.Ad.Name, c.Ad.AdSet, c.Ad.Campaign)
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	if d := nonDigitRe.ReplaceAllString(q, ""); d != "" && len(d) >= 3 && c.Phone != "" && strings.Contains(c.Phone, d) {
		return true
	}
	return false
}

var nonDigitRe = regexp.MustCompile(`\D`)

// fbGenderFilter reads the gender parameter: "" (any), "nam", "nu" (or
// "nữ") and "unknown". ok is false for anything else.
func fbGenderFilter(v string) (gender string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "all":
		return "", true
	case "nam":
		return "nam", true
	case "nu", "nữ":
		return "nữ", true
	case "unknown":
		return "unknown", true
	}
	return "", false
}

// fbGenderMatches reports whether a customer passes the gender filter.
func fbGenderMatches(c fbCustomer, gender string) bool {
	switch gender {
	case "":
		return true
	case "unknown":
		return c.Gender != "nam" && c.Gender != "nữ"
	}
	return c.Gender == gender
}

func (h *FBSalesHandler) handleList(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	page, ok := h.pageID(w, r)
	if !ok {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "all" && !slices.Contains(fbStatuses, status) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid status"})
		return
	}
	gender, ok := fbGenderFilter(r.URL.Query().Get("gender"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid gender"})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	now := h.now()
	convs, err := h.store.List(r.Context(), page, now)
	if err != nil && len(convs) == 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read the customers"})
		return
	}
	counts := map[string]int{"all": 0}
	for _, s := range fbStatuses {
		counts[s] = 0
	}
	customers := []fbCustomer{}
	for _, c := range convs {
		v := h.view(c, now, false)
		if !fbMatches(v, q) || !fbGenderMatches(v, gender) {
			continue
		}
		counts["all"]++
		counts[v.Status]++
		if status != "" && status != "all" && v.Status != status {
			continue
		}
		customers = append(customers, v)
	}
	sort.SliceStable(customers, func(i, j int) bool {
		a, b := customers[i].LastActivityAt, customers[j].LastActivityAt
		switch {
		case a == nil:
			return false
		case b == nil:
			return true
		case !a.Equal(*b):
			return a.After(*b)
		}
		return customers[i].PSID < customers[j].PSID
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"page_id":   page,
		"now":       now,
		"customers": customers,
		"counts":    counts,
		"partial":   err != nil, // some records could not be read
	})
}

func (h *FBSalesHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	page, ok := h.pageID(w, r)
	if !ok {
		return
	}
	psid := r.PathValue("psid")
	if !fbIDRe.MatchString(psid) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid psid"})
		return
	}
	c, err := h.store.Get(r.Context(), page, psid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read the customer"})
		return
	}
	if c == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "customer not found"})
		return
	}
	writeJSON(w, http.StatusOK, h.view(c, h.now(), true))
}

// fbLinkRequest is the body of PUT /v1/fbsales/customers/{psid}/fb-link.
type fbLinkRequest struct {
	PageID string `json:"page_id"`
	Link   string `json:"link"`
}

// handleSetFBLink stores the Business Suite or profile link staff pasted for
// a customer, so everyone gets a direct chat link. An empty link clears it.
// Only FBLink and FBUserID change; the customer must already exist.
func (h *FBSalesHandler) handleSetFBLink(w http.ResponseWriter, r *http.Request) {
	if !requireMasterScope(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req fbLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	var page string
	if p := strings.TrimSpace(req.PageID); p != "" {
		if !fbIDRe.MatchString(p) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid page_id"})
			return
		}
		page = p
	} else {
		var ok bool
		if page, ok = h.pageID(w, r); !ok {
			return
		}
	}
	psid := r.PathValue("psid")
	if !fbIDRe.MatchString(psid) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid psid"})
		return
	}
	link := strings.TrimSpace(req.Link)
	var userID string
	if link != "" {
		id, ok := fbsales.ParseFBLink(link)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Facebook link: paste the Business Suite chat link (with selected_item_id) or the customer's profile link (facebook.com/<number>)"})
			return
		}
		userID = id
	}
	ctx := r.Context()
	existing, err := h.store.Get(ctx, page, psid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot read the customer"})
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "customer not found"})
		return
	}
	c, err := h.store.Update(ctx, page, psid, func(c *fbsales.Conversation) error {
		c.FBLink, c.FBUserID = link, userID
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot save the link"})
		return
	}
	slog.Info("fbsales: customer Facebook link set", "page", page, "psid", psid, "cleared", link == "")
	writeJSON(w, http.StatusOK, h.view(c, h.now(), true))
}
