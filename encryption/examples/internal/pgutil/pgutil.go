// Package pgutil provides PostgreSQL connection and schema migration helpers
// shared by the runnable encryption examples.
package pgutil

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/encryption/postgres/migrations"
)

const containerTerminateTimeout = 15 * time.Second

// Connect opens a PostgreSQL connection pool using DATABASE_URL when set, or
// starts an ephemeral postgres:16-alpine container via testcontainers-go.
// It applies the embedded encryption keystore migrations using cfg and returns
// a cleanup function that closes the pool and terminates any started container.
func Connect(ctx context.Context, cfg postgres.Config) (*pgxpool.Pool, func(), error) {
	cfg = postgres.ApplyDefaults(cfg)

	connStr := os.Getenv("DATABASE_URL")
	stopContainer := func() {}

	if connStr == "" {
		ctr, err := tcpostgres.Run(ctx, "postgres:16-alpine",
			tcpostgres.WithDatabase("encryption_example"),
			tcpostgres.WithUsername("test"),
			tcpostgres.WithPassword("test"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).
					WithStartupTimeout(30*time.Second),
			),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("start postgres container: %w", err)
		}
		stopContainer = func() {
			terminateCtx, cancel := context.WithTimeout(context.Background(), containerTerminateTimeout)
			defer cancel()
			_ = ctr.Terminate(terminateCtx) //nolint:errcheck // best-effort container cleanup
		}

		connStr, err = ctr.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			stopContainer()
			return nil, nil, fmt.Errorf("container connection string: %w", err)
		}
	}

	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		stopContainer()
		return nil, nil, fmt.Errorf("open db pool: %w", err)
	}

	if err := ApplyMigrations(ctx, pool, cfg); err != nil {
		pool.Close()
		stopContainer()
		return nil, nil, err
	}

	cleanup := func() {
		pool.Close()
		stopContainer()
	}
	return pool, cleanup, nil
}

// ApplyMigrations ensures cfg.Schema exists and applies the embedded keystore
// migration SQL using cfg.
func ApplyMigrations(ctx context.Context, pool *pgxpool.Pool, cfg postgres.Config) error {
	if pool == nil {
		return fmt.Errorf("apply migrations: pool is nil")
	}
	cfg = postgres.ApplyDefaults(cfg)

	migrationSQL, err := migrations.SQL(cfg)
	if err != nil {
		return fmt.Errorf("render migration: %w", err)
	}

	createSchemaSQL := fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", pgx.Identifier{cfg.Schema}.Sanitize()) //#nosec G201 -- schema comes from trusted postgres.Config, not user input.
	if _, err := pool.Exec(ctx, createSchemaSQL); err != nil {
		return fmt.Errorf("create schema %q: %w", cfg.Schema, err)
	}
	if _, err := pool.Exec(ctx, migrationSQL); err != nil {
		return fmt.Errorf("apply migration: %w", err)
	}
	return nil
}
