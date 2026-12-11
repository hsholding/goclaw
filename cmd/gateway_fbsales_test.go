package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/channels/facebook"
	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

type fbTestKV struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *fbTestKV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key], nil
}
func (k *fbTestKV) Set(_ context.Context, key, v string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[key] = v
	return nil
}
func (k *fbTestKV) Delete(_ context.Context, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}
func (k *fbTestKV) List(_ context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]string{}
	for a, b := range k.m {
		out[a] = b
	}
	return out, nil
}

func TestFBSalesCRMEntryIsOffByDefault(t *testing.T) {
	client := antcrm.NewClient("https://crm.example.vn", "k")
	t.Setenv(FBSalesCRMEnv, "")
	t.Setenv(FBSalesCRMActorEnv, "HS0001")
	if e := fbSalesCRMEntry(client); e != nil {
		t.Fatal("the CRM entry must be off unless turned on")
	}
	if link := fbSalesEnterCRM(context.Background(), nil, nil, &fbsales.Conversation{Phone: "0912345678"}); link != "" {
		t.Fatalf("off must not enter: %q", link)
	}

	t.Setenv(FBSalesCRMEnv, "on")
	e := fbSalesCRMEntry(client)
	if e == nil || e.Actor != "HS0001" || e.Source != "Facebook Messenger" {
		t.Fatalf("on: %+v", e)
	}
	t.Setenv(FBSalesCRMSourceEnv, "FB Ads")
	t.Setenv(FBSalesCRMActorEnv, "")
	if e := fbSalesCRMEntry(client); e == nil || e.Source != "FB Ads" || e.Actor != "" {
		t.Fatalf("source/actor from env: %+v", e)
	}
	if e := fbSalesCRMEntry(nil); e != nil {
		t.Fatal("no CRM connection: the entry stays off")
	}
}

func TestComposeFBLeadCarriesTheCRMLink(t *testing.T) {
	c := &fbsales.Conversation{PSID: "p", Name: "An", Phone: "0912345678", Source: "inbox", FirstCustomerAt: time.Now()}
	if strings.Contains(composeFBLead(c, ""), "Ant CRM") {
		t.Fatal("no link when not entered")
	}
	if msg := composeFBLead(c, "https://crm.example.vn/k/1"); !strings.Contains(msg, "Đã vào Ant CRM: https://crm.example.vn/k/1") {
		t.Fatalf("link missing:\n%s", msg)
	}
}

func TestComposeFBLeadNamesTheVideo(t *testing.T) {
	c := &fbsales.Conversation{PSID: "p", Name: "An", Phone: "0912345678", Source: "ad", AdID: "120250286126600497", FirstCustomerAt: time.Now()}
	if msg := composeFBLead(c, ""); !strings.Contains(msg, "• Nguồn: quảng cáo Messenger (mã QC 120250286126600497)") {
		t.Fatalf("before the name is known, the ID:\n%s", msg)
	}
	c.Ad = fbsales.AdInfo{Name: "Video Upload Mai - on Page HS", AdSet: "KH_All_26-55_KH_Bảo Hiểm - Video Mai - Khách HCM",
		Campaign: "#A-033 10.10.2026 Page HS - Camp AK Mai Video - Bản HCM", Link: "https://www.facebook.com/reel/1898406951354030/", Video: true}
	msg := composeFBLead(c, "")
	want := "• Nguồn: quảng cáo Messenger\n• Video: **Video Upload Mai - on Page HS**\n" +
		"• Chiến dịch: #A-033 10.10.2026 Page HS - Camp AK Mai Video - Bản HCM\n" +
		"• Nhóm QC: KH_All_26-55_KH_Bảo Hiểm - Video Mai - Khách HCM\n" +
		"• Xem video: https://www.facebook.com/reel/1898406951354030/\n• Nhắn lần đầu:"
	if !strings.Contains(msg, want) || strings.Contains(msg, "mã QC") {
		t.Fatalf("ad lines:\n%s", msg)
	}
	c.Ad.Video, c.Ad.Link, c.Ad.AdSet = false, "", ""
	if msg := composeFBLead(c, ""); !strings.Contains(msg, "• Quảng cáo: **Video Upload Mai - on Page HS**\n• Chiến dịch:") || strings.Contains(msg, "Nhóm QC") || strings.Contains(msg, "• Xem") {
		t.Fatalf("not a video, no set, no link:\n%s", msg)
	}
}

func TestComposeFBLeadCarriesTheChatLink(t *testing.T) {
	c := &fbsales.Conversation{PageID: "310948635434048", PSID: "p", Name: "An Nguyễn", Phone: "0912345678", Source: "inbox", FirstCustomerAt: time.Now()}
	msg := composeFBLead(c, "")
	if !strings.Contains(msg, "• Hộp thư: "+fbsales.InboxURL("310948635434048")+" (tìm tên: An Nguyễn)") || strings.Contains(msg, "• Chat:") {
		t.Fatalf("inbox line missing:\n%s", msg)
	}
	c.FBUserID = "100006033552285"
	c.FBLink = "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&business_id=1049509025861119&mailbox_id=310948635434048&selected_item_id=100006033552285&thread_type=FB_MESSAGE"
	msg = composeFBLead(c, "")
	if !strings.Contains(msg, "• Chat: "+c.FBLink) || strings.Contains(msg, "Hộp thư") {
		t.Fatalf("chat line missing:\n%s", msg)
	}
}

func TestFBSalesDailyRunSendsTheWorkbookOnce(t *testing.T) {
	ctx := context.Background()
	zone := time.FixedZone("ICT", 7*3600)
	rules := fbsales.DefaultRules(zone)
	st := fbsales.NewStore(&fbTestKV{})
	ws := t.TempDir()
	page := facebook.SalesPage{PageID: "page1", Name: "HS Holding"}
	at := func(s string) time.Time {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", s, zone)
		return tm
	}
	var sent []bus.OutboundMessage
	send := func(m bus.OutboundMessage) bool { sent = append(sent, m); return true }
	run := func(now time.Time) bool {
		return fbSalesDailyRun(ctx, st, rules, page, now, 8, 0, "zalo_personal", "g1", ws, send)
	}

	// No conversations: nothing goes out.
	if run(at("2026-12-04 08:00")) || len(sent) != 0 {
		t.Fatal("an empty page must send nothing")
	}
	if _, err := st.Update(ctx, "page1", "u1", func(c *fbsales.Conversation) error {
		c.Name = "Lan"
		rules.OnCustomer(c, "giá sao em, 0912345678", at("2026-12-04 20:00"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if run(at("2026-12-05 07:59")) {
		t.Fatal("sent before 08:00")
	}
	if !run(at("2026-12-05 08:00")) || len(sent) != 1 {
		t.Fatalf("not sent at 08:00: %d", len(sent))
	}
	m := sent[0]
	if m.Channel != "zalo_personal" || m.ChatID != "g1" || m.Metadata["group_id"] != "g1" {
		t.Errorf("target = %+v", m)
	}
	if !strings.Contains(m.Content, "Tổng 1 khách") || !strings.Contains(m.Content, fbsales.StatusPhone+": 1") {
		t.Errorf("caption = %s", m.Content)
	}
	if len(m.Media) != 1 || filepath.Dir(m.Media[0].URL) != filepath.Join(ws, "exports") ||
		!strings.HasSuffix(m.Media[0].URL, ".xlsx") {
		t.Fatalf("media = %+v", m.Media)
	}
	if _, err := os.Stat(m.Media[0].URL); err != nil {
		t.Fatal(err)
	}
	if run(at("2026-12-05 08:01")) || run(at("2026-12-05 10:00")) || len(sent) != 1 {
		t.Fatal("sent twice the same day")
	}

	// The queue is full: the claim is given back and the file removed.
	full := func(bus.OutboundMessage) bool { return false }
	if fbSalesDailyRun(ctx, st, rules, page, at("2026-12-06 08:00"), 8, 0, "zalo_personal", "g1", ws, full) {
		t.Fatal("reported sent on a full queue")
	}
	if !run(at("2026-12-06 08:01")) || len(sent) != 2 {
		t.Fatal("not retried after a full queue")
	}
}

// The group sees the customer's words in red and the staff's in green.
func TestComposeFBLeadColoursWhoSaidWhat(t *testing.T) {
	c := &fbsales.Conversation{Name: "Thanh Vo", Phone: "0901234567"}
	c.Note("Khách", "Điều kiện CIC thế nào?")
	c.Note("Bot", "Em chào anh")
	c.Note("Nhân viên", "Ko bị nợ xấu là dc anh")
	msg := composeFBLead(c, "")
	for _, want := range []string{
		"{red}**🙋 Khách:** Điều kiện CIC thế nào?{/red}",
		"{green}**👤 Sale:** Ko bị nợ xấu là dc anh{/green}",
		"🤖 Bot: Em chào anh",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in\n%s", want, msg)
		}
	}
}
