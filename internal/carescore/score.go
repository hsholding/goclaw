// Package carescore scores how well each salesperson looks after the
// customers they hold in Ant CRM: how fast they act on a new number, whether
// every customer gets attention at the rhythm its stage calls for, whether
// their notes say something, whether customers are left sitting in "Mới",
// and — weighted lightly — whether customers move forward.
//
// The owner chose this on 2026-11-26 (plan B): 75% discipline, 25% progress.
// It runs as a trial first: scores are reported, nothing is decided by them.
//
// Only what is recorded counts. A call nobody wrote down did not happen, as
// far as the score can tell — the same rule the managers already apply. The
// score is worked out here, in code, never by the model: every point can be
// traced back to a customer, and the same data always gives the same score.
package carescore

import (
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
)

// Weights of the discipline part (plan A), out of 100.
const (
	weightSpeed  = 30
	weightRhythm = 40
	weightNotes  = 15
	weightStages = 15
	// progressShare is the part of the final score that is progress (plan B).
	progressShare = 0.25
	// minProgressSample is the fewest numbers handed out by turn, over the
	// week, that a progress score may rest on. Fewer, and luck decides it.
	minProgressSample = 5
	// minNoteRunes is the shortest note that can say what happened and what
	// comes next. "đã gọi", "ok", "khách bận" are shorter.
	minNoteRunes = 30
	// stuckAfter is how long a customer may sit unclassified ("Mới").
	stuckAfter = 24 * time.Hour
	// minItems is the fewest customers held plus new numbers a day's score
	// may rest on. With fewer, one customer swings it from 0 to 100; the
	// owner chose "not enough data" instead (26/11). Overdue customers are
	// still listed.
	minItems = 5
)

// Sale is one salesperson being scored.
type Sale struct {
	UserID string `json:"user_id"` // Ant CRM user id
	Name   string `json:"name"`
	Code   string `json:"code,omitempty"` // HS code; empty when not linked to the bot
	// Paused and PausedOn mirror the rotation: a day off is not scored.
	Paused   bool   `json:"paused,omitempty"`
	PausedOn string `json:"paused_on,omitempty"`
}

// Off reports whether the salesperson sits out on the given day.
func (s Sale) Off(date string) bool { return s.Paused || (s.PausedOn != "" && s.PausedOn == date) }

// Handout is one number the bot gave a salesperson.
type Handout struct {
	CustomerID string
	SaleUserID string
	At         time.Time // when the follow-up clock started
	Rotated    bool      // went by turn, not named by a leader
}

// Data is what one scoring pass reads from the CRM and the hand-out store.
type Data struct {
	Customers []antcrm.CRMCustomer              // live customers of the scored sales
	Timelines map[string][]antcrm.TimelineEntry // by customer id, newest first
	Handouts  []Handout
}

// Metric is one part of a score. N == 0 means there was nothing to score.
type Metric struct {
	Score float64 `json:"score"`
	N     int     `json:"n"`
	OK    int     `json:"ok"`
}

// Has reports whether the metric could be scored.
func (m Metric) Has() bool { return m.N > 0 }

// Customer names one customer in a list (overdue, stuck).
type Customer struct {
	ID        string     `json:"id"`
	No        int        `json:"no,omitempty"`
	Name      string     `json:"name"`
	Stage     string     `json:"stage,omitempty"`
	LastTouch *time.Time `json:"last_touch,omitempty"`
	DueDays   int        `json:"due_days,omitempty"`
	Link      string     `json:"link,omitempty"`
}

// Result is one salesperson's score for one day.
type Result struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Code   string `json:"code,omitempty"`
	Off    bool   `json:"off,omitempty"`

	Speed    Metric `json:"speed"`    // ① acting on a new number
	Rhythm   Metric `json:"rhythm"`   // ② every customer looked after on time
	Notes    Metric `json:"notes"`    // ③ notes that say something
	Stages   Metric `json:"stages"`   // ④ nobody left sitting in "Mới"
	Progress Metric `json:"progress"` // ⑤ customers moving forward, against the team

	Discipline float64 `json:"discipline"`
	Score      float64 `json:"score"`
	Scored     bool    `json:"scored"`

	Customers int        `json:"customers"` // live customers held
	Overdue   []Customer `json:"overdue,omitempty"`
	Stuck     []Customer `json:"stuck,omitempty"`
}

// --- the rhythm each stage calls for ---

// rule is how often a customer at a stage must be looked after.
type rule struct {
	days        int  // look after it at least once in this many calendar days
	terminal    bool // no care expected ("Mất")
	unreachable bool // "Không liên lạc được": daily until three tries in a week, then weekly
	unsorted    bool // "Mới" / "Chưa": must be moved on within a day
}

// ruleFor is the owner's table of 26/11. An unknown stage is treated like
// "Ấm": every two days.
//
// The CRM's stages on 26/11: Mới, Tiếp cận, Lạnh, Ấm, Nóng, Chốt, Mất, Chưa.
// "Chưa" is where the customers once filed as "Không liên lạc được" now sit
// (20 moved there, none left in the old stage), so it follows that rule.
// "Chốt" is a closed sale: like "Mất", no rhythm is expected.
func ruleFor(stage string) rule {
	switch fold(stage) {
	case "nong":
		return rule{days: 1}
	case "am", "tiep can":
		return rule{days: 2}
	case "moi", "":
		return rule{days: 2, unsorted: true}
	case "khong lien lac duoc", "chua":
		return rule{days: 1, unreachable: true}
	case "lanh":
		return rule{days: 7}
	case "mat", "chot":
		return rule{terminal: true}
	}
	return rule{days: 2}
}

// Terminal reports whether a stage expects no more care: a closed sale or a
// lost customer.
func Terminal(stage string) bool { return ruleFor(stage).terminal }

// IsTouch reports whether a timeline entry is somebody looking after the
// customer (a note, an appointment, a stage change), by anybody.
func IsTouch(e antcrm.TimelineEntry) bool { return isTouch(e) }

// advanced reports whether a stage counts as progress for a new number.
func advanced(stage string) bool {
	switch fold(stage) {
	case "am", "nong":
		return true
	}
	return false
}

// fold lowercases and drops Vietnamese marks: "Không liên lạc được" →
// "khong lien lac duoc".
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r == 'đ':
			r = 'd'
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// --- reading a timeline ---

// isTouch reports whether an entry is somebody looking after the customer:
// a note, an appointment, or a stage change. Hand-overs, profile syncs and
// the CRM's own events are not.
func isTouch(e antcrm.TimelineEntry) bool {
	if leads.IsHandoutNote(e) {
		return false // the bot recording a hand-over, as the leader
	}
	switch e.Type {
	case "ghi-chu", "lich-hen":
		return true
	}
	s := strings.ToLower(e.Summary)
	return strings.Contains(s, "trạng thái") || strings.Contains(s, "lịch hẹn") || strings.Contains(s, "ghi chú")
}

// isHandover reports whether an entry gives the customer to somebody.
func isHandover(e antcrm.TimelineEntry) bool {
	return strings.Contains(strings.ToLower(e.Summary), "người phụ trách")
}

// assignedAt is when the customer last changed hands: the newest hand-over
// in the timeline, else when it entered the CRM. A day that ended before it
// was somebody else's to score.
func assignedAt(c antcrm.CRMCustomer, tl []antcrm.TimelineEntry) time.Time {
	for _, e := range tl { // newest first
		if isHandover(e) {
			return e.OccurredAt
		}
	}
	if c.CRMEnteredAt != nil {
		return *c.CRMEnteredAt
	}
	return time.Time{}
}

// touchesBy lists, newest first, the touches by one person before end.
func touchesBy(tl []antcrm.TimelineEntry, userID string, end time.Time) []time.Time {
	var out []time.Time
	for _, e := range tl {
		if e.OccurredAt.Before(end) && isTouch(e) && e.By(userID) {
			out = append(out, e.OccurredAt)
		}
	}
	return out
}

// firstTouchAfter is the person's first touch after t and before end.
func firstTouchAfter(tl []antcrm.TimelineEntry, userID string, t, end time.Time) (time.Time, bool) {
	var first time.Time
	for _, e := range tl {
		if e.OccurredAt.After(t) && e.OccurredAt.Before(end) && isTouch(e) && e.By(userID) {
			if first.IsZero() || e.OccurredAt.Before(first) {
				first = e.OccurredAt
			}
		}
	}
	return first, !first.IsZero()
}

// goodNote reports whether a note says something and is not a copy of the
// note before it on the same customer.
func goodNote(text, previous string) bool {
	t := strings.TrimSpace(text)
	if len([]rune(t)) < minNoteRunes {
		return false
	}
	return previous == "" || fold(t) != fold(previous)
}

// --- scoring ---

// Clock is what scoring needs to know about working hours: the moment a
// stretch of working time after t ends. Nil means the clock always runs.
type Clock func(t time.Time, d time.Duration) time.Time

// Score works out every salesperson's score for the day that ends at end
// (exclusive) and began at start. For today, end is now.
func Score(d Data, sales []Sale, start, end time.Time, zone *time.Location, clock Clock) []Result {
	if clock == nil {
		clock = func(t time.Time, d time.Duration) time.Time { return t.Add(d) }
	}
	date := start.In(zone).Format("2006-01-02")
	byAssignee := map[string][]antcrm.CRMCustomer{}
	for _, c := range d.Customers {
		if c.Assignee != nil && c.Assignee.UserID != "" {
			byAssignee[c.Assignee.UserID] = append(byAssignee[c.Assignee.UserID], c)
		}
	}
	held := map[string]string{} // customer id → current assignee
	for _, c := range d.Customers {
		if c.Assignee != nil {
			held[c.ID] = c.Assignee.UserID
		}
	}

	out := make([]Result, 0, len(sales))
	for _, s := range sales {
		r := Result{UserID: s.UserID, Name: s.Name, Code: s.Code, Off: s.Off(date)}
		r.Customers = len(byAssignee[s.UserID])
		if !r.Off {
			scoreRhythm(&r, byAssignee[s.UserID], d.Timelines, start, end, zone)
			scoreSpeed(&r, d, held, start, end, clock)
			scoreNotes(&r, d.Timelines, start, end)
		}
		out = append(out, r)
	}
	scoreProgress(out, d, end)
	for i := range out {
		finish(&out[i])
	}
	return out
}

// scoreRhythm fills ② and ④ from the customers the person holds.
func scoreRhythm(r *Result, held []antcrm.CRMCustomer, tls map[string][]antcrm.TimelineEntry, start, end time.Time, zone *time.Location) {
	day := time.Date(start.In(zone).Year(), start.In(zone).Month(), start.In(zone).Day(), 0, 0, 0, 0, zone)
	for _, c := range held {
		stage := ""
		if c.CRMStatus != nil {
			stage = c.CRMStatus.Name
		}
		ru := ruleFor(stage)
		if ru.terminal {
			continue
		}
		tl := tls[c.ID]
		assigned := assignedAt(c, tl)
		if !assigned.IsZero() && !assigned.Before(end) {
			continue // not theirs yet on that day
		}
		touches := touchesBy(tl, r.UserID, end)
		days := ru.days
		if ru.unreachable {
			week := 0
			for _, t := range touches {
				if t.After(end.Add(-7 * 24 * time.Hour)) {
					week++
				}
			}
			if week >= 3 {
				days = 7
			}
		}
		windowStart := day.AddDate(0, 0, -(days - 1))
		baseline := assigned
		var last *time.Time
		if len(touches) > 0 {
			t := touches[0]
			last = &t
			if t.After(baseline) {
				baseline = t
			}
		}
		onTrack := !baseline.IsZero() && !baseline.Before(windowStart)
		if c.NextAppointment != nil && c.NextAppointment.After(end) {
			onTrack = true // waiting for a meeting that is booked
		}
		item := customerItem(c, stage, last, days)
		r.Rhythm.N++
		if onTrack {
			r.Rhythm.OK++
		} else {
			r.Overdue = append(r.Overdue, item)
		}

		r.Stages.N++
		if ru.unsorted && !assigned.IsZero() && end.Sub(assigned) > stuckAfter {
			r.Stuck = append(r.Stuck, item)
		} else {
			r.Stages.OK++
		}
	}
	r.Rhythm.Score = ratio(r.Rhythm)
	r.Stages.Score = ratio(r.Stages)
	// Longest-waiting first: that is the order to call them in.
	sort.SliceStable(r.Overdue, func(i, j int) bool { return before(r.Overdue[i].LastTouch, r.Overdue[j].LastTouch) })
	sort.SliceStable(r.Stuck, func(i, j int) bool { return before(r.Stuck[i].LastTouch, r.Stuck[j].LastTouch) })
}

func before(a, b *time.Time) bool {
	switch {
	case a == nil:
		return b != nil
	case b == nil:
		return false
	}
	return a.Before(*b)
}

func customerItem(c antcrm.CRMCustomer, stage string, last *time.Time, days int) Customer {
	it := Customer{ID: c.ID, Name: c.FullName, Stage: stage, LastTouch: last, DueDays: days, Link: c.ProfileURL}
	if c.CustomerNo != nil {
		it.No = *c.CustomerNo
	}
	if c.CRMName != nil && strings.TrimSpace(*c.CRMName) != "" {
		it.Name = *c.CRMName
	}
	return it
}

// scoreSpeed fills ①: how soon after the bot handed a number over the
// salesperson recorded something. Working time only: a number given at
// 23:20 is not late at 07:35.
func scoreSpeed(r *Result, d Data, held map[string]string, start, end time.Time, clock Clock) {
	var sum float64
	for _, h := range d.Handouts {
		in10, in40 := clock(h.At, 10*time.Minute), clock(h.At, 40*time.Minute)
		// A number belongs to the day its 40 minutes run out: one given at
		// 23:05 is due at 07:35 and counts on that day.
		if h.SaleUserID != r.UserID || in40.Before(start) || !in40.Before(start.AddDate(0, 0, 1)) {
			continue
		}
		tl, ok := d.Timelines[h.CustomerID]
		if !ok {
			continue // left the CRM
		}
		first, touched := firstTouchAfter(tl, r.UserID, h.At, end)
		if !touched && held[h.CustomerID] != r.UserID && movedAwayBefore(tl, h.At, in40) {
			continue // a leader moved it on before it was due: not theirs to act on
		}
		var pts float64
		switch {
		case touched && !first.After(in10):
			pts = 100
		case touched && !first.After(in40):
			pts = 60
		case touched:
			pts = 30
		case end.Before(in40):
			continue // still within the time it is given
		}
		r.Speed.N++
		if pts == 100 {
			r.Speed.OK++
		}
		sum += pts
	}
	if r.Speed.N > 0 {
		r.Speed.Score = sum / float64(r.Speed.N)
	}
}

// movedAwayBefore reports whether the customer changed hands after the
// number was given and before it fell due. The hand-over that gave it is
// stamped with the same moment, so a minute's grace keeps it out. A number
// taken back after it fell due still counts for the one who let it sit.
func movedAwayBefore(tl []antcrm.TimelineEntry, given, due time.Time) bool {
	for _, e := range tl {
		if isHandover(e) && e.OccurredAt.After(given.Add(time.Minute)) && e.OccurredAt.Before(due) {
			return true
		}
	}
	return false
}

// scoreNotes fills ③ from every note the person wrote that day, on any
// customer — including ones they only help with ("cùng chăm").
func scoreNotes(r *Result, tls map[string][]antcrm.TimelineEntry, start, end time.Time) {
	for _, tl := range tls {
		for i, e := range tl {
			if e.Type != "ghi-chu" || e.OccurredAt.Before(start) || !e.OccurredAt.Before(end) || !e.By(r.UserID) || leads.IsHandoutNote(e) {
				continue
			}
			previous := ""
			for _, older := range tl[i+1:] {
				if older.Type == "ghi-chu" {
					previous = older.DetailText()
					break
				}
			}
			r.Notes.N++
			if goodNote(e.DetailText(), previous) {
				r.Notes.OK++
			}
		}
	}
	r.Notes.Score = ratio(r.Notes)
}

// scoreProgress fills ⑤ for everybody at once: over the week up to end,
// the share of numbers handed out BY TURN that reached "Ấm"/"Nóng" or got an
// appointment from the salesperson, against the same share for the team.
// Numbers given by turn are a fair draw, so the comparison is fair; numbers a
// leader picked somebody for are left out. Team average scores 50.
func scoreProgress(rs []Result, d Data, end time.Time) {
	stageOf := map[string]string{}
	for _, c := range d.Customers {
		if c.CRMStatus != nil {
			stageOf[c.ID] = c.CRMStatus.Name
		}
	}
	from := end.Add(-7 * 24 * time.Hour)
	type tally struct{ n, ok int }
	per := map[string]*tally{}
	var team tally
	for _, h := range d.Handouts {
		if !h.Rotated || h.At.Before(from) || !h.At.Before(end) {
			continue
		}
		t := per[h.SaleUserID]
		if t == nil {
			t = &tally{}
			per[h.SaleUserID] = t
		}
		moved := advanced(stageOf[h.CustomerID])
		if !moved {
			for _, e := range d.Timelines[h.CustomerID] {
				if e.OccurredAt.After(h.At) && e.OccurredAt.Before(end) && e.By(h.SaleUserID) &&
					(e.Type == "lich-hen" || strings.Contains(strings.ToLower(e.Summary), "lịch hẹn")) {
					moved = true
					break
				}
			}
		}
		t.n++
		team.n++
		if moved {
			t.ok++
			team.ok++
		}
	}
	for i := range rs {
		t := per[rs[i].UserID]
		if rs[i].Off || t == nil || t.n < minProgressSample {
			continue
		}
		rs[i].Progress = Metric{N: t.n, OK: t.ok, Score: 50}
		if team.ok > 0 {
			teamRate := float64(team.ok) / float64(team.n)
			rate := float64(t.ok) / float64(t.n)
			rs[i].Progress.Score = math.Min(100, 50*rate/teamRate)
		}
	}
}

// finish combines the parts: discipline is the weighted mean of the parts
// that could be scored; the final score adds progress when there is enough
// of it.
func finish(r *Result) {
	type part struct {
		m Metric
		w float64
	}
	var sum, weight float64
	for _, p := range []part{{r.Speed, weightSpeed}, {r.Rhythm, weightRhythm}, {r.Notes, weightNotes}, {r.Stages, weightStages}} {
		if p.m.Has() {
			sum += p.m.Score * p.w
			weight += p.w
		}
	}
	if weight == 0 || r.Rhythm.N+r.Speed.N < minItems {
		return
	}
	r.Discipline = round1(sum / weight)
	r.Score = r.Discipline
	if r.Progress.Has() {
		r.Score = round1((1-progressShare)*r.Discipline + progressShare*r.Progress.Score)
	}
	r.Scored = true
}

func ratio(m Metric) float64 {
	if m.N == 0 {
		return 0
	}
	return round1(100 * float64(m.OK) / float64(m.N))
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }
