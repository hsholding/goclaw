package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// StaffTasksToolName is the tool the agent calls to record and answer
// questions about work people in the company give each other.
const StaffTasksToolName = "staff_tasks"

// staffTaskListLimit bounds a single listing. A chat reply longer than this
// stops being an answer and becomes a dump.
const staffTaskListLimit = 25

// StaffTasksDeps are the collaborators wired in at gateway start-up.
type StaffTasksDeps struct {
	// Teams stores the tasks. Person tasks share the team task table with
	// agent work and are told apart by naming a person as the assignee.
	Teams store.TeamStore
	// ListPeople returns the tenant directory (tenant_users).
	ListPeople func(ctx context.Context, tenantID uuid.UUID) ([]store.TenantUserData, error)
	// ResolveTeam returns the container team person tasks are filed under for
	// the tenant in context, creating it on first use. Tasks carry a team
	// because the table requires one; people are not members of it.
	ResolveTeam func(ctx context.Context) (uuid.UUID, error)
	// Notify delivers "you have been given a task" to a person. It is nil
	// while the gateway is configured not to message people unprompted.
	Notify func(ctx context.Context, personCode, text string) error
}

// StaffTasksTool answers "what did I give whom, and how far along is it" and
// "what is on my plate" — the two questions the task table could not answer
// before, because it only ever recorded which agent owned a task.
//
// Every guard is enforced here rather than left to the model:
//
//   - The caller is the person the SYSTEM resolved from the platform sender
//     ID (a contact merge), never a name typed in a message. A run with no
//     verified sender — cron, heartbeat, a sub-agent — cannot read or write
//     anyone's tasks.
//   - Who may see whose work is decided by taskVisibilityFence, which every
//     read passes through. Someone without an overseer level is fenced to the
//     tasks they are a party to, in SQL, not by asking the model to be
//     discreet.
//   - An assignee is resolved to exactly one directory person or the call
//     fails. A name that could mean two people is never guessed at.
type StaffTasksTool struct {
	deps StaffTasksDeps
}

func NewStaffTasksTool(deps StaffTasksDeps) *StaffTasksTool {
	return &StaffTasksTool{deps: deps}
}

func (t *StaffTasksTool) Name() string { return StaffTasksToolName }

func (t *StaffTasksTool) Description() string {
	return "Work that people in this company give each other: who asked, who it is for, " +
		"when it is due and how far along it is. Use it to answer questions like " +
		"\"what did I give <person>, how is it going\", \"how much is on my plate\", " +
		"\"what is overdue\" — and to record a task when someone assigns one in chat. " +
		"This is for colleagues, not for agents."
}

func (t *StaffTasksTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"list", "create", "get", "progress", "complete", "cancel", "reassign"},
				"description": "list: read tasks. create: record a new one. get: one task in full. " +
					"progress: record how far along it is. complete: close it with a result. " +
					"cancel: drop it with a reason. reassign: hand it to someone else.",
			},
			"scope": map[string]any{
				"type": "string",
				"enum": []string{"mine", "given", "all"},
				"description": "For list. mine: tasks given TO the person asking (default). " +
					"given: tasks the person asking handed out. all: everyone's — only for " +
					"someone allowed to oversee; it is refused otherwise.",
			},
			"person": map[string]any{
				"type": "string",
				"description": "A colleague, by person code (HS0009) or name. For list it narrows " +
					"to that person's tasks — combine with scope=given to ask \"what did I give them\". " +
					"For create and reassign it is who the task is FOR, and is required.",
			},
			"status": map[string]any{
				"type":        "string",
				"enum":        []string{"active", "completed", "all"},
				"description": "For list. Default active — what is still open.",
			},
			"overdue": map[string]any{
				"type":        "boolean",
				"description": "For list. True returns only tasks past their deadline and still open.",
			},
			"task": map[string]any{
				"type":        "string",
				"description": "Which task, by id or by the identifier shown in a listing (T-001-ab12). Required for get, progress, complete, cancel, reassign.",
			},
			"subject": map[string]any{
				"type":        "string",
				"description": "For create: one line saying what is to be done.",
			},
			"description": map[string]any{
				"type":        "string",
				"description": "For create: the detail the person needs in order to do it.",
			},
			"due": map[string]any{
				"type":        "string",
				"description": "Deadline as YYYY-MM-DD or YYYY-MM-DD HH:MM, in local time. Optional on create; pass it on progress to move a deadline.",
			},
			"priority": map[string]any{
				"type":        "number",
				"description": "For create: higher is more important. Default 0.",
			},
			"percent": map[string]any{
				"type":        "integer",
				"description": "For progress: 0-100.",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "For progress: a note on what was done. For cancel: the reason. For complete: optional extra detail.",
			},
			"result": map[string]any{
				"type":        "string",
				"description": "For complete: what was actually delivered.",
			},
		},
		"required": []string{"action"},
	}
}

// staffCall is one resolved invocation: who is asking, the directory they are
// asking about, and the team the tasks live in.
type staffCall struct {
	me     DirectoryPerson
	people []DirectoryPerson
	teamID uuid.UUID
	args   map[string]any
}

// prepare resolves who is asking and refuses runs with no verified person.
func (t *StaffTasksTool) prepare(ctx context.Context, args map[string]any) (*staffCall, error) {
	if t.deps.Teams == nil || t.deps.ListPeople == nil || t.deps.ResolveTeam == nil {
		return nil, fmt.Errorf("%s: not available on this gateway", StaffTasksToolName)
	}
	verified := store.VerifiedPersonFromContext(ctx)
	if verified == nil || verified.UserID == "" {
		return nil, fmt.Errorf(
			"this run has no verified sender, so there is nobody to answer for; " +
				"task tools only work in a conversation with a person the system recognises")
	}
	tenantID := store.TenantIDFromContext(ctx)
	rows, err := t.deps.ListPeople(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("read the directory: %w", err)
	}
	people := DirectoryPeople(rows)
	me, ok := FindPersonByCode(people, verified.UserID)
	if !ok {
		// The sender is verified but no longer in the directory.
		me = DirectoryPerson{Code: verified.UserID, Name: verified.DisplayName, Level: verified.Level}
	}
	teamID, err := t.deps.ResolveTeam(ctx)
	if err != nil {
		return nil, err
	}
	return &staffCall{me: me, people: people, teamID: teamID, args: args}, nil
}

func (t *StaffTasksTool) Execute(ctx context.Context, args map[string]any) *Result {
	action, _ := args["action"].(string)
	action = strings.TrimSpace(strings.ToLower(action))
	switch action {
	case "list", "create", "get", "progress", "complete", "cancel", "reassign":
	default:
		return ErrorResult(fmt.Sprintf(
			"unknown action %q — use list, create, get, progress, complete, cancel or reassign", action))
	}

	c, err := t.prepare(ctx, args)
	if err != nil {
		return ErrorResult(err.Error())
	}
	switch action {
	case "list":
		return t.list(ctx, c)
	case "create":
		return t.create(ctx, c)
	case "get":
		return t.get(ctx, c)
	case "progress":
		return t.progress(ctx, c)
	case "complete":
		return t.complete(ctx, c)
	case "cancel":
		return t.cancel(ctx, c)
	default:
		return t.reassign(ctx, c)
	}
}

// ---------------------------------------------------------------- list

func (t *StaffTasksTool) list(ctx context.Context, c *staffCall) *Result {
	me, people, args := c.me, c.people, c.args
	q := store.TeamTaskPersonQuery{
		TeamID:    c.teamID,
		Status:    store.TeamTaskFilterActive,
		Involving: taskVisibilityFence(me),
		Limit:     staffTaskListLimit,
	}
	if s, _ := args["status"].(string); s != "" {
		switch strings.ToLower(s) {
		case "completed":
			q.Status = store.TeamTaskFilterCompleted
		case "all":
			q.Status = store.TeamTaskFilterAll
		}
	}
	if b, ok := args["overdue"].(bool); ok {
		q.Overdue = b
	}

	scope := strings.ToLower(strings.TrimSpace(asString(args["scope"])))
	if scope == "" {
		scope = "mine"
	}
	switch scope {
	case "mine":
		q.Assignee = me.Code
	case "given":
		q.Requester = me.Code
	case "all":
		if !IsTaskOverseer(me.Level) {
			return ErrorResult(
				"you can only see tasks you gave or were given; ask the person who oversees the team for the full picture")
		}
	default:
		return ErrorResult(fmt.Sprintf("unknown scope %q — use mine, given or all", scope))
	}

	// A named person narrows the other side of the task.
	if raw := asString(args["person"]); raw != "" {
		who, err := ResolvePerson(people, raw)
		if err != nil {
			return ErrorResult(err.Error())
		}
		switch scope {
		case "given":
			q.Assignee = who.Code
		case "mine":
			// "what did <person> give me"
			q.Requester = who.Code
		default:
			q.Assignee = who.Code
		}
	}

	tasks, err := t.deps.Teams.ListPersonTasks(ctx, q)
	if err != nil {
		return ErrorResult("read the task list: " + err.Error())
	}
	total, err := t.deps.Teams.CountPersonTasks(ctx, q)
	if err != nil {
		total = len(tasks)
	}

	items := make([]map[string]any, 0, len(tasks))
	for _, task := range tasks {
		items = append(items, t.summarise(task, people))
	}
	resp := map[string]any{"tasks": items, "count": total}
	if total > len(items) {
		resp["shown"] = len(items)
		resp["note"] = "only the nearest deadlines are shown"
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// summarise renders one task with people's names rather than codes, so the
// reply reads like a colleague wrote it.
func (t *StaffTasksTool) summarise(task store.TeamTaskData, people []DirectoryPerson) map[string]any {
	m := map[string]any{
		"id":         task.ID.String(),
		"identifier": task.Identifier,
		"subject":    task.Subject,
		"status":     task.Status,
		"for":        PersonLabel(people, task.AssigneeUserID),
		"from":       PersonLabel(people, task.UserID),
	}
	if task.ProgressPercent > 0 {
		m["progress_percent"] = task.ProgressPercent
	}
	if task.ProgressStep != "" {
		m["latest_note"] = task.ProgressStep
	}
	if task.DueAt != nil {
		m["due"] = task.DueAt.Local().Format("2006-01-02 15:04")
		if task.DueAt.Before(time.Now()) && !isClosed(task.Status) {
			m["overdue"] = true
		}
	}
	if task.Priority != 0 {
		m["priority"] = task.Priority
	}
	return m
}

func isClosed(status string) bool {
	return status == store.TeamTaskStatusCompleted || status == store.TeamTaskStatusCancelled
}

// ---------------------------------------------------------------- create

func (t *StaffTasksTool) create(ctx context.Context, c *staffCall) *Result {
	me, people, args := c.me, c.people, c.args
	subject := strings.TrimSpace(asString(args["subject"]))
	if subject == "" {
		return ErrorResult("subject is required — say in one line what is to be done")
	}
	raw := asString(args["person"])
	if raw == "" {
		return ErrorResult("person is required — who is this task for?")
	}
	who, err := ResolvePerson(people, raw)
	if err != nil {
		return ErrorResult(err.Error())
	}

	var due *time.Time
	if d := asString(args["due"]); d != "" {
		parsed, err := parseDue(d)
		if err != nil {
			return ErrorResult(err.Error())
		}
		due = &parsed
	}

	priority := 0
	if p, ok := args["priority"].(float64); ok {
		priority = int(p)
	}

	task := &store.TeamTaskData{
		TeamID:         c.teamID,
		Subject:        subject,
		Description:    strings.TrimSpace(asString(args["description"])),
		Status:         store.TeamTaskStatusPending,
		Priority:       priority,
		TaskType:       "general",
		UserID:         me.Code,
		AssigneeUserID: who.Code,
		DueAt:          due,
		Channel:        OriginChannelFromCtx(ctx),
		ChatID:         OriginChatIDFromCtx(ctx),
	}
	if err := t.deps.Teams.CreateTask(ctx, task); err != nil {
		return ErrorResult("record the task: " + err.Error())
	}

	t.notifyAssignee(ctx, who, me, task)

	resp := map[string]any{
		"recorded":   true,
		"id":         task.ID.String(),
		"identifier": task.Identifier,
		"for":        who.Name,
		"from":       me.Name,
	}
	if due != nil {
		resp["due"] = due.Local().Format("2006-01-02 15:04")
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// notifyAssignee tells the person they have been given something, when the
// gateway is configured to message people unprompted. A failure to reach them
// never fails the task: the record is the point, the message is a courtesy.
func (t *StaffTasksTool) notifyAssignee(ctx context.Context, who, from DirectoryPerson, task *store.TeamTaskData) {
	if t.deps.Notify == nil || who.Code == from.Code {
		return
	}
	locale := store.LocaleFromContext(ctx)
	var b strings.Builder
	b.WriteString(i18n.T(locale, i18n.MsgTaskAssignedToYou, from.Name, task.Subject))
	if task.DueAt != nil {
		b.WriteString("\n")
		b.WriteString(i18n.T(locale, i18n.MsgTaskAssignedDue, task.DueAt.Local().Format("15:04 02/01/2006")))
	}
	if task.Description != "" {
		fmt.Fprintf(&b, "\n\n%s", task.Description)
	}
	b.WriteString("\n\n")
	b.WriteString(i18n.T(locale, i18n.MsgTaskAssignedHint))
	_ = t.deps.Notify(ctx, who.Code, b.String())
}

// ---------------------------------------------------------------- one task

// find locates a task the caller is allowed to touch, by id or identifier.
// The visibility fence is applied here too, so a task somebody else owns
// cannot be read or changed by guessing its id.
func (t *StaffTasksTool) find(ctx context.Context, c *staffCall) (*store.TeamTaskData, error) {
	me, args := c.me, c.args
	ref := strings.TrimSpace(asString(args["task"]))
	if ref == "" {
		return nil, fmt.Errorf("which task? pass its id or the identifier from a listing")
	}
	fence := taskVisibilityFence(me)

	if id, err := uuid.Parse(ref); err == nil {
		task, err := t.deps.Teams.GetTask(ctx, id)
		if err != nil || task == nil {
			return nil, fmt.Errorf("no task with id %s", ref)
		}
		if task.TeamID != c.teamID || task.AssigneeUserID == "" {
			return nil, fmt.Errorf("no task with id %s", ref)
		}
		if fence != "" && task.AssigneeUserID != fence && task.UserID != fence {
			return nil, fmt.Errorf("that task is not yours to see")
		}
		return task, nil
	}

	// An identifier like T-001-ab12, matched among what the caller may see.
	tasks, err := t.deps.Teams.ListPersonTasks(ctx, store.TeamTaskPersonQuery{
		TeamID:    c.teamID,
		Status:    store.TeamTaskFilterAll,
		Involving: fence,
		Limit:     staffTaskListLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("look the task up: %w", err)
	}
	for i := range tasks {
		if strings.EqualFold(tasks[i].Identifier, ref) {
			return &tasks[i], nil
		}
	}
	return nil, fmt.Errorf("no task %q among the ones you can see", ref)
}

func (t *StaffTasksTool) get(ctx context.Context, c *staffCall) *Result {
	task, err := t.find(ctx, c)
	if err != nil {
		return ErrorResult(err.Error())
	}
	m := t.summarise(*task, c.people)
	if task.Description != "" {
		m["description"] = task.Description
	}
	if task.Result != nil && *task.Result != "" {
		m["result"] = *task.Result
	}
	m["created"] = task.CreatedAt.Local().Format("2006-01-02 15:04")
	m["updated"] = task.UpdatedAt.Local().Format("2006-01-02 15:04")
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

// ---------------------------------------------------------------- changes

// mayChange reports whether the caller can alter this task. Either side of a
// task may move it along; an overseer may act on anyone's.
func mayChange(me DirectoryPerson, task *store.TeamTaskData) bool {
	return IsTaskOverseer(me.Level) || task.AssigneeUserID == me.Code || task.UserID == me.Code
}

func (t *StaffTasksTool) progress(ctx context.Context, c *staffCall) *Result {
	me, people, args := c.me, c.people, c.args
	task, err := t.find(ctx, c)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if !mayChange(me, task) {
		return ErrorResult("only the person doing this task, or the person who asked for it, can update it")
	}

	note := strings.TrimSpace(asString(args["text"]))
	percent := -1
	if p, ok := args["percent"].(float64); ok {
		percent = int(p)
		if percent < 0 || percent > 100 {
			return ErrorResult("percent must be between 0 and 100")
		}
	}
	if percent < 0 && note == "" && asString(args["due"]) == "" {
		return ErrorResult("say how far along it is (percent), what happened (text), or a new due date")
	}

	if percent >= 0 || note != "" {
		if err := t.deps.Teams.UpdateTaskProgress(ctx, task.ID, c.teamID, maxInt(percent, 0), note); err != nil {
			return ErrorResult("record the progress: " + err.Error())
		}
	}
	if d := asString(args["due"]); d != "" {
		parsed, err := parseDue(d)
		if err != nil {
			return ErrorResult(err.Error())
		}
		if err := t.deps.Teams.UpdateTask(ctx, task.ID, map[string]any{"due_at": parsed}); err != nil {
			return ErrorResult("move the deadline: " + err.Error())
		}
	}

	updated, err := t.deps.Teams.GetTask(ctx, task.ID)
	if err != nil || updated == nil {
		updated = task
	}
	out, _ := json.Marshal(map[string]any{"updated": true, "task": t.summarise(*updated, people)})
	return SilentResult(string(out))
}

func (t *StaffTasksTool) complete(ctx context.Context, c *staffCall) *Result {
	me, people, args := c.me, c.people, c.args
	task, err := t.find(ctx, c)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if !mayChange(me, task) {
		return ErrorResult("only the person doing this task, or the person who asked for it, can close it")
	}
	result := strings.TrimSpace(asString(args["result"]))
	if result == "" {
		result = strings.TrimSpace(asString(args["text"]))
	}
	if result == "" {
		return ErrorResult("say what was delivered, so the person who asked can see what they got")
	}
	if err := t.deps.Teams.CompleteTask(ctx, task.ID, c.teamID, result); err != nil {
		return ErrorResult("close the task: " + err.Error())
	}
	out, _ := json.Marshal(map[string]any{
		"completed":  true,
		"identifier": task.Identifier,
		"subject":    task.Subject,
		"for":        PersonLabel(people, task.AssigneeUserID),
	})
	return SilentResult(string(out))
}

func (t *StaffTasksTool) cancel(ctx context.Context, c *staffCall) *Result {
	me, args := c.me, c.args
	task, err := t.find(ctx, c)
	if err != nil {
		return ErrorResult(err.Error())
	}
	// Dropping work is the requester's call, not the doer's.
	if !IsTaskOverseer(me.Level) && task.UserID != me.Code {
		return ErrorResult("only the person who asked for this task, or someone overseeing, can drop it")
	}
	reason := strings.TrimSpace(asString(args["text"]))
	if reason == "" {
		return ErrorResult("say why it is being dropped, so it is on the record")
	}
	if err := t.deps.Teams.CancelTask(ctx, task.ID, c.teamID, reason); err != nil {
		return ErrorResult("drop the task: " + err.Error())
	}
	out, _ := json.Marshal(map[string]any{
		"cancelled":  true,
		"identifier": task.Identifier,
		"subject":    task.Subject,
	})
	return SilentResult(string(out))
}

func (t *StaffTasksTool) reassign(ctx context.Context, c *staffCall) *Result {
	me, people, args := c.me, c.people, c.args
	task, err := t.find(ctx, c)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if !IsTaskOverseer(me.Level) && task.UserID != me.Code {
		return ErrorResult("only the person who asked for this task, or someone overseeing, can hand it to someone else")
	}
	raw := asString(args["person"])
	if raw == "" {
		return ErrorResult("person is required — who should it go to now?")
	}
	who, err := ResolvePerson(people, raw)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if who.Code == task.AssigneeUserID {
		return ErrorResult(fmt.Sprintf("%s already has this task", who.Name))
	}
	if err := t.deps.Teams.UpdateTask(ctx, task.ID, map[string]any{"assignee_user_id": who.Code}); err != nil {
		return ErrorResult("hand the task over: " + err.Error())
	}
	task.AssigneeUserID = who.Code
	t.notifyAssignee(ctx, who, me, task)

	out, _ := json.Marshal(map[string]any{
		"reassigned": true,
		"identifier": task.Identifier,
		"subject":    task.Subject,
		"for":        who.Name,
	})
	return SilentResult(string(out))
}

// ---------------------------------------------------------------- helpers

// parseDue reads a deadline the way a person writes one. It is deliberately
// strict: a date it cannot read is reported rather than guessed at, because a
// silently wrong deadline is worse than none.
func parseDue(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	layouts := []string{
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006-01-02",
		time.RFC3339,
	}
	for _, layout := range layouts {
		if ts, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			// A bare date means the end of that day, not midnight at its start.
			if layout == "2006-01-02" {
				ts = ts.Add(23*time.Hour + 59*time.Minute)
			}
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf(
		"could not read %q as a date — use YYYY-MM-DD or YYYY-MM-DD HH:MM", s)
}

func asString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
