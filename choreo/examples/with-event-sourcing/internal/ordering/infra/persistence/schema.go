package persistence

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	// StreamType partitions Ordering event streams inside ordering.events.
	StreamType = "Order"

	// EventsTable stores Ordering domain events.
	EventsTable = "ordering.events"
	// StreamHeadsTable tracks optimistic concurrency stream versions for Ordering.
	StreamHeadsTable = "ordering.stream_heads"
	// SnapshotsTable caches compacted Ordering snapshots.
	SnapshotsTable = "ordering.snapshots"

	// InstancesTable tracks active Ordering consumer daemon instances.
	InstancesTable = "ordering.consumer_instances"
	// AssignmentsTable tracks handler assignments for Ordering consumer daemons.
	AssignmentsTable = "ordering.consumer_assignments"
	// CheckpointsTable tracks composite visibility-horizon checkpoints for Ordering consumers.
	CheckpointsTable = "ordering.consumer_checkpoints"
	// LeaderLeasesTable tracks schema-isolated leadership leases for Ordering consumers.
	LeaderLeasesTable = "ordering.consumer_leader_leases"

	// NotifyChannel wakes Ordering's consumer dispatcher when new events commit.
	NotifyChannel = "ordering_events"
)

// NewStoreConfig returns schema-isolated PostgreSQL event store configuration for Ordering.
func NewStoreConfig() *storepostgres.StoreConfig {
	return storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable(EventsTable),
		storepostgres.WithStreamHeadsTable(StreamHeadsTable),
		storepostgres.WithNotifyChannel(NotifyChannel),
	)
}

// EnsureSchema installs Ordering's event store, snapshot, consumer, and read-model tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	ddl, err := storemigrations.SQL(&storemigrations.Config{
		EventsTable:      EventsTable,
		StreamHeadsTable: StreamHeadsTable,
	})
	if err != nil {
		return fmt.Errorf("ordering build store DDL: %w", err)
	}
	if _, execErr := pool.Exec(ctx, ddl); execErr != nil {
		return fmt.Errorf("ordering apply store DDL: %w", execErr)
	}

	_, err = pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS ordering;

		CREATE TABLE IF NOT EXISTS ordering.snapshots (
			stream_type    TEXT NOT NULL,
			stream_id      TEXT NOT NULL,
			stream_version BIGINT NOT NULL,
			schema_version INT NOT NULL,
			payload        BYTEA NOT NULL,
			created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (stream_type, stream_id, schema_version)
		);

		CREATE TABLE IF NOT EXISTS ordering.consumer_instances (
			instance_id  UUID PRIMARY KEY,
			heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat
			ON ordering.consumer_instances (heartbeat_at);

		CREATE TABLE IF NOT EXISTS ordering.consumer_assignments (
			handler_name TEXT PRIMARY KEY,
			instance_id  UUID REFERENCES ordering.consumer_instances(instance_id) ON DELETE SET NULL,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance
			ON ordering.consumer_assignments (instance_id);

		CREATE TABLE IF NOT EXISTS ordering.consumer_checkpoints (
			handler_name        TEXT PRIMARY KEY,
			last_transaction_id xid8 NOT NULL DEFAULT '0',
			last_position       BIGINT NOT NULL DEFAULT 0,
			created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS ordering.consumer_leader_leases (
			lease_key  TEXT PRIMARY KEY,
			leader_id  UUID REFERENCES ordering.consumer_instances(instance_id) ON DELETE CASCADE,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS ordering.customers (
			customer_id TEXT PRIMARY KEY,
			full_name   TEXT NOT NULL
		);

		INSERT INTO ordering.customers (customer_id, full_name) VALUES
			('cust-42', 'Ada Lovelace'),
			('cust-declined', 'Grace Hopper')
		ON CONFLICT (customer_id) DO NOTHING;

		CREATE TABLE IF NOT EXISTS ordering.order_summaries (
			order_id            TEXT PRIMARY KEY,
			customer_id         TEXT NOT NULL,
			status              TEXT NOT NULL,
			total_cents         BIGINT NOT NULL DEFAULT 0,
			paid_amount_cents   BIGINT NOT NULL DEFAULT 0,
			item_count          BIGINT NOT NULL DEFAULT 0,
			cancel_reason       TEXT NOT NULL DEFAULT '',
			fulfillment_carrier TEXT NOT NULL DEFAULT '',
			version             BIGINT NOT NULL
		);
	`)
	if err != nil {
		return fmt.Errorf("ordering apply module DDL: %w", err)
	}
	return nil
}
