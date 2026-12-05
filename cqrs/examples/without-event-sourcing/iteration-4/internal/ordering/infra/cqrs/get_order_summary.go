package cqrs

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/queries"
)

// GetOrderSummaryHandler queries the relational ordering tables directly without an intermediate read store.
type GetOrderSummaryHandler struct {
	DB *pgxpool.Pool
}

// Handle fetches one OrderSummary DTO directly from ordering.orders joined with ordering.customers.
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
			o.cancel_reason,
			o.fulfillment_carrier
		FROM ordering.orders o
		LEFT JOIN ordering.customers c ON c.customer_id = o.customer_id
		WHERE o.order_id = $1
	`, q.GetOrderId()).Scan(
		&summary.OrderId,
		&summary.CustomerName,
		&summary.Status,
		&totalCents,
		&summary.CancelReason,
		&summary.FulfillmentCarrier,
	)
	if err != nil {
		return nil, err
	}
	summary.DisplayTotal = fmt.Sprintf("$%.2f", float64(totalCents)/100.0)
	return &summary, nil
}
