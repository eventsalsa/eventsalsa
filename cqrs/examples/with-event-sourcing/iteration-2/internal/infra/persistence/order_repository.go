package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/domain"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

const streamTypeOrder = "Order"

// ErrNilPool indicates OrderRepository.WithinTx was invoked without a PostgreSQL pool.
var ErrNilPool = errors.New("order repository pool cannot be nil")

// ErrNilTx indicates a tx-scoped OrderRepository operation was invoked without an active pgx.Tx.
var ErrNilTx = errors.New("order repository transaction cannot be nil")

// OrderRepository implements domain.OrderTxRunner using eventsalsa/store,
// eventmap-gen mappings, and an optional inline projection inside each explicit transaction.
type OrderRepository struct {
	Pool       *pgxpool.Pool
	Store      *storepostgres.Store
	Projection *OrderOverviewProjection
}

// WithinTx begins an explicit PostgreSQL transaction and invokes fn with a repository bound to it.
func (r *OrderRepository) WithinTx(
	ctx context.Context,
	fn func(ctx context.Context, orders domain.OrderRepository) error,
) error {
	if r == nil || r.Pool == nil {
		return ErrNilPool
	}
	if fn == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		return fn(ctx, &TxOrderRepository{
			Tx:         tx,
			Store:      r.Store,
			Projection: r.Projection,
		})
	})
}

// TxOrderRepository implements domain.OrderRepository against an explicit pgx.Tx.
type TxOrderRepository struct {
	Tx         pgx.Tx
	Store      *storepostgres.Store
	Projection *OrderOverviewProjection
}

// Load reads the order stream from eventsalsa/store and reconstitutes Order via Evolve.
func (r *TxOrderRepository) Load(ctx context.Context, orderID string) (*domain.Order, error) {
	if r == nil || r.Tx == nil {
		return nil, ErrNilTx
	}
	stream, err := r.Store.ReadStream(ctx, r.Tx, streamTypeOrder, orderID, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(stream.Events) == 0 {
		return nil, domain.ErrOrderNotFound
	}
	order := domain.ReconstituteOrder(orderID, stream.Version())
	for i := range stream.Events {
		domainEv, decErr := FromESEvent(stream.Events[i])
		if decErr != nil {
			return nil, decErr
		}
		order.Evolve(domainEv)
	}
	return order, nil
}

// Save maps uncommitted Order events via eventmap-gen, appends them optimistically to
// eventsalsa/store, triggers any configured inline projection atomically in r.Tx, and marks
// committed events so Order matches the new stream version.
func (r *TxOrderRepository) Save(ctx context.Context, order *domain.Order) error {
	if order == nil {
		return nil
	}
	uncommitted := order.UncommittedEvents()
	if len(uncommitted) == 0 {
		return nil
	}
	if r == nil || r.Tx == nil {
		return ErrNilTx
	}

	var opts []Option
	if tid := cqrs.TraceIDFromContext(ctx); tid != "" {
		opts = append(opts, WithTraceID(tid))
	}
	if cid := cqrs.CommandIDFromContext(ctx); cid != "" {
		opts = append(opts, WithCausationID(cid))
	}

	toAppend, err := ToESEvents(streamTypeOrder, order.ID, uncommitted, opts...)
	if err != nil {
		return err
	}

	res, err := r.Store.Append(ctx, r.Tx, store.Exact(order.Version()), toAppend)
	if err != nil {
		if order.Version() == 0 && errors.Is(err, store.ErrOptimisticConcurrency) {
			return domain.ErrAlreadyPlaced
		}
		return err
	}
	if r.Projection != nil {
		for i := range res.Events {
			if projErr := r.Projection.Handle(ctx, r.Tx, res.Events[i]); projErr != nil {
				return projErr
			}
		}
	}
	order.MarkCommitted(res.ToVersion())
	return nil
}
