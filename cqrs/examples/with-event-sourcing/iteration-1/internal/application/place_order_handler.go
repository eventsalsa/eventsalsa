package application

import (
	"context"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-1/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-1/internal/domain"
)

// PlaceOrderHandler implements command.Handler[commands.PlaceOrder].
type PlaceOrderHandler struct {
	Orders domain.OrderTxRunner
}

// Handle creates a new Order aggregate and persists it within an explicit transaction.
func (h *PlaceOrderHandler) Handle(ctx context.Context, cmd commands.PlaceOrder) error {
	order, err := domain.PlaceOrder(cmd.OrderID, cmd.CustomerID, cmd.TotalCents)
	if err != nil {
		return err
	}
	return h.Orders.WithinTx(ctx, func(txCtx context.Context, orders domain.OrderRepository) error {
		return orders.Save(txCtx, order)
	})
}
