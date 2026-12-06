package facebook

import (
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

func TestChaseOpenersRotateAndAsk(t *testing.T) {
	c := &fbsales.Conversation{PSID: "x", GivenName: "Lan", Gender: "nữ", LastCustomerAt: time.Now().Add(-3 * time.Hour)}
	seen := map[string]bool{}
	asks := 0
	for n := 1; n <= 14; n++ {
		s := chaseInstruction(c, n, time.Now(), time.UTC)
		seen[chaseOpener(c, n)] = true
		if strings.Contains(s, "xin số điện thoại để chuyên viên gọi") {
			asks++
		}
	}
	if len(seen) != len(chaseOpeners) {
		t.Errorf("openers used = %d, want %d", len(seen), len(chaseOpeners))
	}
	if asks != 12 {
		t.Errorf("asks in 14 chases = %d, want 12", asks)
	}
	if o := chaseOpener(c, 1); !strings.Contains(o, "\"Chị Lan ơi") {
		t.Errorf("first opener = %s", o)
	}
	if o := chaseOpener(c, 2); !strings.Contains(o, "Em chào chị Lan") {
		t.Errorf("second opener = %s", o)
	}
}
