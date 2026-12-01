package carescore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// KV is the slice of the system config store the scorer keeps its history
// in. A missing key must come back as "" with no error.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// CRM is what a scoring pass reads.
type CRM interface {
	ListCustomers(ctx context.Context, acting string, q antcrm.CustomerQuery) (*antcrm.CustomerPage, error)
	Timeline(ctx context.Context, acting, customerID string, limit int) ([]antcrm.TimelineEntry, error)
}

const (
	historyKey = "carescore:history"
	latestKey  = "carescore:latest"
	// keepDays is how much history is kept: a month and a bit, for the
	// weekly comparison and a look back.
	keepDays = 35
	// maxCustomers bounds one pass. 112 customers on 26/11; a pass reads one
	// timeline per customer.
	maxCustomers = 1500
	// timelineDepth is how many recent entries are read per customer: enough
	// for a week of notes, stage changes and appointments.
	timelineDepth = 50
	// backfillDays is how many past days the first run scores, so the first
	// report already has a yesterday and a week.
	backfillDays = 7
)

// Day is one scored day.
type Day struct {
	Date string    `json:"date"` // YYYY-MM-DD, Vietnam time
	At   time.Time `json:"at"`   // when it was worked out
	// Final is set once the day is over. Before that it is the day so far.
	Final bool `json:"final,omitempty"`
	// Backfilled days were scored afterwards, with each customer's stage as
	// it is now rather than as it was then.
	Backfilled bool     `json:"backfilled,omitempty"`
	Results    []Result `json:"results"`
}

// Result returns one person's result for the day.
func (d *Day) Result(userID string) (Result, bool) {
	if d == nil {
		return Result{}, false
	}
	for _, r := range d.Results {
		if r.UserID == userID {
			return r, true
		}
	}
	return Result{}, false
}

// Scorer runs scoring passes, keeps their history, and sends the reports.
type Scorer struct {
	CRM   CRM
	KV    KV
	ActAs string // HS code the CRM is read as: somebody who sees every customer
	// Sales lists the people to score: the salespeople in the rotations.
	Sales    func(ctx context.Context) ([]Sale, error)
	Handouts func(ctx context.Context) ([]Handout, error)
	Clock    Clock
	Zone     *time.Location
	Gap      time.Duration // pause between two CRM reads

	SendPerson func(ctx context.Context, code, text string) error
	Claim      func(ctx context.Context, key, label string) (bool, error)
	Release    func(ctx context.Context, key string) error
	ReportTo   []string // HS codes that get the weekly table
	Locale     string

	EveningAt int // minutes after midnight: the day-so-far score for the 20:00 report
	FinalAt   int // the day's final score
	WeeklyAt  int // Monday: the weekly table
	// RefreshFrom and RefreshEvery keep today's score fresh for questions:
	// from RefreshFrom until the evening pass, a pass whenever the kept one
	// is RefreshEvery old.
	RefreshFrom  int
	RefreshEvery time.Duration
	Every        time.Duration

	now     func() time.Time
	pass    sync.Mutex // one pass at a time
	mu      sync.Mutex // guards KV read-modify-write
	retryAt time.Time  // after a failed pass, scheduled passes wait until then
}

// retryAfter is how long scheduled passes wait after one failed, so a CRM
// that is down is not read 112 times a minute.
const retryAfter = 10 * time.Minute

// New returns a scorer with the owner's schedule: the day so far every two
// hours from 08:00 and at 19:45 (for the 20:00 report), final at 23:50, the
// weekly table on Monday at 08:30.
//
// Reads are spaced half a second apart. The CRM allows 1,200 reads a minute
// per key, and the bot answers staff with the same key: a pass must never
// crowd those answers out.
func New(crm CRM, kv KV, actAs string, zone *time.Location) *Scorer {
	return &Scorer{
		CRM: crm, KV: kv, ActAs: actAs, Zone: zone,
		Gap:          500 * time.Millisecond,
		Locale:       "vi",
		EveningAt:    19*60 + 45,
		FinalAt:      23*60 + 50,
		WeeklyAt:     8*60 + 30,
		RefreshFrom:  8 * 60,
		RefreshEvery: 2 * time.Hour,
		Every:        time.Minute,
	}
}

func (s *Scorer) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Scorer) dayStart(t time.Time) time.Time {
	l := t.In(s.Zone)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, s.Zone)
}

// --- reading ---

// fetch reads every live customer and its recent timeline. All customers,
// not only the salespeople's own: a note written on a customer somebody else
// holds ("cùng chăm") counts for whoever wrote it.
func (s *Scorer) fetch(ctx context.Context) (Data, []Sale, error) {
	var d Data
	sales, err := s.Sales(ctx)
	if err != nil {
		return d, nil, fmt.Errorf("salespeople: %w", err)
	}
	for off := 0; off < maxCustomers; {
		var page *antcrm.CustomerPage
		err := s.read(ctx, func() (err error) {
			page, err = s.CRM.ListCustomers(ctx, s.ActAs, antcrm.CustomerQuery{Offset: off, Limit: 100})
			return err
		})
		if err != nil {
			return d, nil, fmt.Errorf("customers: %w", err)
		}
		d.Customers = append(d.Customers, page.Items...)
		if !page.Pagination.HasMore || len(page.Items) == 0 {
			break
		}
		off += len(page.Items)
	}
	if s.Handouts != nil {
		if d.Handouts, err = s.Handouts(ctx); err != nil {
			return d, nil, fmt.Errorf("hand-outs: %w", err)
		}
	}
	d.Timelines = make(map[string][]antcrm.TimelineEntry, len(d.Customers))
	failed := 0
	for i, c := range d.Customers {
		if i > 0 && s.Gap > 0 {
			select {
			case <-ctx.Done():
				return d, nil, ctx.Err()
			case <-time.After(s.Gap):
			}
		}
		var tl []antcrm.TimelineEntry
		err := s.read(ctx, func() (err error) {
			tl, err = s.CRM.Timeline(ctx, s.ActAs, c.ID, timelineDepth)
			return err
		})
		if err != nil {
			failed++
			continue
		}
		d.Timelines[c.ID] = tl
	}
	if failed > 0 {
		slog.Warn("carescore: some timelines could not be read", "failed", failed, "customers", len(d.Customers))
		// A customer without a timeline would look neglected. Better no
		// score than a wrong one.
		if failed*10 > len(d.Customers) {
			return d, nil, fmt.Errorf("%d of %d timelines could not be read", failed, len(d.Customers))
		}
		kept := d.Customers[:0]
		for _, c := range d.Customers {
			if _, ok := d.Timelines[c.ID]; ok {
				kept = append(kept, c)
			}
		}
		d.Customers = kept
	}
	return d, sales, nil
}

// read calls fn, waiting out the CRM's rate limit up to three times.
func (s *Scorer) read(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; ; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		var ae *antcrm.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests || attempt == 3 {
			return err
		}
		wait := 5 * time.Second
		if ra, ok := ae.Details["retry_after"].(string); ok {
			if n, convErr := strconv.Atoi(strings.TrimSpace(ra)); convErr == nil && n > 0 && n <= 60 {
				wait = time.Duration(n) * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// scoreDays reads once and scores each day. A day still running is scored
// up to now.
func (s *Scorer) scoreDays(ctx context.Context, days []time.Time, backfilled bool) ([]Day, error) {
	s.pass.Lock()
	defer s.pass.Unlock()
	return s.scoreDaysLocked(ctx, days, backfilled)
}

// scoreDaysLocked is scoreDays with the pass lock already held.
func (s *Scorer) scoreDaysLocked(ctx context.Context, days []time.Time, backfilled bool) ([]Day, error) {
	started := s.clock()
	d, sales, err := s.fetch(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	out := make([]Day, 0, len(days))
	for _, day := range days {
		start := s.dayStart(day)
		end := start.AddDate(0, 0, 1)
		final := !now.Before(end)
		if !final {
			end = now
		}
		out = append(out, Day{
			Date: start.Format("2006-01-02"), At: now, Final: final, Backfilled: backfilled,
			Results: Score(d, sales, start, end, s.Zone, s.Clock),
		})
	}
	slog.Info("carescore: scored", "days", len(days), "customers", len(d.Customers),
		"sales", len(sales), "took", time.Since(started).Round(time.Second))
	return out, nil
}

// --- history ---

func (s *Scorer) history(ctx context.Context) ([]Day, error) {
	raw, err := s.KV.Get(ctx, historyKey)
	if err != nil || raw == "" {
		return nil, err
	}
	var h []Day
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return nil, fmt.Errorf("history unreadable: %w", err)
	}
	return h, nil
}

// History returns the kept days, oldest first.
func (s *Scorer) History(ctx context.Context) ([]Day, error) { return s.history(ctx) }

// save records scored days. The history keeps scores only; the lists of
// overdue customers are kept for the newest day alone.
func (s *Scorer) save(ctx context.Context, days []Day) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.history(ctx)
	if err != nil {
		return err
	}
	byDate := map[string]Day{}
	for _, d := range h {
		byDate[d.Date] = d
	}
	var newest *Day
	for i := range days {
		d := days[i]
		if old, ok := byDate[d.Date]; ok && old.Final && !d.Final {
			continue // never replace a final day by a partial one
		}
		if newest == nil || d.Date >= newest.Date {
			newest = &days[i]
		}
		slim := d
		slim.Results = make([]Result, len(d.Results))
		for j, r := range d.Results {
			r.Overdue, r.Stuck = nil, nil
			slim.Results[j] = r
		}
		byDate[d.Date] = slim
	}
	dates := make([]string, 0, len(byDate))
	for k := range byDate {
		dates = append(dates, k)
	}
	sort.Strings(dates)
	if len(dates) > keepDays {
		dates = dates[len(dates)-keepDays:]
	}
	kept := make([]Day, 0, len(dates))
	for _, k := range dates {
		kept = append(kept, byDate[k])
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := s.KV.Set(ctx, historyKey, string(raw)); err != nil {
		return err
	}
	if newest != nil {
		raw, err := json.Marshal(newest)
		if err != nil {
			return err
		}
		return s.KV.Set(ctx, latestKey, string(raw))
	}
	return nil
}

// latest is the newest full day, with its lists.
func (s *Scorer) latest(ctx context.Context) (*Day, error) {
	raw, err := s.KV.Get(ctx, latestKey)
	if err != nil || raw == "" {
		return nil, err
	}
	var d Day
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// minAge is the youngest score worked out again on request: a refresh asked
// for twice in a row, or by several people at once, reads the CRM once.
const minAge = 5 * time.Minute

// Today returns today's scores, worked out again when the kept ones are
// older than maxAge (never younger than minAge).
func (s *Scorer) Today(ctx context.Context, maxAge time.Duration) (*Day, error) {
	maxAge = max(maxAge, minAge)
	fresh := func() *Day {
		now := s.clock()
		if d, err := s.latest(ctx); err == nil && d != nil && d.Date == s.dayStart(now).Format("2006-01-02") && now.Sub(d.At) <= maxAge {
			return d
		}
		return nil
	}
	if d := fresh(); d != nil {
		return d, nil
	}
	s.pass.Lock()
	defer s.pass.Unlock()
	if d := fresh(); d != nil { // a pass that ran while this one waited
		return d, nil
	}
	now := s.clock()
	days, err := s.scoreDaysLocked(ctx, []time.Time{now}, false)
	if err != nil {
		return nil, err
	}
	// A pass after FinalAt is the day's last word.
	if l := now.In(s.Zone); l.Hour()*60+l.Minute() >= s.FinalAt {
		days[0].Final = true
	}
	if err := s.save(ctx, days); err != nil {
		slog.Warn("carescore: could not keep the scores", "error", err)
	}
	return &days[0], nil
}

// Summary is one person's day, yesterday and week.
type Summary struct {
	Today     Result
	Yesterday *Result
	Week      float64 // mean of the scored days of the last 7, today included
	WeekDays  int
	PrevWeek  float64 // the 7 days before that
	PrevDays  int
}

// Summarise puts today's result next to the history.
func (s *Scorer) Summarise(ctx context.Context, today *Day, userID string) Summary {
	var sum Summary
	if r, ok := today.Result(userID); ok {
		sum.Today = r
	}
	h, err := s.history(ctx)
	if err != nil {
		slog.Warn("carescore: history unreadable", "error", err)
	}
	t, err := time.ParseInLocation("2006-01-02", today.Date, s.Zone)
	if err != nil {
		return sum
	}
	yesterday := t.AddDate(0, 0, -1).Format("2006-01-02")
	weekFrom := t.AddDate(0, 0, -6).Format("2006-01-02")
	prevFrom := t.AddDate(0, 0, -13).Format("2006-01-02")
	var week, prev float64
	for _, d := range h {
		r, ok := d.Result(userID)
		if !ok || !r.Scored || r.Off {
			continue
		}
		switch {
		case d.Date == today.Date:
			continue // today comes from the fresh pass below
		case d.Date >= weekFrom:
			week += r.Score
			sum.WeekDays++
		case d.Date >= prevFrom:
			prev += r.Score
			sum.PrevDays++
		}
		if d.Date == yesterday {
			rr := r
			sum.Yesterday = &rr
		}
	}
	if sum.Today.Scored && !sum.Today.Off {
		week += sum.Today.Score
		sum.WeekDays++
	}
	if sum.WeekDays > 0 {
		sum.Week = round1(week / float64(sum.WeekDays))
	}
	if sum.PrevDays > 0 {
		sum.PrevWeek = round1(prev / float64(sum.PrevDays))
	}
	return sum
}

// --- schedule ---

// Run works until ctx ends.
func (s *Scorer) Run(ctx context.Context) {
	t := time.NewTicker(s.Every)
	defer t.Stop()
	s.Sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep(ctx)
		}
	}
}

// Sweep does whatever is due: the first backfill, the evening and final
// scores, the weekly table.
func (s *Scorer) Sweep(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("carescore: sweep panicked", "panic", r)
		}
	}()
	now := s.clock()
	local := now.In(s.Zone)
	minute := local.Hour()*60 + local.Minute()
	h, err := s.history(ctx)
	if err != nil {
		slog.Warn("carescore: history unreadable", "error", err)
		return
	}
	today := s.dayStart(now)
	date := today.Format("2006-01-02")
	var kept *Day
	have := map[string]bool{}
	for i := range h {
		have[h[i].Date] = true
		if h[i].Date == date {
			kept = &h[i]
		}
	}

	if len(h) == 0 {
		var days []time.Time
		for i := backfillDays; i >= 1; i-- {
			days = append(days, today.AddDate(0, 0, -i))
		}
		s.run(ctx, days, true, "backfill")
		return
	}
	// Yesterday's final score was missed (the gateway was down at 23:50).
	if y := today.AddDate(0, 0, -1); !have[y.Format("2006-01-02")] || !s.finalOn(h, y) {
		s.run(ctx, []time.Time{y}, false, "yesterday")
		return
	}
	switch {
	case minute >= s.FinalAt && (kept == nil || !kept.Final) && !s.finalStarted(kept, today):
		s.run(ctx, []time.Time{today}, false, "final")
	case minute >= s.EveningAt && minute < s.FinalAt && (kept == nil || kept.At.In(s.Zone).Hour()*60+kept.At.In(s.Zone).Minute() < s.EveningAt):
		s.run(ctx, []time.Time{today}, false, "evening")
	case minute >= s.RefreshFrom && minute < s.EveningAt && s.RefreshEvery > 0 && (kept == nil || now.Sub(kept.At) >= s.RefreshEvery):
		s.run(ctx, []time.Time{today}, false, "refresh")
	}
	if local.Weekday() == time.Monday && minute >= s.WeeklyAt && minute < s.WeeklyAt+180 {
		s.weekly(ctx, date)
	}
}

func (s *Scorer) finalOn(h []Day, day time.Time) bool {
	date := day.Format("2006-01-02")
	for _, d := range h {
		if d.Date == date {
			return d.Final || !d.At.Before(day.AddDate(0, 0, 1).Add(-15*time.Minute))
		}
	}
	return false
}

// finalStarted reports whether today's last pass already ran after FinalAt.
func (s *Scorer) finalStarted(kept *Day, today time.Time) bool {
	return kept != nil && !kept.At.Before(today.Add(time.Duration(s.FinalAt)*time.Minute))
}

func (s *Scorer) run(ctx context.Context, days []time.Time, backfilled bool, why string) {
	if s.clock().Before(s.retryAt) {
		return
	}
	// Scoring and keeping happen under one lock, so a question waiting on
	// the lock finds this pass's result instead of starting another.
	s.pass.Lock()
	defer s.pass.Unlock()
	scored, err := s.scoreDaysLocked(ctx, days, backfilled)
	if err != nil {
		s.retryAt = s.clock().Add(retryAfter)
		slog.Warn("carescore: pass failed; will retry", "why", why, "error", err, "retry_at", s.retryAt.In(s.Zone).Format("15:04"))
		return
	}
	// The day that ends at midnight is final once a pass after FinalAt has
	// run: nothing much changes in the last ten minutes.
	if why == "final" {
		for i := range scored {
			scored[i].Final = true
		}
	}
	if err := s.save(ctx, scored); err != nil {
		s.retryAt = s.clock().Add(retryAfter)
		slog.Warn("carescore: could not keep the scores", "why", why, "error", err)
	}
}

func (s *Scorer) weekly(ctx context.Context, date string) {
	if s.SendPerson == nil || len(s.ReportTo) == 0 || s.clock().Before(s.retryAt) {
		return
	}
	key := "carescore:week:" + date
	if s.Claim != nil {
		ok, err := s.Claim(ctx, key, "carescore.weekly")
		if err != nil || !ok {
			return
		}
	}
	text, err := s.WeeklyReport(ctx)
	if err != nil {
		s.retryAt = s.clock().Add(retryAfter)
		slog.Warn("carescore: weekly table not built; will retry", "error", err)
		if s.Release != nil {
			_ = s.Release(ctx, key)
		}
		return
	}
	for _, code := range s.ReportTo {
		if err := s.SendPerson(ctx, code, text); err != nil {
			slog.Warn("carescore: weekly table not delivered", "to", code, "error", err)
			continue
		}
		slog.Info("carescore: weekly table sent", "to", code)
	}
}
