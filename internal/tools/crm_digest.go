package tools

import (
	"fmt"
	"sort"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// crmDigestFrom is the number of customers above which a listing stops being
// readable as a list. Five lines with a link each still fit a phone screen;
// fourteen is a wall of UUIDs that nobody scrolls to the end of.
const crmDigestFrom = 5

// crmSoonDays is how far ahead an appointment counts as "about to happen"
// and jumps the queue ahead of everything merely neglected.
const crmSoonDays = 3

// buildDigest turns a long listing into the shape of an answer: how many
// there are, how they split across the sales stages, and the handful that
// want doing something about today.
//
// The ordering is the point. A list sorted by whatever the database returned
// asks the reader to do the triage; this does the triage for them. An
// appointment in the next few days outranks everything, because it has a
// time attached and the others do not. After that the longest-neglected
// comes first, since that is the one quietly going cold.
func buildDigest(items []antcrm.CRMCustomer, total int, now time.Time) map[string]any {
	byStage := map[string]int{}
	var order []string
	for _, c := range items {
		name := "Chưa phân giai đoạn"
		if c.CRMStatus != nil && c.CRMStatus.Name != "" {
			name = c.CRMStatus.Name
		}
		if byStage[name] == 0 {
			order = append(order, name)
		}
		byStage[name]++
	}
	stages := make([]map[string]any, 0, len(order))
	for _, name := range order {
		stages = append(stages, map[string]any{"stage": name, "count": byStage[name]})
	}

	ranked := make([]antcrm.CRMCustomer, len(items))
	copy(ranked, items)
	sort.SliceStable(ranked, func(i, j int) bool {
		return urgency(ranked[i], now) < urgency(ranked[j], now)
	})

	top := make([]map[string]any, 0, 5)
	for _, c := range ranked {
		if len(top) == 5 {
			break
		}
		why := whyNow(c, now)
		if why == "" {
			continue
		}
		e := map[string]any{"name": c.Name(), "why": why}
		if c.CRMStatus != nil {
			e["stage"] = c.CRMStatus.Name
		}
		top = append(top, e)
	}

	d := map[string]any{"total": total, "by_stage": stages}
	if len(top) > 0 {
		d["needs_attention"] = top
	}
	if total > len(items) {
		d["counted_over"] = len(items)
		d["note"] = fmt.Sprintf(
			"Phần chia theo giai đoạn chỉ tính trên %d khách đầu, không phải cả %d.",
			len(items), total)
	}
	return d
}

// urgency is a sort key: smaller comes first.
func urgency(c antcrm.CRMCustomer, now time.Time) int {
	if c.NextAppointment != nil {
		d := int(c.NextAppointment.Sub(now).Hours() / 24)
		if d >= 0 && d <= crmSoonDays {
			// Soonest appointment first, all of them ahead of everyone else.
			return d - 1000
		}
	}
	// Never contacted outranks contacted-a-long-time-ago: there is no
	// relationship there at all yet.
	if c.LastOutboundAt == nil {
		return -500
	}
	return -int(now.Sub(*c.LastOutboundAt).Hours() / 24)
}

// whyNow is the one phrase that says why this customer is near the top.
func whyNow(c antcrm.CRMCustomer, now time.Time) string {
	if c.NextAppointment != nil {
		d := int(c.NextAppointment.Sub(now).Hours() / 24)
		if d >= 0 && d <= crmSoonDays {
			return "hẹn " + c.NextAppointment.In(antcrm.Zone).Format("15:04 02/01")
		}
	}
	if c.LastOutboundAt == nil {
		return "chưa liên hệ lần nào"
	}
	days := int(now.Sub(*c.LastOutboundAt).Hours() / 24)
	switch {
	case days >= 1:
		return fmt.Sprintf("%d ngày chưa liên hệ", days)
	default:
		// Contacted today. Nothing is owed, so it does not belong on a list
		// of things to do.
		return ""
	}
}
