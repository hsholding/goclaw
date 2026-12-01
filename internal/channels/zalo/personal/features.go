package personal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
)

// Features ported from the zca-js fork used by Ant CRM and from
// @softtynet/zca-js. Everything here is additive: a failure in any of these
// paths is logged and never blocks the plain text/image/file flow.

const (
	inboundCacheSize = 500

	// quoteTargetMaxAge bounds how long a received message stays eligible as
	// the quote target of the next reply, so an unrelated later message (for
	// example a scheduled one) is not sent as a reply to an old message.
	quoteTargetMaxAge = 10 * time.Minute

	// Default outgoing pacing. The Ant CRM fork runs its `message` category
	// at 20 sends per 30 s in production; a burst above that tends to draw
	// error 127, which means the message was not delivered. Both numbers and
	// the on/off switch are configurable per channel (rate_limit_*).
	sendBurstLimit  = 20
	sendBurstWindow = 30 * time.Second
	// sendMinGap spaces any two sends from the account. Zalo refuses
	// messages fired back to back even inside the burst limit: on 2026-11-25
	// and 11-26, of nine direct messages sent within 0.1s only four arrived.
	sendMinGap = 1500 * time.Millisecond

	// Bounds for the configurable limiter, so a typo cannot stall the channel.
	maxSendBurstLimit  = 1000
	maxSendBurstWindow = time.Hour

	// Bounded wait for best-effort side calls (seen receipts, reactions).
	sideCallTimeout = 10 * time.Second
)

// notDeliveredBackoff is the pause before each resend after error 127.
var notDeliveredBackoff = []time.Duration{3 * time.Second, 8 * time.Second}

// --- inbound message cache ---

type cachedMessage struct {
	msg        protocol.TMessage
	threadType protocol.ThreadType
	at         time.Time
	quoted     bool // a reply has already been sent as a quote of this message
}

// inboundCache keeps the most recent received messages by message ID, plus the
// latest handled message per thread (the quote target for the next reply).
type inboundCache struct {
	mu      sync.Mutex
	max     int
	order   []string // message IDs, oldest first
	byID    map[string]cachedMessage
	pending map[string]string // threadID → message ID awaiting a reply
}

func newInboundCache(max int) *inboundCache {
	return &inboundCache{
		max:     max,
		byID:    make(map[string]cachedMessage, max),
		pending: make(map[string]string),
	}
}

func (c *inboundCache) put(threadID string, threadType protocol.ThreadType, msg protocol.TMessage) {
	if msg.MsgID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.byID[msg.MsgID]; !exists {
		c.order = append(c.order, msg.MsgID)
		for len(c.order) > c.max {
			old := c.order[0]
			c.order = c.order[1:]
			delete(c.byID, old)
		}
	}
	c.byID[msg.MsgID] = cachedMessage{msg: msg, threadType: threadType, at: time.Now()}
	c.pending[threadID] = msg.MsgID
}

func (c *inboundCache) get(msgID string) (cachedMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.byID[msgID]
	return m, ok
}

// takePending returns and clears the message awaiting a reply in a thread.
func (c *inboundCache) takePending(threadID string) (cachedMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.pending[threadID]
	if !ok {
		return cachedMessage{}, false
	}
	delete(c.pending, threadID)
	m, ok := c.byID[id]
	if !ok || m.quoted {
		return cachedMessage{}, false
	}
	m.quoted = true
	c.byID[id] = m
	return m, true
}

// takeForReply returns the message a reply names as its origin, once: a
// second reply to the same message gets nothing, so only the first one is
// sent as a quote. The thread's pending slot is cleared when it points at the
// same message, and left alone when a newer message has taken it.
func (c *inboundCache) takeForReply(threadID, msgID string) (cachedMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[threadID] == msgID {
		delete(c.pending, threadID)
	}
	m, ok := c.byID[msgID]
	if !ok || m.quoted {
		return cachedMessage{}, false
	}
	m.quoted = true
	c.byID[msgID] = m
	return m, true
}

// forget drops a message (e.g. after it was recalled).
func (c *inboundCache) forget(msgID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byID, msgID)
	for thread, id := range c.pending {
		if id == msgID {
			delete(c.pending, thread)
		}
	}
}

// --- send pacing ---

// sendLimiter is a sliding-window limiter: at most `limit` sends per `window`,
// and no two sends closer than `minGap`. Wait blocks until a slot is free
// instead of failing, so a long reply is slowed down rather than dropped.
type sendLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	minGap time.Duration
	sent   []time.Time
}

func newSendLimiter(limit int, window time.Duration) *sendLimiter {
	return &sendLimiter{limit: limit, window: window}
}

// newSendLimiterFromConfig builds the limiter from channel config. It returns
// nil (no pacing) when rate_limit_enabled is false.
func newSendLimiterFromConfig(cfg config.ZaloPersonalConfig) *sendLimiter {
	if cfg.RateLimitEnabled != nil && !*cfg.RateLimitEnabled {
		return nil
	}
	limit := cfg.RateLimitMax
	if limit <= 0 {
		limit = sendBurstLimit
	}
	if limit > maxSendBurstLimit {
		limit = maxSendBurstLimit
	}
	window := time.Duration(cfg.RateLimitWindowSec) * time.Second
	if window <= 0 {
		window = sendBurstWindow
	}
	if window > maxSendBurstWindow {
		window = maxSendBurstWindow
	}
	l := newSendLimiter(limit, window)
	l.minGap = sendMinGap
	return l
}

// reserve records a send if a slot is free, otherwise returns how long to wait.
func (l *sendLimiter) reserve(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.sent); n > 0 && l.minGap > 0 {
		if next := l.sent[n-1].Add(l.minGap); now.Before(next) {
			return next.Sub(now)
		}
	}
	cutoff := now.Add(-l.window)
	i := 0
	for i < len(l.sent) && !l.sent[i].After(cutoff) {
		i++
	}
	l.sent = l.sent[i:]
	if len(l.sent) < l.limit {
		l.sent = append(l.sent, now)
		return 0
	}
	return l.sent[0].Add(l.window).Sub(now)
}

func (l *sendLimiter) Wait(ctx context.Context) error {
	if l == nil {
		return nil
	}
	for {
		wait := l.reserve(time.Now())
		if wait <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// --- quote reply + seen receipt ---

func (c *Channel) quoteMode() string {
	switch strings.ToLower(strings.TrimSpace(c.config.QuoteReply)) {
	case "off", "none", "false":
		return "off"
	case "all":
		return "all"
	default:
		return "group"
	}
}

// mediaMaxBytes is the largest inbound attachment this channel downloads.
func (c *Channel) mediaMaxBytes() int64 {
	mb := c.config.MediaMaxMB
	if mb <= 0 {
		mb = defaultMediaMaxMB
	}
	return int64(mb) * 1024 * 1024
}

// textStyleEnabled reports whether Markdown and colour tags are rendered as
// Zalo text styles (default) instead of being stripped to plain text.
func (c *Channel) textStyleEnabled() bool {
	return c.config.TextStyle == nil || *c.config.TextStyle
}

func (c *Channel) sendSeenEnabled() bool {
	return c.config.SendSeen == nil || *c.config.SendSeen
}

// noteHandledMessage records a message the agent is about to answer and marks
// it as seen. Called only for messages that passed policy and mention gating.
func (c *Channel) noteHandledMessage(threadID string, threadType protocol.ThreadType, msg protocol.TMessage) {
	if c.msgCache != nil {
		c.msgCache.put(threadID, threadType, msg)
	}
	if !c.sendSeenEnabled() {
		return
	}
	sess := c.session()
	if sess == nil || msg.MsgID == "" || msg.CliMsgID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sideCallTimeout)
		defer cancel()
		if err := protocol.SendSeenEvent(ctx, sess, threadType, []protocol.TMessage{msg}); err != nil {
			slog.Debug("zalo_personal: seen event failed", "thread", threadID, "error", err)
		}
	}()
}

// takeQuoteTarget returns the message the next reply in chatID should quote,
// or nil. The target is consumed so only the first reply quotes it.
//
// replyToID is the message the run was started by, as the gateway carries it
// on the reply. It decides the target whenever it is present: several people
// write to a group while a run is in progress, so "the latest message of the
// thread" is by then somebody else's question, and quoting it pins the answer
// to the wrong message. Without it (a direct chat, a scheduled message) the
// latest handled message of the thread is used, as before.
func (c *Channel) takeQuoteTarget(chatID, replyToID string, threadType protocol.ThreadType) *protocol.TMessage {
	if c.msgCache == nil {
		return nil
	}
	mode := c.quoteMode()
	if mode == "off" {
		return nil
	}
	var cached cachedMessage
	var ok bool
	if replyToID != "" {
		cached, ok = c.msgCache.takeForReply(chatID, replyToID)
	} else {
		cached, ok = c.msgCache.takePending(chatID)
	}
	if !ok {
		return nil
	}
	if mode == "group" && threadType != protocol.ThreadTypeGroup {
		return nil
	}
	if cached.threadType != threadType || time.Since(cached.at) > quoteTargetMaxAge {
		return nil
	}
	if !protocol.CanQuote(&cached.msg) {
		return nil
	}
	msg := cached.msg
	return &msg
}

// --- full zca API surface ---

// API returns the complete zca API bound to the current session and listener,
// or nil when the channel is not connected. Every one of the ported zca-js
// APIs is reachable as a typed method or by name through API().Call.
func (c *Channel) API() *protocol.API {
	sess := c.session()
	if sess == nil {
		return nil
	}
	return protocol.NewAPI(sess, c.getListener())
}

// --- listener events ---

func (c *Channel) handleEvent(ctx context.Context, ev protocol.Event) {
	switch ev.Kind {
	case protocol.EventUndo:
		if ev.IsSelf {
			return
		}
		// A recalled message must not be quoted or reacted to afterwards.
		if c.msgCache != nil && ev.MsgID != "" {
			c.msgCache.forget(ev.MsgID)
		}
		slog.Debug("zalo_personal message recalled", "thread", ev.ThreadID, "sender", ev.ActorID, "message_id", ev.MsgID)

	case protocol.EventReaction:
		if ev.IsSelf {
			return
		}
		slog.Debug("zalo_personal reaction", "thread", ev.ThreadID, "sender", ev.ActorID, "icon", ev.Icon, "message_id", ev.MsgID)

	case protocol.EventGroup:
		slog.Info("zalo_personal group event", "act", ev.Act, "group_id", ev.ThreadID, "self", ev.IsSelf)
		// This account just joined a group: refresh the group cache so a send
		// to it is routed as a group message (same warm-up Start performs).
		if ev.IsSelf && ev.Act == "join" {
			go func() {
				if _, err := c.ListGroups(ctx); err != nil {
					slog.Debug("zalo_personal: group cache refresh after join failed", "error", err)
				}
			}()
		}

	case protocol.EventFriend:
		slog.Info("zalo_personal friend event", "act", ev.Act)

	default:
		// Typing, receipts, history replies and raw frames are available to
		// integrations through the listener but are not used by the agent.
	}
}

// --- status reaction (channels.ReactionChannel) ---

func (c *Channel) reactionLevel() string {
	switch strings.ToLower(strings.TrimSpace(c.config.ReactionLevel)) {
	case "minimal":
		return "minimal"
	case "full":
		return "full"
	default:
		return "off"
	}
}

// reactionEmoji returns the configured status reaction icon, falling back to
// "like" when unset or not one of the reactions zca supports.
func (c *Channel) reactionEmoji() string {
	icon := strings.TrimSpace(c.config.ReactionEmoji)
	if icon == "" || !protocol.IsKnownReaction(icon) {
		return protocol.ReactionLike
	}
	return icon
}

// reactionDoneChange reports whether the reaction is swapped for the "done"
// reaction when the reply is sent, instead of being removed.
func (c *Channel) reactionDoneChange() bool {
	return strings.EqualFold(strings.TrimSpace(c.config.ReactionDoneMode), "change")
}

// reactionDoneEmoji returns the reaction left on the message in "change"
// mode, falling back to "OK" when unset or not a supported reaction.
func (c *Channel) reactionDoneEmoji() string {
	icon := strings.TrimSpace(c.config.ReactionDoneEmoji)
	if icon == "" || !protocol.IsKnownReaction(icon) {
		return protocol.ReactionOK
	}
	return icon
}

// OnReactionEvent shows a "working on it" reaction on the user's message while
// the agent runs. When the reply is sent the reaction is either removed
// (default) or swapped for the configured "done" reaction
// (reaction_done_mode = "change"). A failed run always removes it. Disabled
// unless reaction_level is "full": the reaction is only meaningful as an
// in-progress marker, so "minimal" has nothing to add on Zalo.
func (c *Channel) OnReactionEvent(ctx context.Context, chatID string, messageID string, status string) error {
	if c.reactionLevel() != "full" || messageID == "" {
		return nil
	}
	switch status {
	case "error":
		return c.ClearReaction(ctx, chatID, messageID)
	case "done":
		if c.reactionDoneChange() {
			c.finishReaction(ctx, chatID, messageID)
			return nil
		}
		return c.ClearReaction(ctx, chatID, messageID)
	}
	if _, loaded := c.reactions.Load(chatID); loaded {
		return nil
	}
	if err := c.react(ctx, messageID, c.reactionEmoji()); err != nil {
		slog.Debug("zalo_personal: add status reaction failed", "message_id", messageID, "error", err)
		return nil // cosmetic — never fail the run
	}
	c.reactions.Store(chatID, messageID)
	return nil
}

// finishReaction replaces the in-progress reaction with the "done" reaction.
// The old reaction is removed first rather than relying on Zalo to overwrite
// it, so the message never ends up carrying both. If the two are the same
// icon, the reaction already on the message is simply left in place.
func (c *Channel) finishReaction(ctx context.Context, chatID, messageID string) {
	done := c.reactionDoneEmoji()
	prev, hadWorking := c.reactions.LoadAndDelete(chatID)
	if id, ok := prev.(string); ok && id != "" {
		messageID = id
	}
	if hadWorking {
		if c.reactionEmoji() == done {
			return
		}
		if err := c.react(ctx, messageID, protocol.ReactionNone); err != nil {
			slog.Debug("zalo_personal: clear status reaction failed", "message_id", messageID, "error", err)
		}
	}
	if err := c.react(ctx, messageID, done); err != nil {
		slog.Debug("zalo_personal: add done reaction failed", "message_id", messageID, "error", err)
	}
}

// ClearReaction removes the status reaction added by OnReactionEvent.
func (c *Channel) ClearReaction(ctx context.Context, chatID string, messageID string) error {
	prev, loaded := c.reactions.LoadAndDelete(chatID)
	if !loaded {
		return nil
	}
	if id, ok := prev.(string); ok && id != "" {
		messageID = id
	}
	if err := c.react(ctx, messageID, protocol.ReactionNone); err != nil {
		slog.Debug("zalo_personal: clear status reaction failed", "message_id", messageID, "error", err)
	}
	return nil
}

func (c *Channel) react(ctx context.Context, messageID, icon string) error {
	sess := c.session()
	if sess == nil {
		return fmt.Errorf("zalo_personal: not connected")
	}
	if c.msgCache == nil {
		return fmt.Errorf("zalo_personal: message %s not in cache", messageID)
	}
	cached, ok := c.msgCache.get(messageID)
	if !ok {
		return fmt.Errorf("zalo_personal: message %s not in cache", messageID)
	}
	threadID := cached.msg.UIDFrom
	if cached.threadType == protocol.ThreadTypeGroup {
		threadID = cached.msg.IDTo
	}
	rctx, cancel := context.WithTimeout(ctx, sideCallTimeout)
	defer cancel()
	return protocol.AddReaction(rctx, sess, threadID, cached.threadType, cached.msg.MsgID, cached.msg.CliMsgID, icon)
}

// --- group roster (channels.GroupMemberProvider, ChannelMemberResolver, GroupTitleProvider) ---

// ListGroupMembers returns every member of a group this account belongs to.
func (c *Channel) ListGroupMembers(ctx context.Context, chatID string) ([]channels.GroupMember, error) {
	sess := c.session()
	if sess == nil {
		return nil, fmt.Errorf("zalo_personal: not connected")
	}
	detail, err := protocol.FetchGroupMembers(ctx, sess, chatID)
	if err != nil {
		return nil, err
	}
	out := make([]channels.GroupMember, 0, len(detail.Members))
	for _, m := range detail.Members {
		name := m.DisplayName
		if name == "" {
			name = m.ZaloName
		}
		out = append(out, channels.GroupMember{MemberID: m.UserID, Name: name})
	}
	return out, nil
}

// ResolveMember looks up one user's display name.
func (c *Channel) ResolveMember(ctx context.Context, _ string, userID string) (channels.MemberInfo, error) {
	sess := c.session()
	if sess == nil {
		return channels.MemberInfo{}, fmt.Errorf("zalo_personal: not connected")
	}
	profiles, err := protocol.FetchMemberProfiles(ctx, sess, []string{userID})
	if err != nil {
		return channels.MemberInfo{}, err
	}
	for _, p := range profiles {
		name := p.DisplayName
		if name == "" {
			name = p.ZaloName
		}
		return channels.MemberInfo{Username: p.ZaloName, DisplayName: name}, nil
	}
	return channels.MemberInfo{}, fmt.Errorf("zalo_personal: user %s not found", userID)
}

// ResolveGroupTitle returns a group's display name.
func (c *Channel) ResolveGroupTitle(ctx context.Context, chatID string) (string, error) {
	sess := c.session()
	if sess == nil {
		return "", fmt.Errorf("zalo_personal: not connected")
	}
	return protocol.FetchGroupName(ctx, sess, chatID)
}

// Compile-time checks that the optional GoClaw contracts are satisfied.
var (
	_ channels.ReactionChannel       = (*Channel)(nil)
	_ channels.GroupMemberProvider   = (*Channel)(nil)
	_ channels.ChannelMemberResolver = (*Channel)(nil)
	_ channels.GroupTitleProvider    = (*Channel)(nil)
	_ channels.GroupListProvider     = (*Channel)(nil)
)

// FindAccountByPhone returns the Zalo account registered to a phone number.
// An empty id with a nil error means Zalo has no account it will show for
// that number — not on Zalo, or the owner switched phone search off.
func (c *Channel) FindAccountByPhone(ctx context.Context, phone string) (string, string, error) {
	api := c.API()
	if api == nil {
		return "", "", fmt.Errorf("zalo_personal: not connected")
	}
	// Zalo wants the country code. Normalised here rather than left to the
	// session language, which decides it otherwise.
	if strings.HasPrefix(phone, "0") {
		phone = "84" + phone[1:]
	}
	raw, err := api.FindUser(ctx, protocol.FindUserParams{PhoneNumber: phone})
	if err != nil {
		// 216: the number has no account that may be found by phone.
		var apiErr *protocol.APIError
		if errors.As(err, &apiErr) && apiErr.Code == 216 {
			return "", "", nil
		}
		return "", "", err
	}
	return parseFoundUser(raw)
}

// parseFoundUser reads the id and name out of a findUser answer. The id has
// been seen both as a string and as a number.
func parseFoundUser(raw []byte) (string, string, error) {
	var u struct {
		UID         json.RawMessage `json:"uid"`
		UserID      json.RawMessage `json:"userId"`
		DisplayName string          `json:"display_name"`
		ZaloName    string          `json:"zalo_name"`
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "", "", nil
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return "", "", fmt.Errorf("zalo_personal: findUser: unreadable answer: %w", err)
	}
	id := strings.Trim(string(u.UID), `"`)
	if id == "" || id == "null" {
		id = strings.Trim(string(u.UserID), `"`)
	}
	if id == "null" || id == "0" {
		id = ""
	}
	name := u.DisplayName
	if name == "" {
		name = u.ZaloName
	}
	return id, name, nil
}
