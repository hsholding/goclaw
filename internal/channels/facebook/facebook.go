package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Compile-time interface assertions.
var (
	_ channels.Channel        = (*Channel)(nil)
	_ channels.WebhookChannel = (*Channel)(nil)
)

const (
	webhookPath        = "/v1/channels/facebook/webhook"
	dedupTTL           = 24 * time.Hour  // matches Facebook's max retry window
	dedupCleanEvery    = 5 * time.Minute // how often to evict stale dedup entries
	adminReplyCooldown = 5 * time.Minute
	botEchoWindow      = 15 * time.Second
)

// Channel implements channels.Channel and channels.WebhookChannel for Facebook Fanpage.
// Supports comment auto-reply, Messenger auto-reply, and first inbox DM.
type Channel struct {
	*channels.BaseChannel
	config      facebookInstanceConfig
	graphClient *GraphClient
	webhookH    *WebhookHandler
	pageID      string

	// dedup prevents processing duplicate webhook deliveries.
	// Value is the time.Time the event was first seen; entries are evicted after dedupTTL.
	dedup sync.Map // eventKey(string) → time.Time

	// firstInboxSent tracks which senders have already received a first-inbox DM (in-memory).
	firstInboxSent sync.Map // senderID(string) → struct{}

	// adminReplied tracks conversations where admin (page) sent a message recently.
	// Bot skips auto-reply for these conversations to avoid duplicate responses.
	adminReplied sync.Map // chatID(string) → time.Time

	// botSentAt tracks when bot last sent a reply to each conversation.
	// Used to distinguish bot replies from admin replies in Graph API checks.
	botSentAt sync.Map // chatID(string) → time.Time

	// Sales-mode private replies to comments (see comment_sales.go).
	commentFor        sync.Map // commentID → *commentInfo, until the private reply goes out
	privateSent       sync.Map // commentID → time.Time: the one private reply was sent
	personPostReplied sync.Map // "userID:postID" → time.Time of the last private reply claim
	ads               sync.Map // adID → adLookup: the clicked ads' names (sales_ad.go)

	// postFetcher caches post content to enrich comment context.
	postFetcher *PostFetcher

	// stopCh + stopCtx serve complementary roles:
	// stopCh for select{} in goroutines (runDedupCleaner), stopCtx for HTTP client cancellation.
	stopCh  chan struct{}
	stopCtx context.Context
	stopFn  context.CancelFunc
}

// New creates a Facebook channel from parsed credentials and config.
func New(cfg facebookInstanceConfig, creds facebookCreds,
	msgBus *bus.MessageBus, _ store.PairingStore) (*Channel, error) {

	if creds.PageAccessToken == "" {
		return nil, fmt.Errorf("facebook: page_access_token is required")
	}
	if cfg.PageID == "" {
		return nil, fmt.Errorf("facebook: page_id is required")
	}
	if creds.AppSecret == "" {
		return nil, fmt.Errorf("facebook: app_secret is required")
	}
	if creds.VerifyToken == "" {
		return nil, fmt.Errorf("facebook: verify_token is required")
	}

	base := channels.NewBaseChannel(channels.TypeFacebook, msgBus, cfg.AllowFrom)

	graphClient := NewGraphClient(creds.PageAccessToken, cfg.PageID)
	postFetcher := NewPostFetcher(graphClient, cfg.PostContextCacheTTL)

	stopCtx, stopFn := context.WithCancel(context.Background())

	ch := &Channel{
		BaseChannel: base,
		config:      cfg,
		graphClient: graphClient,
		pageID:      cfg.PageID,
		postFetcher: postFetcher,
		stopCh:      make(chan struct{}),
		stopCtx:     stopCtx,
		stopFn:      stopFn,
	}

	wh := NewWebhookHandler(creds.AppSecret, creds.VerifyToken)
	wh.onComment = ch.handleCommentEvent
	wh.onMessage = ch.handleMessagingEvent
	ch.webhookH = wh

	return ch, nil
}

// Factory creates a Facebook Channel from DB instance data.
// Implements channels.ChannelFactory.
func Factory(name string, creds json.RawMessage, cfg json.RawMessage,
	msgBus *bus.MessageBus, pairingSvc store.PairingStore) (channels.Channel, error) {

	var c facebookCreds
	if err := json.Unmarshal(creds, &c); err != nil {
		return nil, fmt.Errorf("facebook: decode credentials: %w", err)
	}

	var ic facebookInstanceConfig
	if len(cfg) > 0 {
		if err := json.Unmarshal(cfg, &ic); err != nil {
			return nil, fmt.Errorf("facebook: decode config: %w", err)
		}
	}

	ch, err := New(ic, c, msgBus, pairingSvc)
	if err != nil {
		return nil, err
	}
	ch.SetName(name)
	return ch, nil
}

// Start connects the channel: verifies the page token, subscribes webhooks, marks healthy.
func (ch *Channel) Start(ctx context.Context) error {
	ch.MarkStarting("connecting to Facebook page")

	if err := ch.graphClient.VerifyToken(ctx); err != nil {
		ch.MarkFailed("token invalid", err.Error(), channels.ChannelFailureKindAuth, false)
		return err
	}

	// Best-effort: subscribe app to webhooks.
	if err := ch.graphClient.SubscribeApp(ctx); err != nil {
		slog.Warn("facebook: webhook subscription failed (check app install on page)", "err", err)
	}

	globalRouter.register(ch)
	ch.MarkHealthy("connected to page " + ch.pageID)
	ch.SetRunning(true)

	// Background goroutine: evict stale dedup entries to prevent memory growth.
	go ch.runDedupCleaner()
	if ch.config.Sales.Enabled {
		go ch.runSalesScheduler()
	}

	slog.Info("facebook channel started", "page_id", ch.pageID, "name", ch.Name())
	return nil
}

// Stop gracefully shuts down the channel.
func (ch *Channel) Stop(_ context.Context) error {
	globalRouter.unregister(ch.pageID)
	ch.stopFn()      // cancel stopCtx → cancels inflight Graph API calls
	close(ch.stopCh) // stop background goroutines
	ch.SetRunning(false)
	ch.MarkStopped("stopped")
	slog.Info("facebook channel stopped", "page_id", ch.pageID, "name", ch.Name())
	return nil
}

func (ch *Channel) adminRepliedRecently(chatID string, now time.Time) bool {
	val, ok := ch.adminReplied.Load(chatID)
	if !ok {
		return false
	}
	repliedAt, ok := val.(time.Time)
	if !ok {
		ch.adminReplied.Delete(chatID)
		return false
	}
	if now.Sub(repliedAt) < adminReplyCooldown {
		return true
	}
	ch.adminReplied.Delete(chatID)
	return false
}

func (ch *Channel) isBotEcho(chatID string, eventAt time.Time) bool {
	val, ok := ch.botSentAt.Load(chatID)
	if !ok {
		return false
	}
	sentAt, ok := val.(time.Time)
	if !ok {
		ch.botSentAt.Delete(chatID)
		return false
	}
	return eventAt.Sub(sentAt).Abs() < botEchoWindow
}

// Send delivers an outbound message. Dispatches to comment reply or Messenger based on fb_mode metadata.
func (ch *Channel) Send(ctx context.Context, msg bus.OutboundMessage) error {
	// NO_REPLY / suppressed-error path: empty content with no media means the
	// caller wants downstream cleanup (placeholder, typing) but no user-visible
	// message. Graph API rejects empty text, so short-circuit here — matches
	// the pattern used by Telegram, Discord and Slack.
	if msg.Content == "" && len(msg.Media) == 0 {
		return nil
	}

	mode := msg.Metadata["fb_mode"]

	switch mode {
	case "private_reply":
		return ch.sendPrivateReply(ctx, msg)

	case "messenger":
		sb := ch.sales()
		if sb == nil && ch.adminRepliedRecently(msg.ChatID, time.Now()) {
			slog.Info("facebook: skipping bot reply (admin already responded)",
				"chat_id", msg.ChatID)
			return nil
		}

		sentAt := time.Now()
		ch.botSentAt.Store(msg.ChatID, sentAt)
		sentAny := false
		if strings.TrimSpace(msg.Content) != "" {
			text := FormatForMessenger(msg.Content)
			for _, part := range splitMessage(text, messengerMaxChars) {
				if _, err := ch.graphClient.SendMessage(ctx, msg.ChatID, part); err != nil {
					if !sentAny {
						ch.botSentAt.Delete(msg.ChatID)
					}
					ch.handleAPIError(err)
					return err
				}
				sentAny = true
				ch.botSentAt.Store(msg.ChatID, time.Now())
			}
		}
		// The share-number button rides on a short extra message, once per
		// customer: Meta delivers a message carrying it but hides it from the
		// page inbox and the API, so the answer itself stays plain text that
		// staff can read.
		buttonSent := sentAny && ch.offerPhoneButton(ctx, sb, msg.ChatID, msg.Content)
		sentMedia, mediaErr := ch.sendMessengerMedia(ctx, msg.ChatID, msg.Media)
		if len(sentMedia) > 0 {
			sentAny = true
		}
		if !sentAny {
			ch.botSentAt.Delete(msg.ChatID)
			if mediaErr != nil {
				return mediaErr
			}
		}
		if sb != nil && sentAny {
			if _, err := sb.Store.Update(ctx, ch.pageID, msg.ChatID, func(c *fbsales.Conversation) error {
				sb.Rules.OnBot(c, time.Now())
				c.Note("Bot", msg.Content)
				if buttonSent {
					c.PhoneButtonAt = time.Now()
					c.Note("Bot", phoneButtonNote)
				}
				for _, note := range sentMedia {
					c.Note("Bot", note)
				}
				return nil
			}); err != nil {
				slog.Warn("facebook sales: cannot record a bot message", "error", err)
			}
		}

	default: // "comment"
		commentID := msg.Metadata["reply_to_comment_id"]
		if commentID == "" {
			return fmt.Errorf("facebook: reply_to_comment_id missing in outbound metadata")
		}
		text := FormatForComment(msg.Content)
		if _, err := ch.graphClient.ReplyToComment(ctx, commentID, text); err != nil {
			ch.handleAPIError(err)
			return err
		}

		// First inbox: send a private DM after comment reply (best-effort).
		if ch.config.Features.FirstInbox {
			senderID := msg.Metadata["sender_id"]
			if senderID != "" {
				ch.sendFirstInbox(ctx, senderID, commentID)
			}
		}
	}

	return nil
}

// sendMessengerMedia sends each file in order, its caption (if any) as a text
// message just before it. A failed item is logged and skipped. It returns a
// transcript note per file sent ("[gửi ảnh x.png]") and the last error.
func (ch *Channel) sendMessengerMedia(ctx context.Context, psid string, media []bus.MediaAttachment) ([]string, error) {
	var notes []string
	var lastErr error
	for _, m := range media {
		if m.URL == "" {
			continue
		}
		remote := strings.HasPrefix(m.URL, "https://") || strings.HasPrefix(m.URL, "http://")
		name := filepath.Base(m.URL)
		if remote {
			name = path.Base(strings.SplitN(m.URL, "?", 2)[0])
		}
		if caption := strings.TrimSpace(m.Caption); caption != "" {
			if _, err := ch.graphClient.SendMessage(ctx, psid, FormatForMessenger(caption)); err != nil {
				slog.Warn("facebook: media caption not sent", "chat_id", psid, "file", name, "err", err)
				ch.handleAPIError(err)
				lastErr = err
			} else {
				ch.botSentAt.Store(psid, time.Now())
			}
		}
		kind := AttachmentKind(mimeFor(m.ContentType, name))
		var err error
		if remote {
			_, err = ch.graphClient.SendAttachmentURL(ctx, psid, kind, m.URL)
		} else {
			_, err = ch.graphClient.SendFile(ctx, psid, m.URL, name, m.ContentType)
		}
		if err != nil {
			slog.Warn("facebook: media not sent", "chat_id", psid, "file", name, "err", err)
			var ge *graphAPIError
			if errors.As(err, &ge) {
				ch.handleAPIError(err) // a missing or oversized file is not a page problem
			}
			lastErr = err
			continue
		}
		ch.botSentAt.Store(psid, time.Now())
		slog.Info("facebook: media sent", "chat_id", psid, "file", name, "kind", kind)
		notes = append(notes, "[gửi "+attachmentWord(kind)+" "+name+"]")
	}
	return notes, lastErr
}

func attachmentWord(kind string) string {
	switch kind {
	case AttachmentImage:
		return "ảnh"
	case AttachmentVideo:
		return "video"
	case AttachmentAudio:
		return "ghi âm"
	default:
		return "tệp"
	}
}

// WebhookHandler returns the shared webhook path and the global router as handler.
// Only the first facebook instance mounts the route; others return ("", nil).
func (ch *Channel) WebhookHandler() (string, http.Handler) {
	return globalRouter.webhookRoute()
}

// handleAPIError maps Graph API errors to channel health states.
func (ch *Channel) handleAPIError(err error) {
	if err == nil {
		return
	}
	switch {
	case IsAuthError(err):
		ch.MarkFailed("token expired", err.Error(), channels.ChannelFailureKindAuth, false)
	case IsPermissionError(err):
		ch.MarkFailed("permission denied", err.Error(), channels.ChannelFailureKindAuth, false)
	case IsRateLimitError(err):
		ch.MarkDegraded("rate limited", err.Error(), channels.ChannelFailureKindNetwork, true)
	default:
		ch.MarkDegraded("api error", err.Error(), channels.ChannelFailureKindUnknown, true)
	}
}

// sendFirstInbox sends a one-time private DM after a comment reply (best-effort).
// The commenter's feed id is not a Messenger PSID, so the DM goes as Meta's
// private reply to the comment (once per comment); senderID only dedupes.
func (ch *Channel) sendFirstInbox(ctx context.Context, senderID, commentID string) {
	if commentID == "" {
		return
	}
	if _, alreadySent := ch.firstInboxSent.LoadOrStore(senderID, struct{}{}); alreadySent {
		return
	}
	message := ch.config.FirstInboxMessage
	if message == "" {
		message = "Cảm ơn bạn đã comment! Mình có thể hỗ trợ thêm qua tin nhắn riêng."
	}
	if _, _, err := ch.graphClient.SendPrivateReply(ctx, commentID, message); err != nil {
		slog.Warn("facebook: first inbox send failed", "sender_id", senderID, "err", err)
		ch.firstInboxSent.Delete(senderID) // allow retry on next comment
	}
}

// runDedupCleaner evicts stale entries from dedup, adminReplied, and botSentAt
// maps every dedupCleanEvery to prevent unbounded memory growth.
func (ch *Channel) runDedupCleaner() {
	ticker := time.NewTicker(dedupCleanEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ch.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			ch.dedup.Range(func(k, v any) bool {
				if t, ok := v.(time.Time); ok && now.Sub(t) > dedupTTL {
					ch.dedup.Delete(k)
				}
				return true
			})
			ch.adminReplied.Range(func(k, v any) bool {
				if t, ok := v.(time.Time); ok && now.Sub(t) > adminReplyCooldown {
					ch.adminReplied.Delete(k)
				}
				return true
			})
			ch.botSentAt.Range(func(k, v any) bool {
				if t, ok := v.(time.Time); ok && now.Sub(t) > botEchoWindow {
					ch.botSentAt.Delete(k)
				}
				return true
			})
			ch.cleanPrivateReplies(now)
		}
	}
}

// isDup checks and records a dedup key. Returns true if the key was already seen.
func (ch *Channel) isDup(key string) bool {
	_, loaded := ch.dedup.LoadOrStore(key, time.Now())
	return loaded
}
