package motivation

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

// Member is one member of staff in a group, with the single account to tag
// them by. Somebody with three Zalo accounts in the group is still one
// person, and is tagged once, on one of them.
type Member struct {
	PersonCode  string
	Name        string // the person's name in the company directory
	AccountID   string // the Zalo account to tag
	AccountName string // that account's display name, as Zalo shows it
}

// Kinds of message the watcher asks for.
const (
	KindMorning = "morning"
	KindQuiet   = "quiet"
)

// Watcher decides when the bot should speak up in a group, and to whom.
//
// It speaks at two moments: once each morning, and when a group has been
// silent for a while during the day. The second needs restraint more than
// cleverness — a bot that pipes up every couple of hours in a dead chat gets
// muted, and a muted bot motivates nobody. So it speaks once per silence
// (people have to have written again before it speaks again), only in
// daytime, and only so many times a day.
type Watcher struct {
	Store *Store
	// LastActivity is when a person last wrote in the chat. ok is false when
	// nothing has been seen since this process started.
	LastActivity func(channel, chatID string) (at time.Time, ok bool)
	// Staff lists the members of staff in a group, one account each.
	Staff func(ctx context.Context, g Group) ([]Member, error)
	// Speak hands the moment to the agent, which writes and posts.
	Speak func(ctx context.Context, g Group, kind string, who *Member) error
	// Claim records that something was said and reports whether this caller
	// was first; Release gives a claim back. Durable, so a restart neither
	// greets the group twice nor resets the day's count.
	Claim   func(ctx context.Context, key, label string) (bool, error)
	Release func(ctx context.Context, key string) error

	Zone *time.Location
	// Morning is when the greeting goes out; ActiveFrom..ActiveTo bounds the
	// hours it may speak up in a quiet group. Minutes past midnight.
	Morning, ActiveFrom, ActiveTo int
	// QuietMin..QuietMax is how long a group must be silent. Each silence
	// gets its own length in that range, so it does not arrive on the dot.
	QuietMin, QuietMax time.Duration
	// DailyMax caps how often it speaks up in one group in one day.
	DailyMax int
	Every    time.Duration

	now     func() time.Time
	pick    func(n int) int
	started time.Time

	mu      sync.Mutex
	spokeAt map[string]time.Time
	lastWho map[string]string
}

func NewWatcher(store *Store, zone *time.Location) *Watcher {
	return &Watcher{
		Store: store, Zone: zone,
		Morning: 7*60 + 30, ActiveFrom: 8 * 60, ActiveTo: 21 * 60,
		QuietMin: 2 * time.Hour, QuietMax: 3 * time.Hour,
		DailyMax: 3, Every: 5 * time.Minute,
		now: time.Now, pick: rand.IntN, started: time.Now(),
		spokeAt: map[string]time.Time{}, lastWho: map[string]string{},
	}
}

// Run watches until ctx is done.
func (w *Watcher) Run(ctx context.Context) {
	if w.Store == nil || w.LastActivity == nil || w.Staff == nil || w.Speak == nil || w.Claim == nil {
		slog.Info("motivation: not configured, the watcher is off")
		return
	}
	slog.Info("motivation watcher started", "morning", clock(w.Morning),
		"active", clock(w.ActiveFrom)+"-"+clock(w.ActiveTo), "quiet", w.QuietMin.String()+"-"+w.QuietMax.String(), "daily_max", w.DailyMax)
	t := time.NewTicker(w.Every)
	defer t.Stop()
	for {
		w.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep does one pass over the groups the feature is on for.
func (w *Watcher) Sweep(ctx context.Context) {
	groups, err := w.Store.List(ctx)
	if err != nil {
		slog.Warn("motivation: cannot read which groups are on", "error", err)
		return
	}
	now := w.now().In(w.Zone)
	minute := now.Hour()*60 + now.Minute()
	date := now.Format("2006-01-02")
	for _, g := range groups {
		id := g.Channel + ":" + g.ChatID
		if minute >= w.Morning && minute < w.Morning+60 {
			w.morning(ctx, g, id, date)
		}
		if minute >= w.ActiveFrom && minute < w.ActiveTo {
			w.quiet(ctx, g, id, date, now)
		}
	}
}

func (w *Watcher) morning(ctx context.Context, g Group, id, date string) {
	key := fmt.Sprintf("motivation:morning:%s:%s", id, date)
	first, err := w.Claim(ctx, key, "motivation_morning")
	if err != nil || !first {
		return
	}
	if err := w.Speak(ctx, g, KindMorning, nil); err != nil {
		slog.Warn("motivation: could not greet the group", "group", g.Name, "error", err)
		w.giveBack(ctx, key)
		return
	}
	slog.Info("motivation: greeted the group", "group", g.Name)
}

func (w *Watcher) quiet(ctx context.Context, g Group, id, date string, now time.Time) {
	last, ok := w.LastActivity(g.Channel, g.ChatID)
	if !ok || last.Before(w.started) {
		// Nothing seen since start-up. Count the silence from then: a
		// restart is not evidence that the group has been quiet for hours.
		last = w.started
	}
	// The feature being switched on is not a silence either.
	if g.Since.After(last) {
		last = g.Since
	}
	if now.Sub(last) < w.quietFor(id, last) {
		return
	}
	w.mu.Lock()
	spoke := w.spokeAt[id]
	w.mu.Unlock()
	// Already spoke into this silence. Somebody has to write before it
	// speaks again.
	if !spoke.Before(last) {
		return
	}

	key := ""
	for n := 1; n <= w.DailyMax; n++ {
		k := fmt.Sprintf("motivation:quiet:%s:%s:%d", id, date, n)
		if first, err := w.Claim(ctx, k, "motivation_quiet"); err == nil && first {
			key = k
			break
		}
	}
	if key == "" {
		return // the day's share is used up
	}

	staff, err := w.Staff(ctx, g)
	if err != nil || len(staff) == 0 {
		// Nobody it is allowed to tag. Saying something to nobody in
		// particular is not what was asked for, so it stays quiet.
		slog.Info("motivation: nobody to tag in the group", "group", g.Name, "error", err)
		w.giveBack(ctx, key)
		w.markSpoke(id, now, "")
		return
	}
	who := w.choose(id, staff)
	if err := w.Speak(ctx, g, KindQuiet, &who); err != nil {
		slog.Warn("motivation: could not speak up", "group", g.Name, "error", err)
		w.giveBack(ctx, key)
		return
	}
	w.markSpoke(id, now, who.PersonCode)
	slog.Info("motivation: spoke up in a quiet group", "group", g.Name, "to", who.PersonCode, "quiet_for", now.Sub(last).Round(time.Minute))
}

// Now speaks up in a group straight away, because the owner asked to see it.
// It is the same thing the watcher does on its own — the person is drawn
// from the people actually in the group, and tagged for real — without the
// waiting and without counting against the day's share.
func (w *Watcher) Now(ctx context.Context, g Group) (Member, error) {
	if w.Staff == nil || w.Speak == nil {
		return Member{}, fmt.Errorf("the watcher is not running")
	}
	staff, err := w.Staff(ctx, g)
	if err != nil {
		return Member{}, err
	}
	if len(staff) == 0 {
		return Member{}, ErrNobodyToTag
	}
	id := g.Channel + ":" + g.ChatID
	who := w.choose(id, staff)
	if err := w.Speak(ctx, g, KindQuiet, &who); err != nil {
		return Member{}, err
	}
	w.markSpoke(id, w.now(), who.PersonCode)
	slog.Info("motivation: spoke up on request", "group", g.Name, "to", who.PersonCode)
	return who, nil
}

// ErrNobodyToTag means a group has no member of staff the bot can tag.
var ErrNobodyToTag = errors.New("no member of staff in this group can be tagged")

// quietFor is how long this particular silence has to last. It is fixed for
// a given silence — worked out from when it began — so the answer does not
// change between one look and the next.
func (w *Watcher) quietFor(id string, since time.Time) time.Duration {
	span := w.QuietMax - w.QuietMin
	if span <= 0 {
		return w.QuietMin
	}
	h := fnv.New32a()
	fmt.Fprintf(h, "%s|%d", id, since.Unix())
	return w.QuietMin + time.Duration(h.Sum32()%uint32(span/time.Minute))*time.Minute
}

// choose picks somebody at random, but not the person picked last time when
// there is anybody else — random with three people in a group otherwise
// lands on the same one twice in a row a third of the time.
func (w *Watcher) choose(id string, staff []Member) Member {
	w.mu.Lock()
	last := w.lastWho[id]
	w.mu.Unlock()
	pool := staff
	if len(staff) > 1 && last != "" {
		pool = make([]Member, 0, len(staff))
		for _, m := range staff {
			if m.PersonCode != last {
				pool = append(pool, m)
			}
		}
	}
	return pool[w.pick(len(pool))]
}

func (w *Watcher) markSpoke(id string, at time.Time, who string) {
	w.mu.Lock()
	w.spokeAt[id] = at
	if who != "" {
		w.lastWho[id] = who
	}
	w.mu.Unlock()
}

func (w *Watcher) giveBack(ctx context.Context, key string) {
	if w.Release == nil {
		return
	}
	if err := w.Release(ctx, key); err != nil {
		slog.Warn("motivation: could not give the claim back", "key", key, "error", err)
	}
}

func clock(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }
