package pgutil

import (
	"context"
	"testing"

	"eventsalsa.dev/encryption/postgres"
)

func TestApplyMigrationsNilPool(t *testing.T) {
	t.Parallel()

	err := ApplyMigrations(context.Background(), nil, postgres.DefaultConfig())
	if err == nil {
		t.Fatal("expected error for nil pool, got nil")
	}
}

func TestConnectInvalidDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "://invalid-dsn")

	_, _, err := Connect(context.Background(), postgres.DefaultConfig())
	if err == nil {
		t.Fatal("expected error for invalid DATABASE_URL, got nil")
	}
}
