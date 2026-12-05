package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// CreateOrder initializes a new draft order before adding items.
type CreateOrder struct {
	OrderID    string
	CustomerID string
}

// DecideCreateOrder validates creation invariants and emits events.OrderCreated.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideCreateOrder(state Order, cmd CreateOrder) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyCreated
	}
	if strings.TrimSpace(cmd.CustomerID) == "" {
		return nil, ErrEmptyCustomerID
	}
	return []any{events.OrderCreated{
		CustomerID: cmd.CustomerID,
	}}, nil
}
