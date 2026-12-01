package antcrm

import (
	"encoding/json"
	"testing"
)

// The CRM names the person behind a bot entry in onBehalfOf for events but in
// actor for notes (2026-11-26, customer #1116). Both are that person's.
func TestTimelineByReadsBothShapesOfABotEntry(t *testing.T) {
	raw := `[
	 {"type":"su-kien","actorType":"bot","actor":null,"onBehalfOf":{"userId":"vy","name":"Đặng Văn Vỹ"},"summary":"đổi trạng thái: Mới → Tiếp cận"},
	 {"type":"ghi-chu","actorType":"bot","actor":{"userId":"vy","name":"Đặng Văn Vỹ"},"onBehalfOf":null,"summary":"ghi chú (qua bot)"},
	 {"type":"ghi-chu","actorType":"user","actor":{"userId":"vy"},"summary":"ghi chú"},
	 {"type":"su-kien","actorType":"system","actor":null,"onBehalfOf":null,"summary":"mình nhắn cho khách lần đầu"},
	 {"type":"su-kien","actorType":"bot","actor":{"userId":"vy"},"onBehalfOf":{"userId":"mai"},"summary":"chuyển người phụ trách"}
	]`
	var es []TimelineEntry
	if err := json.Unmarshal([]byte(raw), &es); err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, true, false, false}
	for i, e := range es {
		if got := e.By("vy"); got != want[i] {
			t.Errorf("entry %d (%s/%s): By(vy) = %v, want %v", i, e.Type, e.ActorType, got, want[i])
		}
	}
	if !es[4].By("mai") {
		t.Error("onBehalfOf wins when both are set: the order was mai's")
	}
	if es[1].By("") {
		t.Error("an empty user id matches nobody")
	}
}
