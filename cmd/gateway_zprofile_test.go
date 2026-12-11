package cmd

import (
	"strings"
	"testing"
	"time"

	httpapi "github.com/nextlevelbuilder/goclaw/internal/http"
)

func TestComposeZProfileLead(t *testing.T) {
	phone := "0979671867"
	l := &httpapi.ZProfileLead{
		NameInbox: "Thạch Thủy", NameFB: "Thạch Thủy", FBLink: "https://www.facebook.com/x/",
		Phone: &phone, Timestamp: "2026-12-11T10:35:00",
		LastMessages: []httpapi.ZProfileLine{
			{From: "customer", Text: "Số chị {red}0979671867"},
			{From: "page", Text: "Dạ em gọi chị ngay"},
		},
	}
	msg := composeZProfileLead(l, time.Now())
	for _, want := range []string{
		"• SĐT: **0979671867**",
		"• Lúc: 10:35 11/12",
		"• Facebook khách: https://www.facebook.com/x/",
		"{red}**🙋 Khách:** Số chị (red)0979671867{/red}",
		"{green}**👤 Sale:** Dạ em gọi chị ngay{/green}",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in\n%s", want, msg)
		}
	}
}
