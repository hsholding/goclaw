package antcrm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Scopes the task module needs on the API key.
const (
	ScopeTasksRead  = "tasks:read"
	ScopeTasksWrite = "tasks:write"
)

// Task is one piece of work in Ant CRM's task module.
//
// A task with AssignedBy set was given to Assignee by somebody else. A task
// without it is the assignee's own, and when its Category is not "work" it is
// private: the CRM never shows it to anybody else, and nothing here should
// either.
type Task struct {
	ID             string     `json:"id"`
	No             int        `json:"no"`
	Title          string     `json:"title"`
	Notes          string     `json:"notes"`
	Status         string     `json:"status"` // todo | done
	DueAt          *time.Time `json:"dueAt"`
	HasTime        bool       `json:"hasTime"`
	DurationMin    *int       `json:"durationMin"`
	SpentMin       int        `json:"spentMin"`
	IsUrgent       bool       `json:"isUrgent"`
	IsImportant    bool       `json:"isImportant"`
	Category       *string    `json:"category"`
	Recurrence     *string    `json:"recurrence"`
	OccurrenceDate *string    `json:"occurrenceDate"`
	OccurrenceDone *bool      `json:"occurrenceDone"`
	Assignee       *Person    `json:"assignee"`
	AssignedBy     *Person    `json:"assignedBy"`
	Customer       *TaskRef   `json:"customer"`
	Steps          []TaskStep `json:"steps"`
	Running        bool       `json:"running"`
	Overdue        bool       `json:"overdue"`
	OverdueDays    int        `json:"overdueDays"`
	// PriorityScore is the CRM's own ranking, 0–100, worked out at the
	// moment of the call. It is read, never stored or recomputed here.
	PriorityScore int `json:"priorityScore"`
	// RescheduleCount is how many times the deadline was pushed to a later
	// day. NeedsDecision is the CRM saying this task has been carried long
	// enough: it may not be quietly moved again — the person has to choose
	// to do it, give it a real date, or drop it with a reason.
	RescheduleCount int        `json:"rescheduleCount"`
	NeedsDecision   bool       `json:"needsDecision"`
	CompletedAt     *time.Time `json:"completedAt"`
	URL             string     `json:"url"`
}

// TaskRef names the customer a task is about.
type TaskRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TaskStep is one line of a task's checklist.
type TaskStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// Name is the task's title as it may appear in a message: one line, capped.
func (t Task) Name() string { return Clean(t.Title, 160) }

// Personal reports whether the task is private to the person doing it.
func (t Task) Personal() bool {
	return t.AssignedBy == nil && (t.Category == nil || *t.Category != "work")
}

// Closed reports whether there is nothing left to do on it right now. For a
// repeating task that is a statement about the occurrence in question.
func (t Task) Closed() bool {
	if t.OccurrenceDone != nil {
		return *t.OccurrenceDone
	}
	return t.Status == "done"
}

// TaskQuery narrows a listing.
type TaskQuery struct {
	Scope    string // me | assigned_by_me | team
	Status   string // open | done | all
	From, To time.Time
	Overdue  bool
	Search   string
	No       int
	Limit    int
}

// TaskPage is one page of tasks. Scope is the scope the CRM actually used:
// somebody with nobody under them who asks for "team" is answered as "me".
type TaskPage struct {
	Items      []Task `json:"items"`
	Scope      string `json:"scope"`
	Pagination struct {
		Total   int  `json:"total"`
		HasMore bool `json:"hasMore"`
	} `json:"pagination"`
}

// ListTasks lists tasks within what the acting person may see.
func (c *Client) ListTasks(ctx context.Context, actingPerson string, q TaskQuery) (*TaskPage, error) {
	v := url.Values{}
	if q.Scope != "" {
		v.Set("scope", q.Scope)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if !q.From.IsZero() {
		v.Set("from", q.From.Format(time.RFC3339))
	}
	if !q.To.IsZero() {
		v.Set("to", q.To.Format(time.RFC3339))
	}
	if q.Overdue {
		v.Set("overdue", "true")
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		v.Set("q", s)
	}
	if q.No > 0 {
		v.Set("no", strconv.Itoa(q.No))
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	var page TaskPage
	if err := c.do(ctx, http.MethodGet, "/tasks", actingPerson, v, nil, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

// GetTask reads one task with its recent history. The history is passed on
// as the CRM wrote it; only the task itself is relied on here.
func (c *Client) GetTask(ctx context.Context, actingPerson, id string) (*Task, []map[string]any, error) {
	var out struct {
		Task     *Task            `json:"task"`
		Activity []map[string]any `json:"activity"`
	}
	if err := c.do(ctx, http.MethodGet, "/tasks/"+url.PathEscape(id), actingPerson, nil, nil, &out); err != nil {
		return nil, nil, err
	}
	return out.Task, out.Activity, nil
}

// Assignable is somebody the acting person may give work to. Linked is false
// for a colleague Ant CRM has not connected to this bot: they exist, but the
// bot can neither assign to them nor message them.
type Assignable struct {
	ID         string `json:"id"`
	FullName   string `json:"fullName"`
	PersonCode string `json:"personCode"`
	Linked     bool   `json:"linked"`
	Department string `json:"-"`
}

// AssignableTo lists who the acting person may give work to. The CRM decides
// this from the department tree; nothing on this side second-guesses it.
func (c *Client) AssignableTo(ctx context.Context, actingPerson string) ([]Assignable, error) {
	var raw []Assignable
	// Accept the list bare or wrapped, so a change of envelope on the CRM
	// side does not turn into "nobody can be given work".
	var wrapped struct {
		Items []Assignable `json:"items"`
	}
	var body jsonRaw
	if err := c.do(ctx, http.MethodGet, "/tasks/assignable", actingPerson, nil, nil, &body); err != nil {
		return nil, err
	}
	if jsonUnmarshal(body, &raw) == nil {
		return raw, nil
	}
	if err := jsonUnmarshal(body, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Items, nil
}

// TaskWrite is the answer to every change: whether anything changed, and the
// task as it now stands.
type TaskWrite struct {
	Changed bool  `json:"changed"`
	Task    *Task `json:"task"`
}

// CreateTask files a new task. fields carries only what was said — a key left
// out is left to the CRM's default.
func (c *Client) CreateTask(ctx context.Context, actingPerson string, fields map[string]any) (*TaskWrite, error) {
	var out TaskWrite
	if err := c.doOnce(ctx, http.MethodPost, "/tasks", actingPerson, nil, fields, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateTask changes the named fields of a task.
func (c *Client) UpdateTask(ctx context.Context, actingPerson, id string, fields map[string]any) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPatch, "/tasks/"+url.PathEscape(id), actingPerson, fields, false)
}

// CompleteTask marks a task done. date picks the occurrence of a repeating
// task; empty means today's.
func (c *Client) CompleteTask(ctx context.Context, actingPerson, id, date string) (*TaskWrite, error) {
	// Always a JSON body, even an empty one: the CRM's server answers a POST
	// with no body and no content type with 415 before the endpoint runs.
	// (DELETE is the opposite — see DeleteTask.)
	body := map[string]any{}
	if date != "" {
		body["date"] = date
	}
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/done", actingPerson, body, false)
}

// ReopenTask puts a finished task back on the list.
func (c *Client) ReopenTask(ctx context.Context, actingPerson, id string) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/reopen", actingPerson, map[string]any{}, false)
}

// DeleteTask moves a task to the bin. It carries no body, and so no
// Content-Type: the CRM's server refuses a JSON content type on an empty body
// before the request ever reaches the endpoint.
func (c *Client) DeleteTask(ctx context.Context, actingPerson, id string) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodDelete, "/tasks/"+url.PathEscape(id), actingPerson, nil, false)
}

// AddTaskStep appends a line to the checklist.
func (c *Client) AddTaskStep(ctx context.Context, actingPerson, id, title string) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/steps", actingPerson,
		map[string]any{"title": title}, true)
}

// SetTaskStep ticks or unticks a checklist line.
func (c *Client) SetTaskStep(ctx context.Context, actingPerson, id, stepID string, done bool) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPatch,
		"/tasks/"+url.PathEscape(id)+"/steps/"+url.PathEscape(stepID), actingPerson,
		map[string]any{"done": done}, false)
}

// AddTaskNote records progress against a task.
func (c *Client) AddTaskNote(ctx context.Context, actingPerson, id, text string) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/notes", actingPerson,
		map[string]any{"text": text}, true)
}

func (c *Client) taskWrite(ctx context.Context, method, path, actingPerson string, body any, idempotent bool) (*TaskWrite, error) {
	var out TaskWrite
	if err := c.doOnce(ctx, method, path, actingPerson, nil, body, &out, idempotent); err != nil {
		return nil, err
	}
	return &out, nil
}

// jsonRaw keeps a response undecoded until its shape is known.
type jsonRaw []byte

func (r *jsonRaw) UnmarshalJSON(data []byte) error {
	*r = append((*r)[:0], data...)
	return nil
}

// TaskDigest is one person's day: what is due, what is late, what they gave
// out that is running late. The CRM assembles it; this side only decides
// when to speak and what to say.
type TaskDigest struct {
	Date         string `json:"date"`
	Workday      bool   `json:"workday"`
	NoPlanToday  bool   `json:"noPlanToday"`
	PlanDeadline string `json:"planDeadline"`
	// Today holds unfinished tasks due on the day — including a timed task
	// whose hour has already passed, which stays here marked overdue.
	Today []Task `json:"today"`
	// Overdue holds unfinished tasks due before the day.
	Overdue []Task `json:"overdue"`
	// DueSoon holds timed tasks due within the next hour.
	DueSoon   []Task `json:"dueSoon"`
	DoneToday int    `json:"doneToday"`
	// AssignedOverdue holds tasks this person gave to others that are more
	// than a day late.
	AssignedOverdue []struct {
		Task        Task `json:"task"`
		OverdueDays int  `json:"overdueDays"`
	} `json:"assignedOverdue"`
	// CarryOver sums up the backlog; OverLimit means the person may not
	// file new work of their own until it shrinks.
	CarryOver struct {
		Count     int  `json:"count"`
		Limit     int  `json:"limit"`
		OverLimit bool `json:"overLimit"`
	} `json:"carryOver"`
	// ZeroDoneStreak counts the working days just before Date on which the
	// person had work and finished none of it.
	ZeroDoneStreak int `json:"zeroDoneStreak"`
	// Running is the clock the person has going, if any.
	Running *RunningTimer `json:"running"`
}

// Digest reads one person's day.
func (c *Client) Digest(ctx context.Context, actingPerson, date string) (*TaskDigest, error) {
	v := url.Values{}
	if date != "" {
		v.Set("date", date)
	}
	var d TaskDigest
	if err := c.do(ctx, http.MethodGet, "/tasks/digest", actingPerson, v, nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// PersonFlags says whether somebody has anything worth looking at, without
// saying what. It carries counts only, so it can be read for everybody at
// once without acting as any of them.
type PersonFlags struct {
	PersonCode           string `json:"personCode"`
	NoPlanToday          bool   `json:"noPlanToday"`
	TodayCount           int    `json:"todayCount"`
	OverdueCount         int    `json:"overdueCount"`
	DueSoonCount         int    `json:"dueSoonCount"`
	AssignedOverdueCount int    `json:"assignedOverdueCount"`
	NeedsDecisionCount   int    `json:"needsDecisionCount"`
	OverLimit            bool   `json:"overLimit"`
	ZeroDoneStreak       int    `json:"zeroDoneStreak"`
	// FullName and Manager are filled when the CRM sends them. Who a person
	// reports to is the CRM's department tree; this side does not guess it.
	FullName string  `json:"fullName"`
	Manager  *Person `json:"manager"`
	// ReportsTo is the chain above the person, nearest first.
	ReportsTo []Superior `json:"reportsTo"`
	// Running says a clock is going; NeedsConfirm that it has gone long
	// enough for the CRM to want to hear the person is still at it.
	Running      bool `json:"running"`
	NeedsConfirm bool `json:"needsConfirm"`
}

// PeopleDigest is the day's flags for everybody linked to this key.
type PeopleDigest struct {
	Date         string        `json:"date"`
	Workday      bool          `json:"workday"`
	PlanDeadline string        `json:"planDeadline"`
	People       []PersonFlags `json:"people"`
}

// DigestPeople reads the flags for everybody at once.
func (c *Client) DigestPeople(ctx context.Context) (*PeopleDigest, error) {
	var d PeopleDigest
	if err := c.do(ctx, http.MethodGet, "/tasks/digest/people", "", nil, nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// BatchResult is the outcome of one line of a batch.
type BatchResult struct {
	Index int
	OK    bool
	Task  *Task
	// Err is why the line was refused, in the same shape a single create
	// would have been refused with.
	Err *APIError
}

// CreateTasks files several tasks at once. Lines are independent: one that is
// refused does not stop the others, and each comes back with its own answer.
func (c *Client) CreateTasks(ctx context.Context, actingPerson string, items []map[string]any) ([]BatchResult, error) {
	var out struct {
		Results []struct {
			Index  int             `json:"index"`
			OK     bool            `json:"ok"`
			Task   *Task           `json:"task"`
			Status int             `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"results"`
	}
	if err := c.doOnce(ctx, http.MethodPost, "/tasks/batch", actingPerson, nil, map[string]any{"items": items}, &out, true); err != nil {
		return nil, err
	}
	results := make([]BatchResult, 0, len(out.Results))
	for _, r := range out.Results {
		br := BatchResult{Index: r.Index, OK: r.OK, Task: r.Task}
		if !r.OK {
			ae := &APIError{Status: r.Status, Code: "http_" + strconv.Itoa(r.Status)}
			var body struct {
				Code    string         `json:"code"`
				Message string         `json:"message"`
				Details map[string]any `json:"details"`
			}
			if json.Unmarshal(r.Error, &body) == nil && body.Code != "" {
				ae.Code, ae.Message, ae.Details = body.Code, body.Message, body.Details
			} else {
				ae.Message = Clean(string(r.Error), 200)
			}
			br.Err = ae
		}
		results = append(results, br)
	}
	return results, nil
}

// Next picks what the person should turn to now: the first unfinished task
// due today, else the first one carried over. Both lists arrive in the CRM's
// own priority order, so "first" is its choice, not a ranking made here.
// skipID leaves out the task just finished, which a digest read a moment
// later may still carry.
func (d *TaskDigest) Next(skipID string) *Task {
	for _, list := range [][]Task{d.Today, d.Overdue} {
		for i := range list {
			if t := &list[i]; t.ID != skipID && !t.Closed() {
				return t
			}
		}
	}
	return nil
}

// Superior is one step up from a person in the CRM's department tree. Linked
// is false for somebody the CRM has not connected to this bot, who therefore
// cannot be messaged by it.
type Superior struct {
	FullName   string `json:"fullName"`
	PersonCode string `json:"personCode"`
	Linked     bool   `json:"linked"`
	Role       string `json:"role"` // head | owner
}

// Department names a department.
type Department struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Departments lists the departments in use.
func (c *Client) Departments(ctx context.Context) ([]Department, error) {
	var out struct {
		Items []Department `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/phong-ban", "", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// TeamMember is one person's numbers in a team summary. Numbers only — the
// CRM sends no task titles here, and private tasks are not counted at all.
type TeamMember struct {
	FullName           string `json:"fullName"`
	PersonCode         string `json:"personCode"`
	Linked             bool   `json:"linked"`
	TodayCount         int    `json:"todayCount"`
	DoneToday          int    `json:"doneToday"`
	OverdueCount       int    `json:"overdueCount"`
	NeedsDecisionCount int    `json:"needsDecisionCount"`
	OverLimit          bool   `json:"overLimit"`
	ZeroDoneStreak     int    `json:"zeroDoneStreak"`
	PlannedInRange     int    `json:"plannedInRange"`
	DoneInRange        int    `json:"doneInRange"`
}

// TeamDigest is a department's work in numbers, for whoever leads it.
type TeamDigest struct {
	Date  string `json:"date"`
	Range struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"range"`
	// Department is nil when the summary covers the whole organisation.
	Department *Department  `json:"department"`
	Members    []TeamMember `json:"members"`
	Totals     struct {
		MemberCount        int `json:"memberCount"`
		TodayCount         int `json:"todayCount"`
		DoneToday          int `json:"doneToday"`
		OverdueCount       int `json:"overdueCount"`
		NeedsDecisionCount int `json:"needsDecisionCount"`
		PlannedInRange     int `json:"plannedInRange"`
		DoneInRange        int `json:"doneInRange"`
		OverLimitCount     int `json:"overLimitCount"`
		ZeroDoneCount      int `json:"zeroDoneCount"`
	} `json:"totals"`
}

// DigestTeam reads a department's numbers as the acting person. The CRM
// decides whether they lead anybody; somebody who does not is refused.
func (c *Client) DigestTeam(ctx context.Context, actingPerson, departmentID, from, to string) (*TeamDigest, error) {
	v := url.Values{}
	if departmentID != "" {
		v.Set("departmentId", departmentID)
	}
	if from != "" {
		v.Set("from", from)
	}
	if to != "" {
		v.Set("to", to)
	}
	var d TeamDigest
	if err := c.do(ctx, http.MethodGet, "/tasks/digest/team", actingPerson, v, nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// RunningTimer is the clock a person has going.
type RunningTimer struct {
	Task            *Task     `json:"task"`
	StartedAt       time.Time `json:"startedAt"`
	LastConfirmedAt time.Time `json:"lastConfirmedAt"`
	RunningMin      int       `json:"runningMin"`
	NeedsConfirm    bool      `json:"needsConfirm"`
}

// TimerStart is the answer to starting the clock on a task. Stopped is the
// task whose clock was running until now, if there was one.
type TimerStart struct {
	Changed   bool      `json:"changed"`
	StartedAt time.Time `json:"startedAt"`
	Stopped   *struct {
		Minutes int   `json:"minutes"`
		Task    *Task `json:"task"`
	} `json:"stopped"`
	Task *Task `json:"task"`
}

// TimerStop is the answer to stopping the clock, or to logging time by hand.
type TimerStop struct {
	Changed bool  `json:"changed"`
	Minutes int   `json:"minutes"`
	Task    *Task `json:"task"`
}

// StartTimer starts the clock on a task. Only the person doing the task may;
// whatever they had running stops and is recorded.
func (c *Client) StartTimer(ctx context.Context, actingPerson, id string) (*TimerStart, error) {
	var out TimerStart
	// An empty JSON body, not none: see CompleteTask.
	err := c.doOnce(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/start", actingPerson, nil, map[string]any{}, &out, false)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// StopTimer stops whatever the acting person has running.
func (c *Client) StopTimer(ctx context.Context, actingPerson string) (*TimerStop, error) {
	var out TimerStop
	if err := c.doOnce(ctx, http.MethodPost, "/tasks/stop", actingPerson, nil, map[string]any{}, &out, false); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConfirmTimer says the acting person is still at it, which moves the point
// the CRM counts from if it later has to stop the clock itself.
func (c *Client) ConfirmTimer(ctx context.Context, actingPerson string) (*RunningTimer, error) {
	var out struct {
		Running *RunningTimer `json:"running"`
	}
	if err := c.doOnce(ctx, http.MethodPost, "/tasks/running/confirm", actingPerson, nil, map[string]any{}, &out, false); err != nil {
		return nil, err
	}
	return out.Running, nil
}

// LogTime records minutes worked on a task by hand.
//
// Adding time is the one write here that is wrong when done twice and right
// when done twice on purpose: "làm 45 phút" said again ten minutes later is
// another 45 minutes. So the request is made unique to the turn it came from
// (WithIdempotencySalt) — a retry of the same call is recorded once, the same
// words in a later message are recorded again.
func (c *Client) LogTime(ctx context.Context, actingPerson, id string, minutes int, note string) (*TimerStop, error) {
	body := map[string]any{"minutes": minutes}
	if note != "" {
		body["note"] = note
	}
	var out TimerStop
	if err := c.doOnce(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/time", actingPerson, nil, body, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

type idemSaltKey struct{}

// WithIdempotencySalt ties the idempotency key of writes made with ctx to
// salt — the id of the chat turn, in practice.
func WithIdempotencySalt(ctx context.Context, salt string) context.Context {
	return context.WithValue(ctx, idemSaltKey{}, salt)
}

func idempotencySalt(ctx context.Context) string {
	s, _ := ctx.Value(idemSaltKey{}).(string)
	return s
}
