package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
)

func TestParseReviewQueueKeepsOnlyWaitingEntries(t *testing.T) {
	doc := `# Chờ duyệt

## CD-001 · 15/11 · kiến thức · từ anh Pháp
- Nội dung: giá căn 2PN tháng 12
- Trạng thái: đã duyệt 16/11

## CD-002 · 16/11 · bài học · từ Vỹ
- Nội dung: nhắc việc trước 30 phút
- **Trạng thái:** chờ duyệt

## CD-003 · 17/11 · kỹ năng
- Nội dung: quy trình nhận cọc
- Trạng thái: bỏ — trùng CD-002

## CD-004 · 17/11 · kiến thức · từ Mai Điệp
- Nội dung: chưa ghi trạng thái
`
	got := parseReviewQueue(doc)
	want := []string{"CD-002 · 16/11 · bài học · từ Vỹ", "CD-004 · 17/11 · kiến thức · từ Mai Điệp"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
	if len(parseReviewQueue("")) != 0 || len(parseReviewQueue("no headings here\n- Trạng thái: chờ")) != 0 {
		t.Fatal("text without entries must yield nothing")
	}
}

func TestPendingDigestIsSilentWhenNothingWaits(t *testing.T) {
	if !(pendingDigest{}).empty() {
		t.Fatal("zero digest must be empty")
	}
	for _, d := range []pendingDigest{
		{Queue: []string{"x"}}, {ErrorRuns: 1}, {StuckRuns: 1}, {Pairing: 1}, {DiskPct: 90},
		{Evolution: []string{"x"}}, {SkillIdeas: []string{"x"}}, {CronErrors: []string{"x"}},
	} {
		if d.empty() {
			t.Fatalf("%+v must not be empty", d)
		}
	}
}

func TestFormatPendingDigest(t *testing.T) {
	d := pendingDigest{
		Queue:      []string{"CD-1", "CD-2", "CD-3", "CD-4", "CD-5", "CD-6", "CD-7"},
		CronErrors: []string{"quet-so-viec: timeout"},
		ErrorRuns:  4,
		Errors:     []pendingCount{{3, "9router   timeout\nafter 120s"}, {1, "deepseek 400"}},
		DiskPct:    91,
		DiskFree:   "4.2 GB",
	}
	out := formatPendingDigest(d, i18n.LocaleVI, time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"Việc chờ quyết định** · 18/11 08:00",
		"Chờ duyệt: 7**", "• CD-5", "… và 2 mục khác",
		"Lịch tự động bị lỗi: 1", "• quet-so-viec: timeout",
		"Lỗi trong 24 giờ qua: 4 lượt", "• 3× 9router timeout after 120s",
		"Ổ đĩa đã dùng 91%** (còn trống 4.2 GB)",
		"Trả lời để duyệt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("digest misses %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "CD-6") || strings.Contains(out, "Việc treo") {
		t.Errorf("digest shows more than asked:\n%s", out)
	}
}

func TestShortLineAndHumanBytes(t *testing.T) {
	long := strings.Repeat("ạ", pendingMaxItemRunes+10)
	if got := shortLine(long); len([]rune(got)) != pendingMaxItemRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("long line not cut to %d runes: %d", pendingMaxItemRunes, len([]rune(got)))
	}
	if shortLine("  ") != "(?)" {
		t.Fatal("blank item must still show something")
	}
	if got := humanBytes(4_509_715_660); got != "4.2 GB" {
		t.Fatalf("humanBytes = %q", got)
	}
}

func TestPendingDigestKeysAreTranslated(t *testing.T) {
	keys := []string{
		i18n.MsgPendingTitle, i18n.MsgPendingQueue, i18n.MsgPendingEvolution, i18n.MsgPendingSkillIdeas,
		i18n.MsgPendingCronErrors, i18n.MsgPendingErrors, i18n.MsgPendingStuck, i18n.MsgPendingPairing,
		i18n.MsgPendingDisk, i18n.MsgPendingMore, i18n.MsgPendingFooter, i18n.MsgPendingNothing,
	}
	for _, locale := range []string{i18n.LocaleEN, i18n.LocaleVI, i18n.LocaleZH} {
		for _, k := range keys {
			if msg := i18n.T(locale, k); msg == k || strings.TrimSpace(msg) == "" {
				t.Errorf("locale=%s key=%s has no translation", locale, k)
			}
		}
	}
}
