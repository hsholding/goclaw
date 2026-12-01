package pg

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// PGAntCRMDeliveryStore is the PostgreSQL delivery ledger.
type PGAntCRMDeliveryStore struct {
	db *sql.DB
}

func NewAntCRMDeliveryStore(db *sql.DB) *PGAntCRMDeliveryStore {
	return &PGAntCRMDeliveryStore{db: db}
}

// Claim inserts the delivery, or reports that it was already there.
//
// ON CONFLICT DO NOTHING makes the check and the insert a single statement:
// two workers handed the same redelivery cannot both believe they are first,
// which is what stops a person being messaged twice.
func (s *PGAntCRMDeliveryStore) Claim(ctx context.Context, d store.AntCRMDelivery) (bool, error) {
	received := d.ReceivedAt
	if received.IsZero() {
		received = time.Now()
	}
	var inserted bool
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO antcrm_webhook_deliveries (delivery_id, event, occurred_at, received_at, payload)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (delivery_id) DO NOTHING
		 RETURNING true`,
		d.DeliveryID, d.Event, d.OccurredAt, received, nilBytes(d.Payload),
	).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // already recorded
	}
	if err != nil {
		return false, err
	}
	return inserted, nil
}

func (s *PGAntCRMDeliveryStore) MarkProcessed(ctx context.Context, deliveryID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE antcrm_webhook_deliveries SET processed_at = now() WHERE delivery_id = $1`,
		deliveryID)
	return err
}

func (s *PGAntCRMDeliveryStore) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM antcrm_webhook_deliveries WHERE received_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// nilBytes keeps an empty payload out of the column as NULL rather than as
// an empty JSON value, which would not parse on the way back.
func nilBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// ListUnprocessed reads the deliveries a restart interrupted. received_at is
// indexed (idx_antcrm_deliveries_received) and the window is short, so this
// touches a handful of rows.
func (s *PGAntCRMDeliveryStore) ListUnprocessed(ctx context.Context, since, before time.Time, limit int) ([]store.AntCRMDelivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT delivery_id, event, received_at, payload
		   FROM antcrm_webhook_deliveries
		  WHERE received_at >= $1 AND received_at < $2
		    AND processed_at IS NULL AND payload IS NOT NULL
		  ORDER BY received_at
		  LIMIT $3`, since, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.AntCRMDelivery
	for rows.Next() {
		var d store.AntCRMDelivery
		if err := rows.Scan(&d.DeliveryID, &d.Event, &d.ReceivedAt, &d.Payload); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PGAntCRMDeliveryStore) Release(ctx context.Context, deliveryID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM antcrm_webhook_deliveries WHERE delivery_id = $1`, deliveryID)
	return err
}
