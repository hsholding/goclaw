// Package careask is "Hỏi thăm khách", a game the owner switches on group by
// group (asked for on 2026-11-27).
//
// Every 15 minutes from 08:00 to 22:00 the bot tags one salesperson in the
// group, in turn, and asks how one of their customers is doing, favouring
// the customers nobody has updated for longest. It never takes a customer
// away and never adds anybody to one: it only asks, and helps the
// salesperson put the answer in the CRM.
//
// Points: +3 for an answer in the group within 15 minutes. Past that the bot
// reminds the person privately, once, and takes 2 points; a late answer
// still earns 1. The day ends with the top three praised in the group and the
// full table sent privately to the managers.
//
// The code decides who, which customer and the wording of the question; the
// agent only reads the answer and drafts the CRM note. A question built from
// the CRM's own fields cannot name a customer or a date that does not exist.
package careask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/carescore"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

const (
	// SwitchKey is where the per-group switch is kept.
	SwitchKey = "careask.groups"
	// stateKey holds the day's rounds, the turn order and the history.
	stateKey = "careask.state"

	PointsOnTime = 3
	PointsMissed = -2
	PointsLate   = 1

	// minAnswerWords is how long a message must be to count as an answer:
	// "ok", "dạ" and "đợi xíu" do not.
	minAnswerWords = 3
	// keepRoundDays is how many days of rounds the state keeps.
	keepRoundDays = 2
	// keepDays is how many days of points are kept for later tables.
	keepDays = 35
	// maxCandidates bounds the timelines read for one salesperson.
	maxCandidates = 40
	timelineDepth = 20
	// maxPeopleTried is how many people one round tries before giving up
	// (somebody with no customer to ask about is skipped).
	maxPeopleTried = 4
)

var (
	// ErrOutsiders: somebody filed as outside the company is in the group.
	// Customers are discussed there, so the game does not run.
	ErrOutsiders = errors.New("careask: the group has people from outside the company")
	// ErrNobody: nobody in the group can be asked right now.
	ErrNobody = errors.New("careask: nobody to ask right now")
	// ErrNoCustomer: the person has no customer to ask about.
	ErrNoCustomer = errors.New("careask: no customer to ask about")
)

// KV is the slice of the system config store the game needs.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// CRM is the slice of the Ant CRM client the game reads.
type CRM interface {
	ListCustomers(ctx context.Context, actingPerson string, q antcrm.CustomerQuery) (*antcrm.CustomerPage, error)
	Timeline(ctx context.Context, actingPerson, customerID string, limit int) ([]antcrm.TimelineEntry, error)
}

// Member is one member of staff in a group.
type Member struct {
	PersonCode  string
	Name        string   // as in the company directory
	CRMUserID   string   // their Ant CRM user id
	AccountID   string   // the Zalo account to tag, one of theirs in the group
	AccountName string   // that account's name in the group
	Accounts    []string // every Zalo account of theirs: an answer may come from any
}

// Roster is who is in a group.
type Roster struct {
	Members []Member
	// Outsiders are people in the group the directory files as outside the
	// company (friends, partners, family, community).
	Outsiders []string
}

// Round is one question.
type Round struct {
	Channel string `json:"channel"`
	ChatID  string `json:"chat_id"`
	Group   string `json:"group,omitempty"`
	Date    string `json:"date"` // YYYY-MM-DD, Vietnam time
	Slot    string `json:"slot"` // "14:30"

	Person      string   `json:"person"` // HS code
	Name        string   `json:"name"`
	CRMUserID   string   `json:"crm_user_id"`
	Accounts    []string `json:"accounts"`
	AccountName string   `json:"account_name,omitempty"`

	CustomerID   string     `json:"customer_id"`
	CustomerNo   int        `json:"customer_no,omitempty"`
	CustomerName string     `json:"customer_name"`
	Short        string     `json:"short"`
	Stage        string     `json:"stage"`
	LastTouch    *time.Time `json:"last_touch,omitempty"`
	Link         string     `json:"link,omitempty"`
	Question     string     `json:"question"`

	AskedAt     time.Time  `json:"asked_at"`
	Sent        bool       `json:"sent"`
	AnsweredAt  *time.Time `json:"answered_at,omitempty"`
	AnsweredIn  string     `json:"answered_in,omitempty"` // "group" | "direct"
	Late        bool       `json:"late,omitempty"`
	RemindedAt  *time.Time `json:"reminded_at,omitempty"`
	FollowUntil time.Time  `json:"follow_until,omitzero"`
	Points      int        `json:"points"`
}

// Missed reports whether the person never answered.
func (r Round) Missed() bool { return r.AnsweredAt == nil }

// PersonDay is one person's day in one group.
type PersonDay struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Asked  int    `json:"asked"`
	OnTime int    `json:"on_time"`
	Late   int    `json:"late"`
	Missed int    `json:"missed"`
	Points int    `json:"points"`
}

// Day is one group's day, kept for later tables.
type Day struct {
	Date    string      `json:"date"`
	Channel string      `json:"channel"`
	ChatID  string      `json:"chat_id"`
	Group   string      `json:"group,omitempty"`
	People  []PersonDay `json:"people"`
}

type state struct {
	Rounds []Round `json:"rounds"`
	// Bags is each group's turn order: the people not yet asked in this
	// cycle. Everybody is asked once before anybody is asked again.
	Bags map[string][]string `json:"bags,omitempty"`
	// Asked is when each customer was last asked about.
	Asked map[string]time.Time `json:"asked,omitempty"`
	// Slots is the last slot each group was asked in.
	Slots map[string]string `json:"slots,omitempty"`
	// Reported is the last date each group's day was rounded up.
	Reported map[string]string `json:"reported,omitempty"`
	Days     []Day             `json:"days,omitempty"`
}

// Game runs the rounds.
type Game struct {
	Switch *motivation.Store
	CRM    CRM
	KV     KV
	// ActAs is the HS code the CRM is read as: somebody who sees every
	// customer.
	ActAs string
	Zone  *time.Location

	Roster func(ctx context.Context, g motivation.Group) (Roster, error)
	// Off lists the CRM user ids who are off today (paused in the rotation).
	Off func(ctx context.Context, date string) (map[string]bool, error)
	// Post sends a message to a group; tag is the member to tag, or nil.
	Post func(ctx context.Context, g motivation.Group, text string, tag *Member) error
	// SendPerson sends a private message to a person by HS code.
	SendPerson func(ctx context.Context, code, text string) error

	Skip     []string // HS codes never asked (the owner)
	ReportTo []string // HS codes that get the day's full table
	Leaders  []string // HS codes told when a salesperson asks for help
	Locale   string

	From, To     int           // minutes after midnight: when rounds are asked
	Every        time.Duration // one round per group this often
	AnswerWithin time.Duration // the answer counts on time within this
	FollowFor    time.Duration // after an answer, the person's next messages reach the bot this long
	PersonGap    time.Duration // nobody is asked twice within this
	CustomerGap  time.Duration // no customer is asked about twice within this
	FreshFor     time.Duration // a customer updated within this is left alone
	ReportAt     int           // minutes after midnight: the day's round-up
	LateStart    time.Duration // how far into a slot a round may still start (after a restart)
	Gap          time.Duration // pause between two CRM reads
	Tick         time.Duration

	now   func() time.Time
	pick  func(n int) int
	sleep func(ctx context.Context, d time.Duration)

	turn sync.Mutex // one round at a time
	mu   sync.Mutex // guards st
	st   *state
}

// New builds a game with the owner's settings of 2026-11-27.
func New(sw *motivation.Store, crm CRM, kv KV, actAs string, zone *time.Location) *Game {
	return &Game{
		Switch: sw, CRM: crm, KV: kv, ActAs: actAs, Zone: zone, Locale: "vi",
		From: 8 * 60, To: 22 * 60, Every: 15 * time.Minute, AnswerWithin: 15 * time.Minute,
		FollowFor: 30 * time.Minute, PersonGap: time.Hour, CustomerGap: 7 * 24 * time.Hour,
		FreshFor: 24 * time.Hour, ReportAt: 22*60 + 5, LateStart: 5 * time.Minute,
		Gap: 300 * time.Millisecond, Tick: time.Minute,
		now: time.Now, pick: rand.IntN, sleep: sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (g *Game) clock() time.Time { return g.now() }

func (g *Game) date(t time.Time) string { return t.In(g.Zone).Format("2006-01-02") }

func groupKey(channel, chatID string) string { return channel + ":" + chatID }

// --- state ---

func (g *Game) loadLocked(ctx context.Context) (*state, error) {
	if g.st != nil {
		return g.st, nil
	}
	raw, err := g.KV.Get(ctx, stateKey)
	if err != nil {
		return nil, err
	}
	st := &state{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), st); err != nil {
			return nil, fmt.Errorf("careask: state unreadable: %w", err)
		}
	}
	if st.Bags == nil {
		st.Bags = map[string][]string{}
	}
	if st.Asked == nil {
		st.Asked = map[string]time.Time{}
	}
	if st.Slots == nil {
		st.Slots = map[string]string{}
	}
	if st.Reported == nil {
		st.Reported = map[string]string{}
	}
	g.st = st
	return st, nil
}

func (g *Game) saveLocked(ctx context.Context) error {
	st := g.st
	now := g.clock()
	oldest := g.date(now.AddDate(0, 0, -(keepRoundDays - 1)))
	kept := st.Rounds[:0]
	for _, r := range st.Rounds {
		if r.Date >= oldest {
			kept = append(kept, r)
		}
	}
	st.Rounds = kept
	for id, at := range st.Asked {
		if now.Sub(at) > g.CustomerGap {
			delete(st.Asked, id)
		}
	}
	if len(st.Days) > 0 {
		cut := g.date(now.AddDate(0, 0, -keepDays))
		days := st.Days[:0]
		for _, d := range st.Days {
			if d.Date > cut {
				days = append(days, d)
			}
		}
		st.Days = days
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return g.KV.Set(ctx, stateKey, string(raw))
}

// --- the loop ---

// Run plays until ctx is done.
func (g *Game) Run(ctx context.Context) {
	if g.Switch == nil || g.CRM == nil || g.KV == nil || g.Roster == nil || g.Post == nil || g.SendPerson == nil {
		slog.Info("careask: not configured, the game is off")
		return
	}
	slog.Info("careask: game started", "hours", clock(g.From)+"-"+clock(g.To), "every", g.Every.String(),
		"answer_within", g.AnswerWithin.String(), "report_at", clock(g.ReportAt), "read_as", g.ActAs)
	t := time.NewTicker(g.Tick)
	defer t.Stop()
	for {
		g.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// Sweep does one pass: reminders that are due, a round in every group whose
// slot has come, and the day's round-up once it is time.
func (g *Game) Sweep(ctx context.Context) {
	now := g.clock()
	g.remind(ctx, now)
	groups, err := g.Switch.List(ctx)
	if err != nil {
		slog.Warn("careask: cannot read which groups are on", "error", err)
		return
	}
	local := now.In(g.Zone)
	minute := local.Hour()*60 + local.Minute()
	date := local.Format("2006-01-02")
	every := max(int(g.Every/time.Minute), 1)
	for _, grp := range groups {
		if minute >= g.From && minute < g.To {
			start := g.From + (minute-g.From)/every*every
			slotAt := time.Date(local.Year(), local.Month(), local.Day(), start/60, start%60, 0, 0, g.Zone)
			if local.Sub(slotAt) <= g.LateStart && g.claimSlot(ctx, grp, date+" "+clock(start)) {
				if _, err := g.Ask(ctx, grp, clock(start), ""); err != nil {
					slog.Info("careask: no round this time", "group", grp.Name, "slot", clock(start), "reason", err)
				}
			}
		}
		if minute >= g.ReportAt {
			g.report(ctx, grp, date)
		}
	}
}

// claimSlot records that a group's slot has been tried, and reports whether
// this call was first. A slot is tried once, even when nobody could be
// asked in it.
func (g *Game) claimSlot(ctx context.Context, grp motivation.Group, slot string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, err := g.loadLocked(ctx)
	if err != nil {
		slog.Warn("careask: state unreadable", "error", err)
		return false
	}
	k := groupKey(grp.Channel, grp.ChatID)
	if st.Slots[k] == slot {
		return false
	}
	prev := st.Slots[k]
	st.Slots[k] = slot
	if err := g.saveLocked(ctx); err != nil {
		st.Slots[k] = prev
		slog.Warn("careask: cannot save the state", "error", err)
		return false
	}
	return true
}

// --- asking ---

// Ask plays one round in a group: picks the next person, one of their
// customers, and posts the question. person, when set (an HS code or a
// name), asks that person instead of the next in turn; the owner uses it to
// try the game.
func (g *Game) Ask(ctx context.Context, grp motivation.Group, slot, person string) (Round, error) {
	g.turn.Lock()
	defer g.turn.Unlock()

	roster, err := g.Roster(ctx, grp)
	if err != nil {
		return Round{}, err
	}
	if len(roster.Outsiders) > 0 {
		return Round{}, ErrOutsiders
	}
	now := g.clock()
	date := g.date(now)
	k := groupKey(grp.Channel, grp.ChatID)

	var order []Member
	var bag []string
	if person != "" {
		m, ok := findMember(roster.Members, person)
		if !ok {
			return Round{}, fmt.Errorf("%w: %s is not a member of staff in this group", ErrNobody, person)
		}
		order = []Member{m}
	} else {
		var off map[string]bool
		if g.Off != nil {
			if off, err = g.Off(ctx, date); err != nil {
				slog.Warn("careask: cannot read who is off today; asking everybody", "error", err)
			}
		}
		pool := map[string]Member{}
		var codes []string
		for _, m := range roster.Members {
			if m.CRMUserID == "" || slices.Contains(g.Skip, m.PersonCode) || off[m.CRMUserID] {
				continue
			}
			if _, dup := pool[m.PersonCode]; dup {
				continue
			}
			pool[m.PersonCode] = m
			codes = append(codes, m.PersonCode)
		}
		g.mu.Lock()
		st, err := g.loadLocked(ctx)
		if err != nil {
			g.mu.Unlock()
			return Round{}, err
		}
		busy := map[string]bool{}
		for _, r := range st.Rounds {
			if r.Channel != grp.Channel || r.ChatID != grp.ChatID || !r.Sent {
				continue
			}
			if now.Sub(r.AskedAt) < g.PersonGap || (r.AnsweredAt == nil && r.RemindedAt == nil) {
				busy[r.Person] = true
			}
		}
		for _, c := range st.Bags[k] {
			if _, ok := pool[c]; ok {
				bag = append(bag, c)
			}
		}
		g.mu.Unlock()
		shuffled := func() []string {
			b := slices.Clone(codes)
			for i := len(b) - 1; i > 0; i-- {
				j := g.pick(i + 1)
				b[i], b[j] = b[j], b[i]
			}
			return b
		}
		free := func(b []string) []Member {
			var out []Member
			for _, c := range b {
				if !busy[c] {
					out = append(out, pool[c])
				}
			}
			return out
		}
		if len(bag) == 0 { // a new cycle
			bag = shuffled()
		}
		if order = free(bag); len(order) == 0 {
			// Everybody left in this cycle was asked within the hour or is
			// still answering: start the next cycle with the others.
			bag = shuffled()
			order = free(bag)
		}
		if len(order) == 0 {
			return Round{}, ErrNobody
		}
	}

	var (
		chosen Member
		cust   antcrm.CRMCustomer
		last   *time.Time
		taken  *time.Time
		found  bool
		gone   []string // people with nothing to ask about: out of this cycle
	)
	for i, m := range order {
		if i >= maxPeopleTried {
			break
		}
		c, l, t, err := g.chooseCustomer(ctx, m, person != "")
		if errors.Is(err, ErrNoCustomer) {
			gone = append(gone, m.PersonCode)
			continue
		}
		if err != nil {
			slog.Warn("careask: cannot read a salesperson's customers", "person", m.PersonCode, "error", err)
			continue
		}
		chosen, cust, last, taken, found = m, c, l, t, true
		break
	}

	r := Round{}
	if found {
		r = Round{
			Channel: grp.Channel, ChatID: grp.ChatID, Group: grp.Name, Date: date, Slot: slot,
			Person: chosen.PersonCode, Name: chosen.Name, CRMUserID: chosen.CRMUserID,
			Accounts: chosen.Accounts, AccountName: chosen.AccountName,
			CustomerID: cust.ID, CustomerName: cust.Name(), Short: ShortName(cust.Name()),
			Stage: stageName(cust), LastTouch: last, Link: antcrm.CustomerLink(cust.ProfileURL, cust.ID),
			AskedAt: now,
		}
		if cust.CustomerNo != nil {
			r.CustomerNo = *cust.CustomerNo
		}
		r.Question = g.question(cust, now)
	}

	// The turn order moves on whether or not a question goes out: the
	// person asked, and anybody with nothing to ask about, are done for
	// this cycle.
	g.mu.Lock()
	st, err := g.loadLocked(ctx)
	if err != nil {
		g.mu.Unlock()
		return Round{}, err
	}
	if person == "" {
		done := append(gone, r.Person)
		var left []string
		for _, c := range bag {
			if !slices.Contains(done, c) {
				left = append(left, c)
			}
		}
		st.Bags[k] = left
	}
	if found {
		st.Rounds = append(st.Rounds, r)
		st.Asked[r.CustomerID] = now
	}
	if err := g.saveLocked(ctx); err != nil {
		if found {
			st.Rounds = st.Rounds[:len(st.Rounds)-1]
		}
		g.mu.Unlock()
		return Round{}, err
	}
	g.mu.Unlock()
	if !found {
		if person != "" {
			return Round{}, ErrNoCustomer
		}
		return Round{}, ErrNobody
	}

	text := g.groupText(r, taken)
	if err := g.Post(ctx, grp, text, &chosen); err != nil {
		g.mu.Lock()
		g.dropRound(r)
		_ = g.saveLocked(ctx)
		g.mu.Unlock()
		return Round{}, err
	}
	g.mu.Lock()
	for i := range g.st.Rounds {
		if sameRound(g.st.Rounds[i], r) {
			g.st.Rounds[i].Sent = true
			r = g.st.Rounds[i]
		}
	}
	if err := g.saveLocked(ctx); err != nil {
		slog.Warn("careask: cannot save the state", "error", err)
	}
	g.mu.Unlock()
	slog.Info("careask: asked", "group", grp.Name, "person", r.Person, "customer_no", r.CustomerNo, "stage", r.Stage)
	return r, nil
}

func sameRound(a, b Round) bool {
	return a.Channel == b.Channel && a.ChatID == b.ChatID && a.AskedAt.Equal(b.AskedAt) && a.Person == b.Person
}

func (g *Game) dropRound(r Round) {
	kept := g.st.Rounds[:0]
	for _, x := range g.st.Rounds {
		if !sameRound(x, r) {
			kept = append(kept, x)
		}
	}
	g.st.Rounds = kept
}

func findMember(members []Member, who string) (Member, bool) {
	who = strings.TrimSpace(who)
	for _, m := range members {
		if strings.EqualFold(m.PersonCode, who) {
			return m, true
		}
	}
	want := motivation.Fold(who)
	var hits []Member
	for _, m := range members {
		if strings.Contains(motivation.Fold(m.Name), want) || strings.Contains(motivation.Fold(m.AccountName), want) {
			hits = append(hits, m)
		}
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	return Member{}, false
}

func stageName(c antcrm.CRMCustomer) string {
	if c.CRMStatus != nil && strings.TrimSpace(c.CRMStatus.Name) != "" {
		return strings.TrimSpace(c.CRMStatus.Name)
	}
	return "Mới"
}

// chooseCustomer picks one of a salesperson's customers to ask about: two
// times in three the one nobody has updated for longest, otherwise one at
// random, so nobody can tell which is coming. Customers closed or lost,
// asked about in the past week, or updated in the past day are left alone.
// any lets the owner's try pick even a customer updated today.
func (g *Game) chooseCustomer(ctx context.Context, m Member, anyOK bool) (antcrm.CRMCustomer, *time.Time, *time.Time, error) {
	var all []antcrm.CRMCustomer
	for off := 0; off < 1000; {
		page, err := g.CRM.ListCustomers(ctx, g.ActAs, antcrm.CustomerQuery{AssigneeID: m.CRMUserID, Offset: off, Limit: 100})
		if err != nil {
			return antcrm.CRMCustomer{}, nil, nil, err
		}
		all = append(all, page.Items...)
		if !page.Pagination.HasMore || len(page.Items) == 0 {
			break
		}
		off += len(page.Items)
		g.sleep(ctx, g.Gap)
	}
	now := g.clock()
	g.mu.Lock()
	asked := map[string]time.Time{}
	if g.st != nil {
		for k, v := range g.st.Asked {
			asked[k] = v
		}
	}
	g.mu.Unlock()

	var cands []antcrm.CRMCustomer
	for _, c := range all {
		if c.Assignee == nil || c.Assignee.UserID != m.CRMUserID || c.CRMExitedAt != nil {
			continue // only customers they are the one looking after
		}
		if carescore.Terminal(stageName(c)) {
			continue
		}
		if at, ok := asked[c.ID]; ok && now.Sub(at) < g.CustomerGap && !anyOK {
			continue
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 {
		return antcrm.CRMCustomer{}, nil, nil, ErrNoCustomer
	}
	if len(cands) > maxCandidates {
		for i := len(cands) - 1; i > 0; i-- {
			j := g.pick(i + 1)
			cands[i], cands[j] = cands[j], cands[i]
		}
		cands = cands[:maxCandidates]
	}

	type option struct {
		c     antcrm.CRMCustomer
		last  *time.Time
		taken *time.Time
	}
	var opts []option
	for i, c := range cands {
		if i > 0 {
			g.sleep(ctx, g.Gap)
		}
		tl, err := g.CRM.Timeline(ctx, g.ActAs, c.ID, timelineDepth)
		if err != nil {
			slog.Debug("careask: timeline unreadable; customer skipped", "customer", c.ID, "error", err)
			continue
		}
		last := LastTouch(tl)
		if last != nil && now.Sub(*last) < g.FreshFor && !anyOK {
			continue
		}
		opts = append(opts, option{c: c, last: last, taken: TakenOn(c, tl)})
	}
	if len(opts) == 0 {
		return antcrm.CRMCustomer{}, nil, nil, ErrNoCustomer
	}
	var o option
	if g.pick(3) < 2 {
		sort.SliceStable(opts, func(i, j int) bool { return staler(opts[i].c, opts[i].last, opts[j].c, opts[j].last) })
		o = opts[0]
	} else {
		o = opts[g.pick(len(opts))]
	}
	return o.c, o.last, o.taken, nil
}

// staler orders customers by how long nobody has updated them: never
// updated first, the older entry into the CRM breaking a tie.
func staler(a antcrm.CRMCustomer, la *time.Time, b antcrm.CRMCustomer, lb *time.Time) bool {
	switch {
	case la == nil && lb != nil:
		return true
	case la != nil && lb == nil:
		return false
	case la != nil && lb != nil && !la.Equal(*lb):
		return la.Before(*lb)
	}
	if a.CRMEnteredAt != nil && b.CRMEnteredAt != nil {
		return a.CRMEnteredAt.Before(*b.CRMEnteredAt)
	}
	return false
}

// LastTouch is the newest time anybody looked after the customer: a note, an
// appointment or a stage change by a person (directly or through the bot).
func LastTouch(tl []antcrm.TimelineEntry) *time.Time {
	for _, e := range tl { // newest first
		if e.ActorType != "system" && carescore.IsTouch(e) {
			t := e.OccurredAt
			return &t
		}
	}
	return nil
}

// TakenOn is when the customer came to the person now looking after them:
// the newest hand-over, else their entry into the CRM.
func TakenOn(c antcrm.CRMCustomer, tl []antcrm.TimelineEntry) *time.Time {
	for _, e := range tl {
		if strings.Contains(strings.ToLower(e.Summary), "người phụ trách") {
			t := e.OccurredAt
			return &t
		}
	}
	return c.CRMEnteredAt
}

// --- reminders ---

// remind tells, privately and once, everybody who has not answered within
// the time allowed, and takes the points.
func (g *Game) remind(ctx context.Context, now time.Time) {
	g.mu.Lock()
	st, err := g.loadLocked(ctx)
	if err != nil {
		g.mu.Unlock()
		return
	}
	today := g.date(now)
	var due []Round
	for i := range st.Rounds {
		r := &st.Rounds[i]
		if !r.Sent || r.AnsweredAt != nil || r.RemindedAt != nil || r.Date != today || now.Sub(r.AskedAt) < g.AnswerWithin {
			continue
		}
		t := now
		r.RemindedAt = &t
		r.Points += PointsMissed
		due = append(due, *r)
	}
	if len(due) > 0 {
		if err := g.saveLocked(ctx); err != nil {
			slog.Warn("careask: cannot save the state", "error", err)
		}
	}
	g.mu.Unlock()
	for _, r := range due {
		if err := g.SendPerson(ctx, r.Person, g.remindText(r)); err != nil {
			slog.Warn("careask: reminder not sent", "person", r.Person, "error", err)
			continue
		}
		slog.Info("careask: reminded", "person", r.Person, "group", r.Group, "customer_no", r.CustomerNo)
	}
}

// --- answers ---

// Route is called by a chat channel with each message somebody writes in a
// group, or to the bot directly. It reports whether the message belongs to
// a round and, if so, the note to add to it for the agent.
//
// In a group, the person asked is heard even without tagging the bot: the
// first message of three words or more is their answer, and their messages
// for a while after reach the bot too, so "ghi" saves the note. In a private
// chat, only after the reminder: until then the game is played in the group.
func (g *Game) Route(ctx context.Context, channel, chatID, senderID string, group, addressed bool, body string) (string, bool) {
	if g == nil || senderID == "" {
		return "", false
	}
	now := g.clock()
	g.mu.Lock()
	defer g.mu.Unlock()
	st, err := g.loadLocked(ctx)
	if err != nil {
		return "", false
	}
	today := g.date(now)
	where := "direct"
	if group {
		where = "group"
	}
	mine := func(r *Round) bool {
		return r.Sent && r.Date == today && r.Channel == channel && slices.Contains(r.Accounts, senderID) &&
			(!group || r.ChatID == chatID)
	}
	// A conversation already going on comes first: "ghi" after an answer
	// saves that answer, even if another question is waiting.
	for i := len(st.Rounds) - 1; i >= 0; i-- {
		r := &st.Rounds[i]
		if mine(r) && r.AnsweredAt != nil && r.AnsweredIn == where && now.Before(r.FollowUntil) {
			r.FollowUntil = now.Add(g.FollowFor)
			return g.followNote(*r, group && !addressed), true
		}
	}
	for i := len(st.Rounds) - 1; i >= 0; i-- {
		r := &st.Rounds[i]
		if !mine(r) || r.AnsweredAt != nil {
			continue
		}
		if !group && r.RemindedAt == nil {
			continue
		}
		if !counts(body) {
			return "", false
		}
		t := now
		r.AnsweredAt, r.AnsweredIn = &t, where
		switch {
		case r.RemindedAt == nil && now.Sub(r.AskedAt) <= g.AnswerWithin:
			r.Points += PointsOnTime
		case r.RemindedAt == nil: // past the time, before the reminder went
			r.Points += PointsMissed + PointsLate
			r.Late = true
		default:
			r.Points += PointsLate
			r.Late = true
		}
		r.FollowUntil = now.Add(g.FollowFor)
		if err := g.saveLocked(ctx); err != nil {
			slog.Warn("careask: cannot save the state", "error", err)
		}
		slog.Info("careask: answered", "person", r.Person, "late", r.Late, "points", r.Points, "in", where)
		return g.answerNote(*r), true
	}
	return "", false
}

// counts reports whether a message is long enough to be an answer. Tags do
// not count as words.
func counts(body string) bool {
	n := 0
	for _, w := range strings.Fields(body) {
		if strings.HasPrefix(w, "@") {
			continue
		}
		n++
	}
	return n >= minAnswerWords
}

// --- help ---

// Help passes a salesperson's request for help with a customer they were
// asked about today to the leaders, privately.
func (g *Game) Help(ctx context.Context, code string, customerNo int, text string) (Round, []string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Round{}, nil, errors.New("say what help is needed")
	}
	today := g.date(g.clock())
	g.mu.Lock()
	st, err := g.loadLocked(ctx)
	var r Round
	found := false
	if err == nil {
		for i := len(st.Rounds) - 1; i >= 0; i-- {
			x := st.Rounds[i]
			if x.Sent && x.Date == today && strings.EqualFold(x.Person, code) && (customerNo == 0 || x.CustomerNo == customerNo) {
				r, found = x, true
				break
			}
		}
	}
	g.mu.Unlock()
	if err != nil {
		return Round{}, nil, err
	}
	if !found {
		return Round{}, nil, errors.New("no question about that customer was asked to this person today")
	}
	msg := g.helpText(r, text)
	var sent []string
	for _, to := range g.Leaders {
		if strings.EqualFold(to, code) || slices.Contains(sent, to) {
			continue
		}
		if err := g.SendPerson(ctx, to, msg); err != nil {
			slog.Warn("careask: help request not delivered", "to", to, "error", err)
			continue
		}
		sent = append(sent, to)
	}
	if len(sent) == 0 {
		return r, nil, errors.New("no leader could be reached")
	}
	return r, sent, nil
}

// --- the day ---

// Tally sums a day's rounds per person, best first.
func Tally(rounds []Round) []PersonDay {
	by := map[string]*PersonDay{}
	var order []string
	for _, r := range rounds {
		p, ok := by[r.Person]
		if !ok {
			p = &PersonDay{Code: r.Person, Name: r.Name}
			by[r.Person] = p
			order = append(order, r.Person)
		}
		p.Asked++
		p.Points += r.Points
		switch {
		case r.AnsweredAt == nil:
			p.Missed++
		case r.Late:
			p.Late++
		default:
			p.OnTime++
		}
	}
	out := make([]PersonDay, 0, len(order))
	for _, c := range order {
		out = append(out, *by[c])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Points != out[j].Points {
			return out[i].Points > out[j].Points
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Today is a group's rounds so far today.
func (g *Game) Today(ctx context.Context, grp motivation.Group) ([]Round, error) {
	today := g.date(g.clock())
	g.mu.Lock()
	defer g.mu.Unlock()
	st, err := g.loadLocked(ctx)
	if err != nil {
		return nil, err
	}
	var out []Round
	for _, r := range st.Rounds {
		if r.Sent && r.Date == today && r.Channel == grp.Channel && r.ChatID == grp.ChatID {
			out = append(out, r)
		}
	}
	return out, nil
}

// report rounds the day up once: the top three in the group, the full table
// and the customers nobody answered about privately to the managers.
func (g *Game) report(ctx context.Context, grp motivation.Group, date string) {
	k := groupKey(grp.Channel, grp.ChatID)
	g.mu.Lock()
	st, err := g.loadLocked(ctx)
	if err != nil || st.Reported[k] == date {
		g.mu.Unlock()
		return
	}
	// Not while a question of the day is still waiting for its reminder.
	for _, r := range st.Rounds {
		if r.Sent && r.Date == date && r.ChatID == grp.ChatID && r.AnsweredAt == nil && r.RemindedAt == nil {
			g.mu.Unlock()
			return
		}
	}
	var rounds []Round
	for _, r := range st.Rounds {
		if r.Sent && r.Date == date && r.Channel == grp.Channel && r.ChatID == grp.ChatID {
			rounds = append(rounds, r)
		}
	}
	prev := st.Reported[k]
	st.Reported[k] = date
	people := Tally(rounds)
	if len(rounds) > 0 {
		st.Days = append(st.Days, Day{Date: date, Channel: grp.Channel, ChatID: grp.ChatID, Group: grp.Name, People: people})
	}
	if err := g.saveLocked(ctx); err != nil {
		st.Reported[k] = prev
		if len(rounds) > 0 {
			st.Days = st.Days[:len(st.Days)-1]
		}
		g.mu.Unlock()
		slog.Warn("careask: cannot save the state", "error", err)
		return
	}
	g.mu.Unlock()
	if len(rounds) == 0 {
		return
	}
	if err := g.Post(ctx, grp, g.dayText(rounds, people), nil); err != nil {
		slog.Warn("careask: the day's round-up was not posted", "group", grp.Name, "error", err)
	}
	private := g.reportText(grp, date, rounds, people)
	for _, to := range g.ReportTo {
		if err := g.SendPerson(ctx, to, private); err != nil {
			slog.Warn("careask: the day's table was not delivered", "to", to, "error", err)
		}
	}
	slog.Info("careask: day rounded up", "group", grp.Name, "rounds", len(rounds))
}

// --- the process's game ---

var active atomic.Pointer[Game]

// SetActive installs the game for this process.
func SetActive(g *Game) { active.Store(g) }

// Active returns the game for this process, or nil when it is not wired.
func Active() *Game { return active.Load() }

// Route asks this process's game about a message; see Game.Route.
func Route(ctx context.Context, channel, chatID, senderID string, group, addressed bool, body string) (string, bool) {
	return Active().Route(ctx, channel, chatID, senderID, group, addressed, body)
}
