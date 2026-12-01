package careask

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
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
	k.m[key] = value
	return nil
}

type fakeCRM struct {
	customers []antcrm.CRMCustomer
	timelines map[string][]antcrm.TimelineEntry
}

func (f *fakeCRM) ListCustomers(_ context.Context, _ string, q antcrm.CustomerQuery) (*antcrm.CustomerPage, error) {
	var out []antcrm.CRMCustomer
	for _, c := range f.customers {
		if q.AssigneeID == "" || (c.Assignee != nil && c.Assignee.UserID == q.AssigneeID) {
			out = append(out, c)
		}
	}
	return &antcrm.CustomerPage{Items: out}, nil
}

func (f *fakeCRM) Timeline(_ context.Context, _ string, id string, _ int) ([]antcrm.TimelineEntry, error) {
	return f.timelines[id], nil
}

type sent struct {
	to, text string
	tag      *Member
}

type harness struct {
	g        *Game
	crm      *fakeCRM
	now      time.Time
	grp      motivation.Group
	roster   Roster
	posts    []sent
	dms      []sent
	failPost bool
}

func at(hhmm string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", "2026-11-27 "+hhmm, zone)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

func customer(id string, no int, name, owner, stage string) antcrm.CRMCustomer {
	return antcrm.CRMCustomer{
		ID: id, FullName: name, CustomerNo: ptr(no), InCRM: true,
		CRMStatus:    &antcrm.Stage{ID: stage, Name: stage},
		Assignee:     &antcrm.Person{UserID: owner},
		CRMEnteredAt: ptr(at("08:00").AddDate(0, 0, -30)),
		ProfileURL:   fmt.Sprintf("https://zalo.hsholding.vn/k/%d", no),
	}
}

func note(when time.Time, by string) antcrm.TimelineEntry {
	return antcrm.TimelineEntry{OccurredAt: when, Type: "ghi-chu", ActorType: "user", Actor: &antcrm.TimelineActor{UserID: by}, Summary: "ghi chú"}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		now: at("08:00"),
		crm: &fakeCRM{timelines: map[string][]antcrm.TimelineEntry{}},
		grp: motivation.Group{Channel: "zl", ChatID: "g1", Name: "Admin A&K Tower"},
		roster: Roster{Members: []Member{
			{PersonCode: "HS0010", Name: "Nguyễn Cửu Tấn Phong", CRMUserID: "u-phong", AccountID: "z-phong", AccountName: "Phong AK", Accounts: []string{"z-phong", "z-phong2"}},
			{PersonCode: "HS0011", Name: "Lương Văn Long", CRMUserID: "u-long", AccountID: "z-long", AccountName: "Long", Accounts: []string{"z-long"}},
			{PersonCode: "HS0001", Name: "Phạm Chí Thành", CRMUserID: "u-owner", AccountID: "z-owner", AccountName: "Thành", Accounts: []string{"z-owner"}},
		}},
	}
	kv := &memKV{m: map[string]string{}}
	sw := motivation.NewStoreAt(kv, SwitchKey)
	if _, err := sw.Set(context.Background(), h.grp, true); err != nil {
		t.Fatal(err)
	}
	g := New(sw, h.crm, kv, "HS0001", zone)
	g.now = func() time.Time { return h.now }
	g.pick = func(int) int { return 0 }
	g.sleep = func(context.Context, time.Duration) {}
	g.Skip = []string{"HS0001"}
	g.ReportTo = []string{"HS0001", "HS0006"}
	g.Leaders = []string{"HS0006", "HS0008"}
	g.Roster = func(context.Context, motivation.Group) (Roster, error) { return h.roster, nil }
	g.Post = func(_ context.Context, grp motivation.Group, text string, tag *Member) error {
		if h.failPost {
			return errors.New("queue full")
		}
		h.posts = append(h.posts, sent{to: grp.ChatID, text: text, tag: tag})
		return nil
	}
	g.SendPerson = func(_ context.Context, code, text string) error {
		h.dms = append(h.dms, sent{to: code, text: text})
		return nil
	}
	h.g = g
	// Phong: an old customer nobody touched for 15 days, and one touched an hour ago.
	h.crm.customers = []antcrm.CRMCustomer{
		customer("c1", 1087, "Anh Nguyễn Văn Tuấn 0912345678", "u-phong", "Lạnh"),
		customer("c2", 1090, "Chị Lan 2PN", "u-phong", "Ấm"),
		customer("c3", 1091, "Ông Bình", "u-phong", "Chốt"),
		customer("c4", 1100, "Hà My", "u-long", "Nóng"),
		customer("c5", 1101, "Khách của chủ", "u-owner", "Ấm"),
	}
	h.crm.timelines["c1"] = []antcrm.TimelineEntry{note(at("10:00").AddDate(0, 0, -15), "u-phong")}
	h.crm.timelines["c2"] = []antcrm.TimelineEntry{note(at("07:00"), "u-phong")}
	h.crm.timelines["c4"] = []antcrm.TimelineEntry{note(at("09:00").AddDate(0, 0, -3), "u-long")}
	return h
}

func (h *harness) sweepAt(hhmm string) {
	h.now = at(hhmm)
	h.g.Sweep(context.Background())
}

func TestShortName(t *testing.T) {
	cases := map[string]string{
		"Anh Nguyễn Văn Tuấn 0912345678": "anh T.",
		"Chị Lan 2PN":                    "chị L.",
		"Nguyễn Văn Tuấn":                "T.",
		"Hà My":                          "M.",
		"Minh Anh":                       "M.",
		"a Hùng AK":                      "anh H.",
		"0912345678":                     "",
	}
	for in, want := range cases {
		if got := ShortName(in); got != want {
			t.Errorf("ShortName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := GivenName("Nguyễn Cửu Tấn Phong"); got != "Phong" {
		t.Errorf("GivenName = %q", got)
	}
}

func TestAsksOncePerSlotWithinHours(t *testing.T) {
	h := newHarness(t)
	h.sweepAt("07:59")
	if len(h.posts) != 0 {
		t.Fatalf("asked before 08:00: %v", h.posts)
	}
	h.sweepAt("08:00")
	h.sweepAt("08:01")
	if len(h.posts) != 1 {
		t.Fatalf("want one question in the 08:00 slot, got %d", len(h.posts))
	}
	h.sweepAt("08:15")
	if len(h.posts) != 2 {
		t.Fatalf("want a second question at 08:15, got %d", len(h.posts))
	}
	// A slot more than five minutes gone (the gateway was down) is skipped.
	h.sweepAt("08:37")
	if len(h.posts) != 2 {
		t.Fatalf("a stale slot was asked: %d", len(h.posts))
	}
	h.now = at("22:00")
	h.g.Sweep(context.Background())
	for _, p := range h.posts {
		if strings.Contains(p.text, "lượt 22:00") {
			t.Fatal("asked at 22:00")
		}
	}
}

func TestRotationAndOwnerSkipped(t *testing.T) {
	h := newHarness(t)
	h.sweepAt("08:00")
	h.sweepAt("08:15")
	if len(h.posts) != 2 {
		t.Fatalf("posts = %d", len(h.posts))
	}
	first, second := h.posts[0].tag.PersonCode, h.posts[1].tag.PersonCode
	if first == second {
		t.Fatalf("the same person was asked twice in one cycle: %s", first)
	}
	for _, p := range h.posts {
		if p.tag.PersonCode == "HS0001" {
			t.Fatal("the owner was asked")
		}
	}
	// Both were asked within the hour: nobody is free at 08:30.
	h.sweepAt("08:30")
	if len(h.posts) != 2 {
		t.Fatalf("somebody was asked twice within the hour")
	}
}

func TestQuestionFavoursTheStalestCustomer(t *testing.T) {
	h := newHarness(t)
	r, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010")
	if err != nil {
		t.Fatal(err)
	}
	if r.CustomerID != "c1" {
		t.Fatalf("asked about %s; want c1, untouched for 15 days (c2 was updated today, c3 is closed)", r.CustomerID)
	}
	text := h.posts[0].text
	for _, want := range []string{"@Phong AK ơi", "#1087 anh T.", "Lạnh", "cách đây 15 ngày", "15 phút", "zalo.hsholding.vn/k/1087"} {
		if !strings.Contains(text, want) {
			t.Errorf("question lacks %q:\n%s", want, text)
		}
	}
	for _, leak := range []string{"0912345678", "Tuấn"} {
		if strings.Contains(text, leak) {
			t.Errorf("question shows %q in the group:\n%s", leak, text)
		}
	}
}

func TestCustomerNotAskedTwiceInAWeek(t *testing.T) {
	h := newHarness(t)
	h.g.FreshFor = 0 // c2 counts too
	r1, err := h.g.Ask(context.Background(), h.grp, "08:00", "")
	if err != nil {
		t.Fatal(err)
	}
	h.now = at("10:00")
	r2, err := h.g.Ask(context.Background(), h.grp, "10:00", r1.Person)
	if err != nil {
		t.Fatal(err)
	}
	// try (a named person) may pick any customer; the schedule may not.
	h.now = at("12:00")
	h.g.st.Bags = map[string][]string{}
	for range 3 {
		r, err := h.g.Ask(context.Background(), h.grp, "12:00", "")
		if err != nil {
			break
		}
		if r.Person == r1.Person && (r.CustomerID == r1.CustomerID || r.CustomerID == r2.CustomerID) {
			t.Fatalf("customer %s asked about twice in a week", r.CustomerID)
		}
		h.now = h.now.Add(2 * time.Hour)
	}
}

func TestOnTimeAnswerFollowUpAndOthers(t *testing.T) {
	h := newHarness(t)
	r, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h.now = at("08:05")
	if _, ok := h.g.Route(ctx, "zl", "g1", "z-long", true, false, "khách này em không biết ạ"); ok {
		t.Fatal("somebody else's message was taken as the answer")
	}
	if _, ok := h.g.Route(ctx, "zl", "g1", "z-phong2", true, false, "ok"); ok {
		t.Fatal("\"ok\" counted as an answer")
	}
	note, ok := h.g.Route(ctx, "zl", "g1", "z-phong2", true, false, "hôm qua em gọi rồi, khách chờ bán nhà cũ")
	if !ok || !strings.Contains(note, "+3") || !strings.Contains(note, "\"1087\"") {
		t.Fatalf("answer not taken on time: ok=%v note=%s", ok, note)
	}
	h.now = at("08:07")
	note, ok = h.g.Route(ctx, "zl", "g1", "z-phong", true, false, "ghi")
	if !ok || !strings.Contains(note, "crm action note") || !strings.Contains(note, "NO_REPLY") {
		t.Fatalf("\"ghi\" did not reach the bot: ok=%v note=%s", ok, note)
	}
	h.now = at("09:00")
	if _, ok := h.g.Route(ctx, "zl", "g1", "z-phong", true, false, "chuyện khác hoàn toàn nhé mọi người"); ok {
		t.Fatal("still following long after the answer")
	}
	h.sweepAt("08:20")
	if len(h.dms) != 0 {
		t.Fatalf("a person who answered was reminded: %v", h.dms)
	}
	rounds, _ := h.g.Today(ctx, h.grp)
	if len(rounds) == 0 || rounds[0].Points != PointsOnTime || rounds[0].Late || rounds[0].CustomerID != r.CustomerID {
		t.Fatalf("round = %+v", rounds)
	}
}

func TestReminderTakesPointsAndLateAnswerInDM(t *testing.T) {
	h := newHarness(t)
	if _, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h.now = at("08:10")
	if _, ok := h.g.Route(ctx, "zl", "z-phong", "z-phong", false, true, "anh ơi em hỏi chuyện khác"); ok {
		t.Fatal("a private message before the reminder was taken as the answer")
	}
	h.sweepAt("08:14")
	if len(h.dms) != 0 {
		t.Fatal("reminded before 15 minutes")
	}
	h.sweepAt("08:15")
	h.sweepAt("08:16")
	if len(h.dms) != 1 || h.dms[0].to != "HS0010" {
		t.Fatalf("want one reminder to HS0010, got %v", h.dms)
	}
	dm := h.dms[0].text
	for _, want := range []string{"Phong ơi", "quên trả lời trong nhóm", "-2 điểm", "Admin A&K Tower", "Em hỏi lại nhé"} {
		if !strings.Contains(dm, want) {
			t.Errorf("reminder lacks %q:\n%s", want, dm)
		}
	}
	h.now = at("09:00")
	note, ok := h.g.Route(ctx, "zl", "z-phong", "z-phong", false, true, "em gọi rồi mà khách không nghe máy")
	if !ok || !strings.Contains(note, "muộn") {
		t.Fatalf("late answer not taken: %v %s", ok, note)
	}
	rounds, _ := h.g.Today(ctx, h.grp)
	if rounds[0].Points != PointsMissed+PointsLate || !rounds[0].Late {
		t.Fatalf("points = %d late=%v", rounds[0].Points, rounds[0].Late)
	}
}

func TestAnswerPastTimeBeforeReminder(t *testing.T) {
	h := newHarness(t)
	if _, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010"); err != nil {
		t.Fatal(err)
	}
	h.now = at("08:15").Add(30 * time.Second)
	if _, ok := h.g.Route(context.Background(), "zl", "g1", "z-phong", true, true, "khách vẫn đang suy nghĩ ạ"); !ok {
		t.Fatal("not taken")
	}
	h.sweepAt("08:16")
	if len(h.dms) != 0 {
		t.Fatal("reminded after answering")
	}
	rounds, _ := h.g.Today(context.Background(), h.grp)
	if rounds[0].Points != PointsMissed+PointsLate {
		t.Fatalf("points = %d", rounds[0].Points)
	}
}

func TestDayRoundUp(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.g.Ask(ctx, h.grp, "08:00", "HS0010"); err != nil {
		t.Fatal(err)
	}
	h.now = at("08:03")
	h.g.Route(ctx, "zl", "g1", "z-phong", true, false, "khách hẹn cuối tuần xem nhà mẫu")
	h.now = at("21:45")
	if _, err := h.g.Ask(ctx, h.grp, "21:45", "HS0011"); err != nil {
		t.Fatal(err)
	}
	posts := len(h.posts)
	// 22:05 with Long's question still inside its 15 minutes: wait.
	h.now = at("22:05")
	h.g.report(ctx, h.grp, "2026-11-27")
	if len(h.posts) != posts {
		t.Fatal("rounded up while a question was still waiting")
	}
	h.sweepAt("22:06") // reminds Long, then rounds up
	if len(h.posts) != posts+1 {
		t.Fatalf("no round-up posted (posts %d → %d)", posts, len(h.posts))
	}
	day := h.posts[len(h.posts)-1].text
	if !strings.Contains(day, "🥇 **Nguyễn Cửu Tấn Phong**: 3 điểm") || strings.Contains(day, "Long") || !strings.Contains(day, "1/2") {
		t.Fatalf("group round-up wrong:\n%s", day)
	}
	var private []sent
	for _, d := range h.dms {
		if strings.Contains(d.text, "📋") {
			private = append(private, d)
		}
	}
	if len(private) != 2 || !strings.Contains(private[0].text, "Lương Văn Long") || !strings.Contains(private[0].text, "Khách chưa ai trả lời") ||
		!strings.Contains(private[0].text, "Hà My") {
		t.Fatalf("private table wrong: %v", private)
	}
	h.sweepAt("22:30")
	if len(h.posts) != posts+1 {
		t.Fatal("rounded up twice")
	}
}

func TestOutsidersStopTheGame(t *testing.T) {
	h := newHarness(t)
	h.roster.Outsiders = []string{"Chị Nhung"}
	if _, err := h.g.Ask(context.Background(), h.grp, "08:00", ""); !errors.Is(err, ErrOutsiders) {
		t.Fatalf("err = %v", err)
	}
	if len(h.posts) != 0 {
		t.Fatal("asked in a group with outsiders")
	}
}

func TestFailedPostLeavesNoRound(t *testing.T) {
	h := newHarness(t)
	h.failPost = true
	if _, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010"); err == nil {
		t.Fatal("want an error")
	}
	rounds, _ := h.g.Today(context.Background(), h.grp)
	if len(rounds) != 0 {
		t.Fatalf("a question never posted is waiting for an answer: %v", rounds)
	}
	h.sweepAt("08:30")
	if len(h.dms) != 0 {
		t.Fatal("reminded about a question never posted")
	}
}

func TestHelpGoesToLeaders(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, _, err := h.g.Help(ctx, "HS0010", 1087, "cần chính sách vay"); err == nil {
		t.Fatal("help passed on for a customer nobody asked about")
	}
	if _, err := h.g.Ask(ctx, h.grp, "08:00", "HS0010"); err != nil {
		t.Fatal(err)
	}
	_, sentTo, err := h.g.Help(ctx, "HS0010", 1087, "khách hỏi chính sách vay 0%")
	if err != nil || len(sentTo) != 2 {
		t.Fatalf("sent=%v err=%v", sentTo, err)
	}
	if !strings.Contains(h.dms[0].text, "Nguyễn Cửu Tấn Phong") || !strings.Contains(h.dms[0].text, "chính sách vay 0%") {
		t.Fatalf("help message: %s", h.dms[0].text)
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	h := newHarness(t)
	if _, err := h.g.Ask(context.Background(), h.grp, "08:00", "HS0010"); err != nil {
		t.Fatal(err)
	}
	// A new process on the same store.
	g2 := New(h.g.Switch, h.crm, h.g.KV, "HS0001", zone)
	g2.now = h.g.now
	h.now = at("08:04")
	if _, ok := g2.Route(context.Background(), "zl", "g1", "z-phong", true, false, "khách đang chờ ngân hàng duyệt"); !ok {
		t.Fatal("the answer was lost across a restart")
	}
}
