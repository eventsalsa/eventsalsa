//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/snapshot"
	snapshotmigrations "eventsalsa.dev/snapshot/migrations"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
)

func TestStorePutValidationAndNoShadowing(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	streamID := uuid.New().String()
	valid := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      streamID,
		StreamVersion: 500,
		SchemaVersion: 1,
		Payload:       []byte(`{"version":500}`),
	}
	if err := ss.Put(ctx, tx, &valid); err != nil {
		t.Fatalf("Put valid snapshot failed: %v", err)
	}

	invalidCases := []struct {
		name string
		snap *snapshot.Snapshot
	}{
		{name: "nil snapshot", snap: nil},
		{
			name: "schema 2 stream version 0",
			snap: &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      streamID,
				StreamVersion: 0,
				SchemaVersion: 2,
				Payload:       []byte(`{}`),
			},
		},
		{
			name: "schema 0 stream version 10",
			snap: &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      streamID,
				StreamVersion: 10,
				SchemaVersion: 0,
				Payload:       []byte(`{}`),
			},
		},
		{
			name: "negative schema version",
			snap: &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      streamID,
				StreamVersion: 10,
				SchemaVersion: -1,
				Payload:       []byte(`{}`),
			},
		},
		{
			name: "negative stream version",
			snap: &snapshot.Snapshot{
				StreamType:    "User",
				StreamID:      streamID,
				StreamVersion: -5,
				SchemaVersion: 2,
				Payload:       []byte(`{}`),
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ss.Put(ctx, tx, tc.snap); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	got, err := ss.Get(ctx, tx, "User", streamID, 2)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.SchemaVersion != 1 || got.StreamVersion != 500 {
		t.Fatalf("expected valid snapshot (schema=1, stream_version=500), got (schema=%d, stream_version=%d)",
			got.SchemaVersion, got.StreamVersion)
	}

	// nil Payload is stored as empty BYTEA rather than failing NOT NULL (23502).
	emptyID := uuid.New().String()
	nilPayloadSnap := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      emptyID,
		StreamVersion: 1,
		SchemaVersion: 1,
		Payload:       nil,
	}
	if err := ss.Put(ctx, tx, &nilPayloadSnap); err != nil {
		t.Fatalf("Put nil payload failed: %v", err)
	}
	gotEmpty, err := ss.Get(ctx, tx, "User", emptyID, 1)
	if err != nil {
		t.Fatalf("Get nil payload snapshot failed: %v", err)
	}
	if gotEmpty.Payload == nil || len(gotEmpty.Payload) != 0 {
		t.Fatalf("expected empty non-nil payload, got %#v", gotEmpty.Payload)
	}
}

func TestMigrationsAndStore_SchemaAndQuotedIdentifiers(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		table string
	}{
		{name: "schema-qualified", table: "app.snapshots"},
		{name: "quoted hyphenated", table: `"quoted-snapshots"`},
		{name: "quoted schema with dot and table with hyphen", table: `"my.schema"."snap-shot"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			cfg := snapshotmigrations.Config{
				OutputFolder:   outDir,
				OutputFilename: "init.sql",
				SnapshotsTable: tc.table,
			}
			if err := snapshotmigrations.GeneratePostgres(&cfg); err != nil {
				t.Fatalf("GeneratePostgres failed: %v", err)
			}

			ddl, err := os.ReadFile(filepath.Join(outDir, "init.sql"))
			if err != nil {
				t.Fatalf("read migration: %v", err)
			}
			if _, err := db.Exec(ctx, string(ddl)); err != nil {
				t.Fatalf("execute migration DDL for %q failed: %v\nDDL:\n%s", tc.table, err, ddl)
			}

			ss, err := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
				snapshotpostgres.WithSnapshotsTable(tc.table),
			))
			if err != nil {
				t.Fatalf("NewStore(%q): %v", tc.table, err)
			}

			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatalf("begin tx: %v", err)
			}
			defer tx.Rollback(ctx)

			id := uuid.New().String()
			first := snapshot.Snapshot{
				StreamType:    "Order",
				StreamID:      id,
				StreamVersion: 2,
				SchemaVersion: 1,
				Payload:       []byte(`{"step":2}`),
			}
			if err := ss.Put(ctx, tx, &first); err != nil {
				t.Fatalf("Put failed: %v", err)
			}

			updated := snapshot.Snapshot{
				StreamType:    "Order",
				StreamID:      id,
				StreamVersion: 5,
				SchemaVersion: 1,
				Payload:       []byte(`{"step":5}`),
			}
			if err := ss.Put(ctx, tx, &updated); err != nil {
				t.Fatalf("Put update failed: %v", err)
			}

			stale := snapshot.Snapshot{
				StreamType:    "Order",
				StreamID:      id,
				StreamVersion: 3,
				SchemaVersion: 1,
				Payload:       []byte(`{"step":3}`),
			}
			if err := ss.Put(ctx, tx, &stale); err != nil {
				t.Fatalf("Put stale failed: %v", err)
			}

			got, err := ss.Get(ctx, tx, "Order", id, 1)
			if err != nil {
				t.Fatalf("Get failed: %v", err)
			}
			if got.StreamVersion != 5 || string(got.Payload) != `{"step":5}` {
				t.Fatalf("unexpected snapshot after monotonic upsert: %+v", got)
			}

			if err := ss.Delete(ctx, tx, "Order", id); err != nil {
				t.Fatalf("Delete failed: %v", err)
			}

			afterDelete, err := ss.Get(ctx, tx, "Order", id, 1)
			if err != nil {
				t.Fatalf("Get after Delete failed: %v", err)
			}
			if afterDelete.StreamVersion != 0 {
				t.Fatalf("expected missing snapshot after Delete, got version %d", afterDelete.StreamVersion)
			}
		})
	}
}

func TestEmbeddedAndGeneratedMigrations_CheckConstraints(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	// Drop the table created by setupPostgres so the embedded migration creates it cleanly.
	if _, err := db.Exec(ctx, `DROP TABLE snapshots`); err != nil {
		t.Fatalf("drop default snapshots table: %v", err)
	}

	entries, err := snapshotmigrations.FS.ReadDir(".")
	if err != nil {
		t.Fatalf("read embedded FS: %v", err)
	}
	embeddedDDL, err := snapshotmigrations.FS.ReadFile(entries[0].Name())
	if err != nil {
		t.Fatalf("read embedded SQL: %v", err)
	}

	outDir := t.TempDir()
	genCfg := snapshotmigrations.Config{
		OutputFolder:   outDir,
		OutputFilename: "init.sql",
		SnapshotsTable: "gen_snapshots",
	}
	if genErr := snapshotmigrations.GeneratePostgres(&genCfg); genErr != nil {
		t.Fatalf("GeneratePostgres failed: %v", genErr)
	}
	generatedDDL, err := os.ReadFile(filepath.Join(outDir, "init.sql"))
	if err != nil {
		t.Fatalf("read generated SQL: %v", err)
	}

	schemas := []struct {
		name  string
		table string
		ddl   string
	}{
		{name: "embedded", table: "snapshots", ddl: string(embeddedDDL)},
		{name: "generated", table: "gen_snapshots", ddl: string(generatedDDL)},
	}

	badRows := []struct {
		name          string
		streamVersion int64
		schemaVersion int
	}{
		{name: "zero stream_version", streamVersion: 0, schemaVersion: 1},
		{name: "negative stream_version", streamVersion: -1, schemaVersion: 1},
		{name: "zero schema_version", streamVersion: 1, schemaVersion: 0},
		{name: "negative schema_version", streamVersion: 1, schemaVersion: -2},
	}

	for _, schema := range schemas {
		t.Run(schema.name, func(t *testing.T) {
			if _, execErr := db.Exec(ctx, schema.ddl); execErr != nil {
				t.Fatalf("execute %s migration: %v", schema.name, execErr)
			}
			for _, tc := range badRows {
				t.Run(tc.name, func(t *testing.T) {
					_, execErr := db.Exec(ctx,
						`INSERT INTO `+schema.table+` (stream_type, stream_id, stream_version, schema_version, payload) VALUES ($1, $2, $3, $4, $5)`,
						"User", uuid.New().String(), tc.streamVersion, tc.schemaVersion, []byte(`{}`),
					)
					var pgErr *pgconn.PgError
					if !errors.As(execErr, &pgErr) || pgErr.Code != "23514" {
						t.Fatalf("expected CHECK violation (23514), got: %v", execErr)
					}
				})
			}
		})
	}
}
