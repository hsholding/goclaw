package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const (
	// ZProfileKeyEnv holds the Bearer key the zProfile machine sends.
	ZProfileKeyEnv = "GOCLAW_ZPROFILE_KEY"
	// ZProfileLinkGroupEnv is where customers without a number go, as
	// "channel:chatID" (owner, 11/12: the group CHIẾN DỊCH AK TOWER, where
	// any salesperson may write to them on Facebook). Unset: the report group.
	ZProfileLinkGroupEnv = "GOCLAW_ZPROFILE_LINK_GROUP"
	// ZProfileAlertEnv is the directory code of who hears that zProfile went
	// quiet (default HS0001, the owner).
	ZProfileAlertEnv = "GOCLAW_ZPROFILE_ALERT_TO"
	// zProfileQuiet is how long zProfile may say nothing, in working hours,
	// before the owner is told.
	zProfileQuiet = 2 * time.Hour
)

// wireZProfileLeads completes the zProfile receiver once channels exist.
// Customers go into the Facebook customer table and the reports to the same
// group as the Facebook bot's numbers (GOCLAW_FBSALES_REPORT_TO).
func wireZProfileLeads(ctx context.Context, h *httpapi.ZProfileLeadHandler, msgBus *bus.MessageBus, channelMgr *channels.Manager, st *fbsales.Store, instances store.ChannelInstanceStore) {
	if h == nil || msgBus == nil || channelMgr == nil || st == nil {
		return
	}
	channel, chatID, _ := strings.Cut(strings.TrimSpace(os.Getenv(FBSalesReportEnv)), ":")
	if channel == "" || chatID == "" {
		slog.Warn("zprofile: no report group set; deliveries are refused until " + FBSalesReportEnv + " is set")
		return
	}
	pages := fbSalesPages(instances)
	page := func(ctx context.Context) string {
		if ps := pages(ctx); len(ps) > 0 {
			return ps[0].PageID
		}
		return ""
	}
	linkChannel, linkChat, _ := strings.Cut(strings.TrimSpace(os.Getenv(ZProfileLinkGroupEnv)), ":")
	if linkChannel == "" || linkChat == "" {
		linkChannel, linkChat = channel, chatID
	}
	send := func(ctx context.Context, kind string, out *fbsales.ZOutcome) error {
		// With a number: the admin group hands the customer to a sale.
		// Without one: the campaign group, where any sale writes on Facebook.
		ch, chat := channel, chatID
		if out.Conv.AnyPhone() == "" {
			ch, chat = linkChannel, linkChat
		}
		tenantID, _ := channelMgr.ChannelTenantID(ch)
		if !msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  ch,
			ChatID:   chat,
			Content:  composeZProfileReport(kind, out),
			TenantID: tenantID,
			Metadata: map[string]string{"group_id": chat},
		}) {
			return fmt.Errorf("the send queue is full")
		}
		slog.Info("zprofile: customer reported", "kind", kind, "psid", out.PSID, "merged", out.Merged, "to", ch+":"+chat)
		return nil
	}
	w := &zProfileWatch{}
	h.SetProcessor(st, page, send, w.saw)
	alertTo := strings.ToUpper(strings.TrimSpace(os.Getenv(ZProfileAlertEnv)))
	if alertTo == "" {
		alertTo = "HS0001"
	}
	go w.run(ctx, hsStudioSender(msgBus, channelMgr), alertTo)
	slog.Info("zprofile: receiver wired", "report_to", channel+":"+chatID, "no_phone_to", linkChannel+":"+linkChat, "alert_to", alertTo)
}

// zProfileWatch tells the owner when zProfile has been silent for
// zProfileQuiet during working hours, and again when it is back.
type zProfileWatch struct {
	mu      sync.Mutex
	last    time.Time
	alerted bool
	back    bool
}

func (w *zProfileWatch) saw(t time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last = t
	if w.alerted {
		w.alerted, w.back = false, true
	}
}

// due says what to tell the owner now: "quiet", "back" or "".
func (w *zProfileWatch) due(now time.Time) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.back {
		w.back = false
		return "back"
	}
	if w.last.IsZero() {
		// Nothing heard since the gateway started: zProfile may not be set
		// up yet, so there is nothing to miss.
		return ""
	}
	h := now.In(antcrm.Zone).Hour()
	if !w.alerted && h >= 8 && h < 21 && now.Sub(w.last) >= zProfileQuiet {
		w.alerted = true
		return "quiet"
	}
	return ""
}

func (w *zProfileWatch) run(ctx context.Context, send func(context.Context, string, string) error, to string) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			var text string
			switch w.due(now) {
			case "quiet":
				w.mu.Lock()
				last := w.last
				w.mu.Unlock()
				text = "⚠️ **zProfile** (máy desktop-pc) đã " + fmt.Sprintf("%.0f", now.Sub(last).Hours()) +
					" tiếng chưa gửi gì cho em (lần cuối " + last.In(antcrm.Zone).Format("15:04 02/01") +
					"). Anh kiểm tra giúp em máy còn chạy không ạ."
			case "back":
				text = "✅ zProfile đã gửi lại cho em, máy chạy bình thường."
			default:
				continue
			}
			sctx, cancel := context.WithTimeout(ctx, time.Minute)
			if err := send(sctx, to, text); err != nil {
				slog.Warn("zprofile: watch message not sent", "to", to, "error", err)
			}
			cancel()
		}
	}
}

// composeZProfileReport is the group message for one zProfile customer, in
// the same shape and colours as the Facebook bot's report.
func composeZProfileReport(kind string, out *fbsales.ZOutcome) string {
	c := out.Conv
	name := c.Name
	if name == "" {
		name = "(chưa rõ tên)"
	}
	var b strings.Builder
	switch kind {
	case fbsales.ZReportReturned:
		b.WriteString("🔁 **Khách cũ quay lại nhắn**")
	case fbsales.ZReportLink:
		b.WriteString("💬 **Khách Facebook chưa để lại số**")
	default:
		b.WriteString("📞 **Khách Facebook có số**")
	}
	fmt.Fprintf(&b, "\n• Tên: %s", oneLine(name, 80))
	if p := c.AnyPhone(); p != "" {
		fmt.Fprintf(&b, "\n• SĐT: **%s**", p)
		switch c.PhoneSource {
		case fbsales.PhoneFromCustomer:
			b.WriteString(" — {green}khách để lại{/green}")
		case fbsales.PhoneFromZProfile:
			b.WriteString(" — {orange}zProfile tự lấy, khách chưa tự cho số{/orange}")
		}
		if c.Carrier != "" {
			fmt.Fprintf(&b, " (%s)", oneLine(c.Carrier, 40))
		}
	}
	if kind == fbsales.ZReportReturned && !out.ReportedBefore.IsZero() {
		fmt.Fprintf(&b, "\n• Đã báo nhóm: %s", out.ReportedBefore.In(antcrm.Zone).Format("02/01/2006"))
	}
	if !c.ZLastMsgAt.IsZero() {
		fmt.Fprintf(&b, "\n• Khách nhắn: %s", c.ZLastMsgAt.In(antcrm.Zone).Format("15:04 02/01"))
	}
	if out.Merged {
		fmt.Fprintf(&b, "\n• Bot trang đã trò chuyện với khách này (tư vấn: %s)", fbsales.PersonaOf(c).Name)
	} else {
		b.WriteString("\n• Nguồn: zProfile")
	}
	noPhone := c.AnyPhone() == ""
	// The chat link opens the page inbox, for the admins; the campaign group
	// writes from personal Facebook accounts, so it gets the profile only.
	if link := c.ZThreadLink; link != "" && !noPhone {
		fmt.Fprintf(&b, "\n• Mở chat: %s", link)
	}
	if link := c.ZProfileLink; link != "" {
		fmt.Fprintf(&b, "\n• Facebook khách: %s", link)
	}
	if out.MaybeSame != "" {
		b.WriteString("\n• {small}Có thể trùng một khách bot đang chăm cùng tên, nhắn cùng lúc.{/small}")
	}
	if kind != fbsales.ZReportReturned {
		if len(c.ZMessages) > 0 || c.ZPageLast != "" {
			b.WriteString("\n\n**Trò chuyện gần nhất:**")
			for _, m := range c.ZMessages {
				b.WriteString("\n" + colorTranscriptLine("Khách: "+oneLine(m, 300)))
			}
			if c.ZPageLast != "" {
				// Bot or staff: zProfile cannot tell, so "Trang".
				b.WriteString("\n{green}**📄 Trang:** " + oneLine(c.ZPageLast, 300) + "{/green}")
			}
		}
		if noPhone {
			b.WriteString("\n\n**Khách nhắn tin không để số điện thoại — sale chủ động liên hệ khách qua Facebook cá nhân, chào dự án A&K. Không giới hạn sale.**")
		} else {
			b.WriteString("\n\n{small}Anh Thành, anh Pháp hoặc chị Mai giao khách này cho sale giúp em.{/small}")
		}
	} else if len(c.ZMessages) > 0 {
		b.WriteString("\n" + colorTranscriptLine("Khách: "+oneLine(c.ZMessages[len(c.ZMessages)-1], 300)))
	}
	return b.String()
}

// oneLine trims text to at most n runes on one line, and strips the colour
// tags a sender could use to restyle the report.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.NewReplacer("{", "(", "}", ")").Replace(s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
