-- Ledger of Ant CRM webhook deliveries already accepted.
--
-- Ant CRM retries a delivery until it gets a 2xx, and its admin screen can
-- resend a delivery that already succeeded. Both arrive with the same
-- X-Ant-Delivery id. Without a record that survives a restart, a redelivery
-- after one would message a real person a second time — the one failure this
-- whole path exists to prevent.
--
-- Rows are kept far longer than any retry window, then swept. The table is
-- integration plumbing rather than tenant data: one gateway talks to one CRM
-- organisation, configured by environment. If a second organisation is ever
-- connected, the key becomes (tenant, delivery).
CREATE TABLE antcrm_webhook_deliveries (
    delivery_id  TEXT PRIMARY KEY,
    event        TEXT NOT NULL,
    occurred_at  TIMESTAMPTZ,
    received_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ,
    payload      JSONB
);

-- For the sweep that drops rows older than the retention window.
CREATE INDEX idx_antcrm_deliveries_received ON antcrm_webhook_deliveries(received_at);
