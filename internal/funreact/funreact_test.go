package funreact

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// The rType Ant CRM sends for each reaction in the company's list
// (2026-11-23). The channel derives rType from the icon, so every icon must
// hash to exactly these numbers; a typed-over bold letter or an NFD accent
// would not.
var antCRMTypes = map[string]int{
	"chiu_dam": 235614327, "show_dam": 1420721721, "vip_dam": 1913043235, "sao_do": 2031645142,
	"chiu": 1006107101, "em_nghe": 864980949, "da": 298193949, "hoi_gian": 1833092,
	"chao": 2102996, "hi": 2337, "hoi": 9727677, "hong_ne": 2023975979, "ko": 3560,
	"riu": 112926, "cham_hoi": 1063,
}

func TestBuiltinMatchesAntCRMTypes(t *testing.T) {
	if len(Builtin) != len(antCRMTypes) {
		t.Fatalf("builtin has %d reactions, Ant CRM's list %d", len(Builtin), len(antCRMTypes))
	}
	for _, r := range Builtin {
		want, ok := antCRMTypes[r.Key]
		if !ok {
			t.Errorf("%s: not in Ant CRM's list", r.Key)
			continue
		}
		if got := protocol.ReactionType(r.Icon); got != want {
			t.Errorf("%s (%q): rType %d, Ant CRM sends %d", r.Key, r.Icon, got, want)
		}
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]Level{"ít": LevelLow, "it": LevelLow, "Vừa": LevelMedium, "vua": LevelMedium, "NHIỀU": LevelHigh, "nhieu": LevelHigh, "high": LevelHigh}
	for in, want := range cases {
		if got, ok := ParseLevel(in); !ok || got != want {
			t.Errorf("ParseLevel(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := ParseLevel("tám"); ok {
		t.Error("a group name read as a level")
	}
}

// always / never stand in for the dice.
type fixed float64

func (f fixed) Float64() float64 { return float64(f) }
func (fixed) IntN(int) int       { return 0 }

func at(h, m int) time.Time { return time.Date(2026, 11, 23, h, m, 0, 0, time.Local) }

func TestGateSpacesReactionsOut(t *testing.T) {
	g := NewGate()
	pace := LevelHigh.Pace() // 5 min between, 30 min per person, 20 a day
	yes := fixed(0)

	if !g.Allow(at(11, 0), "grp", "a", pace, false, yes) {
		t.Fatal("first message in the morning should be allowed")
	}
	if g.Allow(at(11, 2), "grp", "b", pace, false, yes) {
		t.Error("allowed within the group gap")
	}
	if !g.Allow(at(11, 6), "grp", "b", pace, false, yes) {
		t.Error("refused after the group gap")
	}
	if g.Allow(at(11, 20), "grp", "a", pace, false, yes) {
		t.Error("same person again within 30 minutes")
	}
	if !g.Allow(at(11, 31), "grp", "a", pace, false, yes) {
		t.Error("same person refused after 30 minutes")
	}
	if !g.Allow(at(11, 2), "other", "a", pace, false, yes) {
		t.Error("one group's gap held another group back")
	}
	if g.Allow(at(23, 30), "grp", "c", pace, false, yes) || g.Allow(at(6, 59), "grp", "c", pace, false, yes) {
		t.Error("reacted at night")
	}
	if g.Allow(at(12, 0), "grp", "d", pace, false, fixed(0.99)) {
		t.Error("allowed though the dice said no")
	}
}

func TestGateDailyCapAndImages(t *testing.T) {
	g := NewGate()
	pace := Pace{Chance: 0.3, GroupGap: time.Minute, PersonGap: time.Minute, PerDay: 2}
	if !g.Allow(at(9, 0), "grp", "a", pace, false, fixed(0)) || !g.Allow(at(9, 5), "grp", "b", pace, false, fixed(0)) {
		t.Fatal("first two refused")
	}
	if g.Allow(at(9, 10), "grp", "c", pace, false, fixed(0)) {
		t.Error("third reaction of the day allowed past a cap of 2")
	}
	next := at(9, 10).Add(24 * time.Hour)
	if !g.Allow(next, "grp", "c", pace, false, fixed(0)) {
		t.Error("cap not reset the next day")
	}
	// A photo doubles the chance: 0.5 misses at 0.3 but hits at 0.6.
	g2 := NewGate()
	if g2.Allow(at(9, 0), "grp", "a", pace, false, fixed(0.5)) {
		t.Error("plain message hit at 0.5 with a 0.3 chance")
	}
	if !g2.Allow(at(9, 0), "grp", "a", pace, true, fixed(0.5)) {
		t.Error("photo missed at 0.5 with a doubled 0.6 chance")
	}
}

func kindsPicked(t *testing.T, text string, image, owner bool) map[Kind]int {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	out := map[Kind]int{}
	for range 400 {
		x, ok := Pick(text, image, owner, Builtin, r)
		if !ok {
			t.Fatalf("nothing picked for %q", text)
		}
		out[x.Kind]++
		if owner && !x.Safe {
			t.Fatalf("owner's %q got the teasing %q", text, x.Icon)
		}
	}
	return out
}

func TestPickFollowsTheMessage(t *testing.T) {
	cases := []struct {
		text    string
		image   bool
		allowed []Kind
	}{
		{"mệt quá trời luôn", false, []Kind{KindAck}},
		{"", true, []Kind{KindPraise, KindAck}},
		{"chốt đơn rồi nha cả nhà", false, []Kind{KindPraise, KindAck}},
		{"trưa nay ai ăn cơm gà không", false, []Kind{KindAsk, KindTease}},
		{"chào cả nhà", false, []Kind{KindGreet, KindAck}},
		{"ok em", false, []Kind{KindAck, KindTease}},
		{"bình thường thôi, để mai tính", false, []Kind{KindAck, KindPraise, KindAsk, KindTease}},
	}
	for _, c := range cases {
		got := kindsPicked(t, c.text, c.image, false)
		for k := range got {
			ok := false
			for _, a := range c.allowed {
				ok = ok || a == k
			}
			if !ok {
				t.Errorf("%q: picked a %q reaction, expected only %v", c.text, k, c.allowed)
			}
		}
	}
	if got := kindsPicked(t, "mệt quá trời luôn", false, false); got[KindAck] != 400 {
		t.Errorf("somebody down got %v", got)
	}
	for _, text := range []string{"ai đặt cơm chưa?", "chào cả nhà", "chốt", "mai họp 9h", "mệt quá"} {
		kindsPicked(t, text, false, true) // fails on any unsafe pick
	}
}

func TestTableFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fun-reactions.json")
	defer Setup(nil, nil, "")

	Setup(nil, nil, path)
	if got := Table(); len(got) != len(Builtin) {
		t.Fatalf("no file: %d reactions, want the built-in %d", len(got), len(Builtin))
	}
	// Ant CRM's own format, one known key and one new one.
	os.WriteFile(path, []byte(`[{"key":"da","rIcon":"Dạ 💗","rType":298193949,"source":6},{"key":"moi","rIcon":"🍜","rType":1,"source":6}]`), 0o600)
	got := Table()
	if len(got) != 2 || got[0].Kind != KindAck || !got[0].Safe || got[1].Kind != KindOther || got[1].Safe {
		t.Fatalf("file read as %+v", got)
	}
	os.WriteFile(path, []byte(`not json`), 0o600)
	if got := Table(); len(got) != len(Builtin) {
		t.Errorf("broken file: %d reactions, want the built-in list", len(got))
	}
}

type memKV map[string]string

func (m memKV) Get(_ context.Context, k string) (string, error) { return m[k], nil }
func (m memKV) Set(_ context.Context, k, v string) error        { m[k] = v; return nil }

func TestStoreSwitches(t *testing.T) {
	ctx := context.Background()
	kv := memKV{}
	s := NewStore(kv)
	g := Group{Channel: "zl", ChatID: "1", Name: "Tám", Level: LevelHigh, By: "HS0001", Since: at(10, 0)}

	if ch, err := s.Set(ctx, g, true); err != nil || ch != TurnedOn {
		t.Fatalf("turn on: %v %v", ch, err)
	}
	if ch, _ := s.Set(ctx, g, true); ch != Unchanged {
		t.Errorf("same level again: %v", ch)
	}
	g2 := g
	g2.Level, g2.Since = LevelLow, at(12, 0)
	if ch, _ := s.Set(ctx, g2, true); ch != LevelChanged {
		t.Errorf("new level: %v", ch)
	}
	// A fresh store reads back what was written.
	got, ok := NewStore(kv).Get(ctx, "zl", "1")
	if !ok || got.Level != LevelLow || !got.Since.Equal(at(10, 0)) {
		t.Errorf("read back %+v %v", got, ok)
	}
	if ch, _ := s.Set(ctx, g, false); ch != TurnedOff {
		t.Errorf("turn off: %v", ch)
	}
	if _, ok := NewStore(kv).Get(ctx, "zl", "1"); ok {
		t.Error("still on after turning off")
	}
	var nilStore *Store
	if _, ok := nilStore.Get(ctx, "zl", "1"); ok {
		t.Error("nil store reported on")
	}
}
