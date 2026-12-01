package kienthuc

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Unit is one open apartment as the cart lists it. Only what the file may
// show is carried: no holder, agent, or internal price line.
type Unit struct {
	Tower       string
	Bed         string
	Price       float64 // list price before VAT, VND
	Provisional bool    // the cart marks the price as not confirmed
}

// Cart is the cart section's numbers.
type Cart struct {
	At     time.Time `json:"at"`     // when it was read
	Synced time.Time `json:"synced"` // when the cart itself last synced
	Rows   []CartRow `json:"rows"`
}

// CartRow is one tower and apartment type.
type CartRow struct {
	Tower   string  `json:"tower"`
	Bed     string  `json:"bed"`
	Open    int     `json:"open"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	NoPrice int     `json:"no_price"` // open, but the price is not confirmed
}

// Total is the number of open apartments.
func (c *Cart) Total() int {
	if c == nil {
		return 0
	}
	n := 0
	for _, r := range c.Rows {
		n += r.Open
	}
	return n
}

// SummariseCart groups open apartments by tower and type.
func SummariseCart(units []Unit, synced, now time.Time) *Cart {
	rows := map[[2]string]*CartRow{}
	for _, u := range units {
		tower, bed := strings.TrimSpace(u.Tower), strings.TrimSpace(u.Bed)
		if tower == "" {
			tower = "?"
		}
		if bed == "" {
			bed = "?"
		}
		k := [2]string{tower, bed}
		r := rows[k]
		if r == nil {
			r = &CartRow{Tower: tower, Bed: bed}
			rows[k] = r
		}
		r.Open++
		if u.Provisional || u.Price <= 0 {
			r.NoPrice++
			continue
		}
		if r.Min == 0 || u.Price < r.Min {
			r.Min = u.Price
		}
		if u.Price > r.Max {
			r.Max = u.Price
		}
	}
	c := &Cart{At: now, Synced: synced}
	for _, r := range rows {
		c.Rows = append(c.Rows, *r)
	}
	slices.SortFunc(c.Rows, func(a, b CartRow) int {
		if a.Tower != b.Tower {
			return strings.Compare(a.Tower, b.Tower)
		}
		if ra, rb := bedRank(a.Bed), bedRank(b.Bed); ra != rb {
			return ra - rb
		}
		return strings.Compare(a.Bed, b.Bed)
	})
	return c
}

func bedRank(bed string) int {
	f := strings.ToUpper(strings.ReplaceAll(bed, " ", ""))
	switch {
	case strings.HasPrefix(f, "STUDIO"):
		return 0
	case strings.HasPrefix(f, "1PN+"):
		return 2
	case strings.HasPrefix(f, "1PN"):
		return 1
	case strings.HasPrefix(f, "2PN+"):
		return 4
	case strings.HasPrefix(f, "2PN"):
		return 3
	case strings.HasPrefix(f, "3PN"):
		return 5
	}
	return 9
}

// cartLines is the journal's account of how the cart moved.
func cartLines(prev, cur *Cart, first bool) []string {
	if first {
		if cur == nil {
			return []string{"Bản đầu tiên của tài liệu."}
		}
		return []string{fmt.Sprintf("Bản đầu tiên của tài liệu. Giỏ hàng còn %d căn đang chào bán.", cur.Total())}
	}
	if cur == nil || prev == nil || cur == prev {
		return nil
	}
	var out []string
	if cur.Total() != prev.Total() {
		out = append(out, fmt.Sprintf("Giỏ hàng: còn %d căn đang chào bán (bản trước %d).", cur.Total(), prev.Total()))
	}
	const maxRows = 6
	var rows []string
	find := func(c *Cart, tower, bed string) *CartRow {
		for i := range c.Rows {
			if c.Rows[i].Tower == tower && c.Rows[i].Bed == bed {
				return &c.Rows[i]
			}
		}
		return nil
	}
	for _, r := range cur.Rows {
		p := find(prev, r.Tower, r.Bed)
		switch {
		case p == nil:
			rows = append(rows, fmt.Sprintf("%s, %s: mở bán %d căn.", r.Tower, r.Bed, r.Open))
		case p.Open != r.Open:
			rows = append(rows, fmt.Sprintf("%s, %s: %d → %d căn.", r.Tower, r.Bed, p.Open, r.Open))
		}
		if p != nil && p.Min > 0 && r.Min > 0 && money(p.Min) != money(r.Min) {
			rows = append(rows, fmt.Sprintf("%s, %s: giá từ %s → %s.", r.Tower, r.Bed, money(p.Min), money(r.Min)))
		}
	}
	for _, p := range prev.Rows {
		if find(cur, p.Tower, p.Bed) == nil {
			rows = append(rows, fmt.Sprintf("%s, %s: hết căn đang chào bán.", p.Tower, p.Bed))
		}
	}
	if len(rows) > maxRows {
		rows = append(rows[:maxRows], fmt.Sprintf("Và %d thay đổi khác trong giỏ hàng.", len(rows)-maxRows))
	}
	return append(out, rows...)
}

// money writes a VND price the way the sales team says it.
func money(v float64) string {
	if v >= 1e9 {
		s := strconv.FormatFloat(v/1e9, 'f', 2, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return strings.Replace(s, ".", ",", 1) + " tỷ"
	}
	return fmt.Sprintf("%d triệu", int(math.Round(v/1e6)))
}

var (
	phoneRe = regexp.MustCompile(`(?:\+84[\s.]?|\b0)[35789](?:[\s.]?\d){8}\b`)
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

// banned are phrases (folded) that never go into a video: internal money,
// internal labels, and profit promises. The "Không được nói" section lists
// them, so it is the one part not scanned.
var banned = []string{
	"hoa hong", "cvtv", "thuong doanh so", "thuong chuyen vien", "phi marketing",
	"chiet khau rieng", "chiet khau noi bo", "voucher rieng", "internal",
	"cam ket loi nhuan", "dam bao loi nhuan", "loi nhuan cam ket", "chac chan tang gia",
}

// Warning kinds, as stored on a draft: "kind|where|what".
const (
	WarnPhone  = "phone"
	WarnEmail  = "email"
	WarnBanned = "banned"
	WarnCart   = "cart"
)

func scan(base []Section, news []NewsItem) []string {
	var out []string
	add := func(w string) {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	check := func(where, text string, words bool) {
		if phoneRe.MatchString(text) {
			add(WarnPhone + "|" + where + "|")
		}
		if emailRe.MatchString(text) {
			add(WarnEmail + "|" + where + "|")
		}
		if words {
			if w := bannedIn(text); w != "" {
				add(WarnBanned + "|" + where + "|" + w)
			}
		}
	}
	for _, s := range base {
		check(s.Name, s.Text, s.Name != SectionDoNotSay)
	}
	for _, n := range news {
		check("Thị trường", n.Title+" "+n.Summary, true)
	}
	return out
}

func bannedIn(text string) string {
	f := " " + fold(text) + " "
	for _, w := range banned {
		if strings.Contains(f, " "+w+" ") {
			return w
		}
	}
	return ""
}

// blockedHosts are places a news item may not come from: social networks and
// video sites, where anybody can post anything.
var blockedHosts = []string{
	"facebook.com", "fb.com", "fb.watch", "youtube.com", "youtu.be", "tiktok.com",
	"zalo.me", "t.me", "instagram.com", "x.com", "twitter.com", "threads.net",
}

// CheckNews tidies an item and says why it is refused, or "" when it passes.
// The reasons are for the model that filed it.
func CheckNews(it NewsItem, now time.Time) (NewsItem, string) {
	it.Topic = strings.TrimSpace(strings.ToLower(it.Topic))
	it.Title = oneLine(it.Title)
	it.Summary = oneLine(it.Summary)
	it.Source = oneLine(it.Source)
	it.URL = strings.TrimSpace(it.URL)
	known := false
	for _, t := range Topics {
		if t.Key == it.Topic {
			known = true
		}
	}
	if !known {
		it.Topic = "khac"
	}
	switch {
	case len([]rune(it.Title)) < 8 || len([]rune(it.Title)) > 200:
		return it, "title must be 8–200 characters"
	case len([]rune(it.Summary)) < 20 || len([]rune(it.Summary)) > 700:
		return it, "summary must be 20–700 characters: one or two sentences of what the article says"
	case it.Source == "" || len([]rune(it.Source)) > 80:
		return it, "source must name the site or organisation (at most 80 characters)"
	}
	u, err := url.Parse(it.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return it, "url must be the full http(s) link of the article itself"
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for _, b := range blockedHosts {
		if host == b || strings.HasSuffix(host, "."+b) {
			return it, "social networks and video sites are not accepted as sources; use the newspaper, bank, agency or research firm's own page"
		}
	}
	day, ok := parseDay(it.Date, now.Location())
	if !ok {
		return it, "date must be the article's own date, yyyy-mm-dd"
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if day.After(today.AddDate(0, 0, 1)) || day.Before(today.AddDate(0, 0, -45)) {
		return it, "the article must be from the last 45 days"
	}
	it.Date = day.Format(time.DateOnly)
	text := it.Title + " " + it.Summary
	if phoneRe.MatchString(text) || emailRe.MatchString(text) {
		return it, "no phone numbers or e-mail addresses in a news item"
	}
	if w := bannedIn(text); w != "" {
		return it, fmt.Sprintf("contains %q, which never goes into a video", w)
	}
	return it, ""
}

func parseDay(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.DateOnly, "02/01/2006", "2/1/2006"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// sameURL compares links without the parts that do not change the page.
func sameURL(a, b string) bool { return normURL(a) == normURL(b) && normURL(a) != "" }

func normURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Hostname() == "" {
		return strings.TrimSpace(s)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") || k == "fbclid" || k == "gclid" {
			q.Del(k)
		}
	}
	out := host + strings.TrimRight(u.EscapedPath(), "/")
	if enc := q.Encode(); enc != "" {
		out += "?" + enc
	}
	return out
}

// fold is the comparison form: lower case, no accents, single spaces.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case r == 'đ':
			b.WriteRune('d')
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// CleanSection keeps a section's own headings below the file's: a "#" or
// "##" line inside a section would read as a new section, or as a journal
// day to HS Studio.
func CleanSection(text string) string {
	var out []string
	for l := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimLeft(l, " ")
		if strings.HasPrefix(t, "#") {
			n := len(t) - len(strings.TrimLeft(t, "#"))
			if n < 3 {
				l = "### " + strings.TrimSpace(strings.TrimLeft(t, "#"))
			}
		}
		out = append(out, strings.TrimRight(l, " \t"))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// Fold is fold for other packages: the same comparison form everywhere.
func Fold(s string) string { return fold(s) }

// ParseSections reads a seed file: each "## Name" line starts a section, and
// the text up to the next one is its body. Names that are not one of
// Sections are ignored.
func ParseSections(md string) []Section {
	var out []Section
	var cur *Section
	var body []string
	flush := func() {
		if cur != nil {
			cur.Text = strings.TrimSpace(strings.Join(body, "\n"))
			out = append(out, *cur)
		}
	}
	for l := range strings.SplitSeq(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(l, "## ") {
			flush()
			body = nil
			cur = nil
			if name, ok := SectionName(strings.TrimSpace(l[3:])); ok {
				cur = &Section{Name: name}
			}
			continue
		}
		if cur != nil {
			body = append(body, l)
		}
	}
	flush()
	return out
}
