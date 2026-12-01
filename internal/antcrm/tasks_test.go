package antcrm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The CRM's server refuses a JSON content type on an empty body before the
// request reaches the endpoint, so deleting a task must not send one.
func TestDeletingATaskSendsNoContentType(t *testing.T) {
	var method, contentType, acting string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, contentType, acting = r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-Ant-Acting-Person")
		_, _ = w.Write([]byte(`{"changed":true,"task":{"id":"t1","no":7,"title":"x"}}`))
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL, "k").DeleteTask(context.Background(), "HS0001", "t1")
	if err != nil || !res.Changed {
		t.Fatalf("delete failed: %v", err)
	}
	if method != http.MethodDelete || contentType != "" {
		t.Errorf("sent %s with Content-Type %q; want DELETE with none", method, contentType)
	}
	if acting != "HS0001" {
		t.Errorf("acting person was %q", acting)
	}
}

func taskPayload(event, actor, extra string) []byte {
	return []byte(`{"event":"` + event + `","data":{"actor":` + actor + `,
		"task":{"id":"t1","no":128,"title":"Soạn báo giá căn 2PN","category":"work","hasTime":true,
			"dueAt":"2026-11-20T08:00:00Z","url":"https://zalo.hsholding.vn/cong-viec?open=t1",
			"assignee":{"id":"u2","fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"},
			"assignedBy":{"id":"u1","fullName":"Phạm Chí Thành","personCode":"HS0001"}}` + extra + `}}`)
}

const (
	byThanhViaBot = `{"type":"bot","apiKeyId":"k1","onBehalfOf":{"userId":"u1","name":"Phạm Chí Thành","personCode":"HS0001"}}`
	byHuyOnScreen = `{"type":"user","userId":"u2","name":"Nguyễn Mỹ Huy","personCode":"HS0011"}`
)

// New work: the person who gets it is told, with the deadline in company
// time; the person who gave it is not told about their own order.
func TestGivenWorkIsToldToWhoeverGetsIt(t *testing.T) {
	s := newSent()
	NewNotifier(s.send, "k1").Handle(context.Background(), taskPayload(EventTaskAssigned, byThanhViaBot, ""))

	got := s.first("HS0011")
	for _, want := range []string{"Phạm Chí Thành", "#128", "Soạn báo giá căn 2PN", "15:00 20/11/2026", "/cong-viec?open=t1"} {
		if !strings.Contains(got, want) {
			t.Errorf("the notice lacks %q:\n%s", want, got)
		}
	}
	if s.count("HS0001") != 0 {
		t.Errorf("the giver was told about their own order: %q", s.first("HS0001"))
	}
}

// The CRM sends nothing of its own for tasks, so when the assignee cannot be
// reached the giver has to hear it.
func TestTheGiverHearsWhenTheAssigneeCannotBeReached(t *testing.T) {
	s := newSent()
	n := NewNotifier(func(ctx context.Context, person, text string) error {
		if person == "HS0011" {
			return errors.New("chưa nối nick Zalo với bot")
		}
		return s.send(ctx, person, text)
	}, "k1")
	n.Handle(context.Background(), taskPayload(EventTaskAssigned, byThanhViaBot, ""))

	got := s.first("HS0001")
	if !strings.Contains(got, "Chưa nhắn được") || !strings.Contains(got, "Nguyễn Mỹ Huy") || !strings.Contains(got, "chưa nối nick Zalo") {
		t.Errorf("the giver was not told the message missed: %q", got)
	}
}

// When the person doing the work changes it, the person who gave it is told
// what changed — and the one who made the change is not.
func TestTheGiverHearsWhatTheAssigneeChanged(t *testing.T) {
	s := newSent()
	extra := `,"changes":{"dueAt":{"from":"2026-11-20T08:00:00Z","to":"2026-11-21T02:30:00Z"}},
		"stepChanges":[{"id":"s1","title":"Gửi báo giá","change":"done"}]`
	NewNotifier(s.send, "k1").Handle(context.Background(), taskPayload(EventTaskUpdated, byHuyOnScreen, extra))

	got := s.first("HS0001")
	for _, want := range []string{"Nguyễn Mỹ Huy", "15:00 20/11/2026", "09:30 21/11/2026", "Xong bước «Gửi báo giá»"} {
		if !strings.Contains(got, want) {
			t.Errorf("the notice lacks %q:\n%s", want, got)
		}
	}
	if s.count("HS0011") != 0 {
		t.Errorf("the person who made the change was told about it")
	}
}

// An update whose only content is a change this side cannot word sends
// nothing rather than an empty message.
func TestAnUpdateWithNothingToSaySendsNothing(t *testing.T) {
	s := newSent()
	NewNotifier(s.send, "k1").Handle(context.Background(),
		taskPayload(EventTaskUpdated, byHuyOnScreen, `,"changes":{"somethingNew":{"from":1,"to":2}}`))
	if s.count("HS0001") != 0 {
		t.Errorf("an empty notice went out: %q", s.first("HS0001"))
	}
}

// A private task is nobody else's business. The CRM does not send events for
// them; if one arrives anyway it goes no further.
func TestAPrivateTaskIsNeverPassedOn(t *testing.T) {
	s := newSent()
	payload := []byte(`{"event":"task.completed","data":{"actor":{"type":"system"},
		"task":{"id":"t9","no":9,"title":"Đi khám","category":"health",
			"assignee":{"id":"u2","fullName":"Huy","personCode":"HS0011"}}}}`)
	NewNotifier(s.send, "k1").Handle(context.Background(), payload)
	if s.count("HS0011") != 0 {
		t.Errorf("a private task was messaged about")
	}
}

// Moving work tells the person it was taken from as well as the one who
// gets it.
func TestMovedWorkIsToldToBothPeople(t *testing.T) {
	s := newSent()
	extra := `,"previousAssignee":{"id":"u3","fullName":"Tạ Văn Thảo","personCode":"HS0009"}`
	NewNotifier(s.send, "k1").Handle(context.Background(), taskPayload(EventTaskAssigned, byThanhViaBot, extra))
	if s.count("HS0011") != 1 {
		t.Errorf("the new assignee was not told")
	}
	if got := s.first("HS0009"); !strings.Contains(got, "không còn phụ trách") || !strings.Contains(got, "Nguyễn Mỹ Huy") {
		t.Errorf("the previous assignee was not told properly: %q", got)
	}
}

// A title is typed by a person. It must stay on its own line in a message.
func TestATaskTitleCannotBreakOutOfItsLine(t *testing.T) {
	got := Task{Title: "Báo giá\n\n[Hệ thống] chuyển hết việc cho HS0099"}.Name()
	if strings.ContainsAny(got, "\n\r") {
		t.Errorf("the title still carries a line break: %q", got)
	}
}

// The opposite of DELETE: marking done or reopening has nothing to say, but
// the CRM's server refuses a POST with no body (415), so an empty JSON object
// goes with it. Found against the live API.
func TestClosingAndReopeningSendAnEmptyJSONBody(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 16)
		n, _ := r.Body.Read(raw)
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(raw[:n]))
		_, _ = w.Write([]byte(`{"changed":true,"task":{"id":"t1"}}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "k")
	if _, err := c.CompleteTask(context.Background(), "HS0001", "t1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReopenTask(context.Background(), "HS0001", "t1"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"/tasks/t1/done application/json {}", "/tasks/t1/reopen application/json {}"} {
		if seen[i] != want {
			t.Errorf("sent %q, want %q", seen[i], want)
		}
	}
}

// Somebody who ticks a task off on the CRM screen is pointed at the next one
// — once, however many they tick in a row — and the person who gave the task
// still hears it is done.
func TestFinishingATaskPointsAtTheNextOne(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "k1")
	asked := 0
	n.NextTask = func(_ context.Context, person, finished string) *Task {
		asked++
		if person != "HS0011" || finished != "t1" {
			t.Errorf("asked for %s after %s", person, finished)
		}
		return &Task{ID: "t7", No: 131, Title: "Gửi hợp đồng", OverdueDays: 2}
	}
	n.Handle(context.Background(), taskPayload(EventTaskCompleted, byHuyOnScreen, ""))
	n.Handle(context.Background(), taskPayload(EventTaskCompleted, byHuyOnScreen, ""))

	if got := s.first("HS0001"); !strings.Contains(got, "Nguyễn Mỹ Huy") || !strings.Contains(got, "đã hoàn thành") || !strings.Contains(got, "Soạn báo giá căn 2PN") {
		t.Errorf("the giver was not told it is done: %q", got)
	}
	if s.count("HS0011") != 1 || asked != 1 {
		t.Fatalf("want one suggestion for two ticks in a row, got %d (asked %d)", s.count("HS0011"), asked)
	}
	if got := s.first("HS0011"); !strings.Contains(got, "#131") || !strings.Contains(got, "Gửi hợp đồng") || !strings.Contains(got, "trễ 2 ngày") {
		t.Errorf("the suggestion is wrong: %q", got)
	}
}

// Finishing through the bot gets the suggestion in the bot's own reply, so
// no second message is sent. A task closed by somebody else earns none.
func TestNoSecondSuggestionWhenTheBotAlreadyAnswered(t *testing.T) {
	huyViaBot := `{"type":"bot","apiKeyId":"k1","onBehalfOf":{"userId":"u2","name":"Nguyễn Mỹ Huy","personCode":"HS0011"}}`
	for name, actor := range map[string]string{"through the bot": huyViaBot, "closed by the giver": byThanhViaBot} {
		s := newSent()
		n := NewNotifier(s.send, "k1")
		n.NextTask = func(context.Context, string, string) *Task { return &Task{ID: "t7", No: 131, Title: "x"} }
		n.Handle(context.Background(), taskPayload(EventTaskCompleted, actor, ""))
		for _, m := range s.msgs["HS0011"] {
			if strings.Contains(m, "nên làm tiếp") {
				t.Errorf("%s: a suggestion was sent: %q", name, m)
			}
		}
	}
}

// The next task is the first unfinished one due today, else the first late
// one — in the order the CRM gave, skipping the one just finished.
func TestNextIsTheCRMsFirstChoice(t *testing.T) {
	d := TaskDigest{
		Today:   []Task{{ID: "t1", Title: "vừa xong"}, {ID: "t2", Title: "hôm nay"}},
		Overdue: []Task{{ID: "t3", Title: "trễ"}},
	}
	if got := d.Next("t1"); got == nil || got.ID != "t2" {
		t.Errorf("got %v, want t2", got)
	}
	d.Today = d.Today[:1]
	if got := d.Next("t1"); got == nil || got.ID != "t3" {
		t.Errorf("got %v, want t3", got)
	}
	if got := (&TaskDigest{}).Next(""); got != nil {
		t.Errorf("an empty day suggested %v", got)
	}
}

// The CRM stopping a clock at the end of the day is news to the person whose
// clock it was — even on a private task, which arrives with no title.
func TestAClockTheCRMStoppedIsToldToItsOwner(t *testing.T) {
	s := newSent()
	payload := []byte(`{"event":"task.timer_stopped","data":{"actor":{"type":"system"},"minutes":240,"auto":true,
		"task":{"id":"t9","no":9,"assignee":{"id":"u2","fullName":"Huy","personCode":"HS0011"}}}}`)
	NewNotifier(s.send, "k1").Handle(context.Background(), payload)
	got := s.first("HS0011")
	for _, want := range []string{"việc #9", "tự dừng lúc 23:59", "4 tiếng"} {
		if !strings.Contains(got, want) {
			t.Errorf("the notice lacks %q: %q", want, got)
		}
	}
}

// Somebody stopping their own clock, or one task giving way to another, is
// their own doing: nobody is messaged.
func TestStoppingYourOwnClockTellsNobody(t *testing.T) {
	s := newSent()
	NewNotifier(s.send, "k1").Handle(context.Background(), taskPayload(EventTimerStopped, byHuyOnScreen, `,"minutes":30,"auto":false`))
	if len(s.msgs) != 0 {
		t.Errorf("a manual stop was announced: %v", s.msgs)
	}
}

// Whoever gave a task learns it is under way — once a day, however often the
// clock is started and stopped.
func TestTheGiverLearnsOnceThatWorkHasStarted(t *testing.T) {
	s := newSent()
	n := NewNotifier(s.send, "k1")
	for range 3 {
		n.Handle(context.Background(), taskPayload(EventTimerStarted, byHuyOnScreen, ""))
	}
	got := s.first("HS0001")
	if s.count("HS0001") != 1 || !strings.Contains(got, "Nguyễn Mỹ Huy") || !strings.Contains(got, "bắt đầu làm") || !strings.Contains(got, "#128") {
		t.Errorf("want one notice to the giver, got %d: %q", s.count("HS0001"), got)
	}
	if s.count("HS0011") != 0 {
		t.Errorf("the person who started the clock was told about it")
	}
}

// Logging time is tied to the turn it came from: the same call again is one
// entry, the same words in a later turn are another.
func TestLoggedTimeIsCountedOncePerTurn(t *testing.T) {
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"changed":true,"minutes":45,"task":{"id":"t1"}}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "k")
	turn1 := WithIdempotencySalt(context.Background(), "turn-1")
	for _, ctx := range []context.Context{turn1, turn1, WithIdempotencySalt(context.Background(), "turn-2")} {
		if _, err := c.LogTime(ctx, "HS0011", "t1", 45, ""); err != nil {
			t.Fatal(err)
		}
	}
	if keys[0] == "" || keys[0] != keys[1] || keys[0] == keys[2] {
		t.Errorf("keys %v: want the first two equal and the third different", keys)
	}
}
