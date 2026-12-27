// Package postgres provides a PostgreSQL implementation of a dead-letter queue
// (DLQ) backed by pgx/v5.
//
// It supports PgBouncer transaction pooling (passing JSONB metadata as strings
// and UUIDs via pgtype.UUID), strict two-phase redrive leases that never hold
// database transactions across external redrivers, single-transaction
// RedriveTx execution, atomic resolve/discard archival, subject-based payload
// scrubbing, bounded archive purging, and passive post-commit telemetry via
// dlq.Observer.
package postgres
