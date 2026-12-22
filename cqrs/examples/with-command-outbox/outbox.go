// Package commandoutbox demonstrates and integration-tests canonical Watermill
// PostgreSQL BYTEA outboxes (unpartitioned and daily-partitioned), TxReactor
// atomic command outboxing, whole-payload envelope encryption (entity/bucket),
// router/DLQ middleware ordering, and runnable worker shutdown lifecycles.
package commandoutbox

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/messaging"
)

const (
	// OutboxTable is the default unpartitioned Watermill SQL outbox table.
	OutboxTable = "outbox_messages"
	// OutboxOffsetsTable stores consumer-group offsets for outbox forwarders.
	OutboxOffsetsTable = "outbox_offsets"
	// PartitionedOutboxTable is the daily range-partitioned outbox table.
	PartitionedOutboxTable = "outbox_messages_partitioned"
	// PartitionedOffsetsTable stores consumer-group offsets for the partitioned outbox.
	PartitionedOffsetsTable = "outbox_offsets_partitioned"
	// OutboxTopic is the logical Watermill topic backed by outbox tables.
	OutboxTopic = "outbox_messages"
	// PoisonTopic is the canonical DLQ topic holding poisoned (ciphertext) messages.
	PoisonTopic = "eventsalsa.poison"
)

// ErrPartitionHasLaggingConsumer is returned by DropExpiredPartitions when at
// least one consumer group in the offsets table still has unread rows inside an
// expired partition.
var ErrPartitionHasLaggingConsumer = errors.New("commandoutbox: partition has lagging consumer group")

var (
	identPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)?$`)
	boundPattern = regexp.MustCompile(`FOR VALUES FROM \('([^']+)'\) TO \('([^']+)'\)`)
)

func validateIdent(name string) error {
	if !identPattern.MatchString(name) {
		return fmt.Errorf("commandoutbox: invalid SQL identifier %q", name)
	}
	return nil
}

// TextMetadataSchema wraps watermill-sql/v4's DefaultPostgreSQLSchema to adapt
// JSON metadata parameters from []byte to string so pgx.QueryExecModeExec works
// cleanly with PostgreSQL JSON columns while BYTEA payloads remain raw bytes.
type TextMetadataSchema struct {
	watermillsql.DefaultPostgreSQLSchema
}

// NewOutboxSchema returns a BYTEA schema adapter targeting tableName with
// QueryExecModeExec-safe metadata encoding.
func NewOutboxSchema(tableName string) TextMetadataSchema {
	return TextMetadataSchema{
		DefaultPostgreSQLSchema: watermillsql.DefaultPostgreSQLSchema{
			GenerateMessagesTableName: func(string) string { return tableName },
			GeneratePayloadType:       func(string) string { return "BYTEA" },
		},
	}
}

// InsertQuery converts every row's marshaled metadata argument from []byte to
// string so pgx.QueryExecModeExec encodes it as text for the JSON column.
func (s TextMetadataSchema) InsertQuery(params watermillsql.InsertQueryParams) (watermillsql.Query, error) {
	q, err := s.DefaultPostgreSQLSchema.InsertQuery(params)
	if err != nil {
		return watermillsql.Query{}, err
	}
	// Each message emits 3 positional arguments: (uuid, payload, metadata).
	for i := 2; i < len(q.Args); i += 3 {
		if b, ok := q.Args[i].([]byte); ok {
			q.Args[i] = string(b)
		}
	}
	return q, nil
}

// NewOutboxOffsetsAdapter returns the default PostgreSQL offsets adapter
// pinned to tableName (FOR UPDATE row-level serialization per consumer group).
func NewOutboxOffsetsAdapter(tableName string) watermillsql.DefaultPostgreSQLOffsetsAdapter {
	return watermillsql.DefaultPostgreSQLOffsetsAdapter{
		GenerateMessagesOffsetsTableName: func(string) string { return tableName },
	}
}

// EnsureOutboxSchema creates the canonical unpartitioned BYTEA outbox_messages
// and outbox_offsets tables owned by SQL migrations (InitializeSchema: false).
func EnsureOutboxSchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS outbox_messages (
			"offset" BIGSERIAL,
			"uuid" VARCHAR(36) NOT NULL,
			"created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			"payload" BYTEA DEFAULT NULL,
			"metadata" JSON DEFAULT NULL,
			"transaction_id" xid8 NOT NULL,
			PRIMARY KEY ("transaction_id", "offset")
		);

		CREATE TABLE IF NOT EXISTS outbox_offsets (
			consumer_group VARCHAR(255) NOT NULL,
			offset_acked BIGINT,
			last_processed_transaction_id xid8 NOT NULL,
			PRIMARY KEY (consumer_group)
		);
	`)
	return err
}

// EnsurePartitionedOutboxSchema creates a daily range-partitioned BYTEA outbox
// table with PRIMARY KEY ("transaction_id", "offset", "created_at") plus child
// partitions for each UTC date in days.
func EnsurePartitionedOutboxSchema(ctx context.Context, pool *pgxpool.Pool, days []time.Time) error {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS outbox_messages_partitioned (
			"offset" BIGSERIAL,
			"uuid" VARCHAR(36) NOT NULL,
			"created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			"payload" BYTEA DEFAULT NULL,
			"metadata" JSON DEFAULT NULL,
			"transaction_id" xid8 NOT NULL,
			PRIMARY KEY ("transaction_id", "offset", "created_at")
		) PARTITION BY RANGE ("created_at");

		CREATE TABLE IF NOT EXISTS outbox_offsets_partitioned (
			consumer_group VARCHAR(255) NOT NULL,
			offset_acked BIGINT,
			last_processed_transaction_id xid8 NOT NULL,
			PRIMARY KEY (consumer_group)
		);
	`)
	if err != nil {
		return err
	}

	for _, day := range days {
		start := time.Date(day.UTC().Year(), day.UTC().Month(), day.UTC().Day(), 0, 0, 0, 0, time.UTC)
		end := start.AddDate(0, 0, 1)
		partName := fmt.Sprintf("%s_%s", PartitionedOutboxTable, start.Format("2006_01_02"))
		if idErr := validateIdent(partName); idErr != nil {
			return idErr
		}
		ddl := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')`,
			partName,
			PartitionedOutboxTable,
			start.Format("2006-01-02 15:04:05"),
			end.Format("2006-01-02 15:04:05"),
		) //#nosec G201 -- partName is strictly validated via identPattern and timestamps are formatted from time.Time.
		if _, execErr := pool.Exec(ctx, ddl); execErr != nil {
			return fmt.Errorf("create partition %s: %w", partName, execErr)
		}
	}
	return nil
}

// DropExpiredPartitions inspects attached daily partitions of parentTable and
// drops those whose exclusive upper bound is <= cutoff ONLY when no consumer
// group in offsetsTable still has unread rows inside the partition.
func DropExpiredPartitions(
	ctx context.Context,
	pool *pgxpool.Pool,
	parentTable string,
	offsetsTable string,
	cutoff time.Time,
) ([]string, error) {
	if err := validateIdent(parentTable); err != nil {
		return nil, err
	}
	if err := validateIdent(offsetsTable); err != nil {
		return nil, err
	}

	rows, err := pool.Query(ctx, `
		SELECT c.relname, pg_get_expr(c.relpartbound, c.oid)
		FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_class p ON p.oid = i.inhparent
		JOIN pg_namespace n ON n.oid = p.relnamespace
		WHERE p.relname = $1 AND n.nspname = current_schema()
		ORDER BY c.relname ASC
	`, parentTable)
	if err != nil {
		return nil, fmt.Errorf("list partitions for %s: %w", parentTable, err)
	}
	defer rows.Close()

	type partitionInfo struct {
		upperEnd time.Time
		name     string
	}
	var candidates []partitionInfo
	for rows.Next() {
		var name, expr string
		if scanErr := rows.Scan(&name, &expr); scanErr != nil {
			return nil, scanErr
		}
		upper, parseErr := parsePartitionUpperBound(expr)
		if parseErr != nil {
			return nil, fmt.Errorf("parse bound for %s: %w", name, parseErr)
		}
		if !upper.After(cutoff.UTC()) {
			candidates = append(candidates, partitionInfo{name: name, upperEnd: upper})
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}

	var dropped []string
	for _, part := range candidates {
		if idErr := validateIdent(part.name); idErr != nil {
			return dropped, idErr
		}
		lagging, checkErr := countLaggingGroups(ctx, pool, part.name, offsetsTable)
		if checkErr != nil {
			return dropped, checkErr
		}
		if lagging > 0 {
			return dropped, fmt.Errorf("%w: %s (%d lagging consumer groups)", ErrPartitionHasLaggingConsumer, part.name, lagging)
		}
		dropSQL := fmt.Sprintf("DROP TABLE IF EXISTS %s", part.name) //#nosec G201 -- part.name is strictly validated via identPattern.
		if _, dropErr := pool.Exec(ctx, dropSQL); dropErr != nil {
			return dropped, fmt.Errorf("drop partition %s: %w", part.name, dropErr)
		}
		dropped = append(dropped, part.name)
	}
	return dropped, nil
}

func parsePartitionUpperBound(expr string) (time.Time, error) {
	m := boundPattern.FindStringSubmatch(expr)
	if len(m) != 3 {
		return time.Time{}, fmt.Errorf("unexpected partition bound expression %q", expr)
	}
	raw := strings.TrimSpace(m[2])
	for _, layout := range []string{
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05+00",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func countLaggingGroups(ctx context.Context, pool *pgxpool.Pool, partTable, offsetsTable string) (int, error) {
	query := fmt.Sprintf(`
		SELECT COUNT(*)
		FROM %s o
		WHERE EXISTS (
			SELECT 1 FROM %s p
			WHERE (p.transaction_id = o.last_processed_transaction_id AND p."offset" > o.offset_acked)
			   OR p.transaction_id > o.last_processed_transaction_id
		)
	`, offsetsTable, partTable) //#nosec G201 -- both identifiers are strictly validated via identPattern.

	var lagging int
	if err := pool.QueryRow(ctx, query).Scan(&lagging); err != nil {
		return 0, fmt.Errorf("check lagging groups for %s: %w", partTable, err)
	}
	return lagging, nil
}

// NewTxOutboxPublisher builds a forwarder-wrapped Watermill SQL publisher bound
// to an existing pgx.Tx (AutoInitializeSchema: false).
func NewTxOutboxPublisher(
	tx pgx.Tx,
	tableName string,
	forwarderTopic string,
	logger watermill.LoggerAdapter,
) (message.Publisher, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	if forwarderTopic == "" {
		forwarderTopic = OutboxTopic
	}
	sqlPub, err := watermillsql.NewPublisher(
		watermillsql.TxFromPgx(tx),
		watermillsql.PublisherConfig{
			SchemaAdapter:        NewOutboxSchema(tableName),
			AutoInitializeSchema: false,
		},
		logger,
	)
	if err != nil {
		return nil, err
	}
	return forwarder.NewPublisher(sqlPub, forwarder.PublisherConfig{
		ForwarderTopic: forwarderTopic,
	}), nil
}

// NewOutboxSubscriber builds a PostgreSQL outbox subscriber pinned to
// tableName/offsetsTable with InitializeSchema: false.
func NewOutboxSubscriber(
	pool *pgxpool.Pool,
	tableName string,
	offsetsTable string,
	consumerGroup string,
	pollInterval time.Duration,
	logger watermill.LoggerAdapter,
) (*watermillsql.Subscriber, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	if pollInterval <= 0 {
		pollInterval = 20 * time.Millisecond
	}
	return watermillsql.NewSubscriber(
		watermillsql.BeginnerFromPgx(pool),
		watermillsql.SubscriberConfig{
			ConsumerGroup:    consumerGroup,
			PollInterval:     pollInterval,
			ResendInterval:   50 * time.Millisecond,
			RetryInterval:    50 * time.Millisecond,
			SchemaAdapter:    NewOutboxSchema(tableName),
			OffsetsAdapter:   NewOutboxOffsetsAdapter(offsetsTable),
			InitializeSchema: false,
		},
		logger,
	)
}

// PublishEnvelopeMessage constructs a Watermill message with canonical
// eventsalsa.dev/cqrs/messaging metadata headers and publishes it to topic.
//
//nolint:gocritic // hugeParam: Envelope value matches eventsalsa.dev/cqrs/messaging API.
func PublishEnvelopeMessage(
	pub message.Publisher,
	topic string,
	msgUUID string,
	env messaging.Envelope,
	payload []byte,
) error {
	msg := message.NewMessage(msgUUID, payload)
	if err := env.ApplyToMap(msg.Metadata); err != nil {
		return err
	}
	return pub.Publish(topic, msg)
}
