package careask

import (
	"fmt"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

func (g *Game) t(key string, args ...any) string { return i18n.T(g.Locale, key, args...) }

func (g *Game) day(t time.Time) string { return t.In(g.Zone).Format("02/01") }

// calendarDays is how many calendar days separate two moments.
func (g *Game) calendarDays(from, to time.Time) int {
	a, b := from.In(g.Zone), to.In(g.Zone)
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, g.Zone)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, g.Zone)
	return int(db.Sub(da).Hours()+12) / 24
}

// label is how a customer is named: "#1087 anh T." in a group, the full
// name in a private message.
func label(no int, name string) string {
	switch {
	case no > 0 && name != "":
		return fmt.Sprintf("#%d %s", no, name)
	case no > 0:
		return fmt.Sprintf("#%d", no)
	}
	return name
}

// crmRef is what the CRM tool takes to find the customer.
func (r Round) crmRef() string {
	if r.CustomerNo > 0 {
		return fmt.Sprint(r.CustomerNo)
	}
	return r.CustomerID
}

func (r Round) groupName() string {
	if strings.TrimSpace(r.Group) != "" {
		return r.Group
	}
	return "chat"
}

// question is what to ask about a customer: how an appointment went or is
// being prepared when there is one, otherwise a question that fits the stage.
func (g *Game) question(c antcrm.CRMCustomer, now time.Time) string {
	var q string
	if a := c.NextAppointment; a != nil {
		switch {
		case a.Before(now) && now.Sub(*a) < 30*24*time.Hour:
			q = g.t(i18n.MsgAskQApptPast, g.day(*a))
		case a.After(now):
			q = g.t(i18n.MsgAskQApptNext, g.day(*a))
		}
	}
	if q == "" {
		switch strings.TrimSpace(motivation.Fold(stageName(c))) {
		case "nong":
			q = g.t(i18n.MsgAskQHot)
		case "lanh":
			q = g.t(i18n.MsgAskQCold)
		case "moi":
			q = g.t(i18n.MsgAskQNew)
		case "chua", "khong lien lac duoc":
			q = g.t(i18n.MsgAskQUnreached)
		default:
			q = g.t(i18n.MsgAskQWarm)
		}
	}
	return q + " " + g.t(i18n.MsgAskHelpOffer)
}

// lastPart says when the customer was last updated.
func (g *Game) lastPart(last, taken *time.Time, now time.Time) string {
	if last != nil {
		switch days := g.calendarDays(*last, now); {
		case days <= 0:
			return g.t(i18n.MsgAskLastToday)
		case days == 1:
			return g.t(i18n.MsgAskLastYesterday)
		default:
			return g.t(i18n.MsgAskLastDays, g.day(*last), days)
		}
	}
	if taken != nil {
		return g.t(i18n.MsgAskNeverSince, g.day(*taken))
	}
	return g.t(i18n.MsgAskNever)
}

// groupText is the question as posted in the group. It starts the tag with
// "@<their name in the group>", which the channel turns into a real tag.
func (g *Game) groupText(r Round, taken *time.Time) string {
	lines := []string{
		g.t(i18n.MsgAskHead, r.Slot),
		g.t(i18n.MsgAskCustomer, r.AccountName, label(r.CustomerNo, r.Short), r.Stage, g.lastPart(r.LastTouch, taken, r.AskedAt)),
		r.Question,
		g.t(i18n.MsgAskDeadline, int(g.AnswerWithin/time.Minute)),
	}
	if r.Link != "" {
		lines = append(lines, g.t(i18n.MsgAskLink, r.Link))
	}
	return strings.Join(lines, "\n")
}

// remindText is the private reminder after the time to answer has passed.
func (g *Game) remindText(r Round) string {
	lines := []string{
		g.t(i18n.MsgAskRemind, GivenName(r.Name), r.AskedAt.In(g.Zone).Format("15:04"), label(r.CustomerNo, r.CustomerName), r.groupName(), PointsMissed),
		g.t(i18n.MsgAskRemindAgain, r.Question),
		g.t(i18n.MsgAskRemindTail, PointsLate),
	}
	if r.Link != "" {
		lines = append(lines, g.t(i18n.MsgAskLink, r.Link))
	}
	return strings.Join(lines, "\n")
}

func (g *Game) helpText(r Round, text string) string {
	msg := g.t(i18n.MsgAskHelpDM, r.Name, label(r.CustomerNo, r.CustomerName), r.groupName(), text)
	if r.Link != "" {
		msg += "\n" + g.t(i18n.MsgAskLink, r.Link)
	}
	return msg
}

// answerNote goes with a salesperson's answer to the agent. It carries the
// customer's number, so the CRM tool knows which customer "ghi" is about.
func (g *Game) answerNote(r Round) string {
	var pts string
	switch {
	case !r.Late:
		pts = fmt.Sprintf("trả lời đúng giờ, +%d điểm", PointsOnTime)
	case r.RemindedAt != nil:
		pts = fmt.Sprintf("trả lời muộn sau khi bị nhắc riêng: được +%d, trước đó đã bị trừ %d; cả lượt %+d điểm", PointsLate, -PointsMissed, r.Points)
	default:
		pts = fmt.Sprintf("trả lời quá %d phút: bị trừ %d, được +%d vì vẫn trả lời; cả lượt %+d điểm", int(g.AnswerWithin/time.Minute), -PointsMissed, PointsLate, r.Points)
	}
	last := "chưa có cập nhật nào"
	if r.LastTouch != nil {
		last = "cập nhật gần nhất " + r.LastTouch.In(g.Zone).Format("02/01/2006")
	}
	where := "trong nhóm"
	if r.AnsweredIn == "direct" {
		where = "trong tin nhắn riêng"
	}
	today := g.clock().In(g.Zone).Format("02/01")
	return fmt.Sprintf("\n\n[Hệ thống — game \"Hỏi thăm khách\" (skill `hoi-tham-khach`): tin trên là câu trả lời %s của %s cho câu em hỏi lúc %s về khách %s (bước %s; %s). Điểm: %s.\n"+
		"Việc của em ở lượt này: (1) cảm ơn ngắn và nói số điểm; (2) soạn MỘT ghi chú CRM ngắn bắt đầu bằng \"%s:\" từ đúng lời họ vừa nói, không thêm ý họ không nói; "+
		"(3) hỏi họ gõ \"ghi\" để em lưu (khi họ đồng ý, gọi crm action note với customer \"%s\"). Chưa gọi crm note ở lượt này. "+
		"Nếu họ nói khách đổi bước thì hỏi lại cho chắc rồi mới đổi. Nếu họ cần hỗ trợ thì gọi care_ask action help. "+
		"Nếu tin chưa nói gì về khách (\"để em check\", \"đợi xíu\") thì hỏi lại ngắn gọn. "+
		"Trong nhóm chỉ gọi khách là %s, không nêu tên đầy đủ hay số điện thoại.]",
		where, r.Name, r.AskedAt.In(g.Zone).Format("15:04"), label(r.CustomerNo, r.CustomerName), r.Stage, last, pts,
		today, r.crmRef(), label(r.CustomerNo, r.Short))
}

// followNote goes with the next messages of somebody who has just answered.
func (g *Game) followNote(r Round, unaddressed bool) string {
	other := "Nếu tin không liên quan tới khách này thì cứ trả lời bình thường."
	if unaddressed {
		other = "Nếu tin không liên quan tới khách này thì trả lời đúng một chữ NO_REPLY."
	}
	return fmt.Sprintf("\n\n[Hệ thống — game \"Hỏi thăm khách\": tin trên là tin tiếp theo của %s về khách %s. "+
		"Nếu là lời đồng ý lưu (\"ghi\", \"ok ghi\", \"lưu đi\"…) thì lưu đúng ghi chú em đã soạn bằng crm action note với customer \"%s\". %s]",
		r.Name, label(r.CustomerNo, r.Short), r.crmRef(), other)
}

var medals = []string{"🥇", "🥈", "🥉"}

// dayText is the evening round-up in the group: the top three, and only
// people who scored. Nobody is named for what they missed.
func (g *Game) dayText(rounds []Round, people []PersonDay) string {
	lines := []string{g.t(i18n.MsgAskDayTitle)}
	n := 0
	for _, p := range people {
		if p.Points <= 0 || n == len(medals) {
			break
		}
		lines = append(lines, g.t(i18n.MsgAskDayTop, medals[n], p.Name, p.Points))
		n++
	}
	if n == 0 {
		lines = append(lines, g.t(i18n.MsgAskDayNobody))
	}
	answered := 0
	for _, r := range rounds {
		if r.AnsweredAt != nil {
			answered++
		}
	}
	lines = append(lines, g.t(i18n.MsgAskDayTail, answered, len(rounds)))
	return strings.Join(lines, "\n")
}

// reportText is the full table for the managers, with the customers nobody
// answered about.
func (g *Game) reportText(grp motivation.Group, date string, rounds []Round, people []PersonDay) string {
	shown := date
	if t, err := time.ParseInLocation("2006-01-02", date, g.Zone); err == nil {
		shown = t.Format("02/01")
	}
	name := grp.Name
	if name == "" {
		name = "chat"
	}
	lines := []string{g.t(i18n.MsgAskReportTitle, shown, name)}
	for _, p := range people {
		lines = append(lines, g.t(i18n.MsgAskReportLine, p.Name, p.Asked, p.OnTime, p.Late, p.Missed, p.Points))
	}
	var missed []string
	for _, r := range rounds {
		if r.AnsweredAt == nil {
			missed = append(missed, g.t(i18n.MsgAskReportMissedRow, r.Name, label(r.CustomerNo, r.CustomerName), r.Stage, r.Link))
		}
	}
	if len(missed) > 0 {
		lines = append(lines, "", g.t(i18n.MsgAskReportMissed))
		lines = append(lines, missed...)
	}
	return strings.Join(lines, "\n")
}
