package fbsales

import (
	"context"
	"strings"
	"testing"
	"time"
)

func reportFixture(now time.Time) []*Conversation {
	chasing := &Conversation{PageID: "310948635434048", PSID: "chase", Name: "Lan", GivenName: "Lan", Gender: "nữ", GenderSource: "tên",
		CustomerMsgs: 4, BotMsgs: 3, StaffMsgs: 1, Source: "comment",
		FirstCustomerAt: now.Add(-3 * time.Hour), LastCustomerAt: now.Add(-3 * time.Hour), LastBotAt: now.Add(-170 * time.Minute)}
	for _, l := range []string{"Khách: một", "Bot: chào", "Khách: hai", "Khách (bình luận): ba", "Nhân viên: dạ", "Khách: bốn"} {
		chasing.Transcript = append(chasing.Transcript, l)
	}
	return []*Conversation{
		{PSID: "closed", Name: "Cũ", Source: "inbox",
			FirstCustomerAt: now.Add(-72 * time.Hour), LastCustomerAt: now.Add(-72 * time.Hour)},
		chasing,
		{PageID: "310948635434048", FBUserID: "100006033552285", FBLink: "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&business_id=1049509025861119&mailbox_id=310948635434048&selected_item_id=100006033552285&thread_type=FB_MESSAGE", PSID: "phone", Name: "Hùng", GivenName: "Hùng", Gender: "nam", GenderSource: "khách tự xưng", Source: "ad", AdID: "123", Ad: AdInfo{Name: "2 VIDEO KHÁNH 4.12 MES", AdSet: "KH_NAM_TRE_26-35_HCM_"}, Phone: "0912345678", Reported: true,
			FirstCustomerAt: now.Add(-time.Hour), AdStartAt: now.Add(-time.Hour), LastCustomerAt: now.Add(-time.Hour)},
		{PSID: "wait", Source: "inbox", FirstCustomerAt: now.Add(-10 * time.Minute), LastCustomerAt: now.Add(-time.Minute),
			LastHumanAt: now.Add(-5 * time.Minute), AnswerAt: now.Add(4 * time.Minute), Pending: "còn không"},
		{PSID: "stop", Source: "inbox", Stopped: true, FirstCustomerAt: now.Add(-2 * time.Hour), LastCustomerAt: now.Add(-time.Hour)},
		// Came from an ad three days ago: Meta's 7-day window keeps the chase on.
		{PSID: "ad3", Source: "ad", FirstCustomerAt: now.Add(-72 * time.Hour), AdStartAt: now.Add(-72 * time.Hour),
			LastCustomerAt: now.Add(-72 * time.Hour)},
	}
}

func TestDailyReportStatusesAndColumns(t *testing.T) {
	r := DefaultRules(zone)
	now := at("2026-12-05 08:00")
	convs := reportFixture(now)
	sheets := r.DailyReport("HS Holding", convs, now)
	if len(sheets) != 2 || sheets[0].Name != "Khách hàng" || sheets[1].Name != "Tổng hợp" {
		t.Fatalf("sheets = %+v", sheets)
	}
	cust := sheets[0]
	if len(cust.Headers) != 22 || cust.Headers[19] != "Link chat" || cust.Headers[20] != "Trang cá nhân" || cust.Headers[21] != "Link Meta API" || cust.Headers[1] != "Gọi là" || cust.Headers[2] != "Giới tính" || cust.Headers[4] != "SĐT" ||
		cust.Headers[11] != "Tin khách gửi" || cust.Headers[12] != "Tin trang gửi (bot)" ||
		cust.Headers[13] != "Tin trang gửi (nhân viên)" || cust.Headers[18] != "3 câu khách gần nhất" {
		t.Fatalf("headers = %v", cust.Headers)
	}
	if len(cust.Rows) != len(convs) {
		t.Fatalf("rows = %d", len(cust.Rows))
	}
	got := map[string][]any{}
	var order []string
	for _, row := range cust.Rows {
		got[row[0].(string)] = row
		if len(row) != len(cust.Headers) {
			t.Fatalf("row has %d cells, headers %d", len(row), len(cust.Headers))
		}
		order = append(order, row[3].(string))
	}
	// Report order: phone, chasing (×2), waiting, stopped, closed.
	want := []string{StatusPhone, StatusChasing, StatusChasing, StatusWaiting, StatusStopped, StatusClosed}
	if strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("order = %v", order)
	}
	hung := got["Hùng"]
	if hung[4] != "0912345678" || hung[5] != "Quảng cáo Messenger: 2 VIDEO KHÁNH 4.12 MES (nhóm KH_NAM_TRE_26-35_HCM_)" || hung[17] != "Có" {
		t.Errorf("phone row = %v", hung)
	}
	if hung[1] != "anh Hùng" || hung[2] != "Nam (khách tự xưng)" {
		t.Errorf("call name / gender = %v / %v", hung[1], hung[2])
	}
	if hung[6] != PersonaFor("phone").Name {
		t.Errorf("persona = %v", hung[6])
	}
	lan := got["Lan"]
	if lan[5] != "Bình luận" || lan[17] != "Chưa" {
		t.Errorf("chasing row = %v", lan)
	}
	if lan[1] != "chị Lan" || lan[2] != "Nữ (theo tên)" {
		t.Errorf("call name / gender = %v / %v", lan[1], lan[2])
	}
	if lan[11] != 4 || lan[12] != 3 || lan[13] != 1 {
		t.Errorf("message counts = %v %v %v", lan[11], lan[12], lan[13])
	}
	if lan[15] == nil {
		t.Errorf("a chased customer must show the next chase")
	}
	if !strings.HasPrefix(lan[16].(string), "Còn") {
		t.Errorf("window = %v", lan[16])
	}
	if hung[19] != "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&business_id=1049509025861119&mailbox_id=310948635434048&selected_item_id=100006033552285&thread_type=FB_MESSAGE" || hung[20] != "https://www.facebook.com/100006033552285" {
		t.Errorf("links with a known id = %v / %v", hung[19], hung[20])
	}
	if lan[19] != InboxURL("310948635434048") || lan[20] != "" {
		t.Errorf("links without an id = %v / %v", lan[19], lan[20])
	}
	if lan[18] != "hai\nba\nbốn" {
		t.Errorf("last customer lines = %q", lan[18])
	}
	if lan[7] != "05:00 05/12/2026" {
		t.Errorf("first contact = %v", lan[7])
	}
	if old := got["Cũ"]; old[16] != "Hết" || old[15] != nil || old[1] != "anh/chị" || old[2] != "Chưa rõ" || old[11] != 0 {
		t.Errorf("closed row = %v", old)
	}
	sum := map[string]any{}
	for _, row := range sheets[1].Rows {
		if k, _ := row[0].(string); k != "" {
			sum[k] = row[1]
		}
	}
	if sum["Tổng số khách"] != 6 || sum[StatusChasing] != 2 || sum[StatusPhone] != 1 || sum[StatusClosed] != 1 {
		t.Errorf("summary = %v", sum)
	}
	if rules := r.RulesText(); len(rules) != 5 || !strings.Contains(rules[0], "7 ngày") ||
		!strings.Contains(rules[2], "sáng 8–11h") || !strings.Contains(rules[3], "5 phút") {
		t.Errorf("rules = %v", rules)
	}
	caption := r.DailyCaption("HS Holding", convs, now)
	if !strings.Contains(caption, "Tổng 6 khách") || !strings.Contains(caption, StatusChasing+": 2") {
		t.Errorf("caption = %s", caption)
	}
}

func TestDailyScheduleWindow(t *testing.T) {
	cases := []struct {
		at   string
		due  bool
		date string
	}{
		{"2026-12-05 07:59", false, ""},
		{"2026-12-05 08:00", true, "2026-12-05"},
		{"2026-12-05 11:59", true, "2026-12-05"},
		{"2026-12-05 12:00", false, ""},
		{"2026-12-05 23:00", false, ""},
	}
	for _, c := range cases {
		date, due := DailyDue(at(c.at), 8, 0, zone)
		if due != c.due || date != c.date {
			t.Errorf("%s: due=%v date=%q", c.at, due, date)
		}
	}
	// 01:30 UTC is 08:30 in Vietnam.
	if date, due := DailyDue(time.Date(2026, 12, 5, 1, 30, 0, 0, time.UTC), 8, 0, zone); !due || date != "2026-12-05" {
		t.Errorf("zone not applied: %v %q", due, date)
	}

	for in, want := range map[string][3]any{
		"": {8, 0, true}, "off": {0, 0, false}, "OFF": {0, 0, false}, "07:30": {7, 30, true},
	} {
		h, m, on, err := ParseDailyAt(in)
		if err != nil || h != want[0] || m != want[1] || on != want[2] {
			t.Errorf("ParseDailyAt(%q) = %d %d %v %v", in, h, m, on, err)
		}
	}
	if _, _, _, err := ParseDailyAt("8h"); err == nil {
		t.Error("a bad time must be refused")
	}
}

func TestDailyClaimOncePerDayAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	kv := &mapKV{}
	now := at("2026-12-05 08:00")
	s := NewStore(kv)
	if ok, err := s.ClaimDaily(ctx, "2026-12-05", "p1", now); !ok || err != nil {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if ok, _ := s.ClaimDaily(ctx, "2026-12-05", "p1", now.Add(time.Minute)); ok {
		t.Fatal("second claim the same day must fail")
	}
	// A restart: a new store over the same table.
	if ok, _ := NewStore(kv).ClaimDaily(ctx, "2026-12-05", "p1", now.Add(time.Hour)); ok {
		t.Fatal("the claim must survive a restart")
	}
	if ok, _ := s.ClaimDaily(ctx, "2026-12-05", "p2", now); !ok {
		t.Fatal("another page has its own claim")
	}
	if ok, _ := s.ClaimDaily(ctx, "2026-12-06", "p1", now.Add(24*time.Hour)); !ok {
		t.Fatal("the next day must be claimable")
	}
	if err := s.ReleaseDaily(ctx, "2026-12-05", "p1"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimDaily(ctx, "2026-12-05", "p1", now); !ok {
		t.Fatal("a released claim can be taken again")
	}
	// Claims are not conversations, and old ones are pruned.
	if list, _ := s.List(ctx, "p1", now); len(list) != 0 {
		t.Fatalf("claims listed as conversations: %v", list)
	}
	s.PruneDaily(ctx, now.Add(20*24*time.Hour))
	if all, _ := kv.List(ctx); len(all) != 0 {
		t.Fatalf("old claims kept: %v", all)
	}
}
