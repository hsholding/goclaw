package leads

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
)

// Watcher follows hand-overs up and sends the evening report. It is also
// the one path that shares out numbers, so the tool and a queued order post
// the same message the same way.
type Watcher struct {
	Store       *Store
	CRM         CRM
	Distributor *Distributor
	Roster      func(ctx context.Context, g Group) (Roster, error)
	// SendPerson messages somebody privately, by HS code.
	SendPerson func(ctx context.Context, code, text string) error
	// PostGroup posts in a group chat.
	PostGroup func(ctx context.Context, channel, chatID, text string) error
	// Recent reads a group's last messages back from the platform.
	Recent func(ctx context.Context, channel, chatID string, n int) ([]channels.RecentMessage, error)
	// Claim and Release keep "already said" across restarts. Optional: an
	// in-memory record stands in when they are not set.
	Claim   func(ctx context.Context, key, label string) (bool, error)
	Release func(ctx context.Context, key string) error

	Zone          *time.Location
	Hours         Hours
	RemindAfter   time.Duration
	EscalateAfter time.Duration
	// ReportAt is when the evening report goes, in minutes after midnight.
	ReportAt int
	// CareSection, when set, adds the customer-care scores of the group's
	// rotation to the scheduled evening report, which goes privately to the
	// leaders. A failure leaves the report as it was.
	CareSection func(ctx context.Context, g Group) (string, error)
	Every       time.Duration

	now  func() time.Time
	mu   sync.Mutex
	said map[string]bool
}

// NewWatcher returns a watcher with the owner's settings: the clock runs from
// 07:30 to 23:30, a private reminder after 10 minutes, the group after 30
// more, the report at 20:00.
func NewWatcher(st *Store, crm CRM, roster func(ctx context.Context, g Group) (Roster, error), zone *time.Location) *Watcher {
	w := &Watcher{
		Store:         st,
		CRM:           crm,
		Roster:        roster,
		Zone:          zone,
		Hours:         Hours{Start: 7*60 + 30, End: 23*60 + 30},
		RemindAfter:   10 * time.Minute,
		EscalateAfter: 30 * time.Minute,
		ReportAt:      20 * 60,
		Every:         time.Minute,
		said:          map[string]bool{},
	}
	w.Distributor = &Distributor{Store: st, CRM: crm, Roster: roster, Zone: zone}
	return w
}

func (w *Watcher) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// Run sweeps until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Sweep(ctx)
		}
	}
}

// Sweep does one pass: queued orders, due follow-ups, the evening report.
func (w *Watcher) Sweep(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("leads: sweep panicked", "panic", r)
		}
	}()
	now := w.clock()
	w.inbox(ctx)
	w.follow(ctx, now)
	w.report(ctx, now)
}

// Distribute shares out an order's numbers and posts the result in the
// group. It returns what happened to each number and the text posted.
func (w *Watcher) Distribute(ctx context.Context, o Order) ([]Outcome, string, error) {
	outs, g, roster, err := w.Distributor.Run(ctx, o)
	if err != nil {
		return nil, "", err
	}
	if g != nil && o.GroupName == "" {
		o.GroupName = g.Name
	}
	text := ComposeHandout(o, outs, roster, w.clock(), w.Zone, w.Hours, w.RemindAfter, w.EscalateAfter)
	if w.PostGroup == nil {
		return outs, text, fmt.Errorf("no way to post in the group")
	}
	if err := w.PostGroup(ctx, o.Channel, o.ChatID, text); err != nil {
		return outs, text, fmt.Errorf("post in the group: %w", err)
	}
	return outs, text, nil
}

func (w *Watcher) inbox(ctx context.Context) {
	reqs, err := w.Store.TakeInbox(ctx)
	if err != nil {
		slog.Warn("leads: cannot read queued orders", "error", err)
		return
	}
	for _, r := range reqs {
		if r.DumpRecent > 0 {
			w.dumpRecent(ctx, r)
			continue
		}
		if r.BackfillProfiles {
			w.backfillProfiles(ctx)
			continue
		}
		o := Order{Channel: r.Channel, ChatID: r.ChatID, ByCode: r.ByCode, ByName: r.ByName, Leads: r.Leads, GivenAt: r.GivenAt}
		var outs []Outcome
		var err error
		if r.Silent {
			outs, _, _, err = w.Distributor.Run(ctx, o)
		} else {
			outs, _, err = w.Distribute(ctx, o)
		}
		handed := 0
		for _, out := range outs {
			if out.Handed() {
				handed++
			}
		}
		slog.Info("leads: queued order processed", "group", r.ChatID, "by", r.ByCode,
			"numbers", len(r.Leads), "handed", handed, "error", err)
	}
}

// check reads where a hand-over stands on the CRM.
func (w *Watcher) check(ctx context.Context, a Assignment) (state string, c *antcrm.CRMCustomer, tl []antcrm.TimelineEntry, err error) {
	c, err = w.CRM.GetCustomer(ctx, a.ByCode, a.CustomerID)
	if err != nil {
		return "", nil, nil, err
	}
	if !c.InCRM {
		return "exited", c, nil, nil
	}
	if c.Assignee == nil || !sameUser(c.Assignee, a.SaleUserID, a.SaleName) {
		return "moved", c, nil, nil
	}
	tl, err = w.CRM.Timeline(ctx, a.ByCode, a.CustomerID, 30)
	if err != nil {
		return "", c, nil, err
	}
	if Updated(a, c, tl) {
		return "updated", c, tl, nil
	}
	return "pending", c, tl, nil
}

// Updated reports whether the salesperson has recorded anything about the
// customer since it was given to them: moved the stage, written a note, or
// booked an appointment — on the CRM screen or by telling the bot. For a
// number replayed from earlier, work done since the leader first gave it
// counts.
func Updated(a Assignment, c *antcrm.CRMCustomer, tl []antcrm.TimelineEntry) bool {
	if c != nil && c.CRMStatus != nil && a.StageID != "" && c.CRMStatus.ID != a.StageID {
		return true
	}
	since := a.Given()
	for _, e := range tl {
		if !e.OccurredAt.After(since) || !e.By(a.SaleUserID) || IsHandoutNote(e) {
			continue
		}
		switch e.Type {
		case "ghi-chu", "lich-hen":
			return true
		}
		s := strings.ToLower(e.Summary)
		if strings.Contains(s, "trạng thái") || strings.Contains(s, "lịch hẹn") || strings.Contains(s, "ghi chú") {
			return true
		}
	}
	return false
}

// latestBySale is the salesperson's newest note or appointment since the
// hand-over, for the report.
func latestBySale(a Assignment, tl []antcrm.TimelineEntry) string {
	for _, e := range tl { // newest first
		if !e.OccurredAt.After(a.Given()) || !e.By(a.SaleUserID) || IsHandoutNote(e) {
			continue
		}
		if e.Type == "ghi-chu" {
			if d := e.DetailText(); d != "" {
				return "\"" + shorten(d, 90) + "\""
			}
		}
		s := strings.ToLower(e.Summary)
		if e.Type == "lich-hen" || strings.Contains(s, "lịch hẹn") {
			return shorten(e.Summary, 90)
		}
	}
	return ""
}

type change struct {
	closed    string
	updated   *time.Time
	reminded  *time.Time
	escalated *time.Time
}

func (w *Watcher) follow(ctx context.Context, now time.Time) {
	list, err := w.Store.Assignments(ctx)
	if err != nil {
		slog.Warn("leads: cannot read hand-overs", "error", err)
		return
	}
	changes := map[string]change{}
	remind := map[string][]pending{}
	var remindOrder []string
	escalate := map[string][]pending{}
	var escalateOrder []string

	for _, a := range list {
		if !a.Open() || now.Sub(a.At) > 72*time.Hour {
			continue
		}
		remindAt := w.Hours.Add(a.At, w.RemindAfter, w.Zone)
		if now.Before(remindAt) {
			continue
		}
		if a.RemindedAt != nil {
			base := *a.RemindedAt
			if base.Before(remindAt) {
				base = remindAt
			}
			if now.Before(w.Hours.Add(base, w.EscalateAfter, w.Zone)) {
				continue
			}
		}
		state, c, _, err := w.check(ctx, a)
		if err != nil {
			slog.Warn("leads: cannot read a customer for the follow-up", "customer", a.CustomerID, "error", err)
			continue
		}
		switch state {
		case "updated":
			t := now
			changes[a.ID] = change{closed: "updated", updated: &t}
			continue
		case "moved", "exited":
			changes[a.ID] = change{closed: state}
			continue
		}
		it := pending{a: a}
		if c != nil {
			it.phone = c.Phone
		}
		if a.RemindedAt == nil {
			if _, ok := remind[a.SaleUserID]; !ok {
				remindOrder = append(remindOrder, a.SaleUserID)
			}
			remind[a.SaleUserID] = append(remind[a.SaleUserID], it)
			continue
		}
		k := groupKey(a.Channel, a.ChatID)
		if _, ok := escalate[k]; !ok {
			escalateOrder = append(escalateOrder, k)
		}
		escalate[k] = append(escalate[k], it)
	}

	rosters := map[string]Roster{}
	rosterOf := func(a Assignment) Roster {
		k := groupKey(a.Channel, a.ChatID)
		if r, ok := rosters[k]; ok {
			return r
		}
		var r Roster
		if w.Roster != nil {
			g := Group{Channel: a.Channel, ChatID: a.ChatID, Name: a.GroupName}
			if got, err := w.Roster(ctx, g); err == nil {
				r = got
			} else {
				slog.Warn("leads: cannot read the staff list", "error", err)
			}
		}
		rosters[k] = r
		return r
	}

	for _, id := range remindOrder {
		items := remind[id]
		t := now
		for _, it := range items {
			ch := changes[it.a.ID]
			ch.reminded = &t
			changes[it.a.ID] = ch
		}
		fresh := w.claimItems(ctx, "remind", items)
		if len(fresh) == 0 {
			continue
		}
		code := ""
		if p, ok := rosterOf(items[0].a).ByUserID(id); ok {
			code = p.Code
		}
		if code == "" || w.SendPerson == nil {
			// Nobody to write to privately. The group hears about it at
			// the next step, which is the part that matters.
			slog.Info("leads: no private reminder possible", "sale", items[0].a.SaleName, "numbers", len(fresh))
			continue
		}
		if err := w.SendPerson(ctx, code, composeReminder(fresh, w.Zone)); err != nil {
			slog.Warn("leads: private reminder not delivered", "sale", items[0].a.SaleName, "error", err)
			continue
		}
		slog.Info("leads: reminded a salesperson", "sale", items[0].a.SaleName, "numbers", len(fresh))
	}

	for _, k := range escalateOrder {
		items := escalate[k]
		fresh := w.claimItems(ctx, "escalate", items)
		a0 := items[0].a
		if len(fresh) > 0 {
			if w.PostGroup == nil {
				continue
			}
			text := composeEscalation(fresh, rosterOf(a0), w.Zone, w.RemindAfter+w.EscalateAfter)
			if err := w.PostGroup(ctx, a0.Channel, a0.ChatID, text); err != nil {
				slog.Warn("leads: could not post the follow-up in the group; will retry", "group", a0.ChatID, "error", err)
				w.releaseItems(ctx, "escalate", fresh)
				continue
			}
			slog.Info("leads: told the group about numbers nobody updated", "group", a0.ChatID, "numbers", len(fresh))
		}
		t := now
		for _, it := range items {
			ch := changes[it.a.ID]
			ch.escalated = &t
			changes[it.a.ID] = ch
		}
	}

	if len(changes) == 0 {
		return
	}
	if err := w.Store.EditAssignments(ctx, func(list []Assignment) ([]Assignment, error) {
		for i := range list {
			ch, ok := changes[list[i].ID]
			if !ok {
				continue
			}
			if ch.closed != "" {
				list[i].Closed = ch.closed
			}
			if ch.updated != nil {
				list[i].UpdatedAt = ch.updated
			}
			if ch.reminded != nil && list[i].RemindedAt == nil {
				list[i].RemindedAt = ch.reminded
			}
			if ch.escalated != nil && list[i].EscalatedAt == nil {
				list[i].EscalatedAt = ch.escalated
			}
		}
		return list, nil
	}); err != nil {
		slog.Error("leads: could not save the follow-up state", "error", err)
	}
}

func (w *Watcher) claimItems(ctx context.Context, kind string, items []pending) []pending {
	var fresh []pending
	for _, it := range items {
		if w.claim(ctx, "leads:"+kind+":"+it.a.ID, "leads."+kind) {
			fresh = append(fresh, it)
		}
	}
	return fresh
}

func (w *Watcher) releaseItems(ctx context.Context, kind string, items []pending) {
	for _, it := range items {
		w.release(ctx, "leads:"+kind+":"+it.a.ID)
	}
}

// claim reports whether this is the first time key is being said.
func (w *Watcher) claim(ctx context.Context, key, label string) bool {
	w.mu.Lock()
	if w.said == nil {
		w.said = map[string]bool{}
	}
	if w.said[key] {
		w.mu.Unlock()
		return false
	}
	w.said[key] = true
	w.mu.Unlock()
	if w.Claim == nil {
		return true
	}
	first, err := w.Claim(ctx, key, label)
	if err != nil {
		// The ledger is down. Saying it twice after a restart is a smaller
		// harm than never saying it.
		slog.Warn("leads: ledger unavailable", "key", key, "error", err)
		return true
	}
	return first
}

func (w *Watcher) release(ctx context.Context, key string) {
	w.mu.Lock()
	delete(w.said, key)
	w.mu.Unlock()
	if w.Release != nil {
		if err := w.Release(ctx, key); err != nil {
			slog.Warn("leads: could not release a ledger key", "key", key, "error", err)
		}
	}
}

// ReportWindow is the period the report given at "now" covers: from the
// report time one day back to the latest report time that has passed.
func (w *Watcher) ReportWindow(now time.Time) (from, to time.Time) {
	local := now.In(w.Zone)
	to = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, w.Zone).Add(time.Duration(w.ReportAt) * time.Minute)
	if local.Before(to) {
		to = to.AddDate(0, 0, -1)
	}
	return to.AddDate(0, 0, -1), to
}

func (w *Watcher) report(ctx context.Context, now time.Time) {
	local := now.In(w.Zone)
	if local.Hour()*60+local.Minute() < w.ReportAt || w.SendPerson == nil {
		return
	}
	groups, err := w.Store.Groups(ctx)
	if err != nil {
		slog.Warn("leads: cannot read groups for the report", "error", err)
		return
	}
	from, to := w.ReportWindow(now)
	date := local.Format("2006-01-02")
	for _, g := range groups {
		if len(g.ReportTo) == 0 {
			continue
		}
		key := "leads:report:" + g.ChatID + ":" + date
		if !w.claim(ctx, key, "leads.report") {
			continue
		}
		text, err := w.Report(ctx, g, from, to)
		if err != nil {
			slog.Warn("leads: report not built; will retry", "group", g.ChatID, "error", err)
			w.release(ctx, key)
			continue
		}
		// Care scores go only into this private report to the leaders —
		// never into Report itself, which the tool also posts in the group.
		if w.CareSection != nil {
			section, err := w.CareSection(ctx, g)
			switch {
			case err != nil:
				slog.Warn("leads: care scores left out of the report", "group", g.ChatID, "error", err)
			case section != "":
				text += "\n\n" + section
			}
		}
		for _, code := range g.ReportTo {
			if err := w.SendPerson(ctx, code, text); err != nil {
				slog.Warn("leads: report not delivered", "to", code, "error", err)
				continue
			}
			slog.Info("leads: report sent", "group", g.ChatID, "to", code)
		}
	}
}

// Report builds the report for one group over [from, to).
func (w *Watcher) Report(ctx context.Context, g Group, from, to time.Time) (string, error) {
	list, err := w.Store.Assignments(ctx)
	if err != nil {
		return "", err
	}
	var mine []Assignment
	for _, a := range list {
		if a.Channel == g.Channel && a.ChatID == g.ChatID && !a.At.Before(from) && a.At.Before(to) {
			mine = append(mine, a)
		}
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].At.Before(mine[j].At) })
	lines := make([]ReportLine, 0, len(mine))
	for _, a := range mine {
		l := ReportLine{A: a}
		state, c, tl, err := w.check(ctx, a)
		switch {
		case err != nil:
			l.Err = true
		case state == "exited":
			l.Gone = true
		case state == "moved":
			if c != nil && c.Assignee != nil {
				l.Owner = c.Assignee.FullName
			} else {
				l.Owner = "người khác"
			}
		default:
			l.Updated = state == "updated" || a.Closed == "updated"
			if c != nil && c.CRMStatus != nil {
				l.Stage = c.CRMStatus.Name
			}
			l.Latest = latestBySale(a, tl)
		}
		lines = append(lines, l)
	}
	return ComposeReport(g.Name, from, to, lines, w.Zone), nil
}

// sameUser reports whether the CRM's assignee is the salesperson, by user
// id, or by name when the answer carried no id.
func sameUser(p *antcrm.Person, userID, name string) bool {
	if p.UserID != "" {
		return p.UserID == userID
	}
	return name != "" && Fold(p.FullName) == Fold(name)
}

// dumpRecent reads a group's last messages into RecentKey for an operator.
func (w *Watcher) dumpRecent(ctx context.Context, r Request) {
	if w.Recent == nil {
		slog.Warn("leads: cannot read group history here")
		return
	}
	msgs, err := w.Recent(ctx, r.Channel, r.ChatID, r.DumpRecent)
	if err != nil {
		slog.Warn("leads: group history not read", "group", r.ChatID, "error", err)
		return
	}
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		lines = append(lines, m.At.In(w.Zone).Format("15:04 02/01")+" "+m.Sender+": "+m.Text)
	}
	if err := w.Store.writeJSON(ctx, RecentKey, lines); err != nil {
		slog.Warn("leads: group history not saved", "error", err)
		return
	}
	slog.Info("leads: group history read for the operator", "group", r.ChatID, "messages", len(lines))
}

// backfillProfiles fills in the Zalo profile of every customer handed out so
// far, for numbers given before the CRM accepted profiles. Customers whose
// profile is already complete are not looked up again.
func (w *Watcher) backfillProfiles(ctx context.Context) {
	list, err := w.Store.Assignments(ctx)
	if err != nil {
		slog.Warn("leads: backfill: cannot read hand-overs", "error", err)
		return
	}
	d := w.Distributor
	seen := map[string]bool{}
	var filled, nothing, failed int
	for _, a := range list {
		if seen[a.CustomerID] {
			continue
		}
		seen[a.CustomerID] = true
		c, err := w.CRM.GetCustomer(ctx, a.ByCode, a.CustomerID)
		if err != nil || c == nil || c.Phone == "" {
			failed++
			continue
		}
		if c.ZaloGlobalID != nil && *c.ZaloGlobalID != "" && c.AvatarURL != nil && *c.AvatarURL != "" &&
			c.Gender != nil && *c.Gender != "" && *c.Gender != "unknown" {
			nothing++
			continue
		}
		prof := d.profileFor(ctx, Lead{}, NormalizePhone(c.Phone), w.clock())
		if prof == nil {
			nothing++
			continue
		}
		res, err := w.CRM.UpdateProfile(ctx, a.ByCode, a.CustomerID, *prof)
		if err != nil {
			slog.Warn("leads: backfill: profile not written", "customer", a.CustomerName, "error", err)
			failed++
			continue
		}
		var got []string
		if res.Profile != nil {
			got = res.Profile.Filled
		}
		for _, wd := range warningWords(res) {
			slog.Warn("leads: backfill warning", "customer", a.CustomerName, "warning", wd)
		}
		if len(got) > 0 {
			filled++
		} else {
			nothing++
		}
		slog.Info("leads: backfill", "customer", a.CustomerName, "filled", strings.Join(got, ","))
	}
	slog.Info("leads: backfill done", "customers", len(seen), "filled", filled, "nothing_to_fill", nothing, "failed", failed)
}
