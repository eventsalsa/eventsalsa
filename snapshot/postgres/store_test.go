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
	execFn     func(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	queryRowFn func(ctx context.Context, sql string, arguments ...any) pgx.Row
}

func (m *mockExecTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	return m.execFn(ctx, sql, arguments...)
}

func (m *mockExecTx) QueryRow(ctx context.Context, sql string, arguments ...any) pgx.Row {
	return m.queryRowFn(ctx, sql, arguments...)
}

type mockNoRows struct{}

func (mockNoRows) Scan(_ ...any) error {
	return pgx.ErrNoRows
}

func mustNewStore(t *testing.T, cfg *snapshotpostgres.StoreConfig) *snapshotpostgres.Store {
	t.Helper()
	store, err := snapshotpostgres.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore unexpected error: %v", err)
	}
	return store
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

		store := mustNewStore(t, cfg)
		if store == nil {
			t.Fatal("expected non-nil Store")
		}
	})
}

func TestStore_Get_Validation(t *testing.T) {
	store := mustNewStore(t, snapshotpostgres.DefaultStoreConfig())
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

	t.Run("nil tx returns error", func(t *testing.T) {
		_, err := store.Get(ctx, nil, "User", "u-1", 1)
		if err == nil || err.Error() != "tx cannot be nil" {
			t.Fatalf("expected nil tx error, got: %v", err)
		}
	})

	t.Run("invalid table identifier rejected by NewStore", func(t *testing.T) {
		for _, raw := range []string{"a.b.c", "my-snapshots", "a; DROP TABLE snapshots"} {
			badStore, err := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
				snapshotpostgres.WithSnapshotsTable(raw),
			))
			if badStore != nil || err == nil {
				t.Fatalf("NewStore(%q) = (%v, %v), want (nil, err)", raw, badStore, err)
			}
		}
	})

	t.Run("zero-value Store returns empty table error", func(t *testing.T) {
		var zeroStore snapshotpostgres.Store
		tx := &mockExecTx{}
		if _, err := zeroStore.Get(ctx, tx, "User", "u-1", 1); err == nil || err.Error() != "snapshots table cannot be empty" {
			t.Fatalf("zero Store Get err = %v, want empty table error", err)
		}
		if err := zeroStore.Put(ctx, tx, &snapshot.Snapshot{
			StreamType: "User", StreamID: "u-1", StreamVersion: 1, SchemaVersion: 1,
		}); err == nil || err.Error() != "snapshots table cannot be empty" {
			t.Fatalf("zero Store Put err = %v, want empty table error", err)
		}
		if err := zeroStore.Delete(ctx, tx, "User", "u-1"); err == nil || err.Error() != "snapshots table cannot be empty" {
			t.Fatalf("zero Store Delete err = %v, want empty table error", err)
		}
	})
}

func TestNewStore_NilAndEmptyConfigDefaults(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		store *snapshotpostgres.Store
	}{
		{name: "nil config", store: mustNewStore(t, nil)},
		{name: "empty SnapshotsTable", store: mustNewStore(t, &snapshotpostgres.StoreConfig{})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotSQL string
			tx := &mockExecTx{
				execFn: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
					gotSQL = sql
					return pgconn.NewCommandTag("INSERT 0 1"), nil
				},
			}
			snap := &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      "u-1",
				StreamVersion: 1,
				SchemaVersion: 1,
				Payload:       []byte(`{}`),
			}
			if err := tc.store.Put(ctx, tx, snap); err != nil {
				t.Fatalf("Put failed: %v", err)
			}
			if !strings.Contains(gotSQL, "INSERT INTO snapshots (") {
				t.Errorf("expected default snapshots table in SQL, got: %s", gotSQL)
			}
		})
	}
}

func TestStore_Put_ValidationAndPayloadNormalization(t *testing.T) {
	store := mustNewStore(t, snapshotpostgres.DefaultStoreConfig())
	ctx := context.Background()
	tx := &mockExecTx{
		execFn: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatal("unexpected Exec call on invalid Put")
			return pgconn.CommandTag{}, nil
		},
	}

	t.Run("nil snapshot returns error", func(t *testing.T) {
		err := store.Put(ctx, tx, nil)
		if err == nil || err.Error() != "snapshot cannot be nil" {
			t.Fatalf("expected nil snapshot error, got: %v", err)
		}
	})

	t.Run("zero and negative schemaVersion return error", func(t *testing.T) {
		for _, schemaVer := range []int{0, -1} {
			snap := &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      "u-1",
				StreamVersion: 1,
				SchemaVersion: schemaVer,
			}
			if err := store.Put(ctx, tx, snap); err == nil {
				t.Errorf("expected error for SchemaVersion=%d, got nil", schemaVer)
			}
		}
	})

	t.Run("zero and negative streamVersion return error", func(t *testing.T) {
		for _, streamVer := range []int64{0, -2} {
			snap := &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      "u-1",
				StreamVersion: streamVer,
				SchemaVersion: 1,
			}
			if err := store.Put(ctx, tx, snap); err == nil {
				t.Errorf("expected error for StreamVersion=%d, got nil", streamVer)
			}
		}
	})

	t.Run("nil tx returns error", func(t *testing.T) {
		snap := &snapshot.Snapshot{
			StreamType:    "User",
			StreamID:      "u-1",
			StreamVersion: 1,
			SchemaVersion: 1,
		}
		err := store.Put(ctx, nil, snap)
		if err == nil || err.Error() != "tx cannot be nil" {
			t.Fatalf("expected nil tx error, got: %v", err)
		}
	})

	t.Run("nil payload is normalized to empty byte slice without mutating input", func(t *testing.T) {
		var gotPayload any
		execTx := &mockExecTx{
			execFn: func(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
				gotPayload = args[4]
				return pgconn.NewCommandTag("INSERT 0 1"), nil
			},
		}
		snap := &snapshot.Snapshot{
			StreamType:    "User",
			StreamID:      "u-1",
			StreamVersion: 1,
			SchemaVersion: 1,
			Payload:       nil,
		}
		if err := store.Put(ctx, execTx, snap); err != nil {
			t.Fatalf("Put failed: %v", err)
		}
		payload, ok := gotPayload.([]byte)
		if !ok || payload == nil || len(payload) != 0 {
			t.Fatalf("expected non-nil empty []byte, got %#v", gotPayload)
		}
		if snap.Payload != nil {
			t.Errorf("expected caller snapshot Payload to remain nil, got %#v", snap.Payload)
		}
	})
}

func TestStore_QuotedTableIdentifiers(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		raw      string
		wantSQLT string
	}{
		{raw: "app.snapshots", wantSQLT: "app.snapshots"},
		{raw: `"my-snapshots"`, wantSQLT: `"my-snapshots"`},
		{raw: `"my.schema"."snap-shot"`, wantSQLT: `"my.schema"."snap-shot"`},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			store := mustNewStore(t, snapshotpostgres.NewStoreConfig(
				snapshotpostgres.WithSnapshotsTable(tc.raw),
			))
			var getSQL, putSQL, delSQL string
			tx := &mockExecTx{
				queryRowFn: func(_ context.Context, sql string, _ ...any) pgx.Row {
					getSQL = sql
					return mockNoRows{}
				},
				execFn: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
					if strings.Contains(sql, "INSERT INTO") {
						putSQL = sql
					} else {
						delSQL = sql
					}
					return pgconn.NewCommandTag("OK 1"), nil
				},
			}

			if _, err := store.Get(ctx, tx, "User", "u-1", 1); err != nil {
				t.Fatalf("Get failed: %v", err)
			}
			if !strings.Contains(getSQL, "FROM "+tc.wantSQLT) {
				t.Errorf("Get SQL missing %q: %s", tc.wantSQLT, getSQL)
			}

			snap := &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      "u-1",
				StreamVersion: 2,
				SchemaVersion: 1,
				Payload:       []byte(`{}`),
			}
			if err := store.Put(ctx, tx, snap); err != nil {
				t.Fatalf("Put failed: %v", err)
			}
			if !strings.Contains(putSQL, "INSERT INTO "+tc.wantSQLT+" (") {
				t.Errorf("Put SQL missing INSERT target %q: %s", tc.wantSQLT, putSQL)
			}
			if !strings.Contains(putSQL, "WHERE EXCLUDED.stream_version >= "+tc.wantSQLT+".stream_version") {
				t.Errorf("Put SQL missing WHERE target %q: %s", tc.wantSQLT, putSQL)
			}

			if err := store.Delete(ctx, tx, "User", "u-1"); err != nil {
				t.Fatalf("Delete failed: %v", err)
			}
			if !strings.Contains(delSQL, "DELETE FROM "+tc.wantSQLT) {
				t.Errorf("Delete SQL missing %q: %s", tc.wantSQLT, delSQL)
			}
		})
	}
}

func TestStore_Delete(t *testing.T) {
	ctx := context.Background()

	t.Run("deletes snapshots for stream across schema versions and logs", func(t *testing.T) {
		logger := &testLogger{}
		store := mustNewStore(t, snapshotpostgres.NewStoreConfig(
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
		store := mustNewStore(t, snapshotpostgres.DefaultStoreConfig())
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
		store := mustNewStore(t, snapshotpostgres.DefaultStoreConfig())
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

	t.Run("nil tx returns error", func(t *testing.T) {
		store := mustNewStore(t, snapshotpostgres.DefaultStoreConfig())
		err := store.Delete(ctx, nil, "User", "u-1")
		if err == nil || err.Error() != "tx cannot be nil" {
			t.Fatalf("expected nil tx error, got: %v", err)
		}
	})
}
