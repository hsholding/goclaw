package motivation

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// downPhrases are ways people here say they are worn out or knocked back.
// Matched on text with accents folded away, as whole words, so "chan" inside
// "chanh" does not count and neither does a customer's name.
//
// This is a cheap first sieve, not a judgement: a message that passes is
// handed to the agent, which reads it properly and stays silent when the
// person was not, in fact, discouraged.
var downPhrases = []string{
	"met qua", "met moi qua", "met moi", "kiet suc", "duoi qua", "oai qua",
	"nan qua", "nan roi", "chan qua", "chan nan", "chan ghe", "chan doi",
	"buon qua", "buon ghe", "that vong", "tuyet vong", "bo cuoc", "muon nghi viec", "muon bo",
	"ap luc qua", "stress qua", "stress", "qua tai", "het dong luc", "mat dong luc", "khong con dong luc",
	"bi khach tu choi", "khach tu choi", "khach chui", "bi chui", "bi mang", "mat khach", "truot khach", "rot khach",
	"khong chot duoc", "chua chot duoc", "e qua", "khong ai mua", "ban khong duoc", "khong ban duoc",
	"toang roi", "hong het roi", "that bai",
}

// Fold reduces text to lower-case words with no accents and no punctuation,
// with a space at each end, so one phrase can be looked for inside another
// as whole words: " tam dat do an " is in " hs tam dat do an chung ".
func Fold(s string) string {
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
	return " " + strings.Join(strings.Fields(b.String()), " ") + " "
}

// SoundsDown reports whether a message reads like somebody discouraged. Long
// messages are left alone: a paragraph that happens to contain "stress" is a
// report or a story, not a sigh.
func SoundsDown(text string) bool {
	if len([]rune(text)) > 200 {
		return false
	}
	f := Fold(text)
	for _, p := range downPhrases {
		if strings.Contains(f, " "+p+" ") {
			return true
		}
	}
	return false
}
