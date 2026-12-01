package queries

import (
	"context"

	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/queries"
)

// GetOrderSummaryHandler serves read queries directly from Ordering's async SummaryStore.
type GetOrderSummaryHandler struct {
	Store *SummaryStore
}

// Handle fetches the projected OrderSummary view for one order ID.
func (h *GetOrderSummaryHandler) Handle(
	_ context.Context,
	q *orderingqueries.GetOrderSummary,
) (*orderingqueries.OrderSummary, error) {
	if h == nil || h.Store == nil || q == nil {
		return nil, ErrEmptyQuery
	}
	return h.Store.Select(q.GetOrderId())
}
