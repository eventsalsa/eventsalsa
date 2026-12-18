package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
)

var _ snapshot.Store = (*snapshotpostgres.Store)(nil)

type testLogger struct {
	debugCalls int
}

func (l *testLogger) Debug(_ context.Context, _ string, _ ...any) {
	l.debugCalls++
}

func (l *testLogger) Info(_ context.Context, _ string, _ ...any) {}

func (l *testLogger) Warn(_ context.Context, _ string, _ ...any) {}

func (l *testLogger) Error(_ context.Context, _ string, _ ...any) {}

type mockExecTx struct {
	pgx.Tx
	execFn func(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func (m *mockExecTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	return m.execFn(ctx, sql, arguments...)
}

func TestStoreConfig(t *testing.T) {
	t.Run("default configuration", func(t *testing.T) {
		cfg := snapshotpostgres.DefaultStoreConfig()
		if cfg.SnapshotsTable != "snapshots" {
			t.Errorf("expected default table 'snapshots', got %q", cfg.SnapshotsTable)
		}
		if cfg.Logger != nil {
			t.Errorf("expected default logger to be nil, got %v", cfg.Logger)
		}
	})

	t.Run("custom options", func(t *testing.T) {
		logger := &testLogger{}
		cfg := snapshotpostgres.NewStoreConfig(
			snapshotpostgres.WithSnapshotsTable("custom_snapshots"),
			snapshotpostgres.WithLogger(logger),
		)

		if cfg.SnapshotsTable != "custom_snapshots" {
			t.Errorf("expected table 'custom_snapshots', got %q", cfg.SnapshotsTable)
		}
		if cfg.Logger != logger {
			t.Errorf("expected custom logger to be set")
		}

		store := snapshotpostgres.NewStore(cfg)
		if store == nil {
			t.Fatal("expected non-nil Store")
		}
	})
}

func TestStore_Get_Validation(t *testing.T) {
	store := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	ctx := context.Background()

	t.Run("zero maxSchemaVersion returns error", func(t *testing.T) {
		_, err := store.Get(ctx, nil, "User", "u-1", 0)
		if err == nil || err.Error() != "maxSchemaVersion must be > 0 (got 0)" {
			t.Fatalf("expected maxSchemaVersion error, got: %v", err)
		}
	})

	t.Run("negative maxSchemaVersion returns error", func(t *testing.T) {
		_, err := store.Get(ctx, nil, "User", "u-1", -5)
		if err == nil || err.Error() != "maxSchemaVersion must be > 0 (got -5)" {
			t.Fatalf("expected maxSchemaVersion error, got: %v", err)
		}
	})
}

func TestStore_Delete(t *testing.T) {
	ctx := context.Background()

	t.Run("deletes snapshots for stream across schema versions and logs", func(t *testing.T) {
		logger := &testLogger{}
		store := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
			snapshotpostgres.WithSnapshotsTable("custom_snapshots"),
			snapshotpostgres.WithLogger(logger),
		))

		var gotSQL string
		var gotArgs []any
		tx := &mockExecTx{
			execFn: func(_ context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
				gotSQL = sql
				gotArgs = arguments
				return pgconn.NewCommandTag("DELETE 2"), nil
			},
		}

		if err := store.Delete(ctx, tx, "User", "u-1"); err != nil {
			t.Fatalf("Delete failed: %v", err)
		}

		normalized := strings.Join(strings.Fields(gotSQL), " ")
		want := "DELETE FROM custom_snapshots WHERE stream_type = $1 AND stream_id = $2"
		if normalized != want {
			t.Errorf("unexpected SQL: got %q, want %q", normalized, want)
		}
		if len(gotArgs) != 2 || gotArgs[0] != "User" || gotArgs[1] != "u-1" {
			t.Errorf("unexpected args: %v", gotArgs)
		}
		if logger.debugCalls != 2 {
			t.Errorf("expected 2 debug log calls, got %d", logger.debugCalls)
		}
	})

	t.Run("idempotent when zero rows affected", func(t *testing.T) {
		store := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
		tx := &mockExecTx{
			execFn: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
				return pgconn.NewCommandTag("DELETE 0"), nil
			},
		}

		if err := store.Delete(ctx, tx, "User", "missing"); err != nil {
			t.Fatalf("expected nil on 0 rows deleted, got: %v", err)
		}
	})

	t.Run("propagates exec errors", func(t *testing.T) {
		store := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
		pgErr := &pgconn.PgError{Code: "42P01", Message: "relation does not exist"}
		tx := &mockExecTx{
			execFn: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
				return pgconn.CommandTag{}, pgErr
			},
		}

		err := store.Delete(ctx, tx, "User", "u-1")
		var gotPgErr *pgconn.PgError
		if !errors.As(err, &gotPgErr) || gotPgErr.Code != "42P01" {
			t.Fatalf("expected wrapped *pgconn.PgError, got: %v", err)
		}
	})
}
