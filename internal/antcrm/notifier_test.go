package antcrm

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

type sent struct {
	mu   sync.Mutex
	msgs map[string][]string
}

func newSent() *sent { return &sent{msgs: map[string][]string{}} }

func (s *sent) send(_ context.Context, person, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs[person] = append(s.msgs[person], text)
	return nil
}

func (s *sent) count(person string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.msgs[person])
}

func (s *sent) first(person string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.msgs[person]) == 0 {
		return ""
	}
	return s.msgs[person][0]
}

func bulkAssign(t *testing.T, batchID string, size int, customer string) []byte {
	t.Helper()
	ev := map[string]any{
		"event": "crm.assigned",
		"data": map[string]any{
			"occurredAt": time.Now().Format(time.RFC3339Nano),
			"batch":      map[string]any{"id": batchID, "size": size},
			"actor": map[string]any{
				"type": "user", "userId": "u-phap", "name": "Trịnh Minh Pháp", "personCode": "HS0006",
			},
			"customer": map[string]any{"id": customer, "fullName": customer},
			"truoc":    map[string]any{"userId": "u-ngoan", "fullName": "Ngoán", "personCode": "HS0010"},
			"sau":      map[string]any{"userId": "u-thao", "fullName": "Tạ Văn Thảo", "personCode": "HS0009"},
		},
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Moving thirty customers must not send thirty messages. People switch
// notifications off after that happens once, and a bot nobody reads is worth
// nothing.
func TestABulkMoveSendsOneMessagePerPerson(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")

	const size = 30
	for i := range size {
		n.Handle(context.Background(), bulkAssign(t, "batch-1", size, "Khách "+string(rune('A'+i%26))))
	}

	if got := s.count("HS0009"); got != 1 {
		t.Errorf("the new owner got %d messages, want 1", got)
	}
	if got := s.count("HS0010"); got != 1 {
		t.Errorf("the previous owner got %d messages, want 1", got)
	}
	if !strings.Contains(s.first("HS0009"), "30 khách") {
		t.Errorf("the message does not say how many: %s", s.first("HS0009"))
	}
}

// A single change should not wait for a batch that will never fill.
func TestASingleChangeGoesOutImmediately(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	n.Handle(context.Background(), bulkAssign(t, "batch-single", 1, "Khách A"))

	if got := s.count("HS0009"); got != 1 {
		t.Errorf("got %d messages, want 1 straight away", got)
	}
}

// Events can go missing. A batch that never fills must still go out, with
// whatever arrived, rather than being held for ever.
func TestAnIncompleteBatchStillGoesOutAfterTheWait(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	n.flushDelay = 40 * time.Millisecond

	// Promised three, only two arrive.
	n.Handle(context.Background(), bulkAssign(t, "batch-lost", 3, "Khách A"))
	n.Handle(context.Background(), bulkAssign(t, "batch-lost", 3, "Khách B"))

	if got := s.count("HS0009"); got != 0 {
		t.Fatalf("sent %d messages before the wait elapsed, want 0", got)
	}
	time.Sleep(120 * time.Millisecond)

	if got := s.count("HS0009"); got != 1 {
		t.Errorf("after the wait: %d messages, want 1", got)
	}
	if !strings.Contains(s.first("HS0009"), "2 khách") {
		t.Errorf("want the two that did arrive: %s", s.first("HS0009"))
	}
}

// The person who made the change cannot see the salesperson's Zalo. What they
// need is confirmation that the message landed.
func TestTheOrdererIsToldWhoWasReached(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	n.Handle(context.Background(), bulkAssign(t, "b", 1, "Khách A"))

	msg := s.first("HS0006")
	if msg == "" {
		t.Fatal("the person who made the change was told nothing")
	}
	if !strings.Contains(msg, "Đã nhắn") {
		t.Errorf("confirmation does not say anybody was told: %s", msg)
	}
	// Both recipients, not just the first: the orderer is checking that the
	// change reached everyone it should have.
	for _, who := range []string{"Tạ Văn Thảo", "Ngoán"} {
		if !strings.Contains(msg, who) {
			t.Errorf("confirmation does not mention %s: %s", who, msg)
		}
	}
}

// Failing to reach somebody is the case the orderer most needs to hear about:
// it is when they have to pick up the phone instead.
func TestTheOrdererIsToldWhenSomebodyCouldNotBeReached(t *testing.T) {
	s := newSent()
	n := NewNotifier(func(ctx context.Context, person, text string) error {
		if person == "HS0009" {
			return errNotReachable
		}
		return s.send(ctx, person, text)
	}, "key-goclaw")

	n.Handle(context.Background(), bulkAssign(t, "b", 1, "Khách A"))

	msg := s.first("HS0006")
	if !strings.Contains(msg, "Chưa nhắn được") {
		t.Errorf("the orderer was not warned: %q", msg)
	}
	if !strings.Contains(msg, "{red}") {
		t.Errorf("the warning is not marked out: %q", msg)
	}
	// Who could not be reached is the whole point of the warning, and a
	// person reading it on their phone needs a name to act on.
	if !strings.Contains(msg, "Tạ Văn Thảo") {
		t.Errorf("the warning does not say who was missed by name: %q", msg)
	}
	// The reason belongs with it, or the orderer cannot tell "not linked to
	// Zalo yet" from "Zalo is down".
	if !strings.Contains(msg, "chưa nối Zalo") {
		t.Errorf("the warning does not say why: %q", msg)
	}
}

// Anh Thành asked the bot to reclaim a customer and got two messages: the
// bot's own answer, and a confirmation repeating it. The bot's answer is the
// better of the two and already names the customer, so the confirmation
// stays quiet unless it has something that answer could not have known.
func botOrderedAssign(t *testing.T, huyReachable bool) ([]byte, *sent, *Notifier) {
	t.Helper()
	raw := []byte(`{"event":"crm.assigned","data":{
	  "actor":{"name":"API: GoClaw","type":"bot","apiKeyId":"k1",
	           "onBehalfOf":{"name":"Phạm Chí Thành","userId":"u1","personCode":"HS0001"}},
	  "truoc":{"userId":"u2","fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"},
	  "sau":{"userId":"u1","fullName":"Phạm Chí Thành","personCode":"HS0001"},
	  "customer":{"id":"c1","fullName":"Thành Phạm"}}}`)
	s := newSent()
	n := NewNotifier(func(ctx context.Context, person, text string) error {
		if person == "HS0011" && !huyReachable {
			return errNotReachable
		}
		return s.send(ctx, person, text)
	}, "k1")
	return raw, s, n
}

func TestOrderingThroughTheBotEarnsNoSecondConfirmation(t *testing.T) {
	raw, s, n := botOrderedAssign(t, true)
	n.Handle(context.Background(), raw)

	if got := s.msgs["HS0001"]; len(got) != 0 {
		t.Errorf("sent the orderer %d messages on top of the bot's own reply: %q", len(got), got)
	}
	// Huy must still hear about it — that is the point of the whole thing.
	if len(s.msgs["HS0011"]) != 1 {
		t.Errorf("the salesperson got %d messages, want 1", len(s.msgs["HS0011"]))
	}
}

// A delivery failure is the one thing the bot's own reply could not have
// known, so that still interrupts them.
func TestOrderingThroughTheBotStillWarnsAboutAFailure(t *testing.T) {
	raw, s, n := botOrderedAssign(t, false)
	n.Handle(context.Background(), raw)

	msg := s.first("HS0001")
	if !strings.Contains(msg, "Chưa nhắn được") || !strings.Contains(msg, "Nguyễn Mỹ Huy") {
		t.Errorf("the orderer was not warned that the salesperson was missed: %q", msg)
	}
	// Without the list of who DID hear — the bot already told them that.
	if strings.Contains(msg, "Đã nhắn") {
		t.Errorf("the warning repeats what the bot already said: %q", msg)
	}
}

// Anh Thành took a customer back off Huy and the bot answered him with
// "Đã báo: HS0011 · 1 khách" — which named neither the person nor the
// customer nor what had happened to them. One bulk change can also both take
// a customer off somebody and give them another, and before this those were
// two identical bullets.
func TestTheConfirmationSaysWhatHappenedToEachPerson(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")

	raw, err := json.Marshal(map[string]any{
		"event": "crm.assigned",
		"data": map[string]any{
			"occurredAt": time.Now().Format(time.RFC3339Nano),
			"actor": map[string]any{
				"type": "user", "userId": "u-thanh", "name": "Phạm Chí Thành", "personCode": "HS0001",
			},
			"customer": map[string]any{"id": "c-1", "fullName": "Anh Phong"},
			"truoc":    map[string]any{"userId": "u-huy", "fullName": "Nguyễn Mỹ Huy", "personCode": "HS0011"},
			"sau":      map[string]any{"userId": "u-thanh", "fullName": "Phạm Chí Thành", "personCode": "HS0001"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	n.Handle(context.Background(), raw)

	// Doing it on the CRM screen rather than through the bot must not earn
	// him a notice about his own action on top of the confirmation.
	if got := len(s.msgs["HS0001"]); got != 1 {
		t.Fatalf("sent him %d messages, want just the confirmation: %q", got, s.msgs["HS0001"])
	}
	msg := s.first("HS0001")
	want := "Đã nhắn Nguyễn Mỹ Huy — thôi phụ trách khách Anh Phong."
	if !strings.Contains(msg, want) {
		t.Errorf("confirmation reads %q, want it to contain %q", msg, want)
	}
}

// The confirmation is read by somebody who just did something on the CRM
// screen and wants to know their staff heard. An HS code answers neither
// "who" nor "about what" without opening the CRM again.
func TestTheConfirmationNamesThePersonAndTheCustomer(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")

	n.Handle(context.Background(), bulkAssign(t, "b", 1, "Khách A"))

	msg := s.first("HS0006")
	if !strings.Contains(msg, "Khách A") {
		t.Errorf("the confirmation does not say which customer: %q", msg)
	}
	for _, code := range []string{"HS0009", "HS0010", "HS0011"} {
		if strings.Contains(msg, code) {
			t.Errorf("the confirmation shows the staff code %s instead of a name: %q", code, msg)
		}
	}
}

var errNotReachable = &APIError{Code: "unreachable", Message: "chưa nối Zalo"}

// Somebody with no person code cannot be messaged, and must not produce an
// empty message addressed to nobody.
func TestNobodyIsMessagedWithoutAPersonCode(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")

	ev, _ := json.Marshal(map[string]any{
		"event": "crm.assigned",
		"data": map[string]any{
			"actor":    map[string]any{"type": "user", "name": "ai đó"},
			"customer": map[string]any{"id": "c1", "fullName": "Khách A"},
			"sau":      map[string]any{"userId": "u-x", "fullName": "Chưa nối"},
		},
	})
	n.Handle(context.Background(), ev)

	s.mu.Lock()
	defer s.mu.Unlock()
	for person := range s.msgs {
		if person == "" {
			t.Error("a message was addressed to an empty person code")
		}
	}
	if len(s.msgs) != 0 {
		t.Errorf("messages were sent although nobody was reachable: %v", s.msgs)
	}
}

func apptEvent(t *testing.T, event, change string, at time.Time, actorCode string, wasAt *time.Time) []byte {
	t.Helper()
	data := map[string]any{
		"occurredAt": time.Now().Format(time.RFC3339Nano),
		"actor":      map[string]any{"type": "user", "name": "Trịnh Minh Pháp", "personCode": actorCode},
		"change":     change,
		"appointment": map[string]any{
			"id": "ap1", "at": at.Format(time.RFC3339), "title": "Gọi lại",
			"assignee": map[string]any{"userId": "u-thao", "fullName": "Tạ Văn Thảo", "personCode": "HS0009"},
			"customer": map[string]any{"id": "c1", "fullName": "Vân Anh", "phone": "0909483797"},
		},
	}
	if wasAt != nil {
		data["truoc"] = map[string]any{"at": wasAt.Format(time.RFC3339)}
	}
	raw, err := json.Marshal(map[string]any{"event": event, "data": data})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// An appointment booked for somebody by somebody else is news to them.
func TestANewAppointmentIsPassedToWhoeverMustTurnUp(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	at := time.Now().Add(2 * time.Hour)
	n.Handle(context.Background(), apptEvent(t, EventApptCreated, "", at, "HS0006", nil))

	if s.count("HS0009") != 1 {
		t.Fatalf("the salesperson was told %d times, want 1", s.count("HS0009"))
	}
	if !strings.Contains(s.first("HS0009"), "Vân Anh") {
		t.Errorf("the notice does not name the customer: %s", s.first("HS0009"))
	}
}

// Moving an appointment changes what somebody has to do, so it is passed on —
// with the old time, so they can see what changed.
func TestAMovedAppointmentSaysWhatItMovedFrom(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	was := time.Now().Add(time.Hour)
	at := time.Now().Add(3 * time.Hour)
	n.Handle(context.Background(), apptEvent(t, EventApptChanged, "rescheduled", at, "HS0006", &was))

	msg := s.first("HS0009")
	if !strings.Contains(msg, "dời sang") || !strings.Contains(msg, "trước đó") {
		t.Errorf("the notice does not show the move: %s", msg)
	}
}

// Marking an appointment done is the salesperson recording their own outcome.
// Telling them about it is the bot reading their own note back to them.
func TestAnOutcomeTheSalespersonRecordedIsNotReadBackToThem(t *testing.T) {
	for _, change := range []string{"done", "no_show", "reopened"} {
		s := newSent()
		n := NewNotifier(s.send, "key-goclaw")
		n.Handle(context.Background(), apptEvent(t, EventApptChanged, change, time.Now(), "HS0006", nil))
		if s.count("HS0009") != 0 {
			t.Errorf("change %q was passed on: %s", change, s.first("HS0009"))
		}
	}
}

// Somebody who books their own appointment has just been answered by the bot.
func TestBookingYourOwnAppointmentDoesNotNotifyYou(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "key-goclaw")
	// The salesperson is both the actor and the assignee.
	n.Handle(context.Background(), apptEvent(t, EventApptCreated, "", time.Now().Add(time.Hour), "HS0009", nil))

	if s.count("HS0009") != 0 {
		t.Errorf("told somebody about their own booking: %s", s.first("HS0009"))
	}
}

// The exact payload that produced "API: GoClaw Khởi Tâm vừa giao cho anh/chị
// Anh Phong" in a real message. Ant CRM sends the orderer's name under "name"
// inside actor.onBehalfOf, but under "fullName" everywhere else. Reading only
// one key left it empty, the code fell through to the API key's own name, and
// the salesperson was told a robot had assigned them a customer.
func TestTheNoticeNamesThePersonNotTheAPIKey(t *testing.T) {
	payload := []byte(`{"event":"crm.assigned","data":{
	  "occurredAt":"2026-11-14T08:50:00.000Z",
	  "batch":{"id":"b1","size":1},
	  "actor":{"name":"API: GoClaw Khởi Tâm","type":"bot","userId":null,
	           "apiKeyId":"be2b6df3","onBehalfOf":{"name":"Phạm Chí Thành","userId":"u1","personCode":"HS0001"}},
	  "truoc":{"userId":"u1","fullName":"Phạm Chí Thành","personCode":"HS0001"},
	  "sau":{"userId":"u2","fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"},
	  "reason":"Anh Thành phân công",
	  "customer":{"id":"f2b572c1","fullName":"Anh Phong","phone":"0988111222"}}}`)

	s := newSent()
	n := NewNotifier(s.send, "be2b6df3")
	n.Handle(context.Background(), payload)

	msg := s.first("HS0011")
	if msg == "" {
		t.Fatal("the new owner was told nothing")
	}
	if strings.Contains(msg, "API:") || strings.Contains(msg, "GoClaw") {
		t.Errorf("the notice names the API key instead of the person: %q", msg)
	}
	for _, want := range []string{
		"Phạm Chí Thành",      // who assigned it
		"Anh Phong",           // the customer
		"0988111222",          // how to reach them
		"/crm/f2b572c1/ho-so", // where to open the record
		"Anh Thành phân công", // the instruction, passed on
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the notice is missing %q:\n%s", want, msg)
		}
	}
}

// The person who gave the order has already been answered in chat; here they
// are also the previous owner, so they must not be told they lost a customer
// they just handed over themselves.
func TestTheOrdererIsNotToldTheyLostTheirOwnCustomer(t *testing.T) {
	payload := []byte(`{"event":"crm.assigned","data":{
	  "actor":{"name":"API: GoClaw","type":"bot","apiKeyId":"k1",
	           "onBehalfOf":{"name":"Phạm Chí Thành","userId":"u1","personCode":"HS0001"}},
	  "truoc":{"userId":"u1","fullName":"Phạm Chí Thành","personCode":"HS0001"},
	  "sau":{"userId":"u2","fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"},
	  "customer":{"id":"c1","fullName":"Anh Phong"}}}`)

	s := newSent()
	n := NewNotifier(s.send, "k1")
	n.Handle(context.Background(), payload)

	for _, m := range s.msgs["HS0001"] {
		if strings.Contains(m, "chuyển sang người khác") {
			t.Errorf("told the orderer they lost their own customer: %q", m)
		}
	}
}

func apptLinkEvent(t *testing.T, change, via string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"event": EventApptChanged,
		"data": map[string]any{
			"change": change, "via": via,
			"actor": map[string]any{"type": "user", "name": "Nguyễn Mỹ Huy", "personCode": "HS0011"},
			"appointment": map[string]any{
				"id": "ap-9", "customerId": "c-9", "at": time.Now().Format(time.RFC3339),
				"title":    "Gặp khách xem nhà mẫu",
				"assignee": map[string]any{"userId": "u2", "fullName": "Nguyễn Mỹ Huy", "personCode": "HS0011"},
				"customer": map[string]any{"id": "c-9", "fullName": "Anh Phong", "phone": "0988111222"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Tapping "Hoàn thành" in the reminder is the one moment a salesperson will
// actually say how the meeting went — and that answer is what makes the
// customer's record worth reading.
func TestTappingDoneInTheReminderAsksHowItWent(t *testing.T) {
	var askedPerson, instruction string
	n := NewNotifier(func(context.Context, string, string) error { return nil }, "k1")
	n.Ask = func(_ context.Context, person, text string) error {
		askedPerson, instruction = person, text
		return nil
	}
	n.Handle(context.Background(), apptLinkEvent(t, "done", ViaActionLink))

	if askedPerson != "HS0011" {
		t.Fatalf("asked %q, want the salesperson HS0011", askedPerson)
	}
	// The agent must be told which meeting and which customer, or it cannot
	// file the answer anywhere.
	for _, want := range []string{"Gặp khách xem nhà mẫu", "Anh Phong", "c-9", "ap-9", "action=note"} {
		if !strings.Contains(instruction, want) {
			t.Errorf("the instruction is missing %q:\n%s", want, instruction)
		}
	}
	// Ant CRM already wrote the "completed" line; a second one is noise.
	if !strings.Contains(instruction, "đã hoàn thành") {
		t.Error("the instruction does not warn against repeating the completed line")
	}
}

// Why a meeting did not happen is worth more to the next person than how a
// meeting that did happen went — so "Huỷ" is asked too, just more briefly.
func TestTappingCancelInTheReminderAsksWhy(t *testing.T) {
	var askedPerson, instruction string
	n := NewNotifier(func(context.Context, string, string) error { return nil }, "k1")
	n.Ask = func(_ context.Context, person, text string) error {
		askedPerson, instruction = person, text
		return nil
	}
	n.Handle(context.Background(), apptLinkEvent(t, "cancelled", ViaActionLink))

	if askedPerson != "HS0011" {
		t.Fatalf("asked %q, want the salesperson HS0011", askedPerson)
	}
	for _, want := range []string{"Gặp khách xem nhà mẫu", "Anh Phong", "c-9", "ap-9", "action=note"} {
		if !strings.Contains(instruction, want) {
			t.Errorf("the instruction is missing %q:\n%s", want, instruction)
		}
	}
	// Somebody who just cancelled is the least willing person to be
	// interrogated. One question, then let it go.
	if !strings.Contains(instruction, "đừng hỏi lại") {
		t.Error("the instruction does not tell the agent to stop after one question")
	}
	// Ant CRM already wrote the "cancelled" line.
	if !strings.Contains(instruction, "đã huỷ") {
		t.Error("the instruction does not warn against repeating the cancelled line")
	}
	// Asking "how did it go" about a meeting that never happened reads as
	// though the bot was not listening.
	if strings.Contains(instruction, "diễn ra thế nào") {
		t.Errorf("asked how a cancelled meeting went:\n%s", instruction)
	}
}

// A cancellation made on the CRM screen gets no question either — same
// reasoning as "done": they are already there.
func TestCancellingOnTheCRMScreenAsksNothing(t *testing.T) {
	var asked int
	n := NewNotifier(func(context.Context, string, string) error { return nil }, "k1")
	n.Ask = func(context.Context, string, string) error { asked++; return nil }

	n.Handle(context.Background(), apptLinkEvent(t, "cancelled", ""))
	if asked != 0 {
		t.Errorf("asked %d times for a cancellation made on the CRM screen, want 0", asked)
	}
}

// Marking it done on the CRM screen means they are already there, typing.
// Interrupting them on Zalo to ask the same thing is noise.
func TestMarkingDoneOnTheCRMScreenAsksNothing(t *testing.T) {
	var asked int
	n := NewNotifier(func(context.Context, string, string) error { return nil }, "k1")
	n.Ask = func(context.Context, string, string) error { asked++; return nil }

	n.Handle(context.Background(), apptLinkEvent(t, "done", ""))
	if asked != 0 {
		t.Errorf("asked %d times for a change made on the CRM screen, want 0", asked)
	}
}

// Without somewhere to put the question, nothing should be sent at all —
// a question the bot cannot follow up on is worse than silence.
func TestWithNoWayToAskNothingHappens(t *testing.T) {
	var sent int
	n := NewNotifier(func(context.Context, string, string) error { sent++; return nil }, "k1")
	n.Ask = nil
	n.Handle(context.Background(), apptLinkEvent(t, "done", ViaActionLink))
	if sent != 0 {
		t.Errorf("sent %d messages with no way to follow up", sent)
	}
}
