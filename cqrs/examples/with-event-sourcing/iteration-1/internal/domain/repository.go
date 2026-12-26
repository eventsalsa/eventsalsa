package domain

import "context"

// OrderRepository defines write-side persistence operations bound to an active transaction.
type OrderRepository interface {
	Load(ctx context.Context, orderID string) (*Order, error)
	Save(ctx context.Context, order *Order) error
}

// OrderTxRunner executes a unit of work against an explicitly scoped OrderRepository transaction.
type OrderTxRunner interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context, orders OrderRepository) error) error
}
