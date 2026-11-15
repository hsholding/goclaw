package antcrm

import (
	"context"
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
	Overdue        bool       `json:"overdue"`
	OverdueDays    int        `json:"overdueDays"`
	CompletedAt    *time.Time `json:"completedAt"`
	URL            string     `json:"url"`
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
	var body any
	if date != "" {
		body = map[string]any{"date": date}
	}
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/done", actingPerson, body, false)
}

// ReopenTask puts a finished task back on the list.
func (c *Client) ReopenTask(ctx context.Context, actingPerson, id string) (*TaskWrite, error) {
	return c.taskWrite(ctx, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/reopen", actingPerson, nil, false)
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
