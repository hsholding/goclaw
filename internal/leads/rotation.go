package leads

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Person is a member of staff as this package needs them: who they are in
// the CRM, how the bot reaches them, and what to tag them by in a group.
type Person struct {
	UserID string // Ant CRM user id
	Name   string // full name, as the CRM has it
	Code   string // HS code, when the bot knows them
	// Nick is the name their Zalo account shows in the group, when they have
	// one linked and it is in the group. "@" + Nick becomes a real tag.
	Nick string
}

// Roster is the staff a group's messages can name.
type Roster struct {
	People []Person
}

// ByUserID finds a person by CRM user id.
func (r Roster) ByUserID(id string) (Person, bool) {
	for _, p := range r.People {
		if p.UserID == id {
			return p, true
		}
	}
	return Person{}, false
}

// ByCode finds a person by HS code.
func (r Roster) ByCode(code string) (Person, bool) {
	for _, p := range r.People {
		if p.Code != "" && strings.EqualFold(p.Code, code) {
			return p, true
		}
	}
	return Person{}, false
}

// Next returns the member whose turn it is: the first one after Last who is
// not sitting out today. ok is false when everybody is off.
func (g *Group) Next(date string) (Member, bool) {
	n := len(g.Members)
	if n == 0 {
		return Member{}, false
	}
	start := 0
	if g.Last != "" {
		for i, m := range g.Members {
			if m.UserID == g.Last {
				start = i + 1
				break
			}
		}
	}
	for k := range n {
		m := g.Members[(start+k)%n]
		if !m.Off(date) {
			return m, true
		}
	}
	return Member{}, false
}

// honorifics are the words people put before a name ("anh Long", "c Thảo").
var honorifics = map[string]bool{
	"anh": true, "chi": true, "em": true, "a": true, "c": true, "e": true,
	"ban": true, "sale": true, "co": true, "chu": true,
}

// fold reduces a name to lower-case letters and digits without accents, so
// "Văn Long", "van long" and "@Văn  Long" compare equal.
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

// cleanSaid folds what somebody typed and drops one leading honorific.
func cleanSaid(said string) string {
	f := fold(said)
	words := strings.Fields(f)
	if len(words) > 1 && honorifics[words[0]] {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

// endsWith reports whether name's last words are exactly q's words.
func endsWith(name, q string) bool {
	return name == q || strings.HasSuffix(name, " "+q)
}

// Match finds the salesperson a leader named, by full name, by the Zalo
// name they show in the group, or by the end of either ("Long" for "Lương
// Văn Long"). A name that fits two people is refused rather than guessed: a
// customer handed to the wrong salesperson is not undone by a retry. When
// the candidates include members of the group's rotation, only those count.
func Match(said string, g *Group, r Roster) (Person, error) {
	q := cleanSaid(said)
	if q == "" {
		return Person{}, fmt.Errorf("no name given")
	}
	pick := func(cands []Person) (Person, bool, error) {
		if len(cands) == 0 {
			return Person{}, false, nil
		}
		if g != nil && len(cands) > 1 {
			var members []Person
			for _, p := range cands {
				if _, ok := g.Member(p.UserID); ok {
					members = append(members, p)
				}
			}
			if len(members) > 0 {
				cands = members
			}
		}
		if len(cands) == 1 {
			return cands[0], true, nil
		}
		names := make([]string, 0, len(cands))
		for _, p := range cands {
			names = append(names, p.Name)
		}
		return Person{}, true, fmt.Errorf("\"%s\" fits more than one person (%s): ask for the full name",
			strings.TrimSpace(said), strings.Join(names, ", "))
	}

	var exact, partial []Person
	for _, p := range r.People {
		name, nick := fold(p.Name), fold(p.Nick)
		switch {
		case name == q || (nick != "" && nick == q):
			exact = append(exact, p)
		case endsWith(name, q) || (nick != "" && endsWith(nick, q)):
			partial = append(partial, p)
		}
	}
	if p, done, err := pick(exact); done {
		return p, err
	}
	if p, done, err := pick(partial); done {
		return p, err
	}
	return Person{}, fmt.Errorf("nobody on the staff list is called \"%s\" — ask for the full name as the CRM has it", strings.TrimSpace(said))
}

// Hours is the part of the day the follow-up clock runs, in minutes after
// midnight Vietnam time. A number handed out at night starts its clock when
// the window opens: nobody is tagged in front of the group at 1 am.
type Hours struct {
	Start, End int
}

// always reports whether the window covers the whole day.
func (h Hours) always() bool { return h.Start == h.End || h.Start < 0 || h.End > 24*60 }

// Add returns the moment d of working time after t.
func (h Hours) Add(t time.Time, d time.Duration, zone *time.Location) time.Time {
	if h.always() || h.End < h.Start {
		return t.Add(d)
	}
	t = t.In(zone)
	for range 400 { // a bound, not a limit anybody reaches
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, zone)
		open := day.Add(time.Duration(h.Start) * time.Minute)
		shut := day.Add(time.Duration(h.End) * time.Minute)
		if t.Before(open) {
			t = open
		}
		if !t.Before(shut) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, zone).Add(time.Duration(h.Start) * time.Minute)
			continue
		}
		left := shut.Sub(t)
		if d <= left {
			return t.Add(d)
		}
		d -= left
		t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, zone).Add(time.Duration(h.Start) * time.Minute)
	}
	return t
}

// Within reports whether t falls inside the window.
func (h Hours) Within(t time.Time, zone *time.Location) bool {
	if h.always() || h.End < h.Start {
		return true
	}
	t = t.In(zone)
	m := t.Hour()*60 + t.Minute()
	return m >= h.Start && m < h.End
}

// ParseHours reads "07:30-23:30".
func ParseHours(s string) (Hours, bool) {
	parts := strings.Split(strings.TrimSpace(s), "-")
	if len(parts) != 2 {
		return Hours{}, false
	}
	a, ok1 := ParseClock(parts[0])
	b, ok2 := ParseClock(parts[1])
	if !ok1 || !ok2 {
		return Hours{}, false
	}
	return Hours{Start: a, End: b}, true
}

// ParseClock reads "HH:MM" as minutes after midnight.
func ParseClock(s string) (int, bool) {
	var h, m int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d:%d", &h, &m); err != nil {
		return 0, false
	}
	if h < 0 || h > 24 || m < 0 || m > 59 || (h == 24 && m != 0) {
		return 0, false
	}
	return h*60 + m, true
}

// Fold is the comparison form of a name: lower case, no accents, single
// spaces. Exported so the gateway matches directory names the same way.
func Fold(s string) string { return fold(s) }
