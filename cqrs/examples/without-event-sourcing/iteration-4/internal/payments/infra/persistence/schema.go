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
	// OutboxTopic is the virtual Watermill topic backed by payments.outbox_messages.
	OutboxTopic = "outbox_messages"
	// OutboxConsumerGroup identifies Payments' outbox forwarder offset row.
	OutboxConsumerGroup = "payments_outbox_forwarder"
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

// OutboxSchemaAdapter stores Payments' outbox envelopes inside payments.outbox_messages
// using BYTEA payloads and QueryExecModeExec-safe JSON metadata encoding.
func OutboxSchemaAdapter() TextMetadataSchema {
	return TextMetadataSchema{
		DefaultPostgreSQLSchema: watermillsql.DefaultPostgreSQLSchema{
			GenerateMessagesTableName: func(string) string { return "payments.outbox_messages" },
			GeneratePayloadType:       func(string) string { return "BYTEA" },
		},
	}
}

// OutboxOffsetsAdapter tracks forwarded offsets inside payments.outbox_offsets.
func OutboxOffsetsAdapter() watermillsql.DefaultPostgreSQLOffsetsAdapter {
	return watermillsql.DefaultPostgreSQLOffsetsAdapter{
		GenerateMessagesOffsetsTableName: func(string) string { return "payments.outbox_offsets" },
	}
}

// NewOutboxSubscriber builds a PostgreSQL subscriber reading Payments' SQL-managed outbox table.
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

// EnsureSchema creates the payments schema, domain table, and SQL-owned outbox tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool, _ watermill.LoggerAdapter) error {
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

		CREATE TABLE IF NOT EXISTS payments.outbox_messages (
			"offset" BIGSERIAL,
			"uuid" VARCHAR(36) NOT NULL,
			"created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			"payload" BYTEA DEFAULT NULL,
			"metadata" JSON DEFAULT NULL,
			"transaction_id" xid8 NOT NULL,
			PRIMARY KEY ("transaction_id", "offset")
		);

		CREATE TABLE IF NOT EXISTS payments.outbox_offsets (
			consumer_group VARCHAR(255) NOT NULL,
			offset_acked BIGINT,
			last_processed_transaction_id xid8 NOT NULL,
			PRIMARY KEY (consumer_group)
		);
	`)
	if err != nil {
		return fmt.Errorf("payments schema DDL: %w", err)
	}
	return nil
}
