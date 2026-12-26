package application

import (
	"context"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-1/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-1/internal/domain"
)

// ConfirmOrderHandler implements command.Handler[commands.ConfirmOrder].
type ConfirmOrderHandler struct {
	Orders domain.OrderTxRunner
}

// Handle loads the Order aggregate, applies confirmation invariants, and saves changes
// within an explicit transaction.
func (h *ConfirmOrderHandler) Handle(ctx context.Context, cmd commands.ConfirmOrder) error {
	return h.Orders.WithinTx(ctx, func(txCtx context.Context, orders domain.OrderRepository) error {
		order, err := orders.Load(txCtx, cmd.OrderID)
		if err != nil {
			return err
		}
		if confirmErr := order.Confirm(); confirmErr != nil {
			return confirmErr
		}
		return orders.Save(txCtx, order)
	})
}
