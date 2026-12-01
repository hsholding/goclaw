package personal

import (
	"testing"
	"time"
)

// A planned tag lands on the right characters — counted the way Zalo counts
// them — and is used once.
func TestAPlannedTagLandsOnTheName(t *testing.T) {
	c := &Channel{}
	c.PlanMention("g1", "u11", "Huy Nguyễn 🦊")
	text := "Chào buổi chiều 🌤 @Huy Nguyễn 🦊 ơi, nghỉ tay một phút nhé"
	got := c.takeMention("g1", text)
	if len(got) != 1 || got[0].UID != "u11" {
		t.Fatalf("no tag: %v", got)
	}
	// "Chào buổi chiều 🌤 " is 19 UTF-16 units (17 letters and spaces, and
	// an emoji that counts two); "@Huy Nguyễn 🦊" is 14.
	if got[0].Pos != 19 || got[0].Len != 14 {
		t.Errorf("tag at pos=%d len=%d, want 19/14", got[0].Pos, got[0].Len)
	}
	if again := c.takeMention("g1", text); again != nil {
		t.Errorf("the tag was used twice")
	}
}

// A message that does not name the person carries no tag, and neither does
// one sent to another group or after the plan has gone stale.
func TestATagIsOnlyForTheMessageThatNamesThePerson(t *testing.T) {
	c := &Channel{}
	c.PlanMention("g1", "u11", "Huy")
	if got := c.takeMention("g1", "Trả lời người khác trong nhóm"); got != nil {
		t.Errorf("a message that does not name them was tagged")
	}
	if got := c.takeMention("g2", "@Huy ơi"); got != nil {
		t.Errorf("another group's message was tagged")
	}
	c.mentionPlans.Store("g1", mentionPlan{uid: "u11", name: "Huy", until: time.Now().Add(-time.Minute)})
	if got := c.takeMention("g1", "@Huy ơi"); got != nil {
		t.Errorf("a stale plan was used")
	}
}

// What people wrote, and when, is what "quiet" is measured from.
func TestGroupActivityIsRemembered(t *testing.T) {
	c := &Channel{}
	if _, ok := c.GroupLastActivity("g1"); ok {
		t.Fatal("activity before anybody wrote")
	}
	c.noteGroupActivity("g1")
	if at, ok := c.GroupLastActivity("g1"); !ok || time.Since(at) > time.Second {
		t.Errorf("activity not recorded: %v %v", at, ok)
	}
}
