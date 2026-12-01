package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func contentOf(t *testing.T, raw string) Content {
	t.Helper()
	var c Content
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// A leader hands out a lead as a Zalo card. The phone printed on the card
// must reach the agent, in whichever field Zalo put it.
func TestAContactCardGivesTheNameAndThePhone(t *testing.T) {
	cases := map[string]struct {
		raw, name, phone, uid string
	}{
		"phone as the description": {
			`{"title":"Hoang Vung","description":"0384581944","href":"https://zalo.me/abc","thumb":"https://x/a.jpg","action":"recommened.user","params":"123456789"}`,
			"Hoang Vung", "0384581944", "123456789"},
		"phone inside a JSON description": {
			`{"title":"Hoang Vung","description":"{\"qrCodeUrl\":\"https://qr.zalo.me/x\",\"phone\":\"84384581944\"}","action":"recommened.user","params":"{\"contactUid\":\"55\"}"}`,
			"Hoang Vung", "0384581944", "55"},
		"profile card with params object": {
			`{"title":"","action":"show.profile","params":{"zaloName":"Bé Ngọc","phone":"0384 581 944","uid":"77"}}`,
			"Bé Ngọc", "0384581944", "77"},
		"no action but a contact id": {
			`{"title":"Vietpham","description":"0912.345.678","params":"{\"contactUid\":\"9\"}"}`,
			"Vietpham", "0912345678", "9"},
	}
	for name, c := range cases {
		card := contentOf(t, c.raw).ContactCard()
		if card == nil {
			t.Fatalf("%s: not read as a card", name)
		}
		if card.Name != c.name || card.Phone != c.phone || card.UserID != c.uid {
			t.Fatalf("%s: got name=%q phone=%q uid=%q", name, card.Name, card.Phone, card.UserID)
		}
		text := contentOf(t, c.raw).AttachmentText()
		if !strings.Contains(text, "Danh thiếp Zalo: "+c.name) || !strings.Contains(text, "SĐT "+c.phone) {
			t.Fatalf("%s: agent text %q", name, text)
		}
	}
}

func TestACardWithoutAPhoneSaysSo(t *testing.T) {
	text := contentOf(t, `{"title":"Minh","description":"","action":"recommened.user","params":"1"}`).AttachmentText()
	if !strings.Contains(text, "không kèm số") {
		t.Fatalf("got %q", text)
	}
}

func TestLinksFilesAndCallsAreNotCards(t *testing.T) {
	for _, raw := range []string{
		`{"title":"Video hay","href":"https://youtube.com/x","action":"recommened.link","params":""}`,
		`{"title":"bao-gia.pdf","href":"https://f.zdn.vn/a.pdf"}`,
		`{"action":"recommened.misscall","params":"{\"duration\":0}"}`,
		`{"title":"Mã QR","description":"{\"qrCodeUrl\":\"https://qr\"}","action":""}`,
	} {
		if card := contentOf(t, raw).ContactCard(); card != nil {
			t.Fatalf("%s read as a card: %+v", raw, card)
		}
	}
}

func TestFindPhone(t *testing.T) {
	for in, want := range map[string]string{
		"Phone: 0948367891 [VinaPhone]": "0948367891",
		"+84 948 367 891":               "0948367891",
		"0384.581.944":                  "0384581944",
		"gọi em nhé":                    "",
		"12345":                         "",
	} {
		if got := FindPhone(in); got != want {
			t.Fatalf("FindPhone(%q) = %q, want %q", in, got, want)
		}
	}
}
