package personal

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/careask"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/replycontext"
	"github.com/nextlevelbuilder/goclaw/internal/channels/typing"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func (c *Channel) handleMessage(msg protocol.Message) {
	if msg.IsSelf() {
		return
	}

	switch m := msg.(type) {
	case protocol.UserMessage:
		c.handleDM(m)
	case protocol.GroupMessage:
		c.handleGroupMessage(m)
	}
}

func (c *Channel) handleDM(msg protocol.UserMessage) {
	ctx := context.Background()
	ctx = store.WithTenantID(ctx, c.TenantID())
	senderID := msg.Data.UIDFrom
	threadID := msg.ThreadID()

	// Under the directory policy an unlinked sender is rejected, but must still
	// show up in Contacts so an admin can link them to a person.
	if c.config.DMPolicy == channels.PolicyDirectory {
		c.collectContact(ctx, senderID, msg.Data.DName, "direct")
	}
	// Recognise a known person writing to this bot account for the first time.
	c.syncIdentity(ctx, senderID, msg.Data.DName, "direct")
	if !c.checkDMPolicy(ctx, senderID, threadID) {
		return
	}

	// A slash command is answered by the gateway, not by the model: it skips
	// the quote context, the media download and the typing indicator, and must
	// not be merged with neighbouring messages by the inbound debouncer.
	if c.dispatchCommand(msg.Data.Content.Text(), senderID, threadID, msg.Data.MsgID, msg.Data.DName, protocol.ThreadTypeUser) {
		c.knownUsers.Store(threadID, struct{}{})
		c.noteHandledMessage(threadID, protocol.ThreadTypeUser, msg.Data)
		return
	}

	body, media := extractContentAndMedia(msg.Data.Content, c.mediaMaxBytes())
	// A reply to an image should carry the image itself, not just the
	// "[Quoted image]" placeholder — download it and attach as media.
	quoteMedia := extractQuoteMedia(msg.Data.Quote, c.mediaMaxBytes())
	media = append(media, quoteMedia...)
	content := replycontext.Compose(c.buildReplyContext(threadID, msg.Data.Quote), body)
	if content == "" {
		return
	}
	// The quote wrapper text above is just the "[Quoted image]" placeholder —
	// append a real <media:image> tag so the model has a path to reference
	// (e.g. to forward the file elsewhere), not just vision access to it.
	if tag := buildQuoteMediaTag(quoteMedia); tag != "" {
		content = content + "\n" + tag
	}

	// Annotate with sender display name so the agent knows who is messaging.
	senderName := msg.Data.DName
	// The name the model is shown is the one in the company directory when
	// this account is linked to a person, not the name they gave themselves
	// on Zalo (see names.go).
	speaker := c.speakerName(ctx, senderID, senderName)
	if speaker != "" {
		content = fmt.Sprintf("[From: %s]\n%s", speaker, content)
	}
	c.rememberReplyContext(threadID, displayNameOrID(speaker, senderID), msg.Data, cacheBodyForContent(msg.Data.Content))
	// A late answer to "Hỏi thăm khách", after the private reminder.
	if note, ok := careask.Route(ctx, c.Name(), threadID, senderID, false, true, body); ok {
		content += note
	}

	slog.Debug("zalo_personal DM received",
		"sender", senderID,
		"dname", senderName,
		"thread", threadID,
		"preview", channels.Truncate(content, 50),
	)

	c.knownUsers.Store(threadID, struct{}{}) // a chat that sends direct messages is a person
	c.noteHandledMessage(threadID, protocol.ThreadTypeUser, msg.Data)
	c.startTyping(threadID, protocol.ThreadTypeUser)

	// Collect contact for DM messages.
	if cc := c.ContactCollector(); cc != nil {
		cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", "direct", "user", "", "")
	}

	metadata := map[string]string{
		"message_id":   msg.Data.MsgID,
		"platform":     channels.TypeZaloPersonal,
		"display_name": channels.SanitizeDisplayName(senderName),
	}
	c.HandleAuthorizedMessage(senderID, threadID, content, media, metadata, "direct")
}

func (c *Channel) handleGroupMessage(msg protocol.GroupMessage) {
	ctx := context.Background()
	ctx = store.WithTenantID(ctx, c.TenantID())
	senderID := msg.Data.UIDFrom
	threadID := msg.ThreadID()

	// Step 1: enforce access policy (allowlist/pairing). Hard reject — don't record history.
	// Directory policy: collect the contact first (see handleDM), but only for
	// messages that address the bot, so a busy group does not flood Contacts.
	if c.checkBotMentioned(msg.Data.Mentions) {
		if c.config.GroupPolicy == channels.PolicyDirectory {
			c.collectContact(ctx, senderID, msg.Data.DName, "group")
		}
		c.syncIdentity(ctx, senderID, msg.Data.DName, "group")
	}
	if !c.checkGroupPolicy(ctx, senderID, threadID) {
		return
	}
	c.noteGroupActivity(threadID)

	senderName := msg.Data.DName
	if senderName == "" {
		senderName = senderID
	}
	// What the model reads as this person's name: the directory's, when the
	// account is linked to somebody; their Zalo display name otherwise.
	speaker := c.speakerName(ctx, senderID, senderName)

	body, media := extractContentAndMedia(msg.Data.Content, c.mediaMaxBytes())
	// A reply to an image should carry the image itself, not just the
	// "[Quoted image]" placeholder — download it and attach as media.
	quoteMedia := extractQuoteMedia(msg.Data.Quote, c.mediaMaxBytes())
	media = append(media, quoteMedia...)
	content := replycontext.Compose(c.buildReplyContext(threadID, msg.Data.Quote), body)
	if content == "" {
		return
	}
	// The quote wrapper text above is just the "[Quoted image]" placeholder —
	// append a real <media:image> tag so the model has a path to reference
	// (e.g. to forward the file elsewhere), not just vision access to it.
	if tag := buildQuoteMediaTag(quoteMedia); tag != "" {
		content = content + "\n" + tag
	}
	c.rememberReplyContext(threadID, speaker, msg.Data.TMessage, cacheBodyForContent(msg.Data.Content))

	// "Hỏi thăm khách": the salesperson the bot just asked about a customer
	// is heard without tagging it, and the agent is told which customer the
	// answer is about (see package careask).
	addressed := c.checkBotMentioned(msg.Data.Mentions)
	gameNote, inGame := careask.Route(ctx, c.Name(), threadID, senderID, true, addressed, body)
	if inGame {
		content += gameNote
	}

	// Step 2: @mention gating — record non-mentioned messages in history and return.
	if c.RequireMention() {
		wasMentioned := addressed || inGame
		// Somebody who sounds discouraged in a group where "tạo động lực" is
		// on is answered even though they did not address the bot. The agent
		// is told why it is seeing the message and may still stay silent.
		if !wasMentioned && c.shouldComfort(ctx, threadID, body) {
			wasMentioned = true
			content += comfortNote
		}
		if !wasMentioned {
			c.GroupHistory().Record(threadID, channels.HistoryEntry{
				Sender:    speaker,
				SenderID:  senderID,
				Body:      content,
				Media:     media,
				Timestamp: time.Now(),
				MessageID: msg.Data.MsgID,
			}, c.HistoryLimit())

			// Collect contact even when bot is not mentioned (cache prevents DB spam).
			if cc := c.ContactCollector(); cc != nil {
				cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", "group", "user", "", "")
			}

			slog.Debug("zalo_personal group message recorded (no mention)",
				"group_id", threadID,
				"sender", senderName,
			)
			// "Chế độ vui": maybe a reaction, in groups where it is on.
			c.maybeReactForFun(threadID, senderID, msg.Data.TMessage)
			return
		}
	}

	// A slash command addressed to the bot in a group is answered by the
	// gateway. The pending history is left in place: a command is not part of
	// the conversation the model will be shown. People type the bot's @mention
	// first, so the mentions Zalo reports at the start are cut off before the
	// text is checked for a command.
	if c.dispatchCommand(stripLeadingMentions(body, msg.Data.Mentions), senderID, threadID, msg.Data.MsgID, senderName, protocol.ThreadTypeGroup) {
		c.noteHandledMessage(threadID, protocol.ThreadTypeGroup, msg.Data.TMessage)
		return
	}

	slog.Debug("zalo_personal group message received",
		"sender", senderID,
		"group", threadID,
		"preview", channels.Truncate(content, 50),
	)

	// Step 3: flush pending history + annotate current message with sender name.
	annotated := fmt.Sprintf("[From: %s]\n%s", speaker, content)
	finalContent := annotated
	if c.HistoryLimit() > 0 {
		finalContent = c.GroupHistory().BuildContext(threadID, annotated, c.HistoryLimit())
	}

	c.noteHandledMessage(threadID, protocol.ThreadTypeGroup, msg.Data.TMessage)
	c.startTyping(threadID, protocol.ThreadTypeGroup)

	// Collect media from pending history entries (images sent before this @mention).
	// Must come after BuildContext — CollectMedia nulls out Media fields to prevent double-cleanup.
	histMedia := c.GroupHistory().CollectMedia(threadID)
	allMedia := append(histMedia, media...)

	// Collect contact for group-mentioned messages.
	if cc := c.ContactCollector(); cc != nil {
		cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", "group", "user", "", "")
	}

	metadata := map[string]string{
		"message_id":   msg.Data.MsgID,
		"platform":     channels.TypeZaloPersonal,
		"group_id":     threadID,
		"display_name": channels.SanitizeDisplayName(senderName),
	}
	// Carry the group's name so the group contact, the session and the prompt
	// show it instead of a bare ID ("chat_title" = tools.MetaChatTitle).
	if title := c.groupTitle(ctx, threadID); title != "" {
		metadata["chat_title"] = title
	}
	c.HandleMessage(senderID, threadID, finalContent, allMedia, metadata, "group")

	// Clear pending history after sending to agent (matches Telegram/Discord/Slack/Feishu pattern).
	c.GroupHistory().Clear(threadID)
}

// startTyping starts a typing indicator with keepalive for the given thread.
// Zalo typing expires after ~5s, so keepalive fires every 3s.
func (c *Channel) startTyping(threadID string, threadType protocol.ThreadType) {
	sess := c.session()
	ctrl := typing.New(typing.Options{
		// Replies that need several model rounds take one to three minutes;
		// with the old 60s cap the indicator vanished and the chat looked dead.
		MaxDuration:       5 * time.Minute,
		KeepaliveInterval: 4 * time.Second,
		StartFn: func() error {
			return protocol.SendTypingEvent(context.Background(), sess, threadID, threadType)
		},
	})
	if prev, ok := c.typingCtrls.Load(threadID); ok {
		if ctrl, ok := prev.(*typing.Controller); ok {
			ctrl.Stop()
		}
	}
	c.typingCtrls.Store(threadID, ctrl)
	ctrl.Start()
}

func extractContentAndMediaWithQuote(content protocol.Content, quote *protocol.TQuote, maxBytes int64) (string, []string) {
	text, media := extractContentAndMedia(content, maxBytes)
	quoteMedia := extractQuoteMedia(quote, maxBytes)
	media = append(media, quoteMedia...)
	composed := replycontext.Compose(formatQuoteContext(quote), text)
	if tag := buildQuoteMediaTag(quoteMedia); tag != "" {
		composed = composed + "\n" + tag
	}
	return composed, media
}

// collectContact records the sender in channel_contacts (deduplicated by the
// collector's cache).
func (c *Channel) collectContact(ctx context.Context, senderID, senderName, peerKind string) {
	if cc := c.ContactCollector(); cc != nil {
		cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", peerKind, "user", "", "")
	}
}

// groupTitle returns the display name of a group, looked up once per process
// and cached (an empty result is cached too, so a failing lookup is not
// repeated on every message).
func (c *Channel) groupTitle(ctx context.Context, groupID string) string {
	if v, ok := c.groupTitles.Load(groupID); ok {
		title, _ := v.(string)
		return title
	}
	lookupCtx, cancel := context.WithTimeout(ctx, sideCallTimeout)
	defer cancel()
	title, err := c.ResolveGroupTitle(lookupCtx, groupID)
	if err != nil {
		slog.Debug("zalo_personal: group title lookup failed", "group_id", groupID, "error", err)
		title = ""
	}
	title = channels.SanitizeDisplayName(title)
	c.groupTitles.Store(groupID, title)
	return title
}
