package carescore

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
)

// Thresholds the owner chose on 26/11 for sharing out numbers by score. In
// the trial they are only shown.
const (
	tierTop    = 80
	tierNormal = 60
	tierHalf   = 40
	// GateOverdue is how many overdue customers stop new numbers.
	GateOverdue = 5
)

func (s *Scorer) t(key string, args ...any) string { return i18n.T(s.Locale, key, args...) }

func (s *Scorer) num(r *Result) string {
	switch {
	case r == nil || !r.Scored:
		return s.t(i18n.MsgCareNone)
	case r.Off:
		return s.t(i18n.MsgCareOff)
	}
	return fmt.Sprintf("%.0f", r.Score)
}

// EveningSection is the part of the 20:00 marketing report about the people
// in that group's rotation. Empty when there is nothing to say.
func (s *Scorer) EveningSection(ctx context.Context, userIDs []string) (string, error) {
	if len(userIDs) == 0 {
		return "", nil
	}
	today, err := s.Today(ctx, 30*time.Minute)
	if err != nil {
		return "", err
	}
	type row struct {
		sum  Summary
		name string
	}
	var rows []row
	for _, id := range userIDs {
		r, ok := today.Result(id)
		if !ok {
			continue
		}
		rows = append(rows, row{sum: s.Summarise(ctx, today, id), name: r.Name})
	}
	if len(rows) == 0 {
		return "", nil
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].sum.Today.Score > rows[j].sum.Today.Score })
	var b strings.Builder
	b.WriteString(s.t(i18n.MsgCareSectionTitle))
	for _, r := range rows {
		week := s.t(i18n.MsgCareNone)
		if r.sum.WeekDays > 0 {
			week = fmt.Sprintf("%.0f", r.sum.Week)
		}
		today := r.sum.Today
		b.WriteString("\n" + s.t(i18n.MsgCareSectionLine, r.name, s.num(&today), s.num(r.sum.Yesterday), week))
		if n := len(today.Overdue); n > 0 && !today.Off {
			b.WriteString(s.t(i18n.MsgCareOverdue, n))
		}
		if n := len(today.Stuck); n > 0 && !today.Off {
			b.WriteString(s.t(i18n.MsgCareStuck, n))
		}
	}
	b.WriteString("\n" + s.t(i18n.MsgCareSectionFooter))
	return b.String(), nil
}

// Tier is how the rotation would treat somebody with this week's score and
// overdue count, once scoring is switched on for sharing out numbers.
func Tier(week float64, weekDays, overdue int) string {
	switch {
	case overdue >= GateOverdue:
		return i18n.MsgCareTierGate
	case weekDays == 0:
		return i18n.MsgCareTierNone
	case week >= tierTop:
		return i18n.MsgCareTierTop
	case week >= tierNormal:
		return i18n.MsgCareTierNormal
	case week >= tierHalf:
		return i18n.MsgCareTierHalf
	}
	return i18n.MsgCareTierLeader
}

// weakest names the part with the lowest mean over the given days.
func (s *Scorer) weakest(h []Day, userID, from, to string) string {
	type acc struct {
		sum float64
		n   int
	}
	parts := map[string]*acc{}
	add := func(key string, m Metric) {
		if !m.Has() {
			return
		}
		a := parts[key]
		if a == nil {
			a = &acc{}
			parts[key] = a
		}
		a.sum += m.Score
		a.n++
	}
	for _, d := range h {
		if d.Date < from || d.Date > to {
			continue
		}
		r, ok := d.Result(userID)
		if !ok || r.Off {
			continue
		}
		add(i18n.MsgCareMetricSpeed, r.Speed)
		add(i18n.MsgCareMetricRhythm, r.Rhythm)
		add(i18n.MsgCareMetricNotes, r.Notes)
		add(i18n.MsgCareMetricStages, r.Stages)
		add(i18n.MsgCareMetricProgr, r.Progress)
	}
	best, low := "", 101.0
	for _, key := range []string{i18n.MsgCareMetricSpeed, i18n.MsgCareMetricRhythm, i18n.MsgCareMetricNotes, i18n.MsgCareMetricStages, i18n.MsgCareMetricProgr} {
		if a := parts[key]; a != nil {
			if m := a.sum / float64(a.n); m < low {
				best, low = key, m
			}
		}
	}
	if best == "" {
		return s.t(i18n.MsgCareNone)
	}
	return s.t(best)
}

// WeeklyReport is the Monday table: the seven days up to yesterday, against
// the seven before, with what the rotation would do.
func (s *Scorer) WeeklyReport(ctx context.Context) (string, error) {
	today, err := s.Today(ctx, 2*time.Hour)
	if err != nil {
		return "", err
	}
	h, err := s.history(ctx)
	if err != nil {
		return "", err
	}
	t, err := time.ParseInLocation("2006-01-02", today.Date, s.Zone)
	if err != nil {
		return "", err
	}
	to := t.AddDate(0, 0, -1)
	from := t.AddDate(0, 0, -7)
	prevFrom := t.AddDate(0, 0, -14)
	fromS, toS, prevS := from.Format("2006-01-02"), to.Format("2006-01-02"), prevFrom.Format("2006-01-02")

	type row struct {
		name               string
		week, prev         float64
		weekDays, prevDays int
		overdue            int
		weakest            string
	}
	var rows []row
	for _, r := range today.Results {
		w := row{name: r.Name, overdue: len(r.Overdue)}
		var ws, ps float64
		for _, d := range h {
			dr, ok := d.Result(r.UserID)
			if !ok || !dr.Scored || dr.Off {
				continue
			}
			switch {
			case d.Date >= fromS && d.Date <= toS:
				ws += dr.Score
				w.weekDays++
			case d.Date >= prevS && d.Date < fromS:
				ps += dr.Score
				w.prevDays++
			}
		}
		if w.weekDays > 0 {
			w.week = round1(ws / float64(w.weekDays))
		}
		if w.prevDays > 0 {
			w.prev = round1(ps / float64(w.prevDays))
		}
		w.weakest = s.weakest(h, r.UserID, fromS, toS)
		rows = append(rows, w)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].week > rows[j].week })

	var b strings.Builder
	b.WriteString(s.t(i18n.MsgCareWeeklyTitle, from.Format("02/01"), to.Format("02/01")))
	b.WriteString("\n" + s.t(i18n.MsgCareWeeklyTrial))
	shown := 0
	for _, r := range rows {
		if r.weekDays == 0 && r.overdue == 0 {
			continue
		}
		shown++
		week := s.t(i18n.MsgCareNone)
		if r.weekDays > 0 {
			week = fmt.Sprintf("%.0f", r.week)
		}
		trend := ""
		if r.prevDays > 0 {
			trend = s.t(i18n.MsgCareWeeklyTrend, fmt.Sprintf("%.0f", r.prev))
		}
		b.WriteString("\n" + s.t(i18n.MsgCareWeeklyLine, r.name, week, trend, r.weakest, r.overdue,
			s.t(Tier(r.week, r.weekDays, r.overdue))))
	}
	if shown == 0 {
		b.WriteString("\n" + s.t(i18n.MsgCareWeeklyEmpty))
	}
	b.WriteString("\n" + s.t(i18n.MsgCareSectionFooter))
	return b.String(), nil
}
