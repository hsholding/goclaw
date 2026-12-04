package fbsales

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A private reply to a comment opens no Messenger window: until the person
// writes back nothing is chased and the page may not write.
func TestAPrivateReplyIsNotChasedUntilThePersonWrites(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "psid1", Source: "inbox"}
	sent := at("2026-12-05 10:00")
	r.OnPrivateReply(c, "111_222", "222_333", sent)
	if c.Source != "comment" || c.PostID != "111_222" || c.CommentID != "222_333" || !c.PrivateReplyAt.Equal(sent) {
		t.Fatalf("private reply recorded wrongly: %+v", c)
	}
	if r.Chasing(c) {
		t.Fatal("a commenter who has not written in Messenger must not be chased")
	}
	for _, h := range []time.Duration{0, 3 * time.Hour, 30 * time.Hour, 5 * 24 * time.Hour} {
		if next := r.NextChase(c, sent.Add(h)); !next.IsZero() {
			t.Fatalf("NextChase at +%v = %v, want none", h, next)
		}
	}
	if ok, _ := r.CanWrite(c, sent.Add(time.Minute)); ok {
		t.Fatal("Meta allows no message after the private reply until the person writes")
	}

	// The person writes back: a normal conversation that remembers its origin.
	back := sent.Add(time.Hour)
	if d := r.OnCustomer(c, "dạ cho em xin giá", back); d != AnswerNow {
		t.Fatalf("want AnswerNow, got %v", d)
	}
	if c.Source != "comment" || !r.Chasing(c) {
		t.Fatalf("after the person writes the conversation is chased as usual: %+v", c)
	}
	if next := r.NextChase(c, back); next.IsZero() {
		t.Fatal("want a chase once the person went quiet after writing")
	}
}

// An ad conversation keeps its origin when the person also comments.
func TestAPrivateReplyKeepsAnAdOrigin(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "p", Source: "ad", AdID: "9"}
	r.OnPrivateReply(c, "post", "cmt", at("2026-12-05 10:00"))
	if c.Source != "ad" {
		t.Fatalf("source = %q", c.Source)
	}
}

type mapKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *mapKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}
func (k *mapKV) Set(_ context.Context, key, v string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = v
	return nil
}
func (k *mapKV) Delete(_ context.Context, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}
func (k *mapKV) List(_ context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]string{}
	for a, b := range k.m {
		out[a] = b
	}
	return out, nil
}

// One private reply per comment, one per person per post a day.
func TestClaimComment(t *testing.T) {
	ctx := context.Background()
	kv := &mapKV{}
	s := NewStore(kv)
	t0 := at("2026-12-05 10:00")
	claim := func(cmt, user, post string, now time.Time) bool {
		t.Helper()
		ok, err := s.ClaimComment(ctx, "111", cmt, user, post, now, 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim("c1", "u1", "p1", t0) {
		t.Fatal("first comment should be claimed")
	}
	if claim("c1", "u2", "p2", t0) {
		t.Fatal("the same comment twice")
	}
	if claim("c2", "u1", "p1", t0.Add(time.Hour)) {
		t.Fatal("same person, same post within a day")
	}
	if !claim("c3", "u1", "p2", t0.Add(time.Hour)) {
		t.Fatal("same person on another post is fine")
	}
	if !claim("c4", "u2", "p1", t0.Add(time.Hour)) {
		t.Fatal("another person on the same post is fine")
	}
	if !claim("c5", "u1", "p1", t0.Add(25*time.Hour)) {
		t.Fatal("a day later the same person may get another")
	}
	if ok, _ := s.CommentClaimed(ctx, "111", "c1"); !ok {
		t.Fatal("c1 should read as claimed")
	}
	// Claims are not conversations, and old ones are pruned by List.
	list, err := s.List(ctx, "111", t0.Add(26*time.Hour))
	if err != nil || len(list) != 0 {
		t.Fatalf("List = %v, %v; claims must not show as conversations", list, err)
	}
	if _, err := s.List(ctx, "111", t0.Add(10*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(kv.m) != 0 {
		t.Fatalf("old claims not pruned: %v", kv.m)
	}
}
