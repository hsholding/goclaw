package personal

import (
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
)

// styledSpans returns, for each style, the substring it covers — so tests
// assert on what is formatted rather than on raw offsets.
func styledSpans(t *testing.T, text string, styles []protocol.TextStyle) map[string][]string {
	t.Helper()
	units := utf16.Encode([]rune(text))
	out := map[string][]string{}
	for _, st := range styles {
		if st.Start < 0 || st.Len <= 0 || st.Start+st.Len > len(units) {
			t.Fatalf("style %+v outside text of %d units", st, len(units))
		}
		out[st.St] = append(out[st.St], string(utf16.Decode(units[st.Start:st.Start+st.Len])))
	}
	return out
}

func TestRenderStyled_BasicMarkers(t *testing.T) {
	text, styles := renderStyled("Xin **chào** anh, *nghiêng* và __gạch chân__ và ~~bỏ~~ và `mã`.")
	if text != "Xin chào anh, nghiêng và gạch chân và bỏ và mã." {
		t.Fatalf("text = %q", text)
	}
	spans := styledSpans(t, text, styles)
	want := map[string]string{
		protocol.StyleBold: "chào|mã", protocol.StyleItalic: "nghiêng",
		protocol.StyleUnderline: "gạch chân", protocol.StyleStrikeThrough: "bỏ",
	}
	for st, w := range want {
		if got := strings.Join(spans[st], "|"); got != w {
			t.Errorf("style %s covers %q, want %q", st, got, w)
		}
	}
}

// The OpenClaw plugin drifted bold ranges by 2–4 characters per earlier marker
// pair. Offsets here are computed in one pass, so mixed markers stay aligned.
func TestRenderStyled_MixedMarkersDoNotDrift(t *testing.T) {
	text, styles := renderStyled("*a* `b` __c__ ~~d~~ rồi tới **Hạn chót: 15/11** 😀 và **lần hai**")
	spans := styledSpans(t, text, styles)
	bold := spans[protocol.StyleBold]
	if len(bold) != 3 || bold[0] != "b" || bold[1] != "Hạn chót: 15/11" || bold[2] != "lần hai" {
		t.Errorf("bold spans = %q", bold)
	}
	if text != "a b c d rồi tới Hạn chót: 15/11 😀 và lần hai" {
		t.Errorf("text = %q", text)
	}
}

func TestRenderStyled_ColourAndSizeTags(t *testing.T) {
	text, styles := renderStyled("**Hạn chót:** {red}15/11{/red} — {green}**đã xong**{/green} {big}to{/big} {small}nhỏ{/small} {orange}cam{/orange} {yellow}vàng{/yellow}")
	if text != "Hạn chót: 15/11 — đã xong to nhỏ cam vàng" {
		t.Fatalf("text = %q", text)
	}
	spans := styledSpans(t, text, styles)
	for st, w := range map[string]string{
		protocol.StyleRed: "15/11", protocol.StyleGreen: "đã xong", protocol.StyleBig: "to",
		protocol.StyleSmall: "nhỏ", protocol.StyleOrange: "cam", protocol.StyleYellow: "vàng",
		protocol.StyleBold: "Hạn chót:|đã xong",
	} {
		if got := strings.Join(spans[st], "|"); got != w {
			t.Errorf("style %s covers %q, want %q", st, got, w)
		}
	}
}

func TestRenderStyled_HeadingsBulletsAndBlocks(t *testing.T) {
	md := "# Báo cáo **ngày**\n\n### Mục nhỏ\n- việc một\n* việc hai\n\n> trích\n\n---\n\n[web](https://a.b) ![ảnh](x.png)\n```go\nx := 1\n```"
	text, styles := renderStyled(md)
	want := "Báo cáo ngày\n\nMục nhỏ\n• việc một\n• việc hai\n\ntrích\n\nweb (https://a.b) \nx := 1"
	if text != want {
		t.Fatalf("text = %q\nwant  %q", text, want)
	}
	spans := styledSpans(t, text, styles)
	if got := strings.Join(spans[protocol.StyleBold], "|"); got != "Báo cáo ngày|Mục nhỏ" {
		t.Errorf("bold = %q", got)
	}
	if got := strings.Join(spans[protocol.StyleBig], "|"); got != "Báo cáo ngày" {
		t.Errorf("big = %q (only # and ## headings are enlarged)", got)
	}
}

func TestRenderStyled_BoldItalicTriple(t *testing.T) {
	text, styles := renderStyled("***rất quan trọng***")
	spans := styledSpans(t, text, styles)
	if text != "rất quan trọng" || len(spans[protocol.StyleBold]) != 1 || len(spans[protocol.StyleItalic]) != 1 {
		t.Errorf("text=%q spans=%v", text, spans)
	}
}

func TestRenderStyled_UnbalancedAndLiteralSymbolsAreKept(t *testing.T) {
	for in, want := range map[string]string{
		"giá 5 * 3 = 15 * 2":       "giá 5 * 3 = 15 * 2",
		"file *.txt và *.md":       "file *.txt và *.md",
		"mở **đậm mà không đóng":   "mở **đậm mà không đóng",
		"{red}quên đóng thẻ":       "{red}quên đóng thẻ",
		"đóng thừa {/red} ở đây":   "đóng thừa {/red} ở đây",
		"**dòng một\ndòng hai**":   "**dòng một\ndòng hai**",
		"`a ** b` còn **đậm** nữa": "a ** b còn đậm nữa",
		"{khong_phai_the} giữ":     "{khong_phai_the} giữ",
	} {
		text, styles := renderStyled(in)
		if text != want {
			t.Errorf("renderStyled(%q) text = %q, want %q", in, text, want)
		}
		styledSpans(t, text, styles) // ranges must stay inside the text
	}
	text, styles := renderStyled("`a ** b` còn **đậm** nữa")
	if got := strings.Join(styledSpans(t, text, styles)[protocol.StyleBold], "|"); got != "a ** b|đậm" {
		t.Errorf("markers inside code must be literal; bold = %q", got)
	}
}

func TestRenderStyled_TagSpansLines(t *testing.T) {
	text, styles := renderStyled("{red}dòng một\ndòng hai{/red}")
	if got := styledSpans(t, text, styles)[protocol.StyleRed]; len(got) != 1 || got[0] != "dòng một\ndòng hai" {
		t.Errorf("red = %q", got)
	}
}

func TestRenderStyled_PlainTextUntouched(t *testing.T) {
	text, styles := renderStyled("  Chào anh, em đã xong việc.  ")
	if text != "Chào anh, em đã xong việc." || len(styles) != 0 {
		t.Errorf("text=%q styles=%v", text, styles)
	}
	if text, styles := renderStyled(""); text != "" || styles != nil {
		t.Errorf("empty input: %q %v", text, styles)
	}
}

func TestSplitStyled_CarriesStylesAcrossChunks(t *testing.T) {
	line := strings.Repeat("a", 30)
	md := "**" + line + "**\n{red}" + line + "\n" + line + "{/red}\n" + line + " 😀"
	text, styles := renderStyled(md)
	chunks := splitStyled(text, styles, 40)
	if len(chunks) < 3 {
		t.Fatalf("want several chunks, got %d", len(chunks))
	}
	var joined []string
	red := 0
	for _, c := range chunks {
		if n := len(utf16.Encode([]rune(c.Text))); n > 40 {
			t.Errorf("chunk of %d units exceeds limit", n)
		}
		spans := styledSpans(t, c.Text, c.Styles) // fails if a range leaves its chunk
		red += len(spans[protocol.StyleRed])
		joined = append(joined, c.Text)
	}
	if strings.Join(joined, "\n") != text {
		t.Errorf("chunks do not reassemble the text:\n%q\n%q", joined, text)
	}
	if red != 2 {
		t.Errorf("the red range spanning two lines should appear in 2 chunks, got %d", red)
	}
	if got := styledSpans(t, chunks[0].Text, chunks[0].Styles)[protocol.StyleBold]; len(got) != 1 || got[0] != line {
		t.Errorf("first chunk bold = %q", got)
	}
	// A text that fits is returned whole.
	if one := splitStyled("ngắn", nil, 40); len(one) != 1 || one[0].Text != "ngắn" {
		t.Errorf("short text split: %+v", one)
	}
}

func TestSplitStyled_NeverSplitsSurrogatePair(t *testing.T) {
	text := strings.Repeat("😀", 30) // 60 UTF-16 units, no spaces or newlines
	for _, c := range splitStyled(text, nil, 7) {
		if !strings.HasPrefix(text, c.Text) && !strings.Contains(text, c.Text) || strings.ContainsRune(c.Text, '�') {
			t.Fatalf("chunk broke an emoji: %q", c.Text)
		}
	}
}

func TestTextStyleSetting(t *testing.T) {
	if !newTestChannel(t, config.ZaloPersonalConfig{}).textStyleEnabled() {
		t.Error("text styling should be on by default")
	}
	off := false
	if newTestChannel(t, config.ZaloPersonalConfig{TextStyle: &off}).textStyleEnabled() {
		t.Error("text_style=false not honoured")
	}
	if got := stripStyleTags("{red}đỏ{/red} và {big}to{/big} {khac}"); got != "đỏ và to {khac}" {
		t.Errorf("stripStyleTags = %q", got)
	}
}

// Photo captions have no style support on Zalo: markers must not leak through.
func TestCaptionIsReducedToPlainText(t *testing.T) {
	got := zalo.StripMarkdown(stripStyleTags("**Bảng giá** {red}mới{/red} tháng 11"))
	if got != "Bảng giá mới tháng 11" {
		t.Errorf("caption = %q", got)
	}
}
