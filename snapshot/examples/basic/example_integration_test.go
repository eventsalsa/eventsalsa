//go:build integration

package main

import (
	"compress/gzip"
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
)

func setupTestDeps(t *testing.T) *exampleDeps {
	t.Helper()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("test_snapshot_examples"),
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

	if err := setupTables(ctx, db); err != nil {
		t.Fatalf("setupTables: %v", err)
	}

	snapshotStore, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		t.Fatalf("create snapshot store: %v", err)
	}

	hmacKey, err := newRandomKey()
	if err != nil {
		t.Fatalf("newRandomKey: %v", err)
	}

	return &exampleDeps{
		db:            db,
		eventStore:    storepostgres.NewStore(storepostgres.DefaultStoreConfig()),
		snapshotStore: snapshotStore,
		hmacKey:       hmacKey,
	}
}

func seedUserStream(t *testing.T, ctx context.Context, deps *exampleDeps, userID string) int64 {
	t.Helper()

	gz, err := snapshot.Gzip()
	if err != nil {
		t.Fatalf("Gzip: %v", err)
	}
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion:          1,
		skipStreamVerification: true,
		transformers:           []snapshot.PayloadTransformer{gz, newHMACMetaTransformer(deps.hmacKey)},
	}))
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	ver, err := stepCreateUser(ctx, deps.db, deps.eventStore, userID)
	if err != nil {
		t.Fatalf("stepCreateUser: %v", err)
	}
	if err := stepAppendEmailChanges(ctx, deps.db, deps.eventStore, userID, ver); err != nil {
		t.Fatalf("stepAppendEmailChanges: %v", err)
	}
	ver, err = stepSaveSnapshotWithPolicy(ctx, deps.db, deps.eventStore, repo, userID)
	if err != nil {
		t.Fatalf("stepSaveSnapshotWithPolicy: %v", err)
	}
	ver, err = stepAppendNameChanges(ctx, deps.db, deps.eventStore, userID, ver)
	if err != nil {
		t.Fatalf("stepAppendNameChanges: %v", err)
	}
	return ver
}

func TestSchemaCheckConstraints(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()

	cases := []struct {
		name          string
		streamVersion int64
		schemaVersion int
	}{
		{name: "stream_version zero", streamVersion: 0, schemaVersion: 1},
		{name: "schema_version zero", streamVersion: 1, schemaVersion: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := deps.db.Exec(ctx,
				`INSERT INTO snapshots (stream_type, stream_id, stream_version, schema_version, payload) VALUES ($1, $2, $3, $4, $5)`,
				streamTypeUser, uuid.New().String(), tc.streamVersion, tc.schemaVersion, []byte("{}"),
			)
			if err == nil {
				t.Fatalf("expected CHECK constraint failure for %s, got nil", tc.name)
			}
		})
	}
}

func TestExampleLifecycleAndEventVersion(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()
	userID := uuid.New().String()

	gz, err := snapshot.Gzip()
	if err != nil {
		t.Fatalf("Gzip: %v", err)
	}
	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion:          1,
		skipStreamVerification: true,
		transformers:           []snapshot.PayloadTransformer{gz, newHMACMetaTransformer(deps.hmacKey)},
	}))
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	// Empty load returns initialized state at version 0.
	tx, err := deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	emptyRes, err := repo.Load(ctx, tx, userID)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("load empty: %v", err)
	}
	if emptyRes.StreamVersion != 0 || emptyRes.SnapshotHit || emptyRes.State.ID != userID {
		t.Fatalf("unexpected empty load result: %+v (state=%+v)", emptyRes, emptyRes.State)
	}

	finalVer := seedUserStream(t, ctx, deps, userID)
	if finalVer != 7 {
		t.Fatalf("finalVer = %d, want 7", finalVer)
	}

	// Verify every persisted event has event_version = 1 (not 0).
	var totalEvents, nonV1Events int
	err = deps.db.QueryRow(ctx,
		`SELECT COUNT(*), COUNT(*) FILTER (WHERE event_version <> 1) FROM events WHERE stream_type = $1 AND stream_id = $2`,
		streamTypeUser, userID,
	).Scan(&totalEvents, &nonV1Events)
	if err != nil {
		t.Fatalf("query event versions: %v", err)
	}
	if totalEvents != 7 || nonV1Events != 0 {
		t.Fatalf("events count=%d non_v1=%d, want 7 and 0", totalEvents, nonV1Events)
	}

	// Verify snapshot hit replays only v6 and v7 and preserves state updated via replay.
	tx, err = deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	res, err := repo.Load(ctx, tx, userID)
	if err != nil {
		t.Fatalf("load from snapshot: %v", err)
	}
	if !res.SnapshotHit || res.SnapshotVersion != 5 || res.EventsReplayed != 2 || res.StreamVersion != 7 {
		t.Fatalf("unexpected load result: %+v", res)
	}
	if res.State.Email != "alice.smith.hq@example.com" || res.State.Name != "Alice Smith" || res.State.Version != 7 {
		t.Fatalf("unexpected rehydrated user: %+v", res.State)
	}
}

func TestNoDestructiveTruncate(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()

	existingID := uuid.New().String()
	seedUserStream(t, ctx, deps, existingID)

	// Running setupTables and runWithPool again must preserve pre-existing stream data.
	if err := runWithPool(ctx, deps.db); err != nil {
		t.Fatalf("runWithPool: %v", err)
	}

	var eventCount int
	if err := deps.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM events WHERE stream_type = $1 AND stream_id = $2`,
		streamTypeUser, existingID,
	).Scan(&eventCount); err != nil {
		t.Fatalf("count existing events: %v", err)
	}
	if eventCount != 7 {
		t.Fatalf("existing stream event count = %d, want 7", eventCount)
	}
}

func TestUpcastWithTransformersAndMissingUpcasterFallback(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()
	userID := uuid.New().String()
	seedUserStream(t, ctx, deps, userID)

	// v2 repo restores gzip + HMAC with meta.SchemaVersion==1, upcasts v1 -> v2, replays v6 & v7.
	gzBounded, err := snapshot.GzipWithMaxBytes(gzip.BestSpeed, maxDecompressedBytes)
	if err != nil {
		t.Fatalf("GzipWithMaxBytes: %v", err)
	}
	repoV2, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 2,
		upcasters:     map[int]snapshot.Upcaster{1: upcastUserV1ToV2},
		transformers:  []snapshot.PayloadTransformer{gzBounded, newHMACMetaTransformer(deps.hmacKey)},
	}))
	if err != nil {
		t.Fatalf("NewRepository v2: %v", err)
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	resV2, err := repoV2.Load(ctx, tx, userID)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("load v2: %v", err)
	}
	if !resV2.SnapshotHit || !resV2.Upcasted || resV2.SnapshotSchemaVersion != 1 || resV2.EventsReplayed != 2 {
		t.Fatalf("unexpected v2 upcast result: %+v", resV2)
	}
	if resV2.State.Tier != "standard" || resV2.State.Name != "Alice Smith" || resV2.State.Email != "alice.smith.hq@example.com" {
		t.Fatalf("unexpected v2 state: %+v", resV2.State)
	}

	// v3 repo without upcasters falls back to full replay and fires OnSnapshotRejected.
	var rejectedReason string
	repoV3, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 3,
		onSnapshotRejected: func(_ context.Context, _ string, reason string, _ error) {
			rejectedReason = reason
		},
	}))
	if err != nil {
		t.Fatalf("NewRepository v3: %v", err)
	}

	tx, err = deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	resV3, err := repoV3.Load(ctx, tx, userID)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatalf("load v3: %v", err)
	}
	if resV3.SnapshotHit || resV3.Upcasted || resV3.EventsReplayed != 7 {
		t.Fatalf("unexpected v3 fallback result: %+v", resV3)
	}
	if rejectedReason == "" {
		t.Fatal("expected OnSnapshotRejected to be called for missing upcaster")
	}
}

func TestCorruptSnapshotAndIsFatalError(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()
	userID := uuid.New().String()

	if _, err := stepCreateUser(ctx, deps.db, deps.eventStore, userID); err != nil {
		t.Fatalf("stepCreateUser: %v", err)
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := deps.snapshotStore.Put(ctx, tx, &snapshot.Snapshot{
		StreamType:    streamTypeUser,
		StreamID:      userID,
		StreamVersion: 1,
		SchemaVersion: 1,
		Payload:       []byte("not-gzip-or-json"),
	}); err != nil {
		t.Fatalf("put corrupt snapshot: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit corrupt snapshot: %v", err)
	}

	gz, err := snapshot.Gzip()
	if err != nil {
		t.Fatalf("Gzip: %v", err)
	}

	t.Run("resilient fallback", func(t *testing.T) {
		var rejectedReason string
		repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
			schemaVersion: 1,
			transformers:  []snapshot.PayloadTransformer{gz},
			onSnapshotRejected: func(_ context.Context, _ string, reason string, _ error) {
				rejectedReason = reason
			},
		}))
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}
		tx, err := deps.db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		res, err := repo.Load(ctx, tx, userID)
		if err != nil {
			t.Fatalf("resilient Load: %v", err)
		}
		if res.SnapshotHit || res.EventsReplayed != 1 || rejectedReason == "" {
			t.Fatalf("unexpected resilient result: res=%+v reason=%q", res, rejectedReason)
		}
	})

	t.Run("fail on corrupt snapshot", func(t *testing.T) {
		repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
			schemaVersion:         1,
			transformers:          []snapshot.PayloadTransformer{gz},
			failOnCorruptSnapshot: true,
		}))
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}
		tx, err := deps.db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		_, err = repo.Load(ctx, tx, userID)
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Fatalf("got err %v, want ErrCorruptSnapshot", err)
		}
	})

	t.Run("IsFatalError aborts without fallback or rejection hook", func(t *testing.T) {
		rejectedCalled := false
		repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
			schemaVersion: 1,
			transformers: []snapshot.PayloadTransformer{
				snapshot.FuncTransformer(
					func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
						return payload, nil
					},
					func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
						return nil, errExampleKeyUnavailable
					},
				),
			},
			isFatalError: func(err error) bool {
				return errors.Is(err, errExampleKeyUnavailable)
			},
			onSnapshotRejected: func(_ context.Context, _ string, _ string, _ error) {
				rejectedCalled = true
			},
		}))
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}
		tx, err := deps.db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		_, err = repo.Load(ctx, tx, userID)
		if !errors.Is(err, errExampleKeyUnavailable) {
			t.Fatalf("got err %v, want errExampleKeyUnavailable", err)
		}
		if rejectedCalled {
			t.Fatal("OnSnapshotRejected must not be called for IsFatalError")
		}
	})
}

func TestVersionParityGuardAndStoreDelete(t *testing.T) {
	deps := setupTestDeps(t)
	ctx := context.Background()
	userID := uuid.New().String()
	otherID := uuid.New().String()
	seedUserStream(t, ctx, deps, userID)
	seedUserStream(t, ctx, deps, otherID)

	repo, err := snapshot.NewRepository(deps.eventStore, deps.snapshotStore, newUserRepoConfig(repoOptions{
		schemaVersion: 1,
	}))
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	tx, err := deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	err = repo.Save(ctx, tx, userID, 7, &User{ID: userID, Version: 1})
	_ = tx.Rollback(ctx)
	if err == nil {
		t.Fatal("expected Version parity guard error for mismatched state version, got nil")
	}

	// Delete snapshots for userID (also add schema_version=2 row to confirm all versions are deleted).
	tx, err = deps.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := deps.snapshotStore.Put(ctx, tx, &snapshot.Snapshot{
		StreamType:    streamTypeUser,
		StreamID:      userID,
		StreamVersion: 7,
		SchemaVersion: 2,
		Payload:       []byte(`{}`),
	}); err != nil {
		t.Fatalf("put v2 snapshot: %v", err)
	}
	if err := deps.snapshotStore.Delete(ctx, tx, streamTypeUser, userID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// Delete is idempotent.
	if err := deps.snapshotStore.Delete(ctx, tx, streamTypeUser, userID); err != nil {
		t.Fatalf("idempotent Delete: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit delete: %v", err)
	}

	var remainingTarget, remainingOther int
	if err := deps.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM snapshots WHERE stream_type = $1 AND stream_id = $2`,
		streamTypeUser, userID,
	).Scan(&remainingTarget); err != nil {
		t.Fatalf("count target snapshots: %v", err)
	}
	if err := deps.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM snapshots WHERE stream_type = $1 AND stream_id = $2`,
		streamTypeUser, otherID,
	).Scan(&remainingOther); err != nil {
		t.Fatalf("count other snapshots: %v", err)
	}
	if remainingTarget != 0 || remainingOther != 1 {
		t.Fatalf("remaining snapshots target=%d other=%d, want 0 and 1", remainingTarget, remainingOther)
	}
}
