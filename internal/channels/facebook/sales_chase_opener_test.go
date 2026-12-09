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
	asks, calls := 0, 0
	for n := 1; n <= 14; n++ {
		s := chaseInstruction(c, n, time.Now(), time.UTC)
		seen[chaseOpener(c, n)] = true
		if !strings.Contains(s, "MỘT dòng ngắn") || !strings.Contains(s, "KHÔNG trả NO_REPLY") {
			t.Fatalf("chase %d is not one line: %s", n, s)
		}
		if strings.Contains(s, "**Chị Lan") {
			asks++
		}
		if strings.Contains(s, fbsales.PersonaOf(c).Phone) {
			calls++
		}
	}
	if len(seen) != len(chaseOpeners) {
		t.Errorf("openers used = %d, want %d", len(seen), len(chaseOpeners))
	}
	if asks < 10 || calls < 6 {
		t.Errorf("asks = %d, calls = %d in 14 chases", asks, calls)
	}
	if o := chaseOpener(c, 1); !strings.Contains(o, "\"Chị Lan ơi") {
		t.Errorf("first opener = %s", o)
	}
	if o := chaseOpener(c, 2); !strings.Contains(o, "Em chào chị Lan") {
		t.Errorf("second opener = %s", o)
	}
}

func TestGreetedNoteForbidsSecondGreeting(t *testing.T) {
	n := greetedNote("Dạ em Pháp bên HS Holding xin chào anh/chị ạ")
	for _, want := range []string{"Dạ em Pháp bên HS Holding xin chào", "KHÔNG chào lại", "KHÔNG giới thiệu lại"} {
		if !strings.Contains(n, want) {
			t.Fatalf("note %q lacks %q", n, want)
		}
	}
}

func TestPersonasHaveTheirOwnNumber(t *testing.T) {
	want := map[string]string{"Pháp": "0795334444", "Mai": "0936668266", "Thành": "0904808000"}
	for _, psid := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		p := fbsales.PersonaFor(psid)
		if want[p.Name] != p.Phone || !strings.Contains(p.Header(), p.Phone) {
			t.Errorf("%s: phone %q header %q", p.Name, p.Phone, p.Header())
		}
	}
}

// The owner's offer sentence goes out word for word in the first message
// (09/12: the model had rewritten "3 không" into 24/36-month loan terms).
func TestFirstNoteQuotesTheOfferVerbatim(t *testing.T) {
	for _, want := range []string{
		"NGUYÊN VĂN",
		"25 suất mua nhà với vốn khởi điểm 50 triệu, 0 đồng tới khi nhận nhà, chính sách 3 không: không vốn ban đầu, không lãi suất, không trả gốc",
		"KHÔNG nhắc 24 tháng",
	} {
		if !strings.Contains(firstNote, want) {
			t.Errorf("firstNote is missing %q", want)
		}
	}
}

func TestAsksForPhone(t *testing.T) {
	for s, want := range map[string]bool{
		"Giá từ 1,71 tỷ. **Chị cho Mai xin số điện thoại nhé?**": true,
		"**Số Zalo của chị là gì ạ?**":                           true,
		"Chị rảnh gọi Mai 0936668266 nhé ạ.":                     false,
		"**Ưu đãi 1,8%** đến 25/12":                              false,
	} {
		if got := AsksForPhone(s); got != want {
			t.Errorf("AsksForPhone(%q) = %v, want %v", s, got, want)
		}
	}
}
