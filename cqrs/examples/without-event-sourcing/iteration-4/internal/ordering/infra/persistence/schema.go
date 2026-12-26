package persistence

import (
	"context"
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
)

// TextMetadataSchema wraps DefaultPostgreSQLSchema with BYTEA payloads and converts
// marshaled JSON metadata parameters from []byte to string for pgx.QueryExecModeExec.
type TextMetadataSchema struct {
	watermillsql.DefaultPostgreSQLSchema
}

// InsertQuery adapts metadata arguments from []byte to string so pgx.QueryExecModeExec
// encodes them as text for the JSON column while payloads stay raw BYTEA.
func (s TextMetadataSchema) InsertQuery(params watermillsql.InsertQueryParams) (watermillsql.Query, error) {
	q, err := s.DefaultPostgreSQLSchema.InsertQuery(params)
	if err != nil {
		return watermillsql.Query{}, err
	}
	for i := 2; i < len(q.Args); i += 3 {
		if b, ok := q.Args[i].([]byte); ok {
			q.Args[i] = string(b)
		}
	}
	return q, nil
}

// OutboxSchemaAdapter stores Ordering's outbox envelopes inside ordering.outbox_messages
// using BYTEA payloads and QueryExecModeExec-safe JSON metadata encoding.
func OutboxSchemaAdapter() TextMetadataSchema {
	return TextMetadataSchema{
		DefaultPostgreSQLSchema: watermillsql.DefaultPostgreSQLSchema{
			GenerateMessagesTableName: func(string) string { return "ordering.outbox_messages" },
			GeneratePayloadType:       func(string) string { return "BYTEA" },
		},
	}
}

// OutboxOffsetsAdapter tracks forwarded offsets inside ordering.outbox_offsets.
func OutboxOffsetsAdapter() watermillsql.DefaultPostgreSQLOffsetsAdapter {
	return watermillsql.DefaultPostgreSQLOffsetsAdapter{
		GenerateMessagesOffsetsTableName: func(string) string { return "ordering.outbox_offsets" },
	}
}

// NewOutboxSubscriber builds a PostgreSQL subscriber reading Ordering's SQL-managed outbox table.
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
			InitializeSchema: false,
		},
		logger,
	)
}

// EnsureSchema creates the ordering schema, relational tables, seed customers, and SQL-owned outbox tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, _ watermill.LoggerAdapter) error {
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

		CREATE TABLE IF NOT EXISTS ordering.outbox_messages (
			"offset" BIGSERIAL,
			"uuid" VARCHAR(36) NOT NULL,
			"created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			"payload" BYTEA DEFAULT NULL,
			"metadata" JSON DEFAULT NULL,
			"transaction_id" xid8 NOT NULL,
			PRIMARY KEY ("transaction_id", "offset")
		);

		CREATE TABLE IF NOT EXISTS ordering.outbox_offsets (
			consumer_group VARCHAR(255) NOT NULL,
			offset_acked BIGINT,
			last_processed_transaction_id xid8 NOT NULL,
			PRIMARY KEY (consumer_group)
		);
	`)
	if err != nil {
		return fmt.Errorf("ordering schema DDL: %w", err)
	}
	return nil
}
