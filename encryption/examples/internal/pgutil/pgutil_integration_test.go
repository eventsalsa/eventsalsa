//go:build integration

package pgutil

import (
	"context"
	"testing"

	"eventsalsa.dev/encryption/postgres"
)

func TestConnectAndApplyMigrationsIntegration(t *testing.T) {
	ctx := context.Background()
	cfg := postgres.DefaultConfig()

	pool, cleanup, err := Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer cleanup()

	// Re-applying migrations must be idempotent.
	if err := ApplyMigrations(ctx, pool, cfg); err != nil {
		t.Fatalf("re-apply migrations: %v", err)
	}

	var count int
	err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = $1 AND table_name IN ($2, $3)`,
		cfg.Schema, cfg.Table, cfg.Table+"_tombstones").Scan(&count)
	if err != nil {
		t.Fatalf("query schema tables: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 keystore tables in schema %q, got %d", cfg.Schema, count)
	}
}
