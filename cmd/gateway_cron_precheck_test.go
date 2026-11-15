package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const precheckBook = `# Sổ việc

## Việc đang mở

| Mã | Giờ hẹn |
|---|---|
| V-001 | 2026-11-10 08:00 |

## Hàng gửi

Loại: nhac. Dòng xếp theo "Gửi lúc" tăng dần.

| Gửi lúc | Gửi cho | Loại | Mã việc | Nội dung tin |
|---|---|---|---|---|
%s

## Bản tin sáng

| Người | Tên |
|---|---|
| 2026-01-01 00:00 | bẫy: bảng khác không được tính |
`

func writeBook(t *testing.T, rows string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "so-viec.md")
	body := []byte(sprintfBook(rows))
	if err := os.WriteFile(p, body, 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func sprintfBook(rows string) string {
	return strings.Replace(precheckBook, "%s", rows, 1)
}

func TestCronPrecheckDueRows(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		t.Skip("tzdata not available")
	}
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, loc)
	job := func(path string) *store.CronJob {
		j := &store.CronJob{Name: "quet-so-viec"}
		j.Schedule.TZ = "Asia/Ho_Chi_Minh"
		j.Payload.Precheck = &store.CronPrecheck{Kind: store.CronPrecheckDueRows, Path: path, Heading: "Hàng gửi", Column: "Gửi lúc"}
		return j
	}
	cases := []struct {
		name, rows string
		skip       bool
	}{
		{"empty queue", "", true},
		{"only future rows", "| 2026-11-16 09:00 | person:HS0006 | nhac | V-015 | x |\n| 2026-11-15 09:01 | person:HS0006 | nhac | V-016 | y |", true},
		{"row due exactly now", "| 2026-11-15 09:00 | person:HS0006 | nhac | V-015 | x |", false},
		{"overdue row among future ones", "| 2026-11-16 09:00 | a | nhac | V-1 | x |\n| 2026-11-14 20:30 | b | nhac | V-2 | y |", false},
		{"unreadable time runs the agent", "| sáng mai | a | nhac | V-1 | x |", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skip, err := cronPrecheckNothingToDo(job(writeBook(t, tc.rows)), now)
			if err != nil || skip != tc.skip {
				t.Fatalf("skip=%v err=%v, want skip=%v", skip, err, tc.skip)
			}
		})
	}

	// Anything wrong with the precheck itself must run the agent, never skip.
	bad := []*store.CronJob{
		job(filepath.Join(t.TempDir(), "missing.md")),
		func() *store.CronJob { j := job(writeBook(t, "")); j.Payload.Precheck.Heading = "Không có"; return j }(),
		func() *store.CronJob { j := job(writeBook(t, "")); j.Payload.Precheck.Column = "Giờ"; return j }(),
		func() *store.CronJob { j := job(writeBook(t, "")); j.Payload.Precheck.Kind = "other"; return j }(),
		func() *store.CronJob { j := job("relative.md"); return j }(),
	}
	for i, j := range bad {
		if skip, err := cronPrecheckNothingToDo(j, now); skip || err == nil {
			t.Fatalf("bad precheck %d: skip=%v err=%v, want run + error", i, skip, err)
		}
	}

	// No precheck configured: never skip.
	if skip, err := cronPrecheckNothingToDo(&store.CronJob{}, now); skip || err != nil {
		t.Fatalf("no precheck: skip=%v err=%v", skip, err)
	}
}
