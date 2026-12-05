package persistence

import (
	"context"
	"errors"

	"github.com/ThreeDotsLabs/watermill"
	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// PaymentRepository manages transactional Payment state and outbox writes inside payments.*.
type PaymentRepository struct {
	pool    *pgxpool.Pool
	logger  watermill.LoggerAdapter
	encoder *EventEncoder
}

// NewPaymentRepository constructs a Payments repository backed by pool and outbox encoder.
func NewPaymentRepository(
	pool *pgxpool.Pool,
	encoder *EventEncoder,
	logger watermill.LoggerAdapter,
) (*PaymentRepository, error) {
	if pool == nil {
		return nil, cqrspersistence.ErrNilRepository
	}
	if encoder == nil {
		return nil, errors.New("payments persistence: event encoder cannot be nil")
	}
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	return &PaymentRepository{
		pool:    pool,
		encoder: encoder,
		logger:  logger,
	}, nil
}

// Adapter wraps PaymentRepository into an eventsalsa persistence.Adapter committing state updates
// and Watermill outbox messages inside a single PostgreSQL transaction.
func (r *PaymentRepository) Adapter(
	decider cqrspersistence.Decider[domain.Payment, any],
) cqrspersistence.Adapter[domain.Payment, any] {
	return cqrspersistence.NewAdapter(
		func(ctx context.Context, orderID string, decide func(domain.Payment) ([]any, error)) error {
			return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
				state, version, err := queryPayment(ctx, tx, orderID)
				if errors.Is(err, cqrspersistence.ErrNotFound) {
					state = decider.Initial(orderID)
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

				if saveErr := savePayment(ctx, tx, version, nextState); saveErr != nil {
					return saveErr
				}
				return r.publishOutbox(ctx, tx, nextState.OrderID, emitted)
			})
		},
	)
}

func (r *PaymentRepository) publishOutbox(
	ctx context.Context,
	tx pgx.Tx,
	orderID string,
	emitted []any,
) error {
	sqlTxPub, err := watermillsql.NewPublisher(
		watermillsql.TxFromPgx(tx),
		watermillsql.PublisherConfig{
			SchemaAdapter:        OutboxSchemaAdapter(),
			AutoInitializeSchema: false,
		},
		r.logger,
	)
	if err != nil {
		return err
	}
	outboxPub := forwarder.NewPublisher(sqlTxPub, forwarder.PublisherConfig{
		ForwarderTopic: OutboxTopic,
	})

	obs, _ := cqrs.ObservabilityFromContext(ctx)
	for i := range emitted {
		envelopes, encErr := r.encoder.Encode(orderID, emitted[i], obs)
		if encErr != nil {
			return encErr
		}
		for _, env := range envelopes {
			env.Message.SetContext(ctx)
			if pubErr := outboxPub.Publish(env.Topic, env.Message); pubErr != nil {
				return pubErr
			}
		}
	}
	return nil
}

func queryPayment(ctx context.Context, tx pgx.Tx, orderID string) (domain.Payment, int64, error) {
	var p domain.Payment
	var version int64
	err := tx.QueryRow(ctx, `
		SELECT order_id, payment_id, status, amount_cents, decline_reason, version
		FROM payments.payments
		WHERE order_id = $1
		FOR UPDATE
	`, orderID).Scan(
		&p.OrderID,
		&p.PaymentID,
		&p.Status,
		&p.AmountCents,
		&p.DeclineReason,
		&version,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Payment{}, 0, cqrspersistence.ErrNotFound
	}
	if err != nil {
		return domain.Payment{}, 0, err
	}
	return p, version, nil
}

func savePayment(ctx context.Context, tx pgx.Tx, expectedVersion int64, p domain.Payment) error {
	if expectedVersion == 0 {
		tag, err := tx.Exec(ctx, `
			INSERT INTO payments.payments (
				order_id, payment_id, status, amount_cents, decline_reason, version
			) VALUES ($1, $2, $3, $4, $5, 1)
			ON CONFLICT (order_id) DO NOTHING
		`, p.OrderID, p.PaymentID, p.Status, p.AmountCents, p.DeclineReason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cqrspersistence.ErrConcurrencyConflict
		}
		return nil
	}

	tag, err := tx.Exec(ctx, `
		UPDATE payments.payments
		SET payment_id     = $2,
			status         = $3,
			amount_cents   = $4,
			decline_reason = $5,
			version        = $6 + 1
		WHERE order_id = $1 AND version = $6
	`, p.OrderID, p.PaymentID, p.Status, p.AmountCents, p.DeclineReason, expectedVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return cqrspersistence.ErrConcurrencyConflict
	}
	return nil
}
