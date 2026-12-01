package personal

import (
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// The /viec reply nests a colour tag inside a size tag on the detail line and
// puts a bold subject above it. If nesting did not hold, a person would see
// raw "{red}" in their task list — so this pins the exact shape the command
// emits rather than trusting that it renders.
func TestTheTaskListRendersWithoutLeakingTags(t *testing.T) {
	md := "**Việc đã giao đi:**\n" +
		"1. **làm báo giá cho khách A**\n" +
		"   {small}giao cho Mai Điệp · ▬▬▬▬▭▭▭▭▭▭ 40%{/small}\n" +
		"   {small}hạn 17:00 20/11{/small}\n" +
		"2. **chốt hợp đồng khách B**\n" +
		"   {small}giao cho Tạ Văn Thảo · {red}đang kẹt{/red} · ▬▭▭▭▭▭▭▭▭▭ 10%{/small}\n" +
		"   {small}{red}⚠️ hạn 09:00 12/11 · TRỄ{/red}{/small}\n" +
		"\n{small}/viec — việc được giao · /viectre — việc trễ hạn{/small}"

	plain, styles := renderStyled(md)

	for _, leak := range []string{"{small}", "{/small}", "{red}", "{/red}", "**"} {
		if strings.Contains(plain, leak) {
			t.Errorf("the rendered text still shows %q:\n%s", leak, plain)
		}
	}
	if !strings.Contains(plain, "làm báo giá cho khách A") {
		t.Errorf("the task subject was lost:\n%s", plain)
	}
	if !strings.Contains(plain, "TRỄ") {
		t.Errorf("the overdue marker was lost:\n%s", plain)
	}

	want := map[string]bool{
		protocol.StyleBold:  false,
		protocol.StyleRed:   false,
		protocol.StyleSmall: false,
	}
	for _, s := range styles {
		if _, ok := want[s.St]; ok {
			want[s.St] = true
		}
		if s.Len <= 0 {
			t.Errorf("style %q has length %d", s.St, s.Len)
		}
	}
	for st, found := range want {
		if !found {
			t.Errorf("style %q was never applied; the list would render flat", st)
		}
	}
}

// The deadline is red only when it has passed. A list where everything is red
// tells the reader nothing.
func TestOnlyThePassedDeadlineIsRed(t *testing.T) {
	_, styles := renderStyled("1. **việc A**\n   {small}hạn 17:00 20/11 · 40%{/small}")
	for _, s := range styles {
		if s.St == protocol.StyleRed {
			t.Error("a deadline that has not passed was rendered red")
		}
	}
}
