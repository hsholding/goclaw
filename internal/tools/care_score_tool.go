package tools

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/carescore"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// CareScoreToolName answers "điểm của em" and the managers' "bảng điểm".
const CareScoreToolName = "care_score"

// careScoreMaxAge is how old a kept score may be before it is worked out
// again for a question. The scheduler refreshes today's every two hours from
// 08:00, so a question rarely waits for a pass.
const careScoreMaxAge = 3 * time.Hour

// CareScoreDeps wires the tool to the scorer.
type CareScoreDeps struct {
	Scorer *carescore.Scorer
	// Leaders are the HS codes who see everybody's score, besides the owner
	// levels — the same people who run the rotations.
	Leaders []string
}

// CareScoreTool shows customer-care scores. A salesperson sees their own;
// the owner and the leaders see everybody's. The scores are worked out in
// code: the tool reports them, the model must not adjust them.
type CareScoreTool struct{ deps CareScoreDeps }

func NewCareScoreTool(deps CareScoreDeps) *CareScoreTool { return &CareScoreTool{deps: deps} }

func (t *CareScoreTool) Name() string { return CareScoreToolName }

func (t *CareScoreTool) Description() string {
	return "Customer-care scores of the salespeople on Ant CRM (a trial since 26/11/2026: shown, not yet used to share out numbers). " +
		"Use it when someone asks for their care score (\"điểm của em\", \"điểm chăm khách\"), which of their customers are overdue " +
		"for care, or — owner and leaders — the team table. action=mine: the caller's own score, its parts, and the customers to look " +
		"after today. action=person / action=team: owner and leaders only. The system works the scores out: show them as whole " +
		"numbers (86.7 → 87), never adjust or invent one, and name tiers in plain words, not their codes."
}

func (t *CareScoreTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"mine", "person", "team"}},
			"person": map[string]any{"type": "string", "description": "For person: the salesperson's name or HS code."},
			"refresh": map[string]any{"type": "boolean", "description": "Work today's score out again now (one to two minutes). " +
				"Only when the person says they just updated the CRM; otherwise the latest score (refreshed every two hours) is used."},
		},
		"required": []string{"action"},
	}
}

func (t *CareScoreTool) manager(p *store.VerifiedPerson) bool {
	if p == nil {
		return true // a background run (the weekly table, a cron) nobody asked for
	}
	if isGrantLevel(p.Level) {
		return true
	}
	for _, c := range t.deps.Leaders {
		if strings.EqualFold(strings.TrimSpace(c), p.UserID) {
			return true
		}
	}
	return false
}

type careMetricView struct {
	Score float64 `json:"score"`
	Of    int     `json:"out_of_items"`
	OK    int     `json:"fine"`
}

type careCustomerView struct {
	No        int    `json:"no,omitempty"`
	Name      string `json:"name"`
	Stage     string `json:"stage,omitempty"`
	LastTouch string `json:"last_touched,omitempty"`
	Every     int    `json:"care_every_days,omitempty"`
	Link      string `json:"link,omitempty"`
}

type carePersonView struct {
	Name       string                     `json:"name"`
	Off        bool                       `json:"off_today,omitempty"`
	Today      *float64                   `json:"today,omitempty"`
	Discipline *float64                   `json:"today_discipline,omitempty"`
	Yesterday  *float64                   `json:"yesterday,omitempty"`
	Week       *float64                   `json:"last_7_days,omitempty"`
	PrevWeek   *float64                   `json:"previous_7_days,omitempty"`
	Parts      map[string]*careMetricView `json:"parts_today,omitempty"`
	Customers  int                        `json:"customers_held"`
	Overdue    int                        `json:"overdue_count"`
	Stuck      int                        `json:"stuck_in_new_count"`
	OverdueL   []careCustomerView         `json:"overdue,omitempty"`
	StuckL     []careCustomerView         `json:"stuck_in_new,omitempty"`
	Tier       string                     `json:"rotation_if_applied"`
}

func (t *CareScoreTool) view(ctx context.Context, day *carescore.Day, r carescore.Result, lists bool) carePersonView {
	s := t.deps.Scorer
	sum := s.Summarise(ctx, day, r.UserID)
	v := carePersonView{Name: r.Name, Off: r.Off, Customers: r.Customers, Overdue: len(r.Overdue), Stuck: len(r.Stuck)}
	f := func(x float64) *float64 { return &x }
	if r.Scored && !r.Off {
		v.Today, v.Discipline = f(r.Score), f(r.Discipline)
		v.Parts = map[string]*careMetricView{}
		add := func(name string, m carescore.Metric) {
			if m.Has() {
				v.Parts[name] = &careMetricView{Score: m.Score, Of: m.N, OK: m.OK}
			}
		}
		add("speed_on_new_numbers (weight 30)", r.Speed)
		add("on_time_care (weight 40)", r.Rhythm)
		add("notes_that_say_something (weight 15)", r.Notes)
		add("not_left_in_Moi (weight 15)", r.Stages)
		add("progress_vs_team (25% of the final score)", r.Progress)
	}
	if sum.Yesterday != nil && sum.Yesterday.Scored && !sum.Yesterday.Off {
		v.Yesterday = f(sum.Yesterday.Score)
	}
	if sum.WeekDays > 0 {
		v.Week = f(sum.Week)
	}
	if sum.PrevDays > 0 {
		v.PrevWeek = f(sum.PrevWeek)
	}
	v.Tier = strings.TrimPrefix(carescore.Tier(sum.Week, sum.WeekDays, len(r.Overdue)), "carescore.tier.")
	if lists {
		conv := func(cs []carescore.Customer) []careCustomerView {
			out := make([]careCustomerView, 0, len(cs))
			for _, c := range cs {
				cv := careCustomerView{No: c.No, Name: c.Name, Stage: c.Stage, Every: c.DueDays, Link: c.Link}
				if c.LastTouch != nil {
					cv.LastTouch = c.LastTouch.In(s.Zone).Format("15:04 02/01")
				} else {
					cv.LastTouch = "never by this person"
				}
				out = append(out, cv)
			}
			return out
		}
		v.OverdueL, v.StuckL = conv(r.Overdue), conv(r.Stuck)
	}
	return v
}

func (t *CareScoreTool) Execute(ctx context.Context, args map[string]any) *Result {
	s := t.deps.Scorer
	if s == nil {
		return ErrorResult(CareScoreToolName + ": not available on this gateway")
	}
	if err := store.CheckInternalStaff(ctx); err != nil {
		slog.Warn("security.care_score.not_staff", "sender", store.SenderIDFromContext(ctx))
		return ErrorResult("care scores are only for the company's own staff. Say so plainly; do not retry.")
	}
	caller := store.VerifiedPersonFromContext(ctx)
	action, _ := args["action"].(string)
	refresh, _ := args["refresh"].(bool)
	if action != "mine" && !t.manager(caller) {
		slog.Warn("security.care_score.denied", "caller", caller.UserID, "action", action)
		return ErrorResult("only the owner and the leaders see other people's scores. Offer the person their own score (action=mine) " +
			"instead; do not tell them anything about anybody else's.")
	}
	maxAge := careScoreMaxAge
	if refresh {
		maxAge = 0 // the scorer still reuses a score under five minutes old
	}
	day, err := s.Today(ctx, maxAge)
	if err != nil {
		return ErrorResult("the scores could not be worked out right now (" + err.Error() + "). Say so; do not make one up.")
	}

	workedOut := day.At.In(s.Zone).Format("15:04 02/01")
	out := map[string]any{
		"date":       day.Date,
		"worked_out": workedOut,
		// The scores are a snapshot. On 27/11/2026 the owner read "overdue"
		// about customers whose notes had been written after it was taken.
		"say": "Mở đầu câu trả lời bằng \"Số liệu lúc " + day.At.In(s.Zone).Format("15:04") + "\". Ghi chú, lịch hẹn hay đổi " +
			"bước sau giờ đó CHƯA được tính, nên danh sách quá hạn có thể đã cũ. Ai nói vừa cập nhật thì gọi lại với refresh=true. " +
			"Hỏi về MỘT khách cụ thể (đã ghi chú chưa, sale đã cập nhật chưa) thì dùng crm_customers action=get — nó đọc thẳng CRM.",
		"trial": "Scores are shown only; they do not yet decide who gets numbers.",
		"how_it_works": "Score = 75% discipline + 25% progress against the team. Discipline: acting on new numbers within 10 working " +
			"minutes (30), every customer looked after at the rhythm of its stage (40: Nóng daily; Ấm, Tiếp cận, Mới every 2 days; " +
			"Không liên lạc được daily until 3 tries in a week, then weekly; Lạnh weekly; Mất not needed; a customer with an appointment " +
			"booked is waiting, not overdue), notes of at least 30 characters that are not a copy of the last one (15), nobody left in " +
			"\"Mới\" over a day (15). Only what is recorded in the CRM counts — a note, a stage change or an appointment, typed there or " +
			"told to the bot.",
	}
	switch action {
	case "mine":
		if caller == nil {
			return ErrorResult("action=mine needs a person asking; use action=team.")
		}
		r, ok := resultByCode(day, caller.UserID)
		if !ok {
			return NewResult(`{"no_score":"This person is not in a rotation for marketing numbers, so they have no care score."}`)
		}
		out["person"] = t.view(ctx, day, r, true)
	case "person":
		q, _ := args["person"].(string)
		r, ok := resultByName(day, q)
		if !ok {
			names := make([]string, 0, len(day.Results))
			for _, r := range day.Results {
				names = append(names, r.Name)
			}
			return ErrorResult("no salesperson matches \"" + q + "\". Scored people: " + strings.Join(names, ", "))
		}
		out["person"] = t.view(ctx, day, r, true)
	case "team":
		views := make([]carePersonView, 0, len(day.Results))
		for _, r := range day.Results {
			views = append(views, t.view(ctx, day, r, false))
		}
		out["team"] = views
	default:
		return ErrorResult("action must be mine, person or team")
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return ErrorResult(err.Error())
	}
	return NewResult(string(raw))
}

func resultByCode(day *carescore.Day, code string) (carescore.Result, bool) {
	for _, r := range day.Results {
		if r.Code != "" && strings.EqualFold(r.Code, strings.TrimSpace(code)) {
			return r, true
		}
	}
	return carescore.Result{}, false
}

// resultByName finds one salesperson by HS code or by name: an exact name
// first, then the one name containing every word typed.
func resultByName(day *carescore.Day, q string) (carescore.Result, bool) {
	if r, ok := resultByCode(day, q); ok {
		return r, true
	}
	want := foldPersonName(q)
	if want == "" {
		return carescore.Result{}, false
	}
	var hits []carescore.Result
	for _, r := range day.Results {
		have := foldPersonName(r.Name)
		if have == want {
			return r, true
		}
		if nameContainsWords(have, want) {
			hits = append(hits, r)
		}
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	return carescore.Result{}, false
}
