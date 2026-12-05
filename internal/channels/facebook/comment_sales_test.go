package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

type salesGraphCall struct {
	method, path string
	body         map[string]any
}

// fakeSalesGraph records every Graph call and answers like Meta does.
type fakeSalesGraph struct {
	mu     sync.Mutex
	calls  []salesGraphCall
	thread string // JSON for GET /{comment}/comments
}

func (f *fakeSalesGraph) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, salesGraphCall{r.Method, r.URL.Path, body})
	thread := f.thread
	f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/me/messages"):
		_, _ = w.Write([]byte(`{"recipient_id":"psid-77","message_id":"m_1"}`))
	case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodPost:
		_, _ = w.Write([]byte(`{"id":"reply-1"}`))
	case strings.HasSuffix(r.URL.Path, "/comments"):
		if thread == "" {
			thread = `{"data":[]}`
		}
		_, _ = w.Write([]byte(thread))
	default:
		_, _ = w.Write([]byte(`{"id":"111_222","message":"A&K Tower mở bán đợt 2"}`))
	}
}

func (f *fakeSalesGraph) find(method, suffix string) []salesGraphCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []salesGraphCall
	for _, c := range f.calls {
		if c.method == method && strings.HasSuffix(c.path, suffix) {
			out = append(out, c)
		}
	}
	return out
}

func salesCommentChannel(t *testing.T) (*Channel, *SalesBackend, *fakeSalesGraph) {
	t.Helper()
	fg := &fakeSalesGraph{}
	srv := httptest.NewServer(fg)
	t.Cleanup(srv.Close)
	swapGraphBase(t, srv.URL)
	saved := graphBackoffBase
	graphBackoffBase = time.Millisecond
	t.Cleanup(func() { graphBackoffBase = saved })

	cfg := facebookInstanceConfig{PageID: "111"}
	cfg.Features.CommentReply = true
	cfg.CommentReplyOptions.IncludePostContext = true
	cfg.Sales.Enabled = true
	cfg.Sales.AppID = "1518931146276072"
	cfg.Sales.Greeting = "Dạ em chào anh/chị"
	ch, err := New(cfg, facebookCreds{PageAccessToken: "t", AppSecret: "s", VerifyToken: "v"}, bus.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	sb := &SalesBackend{Store: fbsales.NewStore(&memKV{}), Rules: fbsales.DefaultRules(time.FixedZone("ICT", 7*3600))}
	SetSalesBackend(sb)
	t.Cleanup(func() { SetSalesBackend(nil) })
	return ch, sb, fg
}

func comment(id, from, post, parent, text string) ChangeValue {
	return ChangeValue{From: FBUser{ID: from, Name: "Lan Anh"}, Item: "comment", CommentID: id,
		PostID: post, ParentID: parent, Message: text, Verb: "add"}
}

// outboundFor turns what the bot was given into the reply the agent loop
// would send back: only routing metadata survives.
func outboundFor(in bus.InboundMessage, content string) bus.OutboundMessage {
	meta := map[string]string{}
	for _, k := range []string{"fb_mode", "sender_id", "page_id", "reply_to_comment_id", "post_id", "fb_persona"} {
		if v := in.Metadata[k]; v != "" {
			meta[k] = v
		}
	}
	return bus.OutboundMessage{Channel: in.Channel, ChatID: in.ChatID, Content: content, Metadata: meta}
}

// A comment asks the bot for a public line and the one private reply in one
// turn; both go out when the bot answers (public under the comment, private by
// comment id), and the commenter is recorded under the PSID Meta returns, with
// the salesperson's name kept and nothing to chase.
func TestSalesCommentPublicLineThenPrivateReply(t *testing.T) {
	ch, sb, fg := salesCommentChannel(t)
	mb := ch.Bus()
	ctx := context.Background()

	ch.salesComment(sb, comment("222_333", "u-feed-1", "111_222", "111_222", "Căn 2PN giá bao nhiêu ạ"))

	if pub := fg.find(http.MethodPost, "/222_333/comments"); len(pub) != 0 {
		t.Fatalf("public reply posted before the bot wrote it: %+v", pub)
	}
	in, ok := nextInbound(t, mb)
	if !ok {
		t.Fatal("the bot was not asked for a private reply")
	}
	if in.Metadata["fb_mode"] != "private_reply" || in.Metadata["fb_sales_kind"] != "comment" ||
		in.Metadata["reply_to_comment_id"] != "222_333" || in.Metadata["post_id"] != "111_222" ||
		in.Metadata["sender_id"] != "u-feed-1" {
		t.Fatalf("metadata = %v", in.Metadata)
	}
	for _, want := range []string{"DUY NHẤT", "[CÔNG KHAI]", "[RIÊNG]", "[Em là: ", `"Căn 2PN giá bao nhiêu ạ"`, "A&K Tower mở bán đợt 2"} {
		if !strings.Contains(in.Content, want) {
			t.Errorf("instruction lacks %q: %s", want, in.Content)
		}
	}

	out := outboundFor(in, "[CÔNG KHAI]\nDạ căn 2PN A&K Tower đang mở bán ạ, em "+in.Metadata["fb_persona"]+" đã inbox chị chi tiết.\n[RIÊNG]\nDạ chào chị Lan Anh, căn 2PN bên em từ 2,1 tỷ ạ.\n\nChị cho em xin số để gửi bảng giá nhé?")
	out.Media = []bus.MediaAttachment{{URL: "/tmp/a.jpg"}}
	if err := ch.Send(ctx, out); err != nil {
		t.Fatalf("Send: %v", err)
	}
	pub := fg.find(http.MethodPost, "/222_333/comments")
	if len(pub) != 1 || !strings.Contains(fmt.Sprint(pub[0].body["message"]), "đã inbox chị") || strings.Contains(fmt.Sprint(pub[0].body["message"]), "2,1 tỷ") {
		t.Fatalf("public reply = %+v, want the bot's public part only", pub)
	}
	msgs := fg.find(http.MethodPost, "/me/messages")
	if len(msgs) != 1 {
		t.Fatalf("want exactly one private reply, got %d", len(msgs))
	}
	rcpt, _ := msgs[0].body["recipient"].(map[string]any)
	msg, _ := msgs[0].body["message"].(map[string]any)
	if rcpt["comment_id"] != "222_333" || rcpt["id"] != nil {
		t.Fatalf("recipient = %v, want comment_id only", rcpt)
	}
	if text, _ := msg["text"].(string); !strings.Contains(text, "2,1 tỷ") || !strings.Contains(text, "bảng giá") || strings.Contains(text, "[RIÊNG]") || strings.Contains(text, "đã inbox chị") || msg["attachment"] != nil {
		t.Fatalf("message = %v", msg)
	}

	c, _ := sb.Store.Get(ctx, "111", "psid-77")
	if c == nil {
		t.Fatal("the commenter was not recorded under the returned PSID")
	}
	if c.Persona != in.Metadata["fb_persona"] || c.Persona == "" {
		t.Errorf("persona not kept: %q vs %q", c.Persona, in.Metadata["fb_persona"])
	}
	if c.Source != "comment" || c.PostID != "111_222" || c.CommentID != "222_333" || c.Name != "Lan Anh" ||
		!c.LastCustomerAt.IsZero() || c.PrivateReplyAt.IsZero() {
		t.Fatalf("record = %+v", c)
	}
	if len(c.Transcript) < 2 || c.Transcript[0] != "Khách (bình luận): Căn 2PN giá bao nhiêu ạ" {
		t.Fatalf("transcript = %v", c.Transcript)
	}

	// No chase, ever, until the person writes back.
	for _, h := range []time.Duration{3 * time.Hour, 26 * time.Hour, 4 * 24 * time.Hour} {
		ch.salesTick(sb, time.Now().Add(h))
		if m, ok := nextInbound(t, mb); ok {
			t.Fatalf("chased a commenter who never wrote (+%v): %q", h, m.Content)
		}
	}

	// A second outbound for the same comment (block reply, retry) is dropped.
	if err := ch.Send(ctx, outboundFor(in, "thêm một tin")); err != nil {
		t.Fatal(err)
	}
	if n := len(fg.find(http.MethodPost, "/me/messages")); n != 1 {
		t.Fatalf("a second private reply went out: %d", n)
	}

	// The person writes back in Messenger: no greeting (the page already
	// spoke), and the bot is told how it started.
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "psid-77"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(time.Now()), Message: &IncomingMessage{MID: "mx", Text: "0903123456 em nhé"}})
	m, ok := nextInbound(t, mb)
	if !ok || !strings.Contains(m.Content, "đến từ một bình luận") || !strings.HasSuffix(m.Content, "0903123456 em nhé") {
		t.Fatalf("first Messenger message = %v %q", ok, m.Content)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(fg.find(http.MethodPost, "/me/messages")); n != 1 {
		t.Fatalf("a greeting went out after the private reply: %d messages", n)
	}
	c, _ = sb.Store.Get(ctx, "111", "psid-77")
	if c.Source != "comment" || c.LastCustomerAt.IsZero() {
		t.Fatalf("after the person wrote: %+v", c)
	}
}

func TestSalesCommentReplyIsConfigurable(t *testing.T) {
	ch, sb, fg := salesCommentChannel(t)
	ch.config.Sales.CommentReply = "Em inbox anh/chị rồi ạ"
	ch.salesComment(sb, comment("222_9", "u1", "111_222", "111_222", "ib"))
	in, _ := nextInbound(t, ch.Bus())
	if err := ch.Send(context.Background(), outboundFor(in, "Dạ chào anh, em gửi thông tin ạ")); err != nil {
		t.Fatal(err)
	}
	pub := fg.find(http.MethodPost, "/222_9/comments")
	if len(pub) != 1 || pub[0].body["message"] != "Em inbox anh/chị rồi ạ" {
		t.Fatalf("public reply = %+v", pub)
	}
}

// One private reply per comment; one per person per post per day — also
// across a restart (the store remembers).
func TestSalesCommentDedupe(t *testing.T) {
	ch, sb, _ := salesCommentChannel(t)
	mb := ch.Bus()
	answered := func(c ChangeValue) bool {
		t.Helper()
		ch.salesComment(sb, c)
		_, got := nextInbound(t, mb)
		return got
	}
	if !answered(comment("222_1", "u1", "111_A", "111_A", "giá?")) {
		t.Fatal("first comment not answered")
	}
	if answered(comment("222_1", "u1", "111_A", "111_A", "giá?")) {
		t.Fatal("same comment answered twice")
	}
	if answered(comment("222_2", "u1", "111_A", "111_A", "còn căn không")) {
		t.Fatal("same person, same post, same day answered twice")
	}
	if !answered(comment("222_3", "u1", "111_B", "111_B", "ib em")) {
		t.Fatal("same person on another post should be answered")
	}
	if !answered(comment("222_4", "u2", "111_A", "111_A", "quan tâm")) {
		t.Fatal("another person on the same post should be answered")
	}
	// Restart: the in-memory map is gone, the store still says no.
	ch.personPostReplied.Clear()
	if answered(comment("222_5", "u1", "111_A", "111_A", "check ib")) {
		t.Fatal("after a restart the same person/post was answered again")
	}
}

// Replies inside a thread the page already answered are left alone.
func TestSalesCommentThreadAlreadyAnswered(t *testing.T) {
	ch, sb, fg := salesCommentChannel(t)
	mb := ch.Bus()
	ch.salesComment(sb, comment("222_1", "u1", "111_A", "111_A", "giá?"))
	nextInbound(t, mb)
	// Someone else replies under the comment the page took.
	ch.salesComment(sb, comment("222_7", "u3", "111_A", "222_1", "mình cũng quan tâm"))
	if _, ok := nextInbound(t, mb); ok {
		t.Fatal("a reply in a thread the page took was answered")
	}
	// A thread where a person from the page answered by hand.
	fg.thread = `{"data":[{"id":"x","message":"Dạ em inbox ạ","from":{"id":"111","name":"Page"}}]}`
	ch.salesComment(sb, comment("222_8", "u4", "111_A", "222_99", "giá sao em"))
	if _, ok := nextInbound(t, mb); ok {
		t.Fatal("a reply in a thread the page answered by hand was answered")
	}
	if n := len(fg.find(http.MethodPost, "/222_8/comments")); n != 0 {
		t.Fatal("public reply posted in an answered thread")
	}
}

// The webhook path: sales mode skips the plain comment auto-reply and still
// drops edits and the page's own comments.
func TestSalesCommentWebhookGates(t *testing.T) {
	ch, _, fg := salesCommentChannel(t)
	mb := ch.Bus()
	ctx := context.Background()
	edit := comment("222_1", "u1", "111_A", "111_A", "giá?")
	edit.Verb = "edited"
	ch.handleCommentEvent(ctx, WebhookEntry{ID: "111"}, edit)
	own := comment("222_2", "111", "111_A", "111_A", "giá?")
	ch.handleCommentEvent(ctx, WebhookEntry{ID: "111"}, own)
	ch.handleCommentEvent(ctx, WebhookEntry{ID: "111"}, comment("222_3", "u1", "111_A", "111_A", "😍😍"))
	time.Sleep(100 * time.Millisecond)
	if _, ok := nextInbound(t, mb); ok {
		t.Fatal("edit, own comment or emoji reached the bot")
	}
	ch.handleCommentEvent(ctx, WebhookEntry{ID: "111"}, comment("222_4", "u1", "111_A", "111_A", "giá?"))
	in, ok := nextInboundWithin(mb, 2*time.Second)
	if !ok || in.Metadata["fb_mode"] != "private_reply" {
		t.Fatalf("a real comment should reach the bot in private_reply mode, got %v %v", ok, in.Metadata)
	}
	if len(fg.find(http.MethodPost, "/222_2/comments")) != 0 {
		t.Fatal("answered the page's own comment")
	}
}

func nextInboundWithin(mb *bus.MessageBus, d time.Duration) (bus.InboundMessage, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return mb.ConsumeInbound(ctx)
}

func TestCommentWorthAnswering(t *testing.T) {
	cases := map[string]bool{
		"":                     false,
		"😍😍😍":                  false,
		"!!! ...":              false,
		"@Lan @Minh":           false,
		"Nguyễn Văn An":        false,
		"Trần Bình Lê Thị Hoa": false,
		"Giá":                  true,
		"giá?":                 true,
		"ib":                   true,
		"Check Ib":             true,
		"Giá Bao Nhiêu":        true,
		"Quan Tâm":             true,
		"quan tâm":             true,
		"Lan ơi xem nè":        true,
		"@Lan xem căn này":     true,
		"0903123456":           true,
		"Còn Căn 2PN Không":    true,
		"Dự Án Ở Đâu?":         true,
		"tư vấn giúp em với 😍": true,
		"Mình Muốn Biết Thêm":  false, // all capitalised, no interest word: read as names
	}
	for text, want := range cases {
		if got := commentWorthAnswering(text); got != want {
			t.Errorf("commentWorthAnswering(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestGraphSendPrivateReplyShape(t *testing.T) {
	var got salesGraphCall
	gc := newFakeGraph(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got.method, got.path = r.Method, r.URL.Path
		_ = json.Unmarshal(raw, &got.body)
		_, _ = w.Write([]byte(`{"recipient_id":"1254477777772919","message_id":"m_AG5Hz2U"}`))
	}))
	psid, mid, err := gc.SendPrivateReply(context.Background(), "111_222", "chào chị")
	if err != nil || psid != "1254477777772919" || mid != "m_AG5Hz2U" {
		t.Fatalf("got %q %q %v", psid, mid, err)
	}
	if got.method != http.MethodPost || !strings.HasSuffix(got.path, "/me/messages") {
		t.Fatalf("request %s %s", got.method, got.path)
	}
	b, _ := json.Marshal(got.body)
	if string(b) != `{"message":{"text":"chào chị"},"recipient":{"comment_id":"111_222"}}` {
		t.Fatalf("body %s", b)
	}
	if _, _, err := gc.SendPrivateReply(context.Background(), "bad id", "x"); err == nil {
		t.Fatal("want an error for a malformed comment id")
	}
}
