package persistence

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	// StreamType partitions Payment event streams inside payments.events.
	StreamType = "Payment"

	// EventsTable stores Payments domain events.
	EventsTable = "payments.events"
	// StreamHeadsTable tracks optimistic concurrency stream versions for Payments.
	StreamHeadsTable = "payments.stream_heads"

	// InstancesTable tracks active Payments consumer daemon instances.
	InstancesTable = "payments.consumer_instances"
	// AssignmentsTable tracks handler assignments for Payments consumer daemons.
	AssignmentsTable = "payments.consumer_assignments"
	// CheckpointsTable tracks composite visibility-horizon checkpoints for Payments consumers.
	CheckpointsTable = "payments.consumer_checkpoints"
	// LeaderLeasesTable tracks schema-isolated leadership leases for Payments consumers.
	LeaderLeasesTable = "payments.consumer_leader_leases"

	// NotifyChannel wakes Payments' consumer dispatcher when new events commit.
	NotifyChannel = "payments_events"
)

// NewStoreConfig returns schema-isolated PostgreSQL event store configuration for Payments.
func NewStoreConfig() *storepostgres.StoreConfig {
	return storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable(EventsTable),
		storepostgres.WithStreamHeadsTable(StreamHeadsTable),
		storepostgres.WithNotifyChannel(NotifyChannel),
	)
}

// EnsureSchema installs Payments' schema-isolated event store and consumer metadata tables.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	ddl, err := storemigrations.SQL(&storemigrations.Config{
		EventsTable:      EventsTable,
		StreamHeadsTable: StreamHeadsTable,
	})
	if err != nil {
		return fmt.Errorf("payments build store DDL: %w", err)
	}
	if _, execErr := pool.Exec(ctx, ddl); execErr != nil {
		return fmt.Errorf("payments apply store DDL: %w", execErr)
	}

	_, err = pool.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS payments;

		CREATE TABLE IF NOT EXISTS payments.consumer_instances (
			instance_id  UUID PRIMARY KEY,
			heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat
			ON payments.consumer_instances (heartbeat_at);

		CREATE TABLE IF NOT EXISTS payments.consumer_assignments (
			handler_name TEXT PRIMARY KEY,
			instance_id  UUID REFERENCES payments.consumer_instances(instance_id) ON DELETE SET NULL,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance
			ON payments.consumer_assignments (instance_id);

		CREATE TABLE IF NOT EXISTS payments.consumer_checkpoints (
			handler_name        TEXT PRIMARY KEY,
			last_transaction_id xid8 NOT NULL DEFAULT '0',
			last_position       BIGINT NOT NULL DEFAULT 0,
			created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS payments.consumer_leader_leases (
			lease_key  TEXT PRIMARY KEY,
			leader_id  UUID REFERENCES payments.consumer_instances(instance_id) ON DELETE CASCADE,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`)
	if err != nil {
		return fmt.Errorf("payments apply module DDL: %w", err)
	}
	return nil
}
