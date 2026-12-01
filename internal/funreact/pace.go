package funreact

import (
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

// Level is how lively the bot is in a group.
type Level string

const (
	LevelLow    Level = "it"
	LevelMedium Level = "vua"
	LevelHigh   Level = "nhieu"
)

func (l Level) Valid() bool { return l == LevelLow || l == LevelMedium || l == LevelHigh }

// ParseLevel reads a level as people type it: "ít", "vừa", "nhiều", with or
// without accents, or in English.
func ParseLevel(word string) (Level, bool) {
	switch strings.TrimSpace(motivation.Fold(word)) {
	case "it", "low", "thua":
		return LevelLow, true
	case "vua", "medium", "mid", "trung binh":
		return LevelMedium, true
	case "nhieu", "high", "day":
		return LevelHigh, true
	}
	return "", false
}

// Pace is how often a level lets the bot react.
//
// The numbers were set against a real week of the company's chat group
// (2026-11-17…23: ~30–45 messages on a busy day, in 7–9 bursts of ~5
// messages from 2–4 people). Simulated on those timestamps, "vừa" reacts
// 2–5 times a day and "nhiều" 2–8: about once per burst of chatter, never on
// every message. A reaction that comes rarely is a joke; one that comes on
// everything is noise, and an account that reacts too fast looks like a bot
// to Zalo too.
type Pace struct {
	Chance    float64       // of reacting to one eligible message
	GroupGap  time.Duration // least time between two reactions in a group
	PersonGap time.Duration // least time between two reactions to one person
	PerDay    int           // most reactions in a group per day
}

func (l Level) Pace() Pace {
	switch l {
	case LevelLow:
		return Pace{Chance: 0.10, GroupGap: 30 * time.Minute, PersonGap: time.Hour, PerDay: 5}
	case LevelHigh:
		return Pace{Chance: 0.35, GroupGap: 5 * time.Minute, PersonGap: 30 * time.Minute, PerDay: 20}
	default:
		return Pace{Chance: 0.20, GroupGap: 15 * time.Minute, PersonGap: time.Hour, PerDay: 10}
	}
}

// A photo is the likeliest thing in the chat to deserve a "𝗦𝗛𝗢𝗪": its
// chance is doubled, up to this.
const imageChanceCap = 0.7

// Awake reports whether the bot reacts at this hour (local time): not before
// 07:00, not from 23:00.
func Awake(t time.Time) bool {
	h := t.Hour()
	return h >= 7 && h < 23
}

// Rand is the randomness the decisions need; *rand.Rand satisfies it, and
// tests pass a seeded one.
type Rand interface {
	Float64() float64
	IntN(n int) int
}

type globalRand struct{}

func (globalRand) Float64() float64 { return rand.Float64() }
func (globalRand) IntN(n int) int   { return rand.IntN(n) }

// DefaultRand draws from the process-wide source.
var DefaultRand Rand = globalRand{}

// Delay is how long to wait before reacting: a person reads the message
// first.
func Delay(r Rand) time.Duration {
	return 5*time.Second + time.Duration(r.IntN(26))*time.Second
}

// Gate keeps each group's recent reactions and decides whether one more is
// due. A "yes" is booked at once, so messages arriving while the reaction
// waits out its delay do not also win.
type Gate struct {
	mu     sync.Mutex
	groups map[string]*groupState
}

type groupState struct {
	last     time.Time
	day      string
	count    int
	byPerson map[string]time.Time
}

func NewGate() *Gate { return &Gate{groups: map[string]*groupState{}} }

// Allow decides whether a message from sender in group gets a reaction.
func (g *Gate) Allow(now time.Time, group, sender string, pace Pace, image bool, r Rand) bool {
	if !Awake(now) || group == "" || sender == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.groups[group]
	if st == nil {
		st = &groupState{byPerson: map[string]time.Time{}}
		g.groups[group] = st
	}
	if day := now.Format("2006-01-02"); st.day != day {
		st.day, st.count = day, 0
	}
	if st.count >= pace.PerDay {
		return false
	}
	if !st.last.IsZero() && now.Sub(st.last) < pace.GroupGap {
		return false
	}
	if at, ok := st.byPerson[sender]; ok && now.Sub(at) < pace.PersonGap {
		return false
	}
	chance := pace.Chance
	if image {
		chance = min(chance*2, imageChanceCap)
	}
	if r.Float64() >= chance {
		return false
	}
	st.last = now
	st.count++
	for who, at := range st.byPerson {
		if now.Sub(at) >= 2*time.Hour {
			delete(st.byPerson, who)
		}
	}
	st.byPerson[sender] = now
	return true
}
