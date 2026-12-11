package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

func TestComposeZProfileReport(t *testing.T) {
	c := &fbsales.Conversation{
		PSID: "zp_61592996250140", Name: "Thanh Thủy", Phone: "0937595586",
		PhoneSource: fbsales.PhoneFromZProfile, Carrier: "MobiFone",
		ZThreadLink:  "https://business.facebook.com/latest/inbox/all?selected_item_id=61592996250140",
		ZProfileLink: "https://www.facebook.com/profile.php?id=61592996250140",
		ZLastMsgAt:   time.Date(2026, 12, 11, 10, 35, 0, 0, time.FixedZone("ICT", 7*3600)),
		ZMessages:    []string{"Chị cho em {red}xin bảng giá"},
		ZPageLast:    "Dạ em gửi chị ạ",
	}
	msg := composeZProfileReport(fbsales.ZReportPhone, &fbsales.ZOutcome{Conv: c, PSID: c.PSID})
	for _, want := range []string{
		"📞 **Khách Facebook có số**",
		"• SĐT: **0937595586** — {orange}zProfile tự lấy, khách chưa tự cho số{/orange} (MobiFone)",
		"• Khách nhắn: 10:35 11/12",
		"• Mở chat: https://business.facebook.com/",
		"• Facebook khách: https://www.facebook.com/profile.php?id=61592996250140",
		"{red}**🙋 Khách:** Chị cho em (red)xin bảng giá{/red}",
		"{green}**📄 Trang:** Dạ em gửi chị ạ{/green}",
		"giao khách này cho sale",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in\n%s", want, msg)
		}
	}
	c.Phone, c.PhoneSource = "", ""
	msg = composeZProfileReport(fbsales.ZReportLink, &fbsales.ZOutcome{Conv: c, PSID: c.PSID})
	if !strings.Contains(msg, "chưa để lại số") || strings.Contains(msg, "SĐT") || strings.Contains(msg, "Mở chat") ||
		!strings.Contains(msg, "sale chủ động liên hệ khách qua Facebook cá nhân") || strings.Contains(msg, "giao khách này") ||
		!strings.Contains(msg, "• Facebook khách: https://www.facebook.com/profile.php?id=61592996250140") {
		t.Errorf("link report:\n%s", msg)
	}
}

func TestZProfileWatchTellsOnceWhenQuietAndWhenBack(t *testing.T) {
	zone := time.FixedZone("ICT", 7*3600)
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, zone)
	w := &zProfileWatch{last: start}
	if got := w.due(start.Add(time.Hour)); got != "" {
		t.Fatalf("1h: %q", got)
	}
	if got := w.due(start.Add(2*time.Hour + time.Minute)); got != "quiet" {
		t.Fatalf("2h: %q", got)
	}
	if got := w.due(start.Add(3 * time.Hour)); got != "" {
		t.Fatalf("told twice: %q", got)
	}
	w.saw(start.Add(3 * time.Hour))
	if got := w.due(start.Add(3*time.Hour + time.Minute)); got != "back" {
		t.Fatalf("back: %q", got)
	}
	if got := (&zProfileWatch{}).due(start.Add(5 * time.Hour)); got != "" {
		t.Fatalf("never heard from: %q", got)
	}
	night := &zProfileWatch{last: time.Date(2026, 12, 11, 19, 0, 0, 0, zone)}
	if got := night.due(time.Date(2026, 12, 11, 22, 0, 0, 0, zone)); got != "" {
		t.Fatalf("night: %q", got)
	}
}
