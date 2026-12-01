package personal

import (
	"context"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
)

func cachedText(msgID, from, to string) protocol.TMessage {
	text := "hi"
	return protocol.TMessage{MsgID: msgID, CliMsgID: "c" + msgID, UIDFrom: from, IDTo: to, MsgType: "webchat",
		Content: protocol.Content{String: &text}}
}

func TestInboundCache_EvictsOldestAndTracksPending(t *testing.T) {
	c := newInboundCache(2)
	c.put("t1", protocol.ThreadTypeUser, cachedText("1", "t1", "me"))
	c.put("t1", protocol.ThreadTypeUser, cachedText("2", "t1", "me"))
	c.put("t2", protocol.ThreadTypeUser, cachedText("3", "t2", "me"))

	if _, ok := c.get("1"); ok {
		t.Error("oldest entry should be evicted")
	}
	if _, ok := c.get("3"); !ok {
		t.Error("newest entry missing")
	}
	got, ok := c.takePending("t1")
	if !ok || got.msg.MsgID != "2" {
		t.Errorf("pending for t1 = %+v %v, want latest message 2", got.msg, ok)
	}
	if _, ok := c.takePending("t1"); ok {
		t.Error("pending must be consumed by the first take")
	}
	c.forget("3")
	if _, ok := c.takePending("t2"); ok {
		t.Error("a recalled message must not stay pending")
	}
}

func TestTakeQuoteTarget_Modes(t *testing.T) {
	group := cachedText("10", "u1", "g1")
	dm := cachedText("11", "u1", "me")

	for _, tc := range []struct {
		mode      string
		wantGroup bool
		wantDM    bool
	}{{"", true, false}, {"group", true, false}, {"all", true, true}, {"off", false, false}} {
		ch := newTestChannel(t, config.ZaloPersonalConfig{QuoteReply: tc.mode})
		ch.msgCache.put("g1", protocol.ThreadTypeGroup, group)
		ch.msgCache.put("u1", protocol.ThreadTypeUser, dm)

		if got := ch.takeQuoteTarget("g1", "", protocol.ThreadTypeGroup) != nil; got != tc.wantGroup {
			t.Errorf("mode %q: group quote = %v, want %v", tc.mode, got, tc.wantGroup)
		}
		if got := ch.takeQuoteTarget("u1", "", protocol.ThreadTypeUser) != nil; got != tc.wantDM {
			t.Errorf("mode %q: DM quote = %v, want %v", tc.mode, got, tc.wantDM)
		}
		if ch.takeQuoteTarget("g1", "", protocol.ThreadTypeGroup) != nil {
			t.Errorf("mode %q: quote target must be one-shot", tc.mode)
		}
	}
}

func TestTakeQuoteTarget_SkipsStaleAndUnquotable(t *testing.T) {
	ch := newTestChannel(t, config.ZaloPersonalConfig{QuoteReply: "all"})

	ch.msgCache.put("g1", protocol.ThreadTypeGroup, cachedText("1", "u1", "g1"))
	ch.msgCache.mu.Lock()
	stale := ch.msgCache.byID["1"]
	stale.at = time.Now().Add(-quoteTargetMaxAge - time.Minute)
	ch.msgCache.byID["1"] = stale
	ch.msgCache.mu.Unlock()
	if ch.takeQuoteTarget("g1", "", protocol.ThreadTypeGroup) != nil {
		t.Error("a stale message must not be quoted")
	}

	poll := cachedText("2", "u1", "g1")
	poll.MsgType = "group.poll"
	ch.msgCache.put("g1", protocol.ThreadTypeGroup, poll)
	if ch.takeQuoteTarget("g1", "", protocol.ThreadTypeGroup) != nil {
		t.Error("a poll must not be quoted")
	}
}

func TestSendLimiter(t *testing.T) {
	l := newSendLimiter(2, time.Minute)
	now := time.Now()
	if l.reserve(now) != 0 || l.reserve(now) != 0 {
		t.Fatal("first two sends must pass immediately")
	}
	if wait := l.reserve(now.Add(time.Second)); wait <= 58*time.Second || wait > time.Minute {
		t.Errorf("third send should wait ~59s, got %v", wait)
	}
	if l.reserve(now.Add(61*time.Second)) != 0 {
		t.Error("a slot must free up once the window has passed")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	full := newSendLimiter(1, time.Hour)
	_ = full.Wait(context.Background())
	if err := full.Wait(ctx); err == nil {
		t.Error("Wait must return when the context is cancelled")
	}
	var none *sendLimiter
	if err := none.Wait(context.Background()); err != nil {
		t.Error("nil limiter must be a no-op")
	}
}

func TestDefaultsKeepExistingBehaviourOptIn(t *testing.T) {
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	if ch.reactionLevel() != "off" {
		t.Error("status reactions must be off by default")
	}
	if ch.quoteMode() != "group" || !ch.sendSeenEnabled() {
		t.Errorf("defaults: quote=%s seen=%v", ch.quoteMode(), ch.sendSeenEnabled())
	}
	off := false
	ch = newTestChannel(t, config.ZaloPersonalConfig{SendSeen: &off, QuoteReply: "off"})
	if ch.sendSeenEnabled() || ch.quoteMode() != "off" {
		t.Error("send_seen / quote_reply overrides not honoured")
	}
	// With reactions off, the hook must not touch the network or the cache.
	if err := ch.OnReactionEvent(context.Background(), "g1", "1", "thinking"); err != nil {
		t.Errorf("OnReactionEvent with level off: %v", err)
	}
}

func TestHandleEvent_UndoForgetsMessage(t *testing.T) {
	ch := newTestChannel(t, config.ZaloPersonalConfig{QuoteReply: "all"})
	ch.msgCache.put("g1", protocol.ThreadTypeGroup, cachedText("1", "u1", "g1"))
	ch.handleEvent(context.Background(), protocol.Event{Kind: protocol.EventUndo, ThreadID: "g1", MsgID: "1"})
	if ch.takeQuoteTarget("g1", "", protocol.ThreadTypeGroup) != nil {
		t.Error("a recalled message must not be quoted")
	}
}

func TestSendLimiterFromConfig(t *testing.T) {
	def := newSendLimiterFromConfig(config.ZaloPersonalConfig{})
	if def == nil || def.limit != sendBurstLimit || def.window != sendBurstWindow {
		t.Fatalf("default limiter = %+v", def)
	}
	custom := newSendLimiterFromConfig(config.ZaloPersonalConfig{RateLimitMax: 5, RateLimitWindowSec: 10})
	if custom.limit != 5 || custom.window != 10*time.Second {
		t.Errorf("custom limiter = %d per %v", custom.limit, custom.window)
	}
	off := false
	if newSendLimiterFromConfig(config.ZaloPersonalConfig{RateLimitEnabled: &off, RateLimitMax: 5}) != nil {
		t.Error("rate_limit_enabled=false must disable pacing")
	}
	huge := newSendLimiterFromConfig(config.ZaloPersonalConfig{RateLimitMax: 1 << 30, RateLimitWindowSec: 1 << 30})
	if huge.limit != maxSendBurstLimit || huge.window != maxSendBurstWindow {
		t.Errorf("limits not clamped: %d per %v", huge.limit, huge.window)
	}
}

func TestReactionEmoji(t *testing.T) {
	if got := newTestChannel(t, config.ZaloPersonalConfig{}).reactionEmoji(); got != protocol.ReactionLike {
		t.Errorf("default emoji = %q", got)
	}
	if got := newTestChannel(t, config.ZaloPersonalConfig{ReactionEmoji: "/-heart"}).reactionEmoji(); got != "/-heart" {
		t.Errorf("configured emoji = %q", got)
	}
	if got := newTestChannel(t, config.ZaloPersonalConfig{ReactionEmoji: ":)) "}).reactionEmoji(); got != ":))" {
		t.Errorf("emoji should be trimmed, got %q", got)
	}
	if got := newTestChannel(t, config.ZaloPersonalConfig{ReactionEmoji: "🦞"}).reactionEmoji(); got != "🦞" {
		t.Errorf("emoji reaction = %q", got)
	}
	if got := newTestChannel(t, config.ZaloPersonalConfig{ReactionEmoji: "not-an-emoji"}).reactionEmoji(); got != protocol.ReactionLike {
		t.Errorf("unknown emoji must fall back to like, got %q", got)
	}
}

// Two people write to a group while the first run is still going. Each reply
// must quote the message that started it, whatever order they arrive in.
func TestQuoteTargetFollowsReplyID(t *testing.T) {
	ch := &Channel{msgCache: newInboundCache(8)}
	first := protocol.TMessage{MsgID: "m1", CliMsgID: "c1", UIDFrom: "u1", MsgType: "webchat", Content: protocol.Content{String: new("first")}}
	second := protocol.TMessage{MsgID: "m2", CliMsgID: "c2", UIDFrom: "u2", MsgType: "webchat", Content: protocol.Content{String: new("second")}}
	ch.msgCache.put("g1", protocol.ThreadTypeGroup, first)
	ch.msgCache.put("g1", protocol.ThreadTypeGroup, second)

	got := ch.takeQuoteTarget("g1", "m1", protocol.ThreadTypeGroup)
	if got == nil || got.MsgID != "m1" {
		t.Fatalf("reply to m1 quoted %+v, want m1", got)
	}
	if ch.takeQuoteTarget("g1", "m1", protocol.ThreadTypeGroup) != nil {
		t.Fatal("second reply to m1 must not quote again")
	}
	got = ch.takeQuoteTarget("g1", "m2", protocol.ThreadTypeGroup)
	if got == nil || got.MsgID != "m2" {
		t.Fatalf("reply to m2 quoted %+v, want m2", got)
	}
	// A reply naming a message that is no longer cached quotes nothing rather
	// than falling back to whatever is latest in the thread.
	ch.msgCache.put("g1", protocol.ThreadTypeGroup, protocol.TMessage{MsgID: "m3", CliMsgID: "c3", UIDFrom: "u3", MsgType: "webchat", Content: protocol.Content{String: new("third")}})
	if ch.takeQuoteTarget("g1", "gone", protocol.ThreadTypeGroup) != nil {
		t.Fatal("unknown reply id must not quote the latest message")
	}
}

// Two sends are never closer than minGap, whatever the burst limit allows.
func TestSendLimiterMinGap(t *testing.T) {
	l := newSendLimiter(20, 30*time.Second)
	l.minGap = 1500 * time.Millisecond
	t0 := time.Date(2026, 11, 26, 8, 21, 36, 0, time.UTC)
	if w := l.reserve(t0); w != 0 {
		t.Fatalf("first send waited %v", w)
	}
	if w := l.reserve(t0.Add(100 * time.Millisecond)); w != 1400*time.Millisecond {
		t.Fatalf("second send 100ms later: wait %v, want 1.4s", w)
	}
	if w := l.reserve(t0.Add(1500 * time.Millisecond)); w != 0 {
		t.Fatalf("second send after the gap waited %v", w)
	}
	if def := newSendLimiterFromConfig(config.ZaloPersonalConfig{}); def.minGap != sendMinGap {
		t.Errorf("default limiter gap = %v, want %v", def.minGap, sendMinGap)
	}
}
