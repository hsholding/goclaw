package personal

import (
	"context"
	"fmt"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/typing"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"log/slog"
	"time"
)

const maxTextLength = 2000

// Send delivers an outbound message to a Zalo chat.
func (c *Channel) Send(ctx context.Context, msg bus.OutboundMessage) error {
	if c.isOffline() {
		return c.sendOffline(ctx, msg)
	}
	sess := c.session()
	if !c.IsRunning() || sess == nil {
		return fmt.Errorf("zalo_personal channel not running")
	}

	// A "person:<code>" target is resolved to that person's uid under the
	// account currently logged in.
	chatID, err := c.resolvePersonTarget(ctx, msg.ChatID)
	if err != nil {
		return err
	}
	msg.ChatID = chatID

	// Zalo has no markup. With text styling on, Markdown and colour tags are
	// rendered into Zalo style ranges when the text is sent (sendChunkedText);
	// with it off, they are stripped to clean plain text as before.
	if !c.textStyleEnabled() {
		msg.Content = zalo.StripMarkdown(stripStyleTags(msg.Content))
	}

	// Stop typing indicator before sending response
	if ctrl, ok := c.typingCtrls.LoadAndDelete(msg.ChatID); ok {
		ctrl.(*typing.Controller).Stop()
	}

	threadType := c.outboundThreadType(ctx, msg)

	// Send media attachments.
	for _, media := range msg.Media {
		if err := c.sendLimiter.Wait(ctx); err != nil {
			return err
		}
		if protocol.IsImageFile(media.URL) {
			// Zalo photo captions cannot carry text styles, so any Markdown or
			// colour tags in a caption are reduced to plain text.
			caption := zalo.StripMarkdown(stripStyleTags(media.Caption))
			if err := c.sendImage(ctx, sess, msg.ChatID, threadType, media.URL, caption); err != nil {
				slog.Warn("zalo_personal: failed to send image", "path", media.URL, "error", err)
			}
		} else {
			if err := c.sendFile(ctx, sess, msg.ChatID, threadType, media.URL); err != nil {
				slog.Warn("zalo_personal: failed to send file", "path", media.URL, "error", err)
			}
		}
	}

	// Send text content (if any remains after media).
	if msg.Content != "" {
		return c.sendChunkedText(ctx, sess, msg.ChatID, threadType, msg.Content, msg.Metadata["reply_to_message_id"])
	}
	return nil
}

// outboundThreadType decides whether msg goes to a group or to a user.
//
// The "group_id" metadata cannot be trusted for this. The message tool sets
// it to the destination whenever the REQUEST came from a group chat, so a
// message the agent sends from a group to a person arrives here claiming that
// person's uid is a group. Sending it to "/api/group/sendmsg" makes Zalo
// answer 161 ("group does not exist"); caching the uid as a group then breaks
// every later reply to that person as well.
//
// So the claim is only a hint. A chat is a group when Zalo itself lists it
// among this account's groups: the cache is warmed at start and on join, and
// an unknown ID that claims to be a group triggers one fresh listing. IDs
// that turn out not to be groups are remembered as users.
func (c *Channel) outboundThreadType(ctx context.Context, msg bus.OutboundMessage) protocol.ThreadType {
	if c.IsGroupApproved(msg.ChatID) {
		return protocol.ThreadTypeGroup
	}
	if gid, claimed := msg.Metadata["group_id"]; !claimed || gid != msg.ChatID {
		return protocol.ThreadTypeUser
	}
	if _, isUser := c.knownUsers.Load(msg.ChatID); isUser {
		return protocol.ThreadTypeUser
	}
	// Claimed to be a group but not in the cache: ask Zalo. ListGroups marks
	// every real group as approved.
	if _, err := c.ListGroups(ctx); err != nil {
		// Cannot verify right now. Do not cache either way; a direct message
		// is the safer guess for an ID Zalo has never listed as a group.
		slog.Warn("zalo_personal: could not verify whether send target is a group; sending as direct message",
			"chat_id", msg.ChatID, "error", err)
		return protocol.ThreadTypeUser
	}
	if c.IsGroupApproved(msg.ChatID) {
		return protocol.ThreadTypeGroup
	}
	c.knownUsers.Store(msg.ChatID, struct{}{})
	return protocol.ThreadTypeUser
}

// sendImage uploads and sends an image file to a Zalo thread.
func (c *Channel) sendImage(ctx context.Context, sess *protocol.Session, chatID string, threadType protocol.ThreadType, filePath, caption string) error {
	upload, err := protocol.UploadImage(ctx, sess, chatID, threadType, filePath)
	if err != nil {
		return fmt.Errorf("upload: %w", err)
	}

	_, err = protocol.SendImage(ctx, sess, chatID, threadType, upload, caption)
	return err
}

// sendFile uploads and sends a file to a Zalo thread.
func (c *Channel) sendFile(ctx context.Context, sess *protocol.Session, chatID string, threadType protocol.ThreadType, filePath string) error {
	ln := c.getListener()
	if ln == nil {
		return fmt.Errorf("listener not available for file upload")
	}
	upload, err := protocol.UploadFile(ctx, sess, ln, chatID, threadType, filePath)
	if err != nil {
		return fmt.Errorf("upload: %w", err)
	}

	_, err = protocol.SendFile(ctx, sess, chatID, threadType, upload)
	return err
}

func (c *Channel) sendChunkedText(ctx context.Context, sess *protocol.Session, chatID string, threadType protocol.ThreadType, text, replyToID string) error {
	// Only the first chunk is sent as a quoted reply; the rest follow plainly.
	quote := c.takeQuoteTarget(chatID, replyToID, threadType)

	if c.textStyleEnabled() {
		plain, styles := renderStyled(text)
		for _, chunk := range splitStyled(plain, styles, maxTextLength) {
			opts := protocol.SendOptions{Quote: quote, Styles: chunk.Styles, Mentions: c.mentionsFor(ctx, chatID, threadType, chunk.Text)}
			if err := c.sendTextWithRetry(ctx, sess, chatID, threadType, chunk.Text, opts); err != nil {
				return err
			}
			quote = nil
		}
		return nil
	}

	for _, chunk := range channels.ChunkMarkdown(text, maxTextLength) {
		opts := protocol.SendOptions{Quote: quote, Mentions: c.mentionsFor(ctx, chatID, threadType, chunk)}
		if err := c.sendTextWithRetry(ctx, sess, chatID, threadType, chunk, opts); err != nil {
			return err
		}
		quote = nil
	}
	return nil
}

// sendTextWithRetry sends one text chunk, paced by the send limiter.
//
//   - A message with extras (quote, text styles) that Zalo rejects is retried
//     once as a plain message, so an optional feature can never make a reply
//     undeliverable.
//   - Error 127 ("sent too fast") and a bare-string answer (RefusedError)
//     mean Zalo did NOT deliver the message, so it is safe to resend after a
//     pause. No other error is retried: after a timeout or unknown error the
//     message may have arrived, and resending would duplicate it.
func (c *Channel) sendTextWithRetry(ctx context.Context, sess *protocol.Session, chatID string, threadType protocol.ThreadType, text string, opts protocol.SendOptions) error {
	var err error
	for attempt := 0; ; attempt++ {
		if err = c.sendLimiter.Wait(ctx); err != nil {
			return err
		}
		_, err = protocol.SendText(ctx, sess, chatID, threadType, text, opts)
		if err == nil {
			return nil
		}
		hasExtras := opts.Quote != nil || len(opts.Styles) > 0
		// Only an explicit rejection by Zalo proves the message was not
		// delivered; a transport error or timeout does not, so it is not resent.
		if hasExtras && protocol.ErrorCode(err) != 0 && !protocol.IsNotDelivered(err) {
			slog.Warn("zalo_personal: quoted/styled send rejected, sending as plain text",
				"chat_id", chatID, "quote", opts.Quote != nil, "styles", len(opts.Styles), "error", err)
			opts.Quote, opts.Styles = nil, nil
			continue
		}
		if !protocol.IsNotDelivered(err) || attempt >= len(notDeliveredBackoff) {
			return err
		}
		delay := notDeliveredBackoff[attempt]
		slog.Warn("zalo_personal: message not delivered — retrying",
			"chat_id", chatID, "attempt", attempt+1, "delay", delay, "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}
