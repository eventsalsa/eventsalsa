package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// OutboxTopic is the virtual Watermill topic backed by ordering.outbox_messages.
	OutboxTopic = "outbox_messages"
	// OutboxConsumerGroup identifies Ordering's outbox forwarder offset row.
	OutboxConsumerGroup = "ordering_outbox_forwarder"

	schemaInitLockID = 1001
)

// OutboxSchemaAdapter stores Ordering's outbox envelopes inside ordering.outbox_messages.
func OutboxSchemaAdapter() watermillsql.DefaultPostgreSQLSchema {
	return watermillsql.DefaultPostgreSQLSchema{
		GenerateMessagesTableName: func(string) string { return "ordering.outbox_messages" },
		InitializeSchemaLock:      schemaInitLockID,
	}
}

// OutboxOffsetsAdapter tracks forwarded offsets inside ordering.outbox_offsets.
func OutboxOffsetsAdapter() watermillsql.DefaultPostgreSQLOffsetsAdapter {
	return watermillsql.DefaultPostgreSQLOffsetsAdapter{
		GenerateMessagesOffsetsTableName: func(string) string { return "ordering.outbox_offsets" },
	}
}

// NewOutboxSubscriber builds a PostgreSQL subscriber reading Ordering's outbox table.
func NewOutboxSubscriber(
	pool *pgxpool.Pool,
	pollInterval time.Duration,
	logger watermill.LoggerAdapter,
) (*watermillsql.Subscriber, error) {
	if pollInterval <= 0 {
		pollInterval = 25 * time.Millisecond
	}
	return watermillsql.NewSubscriber(
		watermillsql.BeginnerFromPgx(pool),
		watermillsql.SubscriberConfig{
			ConsumerGroup:    OutboxConsumerGroup,
			PollInterval:     pollInterval,
			ResendInterval:   100 * time.Millisecond,
			RetryInterval:    100 * time.Millisecond,
			SchemaAdapter:    OutboxSchemaAdapter(),
			OffsetsAdapter:   OutboxOffsetsAdapter(),
			InitializeSchema: true,
		},
		logger,
	)
}

// EnsureSchema creates the ordering schema, relational tables, seed customers, and Watermill outbox tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, logger watermill.LoggerAdapter) (retErr error) {
	_, err := pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS ordering;

		CREATE TABLE IF NOT EXISTS ordering.customers (
			customer_id TEXT PRIMARY KEY,
			full_name   TEXT NOT NULL
		);

		INSERT INTO ordering.customers (customer_id, full_name) VALUES
			('cust-42', 'Ada Lovelace'),
			('cust-declined', 'Grace Hopper')
		ON CONFLICT (customer_id) DO NOTHING;

		CREATE TABLE IF NOT EXISTS ordering.orders (
			order_id            TEXT PRIMARY KEY,
			customer_id         TEXT NOT NULL,
			status              TEXT NOT NULL,
			total_cents         BIGINT NOT NULL,
			paid_amount_cents   BIGINT NOT NULL DEFAULT 0,
			cancel_reason       TEXT NOT NULL DEFAULT '',
			fulfillment_carrier TEXT NOT NULL DEFAULT '',
			version             BIGINT NOT NULL
		);

		ALTER TABLE ordering.orders
			ADD COLUMN IF NOT EXISTS paid_amount_cents BIGINT NOT NULL DEFAULT 0;
	`)
	if err != nil {
		return fmt.Errorf("ordering schema DDL: %w", err)
	}

	sub, err := NewOutboxSubscriber(pool, 25*time.Millisecond, logger)
	if err != nil {
		return fmt.Errorf("ordering outbox subscriber init: %w", err)
	}
	defer func() {
		if closeErr := sub.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("ordering outbox subscriber close: %w", closeErr))
		}
	}()
	if initErr := sub.SubscribeInitialize(OutboxTopic); initErr != nil {
		return fmt.Errorf("ordering outbox schema init: %w", initErr)
	}
	return nil
}
