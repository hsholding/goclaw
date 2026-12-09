package facebook

import (
	"context"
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

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *memKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}
func (k *memKV) Set(_ context.Context, key, v string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = v
	return nil
}
func (k *memKV) Delete(_ context.Context, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}
func (k *memKV) List(_ context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]string{}
	for a, b := range k.m {
		out[a] = b
	}
	return out, nil
}

func salesChannel(t *testing.T) (*Channel, *SalesBackend) {
	t.Helper()
	cfg := facebookInstanceConfig{}
	cfg.Sales.Enabled = true
	cfg.Sales.AppID = "1518931146276072"
	ch := newTestChannel(t, "111", cfg)
	sb := &SalesBackend{Store: fbsales.NewStore(&memKV{}), Rules: fbsales.DefaultRules(time.FixedZone("ICT", 7*3600))}
	SetSalesBackend(sb)
	t.Cleanup(func() { SetSalesBackend(nil) })
	return ch, sb
}

func nextInbound(t *testing.T, mb *bus.MessageBus) (bus.InboundMessage, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	return mb.ConsumeInbound(ctx)
}

func ms(t time.Time) int64 { return t.UnixMilli() }

// A person answers from the inbox: the customer's next message is held; if
// nobody answers in five minutes the bot gets it.
func TestSalesAPersonFirstThenTheBot(t *testing.T) {
	ch, sb := salesChannel(t)
	mb := ch.Bus()
	ctx := context.Background()
	t0 := time.Now().Add(-10 * time.Minute)

	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u1"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(t0), Message: &IncomingMessage{MID: "m1", Text: "Dự án ở đâu?"}})
	if m, ok := nextInbound(t, mb); !ok || !strings.HasSuffix(m.Content, "Dự án ở đâu?") || !strings.HasPrefix(m.Content, "[Em là: ") {
		t.Fatalf("first message should go to the bot at once, got %v %q", ok, m.Content)
	}
	// A person answers from the inbox (echo with another app id).
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "111"}, Recipient: FBUser{ID: "u1"},
		Timestamp: ms(t0.Add(time.Minute)), Message: &IncomingMessage{MID: "e1", Text: "Dạ em chào anh", IsEcho: true, AppID: 263902037430900}})
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u1"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(t0.Add(2 * time.Minute)), Message: &IncomingMessage{MID: "m2", Text: "giá căn 2PN?"}})
	if _, ok := nextInbound(t, mb); ok {
		t.Fatalf("a person is on the conversation; the bot must wait")
	}
	ch.salesTick(sb, t0.Add(6*time.Minute))
	if _, ok := nextInbound(t, mb); ok {
		t.Fatalf("answered before the five minutes were up")
	}
	ch.salesTick(sb, t0.Add(7*time.Minute))
	if m, ok := nextInbound(t, mb); !ok || !strings.Contains(m.Content, "giá căn 2PN?") {
		t.Fatalf("five minutes passed with no person; the bot should answer, got %v %q", ok, m.Content)
	}
}

// The bot's own messages come back as echoes with our app id and do not
// count as a person.
func TestSalesTheBotsOwnEchoIsNotAPerson(t *testing.T) {
	ch, sb := salesChannel(t)
	ctx := context.Background()
	now := time.Now()
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "111"}, Recipient: FBUser{ID: "u9"},
		Timestamp: ms(now), Message: &IncomingMessage{MID: "e9", Text: "x", IsEcho: true, AppID: 1518931146276072}})
	c, _ := sb.Store.Get(ctx, "111", "u9")
	if c == nil || !c.LastHumanAt.IsZero() || c.LastBotAt.IsZero() {
		t.Fatalf("own echo recorded wrongly: %+v", c)
	}
}

// A customer from an ad who goes quiet is chased, as a system note to the bot.
func TestSalesAQuietCustomerIsChased(t *testing.T) {
	ch, sb := salesChannel(t)
	mb := ch.Bus()
	ctx := context.Background()
	t0 := time.Date(2026, 12, 5, 9, 0, 0, 0, time.FixedZone("ICT", 7*3600))
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u2"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(t0), Message: &IncomingMessage{MID: "m1", Text: "quan tâm", Referral: &Referral{Source: "ADS", AdID: "42"}}})
	nextInbound(t, mb)
	ch.salesTick(sb, t0.Add(time.Hour))
	if _, ok := nextInbound(t, mb); ok {
		t.Fatalf("chased before two quiet hours")
	}
	ch.salesTick(sb, t0.Add(2*time.Hour+time.Minute))
	m, ok := nextInbound(t, mb)
	if !ok || !strings.Contains(m.Content, "bám đuổi thứ 1") || m.Metadata["fb_sales_kind"] != "chase" {
		t.Fatalf("want the first chase, got %v %q", ok, m.Content)
	}
	c, _ := sb.Store.Get(ctx, "111", "u2")
	if c.Source != "ad" || c.AdID != "42" {
		t.Errorf("the ad origin was not kept: %+v", c)
	}
}

// A phone number is reported once.
func TestSalesAPhoneNumberIsReportedOnce(t *testing.T) {
	ch, sb := salesChannel(t)
	var mu sync.Mutex
	var reports int
	sb.ReportPhone = func(_ context.Context, _ string, c *fbsales.Conversation) error {
		mu.Lock()
		defer mu.Unlock()
		reports++
		if c.Phone != "0903123456" {
			t.Errorf("phone %q", c.Phone)
		}
		return nil
	}
	ctx := context.Background()
	now := time.Now()
	for i, text := range []string{"sđt em 0903 123 456", "gọi em nhé 0903123456"} {
		ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u3"}, Recipient: FBUser{ID: "111"},
			Timestamp: ms(now.Add(time.Duration(i) * time.Minute)), Message: &IncomingMessage{MID: "p" + string(rune('a'+i)), Text: text}})
		time.Sleep(100 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if reports != 1 {
		t.Fatalf("want one report, got %d", reports)
	}
}

// A number shared with Messenger's button arrives as a quick reply payload.
func TestSalesASharedPhoneNumberIsReported(t *testing.T) {
	ch, sb := salesChannel(t)
	got := make(chan string, 1)
	sb.ReportPhone = func(_ context.Context, _ string, c *fbsales.Conversation) error {
		got <- c.Phone
		return nil
	}
	ch.handleMessagingEvent(context.Background(), WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u9"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(time.Now()), Message: &IncomingMessage{MID: "qr1", Text: "", QuickReply: &QuickReply{Payload: "+84903123456"}}})
	select {
	case p := <-got:
		if p == "" {
			t.Fatal("empty phone")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shared number was not reported")
	}
}

// Lead forms are passed on to the CRM byte for byte, with Meta's signature.
func TestLeadgenIsForwardedWithItsSignature(t *testing.T) {
	got := make(chan *http.Request, 1)
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		got <- r
	}))
	defer srv.Close()
	leadgenClient = srv.Client()
	t.Setenv(LeadgenForwardEnv, srv.URL+"/api/v1/webhooks/fb-leadads")
	raw := []byte(`{"object":"page","entry":[{"id":"111","changes":[{"field":"leadgen","value":{"leadgen_id":"9"}}]}]}`)
	forwardLeadgen(raw, "sha256=abc")
	select {
	case r := <-got:
		if r.Header.Get("X-Hub-Signature-256") != "sha256=abc" || string(body) != string(raw) {
			t.Fatalf("forward changed the delivery: %q %q", r.Header.Get("X-Hub-Signature-256"), body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lead form was not forwarded")
	}
}

func TestTheSubscriptionKeepsLeadgen(t *testing.T) {
	for _, f := range []string{"leadgen", "message_echoes", "messages", "feed"} {
		if !strings.Contains(subscribedFields, f) {
			t.Errorf("subscribed fields lack %s", f)
		}
	}
}

// Trial mode: with an allow list, everyone else is left to the staff.
func TestSalesTrialModeAnswersOnlyTesters(t *testing.T) {
	cfg := facebookInstanceConfig{AllowFrom: []string{"tester"}}
	cfg.Sales.Enabled = true
	ch := newTestChannel(t, "111", cfg)
	SetSalesBackend(&SalesBackend{Store: fbsales.NewStore(&memKV{}), Rules: fbsales.DefaultRules(time.UTC)})
	t.Cleanup(func() { SetSalesBackend(nil) })
	ctx := context.Background()
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "stranger"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(time.Now()), Message: &IncomingMessage{MID: "x1", Text: "giá?"}})
	if _, ok := nextInbound(t, ch.Bus()); ok {
		t.Fatalf("a customer outside the trial list reached the bot")
	}
	ch.handleMessagingEvent(ctx, WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "tester"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(time.Now()), Message: &IncomingMessage{MID: "x2", Text: "giá?"}})
	if _, ok := nextInbound(t, ch.Bus()); !ok {
		t.Fatalf("the tester did not reach the bot")
	}
}

// A photo or voice note is downloaded and handed to the bot with the message.
func TestSalesCustomerMediaReachesTheBot(t *testing.T) {
	ch, _ := salesChannel(t)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("voice-bytes"))
	}))
	defer files.Close()
	inboundMediaClient = files.Client()
	t.Cleanup(func() { inboundMediaClient = &http.Client{Timeout: 45 * time.Second} })
	old := ssrfCheck
	ssrfCheck = func(string) error { return nil } // the test server is on localhost
	t.Cleanup(func() { ssrfCheck = old })

	ch.handleMessagingEvent(context.Background(), WebhookEntry{ID: "111"}, MessagingEvent{Sender: FBUser{ID: "u7"}, Recipient: FBUser{ID: "111"},
		Timestamp: ms(time.Now()), Message: &IncomingMessage{MID: "v1",
			Attachments: []Attachment{{Type: "audio", Payload: AttachmentPayload{URL: files.URL + "/voice.mp4"}}}}})
	m, ok := nextInbound(t, ch.Bus())
	if !ok || !strings.Contains(m.Content, "tin nhắn thoại") || len(m.Media) != 1 {
		t.Fatalf("want the voice note handed over, got %v %q media=%v", ok, m.Content, m.Media)
	}
	if !strings.HasSuffix(m.Media[0].Path, ".m4a") {
		t.Errorf("a voice note should be saved as .m4a, got %s", m.Media[0].Path)
	}
}

// A phone ask goes out as plain text staff can read in the inbox; the
// share-number button follows on its own short message, once per customer.
func TestSalesPhoneButtonRidesOnAnExtraMessageOnce(t *testing.T) {
	ch, sb := salesChannel(t)
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"recipient_id":"u7","message_id":"m"}`))
	}))
	t.Cleanup(srv.Close)
	swapGraphBase(t, srv.URL)
	ctx := context.Background()
	if _, err := sb.Store.Update(ctx, "111", "u7", func(c *fbsales.Conversation) error { return nil }); err != nil {
		t.Fatal(err)
	}
	ask := bus.OutboundMessage{ChatID: "u7", Content: "Giá từ 1,71 tỷ. **Anh cho em xin số điện thoại nhé?**", Metadata: map[string]string{"fb_mode": "messenger"}}
	for range 2 {
		if err := ch.Send(ctx, ask); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("want 3 sends (answer, button, answer), got %d: %q", len(bodies), bodies)
	}
	if strings.Contains(bodies[0], "quick_replies") || strings.Contains(bodies[2], "quick_replies") {
		t.Errorf("the answer itself must be plain text: %q", bodies)
	}
	if !strings.Contains(bodies[1], "user_phone_number") {
		t.Errorf("second send should carry the button: %q", bodies[1])
	}
	c, _ := sb.Store.Get(ctx, "111", "u7")
	if c == nil || c.PhoneButtonAt.IsZero() {
		t.Error("button time not recorded")
	}
}
