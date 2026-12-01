package antcrm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func staffServer(t *testing.T, answer func(r *http.Request, body map[string]any) (int, string)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		status, out := answer(r, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, out)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "k")
}

// The CRM answers 400 to any field outside these four, so a field added here
// by accident would stop every add.
func TestCreateStaffSendsExactlyTheFourFieldsTheCRMAccepts(t *testing.T) {
	c := staffServer(t, func(r *http.Request, body map[string]any) (int, string) {
		if r.Method != http.MethodPost || r.URL.Path != "/crm/nhan-su" || r.Header.Get("X-Ant-Acting-Person") != "HS0001" {
			t.Errorf("got %s %s as %q", r.Method, r.URL.Path, r.Header.Get("X-Ant-Acting-Person"))
		}
		if len(body) != 4 || body["phone"] != "0938576031" || body["fullName"] != "Lê Thị Mới" ||
			body["departmentId"] != "d1" || body["permissionGroupId"] != "g1" {
			t.Errorf("body %v", body)
		}
		return 201, `{"created":true,"user":{"id":"u1","fullName":"Lê Thị Mới","isActive":true,"department":{"id":"d1","name":"KD"},"permissionGroup":null},
			"zaloName":"Mới Lê","loginMessage":{"sent":true,"channel":"strangers"}}`
	})
	res, err := c.CreateStaff(context.Background(), "HS0001", NewStaff{Phone: "0938576031", FullName: "Lê Thị Mới", DepartmentID: "d1", PermissionGroupID: "g1"})
	if err != nil || !res.Created || res.User.ID != "u1" || res.User.Department.Name != "KD" || res.User.PermissionGroup != nil ||
		res.LoginMessage.Channel != "strangers" {
		t.Fatalf("got %+v %v", res, err)
	}
}

func TestLinkActorReportsWhetherTheLinkIsInEffect(t *testing.T) {
	for answer, want := range map[string]string{
		`{"items":[{"personCode":"HS0018","result":"created"}]}`:         LinkPending,
		`{"items":[{"personCode":"HS0018","result":"unchanged"}]}`:       LinkPending,
		`{"items":[{"personCode":"HS0018","result":"linked"}]}`:          LinkLinked,
		`{"items":[{"personCode":"HS0018","result":"already_linked"}]}`:  LinkAlreadyLinked,
		`{"items":[{"personCode":"HS0018","result":"rejected_before"}]}`: LinkRejectedBefore,
	} {
		c := staffServer(t, func(r *http.Request, body map[string]any) (int, string) {
			item := body["items"].([]any)[0].(map[string]any)
			cand := item["candidates"].([]any)
			if r.Method != http.MethodPut || r.URL.Path != "/actor-proposals" || item["personCode"] != "HS0018" ||
				len(cand) != 1 || cand[0].(map[string]any)["userId"] != "u1" {
				t.Errorf("got %s %s %v", r.Method, r.URL.Path, body)
			}
			return 200, answer
		})
		got, err := c.LinkActor(context.Background(), "HS0001", "HS0018", "Lê Thị Mới", "u1", "")
		if err != nil || got != want {
			t.Errorf("%s: got %q %v, want %q", answer, got, err, want)
		}
	}
}

// A proposal whose only candidate was dropped is a link to nobody; calling
// that "waiting for approval" would leave the owner looking for a row to
// approve that can never work.
func TestLinkActorFailsWhenTheCRMDroppedTheAccountOrCalledItInvalid(t *testing.T) {
	for _, answer := range []string{
		`{"items":[{"personCode":"HS0018","result":"created","dropped":["u1"]}]}`,
		`{"items":[{"personCode":"HS0018","result":"invalid","reason":"personCode sai"}]}`,
		`{"items":[]}`,
	} {
		c := staffServer(t, func(*http.Request, map[string]any) (int, string) { return 200, answer })
		if got, err := c.LinkActor(context.Background(), "HS0001", "HS0018", "x", "u1", ""); err == nil {
			t.Errorf("%s: got %q and no error", answer, got)
		}
	}
	c := staffServer(t, func(*http.Request, map[string]any) (int, string) {
		return 403, `{"error":{"code":"forbidden_scope","message":"thiếu quyền"}}`
	})
	if _, err := c.LinkActor(context.Background(), "HS0001", "HS0018", "x", "u1", ""); !IsCode(err, CodeForbiddenScope) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("got %v", err)
	}
}
