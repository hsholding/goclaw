package motivation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *memKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[key]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (k *memKV) Set(_ context.Context, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = value
	return nil
}

var group = Group{Channel: "zl", ChatID: "g1", Name: "Phòng Kinh Doanh"}

// Off until switched on, and the switch survives a restart.
func TestAGroupIsOffUntilSwitchedOn(t *testing.T) {
	kv := &memKV{}
	s := NewStore(kv)
	ctx := context.Background()
	if s.Enabled(ctx, "zl", "g1") {
		t.Fatal("on before anybody switched it on")
	}
	if changed, err := s.Set(ctx, group, true); err != nil || !changed {
		t.Fatalf("switching on: changed=%v err=%v", changed, err)
	}
	if changed, _ := s.Set(ctx, group, true); changed {
		t.Error("switching on twice reported a change")
	}
	if !NewStore(kv).Enabled(ctx, "zl", "g1") || NewStore(kv).Enabled(ctx, "zl", "g2") {
		t.Error("a fresh store does not see exactly the group that was switched on")
	}
	s.Set(ctx, group, false)
	if NewStore(kv).Enabled(ctx, "zl", "g1") {
		t.Error("still on after being switched off")
	}
	// No store at all is "off", not a crash.
	if On(ctx, "zl", "g1") {
		t.Error("on with no store installed")
	}
}

// The sieve catches a sigh and lets ordinary talk, and long text, through.
func TestWhatSoundsDown(t *testing.T) {
	for text, want := range map[string]bool{
		"Mệt quá mọi người ơi": true,
		"met qua":              true,
		"hôm nay bị khách từ chối 3 lần liền": true,
		"Stress.":                    true,
		"chanh dây giá bao nhiêu":    false,
		"khách chốt rồi nha":         false,
		"anh Chân gửi hợp đồng chưa": false,
		"mai họp 9h":                 false,
	} {
		if got := SoundsDown(text); got != want {
			t.Errorf("SoundsDown(%q) = %v, want %v", text, got, want)
		}
	}
	long := "Báo cáo tuần: " + string(make([]rune, 300)) + " stress"
	if SoundsDown(long) {
		t.Error("a long report was read as a sigh")
	}
}

type harness struct {
	w      *Watcher
	spoken []string
	last   time.Time
	claims map[string]bool
	clock  time.Time
}

func newHarness(t *testing.T, on bool) *harness {
	t.Helper()
	zone := time.FixedZone("ICT", 7*3600)
	h := &harness{claims: map[string]bool{}}
	store := NewStore(&memKV{})
	if on {
		g := group
		g.Since = time.Date(2026, 11, 19, 8, 0, 0, 0, zone)
		store.Set(context.Background(), g, true)
	}
	w := NewWatcher(store, zone)
	w.started = time.Date(2026, 11, 20, 6, 0, 0, 0, zone)
	w.now = func() time.Time { return h.clock }
	w.pick = func(int) int { return 0 }
	w.LastActivity = func(string, string) (time.Time, bool) { return h.last, !h.last.IsZero() }
	w.Staff = func(context.Context, Group) ([]Member, error) {
		return []Member{{PersonCode: "HS0009", Name: "Thảo", AccountID: "u9", AccountName: "Thảo Tạ"},
			{PersonCode: "HS0011", Name: "Huy", AccountID: "u11", AccountName: "Huy Nguyễn"}}, nil
	}
	w.Speak = func(_ context.Context, g Group, kind string, who *Member) error {
		s := kind
		if who != nil {
			s += ":" + who.PersonCode
		}
		h.spoken = append(h.spoken, s)
		return nil
	}
	w.Claim = func(_ context.Context, key, _ string) (bool, error) {
		if h.claims[key] {
			return false, nil
		}
		h.claims[key] = true
		return true, nil
	}
	w.Release = func(_ context.Context, key string) error { delete(h.claims, key); return nil }
	h.w = w
	return h
}

func (h *harness) at(clock string) {
	tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-20 "+clock, h.w.Zone)
	h.clock = tm
	h.w.Sweep(context.Background())
}

func (h *harness) wrote(clock string) {
	h.last, _ = time.ParseInLocation("2006-01-02 15:04", "2026-11-20 "+clock, h.w.Zone)
}

// A group nobody switched on is never spoken in.
func TestAGroupThatIsOffHearsNothing(t *testing.T) {
	h := newHarness(t, false)
	h.wrote("08:00")
	for _, c := range []string{"07:35", "11:30", "15:00"} {
		h.at(c)
	}
	if len(h.spoken) != 0 {
		t.Errorf("spoke in a group that is off: %v", h.spoken)
	}
}

// One greeting a morning, however often the watcher looks.
func TestTheMorningGreetingGoesOutOnce(t *testing.T) {
	h := newHarness(t, true)
	h.wrote("07:00")
	h.at("07:35")
	h.at("07:40")
	h.at("08:20")
	if len(h.spoken) != 1 || h.spoken[0] != KindMorning {
		t.Errorf("want one greeting, got %v", h.spoken)
	}
}

// It speaks once into a silence of two to three hours, and not again until
// somebody has written.
func TestItSpeaksOnceIntoASilence(t *testing.T) {
	h := newHarness(t, true)
	h.claims["motivation:morning:zl:g1:2026-11-20"] = true
	h.wrote("09:00")
	h.at("10:30") // an hour and a half: not yet
	if len(h.spoken) != 0 {
		t.Fatalf("spoke after 90 minutes: %v", h.spoken)
	}
	h.at("12:05") // past three hours: certainly by now
	h.at("12:10")
	h.at("14:30") // still the same silence
	if len(h.spoken) != 1 || h.spoken[0] != "quiet:HS0009" {
		t.Fatalf("want one nudge to one person, got %v", h.spoken)
	}
	h.wrote("14:40")
	h.at("17:45")
	if len(h.spoken) != 2 {
		t.Fatalf("a new silence did not earn a new nudge: %v", h.spoken)
	}
	// Not the same person twice running.
	if h.spoken[1] != "quiet:HS0011" {
		t.Errorf("the same person was picked twice in a row: %v", h.spoken)
	}
}

// Night is left alone, and so is a day that has had its share.
func TestItKeepsToDaytimeAndToADailyShare(t *testing.T) {
	h := newHarness(t, true)
	h.claims["motivation:morning:zl:g1:2026-11-20"] = true
	h.wrote("18:30")
	h.at("21:40")
	h.at("23:00")
	if len(h.spoken) != 0 {
		t.Fatalf("spoke at night: %v", h.spoken)
	}
	h2 := newHarness(t, true)
	h2.w.DailyMax = 1
	h2.wrote("08:00")
	h2.at("11:05")
	h2.wrote("11:10")
	h2.at("14:15")
	n := 0
	for _, s := range h2.spoken {
		if s != KindMorning {
			n++
		}
	}
	if n != 1 {
		t.Errorf("want the day's share of 1, got %d: %v", n, h2.spoken)
	}
}

// A restart is not a silence: the count starts again from start-up.
func TestARestartIsNotASilence(t *testing.T) {
	h := newHarness(t, true)
	h.claims["motivation:morning:zl:g1:2026-11-20"] = true
	h.w.started = time.Date(2026, 11, 20, 13, 0, 0, 0, h.w.Zone)
	h.at("13:10") // nothing seen yet, ten minutes after starting
	h.at("14:30")
	if len(h.spoken) != 0 {
		t.Errorf("spoke within two hours of starting up: %v", h.spoken)
	}
	h.at("16:05")
	if len(h.spoken) != 1 {
		t.Errorf("three hours after start-up with nothing said, it should speak: %v", h.spoken)
	}
}
