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
