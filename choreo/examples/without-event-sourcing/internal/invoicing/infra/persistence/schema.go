package persistence

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureSchema creates the state-based invoicing schema, aggregate table, inline summary projection,
// and transactional outbox table.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS invoicing;

		CREATE TABLE IF NOT EXISTS invoicing.invoices (
			invoice_id     TEXT PRIMARY KEY,
			customer_id    TEXT NOT NULL,
			customer_email TEXT NOT NULL,
			tax_id         TEXT NOT NULL,
			status         TEXT NOT NULL,
			total_cents    BIGINT NOT NULL,
			paid_cents     BIGINT NOT NULL DEFAULT 0,
			failure_reason TEXT NOT NULL DEFAULT '',
			void_reason    TEXT NOT NULL DEFAULT '',
			version        BIGINT NOT NULL
		);

		CREATE TABLE IF NOT EXISTS invoicing.invoice_summaries (
			invoice_id     TEXT PRIMARY KEY,
			customer_id    TEXT NOT NULL,
			status         TEXT NOT NULL,
			total_cents    BIGINT NOT NULL,
			paid_cents     BIGINT NOT NULL DEFAULT 0,
			failure_reason TEXT NOT NULL DEFAULT '',
			void_reason    TEXT NOT NULL DEFAULT '',
			version        BIGINT NOT NULL
		);

		CREATE TABLE IF NOT EXISTS invoicing.outbox_events (
			seq           BIGSERIAL PRIMARY KEY,
			event_id      UUID NOT NULL,
			invoice_id    TEXT NOT NULL,
			event_type    TEXT NOT NULL,
			event_version INT NOT NULL,
			payload       JSONB NOT NULL,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`)
	return err
}
