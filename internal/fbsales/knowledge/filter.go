package knowledge

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
)

// The facts the owner decided. Where the sources disagree, these win.
const (
	// Handover is the only handover date a customer hears.
	Handover = "Quý I/2028"
	// LandArea is the only land area a customer hears.
	LandArea = "10.141 m²"
	// FastPay is how the early-payment discount is always phrased.
	FastPay = "Chiết khấu thanh toán sớm: lên tới 14,25% trên phần thanh toán sớm, tương đương khoảng 13,11% giá căn."
)

// lower is the accent-keeping comparison form. Words whose accents carry the
// meaning ("thưởng" = bonus, "thương" = trade) are matched in this form.
func lower(s string) string { return norm.NFC.String(strings.ToLower(s)) }

// hasWords reports whether the folded phrase w occurs in the folded text f
// as whole words.
func hasWords(f, w string) bool { return strings.Contains(" "+f+" ", " "+w+" ") }

// Section headings that drop the whole section (with its sub-sections).
var (
	// A heading with "thưởng" is internal when it also names who is paid or
	// for what. "thương mại" never matches: the accent is kept.
	rewardHeadingContext = []string{"đại lý", "cvtv", "doanh số", "chuyên viên", "nhân viên", "sale", "nóng", "top", "chính sách"}
	// Folded phrases.
	dropHeadingWords = []string{
		"chien dich marketing", "ngan sach", "nguoi dai dien", "nhan vat",
		"khong gui ban goc", "muc bao mat", "cvtv", "hoa hong", "noi bo", "internal",
	}
)

func dropHeading(text string) bool {
	low := lower(text)
	if strings.Contains(low, "thưởng") {
		for _, w := range rewardHeadingContext {
			if strings.Contains(low, w) {
				return true
			}
		}
	}
	f := kienthuc.Fold(text)
	for _, w := range dropHeadingWords {
		if hasWords(f, w) {
			return true
		}
	}
	return false
}

// Line filters. A line is dropped when it matches any of them.
var (
	// Accent-kept phrases (see lower).
	dropLineLower = []string{"thưởng đại lý", "thưởng nóng", "thưởng top", "thưởng doanh số", "thưởng cvtv", "thưởng chuyên viên"}
	// Folded phrases, whole words.
	dropLineWords = []string{
		"cvtv", "hoa hong", "ho tro marketing", "chi phi marketing", "voucher rieng",
		"internal", "san f1", "kho drive dai ly", "nguoi dai dien",
		"mst", "msdn", "ma so thue", "ma so doanh nghiep",
	}
	// People who are never named to a customer (folded).
	dropNames = []string{"vuong minh hai", "tran van hieu", "nguyen tien thanh", "hoang cao tien"}
	// Raw substrings, lower case: links and internal paths.
	dropLineRaw = []string{
		"drive.google.com", "docs.google.com", "tai-lieu/", "dulieu/", "memory/",
		"muc-bao-mat", "pham-vi", "cap-nguon",
	}

	// phoneRe is a Vietnamese mobile (0 + 9 digits) or landline (02 + 9
	// digits) number, with or without +84 and single separators.
	phoneRe = regexp.MustCompile(`(?:\+84[\s.\-]?|\b0)(?:[35789](?:[\s.\-]?\d){8}|2(?:[\s.\-]?\d){9})\b`)
	// fileRe is a document or image file name.
	fileRe = regexp.MustCompile(`(?i)[\p{L}\p{N}_\-]+\.(?:pdf|png|jpe?g|webp|docx?|xlsx?|pptx?)\b`)
)

// leaks reports lines that must never reach a customer anywhere, the rules
// section included: phone numbers, named people, links and internal paths,
// tax and registration numbers.
func leaks(l string) bool {
	if phoneRe.MatchString(l) || fileRe.MatchString(l) {
		return true
	}
	low := lower(l)
	for _, w := range dropLineRaw {
		if strings.Contains(low, w) {
			return true
		}
	}
	f := kienthuc.Fold(l)
	for _, w := range dropNames {
		if hasWords(f, w) {
			return true
		}
	}
	for _, w := range []string{"mst", "msdn", "ma so thue", "ma so doanh nghiep"} {
		if hasWords(f, w) {
			return true
		}
	}
	return false
}

// dropLine is leaks plus the internal-money and internal-label filters.
func dropLine(l string) bool {
	if leaks(l) {
		return true
	}
	low := lower(l)
	for _, w := range dropLineLower {
		if strings.Contains(low, w) {
			return true
		}
	}
	f := kienthuc.Fold(l)
	for _, w := range dropLineWords {
		if hasWords(f, w) {
			return true
		}
	}
	return false
}

// Fact fixes.
var (
	handoverRe = regexp.MustCompile(`(?i)(?:quý\s*(?:i|1)|q\.?\s*1)\s*(?:[/\-.]|\s)?\s*(?:năm\s*)?2031`)
	landRe     = regexp.MustCompile(`(?:^|[^\d.,])9\.?366(?:[.,]\d+)?`)
	percentRe  = regexp.MustCompile(`\d+(?:[.,]\d+)?\s*%`)
	listPrefix = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)
)

// fixer rewrites or drops lines that contradict the owner's decisions. One
// fixer serves the whole pack so the early-payment line is written once.
type fixer struct {
	fastPayDone    bool
	fastPayPending bool // a table row was dropped; write the line after the table
}

// fix returns the lines to write in place of l (none to drop it).
func (x *fixer) fix(l string) []string {
	var out []string
	isRow := strings.HasPrefix(strings.TrimSpace(l), "|")
	if x.fastPayPending && !isRow {
		x.fastPayPending = false
		if !x.fastPayDone {
			x.fastPayDone = true
			out = append(out, FastPay, "")
		}
	}

	l = handoverRe.ReplaceAllString(l, Handover)
	f := kienthuc.Fold(l)
	if strings.Contains(l, "2031") && hasWords(f, "ban giao") {
		return out
	}
	if landRe.MatchString(l) {
		return out
	}
	if isFastPay(l, f) && !(strings.Contains(l, "14,25") && strings.Contains(l, "13,11")) {
		if isRow {
			x.fastPayPending = true
			return out
		}
		if x.fastPayDone {
			return out
		}
		x.fastPayDone = true
		return append(out, listPrefix.FindString(l)+FastPay)
	}
	if isFastPay(l, f) {
		x.fastPayDone = true
	}
	return append(out, l)
}

// flush writes a pending early-payment line at the end of a document.
func (x *fixer) flush() []string {
	if !x.fastPayPending {
		return nil
	}
	x.fastPayPending = false
	if x.fastPayDone {
		return nil
	}
	x.fastPayDone = true
	return []string{"", FastPay}
}

func isFastPay(l, f string) bool {
	if !hasWords(f, "thanh toan som") && !hasWords(f, "thanh toan nhanh") {
		return false
	}
	if !percentRe.MatchString(l) {
		return false
	}
	for _, w := range []string{"chiet khau", "ck", "giam", "uu dai"} {
		if hasWords(f, w) {
			return true
		}
	}
	return false
}

// headingRe reads a markdown heading.
var headingRe = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

func heading(l string) (int, string, bool) {
	m := headingRe.FindStringSubmatch(l)
	if m == nil {
		return 0, "", false
	}
	return len(m[1]), m[2], true
}

// boldRe is a line that is only bold text, used as a heading in many notes:
// "**Chính sách thưởng đại lý:**".
var boldRe = regexp.MustCompile(`^\s*\*\*([^*]+)\*\*\s*:?\s*$`)

// stripFrontMatter drops a leading YAML block fenced by "---" lines. An
// unclosed fence is not front matter and is left alone.
func stripFrontMatter(s string) string {
	lines := strings.Split(s, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i == len(lines) || strings.TrimSpace(lines[i]) != "---" {
		return s
	}
	for j := i + 1; j < len(lines); j++ {
		if t := strings.TrimSpace(lines[j]); t == "---" || t == "..." {
			return strings.Join(lines[j+1:], "\n")
		}
	}
	return s
}

// normalise is the form every document is read in: NFC, "\n" line ends.
func normalise(s string) string {
	return norm.NFC.String(strings.ReplaceAll(s, "\r\n", "\n"))
}

// clean applies the section filters, line filters and fact fixes to one
// document (already without front matter).
func clean(doc string, x *fixer) string {
	var out []string
	skip := 0         // level of the heading being skipped, 0 when none
	skipBold := false // inside a dropped bold pseudo-heading, until a blank line
	for l := range strings.SplitSeq(doc, "\n") {
		if lvl, text, ok := heading(l); ok {
			if skip > 0 && lvl > skip {
				continue
			}
			skip, skipBold = 0, false
			if dropHeading(text) {
				skip = lvl
				continue
			}
		} else if skip > 0 {
			continue
		}
		if skipBold {
			if strings.TrimSpace(l) == "" {
				skipBold = false
			}
			continue
		}
		if m := boldRe.FindStringSubmatch(l); m != nil && dropHeading(m[1]) {
			skipBold = true
			continue
		}
		if dropLine(l) {
			continue
		}
		out = append(out, x.fix(l)...)
	}
	out = append(out, x.flush()...)
	return tidy(out)
}

// cleanRules is the treatment of the "Không được nói" section: it names what
// not to say, so only the hard leaks come out and no fact is rewritten.
func cleanRules(text string) string {
	var out []string
	for l := range strings.SplitSeq(text, "\n") {
		if _, _, ok := heading(l); ok {
			// Its own sub-headings sit below "## Luật nói với khách".
			l = "### " + strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
		}
		if leaks(l) {
			continue
		}
		out = append(out, l)
	}
	return tidy(out)
}

var tableSepRe = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)*\|?\s*$`)

// tidy removes what filtering left empty: tables with no rows, headings with
// no body, runs of blank lines.
func tidy(lines []string) string {
	// Tables reduced to header and separator.
	var t []string
	for i := 0; i < len(lines); {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			t = append(t, lines[i])
			i++
			continue
		}
		j := i
		for j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "|") {
			j++
		}
		block := lines[i:j]
		if !(len(block) <= 2 && (len(block) < 2 || tableSepRe.MatchString(block[1]))) {
			t = append(t, block...)
		}
		i = j
	}
	// Headings with nothing under them, repeated until stable so a parent
	// whose children all went goes too.
	for {
		var u []string
		changed := false
		for i, l := range t {
			if lvl, _, ok := heading(l); ok {
				next := ""
				for _, n := range t[i+1:] {
					if strings.TrimSpace(n) != "" {
						next = n
						break
					}
				}
				nl, _, nh := heading(next)
				if next == "" || (nh && nl <= lvl) {
					changed = true
					continue
				}
			}
			u = append(u, l)
		}
		t = u
		if !changed {
			break
		}
	}
	// Blank-line runs.
	var b strings.Builder
	blank := true
	for _, l := range t {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}
