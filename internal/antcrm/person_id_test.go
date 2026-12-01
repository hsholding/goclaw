package antcrm

import (
	"encoding/json"
	"testing"
)

// The customer block of the API names the assignee's user id "id"; webhooks
// name it "userId". Both must land in UserID.
func TestAssigneeIDIsReadUnderEitherKey(t *testing.T) {
	var c CRMCustomer
	body := `{"id":"c1","assignee":{"id":"u-phu","fullName":"Hoàng Văn Phú","personCode":"HS0015"}}`
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatal(err)
	}
	if c.Assignee == nil || c.Assignee.UserID != "u-phu" || c.Assignee.FullName != "Hoàng Văn Phú" {
		t.Fatalf("assignee read wrong: %+v", c.Assignee)
	}
	var p Person
	if err := json.Unmarshal([]byte(`{"userId":"u1","id":"other","name":"A"}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.UserID != "u1" || p.FullName != "A" {
		t.Fatalf("userId must win over id: %+v", p)
	}
}
