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
	// OutboxTopic is the virtual Watermill topic backed by payments.outbox_messages.
	OutboxTopic = "outbox_messages"
	// OutboxConsumerGroup identifies Payments' outbox forwarder offset row.
	OutboxConsumerGroup = "payments_outbox_forwarder"

	schemaInitLockID = 1002
)

// OutboxSchemaAdapter stores Payments' outbox envelopes inside payments.outbox_messages.
func OutboxSchemaAdapter() watermillsql.DefaultPostgreSQLSchema {
	return watermillsql.DefaultPostgreSQLSchema{
		GenerateMessagesTableName: func(string) string { return "payments.outbox_messages" },
		InitializeSchemaLock:      schemaInitLockID,
	}
}

// OutboxOffsetsAdapter tracks forwarded offsets inside payments.outbox_offsets.
func OutboxOffsetsAdapter() watermillsql.DefaultPostgreSQLOffsetsAdapter {
	return watermillsql.DefaultPostgreSQLOffsetsAdapter{
		GenerateMessagesOffsetsTableName: func(string) string { return "payments.outbox_offsets" },
	}
}

// NewOutboxSubscriber builds a PostgreSQL subscriber reading Payments' outbox table.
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

// EnsureSchema creates the payments schema, domain table, and Watermill outbox tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, logger watermill.LoggerAdapter) (retErr error) {
	_, err := pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS payments;

		CREATE TABLE IF NOT EXISTS payments.payments (
			order_id       TEXT PRIMARY KEY,
			payment_id     TEXT NOT NULL,
			status         TEXT NOT NULL,
			amount_cents   BIGINT NOT NULL,
			decline_reason TEXT NOT NULL DEFAULT '',
			version        BIGINT NOT NULL
		);
	`)
	if err != nil {
		return fmt.Errorf("payments schema DDL: %w", err)
	}

	sub, err := NewOutboxSubscriber(pool, 25*time.Millisecond, logger)
	if err != nil {
		return fmt.Errorf("payments outbox subscriber init: %w", err)
	}
	defer func() {
		if closeErr := sub.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("payments outbox subscriber close: %w", closeErr))
		}
	}()
	if initErr := sub.SubscribeInitialize(OutboxTopic); initErr != nil {
		return fmt.Errorf("payments outbox schema init: %w", initErr)
	}
	return nil
}
