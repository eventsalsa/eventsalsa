package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// OutboxWriter persists emitted domain events into the module's SQL outbox inside tx.
type OutboxWriter func(ctx context.Context, tx pgx.Tx, orderID string, emitted []any) error

// ErrNilOutboxWriter indicates OrderRepository was constructed without an outbox writer.
var ErrNilOutboxWriter = errors.New("ordering persistence: outbox writer cannot be nil")

// OrderRepository manages transactional Order state persistence and outbox emission in ordering.*.
type OrderRepository struct {
	pool   *pgxpool.Pool
	outbox OutboxWriter
}

// NewOrderRepository constructs an Ordering repository backed by pool and outbox.
func NewOrderRepository(pool *pgxpool.Pool, outbox OutboxWriter) (*OrderRepository, error) {
	if pool == nil {
		return nil, cqrspersistence.ErrNilRepository
	}
	if outbox == nil {
		return nil, ErrNilOutboxWriter
	}
	return &OrderRepository{
		pool:   pool,
		outbox: outbox,
	}, nil
}

// Adapter wraps OrderRepository into an eventsalsa persistence.Adapter committing state updates
// and Watermill outbox messages inside a single PostgreSQL transaction.
func (r *OrderRepository) Adapter(decider cqrspersistence.Decider[domain.Order, any]) cqrspersistence.Adapter[domain.Order, any] {
	return cqrspersistence.NewAdapter(
		func(ctx context.Context, id string, decide func(domain.Order) ([]any, error)) error {
			return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
				state, version, err := queryOrder(ctx, tx, id, true)
				if errors.Is(err, cqrspersistence.ErrNotFound) {
					state = decider.Initial(id)
					version = 0
					err = nil
				}
				if err != nil {
					return err
				}

				emitted, err := decide(state)
				if err != nil {
					return err
				}
				if len(emitted) == 0 {
					return nil
				}

				nextState := state
				for i := range emitted {
					nextState = decider.Evolve(nextState, emitted[i])
				}

				if saveErr := saveOrder(ctx, tx, version, &nextState); saveErr != nil {
					return saveErr
				}
				return r.outbox(ctx, tx, nextState.ID, emitted)
			})
		},
	)
}

type orderRowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func queryOrder(ctx context.Context, q orderRowQuerier, orderID string, forUpdate bool) (domain.Order, int64, error) {
	sqlText := `
		SELECT
			order_id,
			customer_id,
			status,
			total_cents,
			paid_amount_cents,
			cancel_reason,
			fulfillment_carrier,
			version
		FROM ordering.orders
		WHERE order_id = $1
	`
	if forUpdate {
		sqlText += " FOR UPDATE"
	}

	var o domain.Order
	var version int64
	err := q.QueryRow(ctx, sqlText, orderID).Scan(
		&o.ID,
		&o.CustomerID,
		&o.Status,
		&o.TotalCents,
		&o.PaidAmountCents,
		&o.CancelReason,
		&o.FulfillmentCarrier,
		&version,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Order{}, 0, cqrspersistence.ErrNotFound
	}
	if err != nil {
		return domain.Order{}, 0, err
	}
	return o, version, nil
}

func saveOrder(ctx context.Context, tx pgx.Tx, expectedVersion int64, o *domain.Order) error {
	if expectedVersion == 0 {
		tag, err := tx.Exec(ctx, `
			INSERT INTO ordering.orders (
				order_id,
				customer_id,
				status,
				total_cents,
				paid_amount_cents,
				cancel_reason,
				fulfillment_carrier,
				version
			) VALUES ($1, $2, $3, $4, $5, $6, $7, 1)
			ON CONFLICT (order_id) DO NOTHING
		`,
			o.ID,
			o.CustomerID,
			o.Status,
			o.TotalCents,
			o.PaidAmountCents,
			o.CancelReason,
			o.FulfillmentCarrier,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cqrspersistence.ErrConcurrencyConflict
		}
		return nil
	}

	tag, err := tx.Exec(ctx, `
		UPDATE ordering.orders
		SET customer_id         = $2,
			status              = $3,
			total_cents         = $4,
			paid_amount_cents   = $5,
			cancel_reason       = $6,
			fulfillment_carrier = $7,
			version             = $8 + 1
		WHERE order_id = $1 AND version = $8
	`,
		o.ID,
		o.CustomerID,
		o.Status,
		o.TotalCents,
		o.PaidAmountCents,
		o.CancelReason,
		o.FulfillmentCarrier,
		expectedVersion,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return cqrspersistence.ErrConcurrencyConflict
	}
	return nil
}
