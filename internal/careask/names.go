package careask

import (
	"strings"
	"unicode"

	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

// honorifics are the words a customer's name in the CRM often starts with,
// as typed, and how to write them.
var honorifics = map[string]string{
	"anh": "anh", "a": "anh", "chi": "chị", "c": "chị", "em": "em", "e": "em",
	"co": "cô", "chu": "chú", "bac": "bác", "ong": "ông", "ba": "bà", "di": "dì",
}

// surnames are common Vietnamese family names. A name that starts with one
// is written family name first, so the given name is the last word.
var surnames = map[string]bool{
	"nguyen": true, "tran": true, "le": true, "pham": true, "hoang": true, "huynh": true,
	"phan": true, "vu": true, "vo": true, "dang": true, "bui": true, "do": true, "ho": true,
	"ngo": true, "duong": true, "ly": true, "dinh": true, "doan": true, "luong": true,
	"trinh": true, "mai": true, "ta": true, "ha": true, "cao": true, "lam": true, "to": true,
	"chau": true, "truong": true, "la": true, "quach": true, "thai": true, "kieu": true,
	"tang": true, "khuc": true, "au": true, "tieu": true, "luu": true, "dao": true,
}

func folded(w string) string { return strings.TrimSpace(motivation.Fold(w)) }

// nameWords drops what is not part of a name: numbers, codes, phone
// numbers ("Lan 2PN 0912…" → "Lan").
func nameWords(name string) []string {
	var out []string
	for _, w := range strings.Fields(name) {
		letters, other := 0, 0
		for _, r := range w {
			switch {
			case unicode.IsLetter(r):
				letters++
			case unicode.IsDigit(r):
				other++
			}
		}
		if letters > 0 && other == 0 {
			out = append(out, w)
		}
	}
	return out
}

// ShortName is how a customer is named in a group: the honorific the CRM
// name starts with, if any, and the given name's initial — "anh T.". The
// full name and the phone number stay in the CRM.
func ShortName(name string) string {
	words := nameWords(name)
	prefix := ""
	if len(words) > 1 {
		if h, ok := honorifics[folded(words[0])]; ok {
			prefix, words = h, words[1:]
		}
	}
	if len(words) == 0 {
		return prefix
	}
	given := words[0]
	if len(words) >= 2 && surnames[folded(words[0])] {
		given = words[len(words)-1]
	}
	initial := string(unicode.ToUpper([]rune(given)[0])) + "."
	if prefix == "" {
		return initial
	}
	return prefix + " " + initial
}

// GivenName is what to call a member of staff by: the last word of a
// Vietnamese full name ("Nguyễn Cửu Tấn Phong" → "Phong").
func GivenName(name string) string {
	words := nameWords(name)
	if len(words) == 0 {
		return strings.TrimSpace(name)
	}
	return words[len(words)-1]
}
