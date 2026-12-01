package kienthuc

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Title is the file's first line. HS Studio checks the file starts with "# ".
const Title = "# A&K Tower — tài liệu dự án cho làm video"

// Render writes the file. Full dates (dd/mm/yyyy) appear only in the
// journal's day headings, because HS Studio reads such dates as journal days;
// everywhere else a date is written without its year.
func Render(v *Version, news []NewsItem, journal []Entry, zone *time.Location) string {
	if zone == nil {
		zone = time.Local
	}
	var b strings.Builder
	b.WriteString(Title + "\n\n")
	if v.ByName != "" && !v.At.IsZero() {
		at := v.At.In(zone)
		fmt.Fprintf(&b, "> Bản %d · %s duyệt lúc %s ngày %s.\n", v.No, v.ByName, at.Format("15:04"), at.Format("02/01"))
	} else {
		fmt.Fprintf(&b, "> Bản %d · bản nháp, chưa duyệt.\n", v.No)
	}
	b.WriteString("> Khởi Tâm soạn từ tài liệu dự án, giỏ hàng A&K và tin thị trường có nguồn. " +
		"Số ở phần «Số liệu chuẩn» là số chính thức đã duyệt. Số ở phần «Thị trường» phải nói kèm nguồn và thời điểm. " +
		"Phần «Không được nói» là luật cứng.\n\n")

	for _, s := range v.Base {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", s.Name, strings.TrimSpace(s.Text))
	}

	writeCart(&b, v.Cart, zone)
	writeNews(&b, news, v.At, zone)

	days := slices.Clone(journal)
	slices.SortFunc(days, func(a, b Entry) int { return strings.Compare(b.Date, a.Date) })
	for _, e := range days {
		d, err := time.Parse(time.DateOnly, e.Date)
		if err != nil || len(e.Lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n", d.Format("02/01/2006"))
		for _, l := range e.Lines {
			fmt.Fprintf(&b, "- %s\n", l)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func writeCart(b *strings.Builder, c *Cart, zone *time.Location) {
	b.WriteString("## Giỏ hàng hôm nay\n\n")
	if c == nil || len(c.Rows) == 0 {
		b.WriteString("Chưa đọc được giỏ hàng. Không nói số căn còn lại hay giá căn.\n\n")
		return
	}
	at := c.At.In(zone)
	if !c.Synced.IsZero() {
		at = c.Synced.In(zone)
	}
	fmt.Fprintf(b, "Giỏ hàng A&K, số của chủ đầu tư cập nhật lúc %s ngày %s. Chỉ tính căn đang chào bán. "+
		"Giá chưa gồm thuế giá trị gia tăng và có thể đổi trong ngày: trong video nói \"từ khoảng\".\n\n", at.Format("15:04"), at.Format("02/01"))
	b.WriteString("| Tháp | Loại căn | Còn | Giá từ | Đến |\n|---|---|---|---|---|\n")
	for _, r := range c.Rows {
		from, to := "chưa chốt giá", ""
		if r.Min > 0 {
			from, to = money(r.Min), money(r.Max)
		}
		fmt.Fprintf(b, "| %s | %s | %d | %s | %s |\n", r.Tower, r.Bed, r.Open, from, to)
	}
	fmt.Fprintf(b, "\nTổng: %d căn đang chào bán.\n\n", c.Total())
}

func writeNews(b *strings.Builder, news []NewsItem, at time.Time, zone *time.Location) {
	if at.IsZero() {
		at = time.Now()
	}
	cutoff := at.In(zone).AddDate(0, 0, -NewsDays).Format(time.DateOnly)
	b.WriteString("## Thị trường\n\n")
	b.WriteString(fmt.Sprintf("Tin %d ngày gần nhất, tin nào cũng có nguồn. Dùng số ở đây thì nói kèm nguồn và thời điểm, ví dụ \"theo …, tháng …\".\n\n", NewsDays))
	wrote := false
	for _, t := range Topics {
		var items []NewsItem
		for _, n := range news {
			if n.Topic == t.Key && n.Added >= cutoff {
				items = append(items, n)
			}
		}
		if len(items) == 0 {
			continue
		}
		wrote = true
		slices.SortFunc(items, func(a, b NewsItem) int { return strings.Compare(b.Date, a.Date) })
		fmt.Fprintf(b, "### %s\n\n", t.Title)
		for _, n := range items {
			day := n.Date
			if d, err := time.Parse(time.DateOnly, n.Date); err == nil {
				day = d.Format("02/01")
			}
			fmt.Fprintf(b, "- %s · **%s**: %s Nguồn: %s, %s\n", day, strings.TrimRight(n.Title, ". "), ensureStop(n.Summary), n.Source, n.URL)
		}
		b.WriteString("\n")
	}
	if !wrote {
		b.WriteString("Chưa có tin.\n\n")
	}
}

func ensureStop(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}
