package fbsales

import (
	"testing"
	"time"
)

var zone = time.FixedZone("ICT", 7*3600)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, zone)
	if err != nil {
		panic(err)
	}
	return t
}

func TestTheBotAnswersAtOnceWhenNoPersonIsInvolved(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1", Source: "ad"}
	if d := r.OnCustomer(c, "Dự án ở đâu vậy shop?", at("2026-12-05 10:00")); d != AnswerNow {
		t.Fatalf("want AnswerNow, got %v", d)
	}
	if !c.AdStartAt.Equal(at("2026-12-05 10:00")) {
		t.Errorf("the ad window did not start at the first message")
	}
}

// A person wrote; the customer answers; nobody picks it up for five minutes:
// the bot answers. If the person answers inside the five minutes, the bot
// keeps out.
func TestAPersonHasFiveMinutesToAnswerBeforeTheBot(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1"}
	r.OnCustomer(c, "chào", at("2026-12-05 10:00"))
	r.OnHuman(c, at("2026-12-05 10:01"))
	if d := r.OnCustomer(c, "căn 2PN giá sao", at("2026-12-05 10:30")); d != AnswerLater {
		t.Fatalf("within two hours of a person writing, want AnswerLater, got %v", d)
	}
	if r.AnswerDue(c, at("2026-12-05 10:34")) {
		t.Fatalf("answered before the five minutes were up")
	}
	if !r.AnswerDue(c, at("2026-12-05 10:35")) {
		t.Fatalf("nobody answered in five minutes; the bot should")
	}
	// Same again, but the person answers in time.
	r.OnCustomer(c, "còn không", at("2026-12-05 11:00"))
	r.OnHuman(c, at("2026-12-05 11:03"))
	if r.AnswerDue(c, at("2026-12-05 11:05")) {
		t.Errorf("the person answered; the bot must keep out")
	}
}

// Two hours after a person last wrote, the bot is back to answering at once.
func TestThePauseEndsTwoHoursAfterThePerson(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1"}
	r.OnCustomer(c, "chào", at("2026-12-05 10:00"))
	r.OnHuman(c, at("2026-12-05 10:01"))
	if d := r.OnCustomer(c, "alo", at("2026-12-05 12:02")); d != AnswerNow {
		t.Fatalf("two hours after the person, want AnswerNow, got %v", d)
	}
}

// The first chase comes two hours after the customer went quiet, then every
// hour, skipping midnight to 6:00, inside the first 24 hours.
func TestTheFirstDayIsChasedHourlyExceptAtNight(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1", Source: "ad"}
	r.OnCustomer(c, "giá sao", at("2026-12-05 21:10"))
	next := r.NextChase(c, at("2026-12-05 21:15"))
	if !next.Equal(at("2026-12-05 23:10")) {
		t.Fatalf("first chase: want 23:10, got %v", next)
	}
	r.MarkChased(c, next, false)
	next = r.NextChase(c, next)
	if !next.Equal(at("2026-12-06 06:00")) {
		t.Fatalf("after 23:10 the next is at 6:00 (no night chase), got %v", next)
	}
	r.MarkChased(c, next, false)
	if next = r.NextChase(c, next); !next.Equal(at("2026-12-06 07:00")) {
		t.Fatalf("then hourly: want 07:00, got %v", next)
	}
}

// A person writing holds the chase off for two hours.
func TestAPersonHoldsTheChaseOff(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1"}
	r.OnCustomer(c, "giá sao", at("2026-12-05 09:00"))
	r.OnHuman(c, at("2026-12-05 10:30"))
	if next := r.NextChase(c, at("2026-12-05 10:31")); !next.Equal(at("2026-12-05 12:30")) {
		t.Fatalf("want 12:30 (two hours after the person), got %v", next)
	}
}

// After the first day: three chases a day, one in each window, while Meta's
// ad window lasts; then none without a marketing opt-in.
func TestAfterTheFirstDayThreeADayInsideTheAdWindow(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1", Source: "ad"}
	r.OnCustomer(c, "giá sao", at("2026-12-05 09:00"))
	now := at("2026-12-06 09:30")
	c.LastChaseAt = at("2026-12-06 08:00")
	var got []time.Time
	for i := 0; i < 3; i++ {
		n := r.NextChase(c, now)
		if n.IsZero() {
			t.Fatalf("chase %d: none", i+1)
		}
		got = append(got, n)
		r.MarkChased(c, n, false)
		now = n.Add(time.Minute)
	}
	windows := [][2]int{{8, 11}, {14, 17}, {19, 21}}
	for i, n := range got {
		h := n.In(zone).Hour()
		if h < windows[i][0] || h >= windows[i][1] || n.In(zone).Day() != 6 {
			t.Errorf("chase %d at %v, want inside %v on the 6th", i+1, n, windows[i])
		}
	}
	if n := r.NextChase(c, now); n.In(zone).Day() != 7 {
		t.Errorf("the fourth chase should move to the next day, got %v", n)
	}
	// Past seven days from the ad click, and no opt-in: nothing more.
	if n := r.NextChase(c, at("2026-12-12 09:01")); !n.IsZero() {
		t.Errorf("outside Meta's window without an opt-in, want no chase, got %v", n)
	}
	c.MarketingToken = "tok"
	if n := r.NextChase(c, at("2026-12-12 09:01")); n.IsZero() {
		t.Errorf("with a marketing opt-in the chase continues")
	}
}

// An inbox conversation that did not come from an ad only has the 24-hour
// window.
func TestWithoutAnAdOnly24Hours(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1", Source: "inbox"}
	r.OnCustomer(c, "hi", at("2026-12-05 09:00"))
	if ok, _ := r.CanWrite(c, at("2026-12-06 08:59")); !ok {
		t.Errorf("inside 24 hours the page may write")
	}
	if ok, _ := r.CanWrite(c, at("2026-12-06 09:01")); ok {
		t.Errorf("past 24 hours without an ad or opt-in the page may not write")
	}
}

func TestAPhoneNumberEndsTheChase(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1"}
	r.OnCustomer(c, "sđt em 0903.123.456 nhé", at("2026-12-05 09:00"))
	if c.Phone != "0903123456" {
		t.Fatalf("phone %q", c.Phone)
	}
	if n := r.NextChase(c, at("2026-12-05 12:00")); !n.IsZero() {
		t.Errorf("chased after the customer left a number")
	}
}

func TestAskingToStopEndsEverything(t *testing.T) {
	r := DefaultRules(zone)
	c := &Conversation{PSID: "u1"}
	if d := r.OnCustomer(c, "Đừng nhắn nữa nhé", at("2026-12-05 09:00")); d != Silent {
		t.Fatalf("want Silent, got %v", d)
	}
	if n := r.NextChase(c, at("2026-12-05 12:00")); !n.IsZero() {
		t.Errorf("chased after being asked to stop")
	}
}

func TestFindPhone(t *testing.T) {
	cases := map[string]string{
		"0903 123 456":           "0903123456",
		"+84 903 123 456":        "0903123456",
		"84903123456":            "0903123456",
		"liên hệ 0283.123.4567":  "",
		"giá 1.896.000.000 đồng": "",
		"zalo 0362-555-777 ạ":    "0362555777",
	}
	for in, want := range cases {
		if got := FindPhone(in); got != want {
			t.Errorf("FindPhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOneSalespersonPerCustomer(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 60; i++ {
		id := "psid" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		p := PersonaFor(id)
		if PersonaFor(id) != p {
			t.Fatal("the salesperson changed for the same customer")
		}
		seen[p.Name] = true
	}
	if len(seen) != 3 {
		t.Errorf("want all three names used, got %v", seen)
	}
}
