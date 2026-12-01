package antcrm

import "testing"

const ownKey = "key-goclaw"

func codes(ns []Notice) map[string]NoticeRole {
	out := map[string]NoticeRole{}
	for _, n := range ns {
		out[n.PersonCode] = n.Role
	}
	return out
}

func assigned(actor Actor, truoc, sau *Person) *Envelope {
	return &Envelope{
		Event: EventAssigned,
		Data: Data{
			Actor:    actor,
			Customer: Customer{ID: "c1", FullName: "Khách A"},
			Truoc:    truoc,
			Sau:      sau,
		},
	}
}

var (
	thao  = &Person{UserID: "u-thao", FullName: "Tạ Văn Thảo", PersonCode: "HS0009"}
	ngoan = &Person{UserID: "u-ngoan", FullName: "Ngoán", PersonCode: "HS0010"}
	phap  = &Person{UserID: "u-phap", FullName: "Trịnh Minh Pháp", PersonCode: "HS0006"}
)

// Somebody handed a customer must be told, and so must the person it was
// taken from — otherwise they go on believing it is still theirs.
func TestBothSidesOfAHandoverAreTold(t *testing.T) {
	ev := assigned(Actor{Type: "user", UserID: "u-phap", Name: "Trịnh Minh Pháp"}, ngoan, thao)
	got := codes(Recipients(ev, ownKey))

	if got["HS0009"] != RoleReceived {
		t.Errorf("the new owner was not told they received it: %v", got)
	}
	if got["HS0010"] != RoleLost {
		t.Errorf("the previous owner was not told it was taken off them: %v", got)
	}
}

// The person who gave the order is mid-conversation with the bot and has
// already been answered. Messaging them again is noise, and when the bot acted
// for them it is a loop.
func TestThePersonWhoGaveTheOrderIsNotToldAgain(t *testing.T) {
	ev := assigned(Actor{
		Type:       "bot",
		Name:       "API: GoClaw Khởi Tâm",
		APIKeyID:   ownKey,
		OnBehalfOf: phap,
	}, phap, thao)

	got := codes(Recipients(ev, ownKey))
	if _, told := got["HS0006"]; told {
		t.Error("the person who gave the order was messaged about their own order")
	}
	if got["HS0009"] != RoleReceived {
		t.Errorf("the person who received the customer was not told: %v", got)
	}
}

// The old rule — "ignore anything a bot did" — silently broke the main case:
// anh Pháp tells the bot to give a customer to Thảo, and Thảo never hears.
func TestWorkDoneByTheBotStillNotifiesEveryoneElse(t *testing.T) {
	ev := assigned(Actor{
		Type:       "bot",
		Name:       "API: GoClaw Khởi Tâm",
		APIKeyID:   ownKey,
		OnBehalfOf: phap,
	}, ngoan, thao)

	got := codes(Recipients(ev, ownKey))
	if len(got) != 2 {
		t.Fatalf("want both Thảo and Ngoán told, got %v", got)
	}
}

// A different bot's key did not take its orders from here, so nobody here has
// been told yet — including the person that key acted for.
func TestAnotherBotsWorkIsTreatedLikeAnyOtherChange(t *testing.T) {
	ev := assigned(Actor{
		Type:       "bot",
		Name:       "API: Đối tác khác",
		APIKeyID:   "key-someone-else",
		OnBehalfOf: phap,
	}, phap, thao)

	got := codes(Recipients(ev, ownKey))
	if got["HS0006"] != RoleLost {
		t.Errorf("the previous owner was skipped although this gateway never told them: %v", got)
	}
}

// Ant CRM fills in a person code only for people linked to this bot. Everyone
// else cannot be reached on Zalo at all, so they are skipped rather than
// guessed at by name.
func TestSomebodyWithNoPersonCodeIsSkipped(t *testing.T) {
	unlinked := &Person{UserID: "u-vy", FullName: "Vỹ"} // no PersonCode
	ev := assigned(Actor{Type: "user", Name: "Trịnh Minh Pháp"}, unlinked, thao)

	got := codes(Recipients(ev, ownKey))
	if len(got) != 1 || got["HS0009"] != RoleReceived {
		t.Errorf("want only Thảo told, got %v", got)
	}
	for _, n := range Recipients(ev, ownKey) {
		if n.PersonCode == "" {
			t.Error("a notice was produced with no person code to send it to")
		}
	}
}

func TestAddingAndRemovingAJointCarerTellsThatPerson(t *testing.T) {
	base := func(change string) *Envelope {
		return &Envelope{Event: EventCareChanged, Data: Data{
			Actor:    Actor{Type: "user", Name: "Trịnh Minh Pháp"},
			Customer: Customer{ID: "c1", FullName: "Khách A"},
			Change:   change,
			User:     thao,
		}}
	}
	if got := codes(Recipients(base("added"), ownKey)); got["HS0009"] != RoleAddedCare {
		t.Errorf("added: %v", got)
	}
	if got := codes(Recipients(base("removed"), ownKey)); got["HS0009"] != RoleRemovedCare {
		t.Errorf("removed: %v", got)
	}
	// An unknown change word must not silently notify anybody.
	if got := Recipients(base("shuffled"), ownKey); len(got) != 0 {
		t.Errorf("an unrecognised change produced notices: %v", got)
	}
}

func TestAnEventWithNobodyReachableProducesNothing(t *testing.T) {
	ev := assigned(Actor{Type: "user", Name: "ai đó"}, nil, nil)
	if got := Recipients(ev, ownKey); len(got) != 0 {
		t.Errorf("got %v, want no notices", got)
	}
	if got := Recipients(nil, ownKey); len(got) != 0 {
		t.Errorf("a nil event produced notices: %v", got)
	}
}

// The message says who made the change. When a bot acted for somebody, the
// person's name is what matters — "Khởi Tâm gave you a customer" is useless.
func TestTheMessageNamesThePersonBehindTheChange(t *testing.T) {
	ev := assigned(Actor{
		Type: "bot", Name: "API: GoClaw Khởi Tâm", APIKeyID: ownKey, OnBehalfOf: phap,
	}, ngoan, thao)

	for _, n := range Recipients(ev, ownKey) {
		if n.By != "Trịnh Minh Pháp" {
			t.Errorf("By = %q, want the person who gave the order", n.By)
		}
	}
}
