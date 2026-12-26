package cqrs

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	orderingpublic "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
)

// GetOrderSummaryHandler queries ordering.order_summaries joined with ordering.customers.
type GetOrderSummaryHandler struct {
	DB *pgxpool.Pool
}

// Handle fetches one OrderSummary DTO from projected tables without loading event streams.
func (h *GetOrderSummaryHandler) Handle(
	ctx context.Context,
	q *orderingqueries.GetOrderSummary,
) (*orderingqueries.OrderSummary, error) {
	if h == nil || h.DB == nil {
		return nil, ErrMissingDB
	}
	if q == nil {
		return nil, ErrEmptyQuery
	}

	var totalCents int64
	var summary orderingqueries.OrderSummary
	err := h.DB.QueryRow(ctx, `
		SELECT
			o.order_id,
			COALESCE(c.full_name, o.customer_id),
			o.status,
			o.total_cents,
			o.item_count,
			o.cancel_reason,
			o.fulfillment_carrier,
			o.version
		FROM ordering.order_summaries o
		LEFT JOIN ordering.customers c ON c.customer_id = o.customer_id
		WHERE o.order_id = $1
	`, q.GetOrderId()).Scan(
		&summary.OrderId,
		&summary.CustomerName,
		&summary.Status,
		&totalCents,
		&summary.ItemCount,
		&summary.CancelReason,
		&summary.FulfillmentCarrier,
		&summary.Version,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, orderingpublic.ErrOrderNotFound
		}
		return nil, err
	}
	summary.DisplayTotal = fmt.Sprintf("$%.2f", float64(totalCents)/100.0)
	return &summary, nil
}
