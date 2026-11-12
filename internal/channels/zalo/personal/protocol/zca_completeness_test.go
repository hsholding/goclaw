package protocol

import (
	"strings"
	"testing"
)

// TestAPIRegistry_Complete pins the size of the port: the 333 APIs of
// @softtynet/zca-js 2.3.12 across its 12 domains, plus the five extras of the
// Ant CRM fork (decodeGlobalId, resolveGlobalId, resolveIdentity in auth;
// getGroupMembersFull, getGroupInfoLegacy in group).
func TestAPIRegistry_Complete(t *testing.T) {
	want := map[string]int{
		"auth": 14 + 3, "chat": 52, "group": 46 + 2, "friend": 37, "profile": 22, "sync": 10,
		"zcloud": 16, "call": 30, "media": 8, "sticker": 24, "board": 38, "business": 36,
	}
	domains := APIDomains()
	total := 0
	for d, n := range want {
		if got := len(domains[d]); got != n {
			t.Errorf("domain %s: %d APIs registered, want %d", d, got, n)
		}
		total += n
	}
	if len(domains) != len(want) {
		t.Errorf("unexpected domains registered: %d, want %d", len(domains), len(want))
	}
	if got := len(APINames()); got != total || total != 338 {
		t.Errorf("registry has %d APIs, want %d (333 softty + 5 fork)", got, total)
	}
}

func TestListener_ReceiptsHistoryAndRawEvents(t *testing.T) {
	sess := NewSession()
	sess.UID = "1000"
	ln := &Listener{sess: sess, messageCh: make(chan Message, 4), eventCh: make(chan Event, 8), errorCh: make(chan error, 4)}
	ctx := t.Context()

	ln.handleReceipts(ctx, 522, 0, `{"data":{"delivereds":[],"groupSeens":[{"msgId":"1"}]}}`, 0)
	ln.handleHistory(ctx, EventOldMessages, 511, 1, `{"data":{"groupMsgs":[{"msgId":"2"}]}}`, 0)
	ln.handleHistory(ctx, EventOldReactions, 610, 1, `{"data":{"reacts":[{"msgId":"3"}]}}`, 0)
	ln.handleRawFrame(ctx, 604, 0, `{"data":{"x":1}}`, 0)

	var got []Event
	for len(ln.eventCh) > 0 {
		got = append(got, <-ln.eventCh)
	}
	if len(got) != 4 {
		t.Fatalf("want 4 events, got %d: %+v", len(got), got)
	}
	if got[0].Kind != EventSeen || got[0].ThreadType != ThreadTypeGroup || string(got[0].Data) != `[{"msgId":"1"}]` {
		t.Errorf("seen event = %+v (an empty delivereds list must not emit)", got[0])
	}
	if got[1].Kind != EventOldMessages || got[1].ThreadType != ThreadTypeGroup || string(got[1].Data) != `[{"msgId":"2"}]` {
		t.Errorf("old messages event = %+v", got[1])
	}
	if got[2].Kind != EventOldReactions || got[2].ThreadType != ThreadTypeUser || string(got[2].Data) != `[{"msgId":"3"}]` {
		t.Errorf("old reactions event = %+v", got[2])
	}
	if got[3].Kind != EventRaw || got[3].Cmd != 604 || string(got[3].Data) != `{"data":{"x":1}}` {
		t.Errorf("raw event = %+v", got[3])
	}
	if body := historyRequest(""); body["lastId"] != nil || body["first"] != true {
		t.Errorf("history request body = %v", body)
	}
}

// The expected values were produced by running Ant CRM's customReactionType
// (backend/src/modules/chat/chat-operations-routes.ts) in Node.
func TestCustomReactionType_MatchesAntCRM(t *testing.T) {
	for emoji, want := range map[string]int{"💗": 1772538, "👀": 1772451, "🥥": 1772775, "🦞": 1772832, "a": 1097} {
		if got := CustomReactionType(emoji); got != want {
			t.Errorf("CustomReactionType(%q) = %d, want %d", emoji, got, want)
		}
	}
	for _, icon := range []string{ReactionPinkHeart, ReactionEyes, ReactionCoconut, ReactionLobster, ReactionLike} {
		if !IsKnownReaction(icon) {
			t.Errorf("%q should be a known reaction", icon)
		}
		if ReactionType(icon) < 0 {
			t.Errorf("%q must never be sent with a negative rType (that removes a reaction)", icon)
		}
	}
	if ReactionType(ReactionNone) != -1 {
		t.Error("clearing a reaction must use rType -1")
	}
	if ReactionType(ReactionLike) != 3 {
		t.Error("zca-js table value must win over the custom hash")
	}
	if IsKnownReaction("not-an-emoji") {
		t.Error("arbitrary text must not be offered as a known reaction")
	}
}

func TestAddReaction_EmojiUsesCustomType(t *testing.T) {
	f, sess := newFakeZalo(t)
	if err := AddReaction(t.Context(), sess, "2000", ThreadTypeUser, "5", "6", ReactionLobster); err != nil {
		t.Fatal(err)
	}
	message := f.last().Params["react_list"].([]any)[0].(map[string]any)["message"].(string)
	if !strings.Contains(message, `"rIcon":"🦞"`) || !strings.Contains(message, `"rType":1772832`) {
		t.Errorf("reaction message = %s", message)
	}
}

func TestSendText_StylesAndUrgency(t *testing.T) {
	f, sess := newFakeZalo(t)
	opts := SendOptions{
		Styles: []TextStyle{
			{Start: 0, Len: 8, St: StyleBold},
			{Start: 10, Len: 5, St: StyleRed},
			{Start: 90, Len: 5, St: StyleBold}, // outside the text: dropped
		},
		Urgency: UrgencyImportant,
	}
	if _, err := SendText(t.Context(), sess, "2000", ThreadTypeUser, "Hạn chót: 15/11", opts); err != nil {
		t.Fatal(err)
	}
	c := f.last()
	if c.Path != "/api/message/sms" {
		t.Errorf("styled DM path = %s", c.Path)
	}
	if got := c.Params["textProperties"]; got != `{"styles":[{"start":0,"len":8,"st":"b"},{"start":10,"len":5,"st":"c_db342e"}],"ver":0}` {
		t.Errorf("textProperties = %v", got)
	}
	if md, _ := c.Params["metaData"].(map[string]any); md["urgency"] != float64(1) {
		t.Errorf("metaData = %v", c.Params["metaData"])
	}

	// No styles, no urgency: the payload is exactly the plain one.
	if _, err := SendText(t.Context(), sess, "2000", ThreadTypeUser, "x", SendOptions{}); err != nil {
		t.Fatal(err)
	}
	c = f.last()
	if _, has := c.Params["textProperties"]; has {
		t.Error("plain message must not carry textProperties")
	}
	if _, has := c.Params["metaData"]; has {
		t.Error("plain message must not carry metaData")
	}
}
