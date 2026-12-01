package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// CRMTasksToolName is the tool for work people in the company give each
// other and set themselves, kept in Ant CRM's task module.
const CRMTasksToolName = "crm_tasks"

// crmTaskListLimit bounds one listing.
const crmTaskListLimit = 20

// CRMTasksTool reads and changes tasks in Ant CRM on behalf of the person
// talking to the bot.
//
// The same two things as the customer tool are enforced in code:
//
//   - WHO is asking is the verified sender. There is no parameter for it.
//   - WHAT they may see, change, and whom they may give work to is decided by
//     Ant CRM from the department tree. Nothing here keeps a rank table of
//     its own: a rule held in two places is a rule that disagrees with
//     itself sooner or later.
//
// Two changes reach further than the rest and take two turns: deleting a
// task, and moving one to somebody else.
type CRMTasksTool struct {
	deps CRMDeps
}

func NewCRMTasksTool(deps CRMDeps) *CRMTasksTool { return &CRMTasksTool{deps: deps} }

func (t *CRMTasksTool) Name() string { return CRMTasksToolName }

func (t *CRMTasksTool) Description() string {
	return "The company task list (Ant CRM): work people give each other and work they set themselves — " +
		"who it is for, who gave it, the deadline, the checklist and whether it is done. " +
		"Use it for \"giao Huy soạn báo giá trước thứ 6\", \"anh có việc gì hôm nay\", \"việc anh giao tới đâu rồi\", " +
		"\"việc số 128 xong rồi\". NOT for contacting a customer at a set time: a callback or a meeting with a " +
		"customer is an appointment — use crm_customers action=schedule for that."
}

func (t *CRMTasksTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{
					"list", "get", "people", "team", "create", "create_many", "update", "done", "reopen", "delete",
					"add_step", "tick_step", "note", "start", "stop", "still_working", "log_time",
				},
				"description": "list: tasks, narrowed by scope/status/search. get: one task with its history. " +
					"people: who the person asking may give work to. create: file ONE task (with assignee = give it to somebody). " +
					"create_many: file several tasks from one message or voice note — pass them as items; it previews first and files them only after the person agrees. " +
					"update: change title, description, deadline, flags, or move it to another person. done / reopen: close or reopen. " +
					"delete: move to the bin. add_step: add a checklist line. tick_step: tick or untick one. " +
					"note: record progress against the task. " +
					"team: a department's work in numbers, for whoever leads it (\"phòng em hôm nay thế nào\", \"tuần này phòng kinh doanh ra sao\"). " +
					"start: start the clock on a task (\"em bắt đầu làm việc 128\"). stop: stop the clock that is running (\"dừng\", \"nghỉ đã\"). " +
					"still_working: answer the bot's \"còn làm không?\" with yes. " +
					"log_time: record minutes worked by hand (\"việc 128 em làm 45 phút\").",
			},
			"task": map[string]any{
				"type": "string",
				"description": "Which EXISTING task (not for create — a new task's wording goes in title): its number (\"128\"), " +
					"its id from a listing, or words from its title. Words matching more than one task are refused with the candidates — ask which.",
			},
			"title": map[string]any{
				"type":        "string",
				"description": "REQUIRED for create: one line saying what has to be done, e.g. \"Soạn báo giá căn 2PN\". For update: the new wording.",
			},
			"description": map[string]any{
				"type":        "string",
				"description": "For create and update: the detail — what result is wanted, anything agreed.",
			},
			"due": map[string]any{
				"type": "string",
				"description": "For create and update: the deadline in local time, YYYY-MM-DD HH:MM, or YYYY-MM-DD for a day with no time. " +
					"\"none\" on update removes it. Say out loud which day you understood.",
			},
			"assignee": map[string]any{
				"type": "string",
				"description": "For create: the colleague to give the task to, by name. Leave empty for the person's own task. " +
					"For update: move the task to this colleague. One task has one person — for three people, create three tasks.",
			},
			"urgent":    map[string]any{"type": "boolean", "description": "For create and update: flag as urgent."},
			"important": map[string]any{"type": "boolean", "description": "For create and update: flag as important."},
			"category": map[string]any{
				"type": "string",
				"enum": []string{"work", "health", "relationship", "study", "finance", "growth"},
				"description": "Leave this out: every task is \"work\" unless said otherwise. Pass another category ONLY when the " +
					"person's own message calls the task personal in so many words (\"việc cá nhân\", \"việc riêng\") — the tool checks " +
					"their message and files it as work when it does not say so. A personal task is hidden from their manager.",
			},
			"repeat": map[string]any{
				"type":        "string",
				"enum":        []string{"daily", "weekly", "monthly", "none"},
				"description": "For create and update: repeat the task.",
			},
			"duration_minutes": map[string]any{"type": "number", "description": "For create and update: how long it should take."},
			"customer": map[string]any{
				"type":        "string",
				"description": "For create: the customer id (from crm_customers) the task is about — internal work such as preparing a quote.",
			},
			"steps": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "For create: checklist lines.",
			},
			"step": map[string]any{
				"type":        "string",
				"description": "For add_step: the new line. For tick_step: the line's position (\"2\") or words from it.",
			},
			"items": map[string]any{
				"type":        "array",
				"description": "For create_many: 2 to 20 tasks. Each item takes the same fields as create.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":            map[string]any{"type": "string"},
						"description":      map[string]any{"type": "string"},
						"due":              map[string]any{"type": "string", "description": "YYYY-MM-DD HH:MM or YYYY-MM-DD"},
						"assignee":         map[string]any{"type": "string", "description": "Colleague's name; empty = the person's own task"},
						"urgent":           map[string]any{"type": "boolean"},
						"important":        map[string]any{"type": "boolean"},
						"duration_minutes": map[string]any{"type": "number"},
					},
					"required": []string{"title"},
				},
			},
			"minutes": map[string]any{
				"type":        "number",
				"description": "For log_time: minutes worked, 1 to 480. Convert \"1 tiếng rưỡi\" to 90 yourself and say the number back.",
			},
			"department": map[string]any{
				"type":        "string",
				"description": "For team: a department by name. Leave empty for the department the person asking leads.",
			},
			"from": map[string]any{
				"type":        "string",
				"description": "For team: start of a period, YYYY-MM-DD. With to, adds planned/done counts for that period (at most 31 days).",
			},
			"to": map[string]any{"type": "string", "description": "For team: end of the period, YYYY-MM-DD."},
			"reason": map[string]any{
				"type":        "string",
				"description": "For delete: why the task is being dropped, in the person's words. Required when the task is marked needs_decision.",
			},
			"undo": map[string]any{"type": "boolean", "description": "For tick_step: untick instead of tick."},
			"text": map[string]any{"type": "string", "description": "For note: the progress to record."},
			"date": map[string]any{
				"type":        "string",
				"description": "For done on a repeating task: which day's occurrence, YYYY-MM-DD. Default today.",
			},
			"scope": map[string]any{
				"type": "string",
				"enum": []string{"mine", "given", "team"},
				"description": "For list — mine: the person's own tasks (default). given: tasks they gave to others. " +
					"team: tasks of the people under them plus tasks they gave.",
			},
			"status": map[string]any{
				"type":        "string",
				"enum":        []string{"open", "done", "all"},
				"description": "For list. Default open.",
			},
			"overdue": map[string]any{"type": "boolean", "description": "For list: only tasks past their deadline."},
			"search":  map[string]any{"type": "string", "description": "For list: words in the title."},
			"confirmed": map[string]any{
				"type": "boolean",
				"description": "For delete, create_many, and update that moves a task to another person: the first call (without it) only " +
					"describes the change. Set true only after the person's NEXT message agrees — the tool refuses a confirmation in the same turn.",
			},
		},
		"required": []string{"action"},
	}
}

var taskGate = newConfirmGate()

func (t *CRMTasksTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.deps.Client == nil || !t.deps.Client.Configured() {
		return ErrorResult(CRMTasksToolName + ": not available on this gateway")
	}
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" {
		return ErrorResult("this run has no verified sender, so there is nobody to read or change tasks for; " +
			"the task list only works in a conversation with a person the system recognises")
	}
	if !caller.Internal() {
		slog.Warn("security.crm_tasks.external_person_refused", "person", caller.UserID, "group", caller.ExternalGroup)
		return ErrorResult("the company task list is only for people inside the company, and this person is filed as external. " +
			"Their reminders work as before through the reminder book (skill lich-nhac-hen) — use that; do not retry this tool.")
	}
	me := caller.UserID

	switch strings.TrimSpace(strings.ToLower(asString(args["action"]))) {
	case "list":
		return t.list(ctx, me, args)
	case "get":
		return t.get(ctx, me, args)
	case "people":
		return t.people(ctx, me)
	case "create":
		return t.create(ctx, me, args)
	case "create_many":
		return t.createMany(ctx, me, args)
	case "update":
		return t.update(ctx, me, args)
	case "done":
		return t.close(ctx, me, args, true)
	case "reopen":
		return t.close(ctx, me, args, false)
	case "delete":
		return t.remove(ctx, me, args)
	case "add_step":
		return t.addStep(ctx, me, args)
	case "tick_step":
		return t.tickStep(ctx, me, args)
	case "note":
		return t.note(ctx, me, args)
	case "team":
		return t.team(ctx, me, args)
	case "start":
		return t.startTimer(ctx, me, args)
	case "stop":
		return t.stopTimer(ctx, me)
	case "still_working":
		return t.stillWorking(ctx, me)
	case "log_time":
		return t.logTime(ctx, me, args)
	}
	return ErrorResult("unknown action — use list, get, people, team, create, create_many, update, done, reopen, delete, add_step, tick_step, note, start, stop, still_working or log_time")
}

func (t *CRMTasksTool) list(ctx context.Context, me string, args map[string]any) *Result {
	q := antcrm.TaskQuery{
		Status:  asString(args["status"]),
		Overdue: asBool(args["overdue"]),
		Search:  asString(args["search"]),
		Limit:   crmTaskListLimit,
	}
	asked := strings.ToLower(strings.TrimSpace(asString(args["scope"])))
	switch asked {
	case "", "mine", "me":
		q.Scope, asked = "me", "mine"
	case "given":
		q.Scope = "assigned_by_me"
	case "team":
		q.Scope = "team"
	default:
		return ErrorResult("unknown scope — use mine, given or team")
	}

	page, err := t.deps.Client.ListTasks(ctx, me, q)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}

	inGroup := ToolPeerKindFromCtx(ctx) == "group"
	hidden := 0
	items := make([]map[string]any, 0, len(page.Items))
	for _, task := range page.Items {
		// A group reply is read by everybody in the group. Somebody's
		// private task does not belong in it, even when they asked.
		if inGroup && task.Personal() {
			hidden++
			continue
		}
		items = append(items, summariseTask(ctx, task, false))
	}

	resp := map[string]any{"tasks": items, "count": page.Pagination.Total}
	if page.Pagination.HasMore {
		resp["more"] = "There are more than shown. Narrow with search, status or overdue rather than reading out a long list."
	}
	// The CRM answers with the scope it actually used. Somebody with nobody
	// under them who asks for the team view gets their own tasks back, and
	// presenting those as "the team's" would be a quiet lie.
	if q.Scope == "team" && page.Scope != "" && page.Scope != "team" {
		resp["scope_note"] = "Người hỏi không có cấp dưới trong CRM, nên đây là việc của chính họ, KHÔNG phải việc của cả phòng. Nói rõ như vậy."
	}
	if hidden > 0 {
		resp["privacy"] = fmt.Sprintf("Đây là nhóm chat nên %d việc cá nhân không được nêu ra. Nói với họ là nhắn riêng cho bot để xem đủ.", hidden)
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTasksTool) get(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	full, activity, err := t.deps.Client.GetTask(ctx, me, task.ID)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	if full == nil {
		full = task
	}
	if ToolPeerKindFromCtx(ctx) == "group" && full.Personal() {
		return ErrorResult("This is a private task and this is a group chat. Do not describe it here; tell them to message you privately.")
	}
	m := summariseTask(ctx, *full, true)
	if len(activity) > 0 {
		if len(activity) > 8 {
			activity = activity[:8]
		}
		m["recent_activity"] = activity
	}
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

func (t *CRMTasksTool) people(ctx context.Context, me string) *Result {
	list, err := t.deps.Client.AssignableTo(ctx, me)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	var can, cannot []string
	for _, p := range list {
		name := antcrm.Clean(p.FullName, 80)
		if p.Linked && p.PersonCode != "" {
			can = append(can, name)
		} else {
			cannot = append(cannot, name)
		}
	}
	resp := map[string]any{"can_give_work_to": can}
	if len(cannot) > 0 {
		resp["not_linked_to_bot"] = cannot
		resp["not_linked_note"] = "Những người này chưa nối mã nhân sự với bot: giao việc cho họ phải làm trên màn Ant CRM, hoặc nhờ anh Thành nối mã trước."
	}
	if len(list) == 0 {
		resp["note"] = "Người hỏi không giao được việc cho ai qua CRM — họ chỉ tạo được việc cho chính mình."
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTasksTool) create(ctx context.Context, me string, args map[string]any) *Result {
	fields, givenTo, downgraded, errRes := t.newTaskFields(ctx, me, args, true)
	if errRes != nil {
		return errRes
	}
	res, err := t.deps.Client.CreateTask(ctx, me, fields)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	extra := map[string]any{}
	if downgraded {
		extra["category_note"] = personalNotSaidNote
	}
	if givenTo != "" {
		extra["given_to"] = givenTo
		extra["notice"] = "Người nhận sẽ được bot nhắn riêng ngay sau đây. Nếu không nhắn được, người giao sẽ nhận một tin báo riêng — đừng tự khẳng định là đã nhắn."
	}
	return taskReply(ctx, res, extra)
}

// newTaskFields turns what was said about one new task into the body the CRM
// takes. Shared by create and create_many, so a task filed as one of ten is
// held to the same rules as a task filed alone.
func (t *CRMTasksTool) newTaskFields(ctx context.Context, me string, args map[string]any, titleFromTask bool) (fields map[string]any, givenTo string, downgraded bool, errRes *Result) {
	title := strings.TrimSpace(asString(args["title"]))
	if title == "" && titleFromTask {
		// On create there is no existing task to point at, so a name put in
		// "task" can only be the new task's title. Refusing it sent the
		// model round in circles: it kept passing the same words in the
		// same place, six times, and the person got an error instead of
		// their task.
		title = strings.TrimSpace(strings.TrimPrefix(asString(args["task"]), "#"))
	}
	if title == "" {
		// The model often has the wording but files it under another name
		// ("step", "name", …) or only in "description". A third of create
		// calls failed that way and each retry costs the person a full model
		// round. Take the words where they are instead of asking again.
		for _, k := range []string{"step", "name", "subject", "summary", "content"} {
			if v := strings.TrimSpace(asString(args[k])); v != "" {
				title = v
				break
			}
		}
		if title == "" {
			first, _, _ := strings.Cut(strings.TrimSpace(asString(args["description"])), "\n")
			if r := []rune(strings.TrimSpace(first)); len(r) > 0 && len(r) <= 160 {
				title = string(r)
			}
		}
	}
	if title == "" || looksLikeUUID(title) {
		return nil, "", false, ErrorResult(`create needs the parameter "title": one line saying what has to be done. ` +
			`Call again with action="create" and title="<the words>" — do not repeat the same call.`)
	}
	if _, err := strconv.Atoi(title); err == nil {
		return nil, "", false, ErrorResult(`"` + title + `" is a task number, not a title. To change an existing task use action="update"; ` +
			`to file a new one pass its wording as "title".`)
	}
	fields = map[string]any{"title": title}
	if errRes := taskFields(args, fields, true); errRes != nil {
		return nil, "", false, errRes
	}
	if id := strings.TrimSpace(asString(args["customer"])); id != "" {
		fields["customerId"] = id
	}
	if steps := stringList(args["steps"]); len(steps) > 0 {
		fields["steps"] = steps
	}

	// Everything is work unless the person said, in their own words, that it
	// is personal. The model's reading of a task is not enough to hide it
	// from the person's manager — that takes them saying so.
	downgraded = workUnlessSaidPersonal(ctx, fields, true)

	if who := strings.TrimSpace(asString(args["assignee"])); who != "" {
		p, errRes := t.resolveAssignee(ctx, me, who)
		if errRes != nil {
			return nil, "", false, errRes
		}
		// Naming yourself is filing your own task, not giving one.
		if !strings.EqualFold(p.PersonCode, me) {
			fields["assigneeCode"] = p.PersonCode
			givenTo = p.FullName
			// Work given to somebody is work, whatever was said about it.
			fields["category"] = "work"
		}
	}
	return fields, givenTo, downgraded, nil
}

// createMany files several tasks at once, after the person has seen the list.
//
// One sentence or one voice note can hold five pieces of work, and what the
// model heard is not always what was said. Filing them unseen means finding
// out by reading the task list afterwards. So the first call only reads the
// list back; the tasks are filed when the person's next message agrees.
func (t *CRMTasksTool) createMany(ctx context.Context, me string, args map[string]any) *Result {
	raw, _ := args["items"].([]any)
	if len(raw) == 0 {
		return ErrorResult("create_many needs items: a list of tasks, each with at least a title")
	}
	if len(raw) > 20 {
		return ErrorResult(fmt.Sprintf("%d tasks is more than one batch takes (20). File them in two goes.", len(raw)))
	}
	var (
		items   []map[string]any
		preview []map[string]any
	)
	for i, r := range raw {
		item, ok := r.(map[string]any)
		if !ok {
			return ErrorResult(fmt.Sprintf("item %d is not a task object", i+1))
		}
		fields, givenTo, _, errRes := t.newTaskFields(ctx, me, item, false)
		if errRes != nil {
			return ErrorResult(fmt.Sprintf("item %d: %s", i+1, errRes.ForLLM))
		}
		items = append(items, fields)
		line := map[string]any{"n": i + 1, "title": fields["title"]}
		if due, ok := fields["dueAt"].(string); ok {
			if at, err := time.Parse(time.RFC3339, due); err == nil {
				layout := "02/01/2006"
				if hasTime, _ := fields["hasTime"].(bool); hasTime {
					layout = "15:04 02/01/2006"
				}
				line["due"] = at.In(antcrm.Zone).Format(layout)
			}
		} else {
			line["due"] = "chưa có hạn"
		}
		if givenTo != "" {
			line["for"] = givenTo
		}
		preview = append(preview, line)
	}

	body, _ := json.Marshal(items)
	sum := sha256.Sum256(body)
	key := gateKey(ctx, CRMTasksToolName, me, "create_many", hex.EncodeToString(sum[:8]))
	if !asBool(args["confirmed"]) {
		taskGate.propose(ctx, key, false)
		out, _ := json.Marshal(map[string]any{
			"status": "needs_confirmation",
			"tasks":  preview,
			"message": "NOTHING HAS BEEN FILED YET. Read this list back to them exactly — number, wording, deadline, who it is for — " +
				"and ask whether it is right. Then STOP. Call again with the SAME items and confirmed=true only after their NEXT message agrees. " +
				"If they correct something, call again without confirmed to preview the corrected list.",
		})
		return SilentResult(string(out))
	}
	if err := taskGate.approve(ctx, key); err != nil {
		return ErrorResult(err.Error() + " (The items must be exactly the ones previewed.)")
	}

	results, err := t.deps.Client.CreateTasks(ctx, me, items)
	if antcrm.IsCode(err, antcrm.CodeNotFound) || antcrm.IsCode(err, "http_404") {
		// A CRM that does not have the batch endpoint yet. The person has
		// agreed to the list; file it one line at a time instead of telling
		// them it cannot be done.
		results, err = nil, nil
		for i, item := range items {
			res, cErr := t.deps.Client.CreateTask(ctx, me, item)
			r := antcrm.BatchResult{Index: i}
			var ae *antcrm.APIError
			switch {
			case cErr == nil && res != nil:
				r.OK, r.Task = true, res.Task
			case errors.As(cErr, &ae):
				r.Err = ae
			default:
				r.Err = &antcrm.APIError{Code: "unreachable", Message: fmt.Sprint(cErr)}
			}
			results = append(results, r)
		}
	}
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	var filed, refused []map[string]any
	for _, r := range results {
		title := ""
		if r.Index >= 0 && r.Index < len(items) {
			title, _ = items[r.Index]["title"].(string)
		}
		if r.OK && r.Task != nil {
			filed = append(filed, summariseTask(ctx, *r.Task, false))
			continue
		}
		why := "the CRM refused this line"
		if r.Err != nil {
			why = taskErrorText(r.Err)
		}
		refused = append(refused, map[string]any{"title": title, "why": why})
	}
	resp := map[string]any{"filed": filed, "filed_count": len(filed)}
	if len(refused) > 0 {
		resp["refused"] = refused
		resp["refused_note"] = "Say plainly which ones were NOT filed and why. Do not report the whole batch as done."
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTasksTool) update(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	fields := map[string]any{}
	if title := strings.TrimSpace(asString(args["title"])); title != "" {
		fields["title"] = title
	}
	if errRes := taskFields(args, fields, false); errRes != nil {
		return errRes
	}

	extra := map[string]any{}
	if workUnlessSaidPersonal(ctx, fields, false) {
		extra["category_note"] = personalNotSaidNote
	}
	if who := strings.TrimSpace(asString(args["assignee"])); who != "" {
		p, errRes := t.resolveAssignee(ctx, me, who)
		if errRes != nil {
			return errRes
		}
		if task.Assignee == nil || !strings.EqualFold(task.Assignee.PersonCode, p.PersonCode) {
			// Moving work takes it off one person and puts it on another,
			// and both are told at once. It gets a second turn.
			from := "chưa có ai"
			if task.Assignee != nil {
				from = task.Assignee.FullName
			}
			if errRes := t.confirm(ctx, me, args, *task, "move:"+p.PersonCode,
				fmt.Sprintf("chuyển việc từ %s sang %s", from, p.FullName)); errRes != nil {
				return errRes
			}
			fields["assigneeCode"] = p.PersonCode
			extra["moved_to"] = p.FullName
		}
	}
	if len(fields) == 0 {
		return ErrorResult("nothing to change was named — pass title, description, due, urgent, important, category, repeat, duration_minutes or assignee")
	}

	res, err := t.deps.Client.UpdateTask(ctx, me, task.ID, fields)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	return taskReply(ctx, res, extra)
}

func (t *CRMTasksTool) close(ctx context.Context, me string, args map[string]any, done bool) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	var (
		res *antcrm.TaskWrite
		err error
	)
	if done {
		res, err = t.deps.Client.CompleteTask(ctx, me, task.ID, strings.TrimSpace(asString(args["date"])))
	} else {
		res, err = t.deps.Client.ReopenTask(ctx, me, task.ID)
	}
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	var extra map[string]any
	if done && res != nil && res.Changed {
		extra = t.whatNext(ctx, me, task.ID)
	}
	return taskReply(ctx, res, extra)
}

// whatNext reads what the person should turn to now that a task is done. It
// is the CRM's first choice, not one made here; a failure to read it is no
// reason to fail the completion that already went through.
func (t *CRMTasksTool) whatNext(ctx context.Context, me, finishedID string) map[string]any {
	d, err := t.deps.Client.Digest(ctx, me, "")
	if err != nil {
		return nil
	}
	next := d.Next(finishedID)
	// A private task is not named in a group, even to its owner.
	if next == nil || ToolPeerKindFromCtx(ctx) == "group" && next.Personal() {
		return nil
	}
	return map[string]any{
		"next_task": summariseTask(ctx, *next, false),
		"next_note": "Sau khi báo đã xong, gợi ý việc này làm tiếp trong MỘT câu ngắn (số việc, tên, hạn). Chỉ gợi ý, không hỏi dồn.",
	}
}

func (t *CRMTasksTool) remove(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	reason := strings.TrimSpace(asString(args["reason"]))
	// A task carried this long is not dropped without a word. The reason is
	// what its giver, or the person themselves a month on, will want to read.
	if task.NeedsDecision && reason == "" {
		return ErrorResult("This task has been carried over long enough that dropping it needs a reason. " +
			"Ask them why in one line, then call delete again with reason. Nothing was changed.")
	}
	if errRes := t.confirm(ctx, me, args, *task, "delete", "xoá việc (đưa vào thùng rác, khôi phục được trên màn Ant CRM)"); errRes != nil {
		return errRes
	}
	if reason != "" {
		if _, err := t.deps.Client.AddTaskNote(ctx, me, task.ID, "Bỏ việc: "+reason); err != nil {
			return ErrorResult("The reason could not be recorded, so the task was NOT deleted: " + taskErrorText(err))
		}
	}
	res, err := t.deps.Client.DeleteTask(ctx, me, task.ID)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	return taskReply(ctx, res, map[string]any{
		"deleted": true,
		"restore": "Việc nằm trong thùng rác. Bot không khôi phục được; muốn lấy lại thì mở thùng rác trên màn Ant CRM.",
	})
}

func (t *CRMTasksTool) addStep(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	step := strings.TrimSpace(asString(args["step"]))
	if step == "" {
		return ErrorResult("say what the new checklist line is")
	}
	res, err := t.deps.Client.AddTaskStep(ctx, me, task.ID, step)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	return taskReply(ctx, res, nil)
}

func (t *CRMTasksTool) tickStep(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	step, err := pickStep(task.Steps, asString(args["step"]))
	if err != nil {
		return ErrorResult(err.Error())
	}
	res, err := t.deps.Client.SetTaskStep(ctx, me, task.ID, step.ID, !asBool(args["undo"]))
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	return taskReply(ctx, res, nil)
}

func (t *CRMTasksTool) note(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	text := strings.TrimSpace(asString(args["text"]))
	if text == "" {
		return ErrorResult("there is nothing to record — pass what they said as text")
	}
	key := "task\x1f" + me + "\x1f" + task.ID + "\x1f" + text
	if recentNotes.seen(key) {
		out, _ := json.Marshal(map[string]any{"changed": false, "note": "This exact note was recorded a moment ago. It was not written again."})
		return SilentResult(string(out))
	}
	res, err := t.deps.Client.AddTaskNote(ctx, me, task.ID, text)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	recentNotes.remember(key)
	return taskReply(ctx, res, nil)
}

// team reports a department's work in numbers to whoever leads it. The CRM
// decides who leads what; it sends counts only, never what a task says, and
// leaves private tasks out altogether.
func (t *CRMTasksTool) team(ctx context.Context, me string, args map[string]any) *Result {
	deptID := ""
	if name := strings.TrimSpace(asString(args["department"])); name != "" {
		depts, err := t.deps.Client.Departments(ctx)
		if err != nil {
			return ErrorResult(taskErrorText(err))
		}
		want := foldPersonName(name)
		var hits []antcrm.Department
		for _, d := range depts {
			if folded := foldPersonName(d.Name); folded == want {
				hits = []antcrm.Department{d}
				break
			} else if strings.Contains(folded, want) || strings.Contains(foldPersonName(d.Path), want) {
				hits = append(hits, d)
			}
		}
		switch len(hits) {
		case 0:
			var names []string
			for _, d := range depts {
				names = append(names, d.Name)
			}
			return ErrorResult(fmt.Sprintf("No department matches %q. The departments are: %s. Ask which.", name, strings.Join(names, ", ")))
		case 1:
			deptID = hits[0].ID
		default:
			var names []string
			for _, d := range hits {
				names = append(names, d.Path)
			}
			return ErrorResult(fmt.Sprintf("%q fits %d departments: %s. Ask which one. Never pick.", name, len(hits), strings.Join(names, "; ")))
		}
	}
	from, to := strings.TrimSpace(asString(args["from"])), strings.TrimSpace(asString(args["to"]))
	team, err := t.deps.Client.DigestTeam(ctx, me, deptID, from, to)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}

	members := make([]map[string]any, 0, len(team.Members))
	for _, m := range team.Members {
		row := map[string]any{
			"name": antcrm.Clean(m.FullName, 80), "today": m.TodayCount, "done_today": m.DoneToday, "late": m.OverdueCount,
		}
		if m.NeedsDecisionCount > 0 {
			row["need_a_decision"] = m.NeedsDecisionCount
		}
		if m.OverLimit {
			row["over_backlog_limit"] = true
		}
		if m.ZeroDoneStreak > 0 {
			row["working_days_with_nothing_done"] = m.ZeroDoneStreak
		}
		if from != "" || to != "" {
			row["planned_in_period"], row["done_in_period"] = m.PlannedInRange, m.DoneInRange
		}
		if !m.Linked {
			row["not_on_the_bot"] = true
		}
		members = append(members, row)
	}
	resp := map[string]any{
		"date": team.Date, "members": members,
		"totals": map[string]any{
			"people": team.Totals.MemberCount, "today": team.Totals.TodayCount, "done_today": team.Totals.DoneToday,
			"late": team.Totals.OverdueCount, "need_a_decision": team.Totals.NeedsDecisionCount,
		},
		"note": "Chỉ là SỐ, và chỉ tính việc công việc (không gồm việc cá nhân của từng người). Bot không xem được nội dung việc của người khác qua lệnh này — muốn xem việc cụ thể thì dùng list scope=team. Trả lời gọn: tổng trước, rồi ai đang tồn nhiều nhất.",
	}
	if team.Department != nil {
		resp["department"] = antcrm.Clean(team.Department.Name, 80)
	} else {
		resp["department"] = "toàn công ty"
	}
	if from != "" || to != "" {
		resp["period"] = team.Range.From + " → " + team.Range.To
		resp["totals"].(map[string]any)["planned_in_period"] = team.Totals.PlannedInRange
		resp["totals"].(map[string]any)["done_in_period"] = team.Totals.DoneInRange
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// startTimer starts the clock on a task. The CRM keeps the clock: it is the
// same one the CRM screen shows, and whatever was running gives way to it.
func (t *CRMTasksTool) startTimer(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	res, err := t.deps.Client.StartTimer(ctx, me, task.ID)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	m := map[string]any{"started": res.Changed}
	if res.Task != nil {
		m["task"] = summariseTask(ctx, *res.Task, false)
	}
	if !res.Changed {
		m["note"] = "The clock was already running on this task. Say so; nothing changed."
	}
	if res.Stopped != nil && res.Stopped.Task != nil {
		m["stopped_instead"] = map[string]any{
			"task":    fmt.Sprintf("#%d %s", res.Stopped.Task.No, maskPhonesInGroup(ctx, res.Stopped.Task.Name())),
			"minutes": res.Stopped.Minutes,
		}
		m["stopped_note"] = "Một người chỉ chạy một việc một lúc: việc trên vừa tự dừng và đã được ghi số phút đó. Nói cho họ biết."
	}
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

func (t *CRMTasksTool) stopTimer(ctx context.Context, me string) *Result {
	res, err := t.deps.Client.StopTimer(ctx, me)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	if !res.Changed || res.Task == nil {
		out, _ := json.Marshal(map[string]any{"stopped": false, "note": "No clock was running for this person. Say so."})
		return SilentResult(string(out))
	}
	out, _ := json.Marshal(map[string]any{
		"stopped": true, "minutes_recorded": res.Minutes, "task": summariseTask(ctx, *res.Task, false),
		"note": "Nói số phút vừa ghi. Dưới 1 phút thì không ghi gì — nói đúng như vậy.",
	})
	return SilentResult(string(out))
}

func (t *CRMTasksTool) stillWorking(ctx context.Context, me string) *Result {
	run, err := t.deps.Client.ConfirmTimer(ctx, me)
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	if run == nil {
		out, _ := json.Marshal(map[string]any{"running": false,
			"note": "No clock is running for this person — it may have been stopped already. Say so, and offer to start it again or to log the time by hand."})
		return SilentResult(string(out))
	}
	out, _ := json.Marshal(map[string]any{"running": true, "minutes_so_far": run.RunningMin,
		"note": "Đã ghi nhận còn đang làm. Em sẽ hỏi lại sau 4 tiếng nữa."})
	return SilentResult(string(out))
}

// logTime records minutes by hand. The request is tied to this turn, so the
// model calling twice records once while the person saying it again in a
// later message records again.
func (t *CRMTasksTool) logTime(ctx context.Context, me string, args map[string]any) *Result {
	task, errRes := t.find(ctx, me, args)
	if errRes != nil {
		return errRes
	}
	n, _ := args["minutes"].(float64)
	minutes := int(n)
	if minutes < 1 || minutes > 480 {
		return ErrorResult("minutes must be between 1 and 480 (8 hours) for one entry. " +
			"If they worked longer, ask them to split it; if no number was said, ask how long.")
	}
	ctx = antcrm.WithIdempotencySalt(ctx, runTurnFromCtx(ctx).id)
	res, err := t.deps.Client.LogTime(ctx, me, task.ID, minutes, strings.TrimSpace(asString(args["text"])))
	if err != nil {
		return ErrorResult(taskErrorText(err))
	}
	m := map[string]any{"recorded_minutes": minutes}
	if res.Task != nil {
		m["task"] = summariseTask(ctx, *res.Task, false)
		m["total_minutes_on_task"] = res.Task.SpentMin
	}
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

// find resolves what the person called a task to exactly one task.
//
// People say "việc số 128" or "việc báo giá chị Tú", never an id. Words that
// fit more than one task are refused with the candidates, for the same reason
// a name fitting two colleagues is: closing or deleting the wrong task is not
// something a retry undoes.
func (t *CRMTasksTool) find(ctx context.Context, me string, args map[string]any) (*antcrm.Task, *Result) {
	ref := strings.TrimSpace(asString(args["task"]))
	ref = strings.TrimPrefix(ref, "#")
	if ref == "" {
		return nil, ErrorResult("say which task — its number, or words from its title")
	}
	if looksLikeUUID(ref) {
		task, _, err := t.deps.Client.GetTask(ctx, me, ref)
		if err != nil {
			return nil, ErrorResult(taskErrorText(err))
		}
		if task == nil {
			return nil, ErrorResult("No such task, or it is outside what this person may see.")
		}
		return task, nil
	}

	q := antcrm.TaskQuery{Status: "all", Limit: 6}
	if n, err := strconv.Atoi(ref); err == nil && n > 0 {
		q.No = n
	} else {
		q.Search = ref
		// Words are looked for among open tasks first: "việc báo giá xong
		// rồi" is about the one still open, not last month's.
		q.Status = "open"
	}
	var found []antcrm.Task
	// A task may be the person's own, one they gave, or one of their team's.
	for _, scope := range []string{"me", "assigned_by_me", "team"} {
		q.Scope = scope
		page, err := t.deps.Client.ListTasks(ctx, me, q)
		if err != nil {
			return nil, ErrorResult(taskErrorText(err))
		}
		for _, task := range page.Items {
			if !containsTask(found, task.ID) {
				found = append(found, task)
			}
		}
		// Asking for "team" without anybody under you returns your own
		// tasks again; there is nothing further to look through.
		if scope == "team" || page.Scope == "me" && scope != "me" {
			break
		}
	}
	switch len(found) {
	case 0:
		if q.No > 0 {
			return nil, ErrorResult(fmt.Sprintf("No task number %d that this person may see.", q.No))
		}
		return nil, ErrorResult(fmt.Sprintf("No open task matching %q that this person may see. "+
			"If it may already be done, list with status=all.", ref))
	case 1:
		return &found[0], nil
	}
	var lines []string
	for _, task := range found {
		lines = append(lines, fmt.Sprintf("#%d %s", task.No, maskPhonesInGroup(ctx, task.Name())))
	}
	return nil, ErrorResult(fmt.Sprintf("%q fits %d tasks: %s. Ask which one — by number. Never pick.",
		ref, len(found), strings.Join(lines, "; ")))
}

// resolveAssignee maps a typed name onto one person the caller may give work
// to. The list comes from the CRM for this caller, so a name outside it is
// refused here in words rather than by a bare 403.
func (t *CRMTasksTool) resolveAssignee(ctx context.Context, me, typed string) (*antcrm.Assignable, *Result) {
	list, err := t.deps.Client.AssignableTo(ctx, me)
	if err != nil {
		return nil, ErrorResult(taskErrorText(err))
	}
	people := make([]DirectoryPerson, 0, len(list))
	byKey := map[string]*antcrm.Assignable{}
	for i := range list {
		p := &list[i]
		key := p.PersonCode
		if key == "" {
			key = "crm:" + p.ID
		}
		byKey[key] = p
		people = append(people, DirectoryPerson{Code: key, Name: p.FullName})
	}
	hit, err := ResolvePerson(people, typed)
	if err != nil {
		if len(list) == 0 {
			return nil, ErrorResult("This person cannot give work to anybody through the CRM — only file tasks for themselves. " +
				"Say so plainly. If they only want to ask a favour, offer to pass the message on instead.")
		}
		return nil, ErrorResult(err.Error() + " — only people this person may give work to are considered (action=people lists them). " +
			"If the colleague is not among them, the CRM does not let this person assign to them.")
	}
	p := byKey[hit.Code]
	if p == nil || !p.Linked || p.PersonCode == "" {
		return nil, ErrorResult(fmt.Sprintf("%s chưa nối mã nhân sự với bot, nên bot không giao việc và không nhắn được cho người này. "+
			"Nói nguyên như vậy: giao trên màn Ant CRM, hoặc nhờ anh Thành nối mã trước. Do not retry.", hit.Name))
	}
	return p, nil
}

// confirm holds a far-reaching change until a later turn agrees to it.
func (t *CRMTasksTool) confirm(ctx context.Context, me string, args map[string]any, task antcrm.Task, change, what string) *Result {
	key := gateKey(ctx, CRMTasksToolName, me, change, task.ID)
	if asBool(args["confirmed"]) {
		if err := taskGate.approve(ctx, key); err != nil {
			return ErrorResult(err.Error())
		}
		return nil
	}
	taskGate.propose(ctx, key, false)
	preview := summariseTask(ctx, task, false)
	preview["status"] = "needs_confirmation"
	preview["change"] = what
	preview["message"] = "NOTHING HAS BEEN CHANGED YET. Say exactly which task (number and title) and what will happen to it, and ask. " +
		"Then STOP. Call again with confirmed=true only after their NEXT message agrees; the tool refuses a confirmation made in this same turn."
	out, _ := json.Marshal(preview)
	return SilentResult(string(out))
}

// personalMarkers are the words that make a task personal. The owner's rule:
// a task is work by default, and becomes personal only when the person's
// message says exactly one of these (or they tick a personal category on the
// CRM screen themselves). Compared with diacritics folded away, so "ca nhan"
// typed without accents counts.
var personalMarkers = []string{"ca nhan", "viec rieng", "rieng tu", "doi tu"}

const personalNotSaidNote = "Đã ghi là việc CÔNG VIỆC: tin nhắn của họ không nói đây là việc cá nhân. " +
	"Đừng nói là đã ghi vào mục cá nhân. Nếu họ muốn việc này là cá nhân thì họ nói rõ \"việc cá nhân\", hoặc tự chọn danh mục trên màn Ant CRM."

// saidPersonal reports whether the message that started this turn calls the
// task personal in so many words.
func saidPersonal(ctx context.Context) bool {
	// Punctuation is word spacing here: "việc cá nhân: mai đi khám" says it
	// as plainly as the same words without the colon.
	spaced := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			return r
		}
		return ' '
	}, runTurnFromCtx(ctx).text)
	text := " " + foldPersonName(spaced) + " "
	for _, m := range personalMarkers {
		if strings.Contains(text, " "+m+" ") {
			return true
		}
	}
	return false
}

// workUnlessSaidPersonal makes a task work unless the person said otherwise.
// On create a missing category becomes "work"; on either, a personal category
// the person did not ask for is turned back into "work". It reports whether
// it overrode what the model passed.
func workUnlessSaidPersonal(ctx context.Context, fields map[string]any, creating bool) bool {
	cat, has := fields["category"].(string)
	switch {
	case !has || cat == "":
		if creating {
			fields["category"] = "work"
		}
		return false
	case cat == "work" || saidPersonal(ctx):
		return false
	}
	fields["category"] = "work"
	return true
}

// taskFields copies the optional fields that create and update share.
func taskFields(args map[string]any, fields map[string]any, creating bool) *Result {
	if v, ok := args["description"]; ok {
		fields["notes"] = strings.TrimSpace(asString(v))
	}
	if raw := strings.TrimSpace(asString(args["due"])); raw != "" {
		if strings.EqualFold(raw, "none") {
			if !creating {
				fields["dueAt"] = nil
			}
		} else {
			at, hasTime, err := parseTaskDue(raw)
			if err != nil {
				return ErrorResult(err.Error())
			}
			// A date with no time is "by the end of that day".
			limit := at
			if !hasTime {
				limit = at.Add(24 * time.Hour)
			}
			if err := notInThePast(limit); err != nil {
				return ErrorResult(err.Error())
			}
			fields["dueAt"] = at.Format(time.RFC3339)
			fields["hasTime"] = hasTime
		}
	}
	if v, ok := args["urgent"]; ok {
		fields["isUrgent"] = asBool(v)
	}
	if v, ok := args["important"]; ok {
		fields["isImportant"] = asBool(v)
	}
	if c := strings.TrimSpace(asString(args["category"])); c != "" {
		fields["category"] = c
	}
	switch r := strings.ToLower(strings.TrimSpace(asString(args["repeat"]))); r {
	case "":
	case "none":
		if !creating {
			fields["recurrence"] = nil
		}
	case "daily", "weekly", "monthly":
		fields["recurrence"] = r
	default:
		return ErrorResult("repeat is daily, weekly, monthly or none")
	}
	if n, ok := args["duration_minutes"].(float64); ok && n > 0 {
		fields["durationMin"] = int(n)
	}
	return nil
}

// parseTaskDue reads a deadline in company time. A bare date is a deadline
// with no time of day, and is reported as such rather than given a midnight.
func parseTaskDue(s string) (time.Time, bool, error) {
	s = strings.TrimSpace(strings.Replace(s, "T", " ", 1))
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if at, err := time.ParseInLocation(layout, s, antcrm.Zone); err == nil {
			return at, true, nil
		}
	}
	if at, err := time.ParseInLocation("2006-01-02", s, antcrm.Zone); err == nil {
		return at, false, nil
	}
	return time.Time{}, false, fmt.Errorf("cannot read %q as a deadline — use YYYY-MM-DD HH:MM, or YYYY-MM-DD for a day with no time", s)
}

func pickStep(steps []antcrm.TaskStep, ref string) (*antcrm.TaskStep, error) {
	ref = strings.TrimSpace(ref)
	if len(steps) == 0 {
		return nil, fmt.Errorf("this task has no checklist")
	}
	if ref == "" {
		return nil, fmt.Errorf("say which checklist line — its position or words from it")
	}
	if n, err := strconv.Atoi(ref); err == nil {
		if n < 1 || n > len(steps) {
			return nil, fmt.Errorf("the checklist has %d lines; there is no line %d", len(steps), n)
		}
		return &steps[n-1], nil
	}
	want := foldPersonName(ref)
	var hits []*antcrm.TaskStep
	for i := range steps {
		if strings.Contains(foldPersonName(steps[i].Title), want) {
			hits = append(hits, &steps[i])
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("no checklist line matches %q", ref)
	}
	return nil, fmt.Errorf("%q fits %d checklist lines — ask which, by position", ref, len(hits))
}

// summariseTask renders a task for the model, with names where a person can
// read one.
func summariseTask(ctx context.Context, task antcrm.Task, full bool) map[string]any {
	m := map[string]any{
		"number": task.No,
		"id":     task.ID,
		"title":  maskPhonesInGroup(ctx, task.Name()),
		"done":   task.Closed(),
	}
	if task.DueAt != nil {
		if task.HasTime {
			m["due"] = task.DueAt.In(antcrm.Zone).Format("15:04 02/01/2006")
		} else {
			m["due"] = task.DueAt.In(antcrm.Zone).Format("02/01/2006")
		}
	}
	if task.Overdue {
		m["overdue_days"] = task.OverdueDays
		m["overdue"] = true
	}
	if task.Running {
		m["clock_running"] = true
	}
	if task.RescheduleCount > 0 {
		m["times_moved"] = task.RescheduleCount
	}
	if task.NeedsDecision {
		m["needs_decision"] = "Đã tồn quá lâu: KHÔNG dời tiếp sang ngày mai. Người này phải chọn — làm ngay, hẹn một ngày cụ thể do chính họ nói, hoặc bỏ kèm lý do."
	}
	if task.Assignee != nil {
		m["for"] = antcrm.Clean(task.Assignee.FullName, 80)
	}
	if task.AssignedBy != nil {
		m["given_by"] = antcrm.Clean(task.AssignedBy.FullName, 80)
	} else if task.Personal() {
		m["private"] = true
	}
	if task.IsUrgent {
		m["urgent"] = true
	}
	if task.IsImportant {
		m["important"] = true
	}
	if task.Recurrence != nil && *task.Recurrence != "" {
		m["repeats"] = *task.Recurrence
		if task.OccurrenceDate != nil {
			m["occurrence"] = *task.OccurrenceDate
		}
	}
	if task.Customer != nil {
		m["customer"] = antcrm.Clean(task.Customer.Name, 80)
	}
	if n := len(task.Steps); n > 0 {
		doneSteps := 0
		for _, s := range task.Steps {
			if s.Done {
				doneSteps++
			}
		}
		m["checklist"] = fmt.Sprintf("%d/%d", doneSteps, n)
	}
	if u := antcrm.Clean(task.URL, 300); strings.HasPrefix(u, "https://") {
		m["link"] = u
	}
	if !full {
		return m
	}
	if d := antcrm.Clean(task.Notes, 800); d != "" {
		m["description"] = maskPhonesInGroup(ctx, d)
	}
	if len(task.Steps) > 0 {
		steps := make([]string, 0, len(task.Steps))
		for i, s := range task.Steps {
			box := "☐"
			if s.Done {
				box = "☑"
			}
			steps = append(steps, fmt.Sprintf("%d. %s %s", i+1, box, antcrm.Clean(s.Title, 120)))
		}
		m["steps"] = steps
	}
	if task.SpentMin > 0 {
		m["minutes_spent"] = task.SpentMin
	}
	return m
}

func taskReply(ctx context.Context, res *antcrm.TaskWrite, extra map[string]any) *Result {
	m := map[string]any{"changed": res != nil && res.Changed}
	if res != nil && res.Task != nil {
		m["task"] = summariseTask(ctx, *res.Task, false)
	}
	if res != nil && !res.Changed {
		m["note"] = "It was already that way — nothing changed. Say so; do not announce a change."
	}
	for k, v := range extra {
		m[k] = v
	}
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

// taskErrorText turns a refusal from the task module into something the
// model can relay, falling back to the customer module's wording for the
// refusals the two share.
func taskErrorText(err error) string {
	if antcrm.IsCode(err, antcrm.CodeForbiddenActor) {
		switch antcrm.DetailReason(err) {
		case "cannot_assign":
			return "The CRM does not let this person give work to that colleague — only to people in their own department and below. " +
				"Say so plainly. If they only want to ask a favour, offer to pass the message on. Do not retry."
		case "assignee_not_linked":
			return "That colleague has not been linked to the bot yet, so work cannot be given to them through it. " +
				"Assign on the Ant CRM screen, or ask the owner to link them first. Do not retry."
		case "assignee_inactive":
			return "That colleague's CRM account is switched off, so they cannot be given work. Do not retry."
		case "only_assigner_deletes":
			return "Only the person who gave this task (or the owner) can delete it. The person asking received it — " +
				"they can mark it done or add a note instead. Do not retry."
		case "only_assigner_reassigns":
			return "Only the person who gave this task can move it to somebody else. Do not retry."
		case "not_assignee":
			return "Only the person doing a task can start its clock or log time on it — not whoever gave it. Say so. Do not retry."
		case "not_team_lead":
			return "This person does not lead a department, so there is no team summary for them — their own tasks are under list. " +
				"If they named another department, they may only see their own and those under it. Do not retry."
		case "read_only":
			return "This person can see that task but not change it. Do not retry."
		}
	}
	if antcrm.IsCode(err, antcrm.CodeConflict) && antcrm.DetailReason(err) == "task_done" {
		return "That task is already done, so its clock cannot be started. If they are working on it again, reopen it first — ask before doing so."
	}
	if antcrm.IsCode(err, antcrm.CodeConflict) && antcrm.DetailReason(err) == "too_many_overdue" {
		var ae *antcrm.APIError
		count, limit := "", ""
		if errors.As(err, &ae) {
			count, limit = fmt.Sprint(ae.Details["count"]), fmt.Sprint(ae.Details["limit"])
		}
		return fmt.Sprintf("NOT FILED. This person has %s late tasks and the limit is %s, so the CRM will not take new work of their own until the backlog shrinks. "+
			"Say exactly that, then offer to go through the late ones now (list with overdue=true): for each — done, a real new date, or drop with a reason. "+
			"Work given to them by a manager is not blocked. Do not retry.", count, limit)
	}
	if antcrm.IsCode(err, "validation_failed") {
		switch antcrm.DetailReason(err) {
		case "no_occurrence":
			return "That repeating task has no occurrence on that day. " + crmConflictDetail(err) + " Ask which day they mean."
		case "customer_not_found":
			return "That customer does not exist, or this person cannot write to them. Look the customer up with crm_customers first."
		}
	}
	if antcrm.IsCode(err, antcrm.CodeActorNotLinked) {
		// Not being in Ant CRM is not a reason to go unreminded. The
		// gateway's own reminder book still works for them.
		return "This person is not linked to Ant CRM, so the company task list is closed to them. " +
			"For a REMINDER they asked for, fall back to the reminder book (skill lich-nhac-hen) exactly as before — do not refuse. " +
			"For giving or tracking work, say they are not linked yet and that the owner can link them. Do not retry this tool."
	}
	if antcrm.IsCode(err, antcrm.CodeNotFound) {
		return "No such task, or it is outside what this person may see (a deleted task also reads this way)."
	}
	if antcrm.IsCode(err, antcrm.CodeForbiddenScope) {
		return "This gateway's CRM key has not been given the task permissions yet. Report it to the owner; do not retry."
	}
	return crmErrorText(err)
}

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func looksLikeUUID(s string) bool { return uuidShape.MatchString(s) }

func containsTask(list []antcrm.Task, id string) bool {
	for _, t := range list {
		if t.ID == id {
			return true
		}
	}
	return false
}

func stringList(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range raw {
		if s := strings.TrimSpace(asString(item)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// phoneInText finds a Vietnamese phone number written inside a sentence,
// with or without spaces and dots between the groups.
var phoneInText = regexp.MustCompile(`(?:\+?84|0)(?:[ .]?\d){8,10}\b`)

// maskPhonesInGroup hides phone numbers in free text bound for a group chat.
// A task title is written by a person, and "soạn báo giá cho chị Tú
// 0394241433" puts a customer's number in front of everybody in the group.
func maskPhonesInGroup(ctx context.Context, s string) string {
	if ToolPeerKindFromCtx(ctx) != "group" {
		return s
	}
	return phoneInText.ReplaceAllStringFunc(s, func(m string) string {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m)
		if len(digits) <= 3 {
			return "•••"
		}
		return "•••• " + digits[len(digits)-3:]
	})
}
