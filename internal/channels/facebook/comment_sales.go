package facebook

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Comments on a selling page: the page answers in public with one fixed,
// friendly line and writes to the commenter privately — Meta's "private
// reply", allowed once per comment within 7 days. After that the person has
// to write back; from then on it is an ordinary Messenger conversation under
// the selling rules.

const (
	defaultCommentReply = "Dạ em đã nhắn tin riêng cho anh/chị thông tin chi tiết ạ 💌"
	// privateReplyPerPerson: at most one private reply per person per post
	// in this time.
	privateReplyPerPerson = 24 * time.Hour
	postContextRunes      = 600
)

// commentInfo is what Send needs about a comment once the bot has written
// its private reply. Metadata does not carry it (only routing keys survive
// the agent loop), so it waits here, keyed by comment id.
type commentInfo struct {
	text   string
	name   string
	postID string
	at     time.Time
}

func (ch *Channel) commentReplyText() string {
	if s := strings.TrimSpace(ch.config.Sales.CommentReply); s != "" {
		return s
	}
	return defaultCommentReply
}

// salesComment handles one new comment on a selling page. Page, verb, self
// and delivery dedupe were checked by handleCommentEvent.
func (ch *Channel) salesComment(sb *SalesBackend, change ChangeValue) {
	ctx, cancel := context.WithTimeout(store.WithTenantID(ch.stopCtx, ch.TenantID()), time.Minute)
	defer cancel()

	text := strings.TrimSpace(change.Message)
	// Trial mode: only commenters on the allow list (their feed id, which is
	// not their Messenger id) are answered; the id is logged to add a tester.
	if change.From.ID != "" && !ch.IsAllowed(change.From.ID) {
		slog.Info("facebook sales: trial mode, comment left to staff", "from_id", change.From.ID, "comment_id", change.CommentID)
		return
	}
	if change.CommentID == "" || change.From.ID == "" || !commentWorthAnswering(text) {
		slog.Debug("facebook sales: comment not worth a private reply", "comment_id", change.CommentID)
		return
	}
	// A reply inside a thread (parent is a comment, not the post) that the
	// page has already answered: the conversation moved to Messenger.
	if change.ParentID != "" && change.ParentID != change.PostID && ch.threadAnswered(ctx, sb, change.ParentID) {
		slog.Debug("facebook sales: reply in a thread the page already answered", "comment_id", change.CommentID)
		return
	}

	now := time.Now()
	pp := change.From.ID + ":" + change.PostID
	if v, ok := ch.personPostReplied.Load(pp); ok {
		if t, ok := v.(time.Time); ok && now.Sub(t) < privateReplyPerPerson {
			slog.Info("facebook sales: this person already got a private reply on this post today", "comment_id", change.CommentID)
			return
		}
	}
	ok, err := sb.Store.ClaimComment(ctx, ch.pageID, change.CommentID, change.From.ID, change.PostID, now, privateReplyPerPerson)
	if err != nil {
		// Fail closed: a second private reply is worse than none.
		slog.Warn("facebook sales: cannot claim a comment; not answering it", "comment_id", change.CommentID, "error", err)
		return
	}
	if !ok {
		slog.Info("facebook sales: comment already answered (or same person, same post, within a day)", "comment_id", change.CommentID)
		return
	}
	ch.personPostReplied.Store(pp, now)

	// Public and private answers are both written by the bot in one turn
	// (labelled [CÔNG KHAI] / [RIÊNG]) and posted by sendPrivateReply; the
	// salesperson's name is fixed now from the commenter's id and kept on the
	// conversation once Meta returns the Messenger id.
	// Private: written by the bot, sent by Send under fb_mode private_reply.
	var postText string
	if ch.config.CommentReplyOptions.IncludePostContext && change.PostID != "" {
		if post, err := ch.postFetcher.GetPost(ctx, change.PostID); err == nil && post != nil {
			postText = truncateRunes(strings.TrimSpace(post.Message), postContextRunes)
		}
	}
	ch.commentFor.Store(change.CommentID, &commentInfo{text: text, name: change.From.Name, postID: change.PostID, at: now})

	senderID := change.From.ID
	metadata := map[string]string{
		"fb_mode":             "private_reply",
		"fb_sales_kind":       "comment",
		"reply_to_comment_id": change.CommentID,
		"comment_id":          change.CommentID,
		"post_id":             change.PostID,
		"page_id":             ch.pageID,
		"sender_id":           senderID,
		"sender_name":         change.From.Name,
		"message_id":          "comment:" + change.CommentID,
	}
	chatID := fmt.Sprintf("%s:%s", change.PostID, senderID)
	persona := fbsales.PersonaFor(senderID)
	metadata["fb_persona"] = persona.Name
	ch.HandleMessage(senderID, chatID, persona.Header()+"\n"+privateReplyInstruction(change.From.Name, text, postText), nil, metadata, "direct")
}

// threadAnswered reports whether the page already answered in the thread of
// a top-level comment: it took that comment, or one of its replies is the
// page's own.
func (ch *Channel) threadAnswered(ctx context.Context, sb *SalesBackend, parentID string) bool {
	if ok, err := sb.Store.CommentClaimed(ctx, ch.pageID, parentID); err == nil && ok {
		return true
	}
	depth := ch.config.CommentReplyOptions.MaxThreadDepth
	if depth <= 0 {
		depth = 25
	}
	thread, err := ch.postFetcher.GetCommentThread(ctx, parentID, depth)
	if err != nil {
		return false
	}
	for _, c := range thread {
		if c.From.ID == ch.pageID {
			return true
		}
	}
	return false
}

// privateReplyInstruction is what the bot is told: a system note, then the
// comment. The bot has exactly one message.
func privateReplyInstruction(name, comment, post string) string {
	who := "một người"
	if name != "" {
		who = name
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Hệ thống — không phải lời khách] %s vừa bình luận %q dưới bài đăng của trang. "+
		"Trả lời theo ĐÚNG 2 phần có nhãn:\n"+
		"[CÔNG KHAI]\n1–2 câu đăng công khai dưới bình luận: tư vấn ngắn gọn đúng điều khách hỏi về A&K Tower "+
		"(không nêu giá con số, không số điện thoại), và báo em <tên mình> bên HS Holding đã inbox, nhờ khách check tin nhắn.\n"+
		"[RIÊNG]\nTin nhắn riêng DUY NHẤT Meta cho phép gửi (sau đó phải đợi khách nhắn lại): chào bằng tên mình, "+
		"trả lời chi tiết điều khách bình luận (hỏi giá thì nêu giá kèm cách thanh toán nhẹ nhàng), kết thúc bằng một câu hỏi dễ trả lời "+
		"hoặc lời mời để lại số. Chỉ chữ, không ảnh hay tệp.", who, comment)
	if post != "" {
		fmt.Fprintf(&sb, "\n\n[Bài đăng] %s", post)
	}
	fmt.Fprintf(&sb, "\n\n[Bình luận] %s", comment)
	return sb.String()
}

// splitCommentAnswer separates the bot's [CÔNG KHAI] and [RIÊNG] parts. An
// answer without labels is all private.
func splitCommentAnswer(s string) (public, private string) {
	pi := strings.Index(s, "[CÔNG KHAI]")
	ri := strings.Index(s, "[RIÊNG]")
	switch {
	case pi >= 0 && ri > pi:
		return strings.TrimSpace(s[pi+len("[CÔNG KHAI]") : ri]), strings.TrimSpace(s[ri+len("[RIÊNG]"):])
	case ri >= 0 && pi > ri:
		return strings.TrimSpace(s[pi+len("[CÔNG KHAI]"):]), strings.TrimSpace(s[ri+len("[RIÊNG]") : pi])
	case ri >= 0:
		return "", strings.TrimSpace(s[ri+len("[RIÊNG]"):])
	}
	return "", strings.TrimSpace(s)
}

// commentOriginNote tells the bot, on the person's first Messenger message
// after a private reply, how the conversation began.
func commentOriginNote(transcript []string) string {
	return "[Hệ thống — không phải lời khách] Khách này đến từ một bình luận trên trang; trang đã nhắn riêng trước. " +
		"Những gì đã nói:\n" + strings.Join(transcript, "\n") + "\n[Tin khách vừa nhắn]"
}

// sendPrivateReply delivers the bot's answer to a comment as the page's one
// private reply, and records the conversation under the PSID Meta returns.
func (ch *Channel) sendPrivateReply(ctx context.Context, msg bus.OutboundMessage) error {
	commentID := msg.Metadata["reply_to_comment_id"]
	if commentID == "" {
		return fmt.Errorf("facebook: reply_to_comment_id missing for private reply")
	}
	if len(msg.Media) > 0 {
		slog.Info("facebook: a private reply carries text only; media dropped",
			"comment_id", commentID, "media", len(msg.Media))
	}
	public, private := splitCommentAnswer(msg.Content)
	text := truncateRunes(FormatForMessenger(private), messengerMaxChars)
	if text == "" {
		return nil
	}
	personaName := msg.Metadata["fb_persona"]
	now := time.Now()
	if _, loaded := ch.privateSent.LoadOrStore(commentID, now); loaded {
		slog.Warn("facebook: private reply already sent for this comment; extra message dropped",
			"comment_id", commentID)
		return nil
	}
	// The public line first: it tells the person to check their inbox, so it
	// should be there by the time the private message notifies them.
	if public == "" {
		public = ch.commentReplyText()
		if strings.TrimSpace(ch.config.Sales.CommentReply) == "" && personaName != "" {
			public = "Dạ em " + personaName + " bên HS Holding đã inbox anh/chị thông tin chi tiết, anh/chị check tin nhắn giúp em nhé 💌"
		}
	}
	if _, err := ch.graphClient.ReplyToComment(ctx, commentID, FormatForComment(public)); err != nil {
		slog.Warn("facebook sales: public comment reply failed", "comment_id", commentID, "error", err)
	}
	psid, _, err := ch.graphClient.SendPrivateReply(ctx, commentID, text)
	if err != nil {
		ch.privateSent.Delete(commentID)
		// Meta refusing this one comment (too old, deleted, already used)
		// says nothing about the channel's health.
		if IsAuthError(err) || IsPermissionError(err) || IsRateLimitError(err) {
			ch.handleAPIError(err)
		}
		slog.Warn("facebook: private reply failed", "comment_id", commentID, "error", err)
		return err
	}
	var info *commentInfo
	if v, ok := ch.commentFor.LoadAndDelete(commentID); ok {
		info, _ = v.(*commentInfo)
	}
	if psid == "" {
		slog.Warn("facebook: private reply sent but Meta returned no recipient id", "comment_id", commentID)
		return nil
	}
	ch.botSentAt.Store(psid, now)

	sb := ch.sales()
	if sb == nil {
		return nil
	}
	postID := msg.Metadata["post_id"]
	if _, err := sb.Store.Update(ctx, ch.pageID, psid, func(c *fbsales.Conversation) error {
		if info != nil {
			if c.Name == "" {
				c.SetName(info.name)
			}
			if postID == "" {
				postID = info.postID
			}
			c.Note("Khách (bình luận)", info.text)
		}
		sb.Rules.OnPrivateReply(c, postID, commentID, now)
		if personaName != "" {
			c.Persona = personaName
		}
		c.Note("Bot (công khai)", public)
		c.Note("Bot", text)
		return nil
	}); err != nil {
		slog.Warn("facebook sales: cannot record a private reply", "psid", psid, "error", err)
	}
	slog.Info("facebook sales: private reply sent to a commenter", "comment_id", commentID, "psid", psid)
	return nil
}

// cleanPrivateReplies drops comment bookkeeping older than a day.
func (ch *Channel) cleanPrivateReplies(now time.Time) {
	ch.commentFor.Range(func(k, v any) bool {
		if c, ok := v.(*commentInfo); !ok || now.Sub(c.at) > dedupTTL {
			ch.commentFor.Delete(k)
		}
		return true
	})
	for _, m := range []*sync.Map{&ch.privateSent, &ch.personPostReplied} {
		m.Range(func(k, v any) bool {
			if t, ok := v.(time.Time); !ok || now.Sub(t) > dedupTTL {
				m.Delete(k)
			}
			return true
		})
	}
}

// --- which comments deserve a private reply ---

// interestWords mark a comment as a question or a show of interest even when
// it otherwise looks like a list of tagged names.
var interestWords = []string{
	"giá", "ib", "inb", "inbox", "check", "quan tâm", "tư vấn", "bao nhiêu", "xin", "thông tin",
	"info", "địa chỉ", "ở đâu", "mua", "thuê", "căn", "sđt", "zalo", "pn", "lô", "nhà", "đất",
}

// commentWorthAnswering is the rule for which comments get a private reply:
//   - not when, leaving out @mentions, no letter or digit is left (only
//     emoji, stickers, punctuation);
//   - not when it reads as tagged friends only: 2–8 words, each starting
//     with a capital letter, no digit, no "?", and no word of interest
//     ("Nguyễn Văn An Trần Bình" is tags; "Giá Bao Nhiêu" is a question).
func commentWorthAnswering(text string) bool {
	var words []string
	for _, w := range strings.Fields(text) {
		if strings.HasPrefix(w, "@") {
			continue
		}
		words = append(words, w)
	}
	rest := strings.Join(words, " ")
	if !strings.ContainsFunc(rest, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return false
	}
	return !looksLikeTags(words)
}

func looksLikeTags(words []string) bool {
	if len(words) < 2 || len(words) > 8 {
		return false
	}
	joined := strings.Join(words, " ")
	if strings.ContainsFunc(joined, func(r rune) bool { return r == '?' || unicode.IsDigit(r) }) {
		return false
	}
	low := " " + strings.Join(strings.FieldsFunc(strings.ToLower(joined), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ") + " "
	for _, k := range interestWords {
		if strings.Contains(low, " "+k+" ") {
			return false
		}
	}
	for _, w := range words {
		r, _ := utf8.DecodeRuneInString(w)
		if !unicode.IsUpper(r) {
			return false
		}
	}
	return true
}
