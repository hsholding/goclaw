package personal

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// Rendering of agent output into Zalo text styles.
//
// Zalo has no markup: a message is plain text plus a list of style ranges
// (bold, italic, underline, strike-through, four colours, two sizes). The
// agent writes ordinary Markdown plus a few colour/size tags; renderStyled
// turns that into the plain text Zalo shows and the ranges that format it.
//
// Supported syntax:
//
//	**bold**   ***bold italic***   *italic*   __underline__   ~~strike~~
//	`code` (shown bold)            # Heading / ## Heading (bold + big)
//	### Heading (bold)
//	{red}..{/red} {orange}..{/orange} {yellow}..{/yellow} {green}..{/green}
//	{big}..{/big} {small}..{/small}
//
// Offsets are computed while the output is written, in one pass, so nested
// and adjacent styles cannot drift (the bug of removing one marker type at a
// time without re-basing earlier positions).

// styleTags maps a tag name to the Zalo style it applies.
var styleTags = map[string]string{
	"red":    protocol.StyleRed,
	"orange": protocol.StyleOrange,
	"yellow": protocol.StyleYellow,
	"green":  protocol.StyleGreen,
	"big":    protocol.StyleBig,
	"small":  protocol.StyleSmall,
}

var (
	// Structural Markdown that has no Zalo equivalent is normalised first.
	reStyledFenced     = regexp.MustCompile("(?s)```[a-zA-Z0-9]*\\n?(.*?)```")
	reStyledImage      = regexp.MustCompile(`!\[[^\]]*\]\([^)]+\)`)
	reStyledLink       = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	reStyledRule       = regexp.MustCompile(`(?m)^[ \t]*[-*_]{3,}[ \t]*$`)
	reStyledBlockquote = regexp.MustCompile(`(?m)^>\s?(.*)$`)
	reStyledBullet     = regexp.MustCompile(`(?m)^(\s*)[-*+]\s+`)
	reStyledHeader     = regexp.MustCompile(`(?m)^(#{1,6})[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	reStyledNewlines   = regexp.MustCompile(`\n{3,}`)

	// Inline markers and tags, longest alternatives first.
	reStyledToken = regexp.MustCompile("\\*\\*\\*|\\*\\*|__|~~|\\*|`|\\{/?(?:red|orange|yellow|green|big|small)\\}")
	// Tags alone, for the plain-text path.
	reStyledTag = regexp.MustCompile(`\{/?(?:red|orange|yellow|green|big|small)\}`)
)

// stripStyleTags removes colour/size tags, for channels with styling off.
func stripStyleTags(text string) string {
	return reStyledTag.ReplaceAllString(text, "")
}

// markerStyles maps a symmetric Markdown marker to the styles it applies.
var markerStyles = map[string][]string{
	"***": {protocol.StyleBold, protocol.StyleItalic},
	"**":  {protocol.StyleBold},
	"__":  {protocol.StyleUnderline},
	"~~":  {protocol.StyleStrikeThrough},
	"*":   {protocol.StyleItalic},
	"`":   {protocol.StyleBold},
}

type styledToken struct {
	start, end int // byte offsets in the normalised text
	text       string
	partner    int // index of the matching token, -1 = literal text
	closing    bool
	styles     []string
}

// renderStyled converts agent Markdown (plus colour/size tags) into plain
// text and Zalo style ranges. Unbalanced markers are left in the text as
// typed, so nothing the agent wrote is silently dropped.
func renderStyled(md string) (string, []protocol.TextStyle) {
	text := normalizeForZalo(md)
	if text == "" {
		return "", nil
	}

	locs := reStyledToken.FindAllStringIndex(text, -1)
	tokens := make([]styledToken, len(locs))
	for i, loc := range locs {
		tokens[i] = styledToken{start: loc[0], end: loc[1], text: text[loc[0]:loc[1]], partner: -1}
	}
	pairTokens(text, tokens)

	// Emit the text without paired tokens, tracking the UTF-16 offset.
	var out strings.Builder
	var styles []protocol.TextStyle
	openAt := make(map[int]int, len(tokens)) // opener index → UTF-16 offset
	offset := 0
	write := func(s string) {
		out.WriteString(s)
		offset += utf16Units(s)
	}
	pos := 0
	for i, tok := range tokens {
		write(text[pos:tok.start])
		pos = tok.end
		switch {
		case tok.partner < 0:
			write(tok.text) // unbalanced: keep as typed
		case !tok.closing:
			openAt[i] = offset
		default:
			start := openAt[tok.partner]
			if n := offset - start; n > 0 {
				for _, st := range tokens[tok.partner].styles {
					styles = append(styles, protocol.TextStyle{Start: start, Len: n, St: st})
				}
			}
		}
	}
	write(text[pos:])

	plain, styles := trimStyled(out.String(), styles)
	sort.SliceStable(styles, func(a, b int) bool { return styles[a].Start < styles[b].Start })
	return plain, styles
}

// normalizeForZalo rewrites block-level Markdown into plain text and turns
// headings into inline markers handled by the tokenizer.
func normalizeForZalo(md string) string {
	text := strings.ReplaceAll(md, "\r\n", "\n")
	text = reStyledFenced.ReplaceAllString(text, "$1")
	text = reStyledImage.ReplaceAllString(text, "")
	text = reStyledLink.ReplaceAllString(text, "$1 ($2)")
	text = reStyledRule.ReplaceAllString(text, "")
	text = reStyledBlockquote.ReplaceAllString(text, "$1")
	text = reStyledHeader.ReplaceAllStringFunc(text, func(line string) string {
		m := reStyledHeader.FindStringSubmatch(line)
		// Bold markers inside a heading would end the heading's own bold early.
		title := strings.TrimSpace(strings.NewReplacer("***", "", "**", "").Replace(m[2]))
		if title == "" {
			return ""
		}
		if len(m[1]) <= 2 {
			return "{big}**" + title + "**{/big}"
		}
		return "**" + title + "**"
	})
	text = reStyledBullet.ReplaceAllString(text, "${1}• ")
	text = reStyledNewlines.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

// pairTokens decides which tokens form open/close pairs. Rules:
//   - a symmetric marker opens only when followed by a non-space and closes
//     only when preceded by a non-space, and never across a line break;
//   - inside a `code` span every other token is literal;
//   - tags pair {name} with the next {/name}, and may span lines.
func pairTokens(text string, tokens []styledToken) {
	open := map[string]int{} // marker or tag name → index of the pending opener
	codeOpen := -1
	for i := range tokens {
		tok := &tokens[i]
		if codeOpen >= 0 && tok.text != "`" {
			continue // literal inside a code span
		}
		if name, closing, isTag := parseTag(tok.text); isTag {
			if !closing {
				open["{"+name] = i
				continue
			}
			if j, ok := open["{"+name]; ok {
				link(tokens, j, i, []string{styleTags[name]})
				delete(open, "{"+name)
			}
			continue
		}

		j, pending := open[tok.text]
		canClose := pending && tok.start > 0 && !isSpaceBefore(text, tok.start) &&
			!strings.Contains(text[tokens[j].end:tok.start], "\n")
		if canClose {
			link(tokens, j, i, markerStyles[tok.text])
			delete(open, tok.text)
			if tok.text == "`" {
				codeOpen = -1
			}
			continue
		}
		if tok.end < len(text) && !isSpaceAfter(text, tok.end) {
			open[tok.text] = i // (re)open; an abandoned earlier opener stays literal
			if tok.text == "`" {
				codeOpen = i
			}
		} else if tok.text == "`" {
			codeOpen = -1
		}
	}
	// A code span that never closed must not have swallowed later tokens for
	// good: nothing to undo — those tokens were simply left literal.
}

func link(tokens []styledToken, opener, closer int, styles []string) {
	tokens[opener].partner = closer
	tokens[opener].styles = styles
	tokens[closer].partner = opener
	tokens[closer].closing = true
}

func parseTag(tok string) (name string, closing, ok bool) {
	if len(tok) < 3 || tok[0] != '{' || tok[len(tok)-1] != '}' {
		return "", false, false
	}
	name = tok[1 : len(tok)-1]
	if strings.HasPrefix(name, "/") {
		return name[1:], true, true
	}
	return name, false, true
}

func isSpaceBefore(text string, pos int) bool {
	r := []rune(text[:pos])
	return len(r) == 0 || unicode.IsSpace(r[len(r)-1])
}

func isSpaceAfter(text string, pos int) bool {
	for _, r := range text[pos:] {
		return unicode.IsSpace(r)
	}
	return true
}

func utf16Units(s string) int {
	return len(utf16.Encode([]rune(s)))
}

// trimStyled trims surrounding whitespace and re-bases the ranges.
func trimStyled(text string, styles []protocol.TextStyle) (string, []protocol.TextStyle) {
	trimmedLeft := strings.TrimLeftFunc(text, unicode.IsSpace)
	shift := utf16Units(text[:len(text)-len(trimmedLeft)])
	plain := strings.TrimRightFunc(trimmedLeft, unicode.IsSpace)
	return plain, clipStyles(styles, shift, utf16Units(plain))
}

// clipStyles moves ranges left by shift and clips them to [0, length).
func clipStyles(styles []protocol.TextStyle, shift, length int) []protocol.TextStyle {
	out := make([]protocol.TextStyle, 0, len(styles))
	for _, st := range styles {
		start, end := st.Start-shift, st.Start-shift+st.Len
		if start < 0 {
			start = 0
		}
		if end > length {
			end = length
		}
		if end > start {
			out = append(out, protocol.TextStyle{Start: start, Len: end - start, St: st.St})
		}
	}
	return out
}

// styledChunk is one outgoing message.
type styledChunk struct {
	Text   string
	Styles []protocol.TextStyle
}

// splitStyled cuts rendered text into messages of at most maxUnits UTF-16
// code units, preferring a line break, then a space, and carries each style
// range into the chunk(s) it covers.
func splitStyled(text string, styles []protocol.TextStyle, maxUnits int) []styledChunk {
	if text == "" {
		return nil
	}
	units := utf16.Encode([]rune(text))
	if maxUnits <= 0 || len(units) <= maxUnits {
		return []styledChunk{{Text: text, Styles: styles}}
	}
	var chunks []styledChunk
	for start := 0; start < len(units); {
		end := min(start+maxUnits, len(units))
		if end < len(units) {
			cut := lastIndexUnit(units[start:end], '\n')
			if cut < maxUnits/2 {
				if sp := lastIndexUnit(units[start:end], ' '); sp > cut {
					cut = sp
				}
			}
			if cut > 0 {
				end = start + cut
			} else if utf16.IsSurrogate(rune(units[end-1])) && utf16.IsSurrogate(rune(units[end])) &&
				units[end-1] < 0xDC00 {
				end-- // never split a surrogate pair
			}
		}
		raw := string(utf16.Decode(units[start:end]))
		plain, chunkStyles := trimStyled(raw, clipStyles(styles, start, end-start))
		if plain != "" {
			chunks = append(chunks, styledChunk{Text: plain, Styles: chunkStyles})
		}
		start = end
	}
	return chunks
}

func lastIndexUnit(units []uint16, r rune) int {
	for i := len(units) - 1; i >= 0; i-- {
		if rune(units[i]) == r {
			return i
		}
	}
	return -1
}
