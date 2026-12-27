// Package dlq defines domain types, sentinel errors, lifecycle options,
// redriver contracts, and passive telemetry interfaces for PostgreSQL-backed
// dead-letter queues.
//
// The root package uses only the Go standard library and carries no database
// driver dependencies. Use package eventsalsa.dev/dlq/postgres for the
// PostgreSQL implementation, eventsalsa.dev/dlq/migrations for SQL schema
// generation, and eventsalsa.dev/dlq/cmd/migrate-gen for the CLI generator.
package dlq
