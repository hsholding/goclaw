package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// writeActions are the actions that change something in the CRM.
var writeActions = map[string]bool{
	"set_stage": true, "assign": true, "add_carer": true,
	"note": true, "schedule": true, "enter_by_phone": true, "enter": true,
	"reschedule": true,
}

func (t *CRMTool) executeWrite(ctx context.Context, person, action string, args map[string]any) *Result {
	switch action {
	case "set_stage":
		return t.setStage(ctx, person, args)
	case "assign":
		return t.assign(ctx, person, args)
	case "add_carer":
		return t.addCarer(ctx, person, args)
	case "note":
		return t.note(ctx, person, args)
	case "schedule":
		return t.schedule(ctx, person, args)
	case "enter_by_phone":
		return t.enterByPhone(ctx, person, args)
	case "enter":
		return t.enter(ctx, person, args)
	case "reschedule":
		return t.reschedule(ctx, person, args)
	}
	return ErrorResult("unknown action")
}

func (t *CRMTool) setStage(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	if id == "" {
		return ErrorResult("which customer? pass the id from a listing")
	}
	typed := asString(args["stage"])
	if typed == "" {
		return ErrorResult("which stage? name it, for example \"đã báo giá\"")
	}
	stages, err := t.deps.Client.Stages(ctx)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	// The stage is matched against the real pipeline. A stage the bot
	// invented would be rejected by the CRM anyway, but matching here lets
	// the reply name the real options.
	people := make([]DirectoryPerson, 0, len(stages))
	for _, s := range stages {
		people = append(people, DirectoryPerson{Code: s.ID, Name: s.Name})
	}
	picked, err := ResolvePerson(people, typed)
	if err != nil {
		return ErrorResult(err.Error())
	}
	res, err := t.deps.Client.SetStage(ctx, person, id, picked.Code)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	return writeReply(res, map[string]any{"stage": picked.Name})
}

func (t *CRMTool) assign(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	who := asString(args["colleague"])
	if id == "" || who == "" {
		return ErrorResult("need both the customer id and the colleague to hand it to")
	}
	userID, err := t.resolveStaff(ctx, who)
	if err != nil {
		return ErrorResult(err.Error())
	}
	previous := asString(args["previous_owner"])
	if stop := t.confirmHandover(ctx, person, args, id, "assign",
		"giao khách này cho "+who, userID, previous); stop != nil {
		return stop
	}
	res, err := t.deps.Client.Assign(ctx, person, id, userID, asString(args["reason"]), previous)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	return writeReply(res, map[string]any{"assigned_to": who})
}

func (t *CRMTool) addCarer(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	who := asString(args["colleague"])
	if id == "" || who == "" {
		return ErrorResult("need both the customer id and the colleague to add")
	}
	userID, err := t.resolveStaff(ctx, who)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if stop := t.confirmHandover(ctx, person, args, id, "add_carer",
		"thêm "+who+" vào cùng chăm khách này", userID); stop != nil {
		return stop
	}
	res, err := t.deps.Client.AddCarer(ctx, person, id, userID)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	return writeReply(res, map[string]any{"carer_added": who})
}

func (t *CRMTool) note(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	text := strings.TrimSpace(asString(args["text"]))
	if id == "" || text == "" {
		return ErrorResult("need the customer id and what to record")
	}
	if stop := t.checkNoteCustomer(ctx, person, args, id); stop != nil {
		return stop
	}
	appt := asString(args["appointment"])
	noteKey := strings.Join([]string{person, id, appt, text}, "\x1f")
	if recentNotes.seen(noteKey) {
		out, _ := json.Marshal(map[string]any{"noted": true,
			"duplicate": "these exact words were filed against this customer a moment ago — not sent a second time"})
		return SilentResult(string(out))
	}
	if err := t.deps.Client.AddNote(ctx, person, id, text, appt); err != nil {
		return ErrorResult(crmErrorText(err))
	}
	recentNotes.remember(noteKey)
	resp := map[string]any{"noted": true}
	if appt != "" {
		resp["appointment"] = appt
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTool) schedule(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	if id == "" {
		return ErrorResult("which customer? pass the id from a listing")
	}
	at, err := parseAppointmentTime(asString(args["at"]))
	if err != nil {
		return ErrorResult(err.Error())
	}
	if err := notInThePast(at); err != nil {
		return ErrorResult(err.Error())
	}
	// A customer who already has an open appointment almost never needs a
	// second one — being asked to "move 11:30 to 08:30" and booking a second
	// meeting is how this went wrong, and the salesperson was then reminded
	// twice for one call. Refusing here makes that mistake impossible rather
	// than merely discouraged.
	if existing, _ := t.openAppointmentFor(ctx, person, id); existing != nil && !asBool(args["force"]) {
		return ErrorResult(fmt.Sprintf(
			"that customer already has an appointment at %s. If this is a change of time, use action=\"reschedule\" "+
				"(it moves that one). Only book another if they genuinely need two separate meetings — then pass force=true.",
			existing.At.In(antcrm.Zone).Format("15:04 02/01")))
	}

	minutes := 0
	if m, ok := args["duration_minutes"].(float64); ok {
		minutes = int(m)
	}
	title := asString(args["title"])
	note := asString(args["text"])

	// An appointment with no title and no note is a blank row: the reminder
	// says nothing useful, and opening it in the CRM shows nothing either.
	// The model has the conversation it came from, so it is the only thing
	// that can fill this in — but a missing title is filled here rather than
	// left empty, because a nameless reminder helps nobody.
	if title == "" {
		if c, cErr := t.deps.Client.GetCustomer(ctx, person, id); cErr == nil && c != nil {
			title = appointmentTitle(asString(args["type"]), c.Name())
		}
	}

	appt, err := t.deps.Client.ScheduleAppointment(ctx, person, id, at,
		title, asString(args["type"]), minutes, note)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	resp := map[string]any{"scheduled": true, "at": at.In(antcrm.Zone).Format("15:04 02/01/2006"), "title": title}
	if appt != nil {
		resp["id"] = appt.ID
	}
	if note == "" {
		resp["note_missing"] = "No detail was recorded. Whoever opens this in the CRM will see only the time. " +
			"If the conversation said anything about what this call is for, add it with action=reschedule and text=..."
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTool) enterByPhone(ctx context.Context, person string, args map[string]any) *Result {
	phone := asString(args["phone"])
	if phone == "" {
		return ErrorResult("which phone number?")
	}
	res, err := t.deps.Client.EnterByPhone(ctx, person, phone, asString(args["name"]), "")
	if err != nil {
		// One number can belong to several customers, so the CRM refuses and
		// says which. The bot asks rather than picking one.
		if cands := antcrm.Candidates(err); len(cands) > 0 {
			var names []string
			for _, c := range cands {
				names = append(names, fmt.Sprintf("%s (%s, id %s)", c.FullName, c.Phone, c.ID))
			}
			return ErrorResult("That number matches more than one customer — ask which one, " +
				"then use action=\"enter\" with their id: " + strings.Join(names, " · "))
		}
		return ErrorResult(crmErrorText(err))
	}
	return writeReply(res, nil)
}

// appointments lists what is coming up for the person asking.
func (t *CRMTool) appointments(ctx context.Context, person string, args map[string]any) *Result {
	hours := 24
	if h, ok := args["hours"].(float64); ok && h > 0 {
		hours = int(h)
	}
	now := time.Now()
	appts, err := t.deps.Client.Appointments(ctx, person, antcrm.AppointmentQuery{
		From: now, To: now.Add(time.Duration(hours) * time.Hour), AssigneeID: "me",
	})
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	items := make([]map[string]any, 0, len(appts))
	for _, a := range appts {
		items = append(items, map[string]any{
			"id":       a.ID,
			"at":       a.At.In(antcrm.Zone).Format("15:04 02/01"),
			"customer": a.Customer.Name(),
			"phone":    a.Customer.Phone,
			"title":    a.Title,
			"status":   a.Status,
			"link":     antcrm.CustomerLink(a.Customer.ProfileURL, a.CustomerID),
		})
	}
	apptResp := map[string]any{"appointments": items, "count": len(items)}
	if hidePhones(ctx, items...) {
		apptResp["privacy"] = groupPrivacyNote
	}
	out, _ := json.Marshal(apptResp)
	return SilentResult(string(out))
}

// writeReply reports what changed. `changed: false` means the command asked
// for something that was already true — worth saying plainly so the bot does
// not announce a change that never happened.
func writeReply(res *antcrm.WriteResult, extra map[string]any) *Result {
	m := map[string]any{"changed": false}
	if res != nil {
		m["changed"] = res.Changed
		if res.Result != "" {
			m["result"] = res.Result
		}
		if res.Customer != nil {
			m["customer"] = res.Customer.Name()
			m["link"] = antcrm.CustomerLink(res.Customer.ProfileURL, res.Customer.ID)
		}
	}
	maps.Copy(m, extra)
	if !m["changed"].(bool) {
		m["note"] = "nothing changed — it was already that way. Say so rather than reporting a change."
	}
	out, _ := json.Marshal(m)
	return SilentResult(string(out))
}

// parseAppointmentTime reads a time and insists on knowing which 3pm was
// meant. A time without a zone is read as local, which is what somebody
// speaking Vietnamese in Vietnam means — but a date it cannot read at all is
// refused rather than guessed.
func parseAppointmentTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("when? give a date and time, for example 2026-11-20 15:00")
	}
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04",
		"2006-01-02T15:04",
	} {
		if ts, err := time.ParseInLocation(layout, s, antcrm.Zone); err == nil {
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf(
		"could not read %q as a time — use YYYY-MM-DD HH:MM, and say out loud which day you understood it to be", s)
}

// openAppointmentFor returns the customer's single open appointment.
//
// The bot is usually told "dời lịch khách X", not an appointment id, so the
// appointment has to be found. Two open ones means asking rather than
// picking: moving the wrong meeting is not a mistake a retry undoes.
func (t *CRMTool) openAppointmentFor(ctx context.Context, person, customerID string) (*antcrm.Appointment, error) {
	appts, err := t.deps.Client.CustomerAppointments(ctx, person, customerID)
	if err != nil {
		return nil, fmt.Errorf("%s", crmErrorText(err))
	}
	var open []antcrm.Appointment
	for _, a := range appts {
		if a.Open() {
			open = append(open, a)
		}
	}
	switch len(open) {
	case 1:
		return &open[0], nil
	case 0:
		return nil, fmt.Errorf("that customer has no appointment still open — use action=\"schedule\" to book one")
	default:
		var lines []string
		for _, a := range open {
			lines = append(lines, fmt.Sprintf("%s lúc %s (id %s)",
				a.Title, a.At.In(antcrm.Zone).Format("15:04 02/01"), a.ID))
		}
		return nil, fmt.Errorf("that customer has %d appointments open: %s — ask which one, then pass its id",
			len(open), strings.Join(lines, " · "))
	}
}

// reschedule moves an existing appointment, or closes it off.
//
// This exists because without it the model had only "schedule", so being
// asked to move 11:30 to 08:30 it booked a SECOND appointment and the
// customer ended up with two — and the salesperson would have been reminded
// twice for one meeting.
func (t *CRMTool) reschedule(ctx context.Context, person string, args map[string]any) *Result {
	apptID := asString(args["appointment"])
	if apptID == "" {
		customerID := asString(args["customer"])
		if customerID == "" {
			return ErrorResult("which appointment? pass its id, or the customer id to move their open one")
		}
		found, err := t.openAppointmentFor(ctx, person, customerID)
		if err != nil {
			return ErrorResult(err.Error())
		}
		apptID = found.ID
	}

	var at *time.Time
	if raw := asString(args["at"]); raw != "" {
		parsed, err := parseAppointmentTime(raw)
		if err != nil {
			return ErrorResult(err.Error())
		}
		// Closing an appointment off is about something that already
		// happened; only a move has to land in the future.
		if strings.TrimSpace(asString(args["status"])) == "" {
			if err := notInThePast(parsed); err != nil {
				return ErrorResult(err.Error())
			}
		}
		at = &parsed
	}
	status := strings.TrimSpace(strings.ToLower(asString(args["status"])))
	note := asString(args["text"])
	if at == nil && status == "" && note == "" {
		return ErrorResult("what changed? give a new time, or status done/cancelled, or a note")
	}

	appt, err := t.deps.Client.UpdateAppointment(ctx, person, apptID, at, status, note)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	resp := map[string]any{"rescheduled": true, "id": apptID}
	if appt != nil {
		resp["at"] = appt.At.In(antcrm.Zone).Format("15:04 02/01/2006")
		resp["status"] = appt.Status
		resp["customer"] = appt.Customer.Name()
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

// appointmentTitle names an appointment when nothing better was given, so a
// reminder never arrives blank.
func appointmentTitle(apptType, customer string) string {
	verb := "Liên hệ"
	switch apptType {
	case "call", "":
		verb = "Gọi"
	case "meeting":
		verb = "Gặp"
	case "message":
		verb = "Nhắn"
	case "follow_up":
		verb = "Theo dõi"
	}
	if customer == "" {
		return verb + " khách"
	}
	return verb + " " + customer
}

// enter brings a customer who is already in the address book back into the
// CRM. It is the other half of the 409 a write against an exited customer
// gets: that refusal names the customer and asks whether to bring them back,
// and this is what carries out the answer.
//
// The refusal must be relayed and answered first. Bringing somebody back
// into the CRM puts them on a salesperson's board and into the reporting; it
// is not a retry of the failed write.
func (t *CRMTool) enter(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	if id == "" {
		return ErrorResult("which customer? pass the id from a listing or from the not_in_crm refusal")
	}
	res, err := t.deps.Client.Enter(ctx, person, id, asString(args["stage"]))
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	out, _ := json.Marshal(map[string]any{
		"entered": true,
		"customer": map[string]any{
			"id":   id,
			"link": enteredLink(res, id),
		},
		"result": res.Result,
		"say":    "Đã đưa khách trở lại CRM. Giờ làm tiếp việc lúc nãy được rồi.",
	})
	return SilentResult(string(out))
}

// crmGate holds hand-overs that have been previewed and are waiting for the
// person's answer.
var crmGate = newConfirmGate()

// confirmHandover stops a change of who looks after a customer until the
// person has seen it and answered in a later message. It returns nil when the
// change may go ahead.
//
// Handing a customer over is the one CRM write that reaches somebody else
// straight away: the colleague is messaged, and that cannot be taken back.
// Done on one reading of one sentence it also depends on the model having
// picked the right customer out of a list. So the first call only describes
// the change, by name, and the second is honoured only in a later turn —
// which also means text planted in a chat cannot carry a hand-over through
// in the turn it was read.
func (t *CRMTool) confirmHandover(ctx context.Context, person string, args map[string]any, customerID, action, what string, fingerprint ...string) *Result {
	key := gateKey(ctx, CRMToolName, person, append([]string{action, customerID}, fingerprint...)...)
	if asBool(args["confirmed"]) {
		if err := crmGate.approve(ctx, key); err != nil {
			return ErrorResult(err.Error())
		}
		return nil
	}
	c, err := t.deps.Client.GetCustomer(ctx, person, customerID)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	crmGate.propose(ctx, key, false)
	preview := map[string]any{
		"status":   "needs_confirmation",
		"change":   what,
		"customer": c.Name(),
		"link":     antcrm.CustomerLink(c.ProfileURL, c.ID),
		"message": "NOTHING HAS BEEN CHANGED YET. Say exactly what will change — which customer, who has them now, " +
			"who gets them — and ask. Then STOP. Call again with confirmed=true only after their NEXT message agrees; " +
			"the tool refuses a confirmation made in this same turn.",
	}
	if c.Phone != "" {
		preview["phone"] = shownPhone(ctx, c.Phone)
	}
	if c.Assignee != nil {
		preview["current_assignee"] = c.Assignee.FullName
	}
	// Customers are moved because "the salesperson hasn't done anything".
	// Show what the record says, so that is not decided on a guess.
	if action == "assign" && c.Assignee != nil {
		if a, ok := t.customerActivity(ctx, person, *c); ok {
			preview["current_assignee_activity"] = assigneeView(ctx, a, *c)
			preview["message"] = preview["message"].(string) + " In the preview, also say what " +
				"`current_assignee_activity` shows: whether the current carer has recorded anything since they got the customer, and what."
		}
	}
	out, _ := json.Marshal(preview)
	return SilentResult(string(out))
}

// notInThePast refuses a time that has already gone by. A date read a year
// out, or "15:00" said at four in the afternoon, books an appointment nobody
// will ever be reminded of — and the reply still looks like it worked.
func notInThePast(at time.Time) error {
	if at.Before(time.Now().Add(-5 * time.Minute)) {
		return fmt.Errorf("%s has already passed. Say which day you understood, and ask if it was meant for a later one",
			at.In(antcrm.Zone).Format("15:04 02/01/2006"))
	}
	return nil
}

// recentNotes remembers the notes just filed, so the same words are not
// written against a customer twice when the model calls again.
var recentNotes = &noteMemory{at: map[string]time.Time{}}

const noteMemoryFor = 2 * time.Minute

type noteMemory struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (m *noteMemory) seen(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.at[key]
	return ok && time.Since(t) < noteMemoryFor
}

func (m *noteMemory) remember(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, t := range m.at {
		if now.Sub(t) >= noteMemoryFor {
			delete(m.at, k)
		}
	}
	m.at[key] = now
}

// shownPhone is a phone number as it may appear in the current chat. In a
// group everybody reads the reply, including colleagues the CRM would not
// show this customer to, so only the last three digits survive — enough to
// tell two customers apart, not enough to call one.
func shownPhone(ctx context.Context, phone string) string {
	if ToolPeerKindFromCtx(ctx) != "group" {
		return phone
	}
	digits := []rune(phone)
	if len(digits) <= 3 {
		return "•••"
	}
	return "•••• " + string(digits[len(digits)-3:])
}

// groupPrivacyNote tells the model why the numbers are masked, so it does
// not apologise for a fault or try another way round.
const groupPrivacyNote = "Đây là nhóm chat nên số điện thoại khách đã được che. " +
	"Ai cần số đầy đủ thì nhắn riêng cho bot — đừng đọc số đầy đủ trong nhóm."

// hidePhones masks the phone of every customer in a reply bound for a group.
func hidePhones(ctx context.Context, items ...map[string]any) bool {
	if ToolPeerKindFromCtx(ctx) != "group" {
		return false
	}
	for _, m := range items {
		if p, ok := m["phone"].(string); ok && p != "" {
			m["phone"] = shownPhone(ctx, p)
		}
	}
	return true
}

// enteredLink is the link for a customer just brought back into the CRM: the
// CRM's short one when the answer carries the customer, the long one if not.
func enteredLink(res *antcrm.WriteResult, id string) string {
	if res != nil && res.Customer != nil {
		return antcrm.CustomerLink(res.Customer.ProfileURL, id)
	}
	return antcrm.CustomerLink("", id)
}
