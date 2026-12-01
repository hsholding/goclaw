package carescore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

var zone = time.FixedZone("ICT", 7*3600)

const (
	vy    = "u-vy"
	phong = "u-phong"
	mai   = "u-mai"
)

// at is a moment on 26/11/2026, Vietnam time.
func at(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, zone) }

func customer(id, stage, assignee string, entered time.Time) antcrm.CRMCustomer {
	c := antcrm.CRMCustomer{ID: id, FullName: "Khách " + id, InCRM: true, CRMEnteredAt: &entered,
		Assignee: &antcrm.Person{UserID: assignee}}
	if stage != "" {
		c.CRMStatus = &antcrm.Stage{ID: "s-" + stage, Name: stage}
	}
	return c
}

func note(by string, t time.Time, text string) antcrm.TimelineEntry {
	return antcrm.TimelineEntry{OccurredAt: t, Type: "ghi-chu", ActorType: "bot",
		OnBehalfOf: &antcrm.TimelineActor{UserID: by}, Summary: "ghi chú (qua bot)", Detail: &text}
}

func stageChange(by string, t time.Time, summary string) antcrm.TimelineEntry {
	return antcrm.TimelineEntry{OccurredAt: t, Type: "su-kien", ActorType: "user",
		Actor: &antcrm.TimelineActor{UserID: by}, Summary: summary}
}

func handover(t time.Time, to string) antcrm.TimelineEntry {
	return antcrm.TimelineEntry{OccurredAt: t, Type: "su-kien", ActorType: "bot",
		OnBehalfOf: &antcrm.TimelineActor{UserID: mai}, Summary: "chuyển người phụ trách sang " + to}
}

// newest first, as the CRM returns it
func tl(es ...antcrm.TimelineEntry) []antcrm.TimelineEntry {
	for i := 0; i < len(es); i++ {
		for j := i + 1; j < len(es); j++ {
			if es[j].OccurredAt.After(es[i].OccurredAt) {
				es[i], es[j] = es[j], es[i]
			}
		}
	}
	return es
}

const longNote = "Đã gọi, khách quan tâm căn 2PN, hẹn gửi bảng giá chiều nay."

func scoreOne(t *testing.T, d Data, end time.Time, sale string) Result {
	t.Helper()
	start := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, zone)
	for _, r := range Score(d, []Sale{{UserID: vy, Name: "Vỹ"}, {UserID: phong, Name: "Phong"}}, start, end, zone, nil) {
		if r.UserID == sale {
			return r
		}
	}
	t.Fatalf("no result for %s", sale)
	return Result{}
}

func TestRuleFor(t *testing.T) {
	cases := map[string]rule{
		"Nóng":                {days: 1},
		"Ấm":                  {days: 2},
		"Tiếp cận":            {days: 2},
		"Mới":                 {days: 2, unsorted: true},
		"Chưa":                {days: 1, unreachable: true},
		"Không liên lạc được": {days: 1, unreachable: true},
		"Lạnh":                {days: 7},
		"Mất":                 {terminal: true},
		"Chốt":                {terminal: true},
		"Bước lạ":             {days: 2},
	}
	for stage, want := range cases {
		if got := ruleFor(stage); got != want {
			t.Errorf("ruleFor(%q) = %+v, want %+v", stage, got, want)
		}
	}
}

// ② — every customer at the rhythm of its stage.
func TestRhythm(t *testing.T) {
	end := at(26, 20, 0)
	week := at(19, 9, 0)
	futureAppt := at(28, 10, 0)
	appt := customer("appt", "Ấm", vy, week)
	appt.NextAppointment = &futureAppt
	d := Data{
		Customers: []antcrm.CRMCustomer{
			customer("hot-today", "Nóng", vy, week),
			customer("hot-yday", "Nóng", vy, week),
			customer("warm-yday", "Ấm", vy, week),
			customer("warm-2d", "Ấm", vy, week),
			customer("cold-6d", "Lạnh", vy, week),
			customer("lost", "Mất", vy, week),
			appt,
			customer("fresh", "Tiếp cận", vy, at(26, 15, 0)),
			customer("other", "Nóng", phong, week),
		},
		Timelines: map[string][]antcrm.TimelineEntry{
			"hot-today": tl(note(vy, at(26, 9, 0), longNote)),
			"hot-yday":  tl(note(vy, at(25, 18, 0), longNote)),
			"warm-yday": tl(note(vy, at(25, 9, 0), longNote)),
			"warm-2d":   tl(note(vy, at(24, 9, 0), longNote)),
			"cold-6d":   tl(note(vy, at(20, 9, 0), longNote)),
			"appt":      tl(note(vy, at(22, 9, 0), longNote)),
			// handed over this afternoon, not yet touched: inside its window
			"fresh": tl(handover(at(26, 15, 0), "Vỹ")),
			// a colleague's touch does not count for the holder
			"other": tl(note(vy, at(26, 9, 0), longNote)),
		},
	}
	r := scoreOne(t, d, end, vy)
	// counted: 8 (lost is terminal; other is Phong's)
	if r.Rhythm.N != 7 {
		t.Fatalf("rhythm counted %d customers, want 7 (Mất and a colleague's customer left out): %+v", r.Rhythm.N, r)
	}
	var overdue []string
	for _, c := range r.Overdue {
		overdue = append(overdue, c.ID)
	}
	want := "hot-yday,warm-2d"
	if strings.Join(overdue, ",") != want && strings.Join(overdue, ",") != "warm-2d,hot-yday" {
		t.Errorf("overdue = %v, want %s", overdue, want)
	}
	if r.Rhythm.OK != 5 {
		t.Errorf("on track = %d, want 5", r.Rhythm.OK)
	}
	p := scoreOne(t, d, end, phong)
	if len(p.Overdue) != 1 || p.Overdue[0].ID != "other" || p.Overdue[0].LastTouch != nil {
		t.Errorf("Phong's customer touched only by Vỹ must be overdue for Phong: %+v", p.Overdue)
	}
}

// "Không liên lạc được": daily until three tries in a week, then weekly.
func TestUnreachableRhythm(t *testing.T) {
	end := at(26, 20, 0)
	week := at(18, 9, 0)
	d := Data{
		Customers: []antcrm.CRMCustomer{
			customer("tried-3", "Không liên lạc được", vy, week),
			customer("tried-1", "Không liên lạc được", vy, week),
		},
		Timelines: map[string][]antcrm.TimelineEntry{
			"tried-3": tl(note(vy, at(21, 9, 0), longNote), note(vy, at(22, 9, 0), longNote+" 2"), note(vy, at(23, 9, 0), longNote+" 3")),
			"tried-1": tl(note(vy, at(24, 9, 0), longNote)),
		},
	}
	r := scoreOne(t, d, end, vy)
	if len(r.Overdue) != 1 || r.Overdue[0].ID != "tried-1" {
		t.Errorf("overdue = %+v, want only tried-1 (three tries earn a weekly rhythm)", r.Overdue)
	}
}

// ④ — nobody left in "Mới" over a day.
func TestStuckInNew(t *testing.T) {
	end := at(26, 20, 0)
	d := Data{
		Customers: []antcrm.CRMCustomer{
			customer("old-new", "Mới", vy, at(24, 10, 0)),
			customer("young-new", "Mới", vy, at(26, 10, 0)),
			customer("moved-on", "Tiếp cận", vy, at(24, 10, 0)),
		},
		Timelines: map[string][]antcrm.TimelineEntry{
			"old-new":   tl(note(vy, at(26, 9, 0), longNote)),
			"young-new": tl(),
			"moved-on":  tl(stageChange(vy, at(26, 9, 0), "đổi trạng thái: Mới → Tiếp cận")),
		},
	}
	r := scoreOne(t, d, end, vy)
	if len(r.Stuck) != 1 || r.Stuck[0].ID != "old-new" {
		t.Errorf("stuck = %+v, want only old-new", r.Stuck)
	}
	if r.Stages.N != 3 || r.Stages.OK != 2 {
		t.Errorf("stages = %+v, want 2 of 3", r.Stages)
	}
}

// ① — acting on a new number, in working time.
func TestSpeed(t *testing.T) {
	hours := func(t time.Time, d time.Duration) time.Time {
		// 07:30–23:30
		l := t.In(zone)
		open := time.Date(l.Year(), l.Month(), l.Day(), 7, 30, 0, 0, zone)
		shut := time.Date(l.Year(), l.Month(), l.Day(), 23, 30, 0, 0, zone)
		if l.Before(open) {
			l = open
		}
		if !l.Before(shut) {
			l = open.AddDate(0, 0, 1)
		}
		return l.Add(d)
	}
	week := at(20, 9, 0)
	d := Data{
		Customers: []antcrm.CRMCustomer{
			customer("fast", "Tiếp cận", vy, week), customer("ok", "Tiếp cận", vy, week),
			customer("late", "Tiếp cận", vy, week), customer("never", "Mới", vy, week),
			customer("waiting", "Mới", vy, week), customer("night", "Mới", vy, week),
			customer("moved", "Mới", phong, week), customer("taken", "Mới", phong, week),
		},
		Timelines: map[string][]antcrm.TimelineEntry{
			"fast":    tl(note(vy, at(26, 9, 5), longNote)),
			"ok":      tl(note(vy, at(26, 10, 25), longNote)),
			"late":    tl(note(vy, at(26, 13, 0), longNote)),
			"never":   tl(),
			"waiting": tl(),
			"night":   tl(),
			// a leader gave it to Phong at 09:35, before it fell due at 10:10
			"moved": tl(handover(at(26, 9, 30), "Vỹ"), handover(at(26, 9, 35), "Phong")),
			// Vỹ let it sit; the leader took it back at 15:00, after it fell due
			"taken": tl(handover(at(26, 14, 0), "Vỹ"), handover(at(26, 15, 0), "Phong")),
		},
		Handouts: []Handout{
			{CustomerID: "fast", SaleUserID: vy, At: at(26, 9, 0)},      // 5 min → 100
			{CustomerID: "ok", SaleUserID: vy, At: at(26, 10, 0)},       // 25 min → 60
			{CustomerID: "late", SaleUserID: vy, At: at(26, 11, 0)},     // 2 h → 30
			{CustomerID: "never", SaleUserID: vy, At: at(26, 12, 0)},    // nothing → 0
			{CustomerID: "waiting", SaleUserID: vy, At: at(26, 19, 50)}, // still inside 40 min at 20:00 → not yet
			{CustomerID: "night", SaleUserID: vy, At: at(25, 23, 50)},   // clock starts 26/11 07:30 → counts today, nothing → 0
			{CustomerID: "moved", SaleUserID: vy, At: at(26, 9, 30)},    // moved on before it was due → not Vỹ's
			{CustomerID: "taken", SaleUserID: vy, At: at(26, 14, 0)},    // taken back after it was due → 0 for Vỹ
		},
	}
	start := at(26, 0, 0)
	var r Result
	for _, x := range Score(d, []Sale{{UserID: vy}}, start, at(26, 20, 0), zone, hours) {
		r = x
	}
	if r.Speed.N != 6 {
		t.Fatalf("speed counted %d numbers, want 6: %+v", r.Speed.N, r.Speed)
	}
	if want := (100.0 + 60 + 30 + 0 + 0 + 0) / 6; r.Speed.Score != want {
		t.Errorf("speed = %v, want %v", r.Speed.Score, want)
	}
}

// ③ — notes that say something, on any customer the person wrote on.
func TestNotes(t *testing.T) {
	end := at(26, 20, 0)
	week := at(20, 9, 0)
	d := Data{
		Customers: []antcrm.CRMCustomer{customer("a", "Ấm", vy, week), customer("b", "Ấm", phong, week)},
		Timelines: map[string][]antcrm.TimelineEntry{
			"a": tl(
				note(vy, at(26, 9, 0), "đã gọi"),             // too short
				note(vy, at(26, 10, 0), longNote),            // good
				note(vy, at(26, 11, 0), longNote),            // copy of the one before
				note(vy, at(25, 10, 0), longNote+" hôm qua"), // yesterday: not today's
			),
			// Vỹ helps on Phong's customer ("cùng chăm"): his note counts for him
			"b": tl(note(vy, at(26, 15, 0), "Hỗ trợ anh Phong gọi lại, khách hẹn xem nhà mẫu thứ Bảy.")),
		},
	}
	r := scoreOne(t, d, end, vy)
	if r.Notes.N != 4 || r.Notes.OK != 2 {
		t.Errorf("notes = %+v, want 2 good of 4", r.Notes)
	}
}

// ⑤ — progress on numbers given by turn, against the team; and the mix.
func TestProgressAndFinish(t *testing.T) {
	end := at(26, 20, 0)
	week := at(20, 9, 0)
	var d Data
	d.Timelines = map[string][]antcrm.TimelineEntry{}
	add := func(id, stage, sale string, rotated bool) {
		d.Customers = append(d.Customers, customer(id, stage, sale, week))
		d.Timelines[id] = tl(note(sale, at(26, 9, 0), longNote))
		d.Handouts = append(d.Handouts, Handout{CustomerID: id, SaleUserID: sale, At: at(24, 9, 0), Rotated: rotated})
	}
	// Vỹ: 4 of 5 to Ấm/Nóng. Phong: 1 of 5. Team: 5 of 10.
	for i, st := range []string{"Ấm", "Nóng", "Ấm", "Ấm", "Lạnh"} {
		add("v"+string(rune('0'+i)), st, vy, true)
	}
	for i, st := range []string{"Ấm", "Lạnh", "Lạnh", "Tiếp cận", "Lạnh"} {
		add("p"+string(rune('0'+i)), st, phong, true)
	}
	add("named", "Lạnh", vy, false) // a leader named Vỹ: not part of the fair draw
	v, p := scoreOne(t, d, end, vy), scoreOne(t, d, end, phong)
	if v.Progress.N != 5 || v.Progress.Score != 80 {
		t.Errorf("Vỹ progress = %+v, want 80 on 5 (0.8 against a team 0.5)", v.Progress)
	}
	if p.Progress.Score != 20 {
		t.Errorf("Phong progress = %+v, want 20", p.Progress)
	}
	// Discipline is all on-time and good notes here (100); score mixes 25% progress.
	if v.Discipline != 100 || v.Score != 95 {
		t.Errorf("Vỹ discipline/score = %v/%v, want 100/95", v.Discipline, v.Score)
	}
	if !v.Scored {
		t.Error("Vỹ should be scored")
	}
}

// Fewer than five customers held and new numbers: not enough to score, but
// the overdue customers are still listed.
func TestTooLittleDataIsNotScored(t *testing.T) {
	end := at(26, 20, 0)
	d := Data{
		Customers: []antcrm.CRMCustomer{customer("a", "Nóng", vy, at(20, 9, 0)), customer("b", "Ấm", vy, at(20, 9, 0))},
		Timelines: map[string][]antcrm.TimelineEntry{"a": nil, "b": nil},
	}
	r := scoreOne(t, d, end, vy)
	if r.Scored || len(r.Overdue) != 2 {
		t.Errorf("two customers: want unscored with both listed, got scored=%v overdue=%d", r.Scored, len(r.Overdue))
	}
}

func TestOffDayIsNotScored(t *testing.T) {
	end := at(26, 20, 0)
	d := Data{Customers: []antcrm.CRMCustomer{customer("a", "Nóng", vy, at(20, 9, 0))}, Timelines: map[string][]antcrm.TimelineEntry{"a": nil}}
	rs := Score(d, []Sale{{UserID: vy, PausedOn: "2026-11-26"}}, at(26, 0, 0), end, zone, nil)
	if !rs[0].Off || rs[0].Scored || len(rs[0].Overdue) != 0 {
		t.Errorf("a day off must not be scored: %+v", rs[0])
	}
}

// --- the scorer: reading, history, schedule ---

type fakeCRM struct {
	customers []antcrm.CRMCustomer
	timelines map[string][]antcrm.TimelineEntry
	reads     int
}

func (f *fakeCRM) ListCustomers(_ context.Context, _ string, q antcrm.CustomerQuery) (*antcrm.CustomerPage, error) {
	return &antcrm.CustomerPage{Items: f.customers}, nil
}

func (f *fakeCRM) Timeline(_ context.Context, _, id string, _ int) ([]antcrm.TimelineEntry, error) {
	f.reads++
	return f.timelines[id], nil
}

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

func newTestScorer(now *time.Time) (*Scorer, *fakeCRM, *memKV) {
	crm := &fakeCRM{
		customers: []antcrm.CRMCustomer{customer("a", "Nóng", vy, at(18, 9, 0)), customer("b", "Ấm", vy, at(18, 9, 0))},
		timelines: map[string][]antcrm.TimelineEntry{
			"a": tl(note(vy, at(26, 9, 0), longNote)),
			"b": tl(note(vy, at(22, 9, 0), longNote)),
		},
	}
	kv := &memKV{m: map[string]string{}}
	s := New(crm, kv, "HS0001", zone)
	s.Gap = 0
	s.now = func() time.Time { return *now }
	s.Sales = func(context.Context) ([]Sale, error) {
		return []Sale{{UserID: vy, Name: "Đặng Văn Vỹ", Code: "HS0017"}}, nil
	}
	return s, crm, kv
}

func TestSweepBackfillsThenScoresOnSchedule(t *testing.T) {
	now := at(26, 7, 0)
	s, crm, kv := newTestScorer(&now)
	ctx := context.Background()

	s.Sweep(ctx) // first run: the last seven days
	h, _ := s.History(ctx)
	if len(h) != 7 || h[0].Date != "2026-11-19" || h[6].Date != "2026-11-25" || !h[6].Final || !h[6].Backfilled {
		t.Fatalf("backfill = %d days %+v", len(h), h)
	}
	if crm.reads != 2 {
		t.Errorf("backfill read %d timelines, want 2 (one read for all seven days)", crm.reads)
	}

	s.Sweep(ctx) // 07:00: nothing due
	if crm.reads != 2 {
		t.Errorf("a sweep with nothing due read the CRM")
	}

	now = at(26, 10, 0)
	s.Sweep(ctx) // working hours, nothing kept for today: a refresh
	if crm.reads != 4 {
		t.Fatalf("refresh pass: %d reads, want 4", crm.reads)
	}
	now = at(26, 11, 30)
	s.Sweep(ctx) // kept one is 90 minutes old: nothing
	if crm.reads != 4 {
		t.Errorf("refreshed again within two hours")
	}
	now = at(26, 12, 1)
	s.Sweep(ctx)
	if crm.reads != 6 {
		t.Errorf("no refresh after two hours: %d reads", crm.reads)
	}

	now = at(26, 19, 46)
	s.Sweep(ctx) // the evening pass
	h, _ = s.History(ctx)
	if last := h[len(h)-1]; last.Date != "2026-11-26" || last.Final {
		t.Fatalf("evening pass = %+v", last)
	}
	reads := crm.reads
	now = at(26, 19, 50)
	s.Sweep(ctx)
	if crm.reads != reads {
		t.Error("the evening pass ran twice")
	}

	now = at(26, 23, 51)
	s.Sweep(ctx) // the final pass
	h, _ = s.History(ctx)
	if last := h[len(h)-1]; !last.Final {
		t.Fatalf("final pass not marked final: %+v", last)
	}
	// The kept history drops the customer lists; the latest keeps them.
	if strings.Contains(kv.m[historyKey], "overdue") {
		t.Error("history should not keep customer lists")
	}
	var latest Day
	if err := json.Unmarshal([]byte(kv.m[latestKey]), &latest); err != nil || latest.Date != "2026-11-26" {
		t.Fatalf("latest = %v %+v", err, latest)
	}
	if r, _ := latest.Result(vy); len(r.Overdue) != 1 || r.Overdue[0].ID != "b" {
		t.Errorf("latest overdue = %+v, want b (Ấm, last touched 22/11)", r.Overdue)
	}
}

func TestEveningSectionAndWeekly(t *testing.T) {
	now := at(30, 8, 40) // a Monday
	s, _, _ := newTestScorer(&now)
	ctx := context.Background()
	s.Sweep(ctx) // backfill 23–29/11

	sec, err := s.EveningSection(ctx, []string{vy})
	if err != nil || !strings.Contains(sec, "Đặng Văn Vỹ") || !strings.Contains(sec, "hôm qua") {
		t.Fatalf("section = %q, %v", sec, err)
	}
	if !strings.Contains(sec, "2 khách quá hạn") { // a (Nóng, last 26/11) and b (Ấm, last 22/11)
		t.Errorf("section should count the overdue customer: %q", sec)
	}

	var sent []string
	s.SendPerson = func(_ context.Context, code, text string) error { sent = append(sent, code+"|"+text); return nil }
	s.ReportTo = []string{"HS0001", "HS0006"}
	claimed := map[string]bool{}
	s.Claim = func(_ context.Context, key, _ string) (bool, error) {
		if claimed[key] {
			return false, nil
		}
		claimed[key] = true
		return true, nil
	}
	s.Sweep(ctx)
	s.Sweep(ctx) // claimed: not sent twice
	if len(sent) != 2 {
		t.Fatalf("weekly table sent %d times, want 2 (once to each)", len(sent))
	}
	if !strings.Contains(sent[0], "Bảng điểm chăm khách tuần") || !strings.Contains(sent[0], "23/11 – 29/11") {
		t.Errorf("weekly table = %q", sent[0])
	}
}

func TestSaveNeverReplacesAFinalDayWithAPartialOne(t *testing.T) {
	now := at(26, 10, 0)
	s, _, _ := newTestScorer(&now)
	ctx := context.Background()
	final := Day{Date: "2026-11-25", At: at(25, 23, 50), Final: true, Results: []Result{{UserID: vy, Score: 70, Scored: true}}}
	partial := Day{Date: "2026-11-25", At: at(26, 9, 0), Results: []Result{{UserID: vy, Score: 10, Scored: true}}}
	if err := s.save(ctx, []Day{final}); err != nil {
		t.Fatal(err)
	}
	if err := s.save(ctx, []Day{partial}); err != nil {
		t.Fatal(err)
	}
	h, _ := s.History(ctx)
	if len(h) != 1 || h[0].Results[0].Score != 70 {
		t.Errorf("history = %+v, want the final 70 kept", h)
	}
}

// A number given late in the evening falls due the next morning and counts
// that day — not on neither (review 26/11).
func TestLateNumberCountsOnTheDayItFallsDue(t *testing.T) {
	hours := func(t time.Time, d time.Duration) time.Time {
		l := t.In(zone)
		shut := time.Date(l.Year(), l.Month(), l.Day(), 23, 30, 0, 0, zone)
		if left := shut.Sub(l); left >= d {
			return l.Add(d)
		} else {
			return time.Date(l.Year(), l.Month(), l.Day()+1, 7, 30, 0, 0, zone).Add(d - left)
		}
	}
	d := Data{
		Customers: []antcrm.CRMCustomer{customer("late", "Mới", vy, at(25, 23, 5))},
		Timelines: map[string][]antcrm.TimelineEntry{"late": tl(note(vy, at(26, 7, 40), longNote))},
		Handouts:  []Handout{{CustomerID: "late", SaleUserID: vy, At: at(25, 23, 5)}},
	}
	day25 := Score(d, []Sale{{UserID: vy}}, at(25, 0, 0), at(26, 0, 0), zone, hours)[0]
	day26 := Score(d, []Sale{{UserID: vy}}, at(26, 0, 0), at(26, 20, 0), zone, hours)[0]
	if day25.Speed.N != 0 || day26.Speed.N != 1 || day26.Speed.Score != 60 {
		t.Errorf("23:05 number touched 07:40 next day (due 07:35): want 60 on 26/11 only; 25/11=%+v 26/11=%+v", day25.Speed, day26.Speed)
	}
}

// The note the bot files as the leader when handing a number over is nobody's
// care for the customer.
func TestHandoutNoteIsNotCare(t *testing.T) {
	text := "Số marketing nóng: Điệp Thị Mai giao cho Đặng Văn Vỹ lúc 09:26 26/11/2026."
	e := note(mai, at(26, 9, 26), text)
	if isTouch(e) {
		t.Error("the hand-out note is not a touch")
	}
	d := Data{
		Customers: []antcrm.CRMCustomer{customer("a", "Ấm", mai, at(20, 9, 0))},
		Timelines: map[string][]antcrm.TimelineEntry{"a": tl(e)},
	}
	r := Score(d, []Sale{{UserID: mai}}, at(26, 0, 0), at(26, 20, 0), zone, nil)[0]
	if r.Notes.N != 0 {
		t.Errorf("the hand-out note is not the leader's note: %+v", r.Notes)
	}
}

type flakyCRM struct {
	fakeCRM
	fail map[string]bool
}

func (f *flakyCRM) Timeline(ctx context.Context, acting, id string, n int) ([]antcrm.TimelineEntry, error) {
	if f.fail[id] {
		return nil, errors.New("boom")
	}
	return f.fakeCRM.Timeline(ctx, acting, id, n)
}

// Customers whose timeline could not be read are left out — all of them,
// even two in a row (review 26/11).
func TestUnreadTimelinesAreLeftOut(t *testing.T) {
	crm := &flakyCRM{fakeCRM: fakeCRM{timelines: map[string][]antcrm.TimelineEntry{}}, fail: map[string]bool{"c3": true, "c4": true}}
	for i := range 25 {
		crm.customers = append(crm.customers, customer(fmt.Sprintf("c%d", i), "Ấm", vy, at(20, 9, 0)))
	}
	now := at(26, 10, 0)
	s := New(crm, &memKV{m: map[string]string{}}, "HS0001", zone)
	s.Gap = 0
	s.now = func() time.Time { return now }
	s.Sales = func(context.Context) ([]Sale, error) { return []Sale{{UserID: vy}}, nil }
	d, _, err := s.fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range d.Customers {
		if c.ID == "c3" || c.ID == "c4" {
			t.Errorf("%s kept without a timeline", c.ID)
		}
	}
	if len(d.Customers) != 23 {
		t.Errorf("kept %d customers, want 23", len(d.Customers))
	}
}

// Asking again within five minutes, or while a pass runs, reads the CRM once.
func TestTodayReadsOnceForRepeatedQuestions(t *testing.T) {
	now := at(26, 10, 0)
	s, crm, _ := newTestScorer(&now)
	ctx := context.Background()
	if _, err := s.Today(ctx, 0); err != nil {
		t.Fatal(err)
	}
	now = at(26, 10, 3)
	if _, err := s.Today(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if crm.reads != 2 {
		t.Errorf("two questions three minutes apart read %d timelines, want 2 (one pass)", crm.reads)
	}
}
