package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
)

// ZProfileKeyEnv holds the Bearer key the zProfile machine sends.
const ZProfileKeyEnv = "GOCLAW_ZPROFILE_KEY"

// wireZProfileLeads completes the zProfile receiver once channels exist:
// a lead goes to the same group as the Facebook bot's numbers
// (GOCLAW_FBSALES_REPORT_TO), unless the Facebook bot already reported it.
func wireZProfileLeads(h *httpapi.ZProfileLeadHandler, msgBus *bus.MessageBus, channelMgr *channels.Manager, st *fbsales.Store) {
	if h == nil || msgBus == nil || channelMgr == nil {
		return
	}
	channel, chatID, _ := strings.Cut(strings.TrimSpace(os.Getenv(FBSalesReportEnv)), ":")
	if channel == "" || chatID == "" {
		slog.Warn("zprofile: no report group set; leads are refused until " + FBSalesReportEnv + " is set")
		return
	}
	var known func(context.Context, string) bool
	if st != nil {
		known = func(ctx context.Context, phone string) bool {
			ok, err := st.HasReportedPhone(ctx, phone)
			if err != nil {
				slog.Warn("zprofile: cannot check the Facebook bot's numbers", "error", err)
			}
			return ok
		}
	}
	h.SetProcessor(func(ctx context.Context, lead *httpapi.ZProfileLead) error {
		tenantID, _ := channelMgr.ChannelTenantID(channel)
		if !msgBus.TryPublishOutbound(bus.OutboundMessage{
			Channel:  channel,
			ChatID:   chatID,
			Content:  composeZProfileLead(lead, time.Now()),
			TenantID: tenantID,
			Metadata: map[string]string{"group_id": chatID},
		}) {
			return fmt.Errorf("the send queue is full")
		}
		slog.Info("zprofile: lead reported", "uid", lead.UID)
		return nil
	}, known)
	slog.Info("zprofile: lead receiver wired", "report_to", channel+":"+chatID)
}

// composeZProfileLead is the group message, in the same shape and colours
// as the Facebook bot's report. now is used when the timestamp is missing.
func composeZProfileLead(l *httpapi.ZProfileLead, now time.Time) string {
	name := strings.TrimSpace(l.NameInbox)
	if name == "" {
		name = strings.TrimSpace(l.NameFB)
	}
	if name == "" {
		name = "(chưa rõ tên)"
	}
	var b strings.Builder
	b.WriteString("📞 **Khách Facebook để lại số** {small}(zProfile){/small}")
	fmt.Fprintf(&b, "\n• Tên: %s", oneLine(name, 80))
	if fb := strings.TrimSpace(l.NameFB); fb != "" && fb != name {
		fmt.Fprintf(&b, " (Facebook: %s)", oneLine(fb, 80))
	}
	if l.Phone != nil {
		fmt.Fprintf(&b, "\n• SĐT: **%s**", *l.Phone)
	}
	at := now
	ts := strings.TrimSpace(l.Timestamp)
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		at = t
	} else if t, err := time.ParseInLocation("2006-01-02T15:04:05", ts, antcrm.Zone); err == nil {
		at = t
	}
	fmt.Fprintf(&b, "\n• Lúc: %s", at.In(antcrm.Zone).Format("15:04 02/01"))
	if link := strings.TrimSpace(l.FBLink); strings.HasPrefix(link, "https://") {
		fmt.Fprintf(&b, "\n• Facebook khách: %s", link)
	}
	lines := l.LastMessages
	if len(lines) == 0 && strings.TrimSpace(l.FirstMessage) != "" {
		lines = []httpapi.ZProfileLine{{From: "customer", Text: l.FirstMessage}}
	}
	if len(lines) > 0 {
		b.WriteString("\n\n**Trò chuyện gần nhất:**")
		for _, m := range lines {
			if m.IsCustomer() {
				b.WriteString("\n" + colorTranscriptLine("Khách: "+oneLine(m.Text, 300)))
			} else {
				b.WriteString("\n" + colorTranscriptLine("Nhân viên: "+oneLine(m.Text, 300)))
			}
		}
	}
	b.WriteString("\n\n{small}Anh Thành, anh Pháp hoặc chị Mai giao khách này cho sale giúp em.{/small}")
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
