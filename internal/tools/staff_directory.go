package tools

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DirectoryPerson is one person in the tenant directory, flattened for the
// task tools. Code is tenant_users.user_id — the operator-assigned person
// code (for example "HS0009"), which is the only identity the system trusts.
type DirectoryPerson struct {
	Code       string
	Name       string
	Level      string
	Title      string
	Department string
}

// viLetterMap folds the two Vietnamese letters NFD does not decompose.
var viLetterMap = map[rune]rune{'đ': 'd', 'Đ': 'd'}

// foldPersonName reduces a name to a comparison key: lower case, no
// diacritics, single spaces. "Tạ Văn Thảo" and "ta van thao" fold alike, so a
// person can be named the way people actually type.
func foldPersonName(s string) string {
	mapped := make([]rune, 0, len(s))
	for _, r := range s {
		if m, ok := viLetterMap[r]; ok {
			mapped = append(mapped, m)
			continue
		}
		mapped = append(mapped, r)
	}
	var b strings.Builder
	b.Grow(len(mapped))
	for _, r := range norm.NFD.String(string(mapped)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(strings.ToLower(b.String())), " ")
}

// DirectoryPeople flattens tenant_users rows into the directory view. Rows
// without a person code are skipped: a task must name someone the system can
// identify later.
func DirectoryPeople(rows []store.TenantUserData) []DirectoryPerson {
	out := make([]DirectoryPerson, 0, len(rows))
	for _, r := range rows {
		code := strings.TrimSpace(r.UserID)
		if code == "" {
			continue
		}
		p := store.NewVerifiedPerson(code, r.DisplayName, r.Metadata)
		out = append(out, DirectoryPerson{
			Code:       code,
			Name:       p.DisplayName,
			Level:      p.Level,
			Title:      p.Title,
			Department: p.Department,
		})
	}
	return out
}

// ResolvePerson maps what someone typed — a person code, a full name, or part
// of one — onto exactly one person in the directory.
//
// It never guesses. When a name could mean more than one person it returns an
// error naming the candidates, so the agent asks instead of picking: assigning
// work to the wrong colleague is not a mistake a retry can undo.
func ResolvePerson(people []DirectoryPerson, typed string) (DirectoryPerson, error) {
	q := strings.TrimSpace(typed)
	if q == "" {
		return DirectoryPerson{}, fmt.Errorf("no person was named")
	}

	// 1. Person code — the canonical identity, so it wins outright.
	for _, p := range people {
		if strings.EqualFold(p.Code, q) {
			return p, nil
		}
	}

	folded := foldPersonName(q)
	if folded == "" {
		return DirectoryPerson{}, fmt.Errorf("%q does not name anyone in the directory", typed)
	}

	// 2. Whole name.
	var exact []DirectoryPerson
	for _, p := range people {
		if foldPersonName(p.Name) == folded {
			exact = append(exact, p)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		return DirectoryPerson{}, ambiguous(typed, exact)
	}

	// 3. Part of a name — a first name, or a surname. Matching on whole words
	// only, so "An" does not pull in "Thanh".
	var partial []DirectoryPerson
	for _, p := range people {
		if nameContainsWords(foldPersonName(p.Name), folded) {
			partial = append(partial, p)
		}
	}
	switch len(partial) {
	case 1:
		return partial[0], nil
	case 0:
		return DirectoryPerson{}, fmt.Errorf(
			"%q does not name anyone in the directory. Known people: %s",
			typed, personList(people))
	default:
		return DirectoryPerson{}, ambiguous(typed, partial)
	}
}

// nameContainsWords reports whether every word of q appears as a whole word of
// name, in any order. "thao" matches "ta van thao"; "van tha" does not.
func nameContainsWords(name, q string) bool {
	words := strings.Fields(name)
	for qw := range strings.FieldsSeq(q) {
		found := slices.Contains(words, qw)
		if !found {
			return false
		}
	}
	return true
}

func ambiguous(typed string, candidates []DirectoryPerson) error {
	return fmt.Errorf(
		"%q could mean %s — ask which one, then use their person code",
		typed, personList(candidates))
}

// personList renders people as "Name (CODE)", sorted by code so the same set
// always reads the same way.
func personList(people []DirectoryPerson) string {
	items := make([]string, 0, len(people))
	for _, p := range people {
		name := p.Name
		if name == "" {
			name = p.Code
		}
		items = append(items, fmt.Sprintf("%s (%s)", name, p.Code))
	}
	sort.Strings(items)
	return strings.Join(items, ", ")
}

// FindPersonByCode returns the directory entry for a person code.
func FindPersonByCode(people []DirectoryPerson, code string) (DirectoryPerson, bool) {
	for _, p := range people {
		if strings.EqualFold(p.Code, code) {
			return p, true
		}
	}
	return DirectoryPerson{}, false
}

// PersonLabel renders a person for a reply: their name, falling back to the
// code when the directory has no name for them.
func PersonLabel(people []DirectoryPerson, code string) string {
	if code == "" {
		return ""
	}
	if p, ok := FindPersonByCode(people, code); ok && p.Name != "" {
		return p.Name
	}
	return code
}
