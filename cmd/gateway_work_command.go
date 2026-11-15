package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// workCommandRows bounds a /viec reply. Past this the answer stops being
// something you can read on a phone.
const workCommandRows = 15

// commandAgentContext puts the agent that answers this chat into the context.
//
// A chat command's context otherwise carries only the tenant, while the task
// container is resolved per agent — so without this, /viec could never find
// the list and reported the feature as switched off instead.
func commandAgentContext(ctx context.Context, deps *ConsumerDeps, agentID string) context.Context {
	if ag := lookupAgentData(ctx, deps, agentID); ag != nil && ag.ID != uuid.Nil {
		return store.WithAgentID(ctx, ag.ID)
	}
	return ctx
}

// runWorkCommand answers /viec — the shared list of work people here give
// each other.
//
// It reads the database directly rather than asking the model, for two
// reasons: the answer is a fact, not a judgement, so spending a model turn on
// it adds latency and a chance of invention; and who may see whose work is a
// rule that belongs in code, enforced the same way every time.
//
//	/viec      what has been given to the person asking
//	/viecgiao  what they handed out
//	/viectre   what is past its deadline, either way round
//
// The word after /viec ("giao", "tre") is still honoured, because people who
// learned that form should not find it broken.
func runWorkCommand(ctx context.Context, locale string, caller *store.VerifiedPerson, command, args string, inGroup bool) string {
	if crm := currentAntCRMTaskClient(); crm != nil {
		return runCRMWorkCommand(ctx, locale, crm, caller, command, args, inGroup)
	}
	access := currentStaffTaskAccess()
	if access == nil {
		return i18n.T(locale, i18n.MsgCmdWorkOff)
	}
	// Identity comes from the contact merge the system performed, never from
	// anything typed in the message.
	if caller == nil || caller.UserID == "" {
		return i18n.T(locale, i18n.MsgCmdWorkNoPerson)
	}

	teamID, err := access.ResolveTeam(ctx)
	if err != nil {
		// Not the same thing as the feature being off, and saying so would
		// send the owner looking at configuration that is already correct.
		slog.Warn("cmd.work: cannot resolve the task container", "error", err)
		return i18n.T(locale, i18n.MsgCmdWorkError)
	}

	var people []tools.DirectoryPerson
	if rows, err := access.ListPeople(ctx, store.TenantIDFromContext(ctx)); err == nil {
		people = tools.DirectoryPeople(rows)
	}
	me := tools.DirectoryPerson{Code: caller.UserID, Name: caller.DisplayName, Level: caller.Level}
	if p, ok := tools.FindPersonByCode(people, caller.UserID); ok {
		me = p
	}

	view := workViewOf(command, args)
	q := store.TeamTaskPersonQuery{
		TeamID: teamID,
		Status: store.TeamTaskFilterActive,
		Limit:  workCommandRows,
	}
	var title, empty string

	switch view {
	case workViewGiven:
		q.Requester = me.Code
		title = i18n.T(locale, i18n.MsgCmdWorkGivenTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneGiven)
	case workViewOverdue:
		// Either side of a late task is the person's business.
		q.Involving = me.Code
		q.Overdue = true
		title = i18n.T(locale, i18n.MsgCmdWorkOverdueTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneOverdue)
	default:
		q.Assignee = me.Code
		title = i18n.T(locale, i18n.MsgCmdWorkMineTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneMine)
	}

	tasks, err := access.Teams.ListPersonTasks(ctx, q)
	if err != nil {
		slog.Warn("cmd.work: cannot read the task list", "error", err)
		return i18n.T(locale, i18n.MsgCmdWorkError)
	}

	var b strings.Builder
	if len(tasks) == 0 {
		b.WriteString(empty)
	} else {
		fmt.Fprintf(&b, "**%s**", title)
		// Whose name to show: the other party to the task. On "what I gave
		// out" that is the person doing it; everywhere else it is whoever
		// asked for it.
		showAssignee := view != workViewMine
		for i, task := range tasks {
			b.WriteString("\n")
			b.WriteString(workCommandLine(locale, people, task, i+1, showAssignee))
		}
	}
	if hint := workCommandHint(locale, view); hint != "" {
		b.WriteString("\n\n")
		b.WriteString(hint)
	}
	return b.String()
}

// workView is which of the three lists /viec was asked for.
type workView int

const (
	workViewMine workView = iota
	workViewGiven
	workViewOverdue
)

// workViewOf picks the list from the command that was typed, falling back to
// the word after /viec for people who learned that older form. Anything
// unrecognised means the person's own list, which is the sensible default.
func workViewOf(command, args string) workView {
	switch command {
	case chatcmd.CmdWorkGiven:
		return workViewGiven
	case chatcmd.CmdWorkOverdue:
		return workViewOverdue
	}
	switch strings.ToLower(strings.TrimSpace(args)) {
	case "giao", "given", "da-giao", "dagiao":
		return workViewGiven
	case "tre", "trehan", "tre-han", "late", "overdue":
		return workViewOverdue
	default:
		return workViewMine
	}
}

// workCommandHint is the footer: the other two lists, never the one just
// shown. Telling somebody to run the command they just ran is noise.
//
// It is rendered small so it reads as a footnote under the answer rather than
// as part of it.
func workCommandHint(locale string, current workView) string {
	type option struct {
		view workView
		key  string
	}
	all := []option{
		{workViewMine, i18n.MsgCmdWorkHintMine},
		{workViewGiven, i18n.MsgCmdWorkHintGiven},
		{workViewOverdue, i18n.MsgCmdWorkHintOverdue},
	}
	var parts []string
	for _, o := range all {
		if o.view == current {
			continue
		}
		parts = append(parts, i18n.T(locale, o.key))
	}
	if len(parts) == 0 {
		return ""
	}
	return "{small}" + strings.Join(parts, " · ") + "{/small}"
}

// progressCells is the width of the progress bar. Ten reads as tenths without
// counting, and still fits a phone line beside a name.
const progressCells = 10

// progressBar draws how far along a task is. It rounds to the nearest cell but
// never shows a full bar for unfinished work, nor an empty one for work that
// has started: a bar that disagrees with the number beside it is worse than no
// bar at all.
func progressBar(percent int) string {
	switch {
	case percent <= 0:
		return ""
	case percent > 100:
		percent = 100
	}
	filled := (percent*progressCells + progressCells/2) / 100
	if filled == 0 {
		filled = 1
	}
	if filled == progressCells && percent < 100 {
		filled = progressCells - 1
	}
	return strings.Repeat("▬", filled) + strings.Repeat("▭", progressCells-filled)
}

// workStatusLabel names a status worth interrupting for, with the colour that
// matches it. Work simply in progress says nothing here — the bar beside it
// already does.
func workStatusLabel(locale, status string) string {
	switch status {
	case store.TeamTaskStatusBlocked, store.TeamTaskStatusFailed:
		return "{red}" + i18n.T(locale, i18n.MsgCmdWorkStatusBlocked) + "{/red}"
	case store.TeamTaskStatusInReview:
		return "{orange}" + i18n.T(locale, i18n.MsgCmdWorkStatusReview) + "{/orange}"
	default:
		return ""
	}
}

// workCommandLine renders one task over up to three lines: the subject, who it
// involves and how far along it is, then the deadline.
//
// The subject is bold so the eye lands on the work itself; the detail lines are
// small so they stay subordinate. A deadline already passed is red — the one
// thing in this list that should interrupt somebody reading quickly.
func workCommandLine(locale string, people []tools.DirectoryPerson, task store.TeamTaskData, n int, showAssignee bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d. **%s**", n, task.Subject)

	var bits []string
	if showAssignee {
		if who := tools.PersonLabel(people, task.AssigneeUserID); who != "" {
			bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkFor, who))
		}
	} else if who := tools.PersonLabel(people, task.UserID); who != "" {
		bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkFrom, who))
	}
	if label := workStatusLabel(locale, task.Status); label != "" {
		bits = append(bits, label)
	}
	switch bar := progressBar(task.ProgressPercent); {
	case bar != "":
		bits = append(bits, fmt.Sprintf("%s %d%%", bar, task.ProgressPercent))
	case task.Status == store.TeamTaskStatusInProgress:
		bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkStatusDoing))
	case task.Status == store.TeamTaskStatusPending:
		// An empty bar is noise; say it plainly instead.
		bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkStatusPending))
	}
	if len(bits) > 0 {
		fmt.Fprintf(&b, "\n   {small}%s{/small}", strings.Join(bits, " · "))
	}

	// The deadline gets its own line so the bar above it never wraps.
	if task.DueAt != nil {
		due := i18n.T(locale, i18n.MsgCmdWorkDue, task.DueAt.Local().Format("15:04 02/01"))
		if task.DueAt.Before(time.Now()) {
			due = "{red}⚠️ " + due + " · " + i18n.T(locale, i18n.MsgCmdWorkOverdueMark) + "{/red}"
		}
		fmt.Fprintf(&b, "\n   {small}%s{/small}", due)
	}
	return b.String()
}

// runCRMWorkCommand answers /viec from Ant CRM once tasks live there. The
// three lists and their wording are unchanged; only where they come from is.
// The CRM answers as the person asking, so who may see what is its decision.
func runCRMWorkCommand(ctx context.Context, locale string, crm *antcrm.Client, caller *store.VerifiedPerson, command, args string, inGroup bool) string {
	if caller == nil || caller.UserID == "" || !caller.Internal() {
		return i18n.T(locale, i18n.MsgCmdWorkNoPerson)
	}
	me := caller.UserID
	view := workViewOf(command, args)

	var (
		tasks        []antcrm.Task
		title, empty string
		err          error
	)
	list := func(scope string, overdue bool) []antcrm.Task {
		if err != nil {
			return nil
		}
		var page *antcrm.TaskPage
		page, err = crm.ListTasks(ctx, me, antcrm.TaskQuery{Scope: scope, Status: "open", Overdue: overdue, Limit: workCommandRows})
		if err != nil {
			return nil
		}
		return page.Items
	}
	switch view {
	case workViewGiven:
		tasks = list("assigned_by_me", false)
		title = i18n.T(locale, i18n.MsgCmdWorkGivenTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneGiven)
	case workViewOverdue:
		// Either side of a late task is the person's business.
		tasks = list("me", true)
		for _, t := range list("assigned_by_me", true) {
			if !slices.ContainsFunc(tasks, func(have antcrm.Task) bool { return have.ID == t.ID }) {
				tasks = append(tasks, t)
			}
		}
		title = i18n.T(locale, i18n.MsgCmdWorkOverdueTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneOverdue)
	default:
		tasks = list("me", false)
		title = i18n.T(locale, i18n.MsgCmdWorkMineTitle)
		empty = i18n.T(locale, i18n.MsgCmdWorkNoneMine)
	}
	if err != nil {
		if antcrm.IsCode(err, antcrm.CodeActorNotLinked) {
			return i18n.T(locale, i18n.MsgCmdWorkNotLinked)
		}
		slog.Warn("cmd.work: cannot read tasks from Ant CRM", "person", me, "error", err)
		return i18n.T(locale, i18n.MsgCmdWorkError)
	}

	// A command typed in a group is answered in the group. Private tasks
	// stay out of it.
	if inGroup {
		tasks = slices.DeleteFunc(tasks, func(t antcrm.Task) bool { return t.Personal() })
	}

	var b strings.Builder
	if len(tasks) == 0 {
		b.WriteString(empty)
	} else {
		fmt.Fprintf(&b, "**%s**", title)
		for _, task := range tasks {
			b.WriteString("\n")
			b.WriteString(crmWorkLine(locale, task, me, view))
		}
	}
	if hint := workCommandHint(locale, view); hint != "" {
		b.WriteString("\n\n")
		b.WriteString(hint)
	}
	return b.String()
}

// crmWorkLine renders one Ant CRM task: number and title, the other party,
// then the deadline. The number leads because it is what people say back —
// "việc 128 xong rồi".
func crmWorkLine(locale string, task antcrm.Task, me string, view workView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d **%s**", task.No, task.Name())

	var bits []string
	mine := task.Assignee != nil && strings.EqualFold(task.Assignee.PersonCode, me)
	switch {
	case !mine && task.Assignee != nil:
		bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkFor, antcrm.Clean(task.Assignee.FullName, 80)))
	case mine && task.AssignedBy != nil:
		bits = append(bits, i18n.T(locale, i18n.MsgCmdWorkFrom, antcrm.Clean(task.AssignedBy.FullName, 80)))
	}
	if n := len(task.Steps); n > 0 {
		done := 0
		for _, s := range task.Steps {
			if s.Done {
				done++
			}
		}
		bits = append(bits, fmt.Sprintf("%d/%d", done, n))
	}
	if len(bits) > 0 {
		fmt.Fprintf(&b, "\n   {small}%s{/small}", strings.Join(bits, " · "))
	}
	if task.DueAt != nil {
		layout := "02/01"
		if task.HasTime {
			layout = "15:04 02/01"
		}
		due := i18n.T(locale, i18n.MsgCmdWorkDue, task.DueAt.In(antcrm.Zone).Format(layout))
		if task.Overdue {
			due = "{red}⚠️ " + due + " · " + i18n.T(locale, i18n.MsgCmdWorkOverdueMark) + "{/red}"
		}
		fmt.Fprintf(&b, "\n   {small}%s{/small}", due)
	}
	return b.String()
}
