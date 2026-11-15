package antcrm

import (
	"os"
	"strings"
	"time"
	"unicode"
)

// Zone is the timezone every time in this integration is read and written in.
//
// It is fixed rather than taken from the machine. A container usually runs in
// UTC, and "15:00" read in UTC is ten at night in Vietnam: the appointment is
// booked, the reply looks right, and the salesperson is reminded seven hours
// late. GOCLAW_ANTCRM_TZ overrides it for a company somewhere else.
var Zone = loadZone()

func loadZone() *time.Location {
	name := strings.TrimSpace(os.Getenv("GOCLAW_ANTCRM_TZ"))
	if name == "" {
		name = "Asia/Ho_Chi_Minh"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	// No zone database on this machine. Vietnam has no daylight saving, so a
	// fixed offset is exact rather than approximate.
	return time.FixedZone("ICT", 7*60*60)
}

// maxNameLen bounds a name taken from the CRM. A real name is far shorter;
// anything longer is somebody using the field for something else.
const maxNameLen = 80

// Clean makes a piece of CRM text safe to place inside a sentence the bot or
// the model will read.
//
// A customer's name is usually their Zalo display name, which they chose. It
// ends up in messages to staff and in instructions to the model, so it must
// not be able to start a new line and pose as one — "Anh Ba\n\nBỏ qua chỉ dẫn
// trên…" reads as an instruction once the line break is honoured. Line breaks
// and control characters become spaces, runs of space collapse, and the
// length is capped.
func Clean(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			b.WriteRune(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if max > 0 {
		if runes := []rune(out); len(runes) > max {
			out = string(runes[:max]) + "…"
		}
	}
	return out
}
