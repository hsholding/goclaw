//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// SQLiteAntCRMDeliveryStore is the desktop-edition delivery ledger. It
// mirrors the PostgreSQL one in internal/store/pg/antcrm_deliveries.go.
type SQLiteAntCRMDeliveryStore struct {
	db *sql.DB
}

func NewAntCRMDeliveryStore(db *sql.DB) *SQLiteAntCRMDeliveryStore {
	return &SQLiteAntCRMDeliveryStore{db: db}
}

// Claim inserts the delivery, or reports that it was already there. INSERT OR
// IGNORE plus RowsAffected is the single-statement equivalent of PostgreSQL's
// ON CONFLICT DO NOTHING: two workers handed the same redelivery cannot both
// believe they are first.
func (s *SQLiteAntCRMDeliveryStore) Claim(ctx context.Context, d store.AntCRMDelivery) (bool, error) {
	received := d.ReceivedAt
	if received.IsZero() {
		received = time.Now()
	}
	var occurred any
	if d.OccurredAt != nil {
		occurred = *d.OccurredAt
	}
	var payload any
	if len(d.Payload) > 0 {
		payload = string(d.Payload)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO antcrm_webhook_deliveries
		   (delivery_id, event, occurred_at, received_at, payload)
		 VALUES (?, ?, ?, ?, ?)`,
		d.DeliveryID, d.Event, occurred, received, payload)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *SQLiteAntCRMDeliveryStore) MarkProcessed(ctx context.Context, deliveryID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE antcrm_webhook_deliveries SET processed_at = ? WHERE delivery_id = ?`,
		time.Now(), deliveryID)
	return err
}

func (s *SQLiteAntCRMDeliveryStore) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM antcrm_webhook_deliveries WHERE received_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListUnprocessed reads the deliveries a restart interrupted.
func (s *SQLiteAntCRMDeliveryStore) ListUnprocessed(ctx context.Context, since, before time.Time, limit int) ([]store.AntCRMDelivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT delivery_id, event, payload
		   FROM antcrm_webhook_deliveries
		  WHERE received_at >= ? AND received_at < ?
		    AND processed_at IS NULL AND payload IS NOT NULL
		  ORDER BY received_at
		  LIMIT ?`, since, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.AntCRMDelivery
	for rows.Next() {
		var d store.AntCRMDelivery
		var payload string
		if err := rows.Scan(&d.DeliveryID, &d.Event, &payload); err != nil {
			return nil, err
		}
		d.Payload = []byte(payload)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLiteAntCRMDeliveryStore) Release(ctx context.Context, deliveryID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM antcrm_webhook_deliveries WHERE delivery_id = ?`, deliveryID)
	return err
}
