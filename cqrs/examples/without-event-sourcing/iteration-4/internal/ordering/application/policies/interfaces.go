package policies

import (
	"context"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

// OrderReader loads current Order decision state for cross-fact policy evaluation.
type OrderReader interface {
	Load(ctx context.Context, orderID string) (domain.Order, error)
}

// CommandDispatcher dispatches Ordering domain commands through the module's bus.
type CommandDispatcher interface {
	Dispatch(ctx context.Context, cmd any) error
}
