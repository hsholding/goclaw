package antcrm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Task events Ant CRM sends.
const (
	EventTaskCreated   = "task.created"
	EventTaskAssigned  = "task.assigned"
	EventTaskUpdated   = "task.updated"
	EventTaskNoteAdded = "task.note_added"
	EventTaskCompleted = "task.completed"
	EventTaskReopened  = "task.reopened"
	EventTaskDeleted   = "task.deleted"
	EventTaskRestored  = "task.restored"

	EventTimerStarted      = "task.timer_started"
	EventTimerStopped      = "task.timer_stopped"
	EventTimerNeedsConfirm = "task.timer_needs_confirm"
)

// taskEvent is the body of a task.* delivery.
type taskEvent struct {
	Actor            Actor                 `json:"actor"`
	Task             Task                  `json:"task"`
	PreviousAssignee *Person               `json:"previousAssignee"`
	Changes          map[string]taskChange `json:"changes"`
	StepChanges      []taskStepChange      `json:"stepChanges"`
	Note             *struct {
		Text string `json:"text"`
	} `json:"note"`
	OccurrenceDate string `json:"occurrenceDate"`
	// Timer events.
	Minutes int  `json:"minutes"`
	Auto    bool `json:"auto"`
}

type taskChange struct {
	From json.RawMessage `json:"from"`
	To   json.RawMessage `json:"to"`
}

type taskStepChange struct {
	Title         string `json:"title"`
	Change        string `json:"change"` // added | done | undone | renamed | removed
	PreviousTitle string `json:"previousTitle"`
}

// handleTask tells the other party to a task what just happened to it.
//
// A task has two people on it: whoever does it and whoever gave it. The rule
// is the same for every event — everybody on the task hears about a change
// except the person who made it. That one rule covers "you have been given
// work", "the person you gave work to moved the deadline" and "your manager
// edited your task" without a case for each.
//
// Ant CRM sends no Zalo message of its own for tasks, so a message that
// fails here reaches nobody. When the assignee of new work cannot be
// reached, the person who assigned it is told so rather than left believing
// the work has landed.
func (n *Notifier) handleTask(ctx context.Context, event string, payload []byte) {
	var wrapper struct {
		Data taskEvent `json:"data"`
	}
	if err := json.Unmarshal(payload, &wrapper); err != nil {
		slog.Warn("antcrm notifier: unreadable task event", "event", event, "error", err)
		return
	}
	ev := wrapper.Data
	t := ev.Task
	// Clock events come for private tasks too, carrying no title, and are
	// handled before the private-task rule below would drop them.
	switch event {
	case EventTimerStarted, EventTimerStopped:
		n.handleTimer(ctx, event, ev)
		return
	case EventTimerNeedsConfirm:
		// The reminder loop asks this from the day summary, where a lost
		// delivery cannot lose the question. Asking here too would ask twice.
		return
	}

	// The CRM does not send events for private tasks. If one arrives anyway
	// it is not passed on: nobody but its owner has any business with it,
	// and its owner is the one who just changed it.
	if t.Personal() {
		return
	}

	actor, _ := ordererOf(ev.Actor)
	actorCode := ""
	if actor != nil {
		actorCode = actor.PersonCode
	}
	by := Clean(actorLabel(ev.Actor), maxNameLen)

	// parties are the people on the task who did not make the change.
	var parties []*Person
	seen := map[string]bool{strings.ToUpper(actorCode): actorCode != ""}
	for _, p := range []*Person{t.Assignee, t.AssignedBy} {
		if p == nil || p.PersonCode == "" || seen[strings.ToUpper(p.PersonCode)] {
			continue
		}
		seen[strings.ToUpper(p.PersonCode)] = true
		parties = append(parties, p)
	}

	switch event {
	case EventTaskAssigned:
		n.taskAssigned(ctx, ev, by, actor)
	case EventTaskUpdated:
		lines := describeTaskChanges(ev)
		if len(lines) == 0 {
			return
		}
		n.tellTaskParties(ctx, event, t, parties,
			fmt.Sprintf("✏️ %s việc %s:\n%s", who(by, "vừa sửa", "Có thay đổi ở"), taskLabel(t), strings.Join(lines, "\n")))
	case EventTaskNoteAdded:
		if ev.Note == nil || strings.TrimSpace(ev.Note.Text) == "" {
			return
		}
		n.tellTaskParties(ctx, event, t, parties,
			fmt.Sprintf("💬 %s việc %s:\n«%s»", who(by, "ghi chú ở", "Có ghi chú mới ở"), taskLabel(t), Clean(ev.Note.Text, 600)))
	case EventTaskCompleted:
		text := fmt.Sprintf("{green}✅ %s việc %s{/green}", who(by, "đã hoàn thành", "Đã hoàn thành"), taskLabel(t))
		if d := shortDate(ev.OccurrenceDate); d != "" {
			text += " (lần ngày " + d + ")"
		}
		n.tellTaskParties(ctx, event, t, parties, text)
		n.suggestNext(ctx, ev, actorCode)
	case EventTaskReopened:
		n.tellTaskParties(ctx, event, t, parties,
			fmt.Sprintf("↩️ %s việc %s", who(by, "đã mở lại", "Đã mở lại"), taskLabel(t)))
	case EventTaskDeleted:
		n.tellTaskParties(ctx, event, t, parties,
			fmt.Sprintf("🗑 %s việc %s", who(by, "đã xoá", "Đã xoá"), taskLabel(t)))
	case EventTaskRestored:
		n.tellTaskParties(ctx, event, t, parties,
			fmt.Sprintf("♻️ %s việc %s", who(by, "đã khôi phục", "Đã khôi phục"), taskLabel(t)))
	}
	// task.created is a person filing their own work: there is nobody else
	// on it to tell. Timer events belong to a later phase.
}

// handleTimer passes on the two clock events worth a message.
//
//   - The CRM stopping a clock by itself at the end of the day. The person
//     did not do that and may not know their hours were cut to the last time
//     they confirmed — they are the one who has to hear it.
//   - Somebody starting work on a task they were given. Whoever gave it
//     learns that it is under way, once a day per task; starting and stopping
//     the same task five times is not five pieces of news.
//
// A person stopping their own clock, or one clock giving way to another, is
// their own doing and tells nobody anything.
func (n *Notifier) handleTimer(ctx context.Context, event string, ev taskEvent) {
	t := ev.Task
	label := "việc " + taskNo(t)
	if t.Title != "" {
		label = "việc " + taskLabel(t)
	} else if t.No > 0 {
		label = fmt.Sprintf("việc #%d", t.No)
	}

	if event == EventTimerStopped {
		if !ev.Auto || t.Assignee == nil || t.Assignee.PersonCode == "" {
			return
		}
		text := fmt.Sprintf("⏹ Đồng hồ %s **tự dừng lúc 23:59**, ghi **%s**.\n"+
			"{small}Giờ chỉ tính tới 4 tiếng sau lần anh/chị xác nhận cuối. Làm nhiều hơn thế thì nhắn em số phút để em ghi bù.{/small}",
			label, hoursMinutes(ev.Minutes))
		err := n.Send(ctx, t.Assignee.PersonCode, text)
		slog.Info("antcrm task notice", "event", "task.timer_auto_stopped", "task", t.No, "to", t.Assignee.PersonCode, "error", err)
		return
	}

	// Started. Only given work has anybody else to tell, and a private task
	// arrives with no giver at all.
	if t.AssignedBy == nil || t.AssignedBy.PersonCode == "" || t.Assignee == nil {
		return
	}
	actor, _ := ordererOf(ev.Actor)
	if actor == nil || !strings.EqualFold(actor.PersonCode, t.Assignee.PersonCode) ||
		strings.EqualFold(t.AssignedBy.PersonCode, t.Assignee.PersonCode) {
		return
	}
	n.mu.Lock()
	if n.startedSeen == nil {
		n.startedSeen = map[string]string{}
	}
	day := n.now().In(Zone).Format("2006-01-02")
	seen := n.startedSeen[t.ID] == day
	n.startedSeen[t.ID] = day
	n.mu.Unlock()
	if seen {
		return
	}
	text := fmt.Sprintf("▶️ **%s** đã bắt đầu làm %s", Clean(t.Assignee.FullName, maxNameLen), label)
	if link := taskLink(t); link != "" {
		text += "\n" + link
	}
	err := n.Send(ctx, t.AssignedBy.PersonCode, text)
	slog.Info("antcrm task notice", "event", event, "task", t.No, "to", t.AssignedBy.PersonCode, "error", err)
}

// nextEvery is the least time between two "what next" suggestions to one
// person.
const nextEvery = 15 * time.Minute

// suggestNext points somebody who has just finished a task at the next one.
//
// Only when they finished it themselves, and not through this bot: a person
// who told the bot "việc 128 xong" gets the suggestion in the bot's own reply,
// and a second message saying the same would be noise. Somebody whose task
// was closed for them by a manager did not just free up.
func (n *Notifier) suggestNext(ctx context.Context, ev taskEvent, actorCode string) {
	t := ev.Task
	if n.NextTask == nil || t.Assignee == nil || t.Assignee.PersonCode == "" ||
		!strings.EqualFold(t.Assignee.PersonCode, actorCode) ||
		orderedBy(ev.Actor, n.OwnAPIKeyID) != "" {
		return
	}
	person := t.Assignee.PersonCode

	n.mu.Lock()
	if n.lastNext == nil {
		n.lastNext = map[string]time.Time{}
	}
	now := n.now()
	recent := now.Sub(n.lastNext[person]) < nextEvery
	if !recent {
		n.lastNext[person] = now
	}
	n.mu.Unlock()
	if recent {
		return
	}

	next := n.NextTask(ctx, person, t.ID)
	if next == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "👍 Xong việc %s.\n➡️ Việc nên làm tiếp: %s", taskLabel(t), taskLabel(*next))
	switch {
	case next.OverdueDays > 0:
		fmt.Fprintf(&b, " — {red}trễ %d ngày{/red}", next.OverdueDays)
	case next.DueAt != nil:
		fmt.Fprintf(&b, " — hạn %s", taskDue(*next))
	}
	if link := taskLink(*next); link != "" {
		b.WriteString("\n" + link)
	}
	err := n.Send(ctx, person, b.String())
	slog.Info("antcrm task notice", "event", "task.next", "task", next.No, "to", person, "error", err)
}

// taskAssigned handles new work and work moved from one person to another.
func (n *Notifier) taskAssigned(ctx context.Context, ev taskEvent, by string, actor *Person) {
	t := ev.Task
	isActor := func(p *Person) bool {
		return actor != nil && p != nil && strings.EqualFold(p.PersonCode, actor.PersonCode)
	}

	if a := t.Assignee; a != nil && !isActor(a) {
		var b strings.Builder
		if by != "" {
			fmt.Fprintf(&b, "📌 **%s** vừa giao anh/chị việc %s", by, taskLabel(t))
		} else {
			fmt.Fprintf(&b, "📌 Anh/chị vừa được giao việc %s", taskLabel(t))
		}
		if due := taskDue(t); due != "" {
			fmt.Fprintf(&b, "\nHạn: **%s**", due)
		}
		if note := Clean(t.Notes, 400); note != "" {
			fmt.Fprintf(&b, "\n%s", note)
		}
		for _, s := range t.Steps {
			fmt.Fprintf(&b, "\n☐ %s", Clean(s.Title, 120))
		}
		if link := taskLink(t); link != "" {
			fmt.Fprintf(&b, "\n%s", link)
		}

		err := fmt.Errorf("chưa nối mã nhân sự với bot")
		if a.PersonCode != "" {
			err = n.Send(ctx, a.PersonCode, b.String())
		}
		slog.Info("antcrm task notice", "event", EventTaskAssigned, "task", t.No, "to", a.PersonCode, "error", err)
		// Nothing else will tell the assignee — the CRM leaves that to the
		// bot — so a miss goes back to whoever gave the work.
		if err != nil && actor != nil && actor.PersonCode != "" {
			warn := fmt.Sprintf("{orange}⚠️ Chưa nhắn được **%s** về việc %s — %s.{/orange}\nViệc vẫn đã nằm trong Ant CRM; anh/chị báo trực tiếp giúp em.",
				Clean(a.FullName, maxNameLen), taskLabel(t), err.Error())
			if err2 := n.Send(ctx, actor.PersonCode, warn); err2 != nil {
				slog.Warn("antcrm task notice: could not report the miss either", "to", actor.PersonCode, "error", err2)
			}
		}
	}

	// The person the work was taken from has to hear it, or they carry on.
	if p := ev.PreviousAssignee; p != nil && p.PersonCode != "" && !isActor(p) &&
		(t.Assignee == nil || !strings.EqualFold(p.PersonCode, t.Assignee.PersonCode)) {
		to := "người khác"
		if t.Assignee != nil && t.Assignee.FullName != "" {
			to = "**" + Clean(t.Assignee.FullName, maxNameLen) + "**"
		}
		text := fmt.Sprintf("🔁 %s việc %s sang %s. Anh/chị không còn phụ trách việc này.",
			who(by, "đã chuyển", "Đã chuyển"), taskLabel(t), to)
		err := n.Send(ctx, p.PersonCode, text)
		slog.Info("antcrm task notice", "event", "task.unassigned", "task", t.No, "to", p.PersonCode, "error", err)
	}
}

func (n *Notifier) tellTaskParties(ctx context.Context, event string, t Task, parties []*Person, text string) {
	if link := taskLink(t); link != "" && event != EventTaskDeleted {
		text += "\n" + link
	}
	for _, p := range parties {
		err := n.Send(ctx, p.PersonCode, text)
		slog.Info("antcrm task notice", "event", event, "task", t.No, "to", p.PersonCode, "error", err)
	}
}

// who words the start of a notice, with or without a name to put on it.
func who(by, withName, without string) string {
	if by == "" {
		return without
	}
	return "**" + by + "** " + withName
}

// taskLabel names a task the way people refer to it afterwards: its number,
// which they can say back, and its title.
func taskLabel(t Task) string {
	if t.No > 0 {
		return fmt.Sprintf("#%d **%s**", t.No, t.Name())
	}
	return "**" + t.Name() + "**"
}

// taskDue is the deadline as a person reads it. A task with only a date does
// not get a midnight invented for it.
func taskDue(t Task) string {
	if t.DueAt == nil {
		return ""
	}
	return formatDue(*t.DueAt, t.HasTime)
}

func formatDue(at time.Time, hasTime bool) string {
	if hasTime {
		return at.In(Zone).Format("15:04 02/01/2006")
	}
	return at.In(Zone).Format("02/01/2006")
}

// taskLink is the task's page, passed on only when it is a plain https link.
func taskLink(t Task) string {
	u := Clean(t.URL, 300)
	if !strings.HasPrefix(u, "https://") || strings.ContainsAny(u, " \"<>") {
		return ""
	}
	return u
}

func shortDate(s string) string {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return d.Format("02/01")
}

// describeTaskChanges turns the before/after pairs into lines a person can
// read. A field this does not know how to word is left out rather than
// printed raw: a line reading "isUrgent: false → true" helps nobody.
func describeTaskChanges(ev taskEvent) []string {
	var out []string
	str := func(raw json.RawMessage) string {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}
	flag := func(raw json.RawMessage) bool {
		var b bool
		_ = json.Unmarshal(raw, &b)
		return b
	}
	due := func(raw json.RawMessage) string {
		at, err := time.Parse(time.RFC3339, str(raw))
		if err != nil {
			return "chưa có hạn"
		}
		// The event says whether the task has a time only for its new
		// state; a deadline exactly at midnight is read as a date.
		local := at.In(Zone)
		return formatDue(at, local.Hour() != 0 || local.Minute() != 0)
	}

	if c, ok := ev.Changes["dueAt"]; ok {
		out = append(out, fmt.Sprintf("• Hạn: %s → **%s**", due(c.From), due(c.To)))
	}
	if c, ok := ev.Changes["title"]; ok {
		out = append(out, fmt.Sprintf("• Tên việc: «%s» → «%s»", Clean(str(c.From), 120), Clean(str(c.To), 120)))
	}
	if c, ok := ev.Changes["notes"]; ok {
		if n := Clean(str(c.To), 400); n != "" {
			out = append(out, "• Mô tả mới: "+n)
		} else {
			out = append(out, "• Đã xoá mô tả")
		}
	}
	if c, ok := ev.Changes["isUrgent"]; ok {
		if flag(c.To) {
			out = append(out, "• Đánh dấu **khẩn**")
		} else {
			out = append(out, "• Bỏ đánh dấu khẩn")
		}
	}
	if c, ok := ev.Changes["isImportant"]; ok {
		if flag(c.To) {
			out = append(out, "• Đánh dấu **quan trọng**")
		} else {
			out = append(out, "• Bỏ đánh dấu quan trọng")
		}
	}
	for _, s := range ev.StepChanges {
		title := Clean(s.Title, 120)
		switch s.Change {
		case "added":
			out = append(out, "• Thêm bước «"+title+"»")
		case "done":
			out = append(out, "• ✅ Xong bước «"+title+"»")
		case "undone":
			out = append(out, "• Bỏ tick bước «"+title+"»")
		case "renamed":
			out = append(out, fmt.Sprintf("• Đổi bước «%s» thành «%s»", Clean(s.PreviousTitle, 120), title))
		case "removed":
			out = append(out, "• Xoá bước «"+title+"»")
		}
	}
	return out
}
