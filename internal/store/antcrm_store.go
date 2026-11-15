package store

import (
	"context"
	"time"
)

// AntCRMDelivery is one webhook delivery the gateway has accepted.
type AntCRMDelivery struct {
	DeliveryID  string
	Event       string
	OccurredAt  *time.Time
	ReceivedAt  time.Time
	ProcessedAt *time.Time
	Payload     []byte
}

// AntCRMDeliveryStore records which Ant CRM webhook deliveries have been
// accepted, so a redelivery is recognised rather than acted on twice.
//
// Ant CRM retries until it receives a 2xx and can resend a delivery that
// already succeeded, both with the same id. The record has to outlive a
// gateway restart: an in-memory set would forget, and the next redelivery
// would message a real person a second time.
type AntCRMDeliveryStore interface {
	// Claim records a delivery as accepted. It reports whether this call was
	// the first to do so; false means the delivery was already recorded and
	// must not be acted on again.
	//
	// The check and the insert are one atomic step, so two deliveries racing
	// on the same id cannot both be told they are first.
	Claim(ctx context.Context, d AntCRMDelivery) (first bool, err error)

	// MarkProcessed notes that the work for a delivery finished. It is for
	// operators reading the ledger; Claim alone decides what runs.
	MarkProcessed(ctx context.Context, deliveryID string) error

	// PurgeBefore drops records older than cutoff and returns how many went.
	PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error)

	// ListUnprocessed returns deliveries that were accepted between since and
	// before, carry a payload, and whose work never finished — the ones a
	// restart cut short. Oldest first.
	ListUnprocessed(ctx context.Context, since, before time.Time, limit int) ([]AntCRMDelivery, error)

	// Release forgets a claim, so the same key can be claimed again. For a
	// claim whose work failed in a way worth another attempt.
	Release(ctx context.Context, deliveryID string) error
}
