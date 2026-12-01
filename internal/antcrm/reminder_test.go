package antcrm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type reminderRig struct {
	sent    []string
	persons []string
	claimed map[string]int
	mu      sync.Mutex
	appts   []Appointment
	srv     *httptest.Server
}

func newRig(t *testing.T, appts ...Appointment) *reminderRig {
	t.Helper()
	rig := &reminderRig{claimed: map[string]int{}, appts: appts}
	rig.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": rig.appts})
	}))
	t.Cleanup(rig.srv.Close)
	return rig
}

func (rig *reminderRig) reminder(now time.Time) *Reminder {
	r := NewReminder(
		NewClient(rig.srv.URL, "k"),
		func(_ context.Context, person, text string) error {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			rig.sent = append(rig.sent, person+"|"+text)
			return nil
		},
		func(_ context.Context, key, _ string) (bool, error) {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			rig.claimed[key]++
			return rig.claimed[key] == 1, nil
		},
		func(context.Context) []string { return []string{"HS0009"} },
	)
	r.now = func() time.Time { return now }
	return r
}

func appt(id string, at time.Time, status string) Appointment {
	return Appointment{
		ID: id, At: at, Status: status, Title: "Gọi lại khách", Type: "call",
		Customer: ApptCustomer{ID: "c1", FullName: "Vân Anh", Phone: "0909483797"},
	}
}

// The loop wakes every few minutes and the same appointment keeps coming
// back. Reminding on each pass would make the bot a nuisance, and a nuisance
// gets muted.
func TestTheSameAppointmentIsOnlyRemindedOnce(t *testing.T) {
	now := time.Now()
	rig := newRig(t, appt("a1", now.Add(20*time.Minute), ApptScheduled))
	r := rig.reminder(now)

	for range 5 {
		r.Sweep(context.Background())
	}
	if len(rig.sent) != 1 {
		t.Errorf("sent %d reminders for one appointment, want 1", len(rig.sent))
	}
}

// Moving an appointment makes it a new thing to be reminded about — the old
// nudge said the wrong time.
func TestAMovedAppointmentEarnsAFreshReminder(t *testing.T) {
	now := time.Now()
	rig := newRig(t, appt("a1", now.Add(20*time.Minute), ApptScheduled))
	r := rig.reminder(now)
	r.Sweep(context.Background())

	// Rescheduled: same id, different time.
	rig.appts = []Appointment{appt("a1", now.Add(25*time.Minute), ApptScheduled)}
	r.Sweep(context.Background())

	if len(rig.sent) != 2 {
		t.Errorf("sent %d, want 2 — the new time deserves its own nudge", len(rig.sent))
	}
}

// An appointment already dealt with must not be nudged about.
func TestClosedAppointmentsAreNotRemindedAbout(t *testing.T) {
	now := time.Now()
	for _, st := range []string{ApptDone, ApptCancelled, ApptNoShow} {
		rig := newRig(t, appt("a-"+st, now.Add(10*time.Minute), st))
		rig.reminder(now).Sweep(context.Background())
		if len(rig.sent) != 0 {
			t.Errorf("status %q was reminded about: %v", st, rig.sent)
		}
	}
}

// If the ledger cannot be written the reminder is skipped, not sent: a repeat
// nudge is worse than a missed one, because the person stops reading them.
func TestWhenTheLedgerFailsNothingIsSent(t *testing.T) {
	now := time.Now()
	rig := newRig(t, appt("a1", now.Add(10*time.Minute), ApptScheduled))
	r := rig.reminder(now)
	r.Claim = func(context.Context, string, string) (bool, error) {
		return false, fmt.Errorf("database down")
	}
	r.Sweep(context.Background())

	if len(rig.sent) != 0 {
		t.Errorf("sent anyway: %v", rig.sent)
	}
}

// The nudge has to carry enough to act on without opening anything.
func TestTheNudgeSaysWhoWhenAndHowToReach(t *testing.T) {
	now := time.Now()
	rig := newRig(t, appt("a1", now.Add(20*time.Minute), ApptScheduled))
	rig.reminder(now).Sweep(context.Background())

	if len(rig.sent) != 1 {
		t.Fatalf("want one reminder, got %d", len(rig.sent))
	}
	msg := rig.sent[0]
	for _, want := range []string{"HS0009", "Vân Anh", "0909483797", "20 phút"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the nudge does not mention %q: %s", want, msg)
		}
	}
	// It asks for the outcome, because that answer is what keeps the CRM current.
	if !strings.Contains(msg, "kết quả") {
		t.Errorf("the nudge does not ask how it went: %s", msg)
	}
}

// Somebody who lost CRM access is an expected state, not a fault to log and
// certainly not a reason to stop checking everybody else.
func TestAPersonWithoutAccessIsSkippedQuietly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":{"code":"actor_not_linked","message":"x"}}`))
	}))
	defer srv.Close()

	var sent int
	r := NewReminder(NewClient(srv.URL, "k"),
		func(context.Context, string, string) error { sent++; return nil },
		func(context.Context, string, string) (bool, error) { return true, nil },
		func(context.Context) []string { return []string{"HS0009", "HS0010"} })

	r.Sweep(context.Background()) // must not panic, must send nothing
	if sent != 0 {
		t.Errorf("sent %d reminders for people with no access", sent)
	}
}
