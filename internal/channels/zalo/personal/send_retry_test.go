package personal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
)

// fakeSendServer answers Zalo send endpoints; `respond` picks the inner error
// code for each request path, in order of arrival.
type fakeSendServer struct {
	mu     sync.Mutex
	paths  []string
	params []map[string]any // decrypted `params` of each form-encoded request
	groups []string         // group IDs this fake account belongs to
}

// sendPaths returns the requests that actually sent a message, leaving out
// the group-listing lookups.
func (f *fakeSendServer) sendPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range f.paths {
		if !strings.Contains(p, "/getlg/") && !strings.Contains(p, "/getmg") {
			out = append(out, p)
		}
	}
	return out
}

func newFakeSendServer(t *testing.T, respond func(n int, path string) int) (*fakeSendServer, *protocol.Session) {
	t.Helper()
	key := []byte("0123456789abcdef")
	f := &fakeSendServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var decoded map[string]any
		if err := r.ParseForm(); err == nil {
			if enc := r.PostForm.Get("params"); enc != "" {
				if plain, err := protocol.DecodeAESCBC(key, enc); err == nil {
					_ = json.Unmarshal(plain, &decoded)
				}
			}
		}
		f.mu.Lock()
		n := len(f.paths)
		f.paths = append(f.paths, r.URL.Path)
		f.params = append(f.params, decoded)
		f.mu.Unlock()
		var data any = map[string]any{"msgId": 1}
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/group/getlg/v4"):
			ver := map[string]string{}
			for _, g := range f.groups {
				ver[g] = "1"
			}
			data = map[string]any{"gridVerMap": ver}
		case strings.HasSuffix(r.URL.Path, "/api/group/getmg-v2"):
			info := map[string]any{}
			for _, g := range f.groups {
				info[g] = map[string]any{"name": "Nhóm " + g, "totalMember": 3}
			}
			data = map[string]any{"gridInfoMap": info}
		}
		inner, _ := json.Marshal(map[string]any{"error_code": respond(n, r.URL.Path), "data": data})
		enc, _ := protocol.EncodeAESCBC(key, string(inner), false)
		_ = json.NewEncoder(w).Encode(map[string]any{"error_code": 0, "data": enc})
	}))
	t.Cleanup(srv.Close)

	sess := protocol.NewSession()
	sess.UID = "me"
	sess.IMEI = "imei"
	sess.SecretKey = base64.StdEncoding.EncodeToString(key)
	sess.LoginInfo = &protocol.LoginInfo{}
	raw, _ := json.Marshal(map[string][]string{"chat": {srv.URL}, "group": {srv.URL}, "reaction": {srv.URL}, "group_poll": {srv.URL}})
	if err := json.Unmarshal(raw, &sess.LoginInfo.ZpwServiceMapV3); err != nil {
		t.Fatal(err)
	}
	return f, sess
}

func fastBackoff(t *testing.T) {
	t.Helper()
	old := notDeliveredBackoff
	notDeliveredBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { notDeliveredBackoff = old })
}

func TestSendTextWithRetry_ResendsAfter127(t *testing.T) {
	fastBackoff(t)
	f, sess := newFakeSendServer(t, func(n int, _ string) int {
		if n == 0 {
			return protocol.ErrCodeSendTooFast
		}
		return 0
	})
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	if err := ch.sendTextWithRetry(context.Background(), sess, "u1", protocol.ThreadTypeUser, "hi", protocol.SendOptions{}); err != nil {
		t.Fatalf("127 then success should succeed: %v", err)
	}
	if len(f.paths) != 2 {
		t.Errorf("want 2 attempts, got %d", len(f.paths))
	}
}

func TestSendTextWithRetry_GivesUpAfterBackoffExhausted(t *testing.T) {
	fastBackoff(t)
	f, sess := newFakeSendServer(t, func(int, string) int { return protocol.ErrCodeSendTooFast })
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	err := ch.sendTextWithRetry(context.Background(), sess, "u1", protocol.ThreadTypeUser, "hi", protocol.SendOptions{})
	if protocol.ErrorCode(err) != protocol.ErrCodeSendTooFast {
		t.Fatalf("want error 127, got %v", err)
	}
	if want := 1 + len(notDeliveredBackoff); len(f.paths) != want {
		t.Errorf("want %d attempts, got %d", want, len(f.paths))
	}
}

func TestSendTextWithRetry_OtherErrorsAreNotResent(t *testing.T) {
	fastBackoff(t)
	f, sess := newFakeSendServer(t, func(int, string) int { return protocol.ErrCodeStrangerBlocked })
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	err := ch.sendTextWithRetry(context.Background(), sess, "u1", protocol.ThreadTypeUser, "hi", protocol.SendOptions{})
	if protocol.ErrorCode(err) != protocol.ErrCodeStrangerBlocked {
		t.Fatalf("want error 122, got %v", err)
	}
	if len(f.paths) != 1 {
		t.Errorf("a non-127 error must not be resent (risk of duplicates); got %d attempts", len(f.paths))
	}
}

func TestSendTextWithRetry_QuoteFailureFallsBackToPlain(t *testing.T) {
	fastBackoff(t)
	f, sess := newFakeSendServer(t, func(_ int, path string) int {
		if path == "/api/group/quote" {
			return protocol.ErrCodeInvalidParams
		}
		return 0
	})
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	quote := cachedText("1", "u1", "g1")
	if err := ch.sendTextWithRetry(context.Background(), sess, "g1", protocol.ThreadTypeGroup, "reply", protocol.SendOptions{Quote: &quote}); err != nil {
		t.Fatalf("a failed quote must fall back to a plain send: %v", err)
	}
	if len(f.paths) != 2 || f.paths[0] != "/api/group/quote" || f.paths[1] != "/api/group/sendmsg" {
		t.Errorf("paths = %v", f.paths)
	}
}

func TestSendTextWithRetry_StyleRejectionFallsBackToPlain(t *testing.T) {
	fastBackoff(t)
	n := 0
	f, sess := newFakeSendServer(t, func(i int, _ string) int {
		n = i
		if i == 0 {
			return protocol.ErrCodeInvalidParams
		}
		return 0
	})
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	opts := protocol.SendOptions{Styles: []protocol.TextStyle{{Start: 0, Len: 2, St: protocol.StyleBold}}}
	if err := ch.sendTextWithRetry(context.Background(), sess, "u1", protocol.ThreadTypeUser, "hi there", opts); err != nil {
		t.Fatalf("a rejected styled send must fall back to plain text: %v", err)
	}
	if len(f.paths) != 2 || n != 1 {
		t.Errorf("want 2 attempts, got %d", len(f.paths))
	}
}

// The message tool labels the DESTINATION as a group whenever the request came
// from a group chat, so a message sent from a group to a person arrives
// claiming the person's uid is a group. It must still go out as a direct
// message, and the uid must never be remembered as a group.
func TestSend_GroupClaimOnAPersonIsVerifiedAgainstZalo(t *testing.T) {
	f, sess := newFakeSendServer(t, func(int, string) int { return 0 })
	f.groups = []string{"g1"}
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	ch.sess = sess
	ch.SetRunning(true)
	ctx := context.Background()

	// From group g1 to person u9: metadata wrongly claims u9 is a group.
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "u9", Content: "chào chị", Metadata: map[string]string{"group_id": "u9"}}); err != nil {
		t.Fatal(err)
	}
	// Same claim again: answered from memory, no second listing.
	lookups := len(f.paths) - len(f.sendPaths())
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "u9", Content: "tin nữa", Metadata: map[string]string{"group_id": "u9"}}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.paths) - len(f.sendPaths()); got != lookups {
		t.Errorf("a known person must not trigger another group listing (%d → %d lookups)", lookups, got)
	}
	// A later plain reply to that person.
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "u9", Content: "em đây"}); err != nil {
		t.Fatal(err)
	}
	// A real group, claimed and confirmed by Zalo.
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "g1", Content: "chào nhóm", Metadata: map[string]string{"group_id": "g1"}}); err != nil {
		t.Fatal(err)
	}
	// Once known as a group it stays one, even without metadata.
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "g1", Content: "tin nữa"}); err != nil {
		t.Fatal(err)
	}
	// Metadata naming a different chat (origin group) proves nothing about the target.
	if err := ch.Send(ctx, bus.OutboundMessage{ChatID: "u7", Content: "chào anh", Metadata: map[string]string{"group_id": "g1"}}); err != nil {
		t.Fatal(err)
	}

	want := []string{"/api/message/sms", "/api/message/sms", "/api/message/sms", "/api/group/sendmsg", "/api/group/sendmsg", "/api/message/sms"}
	got := f.sendPaths()
	if len(got) != len(want) {
		t.Fatalf("send requests = %v", got)
	}
	for i, p := range want {
		if got[i] != p {
			t.Errorf("send %d went to %s, want %s", i, got[i], p)
		}
	}
	if ch.IsGroupApproved("u9") || ch.IsGroupApproved("u7") {
		t.Error("a person's id must never be cached as a group")
	}
}

// A person who has sent a direct message is known to be a person: no lookup.
func TestSend_SenderOfDirectMessageIsNeverTreatedAsGroup(t *testing.T) {
	f, sess := newFakeSendServer(t, func(int, string) int { return 0 })
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	ch.sess = sess
	ch.SetRunning(true)
	ch.knownUsers.Store("u5", struct{}{})
	if err := ch.Send(context.Background(), bus.OutboundMessage{ChatID: "u5", Content: "chào", Metadata: map[string]string{"group_id": "u5"}}); err != nil {
		t.Fatal(err)
	}
	if len(f.paths) != 1 || f.paths[0] != "/api/message/sms" {
		t.Errorf("requests = %v, want a single direct send", f.paths)
	}
}
