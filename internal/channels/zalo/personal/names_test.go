package personal

import (
	"context"
	"testing"
	"time"
)

// An account the directory has linked to a person is shown under the
// directory's name; one linked to nobody keeps its own.
func TestALinkedAccountIsShownUnderItsDirectoryName(t *testing.T) {
	c := &Channel{}
	later := time.Now().Add(time.Minute)
	c.speakerNames.Store("u-ngoan", cachedSpeaker{name: "Nguyễn Trọng Ngoán", until: later})
	c.speakerNames.Store("u-khach", cachedSpeaker{name: "", until: later})

	if got := c.speakerName(context.Background(), "u-ngoan", "Cu li trưởng 🐷"); got != "Nguyễn Trọng Ngoán" {
		t.Errorf("a linked account was shown as %q", got)
	}
	if got := c.speakerName(context.Background(), "u-khach", "Chị Lan BĐS"); got != "Chị Lan BĐS" {
		t.Errorf("an unlinked account was shown as %q", got)
	}
}

// With no directory to ask, people keep the name they have.
func TestWithNoDirectoryPeopleKeepTheirOwnName(t *testing.T) {
	c := &Channel{}
	if got := c.speakerName(context.Background(), "u1", "Huy"); got != "Huy" {
		t.Errorf("got %q", got)
	}
	if got := c.speakerName(context.Background(), "", "Huy"); got != "Huy" {
		t.Errorf("got %q for an empty sender", got)
	}
}
