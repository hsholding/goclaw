package facebook

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// SalesBackend is what the selling rules need from outside the channel: where
// conversations are kept and who hears about a phone number. The gateway sets
// it at start-up; without it the sales mode stays off even when configured.
type SalesBackend struct {
	Store *fbsales.Store
	Rules fbsales.Rules
	// ReportPhone tells the team a customer left a number. transcript is the
	// conversation so far, newest last.
	ReportPhone func(ctx context.Context, pageName string, c *fbsales.Conversation) error
}

var salesBackend atomic.Pointer[SalesBackend]

// SetSalesBackend installs the sales backend for every Facebook page.
func SetSalesBackend(b *SalesBackend) { salesBackend.Store(b) }

const salesTick = 20 * time.Second

// SalesPage is a running page with the selling rules on.
type SalesPage struct {
	PageID string
	Name   string // the channel instance name
}

// SalesPages lists the running pages with sales enabled, for jobs outside
// the channel such as the daily report.
func SalesPages() []SalesPage {
	globalRouter.mu.RLock()
	defer globalRouter.mu.RUnlock()
	var out []SalesPage
	for id, ch := range globalRouter.instances {
		if ch.config.Sales.Enabled {
			out = append(out, SalesPage{PageID: id, Name: ch.Name()})
		}
	}
	return out
}

func (ch *Channel) sales() *SalesBackend {
	if !ch.config.Sales.Enabled {
		return nil
	}
	return salesBackend.Load()
}

// salesMessaging handles a Messenger event under the selling rules. It
// replaces the plain auto-reply path for pages with sales on.
func (ch *Channel) salesMessaging(ctx context.Context, sb *SalesBackend, event MessagingEvent) {
	now := messagingEventTime(event.Timestamp)
	if now.IsZero() {
		now = time.Now()
	}

	// The page itself wrote: either this bot (echoed back with our app id) or
	// a person answering from the inbox.
	if event.Message != nil && event.Message.IsEcho {
		psid := event.Recipient.ID
		if psid == "" || ch.isDup("echo:"+event.Message.MID) {
			return
		}
		byBot := ch.config.Sales.AppID != "" && strconv.FormatInt(event.Message.AppID, 10) == ch.config.Sales.AppID
		if _, err := sb.Store.Update(ctx, ch.pageID, psid, func(c *fbsales.Conversation) error {
			if byBot {
				// Counted when Send delivered it; the echo only confirms.
				c.LastBotAt = now
			} else {
				sb.Rules.OnHuman(c, now)
				c.Note("Nhân viên", event.Message.Text)
			}
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot record a page message", "error", err)
		}
		if !byBot {
			slog.Info("facebook sales: a person answered; the bot steps back", "page_id", ch.pageID, "psid", psid)
		}
		return
	}
	if event.Sender.ID == "" || event.Sender.ID == ch.pageID {
		return
	}
	psid := event.Sender.ID
	// Trial mode: with allow_from set, only those people get the bot; everyone
	// else is left to the staff exactly as before. Their id is logged so a
	// tester can be added.
	if !ch.IsAllowed(psid) {
		slog.Info("facebook sales: trial mode, customer left to staff", "psid", psid)
		return
	}

	ref := event.Referral
	if ref == nil && event.Message != nil {
		ref = event.Message.Referral
	}
	if event.Optin != nil && event.Optin.Token != "" {
		if _, err := sb.Store.Update(ctx, ch.pageID, psid, func(c *fbsales.Conversation) error {
			c.MarketingToken = event.Optin.Token
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot record an opt-in", "error", err)
		}
		return
	}

	text, key := "", ""
	var media []string
	switch {
	case event.Message != nil:
		key = "msg:" + event.Message.MID
		text = strings.TrimSpace(event.Message.Text)
		if len(event.Message.Attachments) > 0 && !ch.isDup(key+":media") {
			note := "[Khách gửi " + attachmentWords(event.Message.Attachments) + "]"
			if text == "" {
				text = note
			} else {
				text += "\n" + note
			}
			dctx, cancel := context.WithTimeout(ctx, time.Minute)
			media = downloadAttachments(dctx, event.Message.Attachments)
			cancel()
		}
	case event.Postback != nil:
		key = fmt.Sprintf("postback:%s:%d", psid, event.Timestamp)
		text = event.Postback.Title
	case ref != nil:
		// Opened the thread from an ad without writing yet: only remember it.
		if _, err := sb.Store.Update(ctx, ch.pageID, psid, func(c *fbsales.Conversation) error {
			markSource(c, ref)
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot record a referral", "error", err)
		}
		return
	}
	if text == "" || ch.isDup(key) {
		return
	}

	var first, fromComment bool
	var decision fbsales.Decision
	var newPhone bool
	var earlier []string
	conv, err := sb.Store.Update(ctx, ch.pageID, psid, func(c *fbsales.Conversation) error {
		markSource(c, ref)
		first = c.FirstCustomerAt.IsZero()
		// Answering the page's private reply to a comment: the page already
		// spoke, so no greeting, and the bot is told what was said.
		fromComment = first && !c.PrivateReplyAt.IsZero()
		if fromComment {
			earlier = append(earlier, c.Transcript...)
		}
		had := c.Phone
		decision = sb.Rules.OnCustomer(c, text, now)
		if decision == fbsales.AnswerLater {
			c.PendingMedia = append(c.PendingMedia, media...)
		}
		newPhone = had == "" && c.Phone != "" && !c.Reported
		return nil
	})
	if err != nil {
		slog.Warn("facebook sales: cannot record a customer message; answering anyway", "error", err)
		decision = fbsales.AnswerNow
	}

	greeted := ""
	if first && !fromComment && ch.config.Sales.Greeting != "" && decision != fbsales.Silent {
		greeted = ch.sendGreeting(psid)
	}
	if conv != nil && (conv.Name == "" || conv.MetaLink == "") {
		ch.learnName(sb, psid)
	}
	if newPhone && conv != nil {
		ch.reportPhone(sb, conv)
	}
	switch decision {
	case fbsales.AnswerNow:
		if fromComment && len(earlier) > 0 {
			text = commentOriginNote(earlier) + "\n\n" + text
		}
		if greeted != "" {
			text = greetedNote(greeted) + "\n\n" + text
		}
		ch.forwardToBot(psid, text, key, "", media...)
	case fbsales.AnswerLater:
		slog.Info("facebook sales: a person is on this conversation; waiting before answering",
			"psid", psid, "until", conv.AnswerAt)
	}
}

// customerLine tells the bot who it is talking to and how to address them.
func customerLine(c *fbsales.Conversation) string {
	if c.Name == "" && c.Gender == "" {
		return ""
	}
	line := "\n[Khách: "
	if c.Name != "" {
		line += c.Name + " — "
	}
	line += "gọi là \"" + c.CallName() + "\""
	if c.Gender != "" {
		line += ", " + c.Gender + " (theo " + c.GenderSource + ")"
	} else {
		line += ", chưa rõ giới tính"
	}
	return line + "]"
}

// learnName looks the customer's name up once and records what it tells.
func (ch *Channel) learnName(sb *SalesBackend, psid string) {
	go func() {
		ctx, cancel := context.WithTimeout(ch.stopCtx, 20*time.Second)
		defer cancel()
		name, link, err := ch.graphClient.GetConversationInfo(ctx, psid)
		if err != nil || (name == "" && link == "") {
			slog.Debug("facebook sales: customer name not found", "psid", psid, "error", err)
			return
		}
		if _, err := sb.Store.Update(store.WithTenantID(ctx, ch.TenantID()), ch.pageID, psid, func(c *fbsales.Conversation) error {
			if name != "" {
				c.SetName(name)
			}
			if link != "" {
				c.MetaLink = link
			}
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot record a customer name", "error", err)
		}
	}()
}

func markSource(c *fbsales.Conversation, ref *Referral) {
	if ref == nil {
		return
	}
	if strings.EqualFold(ref.Source, "ADS") {
		c.Source = "ad"
		if ref.AdID != "" {
			c.AdID = ref.AdID
		}
	}
}

func attachmentWords(list []Attachment) string {
	kinds := map[string]string{"image": "ảnh", "video": "video", "audio": "tin nhắn thoại", "file": "tệp"}
	var out []string
	for _, a := range list {
		w := kinds[a.Type]
		if w == "" {
			w = "tệp đính kèm"
		}
		out = append(out, w)
	}
	return strings.Join(out, ", ")
}

// forwardToBot hands a customer message (or a chase instruction) to the agent
// bound to this page.
func (ch *Channel) forwardToBot(psid, text, key, kind string, media ...string) {
	metadata := map[string]string{
		"fb_mode":    "messenger",
		"message_id": key,
		"page_id":    ch.pageID,
		"sender_id":  psid,
	}
	if kind != "" {
		metadata["fb_sales_kind"] = kind
	}
	if ch.config.MessengerOptions.SessionTimeout != "" {
		metadata["session_timeout"] = ch.config.MessengerOptions.SessionTimeout
	}
	persona := fbsales.PersonaFor(psid)
	header := ""
	if sb := ch.sales(); sb != nil {
		if c, err := sb.Store.Get(context.Background(), ch.pageID, psid); err == nil && c != nil {
			persona = fbsales.PersonaOf(c)
			header = customerLine(c)
		}
	}
	ch.HandleMessage(psid, psid, persona.Header()+header+"\n"+text, media, metadata, "direct")
}

// greetedNote tells the bot the page has just greeted the customer, so its
// first answer neither greets nor introduces itself a second time.
func greetedNote(greeting string) string {
	return "[Trang vừa tự gửi tin chào này cho khách: \"" + greeting + "\". " +
		"Tin của em KHÔNG chào lại, KHÔNG giới thiệu lại tên/HS Holding, không mở đầu bằng \"Dạ, em … bên HS Holding\": " +
		"vào thẳng câu trả lời cho điều khách hỏi.]"
}

// sendGreeting sends the page's greeting in the background and returns its text.
func (ch *Channel) sendGreeting(psid string) string {
	p := fbsales.PersonaFor(psid)
	text := strings.NewReplacer("{ten}", p.Name).Replace(ch.config.Sales.Greeting)
	go func() {
		ctx, cancel := context.WithTimeout(ch.stopCtx, 15*time.Second)
		defer cancel()
		ch.botSentAt.Store(psid, time.Now())
		if _, err := ch.graphClient.SendMessage(ctx, psid, text); err != nil {
			slog.Warn("facebook sales: greeting not sent", "psid", psid, "error", err)
			ch.handleAPIError(err)
		}
	}()
	return text
}

func (ch *Channel) reportPhone(sb *SalesBackend, conv *fbsales.Conversation) {
	if sb.ReportPhone == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(store.WithTenantID(ch.stopCtx, ch.TenantID()), time.Minute)
		defer cancel()
		if conv.Name == "" {
			if name, err := ch.graphClient.GetUserName(ctx, conv.PSID); err == nil && name != "" {
				conv.SetName(name)
				_, _ = sb.Store.Update(ctx, ch.pageID, conv.PSID, func(c *fbsales.Conversation) error {
					c.SetName(name)
					return nil
				})
			}
		}
		if err := sb.ReportPhone(ctx, ch.Name(), conv); err != nil {
			slog.Warn("facebook sales: phone number not reported", "psid", conv.PSID, "error", err)
			return
		}
		if _, err := sb.Store.Update(ctx, ch.pageID, conv.PSID, func(c *fbsales.Conversation) error {
			c.Reported = true
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot mark a number as reported", "error", err)
		}
	}()
}

// runSalesScheduler answers held messages nobody picked up and chases quiet
// customers on the owner's schedule.
func (ch *Channel) runSalesScheduler() {
	t := time.NewTicker(salesTick)
	defer t.Stop()
	for {
		select {
		case <-ch.stopCh:
			return
		case <-t.C:
			if sb := ch.sales(); sb != nil {
				ch.salesTick(sb, time.Now())
			}
		}
	}
}

func (ch *Channel) salesTick(sb *SalesBackend, now time.Time) {
	ctx := store.WithTenantID(ch.stopCtx, ch.TenantID())
	list, err := sb.Store.List(ctx, ch.pageID, now)
	if err != nil {
		slog.Warn("facebook sales: cannot read conversations", "error", err)
	}
	for _, c := range list {
		if sb.Rules.AnswerDue(c, now) {
			var pending string
			var held []string
			if _, err := sb.Store.Update(ctx, ch.pageID, c.PSID, func(c *fbsales.Conversation) error {
				pending, c.Pending, c.AnswerAt = c.Pending, "", time.Time{}
				held, c.PendingMedia = c.PendingMedia, nil
				return nil
			}); err != nil {
				slog.Warn("facebook sales: cannot take a held message", "error", err)
				continue
			}
			if pending != "" {
				slog.Info("facebook sales: nobody answered in time; the bot answers", "psid", c.PSID)
				ch.forwardToBot(c.PSID, pending, fmt.Sprintf("held:%s:%d", c.PSID, now.Unix()), "held", held...)
			}
			continue
		}
		next := sb.Rules.NextChase(c, now)
		if next.IsZero() || next.After(now) {
			continue
		}
		ok, marketing := sb.Rules.CanWrite(c, now)
		if !ok || marketing {
			// Marketing-message sending is not wired yet: past Meta's window
			// the chase waits for the customer instead.
			continue
		}
		var n int
		if _, err := sb.Store.Update(ctx, ch.pageID, c.PSID, func(c *fbsales.Conversation) error {
			sb.Rules.MarkChased(c, now, false)
			n = c.Chases
			return nil
		}); err != nil {
			slog.Warn("facebook sales: cannot record a chase", "error", err)
			continue
		}
		ch.forwardToBot(c.PSID, chaseInstruction(c, n, now, sb.Rules.Zone),
			fmt.Sprintf("chase:%s:%d", c.PSID, n), "chase")
	}
}

// chaseInstruction is what the bot is told when it is time to write to a
// quiet customer. It goes in as a system note, not as the customer's words.
func chaseInstruction(c *fbsales.Conversation, n int, now time.Time, zone *time.Location) string {
	quiet := now.Sub(c.LastCustomerAt).Round(time.Hour)
	var b strings.Builder
	fmt.Fprintf(&b, "[Hệ thống — không phải lời khách] Khách chưa để lại số điện thoại và đã im lặng %s. "+
		"Đây là lần nhắn bám đuổi thứ %d. Bây giờ là %s.", humanDuration(quiet), n, now.In(zone).Format("15:04 02/01"))
	// The conversation so far, so a chase follows on from what was said —
	// including conversations from before the bot, whose history the bot's
	// own session does not hold.
	if len(c.Transcript) > 0 {
		lines := c.Transcript
		if len(lines) > 8 {
			lines = lines[len(lines)-8:]
		}
		b.WriteString("\nTrò chuyện gần nhất (cũ → mới):")
		for _, l := range lines {
			b.WriteString("\n" + l)
		}
	}
	b.WriteString("\nTin bám đuổi phải NGẮN, đúng 3 phần trên cùng một đoạn: " +
		"(1) MỘT câu giải thích một ưu thế THẬT của A&K Tower, khác các tin trước — giá đang tốt, chính sách thanh toán " +
		"(cọc 50 triệu, 0 đồng đến khi nhận nhà, 1%/tháng), mua đầu tư vốn bỏ ra ít, hỗ trợ lãi suất/ân hạn gốc, ưu đãi tháng 12, quà Noel, tiến độ, pháp lý, tiện ích; " +
		"(2) MỘT câu hỏi ngắn; (3) câu xin số (nếu tin này có xin). Không mẹo chung, không nói chuyện dự án/khu vực khác, " +
		"không hứa ngừng nhắn. Khách từng nói muốn khu khác hoặc nhu cầu khác: vẫn hướng về A&K bằng góc giá tốt, vốn ít, " +
		"hỗ trợ nhiều, mua để đầu tư/cho thuê.")
	if n == 1 {
		b.WriteString("\nĐây là tin bám đuổi ĐẦU TIÊN: nếu câu hỏi cuối của khách chưa được trả lời bằng thông tin thật, " +
			"câu (1) trả lời đúng câu đó.")
	}
	b.WriteString("\n" + chaseOpener(c, n))
	if n%7 == 0 {
		// About 85% of chases ask for the number; this one only keeps the
		// conversation warm.
		b.WriteString("\nTin này KHÔNG xin số: chỉ phần (1) và (2).")
	} else {
		b.WriteString("\nPhần (3): câu xin số điện thoại NGẮN (tối đa khoảng 15 từ), in đậm bằng **...**. " + chaseAsks[(n-1)%len(chaseAsks)] +
			" Không lặp câu xin số của các tin trước (khách đã từ chối để số 2 lần thì bỏ phần này).")
	}
	return b.String()
}

// chaseAsks rotate how a chase asks for the number.
var chaseAsks = []string{
	"Lý do: chuyên viên gọi tư vấn (ví dụ \"**Chị cho em số, chuyên viên gọi tư vấn nhanh nhé?**\").",
	"Lý do: gửi tài liệu qua Zalo (ví dụ \"**Số Zalo của chị là gì, em gửi bảng giá nhé?**\").",
	"Lý do: gọi giải thích cụ thể (ví dụ \"**Chị tiện nghe máy số nào, em gọi giải thích kỹ ạ?**\").",
	"Lý do: gửi tài liệu qua Zalo (ví dụ \"**Chị để số Zalo, em gửi mặt bằng căn đẹp nhé?**\").",
	"Lý do: chuyên viên gọi tư vấn (ví dụ \"**Số điện thoại của chị là gì ạ, em gọi 5 phút?**\").",
	"Lý do: gọi giải thích cụ thể (ví dụ \"**Chị cho em số, em gọi tính dòng tiền giúp chị?**\").",
}

// chaseOpeners rotate how chases begin, so a customer does not get
// "Dạ anh Tuấn, …" every time. %[1]s is the call name starting a sentence
// ("Chị Lan"), %[2]s the same inside one ("chị Lan").
var chaseOpeners = []string{
	"Mở đầu tin bằng \"%[1]s ơi, …\".",
	"Mở đầu tin bằng \"Em chào %[2]s ạ, …\".",
	"Mở đầu thẳng bằng nội dung đáng giá (không chào), gọi \"%[2]s\" ở giữa hoặc cuối câu.",
	"Mở đầu bằng thời điểm trong ngày (ví dụ \"Sáng nay…\", \"Cuối tuần này…\") rồi gọi \"%[2]s\".",
	"Mở đầu tin bằng \"%[1]s à, …\".",
	"Mở đầu tin bằng \"%[1]s ơi, em <tên mình> đây ạ. …\".",
	"Mở đầu tin bằng \"Dạ %[2]s, …\".",
}

func chaseOpener(c *fbsales.Conversation, n int) string {
	name := c.CallName()
	title := name
	if r := []rune(name); len(r) > 0 {
		title = strings.ToUpper(string(r[0])) + string(r[1:])
	}
	return fmt.Sprintf(chaseOpeners[(max(n, 1)-1)%len(chaseOpeners)], title, name) +
		" Không mở đầu giống các tin trước của em trong cuộc trò chuyện."
}

func humanDuration(d time.Duration) string {
	h := int(d.Hours())
	if h < 24 {
		return fmt.Sprintf("%d giờ", max(h, 1))
	}
	return fmt.Sprintf("%d ngày", h/24)
}
