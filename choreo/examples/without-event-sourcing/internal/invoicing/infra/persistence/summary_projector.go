package persistence

import (
	"context"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
)

// SQLSummaryProjector maintains invoicing.invoice_summaries inline inside the write transaction.
type SQLSummaryProjector struct{}

// Project upserts the current Invoice state into invoicing.invoice_summaries.
//
//nolint:gocritic // hugeParam: matches SummaryProjector value contract
func (SQLSummaryProjector) Project(ctx context.Context, tx pgx.Tx, state domain.Invoice, _ []any) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO invoicing.invoice_summaries (
			invoice_id,
			customer_id,
			status,
			total_cents,
			paid_cents,
			failure_reason,
			void_reason,
			version
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (invoice_id) DO UPDATE SET
			customer_id    = EXCLUDED.customer_id,
			status         = EXCLUDED.status,
			total_cents    = EXCLUDED.total_cents,
			paid_cents     = EXCLUDED.paid_cents,
			failure_reason = EXCLUDED.failure_reason,
			void_reason    = EXCLUDED.void_reason,
			version        = EXCLUDED.version
	`,
		state.ID,
		state.CustomerID,
		state.Status,
		state.TotalCents,
		state.PaidCents,
		state.FailureReason,
		state.VoidReason,
		state.Version,
	)
	return err
}
