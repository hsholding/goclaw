package leads

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
)

var zone = time.FixedZone("ICT", 7*3600)

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *memKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}

func (k *memKV) Set(_ context.Context, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = value
	return nil
}

// fakeCRM keeps customers by phone and records every write.
type fakeCRM struct {
	mu       sync.Mutex
	byPhone  map[string]*antcrm.CRMCustomer
	byID     map[string]*antcrm.CRMCustomer
	timeline map[string][]antcrm.TimelineEntry
	users    map[string]antcrm.Person // CRM user id -> person
	assigns  []string                 // "acting:customer->user:previous"
	notes    []string
	enterErr map[string]error
	getCalls int
	nextID   int
	stageMoi *antcrm.Stage
	profiles []antcrm.Profile
	updates  map[string]antcrm.Profile
	warnings map[string][]antcrm.Warning
}

func (f *fakeCRM) UpdateProfile(_ context.Context, _, id string, p antcrm.Profile) (*antcrm.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updates == nil {
		f.updates = map[string]antcrm.Profile{}
	}
	f.updates[id] = p
	return &antcrm.WriteResult{Changed: true, Profile: &antcrm.ProfileResult{Filled: []string{"zaloGlobalId", "avatarUrl"}}}, nil
}

func newFakeCRM() *fakeCRM {
	return &fakeCRM{
		byPhone:  map[string]*antcrm.CRMCustomer{},
		byID:     map[string]*antcrm.CRMCustomer{},
		timeline: map[string][]antcrm.TimelineEntry{},
		users: map[string]antcrm.Person{
			"u-phap":  {UserID: "u-phap", FullName: "Trịnh Minh Pháp", PersonCode: "HS0006"},
			"u-ngoan": {UserID: "u-ngoan", FullName: "Nguyễn Trọng Ngoán", PersonCode: "HS0010"},
			"u-long":  {UserID: "u-long", FullName: "Lương Văn Long", PersonCode: "HS0016"},
			"u-vy":    {UserID: "u-vy", FullName: "Đặng Văn Vỹ"},
			"u-vy2":   {UserID: "u-vy2", FullName: "Vi Văn Vỹ", PersonCode: "HS0007"},
			"u-thao":  {UserID: "u-thao", FullName: "Tạ Văn Thảo", PersonCode: "HS0009"},
			"u-phu":   {UserID: "u-phu", FullName: "Hoàng Văn Phú", PersonCode: "HS0015"},
		},
		enterErr: map[string]error{},
		stageMoi: &antcrm.Stage{ID: "st-moi", Name: "Mới"},
	}
}

func (f *fakeCRM) person(code string) *antcrm.Person {
	for _, p := range f.users {
		if p.PersonCode == code {
			pp := p
			return &pp
		}
	}
	return nil
}

// own gives an existing customer to somebody.
func (f *fakeCRM) own(phone, name, userID string) *antcrm.CRMCustomer {
	f.nextID++
	p := f.users[userID]
	no := 1000 + f.nextID
	c := &antcrm.CRMCustomer{ID: fmt.Sprintf("c%d", f.nextID), FullName: name, Phone: phone, InCRM: true,
		CRMStatus: f.stageMoi, Assignee: &p, CustomerNo: &no,
		ProfileURL: fmt.Sprintf("https://zalo.hsholding.vn/crm/%d", no)}
	f.byPhone[phone] = c
	f.byID[c.ID] = c
	return c
}

func (f *fakeCRM) EnterByPhoneWithProfile(_ context.Context, acting, phone, fullName, _ string, p *antcrm.Profile) (*antcrm.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enterErr[phone]; err != nil {
		return nil, err
	}
	if p != nil {
		f.profiles = append(f.profiles, *p)
	}
	if c, ok := f.byPhone[phone]; ok {
		cc := *c
		return &antcrm.WriteResult{Result: "already_in_crm", Customer: &cc, Warnings: f.warnings[phone]}, nil
	}
	f.nextID++
	no := 1000 + f.nextID
	c := &antcrm.CRMCustomer{ID: fmt.Sprintf("c%d", f.nextID), FullName: fullName, Phone: phone, InCRM: true,
		CRMStatus: f.stageMoi, Assignee: f.person(acting), CustomerNo: &no,
		ProfileURL: fmt.Sprintf("https://zalo.hsholding.vn/crm/%d", no)}
	f.byPhone[phone] = c
	f.byID[c.ID] = c
	cc := *c
	return &antcrm.WriteResult{Changed: true, Result: "created", Customer: &cc}, nil
}

func (f *fakeCRM) Assign(_ context.Context, acting, customerID, assigneeID, _, previous string) (*antcrm.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.byID[customerID]
	p := f.users[assigneeID]
	c.Assignee = &p
	f.assigns = append(f.assigns, fmt.Sprintf("%s:%s->%s:%s", acting, customerID, assigneeID, previous))
	cc := *c
	return &antcrm.WriteResult{Changed: true, Customer: &cc}, nil
}

func (f *fakeCRM) AddNote(_ context.Context, acting, customerID, text, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, acting+":"+customerID+":"+text)
	return nil
}

func (f *fakeCRM) GetCustomer(_ context.Context, _, id string) (*antcrm.CRMCustomer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCalls++
	c, ok := f.byID[id]
	if !ok {
		return nil, &antcrm.APIError{Status: 404, Code: "not_found"}
	}
	cc := *c
	return &cc, nil
}

func (f *fakeCRM) Timeline(_ context.Context, _, id string, _ int) ([]antcrm.TimelineEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.timeline[id], nil
}

func roster() Roster {
	return Roster{People: []Person{
		{UserID: "u-phap", Name: "Trịnh Minh Pháp", Code: "HS0006", Nick: "Minh Pháp"},
		{UserID: "u-ngoan", Name: "Nguyễn Trọng Ngoán", Code: "HS0010", Nick: "Nguyễn Trọng Ngoán"},
		{UserID: "u-long", Name: "Lương Văn Long", Code: "HS0016", Nick: "Văn Long"},
		{UserID: "u-vy", Name: "Đặng Văn Vỹ"},
		{UserID: "u-vy2", Name: "Vi Văn Vỹ", Code: "HS0007"},
		{UserID: "u-thao", Name: "Tạ Văn Thảo", Code: "HS0009", Nick: "Tạ Thảo"},
		{UserID: "u-phu", Name: "Hoàng Văn Phú", Code: "HS0015", Nick: "Hoàng Phú"},
	}}
}

type harness struct {
	kv    *memKV
	st    *Store
	crm   *fakeCRM
	w     *Watcher
	now   time.Time
	posts []string
	sent  map[string][]string
}

func newHarness(t *testing.T, at time.Time) *harness {
	t.Helper()
	h := &harness{kv: &memKV{}, crm: newFakeCRM(), now: at, sent: map[string][]string{}}
	h.st = NewStore(h.kv)
	h.st.now = func() time.Time { return h.now }
	h.w = NewWatcher(h.st, h.crm, func(context.Context, Group) (Roster, error) { return roster(), nil }, zone)
	h.w.now = func() time.Time { return h.now }
	h.w.Distributor.now = func() time.Time { return h.now }
	h.w.PostGroup = func(_ context.Context, _, _, text string) error {
		h.posts = append(h.posts, text)
		return nil
	}
	h.w.SendPerson = func(_ context.Context, code, text string) error {
		h.sent[code] = append(h.sent[code], text)
		return nil
	}
	members := []Member{
		{UserID: "u-ngoan", Name: "Nguyễn Trọng Ngoán"},
		{UserID: "u-long", Name: "Lương Văn Long"},
		{UserID: "u-vy", Name: "Đặng Văn Vỹ"},
		{UserID: "u-thao", Name: "Tạ Văn Thảo"},
		{UserID: "u-phu", Name: "Hoàng Văn Phú"},
	}
	if _, err := h.st.EditGroup(context.Background(), "zl", "g1", true, func(g *Group) error {
		g.Name = "CHIẾN DỊCH AK TOWER"
		g.Members = members
		g.ReportTo = []string{"HS0006", "HS0008"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) order(leads ...Lead) Order {
	return Order{Channel: "zl", ChatID: "g1", ByCode: "HS0006", ByName: "Trịnh Minh Pháp", Leads: leads}
}

func at(hhmm string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-23 "+hhmm, zone)
	return t
}

func TestNumbersGoRoundInTurnAndANamedOneDoesNotTakeATurn(t *testing.T) {
	h := newHarness(t, at("11:48"))
	outs, posted, err := h.w.Distribute(context.Background(), h.order(
		Lead{Name: "Vũ Minh", Phone: "0948367891"},
		Lead{Name: "Bac Lieu Trai", Phone: "0916 185 343", Sale: "@Tạ Thảo"},
		Lead{Name: "My Thanh", Phone: "+84362029999"},
	))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{outs[0].Sale.Name, outs[1].Sale.Name, outs[2].Sale.Name}
	want := []string{"Nguyễn Trọng Ngoán", "Tạ Văn Thảo", "Lương Văn Long"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("hand-out %d went to %q, want %q (all: %v)", i, got[i], want[i], got)
		}
	}
	g, _ := h.st.Group(context.Background(), "zl", "g1")
	if g.Last != "u-long" {
		t.Fatalf("next turn should be after Long, Last = %q", g.Last)
	}
	// The next order carries on where this one stopped.
	outs, _, _ = h.w.Distribute(context.Background(), h.order(Lead{Name: "Minh Le", Phone: "0362956541"}))
	if outs[0].Sale.Name != "Đặng Văn Vỹ" {
		t.Fatalf("the rotation did not carry over: got %q", outs[0].Sale.Name)
	}
	if len(h.crm.assigns) != 4 || !strings.HasPrefix(h.crm.assigns[0], "HS0006:") || !strings.HasSuffix(h.crm.assigns[0], ":remove") {
		t.Fatalf("hand-overs should be made as the leader and take the leader off: %v", h.crm.assigns)
	}
	if len(h.crm.notes) != 4 || !strings.Contains(h.crm.notes[0], "giao cho Nguyễn Trọng Ngoán") {
		t.Fatalf("each customer should get a hand-over note: %v", h.crm.notes)
	}
	for _, s := range []string{"@Nguyễn Trọng Ngoán", "@Tạ Thảo", "@Văn Long", "•••• 891", "https://zalo.hsholding.vn/crm/"} {
		if !strings.Contains(posted, s) {
			t.Fatalf("group message lacks %q:\n%s", s, posted)
		}
	}
	if strings.Contains(posted, "0948367891") {
		t.Fatalf("the group message must not carry a full phone number:\n%s", posted)
	}
	list, _ := h.st.Assignments(context.Background())
	if len(list) != 4 || !list[0].Rotated || list[1].Rotated {
		t.Fatalf("hand-overs not recorded as expected: %+v", list)
	}
}

func TestSomebodyOffTodayIsSkipped(t *testing.T) {
	h := newHarness(t, at("09:00"))
	if _, err := h.st.EditGroup(context.Background(), "zl", "g1", false, func(g *Group) error {
		g.Members[0].PausedOn = "2026-11-23"
		g.Members[1].Paused = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	outs, _, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001"}))
	if outs[0].Sale.Name != "Đặng Văn Vỹ" {
		t.Fatalf("got %q, want the first member not off today", outs[0].Sale.Name)
	}
}

func TestACustomerSomebodyElseHasIsNotTakenAndCostsNoTurn(t *testing.T) {
	h := newHarness(t, at("09:00"))
	h.crm.own("0900000001", "Khách cũ", "u-phu")
	outs, posted, _ := h.w.Distribute(context.Background(), h.order(
		Lead{Name: "Khách cũ", Phone: "0900000001"},
		Lead{Name: "Khách mới", Phone: "0900000002"},
	))
	if outs[0].Handed() || !strings.Contains(outs[0].Problem, "Hoàng Văn Phú") {
		t.Fatalf("an owned customer must not be handed out: %+v", outs[0])
	}
	if outs[1].Sale.Name != "Nguyễn Trọng Ngoán" {
		t.Fatalf("the skipped number should not have used up Ngoán's turn, got %q", outs[1].Sale.Name)
	}
	if len(h.crm.assigns) != 1 {
		t.Fatalf("only the new customer should be handed over: %v", h.crm.assigns)
	}
	if !strings.Contains(posted, "Chưa giao **Khách cũ**") {
		t.Fatalf("the group should hear why: %s", posted)
	}
}

func TestTheSameNumberTwiceIsNotHandedOutAgain(t *testing.T) {
	h := newHarness(t, at("09:00"))
	h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001"}))
	h.now = h.now.Add(2 * time.Minute)
	outs, posted, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001"}))
	if outs[0].Repeat == nil {
		t.Fatalf("a repeat must be recognised: %+v", outs[0])
	}
	list, _ := h.st.Assignments(context.Background())
	if len(list) != 1 || len(h.crm.assigns) != 1 {
		t.Fatalf("no second hand-over expected: %d records, %v", len(list), h.crm.assigns)
	}
	if !strings.Contains(posted, "đã được giao cho Nguyễn Trọng Ngoán") {
		t.Fatalf("the group should be told it was already given: %s", posted)
	}
}

func TestAnAmbiguousNameIsRefusedAndNothingIsHandedOut(t *testing.T) {
	h := newHarness(t, at("09:00"))
	outs, _, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001", Sale: "Vỹ"}))
	// Only one Vỹ is in the rotation, so "Vỹ" means him.
	if outs[0].Sale.Name != "Đặng Văn Vỹ" {
		t.Fatalf("a member of the rotation should win: %+v", outs[0])
	}
	g, _ := h.st.Group(context.Background(), "zl", "g1")
	if _, err := Match("Vỹ", nil, roster()); err == nil {
		t.Fatal("outside the rotation, two Vỹ must be refused")
	}
	if _, err := Match("anh Long", g, roster()); err != nil {
		t.Fatalf("an honorific and a given name should be enough: %v", err)
	}
	if p, err := Match("Thanh Vỹ", g, roster()); err == nil {
		t.Fatalf("a nick nobody is linked to must not be guessed: %+v", p)
	}
}

func TestClockStopsOutsideTheWindow(t *testing.T) {
	h := Hours{Start: 7*60 + 30, End: 23*60 + 30}
	cases := []struct{ from, want string }{
		{"2026-11-23 11:48", "2026-11-23 11:58"},
		{"2026-11-23 23:25", "2026-11-24 07:35"},
		{"2026-11-24 01:00", "2026-11-24 07:40"},
		{"2026-11-23 23:45", "2026-11-24 07:40"},
	}
	for _, c := range cases {
		from, _ := time.ParseInLocation("2006-01-02 15:04", c.from, zone)
		got := h.Add(from, 10*time.Minute, zone).In(zone).Format("2006-01-02 15:04")
		if got != c.want {
			t.Fatalf("10 working minutes after %s = %s, want %s", c.from, got, c.want)
		}
	}
	if !h.Within(at("23:29"), zone) || h.Within(at("23:30"), zone) || h.Within(at("07:29"), zone) {
		t.Fatal("window edges wrong")
	}
}

func TestPhoneNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"0948367891":            "0948367891",
		"0916 185 343":          "0916185343",
		"+84 362 029 999":       "0362029999",
		"84773634868":           "0773634868",
		"362956541":             "0362956541",
		"Phone: 0948367891 [V]": "0948367891",
		"123":                   "",
		"":                      "",
	} {
		if got := NormalizePhone(in); got != want {
			t.Fatalf("NormalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReminderAfterTenMinutesThenTheGroupAfterThirtyMore(t *testing.T) {
	h := newHarness(t, at("11:48"))
	h.w.Distribute(context.Background(), h.order(
		Lead{Name: "Vũ Minh", Phone: "0948367891"},
		Lead{Name: "Duy Hoàng", Phone: "0773634868", Sale: "Đặng Văn Vỹ"},
	))
	h.posts = nil
	ctx := context.Background()

	h.now = at("11:57")
	h.w.Sweep(ctx)
	if len(h.sent) != 0 || len(h.posts) != 0 {
		t.Fatalf("nothing is due before ten minutes: %v %v", h.sent, h.posts)
	}

	h.now = at("11:58")
	h.w.Sweep(ctx)
	if len(h.sent["HS0010"]) != 1 || !strings.Contains(h.sent["HS0010"][0], "Vũ Minh") || !strings.Contains(h.sent["HS0010"][0], "0948367891") {
		t.Fatalf("Ngoán should get one private reminder with the number: %v", h.sent)
	}
	if len(h.posts) != 0 {
		t.Fatalf("the group hears nothing yet: %v", h.posts)
	}

	h.now = at("12:05")
	h.w.Sweep(ctx)
	if len(h.sent["HS0010"]) != 1 {
		t.Fatalf("the reminder must not repeat: %v", h.sent["HS0010"])
	}

	h.now = at("12:28")
	h.w.Sweep(ctx)
	if len(h.posts) != 1 {
		t.Fatalf("the group should hear once at 40 minutes: %v", h.posts)
	}
	post := h.posts[0]
	for _, s := range []string{"@Minh Pháp", "@Nguyễn Trọng Ngoán", "**Đặng Văn Vỹ**", "Vũ Minh", "40 phút"} {
		if !strings.Contains(post, s) {
			t.Fatalf("follow-up post lacks %q:\n%s", s, post)
		}
	}
	h.now = at("12:40")
	h.w.Sweep(ctx)
	if len(h.posts) != 1 {
		t.Fatalf("the group must hear only once: %v", h.posts)
	}
}

func TestANoteFromTheSalespersonStopsTheFollowUp(t *testing.T) {
	h := newHarness(t, at("11:48"))
	h.w.Distribute(context.Background(), h.order(Lead{Name: "Vũ Minh", Phone: "0948367891"}))
	c := h.crm.byPhone["0948367891"]
	// The leader's own note does not count; the salesperson's does.
	h.crm.timeline[c.ID] = []antcrm.TimelineEntry{
		{OccurredAt: at("11:52"), Type: "ghi-chu", ActorType: "user", Actor: &antcrm.TimelineActor{UserID: "u-phap"}},
	}
	h.now = at("11:58")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 1 {
		t.Fatalf("a leader's note must not count as the salesperson's update: %v", h.sent)
	}

	h2 := newHarness(t, at("11:48"))
	h2.w.Distribute(context.Background(), h2.order(Lead{Name: "Vũ Minh", Phone: "0948367891"}))
	c2 := h2.crm.byPhone["0948367891"]
	detail := "đã gọi, khách hẹn thứ 7"
	h2.crm.timeline[c2.ID] = []antcrm.TimelineEntry{
		{OccurredAt: at("11:55"), Type: "ghi-chu", ActorType: "bot", OnBehalfOf: &antcrm.TimelineActor{UserID: "u-ngoan"}, Detail: &detail},
	}
	h2.now = at("11:58")
	h2.w.Sweep(context.Background())
	h2.now = at("12:30")
	h2.w.Sweep(context.Background())
	if len(h2.sent["HS0010"]) != 0 || len(h2.posts) != 1 { // the one post is the hand-out
		t.Fatalf("an updated customer gets no reminder and no group post: sent=%v posts=%d", h2.sent, len(h2.posts))
	}
	list, _ := h2.st.Assignments(context.Background())
	if list[0].Closed != "updated" {
		t.Fatalf("the follow-up should be closed as updated: %+v", list[0])
	}
}

func TestAStageChangeCountsAsAnUpdate(t *testing.T) {
	a := Assignment{At: at("11:48"), SaleUserID: "u-ngoan", StageID: "st-moi"}
	c := &antcrm.CRMCustomer{CRMStatus: &antcrm.Stage{ID: "st-tiep-can"}}
	if !Updated(a, c, nil) {
		t.Fatal("moving the stage is an update")
	}
	c.CRMStatus.ID = "st-moi"
	if Updated(a, c, nil) {
		t.Fatal("nothing changed")
	}
}

// A note the salesperson filed through the bot is an update. The CRM names
// them in actor, not onBehalfOf, for notes (seen 2026-11-26).
func TestANoteFiledThroughTheBotCountsAsAnUpdate(t *testing.T) {
	a := Assignment{At: at("11:48"), SaleUserID: "u-ngoan", StageID: "st-moi"}
	c := &antcrm.CRMCustomer{CRMStatus: &antcrm.Stage{ID: "st-moi"}}
	detail := "Đã gọi, khách hẹn chiều mai xem nhà mẫu."
	tl := []antcrm.TimelineEntry{{OccurredAt: at("11:55"), Type: "ghi-chu", ActorType: "bot",
		Actor: &antcrm.TimelineActor{UserID: "u-ngoan"}, Summary: "ghi chú (qua bot)", Detail: &detail}}
	if !Updated(a, c, tl) {
		t.Fatal("a note filed through the bot is an update")
	}
}

func TestNightNumbersWaitForTheMorning(t *testing.T) {
	h := newHarness(t, at("23:40"))
	_, posted, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001"}))
	if !strings.Contains(posted, "em tính giờ từ 07:30") {
		t.Fatalf("a night hand-out should say when the clock starts:\n%s", posted)
	}
	h.now = at("23:55")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 0 {
		t.Fatalf("no reminder at night: %v", h.sent)
	}
	h.now = time.Date(2026, 11, 24, 7, 40, 0, 0, zone)
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 1 {
		t.Fatalf("the reminder comes at 07:40: %v", h.sent)
	}
}

func TestEveningReportGoesOnceToEachReader(t *testing.T) {
	h := newHarness(t, at("11:48"))
	h.w.Distribute(context.Background(), h.order(
		Lead{Name: "Vũ Minh", Phone: "0948367891"},
		Lead{Name: "Bac Lieu Trai", Phone: "0916185343"},
	))
	c := h.crm.byPhone["0948367891"]
	detail := "khách hẹn xem nhà mẫu chủ nhật"
	h.crm.timeline[c.ID] = []antcrm.TimelineEntry{
		{OccurredAt: at("12:10"), Type: "ghi-chu", ActorType: "user", Actor: &antcrm.TimelineActor{UserID: "u-ngoan"}, Detail: &detail},
	}
	h.now = at("19:59")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0006"]) != 0 {
		t.Fatal("no report before 20:00")
	}
	h.now = at("20:00")
	h.w.Sweep(context.Background())
	h.now = at("20:01")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0006"]) != 1 || len(h.sent["HS0008"]) != 1 {
		t.Fatalf("each reader gets the report once: %v", h.sent)
	}
	r := h.sent["HS0006"][0]
	for _, s := range []string{"CHIẾN DỊCH AK TOWER", "Tổng **2 số**", "1 số đã cập nhật", "Nguyễn Trọng Ngoán", "xem nhà mẫu", "chưa cập nhật", "Lương Văn Long"} {
		if !strings.Contains(r, s) {
			t.Fatalf("report lacks %q:\n%s", s, r)
		}
	}
}

func TestQueuedOrdersAreHandedOutByTheWatcher(t *testing.T) {
	h := newHarness(t, at("14:00"))
	if err := h.kv.Set(context.Background(), InboxKey,
		`[{"channel":"zl","chat_id":"g1","by_code":"HS0006","by_name":"Trịnh Minh Pháp","given_at":"2026-11-23T11:45:00+07:00","leads":[{"name":"Vũ Minh","phone":"0948367891","sale":"Nguyễn Trọng Ngoán"}]}]`); err != nil {
		t.Fatal(err)
	}
	h.w.Sweep(context.Background())
	if len(h.posts) != 1 || !strings.Contains(h.posts[0], "@Nguyễn Trọng Ngoán") || !strings.Contains(h.posts[0], "giao lúc 11:45") {
		t.Fatalf("the queued order should be handed out and posted with the time it was given: %v", h.posts)
	}
	// The clock starts at the replay, not at 11:45: nothing is due yet.
	h.now = at("14:05")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 0 {
		t.Fatalf("a replayed number must not be overdue at once: %v", h.sent)
	}
	h.now = at("14:10")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 1 || !strings.Contains(h.sent["HS0010"][0], "giao lúc 11:45") {
		t.Fatalf("the reminder comes ten minutes after the replay and shows when it was given: %v", h.sent)
	}
	h.w.Sweep(context.Background())
	if len(h.posts) != 1 {
		t.Fatal("the queue must be emptied")
	}
}

func TestAReplayedNumberAlreadyWorkedOnIsRecordedQuietlyAndNotChased(t *testing.T) {
	h := newHarness(t, at("12:55"))
	c := h.crm.own("0948367891", "Vũ Minh", "u-ngoan")
	detail := "Khách nghe máy bảo gọi lộn số"
	h.crm.timeline[c.ID] = []antcrm.TimelineEntry{
		{OccurredAt: at("12:05"), Type: "ghi-chu", ActorType: "bot", OnBehalfOf: &antcrm.TimelineActor{UserID: "u-ngoan"}, Detail: &detail},
	}
	if err := h.kv.Set(context.Background(), InboxKey,
		`[{"channel":"zl","chat_id":"g1","by_code":"HS0006","by_name":"Trịnh Minh Pháp","given_at":"2026-11-23T11:45:00+07:00","silent":true,"leads":[{"name":"Vũ Minh","phone":"0948367891","sale":"Nguyễn Trọng Ngoán"}]}]`); err != nil {
		t.Fatal(err)
	}
	h.w.Sweep(context.Background())
	if len(h.posts) != 0 || len(h.crm.assigns) != 0 {
		t.Fatalf("a quiet replay posts nothing and hands nothing over: posts=%v assigns=%v", h.posts, h.crm.assigns)
	}
	list, _ := h.st.Assignments(context.Background())
	if len(list) != 1 {
		t.Fatalf("the replay should be recorded for the report: %+v", list)
	}
	h.now = at("13:05")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0010"]) != 0 {
		t.Fatalf("work done since 11:45 counts; no reminder: %v", h.sent)
	}
	h.now = at("20:00")
	h.w.Sweep(context.Background())
	if r := h.sent["HS0006"]; len(r) != 1 || !strings.Contains(r[0], "gọi lộn số") || !strings.Contains(r[0], "1 số đã cập nhật") {
		t.Fatalf("the report should show the salesperson's note: %v", r)
	}
}

func TestAnAssigneeWithoutAnIDIsNeverHandedOver(t *testing.T) {
	h := newHarness(t, at("09:00"))
	c := h.crm.own("0900000001", "Khách", "u-phu")
	c.Assignee = &antcrm.Person{FullName: "Hoàng Văn Phú", PersonCode: "HS0015"} // no id
	outs, _, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "Khách", Phone: "0900000001"}))
	if outs[0].Handed() || len(h.crm.assigns) != 0 {
		t.Fatalf("an owner the code cannot identify must stop the hand-over: %+v %v", outs[0], h.crm.assigns)
	}
}

func TestTheSameCustomerAsTextAndAsACardIsOneNumber(t *testing.T) {
	h := newHarness(t, at("09:00"))
	outs, posted, _ := h.w.Distribute(context.Background(), h.order(
		Lead{Name: "Vũ Minh", Phone: "0948367891", Note: "Nữ"},
		Lead{Name: "Vũ Luyên", Phone: "84948367891", Sale: "Văn Long"},
	))
	if len(outs) != 1 || outs[0].Sale.Name != "Lương Văn Long" || len(h.crm.assigns) != 1 {
		t.Fatalf("one customer, given to the named sale: %+v %v", outs, h.crm.assigns)
	}
	if strings.Contains(posted, "đã được giao") {
		t.Fatalf("no 'already given' line for a duplicate in the same order: %s", posted)
	}
}

func TestAnOperatorCanReadTheGroupBack(t *testing.T) {
	h := newHarness(t, at("14:50"))
	h.w.Recent = func(_ context.Context, _, chatID string, n int) ([]channels.RecentMessage, error) {
		return []channels.RecentMessage{
			{Sender: "Trịnh Minh Pháp", At: at("13:55"), Text: "[Danh thiếp Zalo: Vietpham · SĐT 0912345678]"},
			{Sender: "Trịnh Minh Pháp", At: at("13:56"), Text: "Giao Long"},
		}, nil
	}
	if err := h.kv.Set(context.Background(), InboxKey, `[{"channel":"zl","chat_id":"g1","dump_recent":40}]`); err != nil {
		t.Fatal(err)
	}
	h.w.Sweep(context.Background())
	got, _ := h.kv.Get(context.Background(), RecentKey)
	if !strings.Contains(got, "13:55 23/11 Trịnh Minh Pháp: [Danh thiếp Zalo: Vietpham · SĐT 0912345678]") || len(h.posts) != 0 {
		t.Fatalf("history not dumped, or something was posted: %s %v", got, h.posts)
	}
}

func TestTheZaloProfileGoesWithTheHandOver(t *testing.T) {
	h := newHarness(t, at("09:00"))
	h.w.Distributor.Source = "Marketing nóng"
	h.w.Distributor.Lookup = func(_ context.Context, phone string) (*channels.ZaloProfile, error) {
		return &channels.ZaloProfile{AccountID: "u1", GlobalID: "G1", Name: "Hoang Vung",
			AvatarURL: "https://s240-ava-talk.zadn.vn/a.jpg", Gender: "male", BirthDate: "1990-07-02", BirthYear: 1990}, nil
	}
	h.w.Distribute(context.Background(), h.order(Lead{Name: "Diệu Hướng", Phone: "0964659483", Gender: "Nữ", Address: "Thành phố Hồ Chí Minh"}))
	if len(h.crm.profiles) != 1 {
		t.Fatalf("one profile expected: %+v", h.crm.profiles)
	}
	p := h.crm.profiles[0]
	if p.ZaloGlobalID != "G1" || p.AvatarURL == "" || p.Gender != "female" || p.Province != "Thành phố Hồ Chí Minh" ||
		p.BirthDate != "1990-07-02" || p.Source != "Marketing nóng" || p.Via != "zalo_lookup" {
		t.Fatalf("profile sent: %+v", p)
	}
}

func TestADuplicateZaloIsShownToTheLeader(t *testing.T) {
	h := newHarness(t, at("09:00"))
	h.crm.own("0900000001", "Khách", "u-phap") // the leader's own, so it is handed out
	h.crm.warnings = map[string][]antcrm.Warning{"0900000001": {{Field: "zaloGlobalId", Reason: "belongs_to_other", CustomerNo: 1007}}}
	_, posted, _ := h.w.Distribute(context.Background(), h.order(Lead{Name: "Khách", Phone: "0900000001"}))
	if !strings.Contains(posted, "Zalo của số này đang ở hồ sơ khách #1007") {
		t.Fatalf("the leader should see the duplicate:\n%s", posted)
	}
}

func TestBackfillFillsProfilesOfCustomersAlreadyHandedOut(t *testing.T) {
	h := newHarness(t, at("09:00"))
	h.w.Distribute(context.Background(), h.order(Lead{Name: "A", Phone: "0900000001"}, Lead{Name: "B", Phone: "0900000002"}))
	h.w.Distributor.Lookup = func(_ context.Context, phone string) (*channels.ZaloProfile, error) {
		return &channels.ZaloProfile{AccountID: "x", GlobalID: "G-" + phone, AvatarURL: "https://ava.zdn.vn/" + phone}, nil
	}
	if err := h.kv.Set(context.Background(), InboxKey, `[{"backfill_profiles":true}]`); err != nil {
		t.Fatal(err)
	}
	h.w.Sweep(context.Background())
	if len(h.crm.updates) != 2 {
		t.Fatalf("both customers should be backfilled: %+v", h.crm.updates)
	}
	for _, p := range h.crm.updates {
		if !strings.HasPrefix(p.ZaloGlobalID, "G-09") {
			t.Fatalf("backfill profile: %+v", p)
		}
	}
}

func TestAProfileTheCRMWouldRejectIsCleanedFirst(t *testing.T) {
	now := at("09:00")
	p := antcrm.Profile{AvatarURL: "https://evil.example.com/a.jpg", Gender: "Nữ", BirthDate: "2030-01-01", BirthYear: 1850, Province: strings.Repeat("x", 200), Via: "bogus"}.Clean(now)
	if p.AvatarURL != "" || p.Gender != "" || p.BirthDate != "" || p.BirthYear != 0 || len([]rune(p.Province)) != 120 || p.Via != "" {
		t.Fatalf("not cleaned: %+v", p)
	}
	if antcrm.GenderFromText("Nữ") != "female" || antcrm.GenderFromText("Nam") != "male" {
		t.Fatal("gender words")
	}
}

// Care scores go into the private evening report only. Report itself is also
// what the tool posts in the group, where colleagues would see each other's
// scores.
func TestCareScoresStayOutOfTheGroup(t *testing.T) {
	h := newHarness(t, at("11:48"))
	h.w.Distribute(context.Background(), h.order(Lead{Name: "Vũ Minh", Phone: "0948367891"}))
	h.w.CareSection = func(context.Context, Group) (string, error) { return "🧮 ĐIỂM", nil }
	groups, _ := h.st.Groups(context.Background())
	from, to := h.w.ReportWindow(at("20:05"))
	text, err := h.w.Report(context.Background(), groups[0], from, to)
	if err != nil || strings.Contains(text, "ĐIỂM") {
		t.Fatalf("the on-demand report must not carry scores: %v\n%s", err, text)
	}
	h.now = at("20:00")
	h.w.Sweep(context.Background())
	if len(h.sent["HS0006"]) != 1 || !strings.Contains(h.sent["HS0006"][0], "ĐIỂM") {
		t.Fatalf("the private report carries the scores: %v", h.sent)
	}
}
