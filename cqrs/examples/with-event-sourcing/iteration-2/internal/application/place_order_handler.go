package application

import (
	"context"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/domain"
)

// PlaceOrderHandler implements command.Handler[PlaceOrder].
type PlaceOrderHandler struct {
	Orders domain.OrderTxRunner
}

// Handle creates a new Order aggregate and persists it within an explicit transaction.
func (h *PlaceOrderHandler) Handle(ctx context.Context, cmd PlaceOrder) error {
	order, err := domain.PlaceOrder(cmd.OrderID, cmd.CustomerID, cmd.TotalCents)
	if err != nil {
		return err
	}
	return h.Orders.WithinTx(ctx, func(txCtx context.Context, orders domain.OrderRepository) error {
		return orders.Save(txCtx, order)
	})
}
