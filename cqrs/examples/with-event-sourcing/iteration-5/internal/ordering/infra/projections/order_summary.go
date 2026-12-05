package projections

import (
	"context"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/store"
)

// OrderSummaryProjection maintains ordering.order_summaries inline inside the write transaction.
type OrderSummaryProjection struct{}

// Name returns the projection identifier.
func (*OrderSummaryProjection) Name() string {
	return "ordering_order_summaries"
}

// Handle applies one persisted event onto ordering.order_summaries inside tx.
//
//nolint:gocritic // hugeParam: matches postgres.Projection contract
func (*OrderSummaryProjection) Handle(ctx context.Context, tx pgx.Tx, ev store.PersistedEvent) error {
	domainEv, err := persistence.FromESEvent(ev)
	if err != nil {
		return err
	}
	switch d := domainEv.(type) {
	case events.OrderCreated:
		_, execErr := tx.Exec(ctx, `
			INSERT INTO ordering.order_summaries (
				order_id, customer_id, status, total_cents, paid_amount_cents, item_count, version
			) VALUES ($1, $2, $3, 0, 0, 0, $4)
			ON CONFLICT (order_id) DO UPDATE
			SET customer_id = EXCLUDED.customer_id,
				status      = EXCLUDED.status,
				version     = EXCLUDED.version
			WHERE ordering.order_summaries.version < EXCLUDED.version
		`, ev.StreamID, d.CustomerID, domain.StatusDraft, ev.StreamVersion)
		return execErr
	case events.OrderItemAdded:
		lineTotal := d.UnitCents * d.Quantity
		_, execErr := tx.Exec(ctx, `
			UPDATE ordering.order_summaries
			SET total_cents = ordering.order_summaries.total_cents + $2,
				item_count  = ordering.order_summaries.item_count + $3,
				version     = $4
			WHERE order_id = $1 AND version < $4
		`, ev.StreamID, lineTotal, d.Quantity, ev.StreamVersion)
		return execErr
	case events.OrderPlaced:
		_, execErr := tx.Exec(ctx, `
			UPDATE ordering.order_summaries
			SET status      = $2,
				total_cents = $3,
				version     = $4
			WHERE order_id = $1 AND version < $4
		`, ev.StreamID, domain.StatusPlaced, d.TotalCents, ev.StreamVersion)
		return execErr
	case events.OrderConfirmed:
		_, execErr := tx.Exec(ctx, `
			UPDATE ordering.order_summaries
			SET status            = $2,
				paid_amount_cents = $3,
				version           = $4
			WHERE order_id = $1 AND version < $4
		`, ev.StreamID, domain.StatusConfirmed, d.PaidAmountCents, ev.StreamVersion)
		return execErr
	case events.OrderCanceled:
		_, execErr := tx.Exec(ctx, `
			UPDATE ordering.order_summaries
			SET status        = $2,
				cancel_reason = $3,
				version       = $4
			WHERE order_id = $1 AND version < $4
		`, ev.StreamID, domain.StatusCanceled, d.Reason, ev.StreamVersion)
		return execErr
	case events.FulfillmentRequested:
		_, execErr := tx.Exec(ctx, `
			UPDATE ordering.order_summaries
			SET status              = $2,
				fulfillment_carrier = $3,
				version             = $4
			WHERE order_id = $1 AND version < $4
		`, ev.StreamID, domain.StatusFulfillmentRequested, d.Carrier, ev.StreamVersion)
		return execErr
	default:
		return nil
	}
}
