//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
)

// TestUser is the stream state model used for testing.
type TestUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type TestEvent struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func setupPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	// Spin up PostgreSQL container
	ctr, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("test_snapshot"),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		if err := ctr.Terminate(ctx); err != nil {
			t.Logf("terminate container: %v", err)
		}
	})

	connStr, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	// Create tables for the event store using the canonical store migration generator.
	eventStoreDDL, err := storemigrations.SQL(&storemigrations.Config{})
	if err != nil {
		t.Fatalf("generate event store DDL: %v", err)
	}
	// Create tables for snapshots
	snapshotDDL := `
	CREATE TABLE IF NOT EXISTS snapshots (
		stream_type TEXT NOT NULL,
		stream_id TEXT NOT NULL,
		schema_version INT NOT NULL,
		stream_version BIGINT NOT NULL,
		payload BYTEA NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (stream_type, stream_id, schema_version)
	);
	`

	if _, err := db.Exec(ctx, eventStoreDDL); err != nil {
		t.Fatalf("create event store tables: %v", err)
	}
	if _, err := db.Exec(ctx, snapshotDDL); err != nil {
		t.Fatalf("create snapshot tables: %v", err)
	}

	return db
}

func appendTestEvent(t *testing.T, ctx context.Context, tx pgx.Tx, es store.EventStore, id, eventType, name, email string, expectedVersion store.ExpectedVersion) int64 {
	t.Helper()
	payload, err := json.Marshal(TestEvent{Name: name, Email: email})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	events := []store.Event{
		{
			StreamType: "User",
			StreamID:   id,
			EventID:    uuid.New(),
			EventType:  eventType,
			Payload:    payload,
			CreatedAt:  time.Now(),
		},
	}

	res, err := es.Append(ctx, tx, expectedVersion, events)
	if err != nil {
		t.Fatalf("append event: %v", err)
	}

	return res.ToVersion()
}

func TestRawStoreGetPut(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	store, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()

	// 1. Get non-existent snapshot
	snap, err := store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if snap.StreamVersion != 0 {
		t.Errorf("expected version 0 for missing snapshot, got %d", snap.StreamVersion)
	}

	// 2. Put snapshot
	inputSnap := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 5,
		SchemaVersion: 1,
		Payload:       []byte(`{"id":"` + id + `","name":"Alice"}`),
	}
	err = store.Put(ctx, tx, &inputSnap)
	if err != nil {
		t.Fatalf("Put failed: %v", err)
	}

	// 3. Get snapshot and verify
	snap, err = store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if snap.StreamVersion != 5 {
		t.Errorf("expected version 5, got %d", snap.StreamVersion)
	}
	if snap.SchemaVersion != 1 {
		t.Errorf("expected schema version 1, got %d", snap.SchemaVersion)
	}
	if string(snap.Payload) != string(inputSnap.Payload) {
		t.Errorf("payload mismatch: got %s, expected %s", snap.Payload, inputSnap.Payload)
	}

	// 4. Overwrite/Update snapshot
	updatedSnap := inputSnap
	updatedSnap.StreamVersion = 10
	updatedSnap.Payload = []byte(`{"id":"` + id + `","name":"Alice Smith"}`)
	err = store.Put(ctx, tx, &updatedSnap)
	if err != nil {
		t.Fatalf("Put updated failed: %v", err)
	}

	// 5. Get snapshot and verify update
	snap, err = store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get updated failed: %v", err)
	}
	if snap.StreamVersion != 10 {
		t.Errorf("expected updated version 10, got %d", snap.StreamVersion)
	}
	if string(snap.Payload) != string(updatedSnap.Payload) {
		t.Errorf("payload mismatch: got %s, expected %s", snap.Payload, updatedSnap.Payload)
	}
}

func TestRawStoreMonotonicVersionGuard(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	store, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()

	// 1. Put initial snapshot at v30
	snap30 := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 30,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice","version":30}`),
	}
	if err := store.Put(ctx, tx, &snap30); err != nil {
		t.Fatalf("Put v30 failed: %v", err)
	}

	// Verify it was stored at v30
	snap, err := store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get v30 failed: %v", err)
	}
	if snap.StreamVersion != 30 {
		t.Fatalf("expected version 30, got %d", snap.StreamVersion)
	}

	// 2. Attempt to put an older snapshot at v10 (version regression)
	snap10 := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 10,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice","version":10}`),
	}
	if err := store.Put(ctx, tx, &snap10); err != nil {
		t.Fatalf("Put v10 should succeed as a no-op, got error: %v", err)
	}

	// Verify the row did NOT regress to v10
	snap, err = store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if snap.StreamVersion != 30 {
		t.Errorf("version regressed! expected 30, got %d", snap.StreamVersion)
	}
	if string(snap.Payload) != string(snap30.Payload) {
		t.Errorf("payload regressed! expected %s, got %s", snap30.Payload, snap.Payload)
	}

	// 3. Put snapshot at v31 (advancing version)
	snap31 := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 31,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice","version":31}`),
	}
	if err := store.Put(ctx, tx, &snap31); err != nil {
		t.Fatalf("Put v31 failed: %v", err)
	}

	snap, err = store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if snap.StreamVersion != 31 {
		t.Errorf("expected version 31, got %d", snap.StreamVersion)
	}
}

func TestRawStoreMultiVersionCoexistence(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	store, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()

	// 1. Put schema_version 1 at stream_version 10
	snapV1 := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 10,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice","schema":1}`),
	}
	if err := store.Put(ctx, tx, &snapV1); err != nil {
		t.Fatalf("Put schema 1 failed: %v", err)
	}

	// 2. Put schema_version 2 at stream_version 12 (different schema version for same stream)
	snapV2 := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 12,
		SchemaVersion: 2,
		Payload:       []byte(`{"full_name":"Alice Wonderland","schema":2}`),
	}
	if err := store.Put(ctx, tx, &snapV2); err != nil {
		t.Fatalf("Put schema 2 failed: %v", err)
	}

	// 3. Verify both rows coexist in PostgreSQL
	gotV1, err := store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get schema 1 failed: %v", err)
	}
	if gotV1.SchemaVersion != 1 || gotV1.StreamVersion != 10 {
		t.Errorf("expected schema 1 at stream version 10, got schema %d at version %d", gotV1.SchemaVersion, gotV1.StreamVersion)
	}
	if string(gotV1.Payload) != string(snapV1.Payload) {
		t.Errorf("schema 1 payload mismatch: got %s", gotV1.Payload)
	}

	gotV2, err := store.Get(ctx, tx, "User", id, 2)
	if err != nil {
		t.Fatalf("Get schema 2 failed: %v", err)
	}
	if gotV2.SchemaVersion != 2 || gotV2.StreamVersion != 12 {
		t.Errorf("expected schema 2 at stream version 12, got schema %d at version %d", gotV2.SchemaVersion, gotV2.StreamVersion)
	}

	// Query with maxSchemaVersion <= 0 rejects with error
	_, err = store.Get(ctx, tx, "User", id, 0)
	if err == nil {
		t.Fatal("expected error when maxSchemaVersion <= 0, got nil")
	}

	// 4. Advance schema 1 to stream_version 15 without altering schema 2
	snapV1Adv := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 15,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice Updated","schema":1}`),
	}
	if err := store.Put(ctx, tx, &snapV1Adv); err != nil {
		t.Fatalf("Put advanced schema 1 failed: %v", err)
	}

	gotV1Adv, err := store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get advanced schema 1 failed: %v", err)
	}
	if gotV1Adv.StreamVersion != 15 {
		t.Errorf("expected schema 1 at stream version 15, got %d", gotV1Adv.StreamVersion)
	}

	// Verify schema 2 is completely unchanged
	gotV2Check, err := store.Get(ctx, tx, "User", id, 2)
	if err != nil {
		t.Fatalf("Get schema 2 check failed: %v", err)
	}
	if gotV2Check.StreamVersion != 12 {
		t.Errorf("schema 2 was modified unexpectedly! expected stream version 12, got %d", gotV2Check.StreamVersion)
	}

	// 5. Monotonic check is scoped per (stream_type, stream_id, schema_version)
	// A lower stream_version 14 for schema 1 should not overwrite stream_version 15
	snapV1Old := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 14,
		SchemaVersion: 1,
		Payload:       []byte(`{"name":"Alice Stale","schema":1}`),
	}
	if err := store.Put(ctx, tx, &snapV1Old); err != nil {
		t.Fatalf("Put stale schema 1 failed: %v", err)
	}

	gotV1AfterStale, err := store.Get(ctx, tx, "User", id, 1)
	if err != nil {
		t.Fatalf("Get schema 1 after stale failed: %v", err)
	}
	if gotV1AfterStale.StreamVersion != 15 {
		t.Errorf("expected monotonic protection: stream version remained 15, got %d", gotV1AfterStale.StreamVersion)
	}
}

func TestRepositoryRehydration(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	applyBatchCallCount := 0
	eventsAppliedCount := 0
	config := snapshot.RepositoryConfig[*TestUser]{
		StreamType:    "User",
		SchemaVersion: 1,
		Initializer: func(id string) *TestUser {
			return &TestUser{ID: id}
		},
		ApplyBatch: func(_ context.Context, _ pgx.Tx, u *TestUser, events []store.PersistedEvent) (*TestUser, error) {
			applyBatchCallCount++
			for i := range events {
				eventsAppliedCount++
				var payload TestEvent
				if err := json.Unmarshal(events[i].Payload, &payload); err != nil {
					return nil, err
				}
				if payload.Name != "" {
					u.Name = payload.Name
				}
				if payload.Email != "" {
					u.Email = payload.Email
				}
			}
			return u, nil
		},
		Codec: snapshot.JSON[*TestUser](),
	}

	repo, err := snapshot.NewRepository(es, ss, config)
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}

	id := uuid.New().String()

	// --- Case A: Load with zero history ---
	tx, _ := db.Begin(ctx)
	res, err := repo.Load(ctx, tx, id)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("Load A failed: %v", err)
	}
	if res.StreamVersion != 0 {
		t.Errorf("expected version 0, got %d", res.StreamVersion)
	}
	if res.State.ID != id {
		t.Errorf("expected ID %s, got %s", id, res.State.ID)
	}
	if applyBatchCallCount != 0 || eventsAppliedCount != 0 {
		t.Errorf("expected 0 apply batch calls and 0 events, got %d calls, %d events", applyBatchCallCount, eventsAppliedCount)
	}

	// --- Case B: Load with events but no snapshot ---
	tx, _ = db.Begin(ctx)
	appendTestEvent(t, ctx, tx, es, id, "UserCreated", "Bob", "bob@example.com", store.NoStream())
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Bob S.", "", store.Exact(1))
	_ = tx.Commit(ctx)

	tx, _ = db.Begin(ctx)
	applyBatchCallCount = 0
	eventsAppliedCount = 0
	res, err = repo.Load(ctx, tx, id)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("Load B failed: %v", err)
	}
	if res.StreamVersion != 2 {
		t.Errorf("expected version 2, got %d", res.StreamVersion)
	}
	if res.State.Name != "Bob S." || res.State.Email != "bob@example.com" {
		t.Errorf("incorrect state rehydrated: %+v", res.State)
	}
	if applyBatchCallCount != 1 || eventsAppliedCount != 2 {
		t.Errorf("expected 1 apply batch call with 2 events, got %d calls, %d events", applyBatchCallCount, eventsAppliedCount)
	}

	// --- Case C: Save snapshot and load ---
	tx, _ = db.Begin(ctx)
	err = repo.Save(ctx, tx, id, res.StreamVersion, res.State)
	if err != nil {
		t.Fatalf("Save snapshot failed: %v", err)
	}
	_ = tx.Commit(ctx)

	// Append two more events (v3 and v4)
	tx, _ = db.Begin(ctx)
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Bobby", "", store.Exact(2))
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "", "bobby@example.com", store.Exact(3))
	_ = tx.Commit(ctx)

	// Load now: should read snapshot (v2) and only apply v3 and v4 in 1 batch call
	tx, _ = db.Begin(ctx)
	applyBatchCallCount = 0
	eventsAppliedCount = 0
	res, err = repo.Load(ctx, tx, id)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("Load C failed: %v", err)
	}
	if res.StreamVersion != 4 {
		t.Errorf("expected version 4, got %d", res.StreamVersion)
	}
	if res.State.Name != "Bobby" || res.State.Email != "bobby@example.com" {
		t.Errorf("incorrect state rehydrated: %+v", res.State)
	}
	if applyBatchCallCount != 1 || eventsAppliedCount != 2 {
		t.Errorf("expected 1 apply batch call with 2 delta events, got %d calls, %d events", applyBatchCallCount, eventsAppliedCount)
	}

	// --- Case D: Schema mismatch fallback ---
	// Create repo with SchemaVersion 2
	config.SchemaVersion = 2
	repoV2, err := snapshot.NewRepository(es, ss, config)
	if err != nil {
		t.Fatalf("create repository V2: %v", err)
	}

	// Load: snapshot is version 1, repo is version 2. Snapshot must be ignored.
	// It should replay all 4 events from version 1 in 1 batch call
	tx, _ = db.Begin(ctx)
	applyBatchCallCount = 0
	eventsAppliedCount = 0
	res, err = repoV2.Load(ctx, tx, id)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("Load D failed: %v", err)
	}
	if res.StreamVersion != 4 {
		t.Errorf("expected version 4, got %d", res.StreamVersion)
	}
	if applyBatchCallCount != 1 || eventsAppliedCount != 4 {
		t.Errorf("expected 1 apply batch call with 4 events (full replay), got %d calls, %d events", applyBatchCallCount, eventsAppliedCount)
	}
}

func TestRepositoryErrorBoundaries(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	config := snapshot.RepositoryConfig[*TestUser]{
		StreamType:    "User",
		SchemaVersion: 1,
		Initializer: func(id string) *TestUser {
			return &TestUser{ID: id}
		},
		ApplyBatch: func(_ context.Context, _ pgx.Tx, u *TestUser, events []store.PersistedEvent) (*TestUser, error) {
			for i := range events {
				var payload TestEvent
				if err := json.Unmarshal(events[i].Payload, &payload); err != nil {
					return nil, err
				}
				if payload.Name != "" {
					u.Name = payload.Name
				}
				if payload.Email != "" {
					u.Email = payload.Email
				}
			}
			return u, nil
		},
		Codec: snapshot.JSON[*TestUser](),
	}

	id := uuid.New().String()

	// 1. Validation errors in NewRepository
	t.Run("nil reader", func(t *testing.T) {
		_, err := snapshot.NewRepository(nil, ss, config)
		if err == nil {
			t.Error("expected error for nil reader")
		}
	})
	t.Run("nil snapshot store", func(t *testing.T) {
		_, err := snapshot.NewRepository(es, nil, config)
		if err == nil {
			t.Error("expected error for nil snapshot store")
		}
	})
	t.Run("empty stream type", func(t *testing.T) {
		cfg := config
		cfg.StreamType = ""
		_, err := snapshot.NewRepository(es, ss, cfg)
		if err == nil {
			t.Error("expected error for empty StreamType")
		}
	})
	t.Run("nil initializer", func(t *testing.T) {
		cfg := config
		cfg.Initializer = nil
		_, err := snapshot.NewRepository(es, ss, cfg)
		if err == nil {
			t.Error("expected error for nil Initializer")
		}
	})
	t.Run("nil codec", func(t *testing.T) {
		cfg := config
		cfg.Codec = nil
		_, err := snapshot.NewRepository(es, ss, cfg)
		if err == nil {
			t.Error("expected error for nil Codec")
		}
	})

	repo, err := snapshot.NewRepository(es, ss, config)
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}

	// 2. Save with invalid version
	tx, _ := db.Begin(ctx)
	defer tx.Rollback(ctx)

	err = repo.Save(ctx, tx, id, 0, &TestUser{ID: id})
	if err == nil {
		t.Error("expected error when saving snapshot with version 0")
	}

	err = repo.Save(ctx, tx, id, -5, &TestUser{ID: id})
	if err == nil {
		t.Error("expected error when saving snapshot with negative version")
	}

	// 3. Unmarshal failure
	// We put corrupt payload manually
	corruptSnap := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 3,
		SchemaVersion: 1,
		Payload:       []byte(`invalid-json-payload{}`),
	}
	if err := ss.Put(ctx, tx, &corruptSnap); err != nil {
		t.Fatalf("failed to write corrupt snapshot: %v", err)
	}

	// In default resilient mode, Load discards corrupt snapshot and falls back to full replay
	res, err := repo.Load(ctx, tx, id)
	if err != nil {
		t.Errorf("expected resilient load fallback, got error: %v", err)
	}
	if res.StreamVersion != 0 {
		t.Errorf("expected version 0 (empty stream), got %d", res.StreamVersion)
	}
	if res.State.ID != id {
		t.Errorf("expected user ID %q, got %q", id, res.State.ID)
	}

	// In strict mode (FailOnCorruptSnapshot: true), Load returns an ErrCorruptSnapshot-wrapped error
	strictConfig := config
	strictConfig.FailOnCorruptSnapshot = true
	strictRepo, err := snapshot.NewRepository(es, ss, strictConfig)
	if err != nil {
		t.Fatalf("create strict repository: %v", err)
	}
	_, err = strictRepo.Load(ctx, tx, id)
	if err == nil {
		t.Error("expected load error in strict mode due to corrupt JSON unmarshal")
	}
	if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
		t.Errorf("expected ErrCorruptSnapshot in strict mode, got: %v", err)
	}

	// 4. Save rejects snapshot when version does not exist in stream log
	err = repo.Save(ctx, tx, id, 100, &TestUser{ID: id, Name: "NonExistent"})
	if err == nil {
		t.Fatal("expected error saving at non-existent stream version, got nil")
	}

	// 5. Snapshot ahead of stream log falls back to full stream replay
	aheadID := uuid.New().String()
	// Append 2 events
	appendTestEvent(t, ctx, tx, es, aheadID, "UserCreated", "RealAlice", "alice@example.com", store.NoStream())
	appendTestEvent(t, ctx, tx, es, aheadID, "UserUpdated", "RealAlice Updated", "", store.Exact(1))

	// Manually inject a rogue snapshot claiming version 5000
	rogueSnap := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      aheadID,
		StreamVersion: 5000,
		SchemaVersion: 1,
		Payload:       []byte(`{"id":"` + aheadID + `","name":"PhantomAlice"}`),
	}
	if err := ss.Put(ctx, tx, &rogueSnap); err != nil {
		t.Fatalf("failed to insert rogue snapshot: %v", err)
	}

	resAhead, err := repo.Load(ctx, tx, aheadID)
	if err != nil {
		t.Fatalf("Load with ahead snapshot failed: %v", err)
	}
	if resAhead.SnapshotHit {
		t.Errorf("expected SnapshotHit to be false for snapshot ahead of stream")
	}
	if resAhead.StreamVersion != 2 {
		t.Errorf("expected StreamVersion 2, got %d", resAhead.StreamVersion)
	}
	if resAhead.EventsReplayed != 2 {
		t.Errorf("expected EventsReplayed 2, got %d", resAhead.EventsReplayed)
	}
	if resAhead.State.Name != "RealAlice Updated" {
		t.Errorf("expected state to be replayed from events ('RealAlice Updated'), got %q", resAhead.State.Name)
	}

	// 6. Orphan snapshot on empty stream falls back to initial state
	orphanID := uuid.New().String()
	orphanSnap := snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      orphanID,
		StreamVersion: 10,
		SchemaVersion: 1,
		Payload:       []byte(`{"id":"` + orphanID + `","name":"GhostAlice"}`),
	}
	if err := ss.Put(ctx, tx, &orphanSnap); err != nil {
		t.Fatalf("failed to insert orphan snapshot: %v", err)
	}

	resOrphan, err := repo.Load(ctx, tx, orphanID)
	if err != nil {
		t.Fatalf("Load with orphan snapshot failed: %v", err)
	}
	if resOrphan.SnapshotHit {
		t.Errorf("expected SnapshotHit to be false for orphan snapshot")
	}
	if resOrphan.StreamVersion != 0 {
		t.Errorf("expected StreamVersion 0, got %d", resOrphan.StreamVersion)
	}
	if resOrphan.EventsReplayed != 0 {
		t.Errorf("expected EventsReplayed 0, got %d", resOrphan.EventsReplayed)
	}
	if resOrphan.State.Name != "" {
		t.Errorf("expected empty name for initial state, got %q", resOrphan.State.Name)
	}
}

type TestUserV2 struct {
	ID       string `json:"id"`
	FullName string `json:"full_name"`
	Email    string `json:"email"`
}

func TestRepositoryMultiVersionRollingDeploymentAndUpcasting(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()

	// V1 configuration
	cfgV1 := snapshot.RepositoryConfig[*TestUser]{
		StreamType:    "User",
		SchemaVersion: 1,
		Initializer: func(id string) *TestUser {
			return &TestUser{ID: id}
		},
		ApplyBatch: func(_ context.Context, _ pgx.Tx, state *TestUser, events []store.PersistedEvent) (*TestUser, error) {
			for i := range events {
				var ev TestEvent
				if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
					return nil, err
				}
				if ev.Name != "" {
					state.Name = ev.Name
				}
				if ev.Email != "" {
					state.Email = ev.Email
				}
			}
			return state, nil
		},
		Codec: snapshot.JSON[*TestUser](),
	}

	// V2 configuration with Upcaster from Schema 1 -> Schema 2
	cfgV2 := snapshot.RepositoryConfig[*TestUserV2]{
		StreamType:    "User",
		SchemaVersion: 2,
		Initializer: func(id string) *TestUserV2 {
			return &TestUserV2{ID: id}
		},
		ApplyBatch: func(_ context.Context, _ pgx.Tx, state *TestUserV2, events []store.PersistedEvent) (*TestUserV2, error) {
			for i := range events {
				var ev TestEvent
				if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
					return nil, err
				}
				if ev.Name != "" {
					state.FullName = ev.Name
				}
				if ev.Email != "" {
					state.Email = ev.Email
				}
			}
			return state, nil
		},
		Codec: snapshot.JSON[*TestUserV2](),
		Upcasters: map[int]snapshot.Upcaster{
			1: func(fromVer int, payload []byte) ([]byte, error) {
				var v1 TestUser
				if err := json.Unmarshal(payload, &v1); err != nil {
					return nil, err
				}
				v2 := TestUserV2{
					ID:       v1.ID,
					FullName: v1.Name + " (Upcasted)",
					Email:    v1.Email,
				}
				return json.Marshal(v2)
			},
		},
	}

	repoV1, err := snapshot.NewRepository(es, ss, cfgV1)
	if err != nil {
		t.Fatalf("NewRepository v1: %v", err)
	}
	repoV2, err := snapshot.NewRepository(es, ss, cfgV2)
	if err != nil {
		t.Fatalf("NewRepository v2: %v", err)
	}

	// 1. Create stream with 3 events
	appendTestEvent(t, ctx, tx, es, id, "UserCreated", "Bob", "bob@example.com", store.NoStream())
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Bob Smith", "", store.Exact(1))
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Bob Smith Jr.", "", store.Exact(2))

	// 2. V1 pod loads stream and saves a v1 snapshot at stream_version 3
	loadV1, err := repoV1.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("V1 Load failed: %v", err)
	}
	if loadV1.StreamVersion != 3 || loadV1.State.Name != "Bob Smith Jr." {
		t.Fatalf("unexpected V1 state: version=%d, name=%s", loadV1.StreamVersion, loadV1.State.Name)
	}
	if err := repoV1.Save(ctx, tx, id, loadV1.StreamVersion, loadV1.State); err != nil {
		t.Fatalf("V1 Save failed: %v", err)
	}

	// 3. Append 2 delta events (v4 and v5)
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "", "bob.jr@example.com", store.Exact(3))
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Robert Smith Jr.", "", store.Exact(4))

	// 4. V2 pod loads stream: should load v1 snapshot, upcast it, and replay delta events 4 and 5
	loadV2, err := repoV2.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("V2 Load failed: %v", err)
	}
	if !loadV2.SnapshotHit {
		t.Error("expected V2 SnapshotHit = true")
	}
	if !loadV2.Upcasted {
		t.Error("expected V2 Upcasted = true")
	}
	if loadV2.SnapshotSchemaVersion != 1 {
		t.Errorf("expected SnapshotSchemaVersion = 1, got %d", loadV2.SnapshotSchemaVersion)
	}
	if loadV2.SnapshotVersion != 3 {
		t.Errorf("expected SnapshotVersion = 3, got %d", loadV2.SnapshotVersion)
	}
	if loadV2.StreamVersion != 5 {
		t.Errorf("expected StreamVersion = 5, got %d", loadV2.StreamVersion)
	}
	if loadV2.EventsReplayed != 2 {
		t.Errorf("expected EventsReplayed = 2, got %d", loadV2.EventsReplayed)
	}
	if loadV2.State.FullName != "Robert Smith Jr." {
		t.Errorf("expected FullName 'Robert Smith Jr.', got %q", loadV2.State.FullName)
	}
	if loadV2.State.Email != "bob.jr@example.com" {
		t.Errorf("expected Email 'bob.jr@example.com', got %q", loadV2.State.Email)
	}

	// 5. V2 pod saves snapshot at version 5 (schema_version 2)
	if err := repoV2.Save(ctx, tx, id, loadV2.StreamVersion, loadV2.State); err != nil {
		t.Fatalf("V2 Save failed: %v", err)
	}

	// 6. Verify Rolling Deployment Coexistence:
	// A surviving V1 pod can still load the stream without seeing or crashing on V2 snapshots!
	loadV1Survivor, err := repoV1.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("V1 survivor Load failed: %v", err)
	}
	if !loadV1Survivor.SnapshotHit {
		t.Error("expected V1 survivor SnapshotHit = true")
	}
	if loadV1Survivor.Upcasted {
		t.Error("expected V1 survivor Upcasted = false")
	}
	if loadV1Survivor.SnapshotSchemaVersion != 1 {
		t.Errorf("expected V1 SnapshotSchemaVersion = 1, got %d", loadV1Survivor.SnapshotSchemaVersion)
	}
	if loadV1Survivor.SnapshotVersion != 3 {
		t.Errorf("expected V1 SnapshotVersion = 3, got %d", loadV1Survivor.SnapshotVersion)
	}
	if loadV1Survivor.StreamVersion != 5 {
		t.Errorf("expected V1 StreamVersion = 5, got %d", loadV1Survivor.StreamVersion)
	}
	if loadV1Survivor.EventsReplayed != 2 {
		t.Errorf("expected V1 EventsReplayed = 2, got %d", loadV1Survivor.EventsReplayed)
	}
	if loadV1Survivor.State.Name != "Robert Smith Jr." {
		t.Errorf("expected V1 state name 'Robert Smith Jr.', got %q", loadV1Survivor.State.Name)
	}

	// And a V2 pod loads with a direct hit on the V2 snapshot (no upcasting, 0 delta events)
	loadV2Direct, err := repoV2.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("V2 direct Load failed: %v", err)
	}
	if !loadV2Direct.SnapshotHit {
		t.Error("expected V2 direct SnapshotHit = true")
	}
	if loadV2Direct.Upcasted {
		t.Error("expected V2 direct Upcasted = false")
	}
	if loadV2Direct.SnapshotSchemaVersion != 2 {
		t.Errorf("expected V2 direct SnapshotSchemaVersion = 2, got %d", loadV2Direct.SnapshotSchemaVersion)
	}
	if loadV2Direct.SnapshotVersion != 5 {
		t.Errorf("expected V2 direct SnapshotVersion = 5, got %d", loadV2Direct.SnapshotVersion)
	}
	if loadV2Direct.EventsReplayed != 0 {
		t.Errorf("expected V2 direct EventsReplayed = 0, got %d", loadV2Direct.EventsReplayed)
	}
}

type countingStreamReader struct {
	inner store.StreamReader
	calls int
}

func (c *countingStreamReader) ReadStream(ctx context.Context, tx pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
	c.calls++
	return c.inner.ReadStream(ctx, tx, streamType, streamID, fromVersion, toVersion)
}

func TestRawStoreDelete(t *testing.T) {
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

	idA := uuid.New().String()
	idB := uuid.New().String()

	snaps := []snapshot.Snapshot{
		{StreamType: "User", StreamID: idA, StreamVersion: 3, SchemaVersion: 1, Payload: []byte(`{"v":1}`)},
		{StreamType: "User", StreamID: idA, StreamVersion: 5, SchemaVersion: 2, Payload: []byte(`{"v":2}`)},
		{StreamType: "User", StreamID: idB, StreamVersion: 7, SchemaVersion: 1, Payload: []byte(`{"other":1}`)},
		{StreamType: "Order", StreamID: idA, StreamVersion: 2, SchemaVersion: 1, Payload: []byte(`{"order":1}`)},
	}
	for i := range snaps {
		if putErr := ss.Put(ctx, tx, &snaps[i]); putErr != nil {
			t.Fatalf("Put snapshot %d failed: %v", i, putErr)
		}
	}

	// Delete all User snapshots for idA across all schema versions
	if err := ss.Delete(ctx, tx, "User", idA); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	for _, schemaVer := range []int{1, 2} {
		got, getErr := ss.Get(ctx, tx, "User", idA, schemaVer)
		if getErr != nil {
			t.Fatalf("Get deleted schema %d failed: %v", schemaVer, getErr)
		}
		if got.StreamVersion != 0 {
			t.Errorf("expected deleted snapshot for schema %d to be gone, got version %d", schemaVer, got.StreamVersion)
		}
	}

	// Other stream ID and other stream type must remain untouched
	gotB, err := ss.Get(ctx, tx, "User", idB, 1)
	if err != nil {
		t.Fatalf("Get idB failed: %v", err)
	}
	if gotB.StreamVersion != 7 {
		t.Errorf("expected User/%s untouched at v7, got %d", idB, gotB.StreamVersion)
	}

	gotOrder, err := ss.Get(ctx, tx, "Order", idA, 1)
	if err != nil {
		t.Fatalf("Get Order/%s failed: %v", idA, err)
	}
	if gotOrder.StreamVersion != 2 {
		t.Errorf("expected Order/%s untouched at v2, got %d", idA, gotOrder.StreamVersion)
	}

	// Deleting again is idempotent
	if err := ss.Delete(ctx, tx, "User", idA); err != nil {
		t.Fatalf("idempotent second Delete failed: %v", err)
	}
}

func TestRepositoryApplyBatchAndSkipStreamVerification(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	reader := &countingStreamReader{inner: es}

	var batchCalls int
	var batchEvents int
	cfg := snapshot.RepositoryConfig[*TestUser]{
		StreamType:             "User",
		SchemaVersion:          1,
		SkipStreamVerification: true,
		Initializer: func(id string) *TestUser {
			return &TestUser{ID: id}
		},
		ApplyBatch: func(_ context.Context, tx pgx.Tx, state *TestUser, events []store.PersistedEvent) (*TestUser, error) {
			if tx == nil {
				return nil, errors.New("expected non-nil tx in ApplyBatch")
			}
			batchCalls++
			batchEvents = len(events)
			for i := range events {
				var ev TestEvent
				if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
					return nil, err
				}
				if ev.Name != "" {
					state.Name = ev.Name
				}
				if ev.Email != "" {
					state.Email = ev.Email
				}
			}
			return state, nil
		},
		Codec: snapshot.JSON[*TestUser](),
	}

	repo, err := snapshot.NewRepository(reader, ss, cfg)
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()
	appendTestEvent(t, ctx, tx, es, id, "UserCreated", "Alice", "alice@example.com", store.NoStream())
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice 2", "", store.Exact(1))

	// Save at v2 with SkipStreamVerification=true must not call ReadStream
	reader.calls = 0
	if saveErr := repo.Save(ctx, tx, id, 2, &TestUser{ID: id, Name: "Alice 2", Email: "alice@example.com"}); saveErr != nil {
		t.Fatalf("Save with SkipStreamVerification=true failed: %v", saveErr)
	}
	if reader.calls != 0 {
		t.Errorf("expected 0 ReadStream calls during Save with SkipStreamVerification=true, got %d", reader.calls)
	}

	// Saving at a non-existent version on another stream also bypasses ReadStream when SkipStreamVerification=true
	ghostID := uuid.New().String()
	reader.calls = 0
	if saveErr := repo.Save(ctx, tx, ghostID, 42, &TestUser{ID: ghostID, Name: "Ghost"}); saveErr != nil {
		t.Fatalf("expected Save with SkipStreamVerification=true to skip existence check, got: %v", saveErr)
	}
	if reader.calls != 0 {
		t.Errorf("expected 0 ReadStream calls for ghost save, got %d", reader.calls)
	}

	// Append 3 delta events (v3..v5) and Load: ApplyBatch should be called once with 3 events
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice 3", "", store.Exact(2))
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice 4", "", store.Exact(3))
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice 5", "a5@example.com", store.Exact(4))

	batchCalls = 0
	batchEvents = 0
	res, err := repo.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if batchCalls != 1 || batchEvents != 3 {
		t.Errorf("expected 1 ApplyBatch call with 3 events, got %d calls and %d events", batchCalls, batchEvents)
	}
	if res.SnapshotVersion != 2 || res.StreamVersion != 5 || res.EventsReplayed != 3 {
		t.Errorf("unexpected versions in result: %+v", res)
	}
	if res.State.Name != "Alice 5" || res.State.Email != "a5@example.com" {
		t.Errorf("unexpected state: %+v", res.State)
	}
}

func TestRepositoryTransformerRestoreSchemaVersionAndTx(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	if _, err := db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS tx_key_bindings (
			stream_id TEXT PRIMARY KEY,
			binding_tag TEXT NOT NULL
		);
	`); err != nil {
		t.Fatalf("create tx_key_bindings: %v", err)
	}

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	id := uuid.New().String()
	if _, err := tx.Exec(ctx, `INSERT INTO tx_key_bindings (stream_id, binding_tag) VALUES ($1, $2)`, id, "key-v1"); err != nil {
		t.Fatalf("insert key binding inside tx: %v", err)
	}

	var observedRestoreMeta, observedDecodeMeta snapshot.PayloadMeta
	txMetaTransformer := snapshot.FuncTransformer(
		func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			var tag string
			if err := tx.QueryRow(ctx, `SELECT binding_tag FROM tx_key_bindings WHERE stream_id = $1`, meta.StreamID).Scan(&tag); err != nil {
				return nil, fmt.Errorf("lookup binding tag on transform: %w", err)
			}
			prefix := fmt.Sprintf("%s|%s|%s|%d|%d|", tag, meta.StreamType, meta.StreamID, meta.StreamVersion, meta.SchemaVersion)
			return append([]byte(prefix), payload...), nil
		},
		func(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			observedRestoreMeta = meta
			var tag string
			if err := tx.QueryRow(ctx, `SELECT binding_tag FROM tx_key_bindings WHERE stream_id = $1`, meta.StreamID).Scan(&tag); err != nil {
				return nil, fmt.Errorf("lookup binding tag on restore: %w", err)
			}
			prefix := []byte(fmt.Sprintf("%s|%s|%s|%d|%d|", tag, meta.StreamType, meta.StreamID, meta.StreamVersion, meta.SchemaVersion))
			if !bytes.HasPrefix(payload, prefix) {
				return nil, fmt.Errorf("%w: AAD header mismatch (expected prefix %q)", snapshot.ErrCorruptSnapshot, string(prefix))
			}
			return bytes.TrimPrefix(payload, prefix), nil
		},
	)

	applyV1 := func(_ context.Context, _ pgx.Tx, s *TestUser, events []store.PersistedEvent) (*TestUser, error) {
		for i := range events {
			var ev TestEvent
			if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
				return nil, err
			}
			if ev.Name != "" {
				s.Name = ev.Name
			}
			if ev.Email != "" {
				s.Email = ev.Email
			}
		}
		return s, nil
	}

	repoV1, err := snapshot.NewRepository(es, ss, snapshot.RepositoryConfig[*TestUser]{
		StreamType:    "User",
		SchemaVersion: 1,
		Initializer:   func(id string) *TestUser { return &TestUser{ID: id} },
		ApplyBatch:    applyV1,
		Codec:         snapshot.JSON[*TestUser](),
		Transformers:  []snapshot.PayloadTransformer{txMetaTransformer},
	})
	if err != nil {
		t.Fatalf("NewRepository v1: %v", err)
	}

	appendTestEvent(t, ctx, tx, es, id, "UserCreated", "Alice", "alice@example.com", store.NoStream())
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice V1", "", store.Exact(1))

	if saveErr := repoV1.Save(ctx, tx, id, 2, &TestUser{ID: id, Name: "Alice V1", Email: "alice@example.com"}); saveErr != nil {
		t.Fatalf("Save v1 failed: %v", saveErr)
	}

	// Append delta event v3
	appendTestEvent(t, ctx, tx, es, id, "UserUpdated", "Alice Delta", "", store.Exact(2))

	repoV2, err := snapshot.NewRepository(es, ss, snapshot.RepositoryConfig[*TestUserV2]{
		StreamType:    "User",
		SchemaVersion: 2,
		Initializer:   func(id string) *TestUserV2 { return &TestUserV2{ID: id} },
		ApplyBatch: func(_ context.Context, _ pgx.Tx, s *TestUserV2, events []store.PersistedEvent) (*TestUserV2, error) {
			for i := range events {
				var ev TestEvent
				if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
					return nil, err
				}
				if ev.Name != "" {
					s.FullName = ev.Name
				}
				if ev.Email != "" {
					s.Email = ev.Email
				}
			}
			return s, nil
		},
		Codec: snapshot.FuncCodec(
			func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, s *TestUserV2) ([]byte, error) {
				return json.Marshal(s)
			},
			func(_ context.Context, _ pgx.Tx, meta snapshot.PayloadMeta, payload []byte) (*TestUserV2, error) {
				observedDecodeMeta = meta
				var s TestUserV2
				if err := json.Unmarshal(payload, &s); err != nil {
					return nil, err
				}
				return &s, nil
			},
		),
		Transformers: []snapshot.PayloadTransformer{txMetaTransformer},
		Upcasters: map[int]snapshot.Upcaster{
			1: func(_ int, payload []byte) ([]byte, error) {
				var v1 TestUser
				if err := json.Unmarshal(payload, &v1); err != nil {
					return nil, err
				}
				return json.Marshal(TestUserV2{
					ID:       v1.ID,
					FullName: v1.Name,
					Email:    v1.Email,
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewRepository v2: %v", err)
	}

	res, err := repoV2.Load(ctx, tx, id)
	if err != nil {
		t.Fatalf("Load v2 failed: %v", err)
	}

	if !res.SnapshotHit || !res.Upcasted || res.SnapshotSchemaVersion != 1 || res.SnapshotVersion != 2 || res.StreamVersion != 3 {
		t.Fatalf("unexpected load result metadata: %+v", res)
	}
	if res.State.FullName != "Alice Delta" || res.State.Email != "alice@example.com" {
		t.Errorf("unexpected state: %+v", res.State)
	}
	if observedRestoreMeta.SchemaVersion != 1 || observedRestoreMeta.StreamVersion != 2 {
		t.Errorf("expected Restore meta SchemaVersion=1, StreamVersion=2, got %+v", observedRestoreMeta)
	}
	if observedDecodeMeta.SchemaVersion != 2 || observedDecodeMeta.StreamVersion != 2 {
		t.Errorf("expected Decode meta SchemaVersion=2, StreamVersion=2, got %+v", observedDecodeMeta)
	}
}

func TestRepositoryFailFastOnPgErrorAndCanceledContext(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	ss, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	id := uuid.New().String()

	// Seed stream and valid snapshot in committed transaction
	seedTx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	appendTestEvent(t, ctx, seedTx, es, id, "UserCreated", "Alice", "alice@example.com", store.NoStream())
	if putErr := ss.Put(ctx, seedTx, &snapshot.Snapshot{
		StreamType:    "User",
		StreamID:      id,
		StreamVersion: 1,
		SchemaVersion: 1,
		Payload:       []byte(`{"id":"` + id + `","name":"Alice","email":"alice@example.com"}`),
	}); putErr != nil {
		t.Fatalf("Put seed snapshot: %v", putErr)
	}
	if commitErr := seedTx.Commit(ctx); commitErr != nil {
		t.Fatalf("commit seed tx: %v", commitErr)
	}

	baseApply := func(_ context.Context, _ pgx.Tx, s *TestUser, events []store.PersistedEvent) (*TestUser, error) {
		for i := range events {
			var ev TestEvent
			if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
				return nil, err
			}
			s.Name = ev.Name
			s.Email = ev.Email
		}
		return s, nil
	}

	t.Run("PostgreSQL error in Restore does not fall back to ReadStream (avoids 25P02)", func(t *testing.T) {
		reader := &countingStreamReader{inner: es}
		rejectedCalled := false

		repo, err := snapshot.NewRepository(reader, ss, snapshot.RepositoryConfig[*TestUser]{
			StreamType:            "User",
			SchemaVersion:         1,
			FailOnCorruptSnapshot: false,
			Initializer:           func(id string) *TestUser { return &TestUser{ID: id} },
			ApplyBatch:            baseApply,
			Codec:                 snapshot.JSON[*TestUser](),
			OnSnapshotRejected:    func(_ context.Context, _, _ string, _ error) { rejectedCalled = true },
			Transformers: []snapshot.PayloadTransformer{
				snapshot.FuncTransformer(nil, func(ctx context.Context, tx pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
					var dummy int
					if queryErr := tx.QueryRow(ctx, `SELECT 1 FROM missing_table_causes_pg_error`).Scan(&dummy); queryErr != nil {
						return nil, queryErr
					}
					return payload, nil
				}),
			},
		})
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer tx.Rollback(ctx)

		_, loadErr := repo.Load(ctx, tx, id)
		if loadErr == nil {
			t.Fatal("expected PostgreSQL error from Load, got nil")
		}
		var pgErr *pgconn.PgError
		if !errors.As(loadErr, &pgErr) || pgErr.Code != "42P01" {
			t.Fatalf("expected *pgconn.PgError code 42P01 (not 25P02), got: %v", loadErr)
		}
		if errors.Is(loadErr, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected PgError not to be wrapped as ErrCorruptSnapshot, got: %v", loadErr)
		}
		if reader.calls != 0 {
			t.Errorf("expected ReadStream NOT to be called after PgError in Restore, got %d calls", reader.calls)
		}
		if rejectedCalled {
			t.Error("expected OnSnapshotRejected NOT to be called on PgError")
		}
		if !strings.Contains(loadErr.Error(), "transformer 0 failed to restore snapshot payload") {
			t.Errorf("unexpected error context: %v", loadErr)
		}
	})

	t.Run("context.Canceled in Restore does not fall back to ReadStream", func(t *testing.T) {
		reader := &countingStreamReader{inner: es}
		rejectedCalled := false

		loadCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		repo, err := snapshot.NewRepository(reader, ss, snapshot.RepositoryConfig[*TestUser]{
			StreamType:            "User",
			SchemaVersion:         1,
			FailOnCorruptSnapshot: false,
			Initializer:           func(id string) *TestUser { return &TestUser{ID: id} },
			ApplyBatch:            baseApply,
			Codec:                 snapshot.JSON[*TestUser](),
			OnSnapshotRejected:    func(_ context.Context, _, _ string, _ error) { rejectedCalled = true },
			Transformers: []snapshot.PayloadTransformer{
				snapshot.FuncTransformer(nil, func(ctx context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
					cancel()
					return nil, ctx.Err()
				}),
			},
		})
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer tx.Rollback(ctx)

		_, loadErr := repo.Load(loadCtx, tx, id)
		if !errors.Is(loadErr, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", loadErr)
		}
		if errors.Is(loadErr, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected context.Canceled not to be wrapped as ErrCorruptSnapshot, got: %v", loadErr)
		}
		if reader.calls != 0 {
			t.Errorf("expected ReadStream NOT to be called on context.Canceled, got %d calls", reader.calls)
		}
		if rejectedCalled {
			t.Error("expected OnSnapshotRejected NOT to be called on context.Canceled")
		}
	})
}
