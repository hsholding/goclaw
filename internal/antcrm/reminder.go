package antcrm

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Reminder nudges a salesperson shortly before an appointment.
//
// The CRM already sends a hard reminder of its own. This is the soft one: it
// comes from the bot the salesperson talks to, carries who the customer is,
// and leaves them somewhere to reply. Both layers run — that was the owner's
// call, and the two say different things.
//
// Not reminding twice is the whole difficulty. The loop wakes repeatedly and
// the same appointment keeps coming back, the gateway restarts, the CRM
// resends events. So every reminder is claimed in the same durable ledger the
// webhook receiver uses, under a key that includes the appointment's time:
// move the appointment and it earns a fresh reminder, leave it alone and it
// never fires twice.
type Reminder struct {
	Client *Client
	Send   SendFunc
	// Claim records that one reminder has been sent and reports whether this
	// caller was the first. The webhook ledger provides it.
	Claim func(ctx context.Context, key, label string) (first bool, err error)
	// Release gives a claim back when the reminder could not be queued, so
	// the next sweep tries again instead of the appointment going unreminded
	// because of one full queue. Nil leaves a failed reminder unsent.
	Release func(ctx context.Context, key string) error
	// People lists the person codes to check. Only people linked to the bot
	// can be reminded by it.
	People func(ctx context.Context) []string

	// Lead is how far ahead of an appointment to nudge.
	Lead time.Duration
	// Every is how often to look.
	Every time.Duration

	now func() time.Time
}

// Defaults chosen so a person has time to prepare but the nudge still feels
// like it is about now.
const (
	defaultLead  = 30 * time.Minute
	defaultEvery = 5 * time.Minute
)

func NewReminder(c *Client, send SendFunc, claim func(context.Context, string, string) (bool, error), people func(context.Context) []string) *Reminder {
	return &Reminder{
		Client: c, Send: send, Claim: claim, People: people,
		Lead: defaultLead, Every: defaultEvery, now: time.Now,
	}
}

// Run checks for appointments until ctx is done.
func (r *Reminder) Run(ctx context.Context) {
	if r.Client == nil || r.Send == nil || r.Claim == nil || r.People == nil {
		slog.Info("antcrm reminder: not configured, soft reminders are off")
		return
	}
	slog.Info("antcrm reminder started", "lead", r.Lead, "every", r.Every)
	t := time.NewTicker(r.Every)
	defer t.Stop()
	for {
		r.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep sends whatever is due now. Exported so a test can run one pass.
func (r *Reminder) Sweep(ctx context.Context) {
	now := r.clock()
	// A window that starts slightly in the past catches anything a slow or
	// skipped tick would otherwise step over entirely.
	from := now.Add(-r.Every)
	to := now.Add(r.Lead)

	for _, person := range r.People(ctx) {
		appts, err := r.Client.Appointments(ctx, person, AppointmentQuery{
			From: from, To: to, AssigneeID: "me", Status: ApptScheduled,
		})
		if err != nil {
			// A person who lost CRM access is an expected state, not a fault.
			if IsCode(err, CodeActorNotLinked) || IsCode(err, CodeForbiddenActor) {
				continue
			}
			slog.Warn("antcrm reminder: cannot read appointments", "person", person, "error", err)
			continue
		}
		for _, a := range appts {
			r.remind(ctx, person, a)
		}
	}
}

func (r *Reminder) remind(ctx context.Context, person string, a Appointment) {
	if !a.Open() {
		return
	}
	// The time is part of the key: a rescheduled appointment is a new thing
	// to be reminded about, the same one is not.
	key := fmt.Sprintf("remind:%s:%d", a.ID, a.At.Unix())
	first, err := r.Claim(ctx, key, "appointment_reminder")
	if err != nil {
		slog.Warn("antcrm reminder: cannot record the reminder, skipping to avoid a repeat",
			"appointment", a.ID, "error", err)
		return
	}
	if !first {
		return
	}
	if err := r.Send(ctx, person, composeReminder(a, r.clock())); err != nil {
		slog.Warn("antcrm reminder: could not reach the person",
			"person", person, "appointment", a.ID, "error", err)
		if r.Release != nil {
			if rErr := r.Release(ctx, key); rErr != nil {
				slog.Warn("antcrm reminder: could not give the claim back", "appointment", a.ID, "error", rErr)
			}
		}
		return
	}
	slog.Info("antcrm reminder: nudged", "person", person, "appointment", a.ID, "at", a.At)
}

func (r *Reminder) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// composeReminder writes the nudge. It says who, when and what — and asks for
// the outcome, because the answer is what keeps the CRM current.
func composeReminder(a Appointment, now time.Time) string {
	var b strings.Builder
	name := a.Customer.Name()

	mins := int(a.At.Sub(now).Round(time.Minute).Minutes())
	switch {
	case mins <= 0:
		fmt.Fprintf(&b, "⏰ **Đến giờ hẹn với %s**", name)
	case mins < 60:
		fmt.Fprintf(&b, "⏰ **%d phút nữa** đến hẹn với **%s**", mins, name)
	default:
		fmt.Fprintf(&b, "⏰ Hẹn với **%s** lúc **%s**", name, a.At.In(Zone).Format("15:04 02/01"))
	}

	var bits []string
	if a.Title != "" && a.Title != name {
		bits = append(bits, a.Title)
	}
	if a.Customer.Phone != "" {
		bits = append(bits, a.Customer.Phone)
	}
	if a.Location != nil && *a.Location != "" {
		bits = append(bits, *a.Location)
	}
	if len(bits) > 0 {
		fmt.Fprintf(&b, "\n{small}%s{/small}", strings.Join(bits, " · "))
	}
	b.WriteString("\n{small}Xong rồi thì nhắn em kết quả để em ghi vào hồ sơ khách.{/small}")
	return b.String()
}
