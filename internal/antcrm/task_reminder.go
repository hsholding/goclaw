package antcrm

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// TaskReminder speaks up about people's tasks at the moments the owner chose:
//
//   - the morning, when somebody has planned nothing for the day;
//   - half an hour before a timed task falls due;
//   - mid-afternoon, pointing at what matters most;
//   - the end of the day, summing up what is left and offering to move it;
//   - and, to whoever gave a task, once it is more than a day late.
//
// It runs in code, on a clock, without a model turn: reading a list and
// deciding whether a time has passed is not something to spend a model on,
// and the scheduled job that used to do it got it wrong often enough to
// matter.
//
// The CRM says what is due and how much it matters. This side decides when to
// speak and remembers having spoken. That memory is the same durable ledger
// the webhook receiver uses, so a restart neither repeats a nudge nor drops
// one, and a late task is named to its owner at most once a day.
type TaskReminder struct {
	Client  *Client
	Send    SendFunc
	Claim   func(ctx context.Context, key, label string) (first bool, err error)
	Release func(ctx context.Context, key string) error

	// People lists the person codes to check when the CRM cannot say who
	// has something due — see deadlinesOnly. Nil leaves that fallback off.
	People func(ctx context.Context) []string

	// EscalateTo is who hears about a person's backlog when the CRM does
	// not say who they report to. Empty means nobody is told, and that is
	// logged — a guess at somebody's manager is worse than a gap.
	EscalateTo string

	// Lead is how far ahead of a deadline to nudge.
	Lead time.Duration
	// Every is how often to look.
	Every time.Duration
	// Afternoon and Evening are the two fixed marks, as minutes past
	// midnight in company time.
	Afternoon, Evening int
	// WeeklyDay and WeeklyAt are when a team's week is summed up for whoever
	// leads it.
	WeeklyDay time.Weekday
	WeeklyAt  int
	// Window is how long after a mark it may still be delivered. A gateway
	// that was down at 14:00 should catch up at 14:20, not at 19:00.
	Window time.Duration

	// MorningPlan, when set, asks people for the day's plan each morning.
	// Nil leaves it off.
	MorningPlan *MorningPlan

	now           func() time.Time
	lastWarn      time.Time
	lastNoManager time.Time
}

const (
	defaultAfternoon  = 14 * 60
	defaultEvening    = 17*60 + 30
	defaultMarkWindow = time.Hour
	// taskListMax bounds how many tasks one message names. Past this a
	// nudge turns into a list nobody reads.
	taskListMax = 5
)

func NewTaskReminder(c *Client, send SendFunc, claim func(context.Context, string, string) (bool, error)) *TaskReminder {
	return &TaskReminder{
		Client: c, Send: send, Claim: claim,
		Lead: defaultLead, Every: defaultEvery,
		Afternoon: defaultAfternoon, Evening: defaultEvening, Window: defaultMarkWindow,
		WeeklyDay: time.Monday, WeeklyAt: 8*60 + 30,
		now: time.Now,
	}
}

// Run looks at the task list until ctx is done.
func (r *TaskReminder) Run(ctx context.Context) {
	if r.Client == nil || r.Send == nil || r.Claim == nil {
		slog.Info("antcrm task reminder: not configured, task nudges are off")
		return
	}
	slog.Info("antcrm task reminder started", "lead", r.Lead, "every", r.Every,
		"afternoon", clockOf(r.Afternoon), "evening", clockOf(r.Evening))
	t := time.NewTicker(r.Every)
	defer t.Stop()
	for {
		r.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep does one pass. Exported so a test can run it at a chosen time.
func (r *TaskReminder) Sweep(ctx context.Context) {
	now := r.now().In(Zone)
	all, err := r.Client.DigestPeople(ctx)
	if err != nil {
		// Said once an hour, not every five minutes: the CRM being
		// unreachable, or not having this endpoint yet, is one fact.
		if now.Sub(r.lastWarn) >= time.Hour {
			r.lastWarn = now
			slog.Warn("antcrm task reminder: cannot read the day's flags; only deadline nudges until this works", "error", err)
		}
		r.deadlinesOnly(ctx, now)
		return
	}
	date := now.Format("2006-01-02")
	if all.Date != "" && all.Date != date {
		// The CRM and this gateway disagree about what day it is. Nudging
		// across that would be about the wrong day's work.
		slog.Warn("antcrm task reminder: the CRM's date differs from ours, skipping", "crm", all.Date, "ours", date)
		return
	}
	minute := now.Hour()*60 + now.Minute()
	inWindow := func(mark int) bool {
		return minute >= mark && minute < mark+int(r.Window.Minutes())
	}
	planMark, havePlanMark := parseClock(all.PlanDeadline)

	for _, p := range all.People {
		if p.PersonCode == "" {
			continue
		}
		var digest *TaskDigest
		// One read per person per pass at most, and none for somebody with
		// nothing to say to.
		load := func() *TaskDigest {
			if digest == nil {
				d, err := r.Client.Digest(ctx, p.PersonCode, date)
				if err != nil {
					if !IsCode(err, CodeActorNotLinked) && !IsCode(err, CodeForbiddenActor) {
						slog.Warn("antcrm task reminder: cannot read a person's day", "person", p.PersonCode, "error", err)
					}
					digest = &TaskDigest{}
				} else {
					digest = d
				}
			}
			return digest
		}

		// Today's list is read too: a timed task whose hour has just come
		// moves out of "due soon" and into today's, marked overdue, and the
		// nudge at the deadline itself has to find it there.
		if p.DueSoonCount > 0 || p.TodayCount > 0 {
			r.dueSoon(ctx, p.PersonCode, load(), now)
		}
		r.morningPlan(ctx, p, now, date, inWindow)
		// A clock left running for four hours: ask whether they are still
		// at it. Asked from here rather than from the CRM's event, so one
		// lost delivery does not cost somebody their afternoon's hours.
		if p.NeedsConfirm {
			r.stillWorking(ctx, p.PersonCode, load())
		}
		// Whoever gave a task hears that it is late whenever that becomes
		// true — the owner runs the company every day, at every hour.
		if p.AssignedOverdueCount > 0 {
			r.givenLate(ctx, p.PersonCode, load())
		}
		if !all.Workday {
			// Which days count as working days is set in Ant CRM, not here.
			// On a day it calls off, the three daily messages are not sent;
			// tick all seven days there and they run all week.
			continue
		}
		// A backlog past the limit is reported to their manager when it
		// crosses, once — and again only after it has gone back under.
		r.overLimit(ctx, p)
		if p.ZeroDoneStreak >= 1 && havePlanMark && inWindow(planMark) {
			r.zeroDone(ctx, p, date)
		}
		if p.NoPlanToday && havePlanMark && inWindow(planMark) {
			r.once(ctx, fmt.Sprintf("task:noplan:%s:%s", p.PersonCode, date), "task_no_plan", p.PersonCode, func() string {
				return composeNoPlan(p)
			})
		}
		if inWindow(r.Afternoon) && p.TodayCount+p.OverdueCount > 0 {
			r.afternoon(ctx, p.PersonCode, date, load())
		}
		if now.Weekday() == r.WeeklyDay && inWindow(r.WeeklyAt) {
			r.weekly(ctx, p.PersonCode, now)
		}
		if inWindow(r.Evening) && p.TodayCount+p.OverdueCount > 0 {
			r.evening(ctx, p.PersonCode, date, load())
		}
	}
	r.morningPlanReport(ctx, all.People, now, date, inWindow)
}

// deadlinesOnly is what is left when the CRM's day summary cannot be read —
// it is not deployed yet, or it is down. A task somebody put a time on is a
// promise to be reminded, and that promise should not wait on a summary
// endpoint: the plain task listing is enough to keep it. The morning,
// afternoon and evening messages need the summary and are simply not sent.
func (r *TaskReminder) deadlinesOnly(ctx context.Context, now time.Time) {
	if r.People == nil {
		return
	}
	for _, person := range r.People(ctx) {
		page, err := r.Client.ListTasks(ctx, person, TaskQuery{
			Scope: "me", Status: "open", From: now.Add(-r.Every), To: now.Add(r.Lead), Limit: 20,
		})
		if err != nil {
			// Somebody the CRM does not serve is an expected state.
			if !IsCode(err, CodeActorNotLinked) && !IsCode(err, CodeForbiddenActor) {
				slog.Warn("antcrm task reminder: cannot read a person's tasks", "person", person, "error", err)
			}
			continue
		}
		var timed []Task
		for _, t := range page.Items {
			if t.HasTime {
				timed = append(timed, t)
			}
		}
		r.dueSoon(ctx, person, &TaskDigest{DueSoon: timed}, now)
	}
}

// dueSoon nudges twice for each timed deadline: once ahead of it, and once
// when the hour itself comes, marked important. The deadline is part of
// each key, so moving a task earns fresh nudges and leaving it alone never
// repeats one.
func (r *TaskReminder) dueSoon(ctx context.Context, person string, d *TaskDigest, now time.Time) {
	seen := map[string]bool{}
	for _, t := range append(append([]Task{}, d.DueSoon...), d.Today...) {
		if t.DueAt == nil || !t.HasTime || t.Closed() || seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		left := t.DueAt.Sub(now)
		if left <= 0 && left > -r.Every {
			r.once(ctx, fmt.Sprintf("task:duenow:%s:%d", t.ID, t.DueAt.Unix()), "task_due_now", person, func() string {
				var b strings.Builder
				fmt.Fprintf(&b, "🔴 **QUAN TRỌNG — ĐẾN HẠN** việc %s (%s)", taskLabel(t), t.DueAt.In(Zone).Format("15:04"))
				if t.AssignedBy != nil && t.AssignedBy.FullName != "" {
					fmt.Fprintf(&b, "\n{small}%s giao{/small}", Clean(t.AssignedBy.FullName, maxNameLen))
				}
				b.WriteString("\n{small}Xong thì nhắn em \"việc " + taskNo(t) + " xong\"; cần thêm thời gian thì nhắn em dời hạn.{/small}")
				return b.String()
			})
			continue
		}
		if left > r.Lead || left <= 0 {
			continue
		}
		r.once(ctx, fmt.Sprintf("task:due:%s:%d", t.ID, t.DueAt.Unix()), "task_due_soon", person, func() string {
			var b strings.Builder
			if mins := int(left.Round(time.Minute).Minutes()); mins > 0 {
				fmt.Fprintf(&b, "⏰ **%d phút nữa** tới hạn việc %s", mins, taskLabel(t))
			} else {
				fmt.Fprintf(&b, "⏰ **Đến hạn** việc %s", taskLabel(t))
			}
			fmt.Fprintf(&b, " (%s)", t.DueAt.In(Zone).Format("15:04"))
			if t.AssignedBy != nil && t.AssignedBy.FullName != "" {
				fmt.Fprintf(&b, "\n{small}%s giao{/small}", Clean(t.AssignedBy.FullName, maxNameLen))
			}
			b.WriteString("\n{small}Xong thì nhắn em \"việc " + taskNo(t) + " xong\"; cần thêm thời gian thì nhắn em dời hạn.{/small}")
			return b.String()
		})
	}
}

// afternoon points at what matters most, in the CRM's own order.
func (r *TaskReminder) afternoon(ctx context.Context, person, date string, d *TaskDigest) {
	// Late tasks from earlier days are named here, and each only once a
	// day; today's are named regardless — they are the afternoon's work.
	top := append([]Task{}, d.Today...)
	for _, t := range d.Overdue {
		if r.claimLate(ctx, t, date) {
			top = append(top, t)
		}
	}
	top = byPriority(top)
	if len(top) == 0 {
		return
	}
	r.once(ctx, fmt.Sprintf("task:afternoon:%s:%s", person, date), "task_afternoon", person, func() string {
		var b strings.Builder
		b.WriteString("🎯 **Việc nên ưu tiên chiều nay**")
		writeTaskLines(&b, top)
		return b.String()
	})
}

// evening sums the day up and asks what happens to each thing left over.
//
// A task that has only just slipped is offered the easy answers. One the CRM
// marks as needing a decision — carried two days, or moved once and late
// again — is not: moving it to tomorrow a third time is how a task lives on a
// list for a month. For those the person has to pick: do it now, give it a
// real date, or drop it and say why.
func (r *TaskReminder) evening(ctx context.Context, person, date string, d *TaskDigest) {
	if len(d.Today)+len(d.Overdue) == 0 {
		return
	}
	var decide, older []Task
	for _, t := range d.Overdue {
		if t.NeedsDecision {
			decide = append(decide, t)
		} else {
			older = append(older, t)
		}
	}
	// Decided before claiming the message: which older late tasks have not
	// been named yet today. A task needing a decision is always named.
	var unnamed []Task
	for _, t := range older {
		if r.claimLate(ctx, t, date) {
			unnamed = append(unnamed, t)
		}
	}
	r.once(ctx, fmt.Sprintf("task:evening:%s:%s", person, date), "task_evening", person, func() string {
		var b strings.Builder
		b.WriteString("📋 **Tổng kết cuối ngày**")
		if d.DoneToday > 0 {
			fmt.Fprintf(&b, "\n{green}Đã xong %d việc.{/green}", d.DoneToday)
		}
		if len(d.Today) > 0 {
			fmt.Fprintf(&b, "\nCòn **%d việc** của hôm nay chưa xong. Mỗi việc anh/chị cho em biết: xong, dời sang mai, hay bỏ:", len(d.Today))
			writeTaskLines(&b, byPriority(d.Today))
		}
		if len(decide) > 0 {
			fmt.Fprintf(&b, "\n{red}⚠️ **%d việc phải quyết hôm nay**{/red} (đã tồn từ 2 ngày, hoặc đã dời rồi lại trễ):", len(decide))
			writeTaskLines(&b, byPriority(decide))
			b.WriteString("\nNhững việc này em không dời tiếp sang mai được. Với từng việc, anh/chị chọn: **làm ngay**, **hẹn một ngày cụ thể**, hoặc **bỏ kèm lý do**.")
		}
		if len(unnamed) > 0 {
			fmt.Fprintf(&b, "\nViệc trễ từ trước:")
			writeTaskLines(&b, byPriority(unnamed))
		}
		if rest := len(older) - len(unnamed); rest > 0 {
			fmt.Fprintf(&b, "\n{small}Và %d việc trễ từ trước em đã nhắc hôm nay.{/small}", rest)
		}
		b.WriteString("\n{small}Nhắn em theo số việc, ví dụ \"việc 128 xong\", \"dời việc 129 sang mai\", \"bỏ việc 130 vì khách huỷ\".{/small}")
		return b.String()
	})
}

// stillWorking asks somebody whose clock has run four hours whether they are
// still at the task. The last confirmation is part of the key: answer "còn
// làm" and the next four hours earn a fresh question.
func (r *TaskReminder) stillWorking(ctx context.Context, person string, d *TaskDigest) {
	run := d.Running
	if run == nil || !run.NeedsConfirm || run.Task == nil {
		return
	}
	key := fmt.Sprintf("task:confirm:%s:%d", run.Task.ID, run.LastConfirmedAt.Unix())
	r.once(ctx, key, "task_timer_confirm", person, func() string {
		label := "việc đang chạy"
		if run.Task.Title != "" || run.Task.No > 0 {
			label = "việc " + taskLabel(*run.Task)
		}
		return fmt.Sprintf("⏱ Đồng hồ %s đã chạy **%s**. Anh/chị còn đang làm không?\n"+
			"Nhắn em \"còn làm\" để tính tiếp, hoặc \"dừng\" để chốt giờ.\n"+
			"{small}Không trả lời thì 23:59 đồng hồ tự dừng và chỉ tính tới 4 tiếng sau lần xác nhận cuối.{/small}",
			label, hoursMinutes(run.RunningMin))
	})
}

// weekly sums up last week for whoever leads a team. Who leads one is the
// CRM's call: everybody is asked for as themselves, and a person who leads
// nobody is refused there and skipped here.
func (r *TaskReminder) weekly(ctx context.Context, person string, now time.Time) {
	// Last week: the Monday before this one, through Sunday.
	back := (int(now.Weekday()) + 6) % 7 // days since this week's Monday
	monday := now.AddDate(0, 0, -back-7)
	from, to := monday.Format("2006-01-02"), monday.AddDate(0, 0, 6).Format("2006-01-02")

	key := fmt.Sprintf("task:weekly:%s:%s", person, from)
	first, err := r.Claim(ctx, key, "task_weekly")
	if err != nil || !first {
		return
	}
	team, err := r.Client.DigestTeam(ctx, person, "", from, to)
	if err != nil {
		// Not a lead, or not served by the CRM: nothing to send, and the
		// claim stays so the question is not asked again every five minutes.
		if !IsCode(err, CodeForbiddenActor) && !IsCode(err, CodeActorNotLinked) {
			slog.Warn("antcrm task reminder: cannot read the team's week", "person", person, "error", err)
			r.giveBack(ctx, key)
		}
		return
	}
	if len(team.Members) == 0 || team.Totals.PlannedInRange+team.Totals.OverdueCount == 0 {
		return
	}
	if err := r.Send(ctx, person, composeWeekly(team, monday)); err != nil {
		slog.Warn("antcrm task reminder: could not send the weekly report", "person", person, "error", err)
		r.giveBack(ctx, key)
		return
	}
	slog.Info("antcrm task reminder: nudged", "person", person, "kind", "task_weekly")
}

// composeWeekly writes a team's week as numbers a manager can act on: how
// much was planned and done, then the people, those with the most left first.
func composeWeekly(team *TeamDigest, monday time.Time) string {
	var b strings.Builder
	scope := "toàn công ty"
	if team.Department != nil && team.Department.Name != "" {
		scope = Clean(team.Department.Name, maxNameLen)
	}
	fmt.Fprintf(&b, "📊 **Báo cáo công việc tuần %s–%s** · %s",
		monday.Format("02/01"), monday.AddDate(0, 0, 6).Format("02/01"), scope)
	t := team.Totals
	fmt.Fprintf(&b, "\nKế hoạch **%d việc**, xong **%d**", t.PlannedInRange, t.DoneInRange)
	if t.PlannedInRange > 0 {
		fmt.Fprintf(&b, " (%d%%)", t.DoneInRange*100/t.PlannedInRange)
	}
	if t.OverdueCount > 0 {
		fmt.Fprintf(&b, " · đang tồn {red}%d việc{/red}", t.OverdueCount)
		if t.NeedsDecisionCount > 0 {
			fmt.Fprintf(&b, ", %d việc cần quyết", t.NeedsDecisionCount)
		}
	}
	members := append([]TeamMember{}, team.Members...)
	// Most left over first: that is who the manager needs to look at.
	for i := 1; i < len(members); i++ {
		for j := i; j > 0 && members[j].OverdueCount > members[j-1].OverdueCount; j-- {
			members[j], members[j-1] = members[j-1], members[j]
		}
	}
	for i, m := range members {
		if i == 12 {
			fmt.Fprintf(&b, "\n{small}… và %d người nữa.{/small}", len(members)-12)
			break
		}
		if m.PlannedInRange+m.OverdueCount == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n• **%s**: xong %d/%d", Clean(m.FullName, maxNameLen), m.DoneInRange, m.PlannedInRange)
		if m.OverdueCount > 0 {
			fmt.Fprintf(&b, " · tồn %d", m.OverdueCount)
		}
		if m.OverLimit {
			b.WriteString(" · {red}chạm trần việc tồn{/red}")
		}
		if m.ZeroDoneStreak >= 2 {
			fmt.Fprintf(&b, " · %d ngày liền không xong việc nào", m.ZeroDoneStreak)
		}
	}
	return b.String()
}

// hoursMinutes writes a duration the way people say it.
func hoursMinutes(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%d phút", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d tiếng", minutes/60)
	}
	return fmt.Sprintf("%d tiếng %d phút", minutes/60, minutes%60)
}

// overLimit tells a person's manager that their backlog has reached the
// limit, at which point the CRM stops them filing new work of their own.
func (r *TaskReminder) overLimit(ctx context.Context, p PersonFlags) {
	key := "task:overlimit:" + p.PersonCode
	if !p.OverLimit {
		// Back under: forget it, so the next time it crosses is reported.
		r.giveBack(ctx, key)
		return
	}
	to := r.managerOf(p)
	if to == "" {
		return
	}
	r.once(ctx, key, "task_over_limit", to, func() string {
		return fmt.Sprintf("⚠️ **%s** đang tồn **%d việc trễ**, đã chạm trần việc tồn. Từ giờ %s không tự thêm việc mới được cho tới khi xử bớt; việc cấp trên giao vẫn nhận bình thường.",
			personLabel(p), p.OverdueCount, personLabel(p))
	})
}

// zeroDone follows up a working day on which somebody had work and finished
// none. After one such day the person is asked, privately. After two in a
// row their manager is told as well.
func (r *TaskReminder) zeroDone(ctx context.Context, p PersonFlags, date string) {
	r.once(ctx, fmt.Sprintf("task:zerodone:%s:%s", p.PersonCode, date), "task_zero_done", p.PersonCode, func() string {
		if p.ZeroDoneStreak >= 2 {
			return fmt.Sprintf("📌 Đã **%d ngày làm việc liên tiếp** anh/chị có việc nhưng chưa đánh dấu xong việc nào. Có gì đang vướng không ạ? Nhắn em để em ghi lại hoặc sắp lại việc.", p.ZeroDoneStreak)
		}
		return "📌 Hôm qua anh/chị có việc nhưng chưa đánh dấu xong việc nào. Việc đã làm rồi mà quên tick thì nhắn em số việc; còn đang vướng thì nói em biết vướng ở đâu."
	})
	if p.ZeroDoneStreak < 2 {
		return
	}
	to := r.managerOf(p)
	if to == "" {
		return
	}
	r.once(ctx, fmt.Sprintf("task:zerodone:mgr:%s:%s", p.PersonCode, date), "task_zero_done_manager", to, func() string {
		return fmt.Sprintf("📌 **%s** đã **%d ngày làm việc liên tiếp** có việc nhưng không xong việc nào.", personLabel(p), p.ZeroDoneStreak)
	})
}

// managerOf is who to tell about a person's backlog: whoever the CRM says
// they report to, else the configured fallback. Nobody is told about
// themselves.
func (r *TaskReminder) managerOf(p PersonFlags) string {
	to := r.EscalateTo
	if p.Manager != nil && p.Manager.PersonCode != "" {
		to = p.Manager.PersonCode
	}
	// The chain above the person, nearest first. The first one this bot can
	// actually reach is told: a department head who is not linked does not
	// swallow the report, it goes on up to the next.
	for _, sup := range p.ReportsTo {
		if sup.Linked && sup.PersonCode != "" && !strings.EqualFold(sup.PersonCode, p.PersonCode) {
			to = sup.PersonCode
			break
		}
	}
	if to == "" {
		now := r.now()
		if now.Sub(r.lastNoManager) >= 6*time.Hour {
			r.lastNoManager = now
			slog.Warn("antcrm task reminder: nobody to report a backlog to — the CRM names no manager and no fallback is set",
				"person", p.PersonCode)
		}
		return ""
	}
	if strings.EqualFold(to, p.PersonCode) {
		return ""
	}
	return to
}

func personLabel(p PersonFlags) string {
	if n := Clean(p.FullName, maxNameLen); n != "" {
		return n
	}
	return p.PersonCode
}

// givenLate tells whoever gave a task that it is more than a day late. Once
// per task and deadline: they need to know, not to be told daily.
func (r *TaskReminder) givenLate(ctx context.Context, person string, d *TaskDigest) {
	var lines []string
	var keys []string
	for _, item := range d.AssignedOverdue {
		t := item.Task
		due := int64(0)
		if t.DueAt != nil {
			due = t.DueAt.Unix()
		}
		key := fmt.Sprintf("task:givenlate:%s:%d", t.ID, due)
		first, err := r.Claim(ctx, key, "task_given_late")
		if err != nil || !first {
			continue
		}
		keys = append(keys, key)
		who := "người nhận"
		if t.Assignee != nil && t.Assignee.FullName != "" {
			who = Clean(t.Assignee.FullName, maxNameLen)
		}
		lines = append(lines, fmt.Sprintf("• %s — %s, {red}trễ %d ngày{/red}", taskLabel(t), who, max(item.OverdueDays, 1)))
	}
	if len(lines) == 0 {
		return
	}
	text := "⚠️ **Việc anh/chị giao đang trễ hạn**\n" + strings.Join(lines, "\n")
	if err := r.Send(ctx, person, text); err != nil {
		slog.Warn("antcrm task reminder: could not reach the giver", "person", person, "error", err)
		r.giveBack(ctx, keys...)
		return
	}
	slog.Info("antcrm task reminder: told the giver", "person", person, "tasks", len(lines))
}

// claimLate records that a late task is being named to its owner today, and
// reports whether this is the first time today.
func (r *TaskReminder) claimLate(ctx context.Context, t Task, date string) bool {
	first, err := r.Claim(ctx, fmt.Sprintf("task:late:%s:%s", t.ID, date), "task_late")
	return err == nil && first
}

// once sends a message unless it has been sent before. The text is built only
// when it is going out.
func (r *TaskReminder) once(ctx context.Context, key, label, person string, text func() string) {
	first, err := r.Claim(ctx, key, label)
	if err != nil {
		slog.Warn("antcrm task reminder: cannot record the nudge, skipping to avoid a repeat", "key", key, "error", err)
		return
	}
	if !first {
		return
	}
	if err := r.Send(ctx, person, text()); err != nil {
		slog.Warn("antcrm task reminder: could not reach the person", "person", person, "kind", label, "error", err)
		r.giveBack(ctx, key)
		return
	}
	slog.Info("antcrm task reminder: nudged", "person", person, "kind", label)
}

func (r *TaskReminder) giveBack(ctx context.Context, keys ...string) {
	if r.Release == nil {
		return
	}
	for _, key := range keys {
		if err := r.Release(ctx, key); err != nil {
			slog.Warn("antcrm task reminder: could not give the claim back", "key", key, "error", err)
		}
	}
}

func composeNoPlan(p PersonFlags) string {
	var b strings.Builder
	b.WriteString("📝 Anh/chị **chưa lên việc cho hôm nay**.")
	b.WriteString("\nNhắn em việc cần làm là em ghi ngay, ví dụ \"hôm nay soạn báo giá căn 2PN trước 16h\".")
	if p.OverdueCount > 0 {
		fmt.Fprintf(&b, "\n{small}Đang có %d việc trễ từ trước — nhắn /viectre để xem.{/small}", p.OverdueCount)
	}
	return b.String()
}

// writeTaskLines lists tasks one per line, capped, saying how many were
// left off rather than pretending the list is whole.
func writeTaskLines(b *strings.Builder, tasks []Task) {
	for i, t := range tasks {
		if i == taskListMax {
			fmt.Fprintf(b, "\n{small}… và %d việc nữa — nhắn /viec để xem đủ.{/small}", len(tasks)-taskListMax)
			return
		}
		fmt.Fprintf(b, "\n• %s", taskLabel(t))
		switch {
		case t.OverdueDays > 0 && t.RescheduleCount > 0:
			fmt.Fprintf(b, " — {red}trễ %d ngày · đã dời %d lần{/red}", t.OverdueDays, t.RescheduleCount)
		case t.OverdueDays > 0:
			fmt.Fprintf(b, " — {red}trễ %d ngày{/red}", t.OverdueDays)
		case t.Overdue && t.DueAt != nil && t.HasTime:
			fmt.Fprintf(b, " — {red}quá hạn từ %s{/red}", t.DueAt.In(Zone).Format("15:04"))
		case t.DueAt != nil && t.HasTime:
			fmt.Fprintf(b, " — hạn %s", t.DueAt.In(Zone).Format("15:04"))
		}
	}
}

// byPriority orders tasks by the CRM's score, highest first. The CRM already
// sorts each list; this only merges two of them without reranking either.
func byPriority(tasks []Task) []Task {
	out := append([]Task{}, tasks...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].PriorityScore > out[j-1].PriorityScore; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func taskNo(t Task) string {
	if t.No > 0 {
		return fmt.Sprintf("%d", t.No)
	}
	return "này"
}

// parseClock reads "09:00" as minutes past midnight.
func parseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func clockOf(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }

// MorningPlan is the daily-plan rule anh Pháp asked for and the owner chose
// on 04/12/2026 ("cách C"): each listed person is asked for the day's plan at
// At; at ReportAt the boss gets everyone's plan from Ant CRM, and whoever has
// nothing planned by then is reminded once. It runs Monday to Saturday from
// From to Until; on AskOn the owner and the boss are asked whether to keep it.
type MorningPlan struct {
	At       int      // minutes past midnight, company time
	ReportAt int      // the plan deadline: the boss's report and the reminders
	From     string   // first day it runs, YYYY-MM-DD; empty means already on
	Until    string   // last day it runs, YYYY-MM-DD
	AskOn    string   // the day the owner and the boss are asked whether to keep it
	Boss     string   // person code who receives everyone's plans
	People   []string // person codes the rule applies to
	Owner    string   // person code asked on AskOn, with the boss
}

func (m *MorningPlan) on(now time.Time, date string) bool {
	return m != nil && now.Weekday() != time.Sunday && date >= m.From && date <= m.Until
}

func (m *MorningPlan) covers(person string) bool {
	for _, code := range m.People {
		if strings.EqualFold(code, person) {
			return true
		}
	}
	return false
}

// morningPlan asks one listed person for the day's plan, once.
func (r *TaskReminder) morningPlan(ctx context.Context, p PersonFlags, now time.Time, date string, inWindow func(int) bool) {
	m := r.MorningPlan
	if !m.on(now, date) || !inWindow(m.At) || !m.covers(p.PersonCode) {
		return
	}
	r.once(ctx, fmt.Sprintf("task:morningplan:%s:%s", p.PersonCode, date), "task_morning_plan", p.PersonCode, func() string {
		return composeMorningPlan(p, clockOf(m.ReportAt))
	})
}

func composeMorningPlan(p PersonFlags, deadline string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "☀️ Chào buổi sáng! Anh/chị nhắn em **kế hoạch làm việc hôm nay** trước **%s** nhé, em ghi lên Ant CRM và tổng hợp gửi anh Pháp.", deadline)
	b.WriteString("\nVí dụ: \"9h gọi lại khách A, 14h đưa khách B xem nhà mẫu, 16h gửi báo giá căn 2PN\".")
	if p.OverdueCount > 0 {
		fmt.Fprintf(&b, "\n{small}Đang có %d việc trễ từ trước — nhắn /viectre để xem.{/small}", p.OverdueCount)
	}
	return b.String()
}

// morningPlanReport, at the plan deadline, gives the boss everyone's plan
// and reminds whoever has none; on AskOn it asks the owner and the boss
// whether the rule goes on.
func (r *TaskReminder) morningPlanReport(ctx context.Context, people []PersonFlags, now time.Time, date string, inWindow func(int) bool) {
	m := r.MorningPlan
	if m == nil {
		return
	}
	if date == m.AskOn && inWindow(8*60) {
		for _, who := range []string{m.Owner, m.Boss} {
			if who == "" {
				continue
			}
			r.once(ctx, "task:morningplan:ask:"+who+":"+date, "task_morning_plan_ask", who, func() string {
				return "🗳️ **Hết 7 ngày áp dụng** nội quy gửi kế hoạch làm việc trước " + clockOf(m.ReportAt) +
					" (" + fmt.Sprint(len(m.People)) + " người, từ " + ddmm(m.From) + " đến " + ddmm(m.Until) + ").\n" +
					"Anh muốn **áp dụng tiếp** hay **dừng**? Anh trả lời em, em ghi vào danh sách chờ duyệt để anh Thành quyết." +
					"\n{small}Từ hôm nay lịch đã tự dừng cho tới khi được bật lại.{/small}"
			})
		}
	}
	if !m.on(now, date) || m.Boss == "" || len(m.People) == 0 || !inWindow(m.ReportAt) {
		return
	}
	names := map[string]string{}
	for _, p := range people {
		names[strings.ToUpper(p.PersonCode)] = p.FullName
	}
	type plan struct {
		code, name string
		today      []Task
		err        error
	}
	plans := make([]plan, 0, len(m.People))
	for _, code := range m.People {
		name := names[strings.ToUpper(code)]
		if name == "" {
			name = code
		}
		pl := plan{code: code, name: Clean(name, maxNameLen)}
		if d, err := r.Client.Digest(ctx, code, date); err != nil {
			pl.err = err
		} else {
			pl.today = d.Today
		}
		plans = append(plans, pl)
	}
	r.once(ctx, "task:morningplan:report:"+date, "task_morning_plan_report", m.Boss, func() string {
		var b strings.Builder
		missing := 0
		for _, pl := range plans {
			if pl.err == nil && len(pl.today) == 0 {
				missing++
			}
		}
		fmt.Fprintf(&b, "📋 **Kế hoạch làm việc hôm nay** (%s) — %d/%d người đã gửi", now.Format("02/01"), len(plans)-missing, len(plans))
		for _, pl := range plans {
			fmt.Fprintf(&b, "\n\n**%s**", pl.name)
			switch {
			case pl.err != nil:
				b.WriteString("\n{small}Em chưa đọc được sổ việc của người này.{/small}")
			case len(pl.today) == 0:
				b.WriteString("\n{red}Chưa gửi kế hoạch — em đã nhắc riêng{/red}")
			default:
				writeTaskLines(&b, byPriority(pl.today))
			}
		}
		return b.String()
	})
	for _, pl := range plans {
		if pl.err != nil || len(pl.today) > 0 || strings.EqualFold(pl.code, m.Boss) {
			continue
		}
		r.once(ctx, fmt.Sprintf("task:morningplan:late:%s:%s", pl.code, date), "task_morning_plan_late", pl.code, func() string {
			return "⏰ Anh/chị **chưa gửi kế hoạch làm việc hôm nay** (hạn " + clockOf(m.ReportAt) + ").\n" +
				"Nhắn em ngay các việc trong ngày, em ghi lên Ant CRM và báo anh Pháp."
		})
	}
}

// ddmm turns YYYY-MM-DD into dd/mm, and leaves anything else as it is.
func ddmm(date string) string {
	if len(date) != len("2006-01-02") {
		return date
	}
	return date[8:10] + "/" + date[5:7]
}
