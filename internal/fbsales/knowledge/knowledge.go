// Package knowledge builds what the customer-facing Facebook sales agent of
// the A&K Tower project knows. HS Holding resells the project as an F1
// agency, so the sources it draws on (the owner-approved project document
// and Khởi Tâm's knowledge notes) carry internal matter a customer must never
// see: agency commission, marketing budgets, staff names and phones, Drive
// links, file paths. Build strips all of it and settles the facts the owner
// decided where the sources disagree.
package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
)

// MaxChars caps the pack. Over it, the lowest-priority material goes first.
var MaxChars = 140_000 // about 45k tokens; gpt-6.2-sol answers in seconds at this size

// RulesHeading is where the approved document's do-not-say list goes, at the
// top of the pack.
const RulesHeading = "## Luật nói với khách"

// ApprovedTitle heads the approved project document.
const ApprovedTitle = "Tài liệu dự án A&K Tower"

// ApprovedSource names the approved document in Pack.Sources.
const ApprovedSource = "system_configs:" + kienthuc.StateKey

// ErrNotFound is what a Source returns for a document that does not exist.
var ErrNotFound = errors.New("knowledge: document not found")

// ErrNoApproved means there is no owner-approved project document yet; the
// agent has nothing it may say.
var ErrNoApproved = errors.New("knowledge: no approved project document")

// Source reads the inputs. GetApproved is the approved project document's
// markdown; GetDoc and ListDocs read the agent-level memory documents.
// Missing documents answer ErrNotFound.
type Source interface {
	GetApproved(ctx context.Context) (string, error)
	GetDoc(ctx context.Context, path string) (string, error)
	ListDocs(ctx context.Context, prefix string) ([]string, error)
}

// Pack is the cleaned knowledge, ready to put in the agent's prompt.
type Pack struct {
	Markdown string
	// Sources are the documents that made it in, in order.
	Sources []string
	// Notes say what was left out and why (missing documents, size cap).
	Notes   []string
	BuiltAt time.Time
	// Hash is over Markdown only, so it is stable across rebuilds of the
	// same content.
	Hash string
}

// MemoryPrefix is where Khởi Tâm keeps its knowledge notes.
const MemoryPrefix = "memory/kien-thuc-"

// memoryDocs are the notes taken, highest priority first. The legal series
// (phap-ly-01..) is found by listing and goes where the "" path is.
var memoryDocs = []struct{ path, title string }{
	{"memory/kien-thuc-chinh-sach-cdt-ak-tower.md", "Chính sách chủ đầu tư"},
	{"memory/kien-thuc-gia-ak-tower.md", "Giá bán"},
	{"memory/kien-thuc-phap-ly-du-an.md", "Pháp lý dự án"},
	{"memory/kien-thuc-qa-ak-tower.md", "Hỏi đáp thường gặp"},
	{"", ""}, // the legal series
	{"memory/kien-thuc-dao-tao-ak-tower.md", "Kiến thức dự án"},
	{LayoutPath, "Layout căn hộ"},
}

// LayoutPath is the apartment layout note, the first to shrink when the pack
// is too large.
const LayoutPath = "memory/kien-thuc-ak-tower-layout-can-ho.md"

var (
	legalRe = regexp.MustCompile(`^memory/kien-thuc-phap-ly-(\d{2})-[^/]*\.md$`)
	// excludedRe are notes dropped whole: phap-ly-07 is about people.
	excludedRe = regexp.MustCompile(`^memory/kien-thuc-phap-ly-07-|nhan-vat|nguoi-dai-dien`)
)

type part struct {
	source, title, text string
}

// Build reads every input, strips what is internal and puts the pack
// together. It fails when the approved document is missing or a store
// errors; a missing memory note is only noted.
func Build(ctx context.Context, src Source) (Pack, error) {
	raw, err := src.GetApproved(ctx)
	if errors.Is(err, ErrNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return Pack{}, ErrNoApproved
	}
	if err != nil {
		return Pack{}, fmt.Errorf("knowledge: read approved document: %w", err)
	}
	pack := Pack{BuiltAt: time.Now()}
	x := &fixer{}

	rules, body := splitApproved(normalise(stripFrontMatter(normalise(raw))))
	rules = cleanRules(rules)
	approved := part{ApprovedSource, ApprovedTitle, clean(body, x)}

	listed, err := src.ListDocs(ctx, MemoryPrefix)
	if err != nil {
		return Pack{}, fmt.Errorf("knowledge: list memory documents: %w", err)
	}
	var legal []string
	for _, p := range listed {
		if legalRe.MatchString(p) && !excludedRe.MatchString(p) {
			legal = append(legal, p)
		}
	}
	slices.Sort(legal)

	var parts []part
	add := func(path, title string) error {
		if excludedRe.MatchString(path) {
			return nil
		}
		text, err := src.GetDoc(ctx, path)
		if errors.Is(err, ErrNotFound) {
			pack.Notes = append(pack.Notes, "thiếu tài liệu: "+path)
			return nil
		}
		if err != nil {
			return fmt.Errorf("knowledge: read %s: %w", path, err)
		}
		h1, body := takeTitle(normalise(stripFrontMatter(normalise(text))))
		if title == "" {
			title = h1
		}
		if title == "" {
			title = "Pháp lý " + legalRe.FindStringSubmatch(path)[1]
		}
		if c := clean(body, x); c != "" {
			parts = append(parts, part{path, title, c})
		}
		return nil
	}
	for _, d := range memoryDocs {
		if d.path != "" {
			if err := add(d.path, d.title); err != nil {
				return Pack{}, err
			}
			continue
		}
		for _, p := range legal {
			if err := add(p, ""); err != nil {
				return Pack{}, err
			}
		}
	}

	parts, notes := fit(rules, approved, parts)
	pack.Notes = append(pack.Notes, notes...)
	pack.Markdown = render(rules, approved, parts)
	pack.Sources = append(pack.Sources, approved.source)
	for _, p := range parts {
		pack.Sources = append(pack.Sources, p.source)
	}
	sum := sha256.Sum256([]byte(pack.Markdown))
	pack.Hash = hex.EncodeToString(sum[:])
	return pack, nil
}

// splitApproved takes the "Không được nói" section out of the approved
// document. What comes before the first section (the title and the note
// about who approved it) is for staff and is dropped.
func splitApproved(md string) (rules, body string) {
	var r, b []string
	in, started := false, false
	for l := range strings.SplitSeq(md, "\n") {
		if lvl, text, ok := heading(l); ok && lvl == 2 {
			started = true
			in = kienthuc.Fold(text) == kienthuc.Fold(kienthuc.SectionDoNotSay)
			if in {
				continue
			}
		}
		switch {
		case !started:
		case in:
			r = append(r, l)
		default:
			b = append(b, l)
		}
	}
	return strings.Join(r, "\n"), strings.Join(b, "\n")
}

// takeTitle removes a note's leading "# " title and returns it. Any other
// "# " heading becomes "## " so it stays below the pack's own titles.
func takeTitle(md string) (string, string) {
	var title string
	var out []string
	first := true
	for l := range strings.SplitSeq(md, "\n") {
		if lvl, text, ok := heading(l); ok {
			if lvl == 1 {
				if first {
					title, first = text, false
					continue
				}
				l = "## " + text
			}
			first = false
		}
		out = append(out, l)
	}
	if dropHeading(title) || dropLine(title) {
		title = ""
	}
	return title, strings.Join(out, "\n")
}

func render(rules string, approved part, parts []part) string {
	var b strings.Builder
	if rules != "" {
		b.WriteString(RulesHeading + "\n\n" + rules + "\n\n")
	}
	for _, p := range append([]part{approved}, parts...) {
		if p.text == "" {
			continue
		}
		fmt.Fprintf(&b, "# %s\n\n%s\n\n", p.title, p.text)
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// fit keeps the pack under MaxChars: first the layout note loses its table
// rows, then whole notes go from the lowest priority up. The rules and the
// approved document always stay.
func fit(rules string, approved part, parts []part) ([]part, []string) {
	size := func(ps []part) int { return utf8.RuneCountInString(render(rules, approved, ps)) }
	var notes []string
	if size(parts) <= MaxChars {
		return parts, nil
	}
	if i := slices.IndexFunc(parts, func(p part) bool { return p.source == LayoutPath }); i >= 0 {
		var kept []string
		for l := range strings.SplitSeq(parts[i].text, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "|") {
				kept = append(kept, l)
			}
		}
		parts[i].text = tidy(kept)
		notes = append(notes, "quá giới hạn: bỏ các dòng bảng của "+LayoutPath)
		if parts[i].text == "" {
			parts = slices.Delete(parts, i, i+1)
		}
	}
	for len(parts) > 0 && size(parts) > MaxChars {
		last := parts[len(parts)-1]
		parts = parts[:len(parts)-1]
		notes = append(notes, "quá giới hạn: bỏ "+last.source)
	}
	if size(parts) > MaxChars {
		notes = append(notes, fmt.Sprintf("tài liệu đã duyệt một mình đã vượt %d ký tự", MaxChars))
	}
	return parts, notes
}
