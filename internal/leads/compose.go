package leads

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// tag is how a person is named in a group message: "@<their Zalo name in
// the group>", which the channel turns into a real tag, or their name in
// bold when the bot has no account of theirs in the group to tag.
func tag(p Person) string {
	if nick := strings.TrimSpace(p.Nick); nick != "" {
		return "@" + nick
	}
	return "**" + p.Name + "**"
}

func masked(phoneTail string) string {
	if phoneTail == "" {
		return ""
	}
	return " •••• " + phoneTail
}

// ComposeHandout is the group message after numbers are shared out: one
// line per number saying who has it, then what each salesperson must do.
// Phone numbers show only their last digits — the salesperson gets the full
// number in a private message from the CRM notice.
func ComposeHandout(o Order, outs []Outcome, roster Roster, at time.Time, zone *time.Location, hours Hours, remind, escalate time.Duration) string {
	var handed, repeats, problems []Outcome
	for _, out := range outs {
		switch {
		case out.Repeat != nil:
			repeats = append(repeats, out)
		case out.Problem != "":
			problems = append(problems, out)
		default:
			handed = append(handed, out)
		}
	}
	var b strings.Builder
	local := at.In(zone)
	if o.GivenAt != nil {
		local = o.GivenAt.In(zone)
	}
	if len(handed) > 0 {
		fmt.Fprintf(&b, "📞 **Chia %d số mới** · %s giao lúc %s", len(handed), o.ByName, local.Format("15:04"))
		for i, out := range handed {
			sale := out.Sale
			if p, ok := roster.ByUserID(sale.UserID); ok {
				sale = p
			}
			c := out.Customer
			fmt.Fprintf(&b, "\n%d. %s: **%s**%s", i+1, tag(sale), customerName(out), masked(tail(out.Lead.Phone)))
			if out.Already {
				b.WriteString(" (đã giao trên CRM)")
			}
			for _, w := range out.Warnings {
				b.WriteString("\n{small}{red}⚠️ " + w + "{/red}{/small}")
			}
			if c != nil {
				if link := linkOf(c); link != "" {
					b.WriteString("\n" + link)
				}
			}
		}
	}
	for _, out := range repeats {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "↩️ **%s**%s đã được giao cho %s lúc %s, em không giao lại.",
			customerName(out), masked(tail(out.Lead.Phone)), out.Repeat.SaleName, out.Repeat.Given().In(zone).Format("15:04"))
	}
	for _, out := range problems {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		name := customerName(out)
		if name == "" {
			name = "số " + out.Lead.Phone
		}
		fmt.Fprintf(&b, "{red}⚠️ Chưa giao **%s**%s: %s.{/red}", name, masked(tail(NormalizePhone(out.Lead.Phone))), out.Problem)
	}
	if len(handed) > 0 {
		b.WriteString("\n\nCác anh chị gọi khách ngay, rồi cập nhật trạng thái trên CRM theo link, hoặc nhắn riêng em kết quả để em ghi giúp.")
		fmt.Fprintf(&b, "\n{small}Sau %s chưa thấy cập nhật em sẽ nhắc riêng, thêm %s nữa em báo lên nhóm.", minutes(remind), minutes(escalate))
		if !hours.Within(at, zone) {
			fmt.Fprintf(&b, " Số giao ngoài giờ: em tính giờ từ %s.", clock(hours.Start))
		}
		b.WriteString("{/small}")
	}
	return b.String()
}

func customerName(out Outcome) string {
	if out.Customer != nil {
		if n := out.Customer.Name(); n != "" {
			return n
		}
	}
	return strings.TrimSpace(out.Lead.Name)
}

func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m >= 60 && m%60 == 0 {
		return fmt.Sprintf("%d giờ", m/60)
	}
	return fmt.Sprintf("%d phút", m)
}

func clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// pending is a hand-over that has come due, with the customer as the CRM
// has it now.
type pending struct {
	a     Assignment
	phone string
}

// composeReminder is the private nudge to a salesperson.
func composeReminder(items []pending, zone *time.Location) string {
	var b strings.Builder
	if len(items) == 1 {
		it := items[0]
		fmt.Fprintf(&b, "⏰ Khách **%s** (%s giao lúc %s) chưa có cập nhật nào trên CRM.",
			it.a.CustomerName, it.a.ByName, it.a.Given().In(zone).Format("15:04"))
		writeReach(&b, it)
	} else {
		fmt.Fprintf(&b, "⏰ **%d khách** mới giao chưa có cập nhật nào trên CRM:", len(items))
		for _, it := range items {
			fmt.Fprintf(&b, "\n• **%s** (%s giao lúc %s)", it.a.CustomerName, it.a.ByName, it.a.Given().In(zone).Format("15:04"))
			writeReach(&b, it)
		}
	}
	b.WriteString("\nAnh/chị gọi khách rồi cập nhật trạng thái trên CRM, hoặc nhắn em kết quả để em ghi giúp.")
	return b.String()
}

func writeReach(b *strings.Builder, it pending) {
	var bits []string
	if it.phone != "" {
		bits = append(bits, it.phone)
	}
	if it.a.Link != "" {
		bits = append(bits, it.a.Link)
	}
	if len(bits) > 0 {
		fmt.Fprintf(b, "\n{small}%s{/small}", strings.Join(bits, " · "))
	}
}

// composeEscalation is the group message about numbers nobody has acted on.
// One line per salesperson; the leaders who gave the numbers are tagged.
func composeEscalation(items []pending, roster Roster, zone *time.Location, after time.Duration) string {
	bySale := map[string][]pending{}
	var order []string
	leaders := map[string]bool{}
	var leaderOrder []string
	for _, it := range items {
		if _, ok := bySale[it.a.SaleUserID]; !ok {
			order = append(order, it.a.SaleUserID)
		}
		bySale[it.a.SaleUserID] = append(bySale[it.a.SaleUserID], it)
		if !leaders[it.a.ByCode] {
			leaders[it.a.ByCode] = true
			leaderOrder = append(leaderOrder, it.a.ByCode)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "{red}⚠️ **Chưa cập nhật CRM sau %s**{/red}", minutes(after))
	for _, code := range leaderOrder {
		if p, ok := roster.ByCode(code); ok {
			b.WriteString(" " + tag(p))
		}
	}
	for _, id := range order {
		list := bySale[id]
		sale := Person{UserID: id, Name: list[0].a.SaleName}
		if p, ok := roster.ByUserID(id); ok {
			sale = p
		}
		parts := make([]string, 0, len(list))
		for _, it := range list {
			parts = append(parts, fmt.Sprintf("**%s**%s (giao %s)", it.a.CustomerName, masked(it.a.PhoneTail), it.a.Given().In(zone).Format("15:04")))
		}
		fmt.Fprintf(&b, "\n• %s: %s", tag(sale), strings.Join(parts, ", "))
	}
	b.WriteString("\nCác anh chị cập nhật trạng thái khách trên CRM ngay giúp em nhé.")
	return b.String()
}

// ReportLine is one number in the evening report.
type ReportLine struct {
	A       Assignment
	Stage   string
	Updated bool
	// Latest is the salesperson's most recent note or appointment, if any.
	Latest string
	// Owner is set when the customer is now somebody else's.
	Owner string
	Gone  bool // taken out of the CRM
	Err   bool // the CRM could not be read for it
}

// ComposeReport is the evening report for one group.
func ComposeReport(groupName string, from, to time.Time, lines []ReportLine, zone *time.Location) string {
	var b strings.Builder
	title := "📋 **Báo cáo số marketing**"
	if groupName != "" {
		title += " · " + groupName
	}
	b.WriteString(title)
	fmt.Fprintf(&b, "\n{small}Từ %s đến %s{/small}", from.In(zone).Format("15:04 02/01"), to.In(zone).Format("15:04 02/01"))
	if len(lines) == 0 {
		b.WriteString("\nKhông có số nào được chia trong khoảng này.")
		return b.String()
	}
	done := 0
	for _, l := range lines {
		if l.Updated {
			done++
		}
	}
	fmt.Fprintf(&b, "\nTổng **%d số**: %d số đã cập nhật CRM, %d số chưa.", len(lines), done, len(lines)-done)

	bySale := map[string][]ReportLine{}
	names := map[string]string{}
	for _, l := range lines {
		bySale[l.A.SaleUserID] = append(bySale[l.A.SaleUserID], l)
		names[l.A.SaleUserID] = l.A.SaleName
	}
	ids := make([]string, 0, len(bySale))
	for id := range bySale {
		ids = append(ids, id)
	}
	sort.SliceStable(ids, func(i, j int) bool {
		if len(bySale[ids[i]]) != len(bySale[ids[j]]) {
			return len(bySale[ids[i]]) > len(bySale[ids[j]])
		}
		return names[ids[i]] < names[ids[j]]
	})
	for _, id := range ids {
		list := bySale[id]
		fmt.Fprintf(&b, "\n\n**%s** · %d số", names[id], len(list))
		for _, l := range list {
			fmt.Fprintf(&b, "\n• **%s**", l.A.CustomerName)
			switch {
			case l.Err:
				b.WriteString(": chưa đọc được CRM")
			case l.Gone:
				b.WriteString(": đã ra khỏi CRM")
			case l.Owner != "":
				b.WriteString(": đã chuyển cho " + l.Owner)
			default:
				if l.Stage != "" {
					b.WriteString(": " + l.Stage)
				}
				if l.Updated {
					if l.Latest != "" {
						b.WriteString(" · " + l.Latest)
					}
				} else {
					b.WriteString(" · {red}chưa cập nhật{/red}")
					if l.A.EscalatedAt != nil {
						b.WriteString(" (đã báo nhóm " + l.A.EscalatedAt.In(zone).Format("15:04") + ")")
					}
				}
			}
		}
	}
	return b.String()
}

// shorten keeps a note to one readable line.
func shorten(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
