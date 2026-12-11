package fbsales

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The five states a customer is in, as the daily report names them (owner's
// wording, 04/12/2026), in the order the report lists them.
const (
	StatusPhone   = "Đã có số"
	StatusChasing = "Bot đang bám đuổi"
	StatusWaiting = "Chờ sale trả lời"
	StatusStopped = "Khách không muốn nhận tin"
	StatusClosed  = "Hết khung Meta"
)

// Statuses lists them in report order.
var Statuses = []string{StatusPhone, StatusChasing, StatusWaiting, StatusStopped, StatusClosed}

// StatusOf says where a customer stands now. A number left wins over
// everything; a held message waits on a person; the chase runs only while
// Meta's standard window is open (marketing messages are not sent yet).
func (r Rules) StatusOf(c *Conversation, now time.Time) string {
	switch {
	case c.Phone != "":
		return StatusPhone
	case c.Stopped:
		return StatusStopped
	case !c.AnswerAt.IsZero():
		return StatusWaiting
	}
	if ok, marketing := r.CanWrite(c, now); r.Chasing(c) && ok && !marketing {
		return StatusChasing
	}
	return StatusClosed
}

// WindowEnd is when Meta's free-messaging window closes for the customer, or
// zero when the customer never wrote in Messenger.
func (r Rules) WindowEnd(c *Conversation) time.Time {
	var end time.Time
	if !c.LastCustomerAt.IsZero() {
		end = c.LastCustomerAt.Add(r.StandardWindow)
	}
	if !c.AdStartAt.IsZero() {
		if e := c.AdStartAt.Add(r.AdWindow); e.After(end) {
			end = e
		}
	}
	return end
}

// SourceName is the conversation's origin in words.
func SourceName(c *Conversation) string {
	switch c.Source {
	case "ad":
		return "Quảng cáo Messenger"
	case "comment":
		return "Bình luận"
	case "zprofile":
		return "zProfile"
	default:
		return "Nhắn trang"
	}
}

// GenderName is the customer's gender in words, with how it was learnt:
// "Nam (theo tên)", "Nữ (khách tự xưng)", or "Chưa rõ".
func GenderName(c *Conversation) string {
	var g string
	switch c.Gender {
	case "nam":
		g = "Nam"
	case "nữ":
		g = "Nữ"
	default:
		return "Chưa rõ"
	}
	switch c.GenderSource {
	case "":
	case "tên":
		g += " (theo tên)"
	default:
		g += " (" + c.GenderSource + ")"
	}
	return g
}

// Sheet is one sheet of the daily workbook: plain values the gateway hands
// to the xlsx writer. Strings stay text in Excel (phone numbers keep their 0).
type Sheet struct {
	Name    string
	Headers []string
	Rows    [][]any
}

// ReportHeaders are the columns of the customer sheet.
var ReportHeaders = []string{
	"Tên Facebook", "Gọi là", "Giới tính", "Trạng thái", "SĐT", "Nguồn", "Người tư vấn",
	"Nhắn lần đầu", "Khách nhắn cuối", "Sale nhắn cuối", "Bot nhắn cuối",
	"Tin khách gửi", "Tin trang gửi (bot)", "Tin trang gửi (nhân viên)",
	"Số lần bám đuổi", "Lần bám đuổi tới", "Khung Meta", "Đã báo nhóm",
	"3 câu khách gần nhất", "Link chat", "Trang cá nhân", "Link Meta API",
	"Báo nhóm lúc", "Nguồn SĐT", "Nhà mạng", "zProfile thấy lúc", "Có thể bot bỏ sót",
}

// DailyReport is the workbook for one page: the customers, newest first
// within each status, and a summary sheet with the counts and the rules.
func (r Rules) DailyReport(pageName string, convs []*Conversation, now time.Time) []Sheet {
	type row struct {
		c      *Conversation
		status string
	}
	rank := map[string]int{}
	for i, s := range Statuses {
		rank[s] = i
	}
	rows := make([]row, 0, len(convs))
	counts := map[string]int{}
	for _, c := range convs {
		st := r.StatusOf(c, now)
		counts[st]++
		rows = append(rows, row{c, st})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].status != rows[j].status {
			return rank[rows[i].status] < rank[rows[j].status]
		}
		return lastActivity(rows[i].c).After(lastActivity(rows[j].c))
	})

	stamp := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.In(r.Zone).Format("15:04 02/01/2006")
	}
	yesNo := func(b bool) string {
		if b {
			return "Có"
		}
		return "Chưa"
	}
	customers := Sheet{Name: "Khách hàng", Headers: ReportHeaders}
	for _, x := range rows {
		c := x.c
		name := c.Name
		if name == "" {
			name = "(chưa rõ tên)"
		}
		source := SourceName(c)
		if ad := c.AdLabel(); c.Source == "ad" && ad != "" {
			source += ": " + ad
		}
		var next any
		if x.status == StatusChasing {
			next = stamp(r.NextChase(c, now))
		}
		window := "Hết"
		if ok, marketing := r.CanWrite(c, now); ok && !marketing {
			window = "Còn"
			if end := r.WindowEnd(c); !end.IsZero() {
				window += " (đến " + end.In(r.Zone).Format("15:04 02/01") + ")"
			}
		}
		reportedAt := c.ReportedAt
		if reportedAt.IsZero() {
			reportedAt = c.LinkReportedAt
		}
		profile := ProfileURL(c.FBUserID)
		if c.ZProfileLink != "" {
			profile = c.ZProfileLink
		}
		chat := OpenChatURL(c)
		if c.ChatLink() == "" && c.ZThreadLink != "" {
			chat = c.ZThreadLink
		}
		missed := ""
		if c.IsZOnly() && c.ZMaybeSame == "" {
			missed = "Có"
		}
		customers.Rows = append(customers.Rows, []any{
			name, c.CallName(), GenderName(c), x.status, c.AnyPhone(), source, PersonaFor(c.PSID).Name,
			stamp(c.FirstCustomerAt), stamp(c.LastCustomerAt), stamp(c.LastHumanAt), stamp(c.LastBotAt),
			c.CustomerMsgs, c.BotMsgs, c.StaffMsgs,
			c.Chases, next, window, yesNo(c.Reported || !c.ReportedAt.IsZero()),
			strings.Join(LastCustomerLines(c, 3), "\n"),
			chat, profile, c.MetaLink,
			stamp(reportedAt), c.PhoneSource, c.Carrier, stamp(c.ZSeenAt), missed,
		})
	}

	summary := Sheet{Name: "Tổng hợp", Headers: []string{"Mục", "Giá trị"}}
	add := func(k string, v any) { summary.Rows = append(summary.Rows, []any{k, v}) }
	add("Trang", pageName)
	add("Lập lúc", now.In(r.Zone).Format("15:04 02/01/2006"))
	add("Tổng số khách", len(convs))
	for _, s := range Statuses {
		add(s, counts[s])
	}
	var zOnly, zMissed, zBoth int
	for _, c := range convs {
		switch {
		case c.IsZOnly():
			zOnly++
			if c.ZMaybeSame == "" {
				zMissed++
			}
		case c.ZThreadID != "":
			zBoth++
		}
	}
	add("Khách zProfile gửi (bot không có)", zOnly)
	add("  trong đó có thể bot bỏ sót", zMissed)
	add("Khách bot và zProfile cùng thấy", zBoth)
	add("", nil)
	add("Quy tắc bot đang chạy", nil)
	for i, line := range r.RulesText() {
		add(strconv.Itoa(i+1), line)
	}
	return []Sheet{customers, summary}
}

// RulesText is the owner's rules in plain Vietnamese, from the numbers the
// bot actually runs with.
func (r Rules) RulesText() []string {
	slots := make([]string, 0, len(r.Slots))
	names := []string{"sáng", "chiều", "tối"}
	for i, s := range r.Slots {
		n := fmt.Sprintf("khung %d", i+1)
		if i < len(names) {
			n = names[i]
		}
		slots = append(slots, fmt.Sprintf("%s %d–%dh", n, s[0], s[1]))
	}
	return []string{
		fmt.Sprintf("Meta cho trang nhắn khách trong %s sau tin cuối của khách; khách đến từ quảng cáo click-to-Messenger thì được %s kể từ tin đầu tiên. Quá khung này bot không nhắn được nữa.",
			humanHours(r.StandardWindow), humanHours(r.AdWindow)),
		fmt.Sprintf("Khách im lặng %s thì bot bắt đầu bám đuổi: trong %s đầu cứ %s nhắn một lần, trừ %d–%dh đêm.",
			humanHours(r.QuietBeforeRun), humanHours(r.FirstDay), humanHours(r.FirstDayEvery), r.NightFrom, r.NightTo),
		fmt.Sprintf("Sau %s đầu: mỗi ngày %d lần vào giờ ngẫu nhiên — %s.",
			humanHours(r.FirstDay), len(r.Slots), strings.Join(slots, ", ")),
		fmt.Sprintf("Khi một người trên trang nhắn khách, bot dừng lại; khách nhắn tiếp mà sau %s chưa ai trả lời thì bot trả lời. Bot bám đuổi lại sau %s kể từ tin của người đó.",
			humanHours(r.HumanGap), humanHours(r.HumanPause)),
		"Bot ngừng hẳn khi khách để lại số điện thoại (số được báo vào nhóm) hoặc khi khách bảo đừng nhắn nữa.",
	}
}

func humanHours(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%d ngày", int(d/(24*time.Hour)))
	case d >= time.Hour && d%time.Hour == 0:
		if d == time.Hour {
			return "1 giờ"
		}
		return fmt.Sprintf("%d giờ", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d phút", int(d/time.Minute))
	}
}

// LastCustomerLines are the customer's last n lines of the transcript, oldest
// first, without the "Khách: " label.
func LastCustomerLines(c *Conversation, n int) []string {
	var out []string
	for i := len(c.Transcript) - 1; i >= 0 && len(out) < n; i-- {
		line := c.Transcript[i]
		if rest, ok := strings.CutPrefix(line, "Khách: "); ok {
			out = append(out, rest)
		} else if rest, ok := strings.CutPrefix(line, "Khách (bình luận): "); ok {
			out = append(out, rest)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if len(out) == 0 && len(c.ZMessages) > 0 {
		// Only zProfile saw this customer: its copy of their messages.
		out = c.ZMessages[max(0, len(c.ZMessages)-n):]
	}
	return out
}

func lastActivity(c *Conversation) time.Time {
	t := c.LastCustomerAt
	for _, x := range []time.Time{c.LastHumanAt, c.LastBotAt, c.PrivateReplyAt} {
		if x.After(t) {
			t = x
		}
	}
	return t
}

// DailyCaption is the short message that goes with the file: the total and
// the count per status.
func (r Rules) DailyCaption(pageName string, convs []*Conversation, now time.Time) string {
	counts := map[string]int{}
	for _, c := range convs {
		counts[r.StatusOf(c, now)]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📊 **Báo cáo khách Facebook %s** — trang %s\nTổng %d khách:",
		now.In(r.Zone).Format("02/01"), pageName, len(convs))
	for _, s := range Statuses {
		fmt.Fprintf(&b, "\n• %s: %d", s, counts[s])
	}
	return b.String()
}

// ParseDailyAt reads GOCLAW_FB_SALES_DAILY_AT: "" means 08:00, "off" turns the
// report off, otherwise "HH:MM".
func ParseDailyAt(s string) (hour, minute int, on bool, err error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return 8, 0, true, nil
	case "off", "0", "false", "no":
		return 0, 0, false, nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, false, fmt.Errorf("want HH:MM or off, got %q", s)
	}
	return t.Hour(), t.Minute(), true, nil
}

// DailyLate is how long after the set time a missed report still goes out
// (the gateway was down at 08:00); later than that, the day is skipped.
const DailyLate = 4 * time.Hour

// DailyDue reports whether the daily report is due at now, and for which
// company date.
func DailyDue(now time.Time, hour, minute int, zone *time.Location) (date string, due bool) {
	local := now.In(zone)
	at := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, zone)
	if local.Before(at) || !local.Before(at.Add(DailyLate)) {
		return "", false
	}
	return local.Format("2006-01-02"), true
}
