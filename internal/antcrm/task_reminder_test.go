package antcrm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// dayServer stands in for the CRM's two digest endpoints.
type dayServer struct {
	*httptest.Server
	people      string
	digest      string
	digestCalls int
}

func newDayServer(t *testing.T, people, digest string) *dayServer {
	t.Helper()
	s := &dayServer{people: people, digest: digest}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks/digest/people" {
			_, _ = w.Write([]byte(s.people))
			return
		}
		s.digestCalls++
		_, _ = w.Write([]byte(s.digest))
	}))
	t.Cleanup(s.Close)
	return s
}

// memLedger is the durable "already said" memory, in memory.
type memLedger struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (l *memLedger) claim(_ context.Context, key, _ string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys = map[string]bool{}
	}
	if l.keys[key] {
		return false, nil
	}
	l.keys[key] = true
	return true, nil
}

func (l *memLedger) release(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, key)
	return nil
}

func at(clock string) func() time.Time {
	return func() time.Time {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-20 "+clock, Zone)
		return tm
	}
}

func reminderFor(s *dayServer, out *sent, l *memLedger, clock string) *TaskReminder {
	r := NewTaskReminder(NewClient(s.URL, "k"), out.send, l.claim)
	r.Release = l.release
	r.now = at(clock)
	return r
}

const onePerson = `{"date":"2026-11-20","workday":true,"planDeadline":"09:00","people":[%s]}`

func people(flags string) string { return strings.Replace(onePerson, "%s", flags, 1) }

// Somebody who planned nothing is told once in the morning — not again five
// minutes later, and not in the afternoon when the gateway happens to restart.
func TestNoPlanIsSaidOnceAndOnlyInTheMorning(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","noPlanToday":true}`), `{}`)
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "08:55").Sweep(context.Background())
	if out.count("HS0011") != 0 {
		t.Fatalf("nudged before the plan deadline")
	}
	r := reminderFor(s, out, l, "09:05")
	r.Sweep(context.Background())
	r.Sweep(context.Background())
	if out.count("HS0011") != 1 || !strings.Contains(out.first("HS0011"), "chưa lên việc") {
		t.Fatalf("want exactly one morning nudge, got %d: %q", out.count("HS0011"), out.first("HS0011"))
	}
	reminderFor(s, out, &memLedger{}, "15:30").Sweep(context.Background())
	if out.count("HS0011") != 1 {
		t.Errorf("the morning nudge went out in the afternoon")
	}
	if s.digestCalls != 0 {
		t.Errorf("read the person's tasks for a nudge that needs none")
	}
}

// A timed task is nudged once inside the half hour before it, and again only
// if its deadline moves.
func TestADeadlineIsNudgedOnceUnlessItMoves(t *testing.T) {
	digest := func(due string) string {
		return `{"dueSoon":[{"id":"t1","no":128,"title":"Soạn báo giá","hasTime":true,"dueAt":"` + due + `"}]}`
	}
	s := newDayServer(t, people(`{"personCode":"HS0011","dueSoonCount":1}`), digest("2026-11-20T15:00:00+07:00"))
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "14:10").Sweep(context.Background())
	if out.count("HS0011") != 0 {
		t.Fatalf("nudged 50 minutes ahead; the lead is 30")
	}
	reminderFor(s, out, l, "14:35").Sweep(context.Background())
	reminderFor(s, out, l, "14:40").Sweep(context.Background())
	if out.count("HS0011") != 1 || !strings.Contains(out.first("HS0011"), "25 phút nữa") || !strings.Contains(out.first("HS0011"), "#128") {
		t.Fatalf("want one nudge 25 minutes ahead, got %d: %q", out.count("HS0011"), out.first("HS0011"))
	}
	s.digest = digest("2026-11-20T15:10:00+07:00")
	reminderFor(s, out, l, "14:45").Sweep(context.Background())
	if out.count("HS0011") != 2 {
		t.Errorf("a moved deadline did not earn a fresh nudge")
	}
}

// A late task is named to its owner at most once a day: the afternoon names
// it, the evening summary counts it without naming it again.
func TestALateTaskIsNamedOnceADay(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","todayCount":1,"overdueCount":1}`),
		`{"doneToday":2,
		  "today":[{"id":"t1","no":1,"title":"Việc hôm nay","priorityScore":40}],
		  "overdue":[{"id":"t2","no":2,"title":"Việc trễ cũ","overdue":true,"overdueDays":3,"priorityScore":75}]}`)
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "14:05").Sweep(context.Background())
	noon := out.first("HS0011")
	if !strings.Contains(noon, "Việc trễ cũ") || !strings.Contains(noon, "trễ 3 ngày") {
		t.Fatalf("the afternoon nudge did not name the late task: %q", noon)
	}
	// Highest score first, as the CRM ranks them.
	if strings.Index(noon, "Việc trễ cũ") > strings.Index(noon, "Việc hôm nay") {
		t.Errorf("tasks are not in priority order:\n%s", noon)
	}

	reminderFor(s, out, l, "17:35").Sweep(context.Background())
	if out.count("HS0011") != 2 {
		t.Fatalf("want an afternoon and an evening message, got %d", out.count("HS0011"))
	}
	out.mu.Lock()
	evening := out.msgs["HS0011"][1]
	out.mu.Unlock()
	if strings.Contains(evening, "Việc trễ cũ") {
		t.Errorf("the late task was named a second time today:\n%s", evening)
	}
	for _, want := range []string{"Đã xong 2 việc", "Việc hôm nay", "1 việc trễ từ trước", "dời việc"} {
		if !strings.Contains(evening, want) {
			t.Errorf("the summary lacks %q:\n%s", want, evening)
		}
	}
}

// Whoever gave a task hears once that it is more than a day late.
func TestTheGiverHearsOnceThatTheirTaskIsLate(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0001","assignedOverdueCount":1}`),
		`{"assignedOverdue":[{"overdueDays":2,"task":{"id":"t5","no":5,"title":"Gửi hợp đồng",
			"dueAt":"2026-11-18T09:00:00+07:00","assignee":{"fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"}}}]}`)
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "10:00").Sweep(context.Background())
	reminderFor(s, out, l, "10:05").Sweep(context.Background())
	got := out.first("HS0001")
	if out.count("HS0001") != 1 || !strings.Contains(got, "Gửi hợp đồng") || !strings.Contains(got, "Nguyễn Mỹ Huy") || !strings.Contains(got, "trễ 2 ngày") {
		t.Errorf("want one notice naming the task, the person and the delay; got %d: %q", out.count("HS0001"), got)
	}
}

// A day Ant CRM calls off gets no daily messages.
func TestADayOffGetsNoSummaries(t *testing.T) {
	flags := `{"date":"2026-11-20","workday":false,"planDeadline":"09:00","people":[
		{"personCode":"HS0011","noPlanToday":true,"todayCount":2,"overdueCount":1}]}`
	s := newDayServer(t, flags, `{"today":[{"id":"t1","no":1,"title":"x"}]}`)
	out := newSent()
	for _, clock := range []string{"09:05", "14:05", "17:35"} {
		reminderFor(s, out, &memLedger{}, clock).Sweep(context.Background())
	}
	if out.count("HS0011") != 0 {
		t.Errorf("a day off was nudged: %q", out.first("HS0011"))
	}
}

// A nudge that could not be delivered is tried again on the next pass
// rather than counted as said.
func TestAMissedNudgeIsTriedAgain(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","noPlanToday":true}`), `{}`)
	out, l := newSent(), &memLedger{}
	r := reminderFor(s, out, l, "09:05")
	r.Send = func(context.Context, string, string) error { return errors.New("hàng đợi gửi đang đầy") }
	r.Sweep(context.Background())

	r.Send = out.send
	r.Sweep(context.Background())
	if out.count("HS0011") != 1 {
		t.Errorf("the nudge was not retried after a failed send")
	}
}

// Before the CRM's day summary exists, a task with a time on it is still
// nudged — from the plain task listing.
func TestADeadlineIsNudgedEvenWithoutTheDaySummary(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/tasks/digest") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		asked = r.Header.Get("X-Ant-Acting-Person") + " " + r.URL.Query().Get("scope")
		_, _ = w.Write([]byte(`{"items":[
			{"id":"t1","no":128,"title":"Họp giao ban","hasTime":true,"dueAt":"2026-11-20T15:00:00+07:00"},
			{"id":"t2","no":129,"title":"Việc chỉ có ngày","hasTime":false,"dueAt":"2026-11-20T00:00:00+07:00"}],
			"scope":"me","pagination":{"total":2}}`))
	}))
	defer srv.Close()

	out, l := newSent(), &memLedger{}
	r := NewTaskReminder(NewClient(srv.URL, "k"), out.send, l.claim)
	r.now = at("14:40")
	r.People = func(context.Context) []string { return []string{"HS0011"} }
	r.Sweep(context.Background())
	r.Sweep(context.Background())

	if asked != "HS0011 me" {
		t.Errorf("the listing was read as %q", asked)
	}
	got := out.first("HS0011")
	if out.count("HS0011") != 1 || !strings.Contains(got, "Họp giao ban") || strings.Contains(got, "chỉ có ngày") {
		t.Errorf("want one nudge for the timed task only, got %d: %q", out.count("HS0011"), got)
	}
}

// The owner runs every day at every hour: a task that goes a day late on a
// Sunday night is reported to whoever gave it then, not on Monday morning.
func TestTheGiverHearsOnADayOffAndAtNight(t *testing.T) {
	flags := `{"date":"2026-11-20","workday":false,"planDeadline":"09:00","people":[
		{"personCode":"HS0001","assignedOverdueCount":1}]}`
	s := newDayServer(t, flags, `{"assignedOverdue":[{"overdueDays":1,"task":{"id":"t5","no":5,"title":"Gửi hợp đồng",
		"dueAt":"2026-11-19T22:00:00+07:00","assignee":{"fullName":"Huy","personCode":"HS0011"}}}]}`)
	out := newSent()
	reminderFor(s, out, &memLedger{}, "22:10").Sweep(context.Background())
	if out.count("HS0001") != 1 {
		t.Errorf("the giver was not told on a day off at night")
	}
}

// A task the CRM says needs a decision is named in the evening even if it was
// already named in the afternoon, and is not offered "move to tomorrow".
func TestATaskNeedingADecisionIsPutToThePerson(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","todayCount":0,"overdueCount":2,"needsDecisionCount":1}`),
		`{"overdue":[
			{"id":"t2","no":2,"title":"Việc tồn lâu","overdue":true,"overdueDays":3,"rescheduleCount":1,"needsDecision":true,"priorityScore":80},
			{"id":"t3","no":3,"title":"Việc trễ hôm qua","overdue":true,"overdueDays":1,"priorityScore":40}]}`)
	out, l := newSent(), &memLedger{}
	reminderFor(s, out, l, "14:05").Sweep(context.Background())
	reminderFor(s, out, l, "17:35").Sweep(context.Background())

	out.mu.Lock()
	evening := out.msgs["HS0011"][len(out.msgs["HS0011"])-1]
	out.mu.Unlock()
	for _, want := range []string{"1 việc phải quyết hôm nay", "Việc tồn lâu", "đã dời 1 lần", "không dời tiếp sang mai được", "bỏ kèm lý do"} {
		if !strings.Contains(evening, want) {
			t.Errorf("the summary lacks %q:\n%s", want, evening)
		}
	}
	// The ordinary late task was named at 14:00, so it is only counted now.
	if strings.Contains(evening, "Việc trễ hôm qua") {
		t.Errorf("an ordinary late task was named twice in one day:\n%s", evening)
	}
}

// A backlog reaching the limit is reported to the person's manager once, and
// again only after it has gone back under and crossed a second time.
func TestAManagerHearsOnceWhenABacklogReachesTheLimit(t *testing.T) {
	over := people(`{"personCode":"HS0011","fullName":"Nguyễn Mỹ Huy","overdueCount":10,"overLimit":true,
		"manager":{"userId":"u1","fullName":"Trịnh Minh Pháp","personCode":"HS0006"}}`)
	under := people(`{"personCode":"HS0011","fullName":"Nguyễn Mỹ Huy","overdueCount":4,"overLimit":false,
		"manager":{"userId":"u1","fullName":"Trịnh Minh Pháp","personCode":"HS0006"}}`)
	s := newDayServer(t, over, `{}`)
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "10:00").Sweep(context.Background())
	reminderFor(s, out, l, "10:05").Sweep(context.Background())
	if out.count("HS0006") != 1 || !strings.Contains(out.first("HS0006"), "Nguyễn Mỹ Huy") || !strings.Contains(out.first("HS0006"), "10 việc trễ") {
		t.Fatalf("want one report to the manager, got %d: %q", out.count("HS0006"), out.first("HS0006"))
	}
	s.people = under
	reminderFor(s, out, l, "11:00").Sweep(context.Background())
	s.people = over
	reminderFor(s, out, l, "12:00").Sweep(context.Background())
	if out.count("HS0006") != 2 {
		t.Errorf("crossing the limit a second time was not reported")
	}
}

// With no manager from the CRM and no fallback set, nobody is told — a guess
// is not made.
func TestNobodyIsGuessedAsAManager(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","overdueCount":10,"overLimit":true,"zeroDoneStreak":2}`), `{}`)
	out := newSent()
	reminderFor(s, out, &memLedger{}, "09:05").Sweep(context.Background())
	for person := range out.msgs {
		if person != "HS0011" {
			t.Errorf("somebody was picked as a manager: %s", person)
		}
	}
	// The fallback, when set, is used.
	r := reminderFor(s, out, &memLedger{}, "09:05")
	r.EscalateTo = "HS0001"
	r.Sweep(context.Background())
	if out.count("HS0001") != 2 {
		t.Errorf("want the over-limit and the two-day report at the fallback, got %d", out.count("HS0001"))
	}
}

// One day with work and nothing finished: the person is asked, privately.
// Two in a row: their manager hears as well.
func TestADayWithNothingFinishedIsFollowedUp(t *testing.T) {
	mgr := `"manager":{"userId":"u1","fullName":"Pháp","personCode":"HS0006"}`
	s := newDayServer(t, people(`{"personCode":"HS0011","fullName":"Huy","zeroDoneStreak":1,`+mgr+`}`), `{}`)
	out, l := newSent(), &memLedger{}
	reminderFor(s, out, l, "09:05").Sweep(context.Background())
	if out.count("HS0011") != 1 || !strings.Contains(out.first("HS0011"), "Hôm qua") || out.count("HS0006") != 0 {
		t.Fatalf("after one day only the person should be asked: person=%d manager=%d", out.count("HS0011"), out.count("HS0006"))
	}

	s.people = people(`{"personCode":"HS0011","fullName":"Huy","zeroDoneStreak":2,` + mgr + `}`)
	out2, l2 := newSent(), &memLedger{}
	reminderFor(s, out2, l2, "09:05").Sweep(context.Background())
	if out2.count("HS0011") != 1 || out2.count("HS0006") != 1 || !strings.Contains(out2.first("HS0006"), "2 ngày làm việc liên tiếp") {
		t.Errorf("after two days the manager should hear too: person=%d manager=%q", out2.count("HS0011"), out2.first("HS0006"))
	}
}

// The report goes to the first person up the chain that the bot can reach:
// a department head who is not linked does not swallow it.
func TestAReportGoesToTheFirstReachableSuperior(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","fullName":"Huy","overdueCount":10,"overLimit":true,"reportsTo":[
		{"fullName":"Trưởng nhóm chưa nối","personCode":null,"linked":false,"role":"head"},
		{"fullName":"Tạ Văn Thảo","personCode":"HS0009","linked":true,"role":"head"},
		{"fullName":"Phạm Chí Thành","personCode":"HS0001","linked":true,"role":"owner"}]}`), `{}`)
	out := newSent()
	reminderFor(s, out, &memLedger{}, "10:00").Sweep(context.Background())
	if out.count("HS0009") != 1 || out.count("HS0001") != 0 {
		t.Errorf("want the report at HS0009 only: HS0009=%d HS0001=%d", out.count("HS0009"), out.count("HS0001"))
	}
}

// A clock that has run four hours earns one question, and another only after
// the person has answered.
func TestALongRunningClockIsAskedAboutOnce(t *testing.T) {
	digest := func(confirmed string) string {
		return `{"running":{"task":{"id":"t1","no":128,"title":"Soạn báo giá"},"startedAt":"2026-11-20T08:00:00+07:00",
			"lastConfirmedAt":"` + confirmed + `","runningMin":250,"needsConfirm":true}}`
	}
	s := newDayServer(t, people(`{"personCode":"HS0011","running":true,"needsConfirm":true}`), digest("2026-11-20T08:00:00+07:00"))
	out, l := newSent(), &memLedger{}
	reminderFor(s, out, l, "12:10").Sweep(context.Background())
	reminderFor(s, out, l, "12:15").Sweep(context.Background())
	got := out.first("HS0011")
	if out.count("HS0011") != 1 || !strings.Contains(got, "#128") || !strings.Contains(got, "4 tiếng 10 phút") || !strings.Contains(got, "còn làm") {
		t.Fatalf("want one question, got %d: %q", out.count("HS0011"), got)
	}
	s.digest = digest("2026-11-20T12:20:00+07:00")
	reminderFor(s, out, l, "16:25").Sweep(context.Background())
	if out.count("HS0011") != 2 {
		t.Errorf("four hours after confirming, the question was not asked again")
	}
}

// On Monday morning whoever leads a team gets last week in numbers; somebody
// who leads nobody gets nothing and is not asked about again.
func TestTheWeekIsSummedUpForWhoeverLeadsATeam(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks/digest/people":
			_, _ = w.Write([]byte(`{"date":"2026-11-23","workday":true,"planDeadline":"09:00","people":[
				{"personCode":"HS0009"},{"personCode":"HS0011"}]}`))
		case "/tasks/digest/team":
			who := r.Header.Get("X-Ant-Acting-Person")
			asked = append(asked, who+" "+r.URL.Query().Get("from")+".."+r.URL.Query().Get("to"))
			if who == "HS0011" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"forbidden_actor","message":"x","details":{"reason":"not_team_lead"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"department":{"id":"d1","name":"HS_PKD_1"},
				"members":[{"fullName":"Huy","personCode":"HS0011","linked":true,"plannedInRange":9,"doneInRange":6,"overdueCount":2},
					{"fullName":"Long","linked":false,"plannedInRange":4,"doneInRange":4}],
				"totals":{"memberCount":2,"plannedInRange":13,"doneInRange":10,"overdueCount":2,"needsDecisionCount":1}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	out, l := newSent(), &memLedger{}
	mk := func(clock string) *TaskReminder {
		r := NewTaskReminder(NewClient(srv.URL, "k"), out.send, l.claim)
		r.Release = l.release
		r.now = func() time.Time { // Monday 23/11/2026
			tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-23 "+clock, Zone)
			return tm
		}
		return r
	}
	mk("08:35").Sweep(context.Background())
	mk("08:40").Sweep(context.Background())

	if len(asked) != 2 || asked[0] != "HS0009 2026-11-16..2026-11-22" {
		t.Errorf("want each person asked once, for last Monday to Sunday: %v", asked)
	}
	got := out.first("HS0009")
	for _, want := range []string{"16/11–22/11", "HS_PKD_1", "13 việc", "xong **10** (76%)", "Huy**: xong 6/9 · tồn 2", "1 việc cần quyết"} {
		if !strings.Contains(got, want) {
			t.Errorf("the weekly report lacks %q:\n%s", want, got)
		}
	}
	if out.count("HS0009") != 1 || out.count("HS0011") != 0 {
		t.Errorf("HS0009=%d HS0011=%d", out.count("HS0009"), out.count("HS0011"))
	}
}

// A timed task is nudged half an hour ahead and again, marked important, when
// its hour comes — found then in today's list, where the CRM moves it.
func TestADeadlineIsNudgedAheadAndAgainOnTheHour(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011","dueSoonCount":1,"todayCount":1}`),
		`{"dueSoon":[{"id":"t1","no":128,"title":"Soạn báo giá","hasTime":true,"dueAt":"2026-11-20T15:00:00+07:00"}]}`)
	out, l := newSent(), &memLedger{}

	reminderFor(s, out, l, "14:35").Sweep(context.Background())
	if out.count("HS0011") != 1 || strings.Contains(out.first("HS0011"), "QUAN TRỌNG") {
		t.Fatalf("want the plain nudge ahead first, got %d: %q", out.count("HS0011"), out.first("HS0011"))
	}
	s.digest = `{"today":[{"id":"t1","no":128,"title":"Soạn báo giá","hasTime":true,"overdue":true,"dueAt":"2026-11-20T15:00:00+07:00"}]}`
	reminderFor(s, out, l, "15:00").Sweep(context.Background())
	reminderFor(s, out, l, "15:01").Sweep(context.Background())
	if out.count("HS0011") != 2 || !strings.Contains(out.last("HS0011"), "QUAN TRỌNG") {
		t.Fatalf("want one important nudge on the hour, got %d: %q", out.count("HS0011"), out.last("HS0011"))
	}
	reminderFor(s, out, l, "15:20").Sweep(context.Background())
	if out.count("HS0011") != 2 {
		t.Errorf("nudged again after the hour had passed")
	}
}

// A task created after its half-hour mark still gets the nudge on the hour.
func TestALateCreatedTaskIsStillNudgedOnTheHour(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0010","todayCount":1}`),
		`{"today":[{"id":"t9","no":7,"title":"Gọi khách","hasTime":true,"dueAt":"2026-11-20T09:00:00+07:00"}]}`)
	out, l := newSent(), &memLedger{}
	reminderFor(s, out, l, "09:01").Sweep(context.Background())
	if out.count("HS0010") != 1 || !strings.Contains(out.first("HS0010"), "ĐẾN HẠN") {
		t.Fatalf("want the on-the-hour nudge, got %d: %q", out.count("HS0010"), out.first("HS0010"))
	}
}

func morningTrial() *MorningPlan {
	return &MorningPlan{At: 7*60 + 30, ReportAt: 8 * 60, Until: "2026-11-21", AskOn: "2026-11-22",
		Boss: "HS0006", People: []string{"HS0011", "HS0008"}, Owner: "HS0001"}
}

// Only the listed people are asked for the day's plan, once, at 07:30.
// At 08:00 the boss sees everyone's plan, and whoever has none is reminded.
func TestTheMorningPlanRule(t *testing.T) {
	s := newDayServer(t, strings.Replace(onePerson, "%s",
		`{"personCode":"HS0011","fullName":"Hoàng Văn Phú"},{"personCode":"HS0008","fullName":"Mai Điệp"},{"personCode":"HS0020"},{"personCode":"HS0006"}`, 1), `{}`)
	s.Server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/tasks/digest/people":
			_, _ = w.Write([]byte(s.people))
		case r.Header.Get("X-Ant-Acting-Person") == "HS0008":
			_, _ = w.Write([]byte(`{"today":[{"id":"t1","no":3,"title":"Họp sale","dueAt":"2026-11-20T10:00:00+07:00"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	})
	out, l := newSent(), &memLedger{}
	sweep := func(clock string) {
		r := reminderFor(s, out, l, clock)
		r.MorningPlan = morningTrial()
		r.Sweep(context.Background())
	}
	sweep("07:30")
	sweep("07:35")
	if out.count("HS0011") != 1 || !strings.Contains(out.first("HS0011"), "trước **08:00**") {
		t.Fatalf("listed person: want one morning ask, got %d: %q", out.count("HS0011"), out.first("HS0011"))
	}
	if out.count("HS0020") != 0 || out.count("HS0006") != 0 {
		t.Errorf("someone outside the list was asked")
	}
	sweep("08:00")
	sweep("08:01")
	if out.count("HS0006") != 1 || !strings.Contains(out.first("HS0006"), "1/2 người đã gửi") ||
		!strings.Contains(out.first("HS0006"), "Họp sale") || !strings.Contains(out.first("HS0006"), "Hoàng Văn Phú") {
		t.Fatalf("boss: want one report, got %d: %q", out.count("HS0006"), out.first("HS0006"))
	}
	if out.count("HS0011") != 2 || !strings.Contains(out.last("HS0011"), "chưa gửi kế hoạch") {
		t.Fatalf("no plan by 08:00: want one reminder, got %d: %q", out.count("HS0011"), out.last("HS0011"))
	}
	if out.count("HS0008") != 1 {
		t.Errorf("someone who sent a plan was reminded")
	}
}

// The rule skips Sunday, stops after its last day, and on AskOn asks both
// the owner and the boss once.
func TestTheMorningPlanTrialEnds(t *testing.T) {
	s := newDayServer(t, people(`{"personCode":"HS0011"}`), `{}`)
	out, l := newSent(), &memLedger{}
	run := func(day, clock string) {
		r := NewTaskReminder(NewClient(s.URL, "k"), out.send, l.claim)
		r.MorningPlan = morningTrial()
		r.now = func() time.Time {
			tm, _ := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, Zone)
			return tm
		}
		r.Sweep(context.Background())
	}
	s.people = strings.Replace(s.people, "2026-11-20", "2026-11-22", 1)
	run("2026-11-22", "07:31")
	run("2026-11-22", "08:05")
	run("2026-11-22", "08:06")
	if out.count("HS0011") != 0 {
		t.Errorf("asked for a plan after the trial ended")
	}
	for _, who := range []string{"HS0001", "HS0006"} {
		if out.count(who) != 1 || !strings.Contains(out.first(who), "Hết 7 ngày") {
			t.Fatalf("%s: want one question, got %d: %q", who, out.count(who), out.first(who))
		}
	}
	early := morningTrial()
	early.From = "2026-11-21"
	r := reminderFor(newDayServer(t, people(`{"personCode":"HS0011"}`), `{}`), out, l, "07:31")
	r.MorningPlan = early
	r.Sweep(context.Background())
	if out.count("HS0011") != 0 {
		t.Errorf("asked for a plan before the rule began")
	}
}

func (s *sent) last(person string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.msgs[person]; len(m) > 0 {
		return m[len(m)-1]
	}
	return ""
}
