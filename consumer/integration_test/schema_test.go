//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

const infraSchema = "infra"

func generateConsumerSQLForSchema(t testing.TB, outputDir, schema string) []byte {
	t.Helper()

	config := &consumermigrations.Config{
		OutputFolder:      outputDir,
		OutputFilename:    "consumer_" + schema + ".sql",
		InstancesTable:    schema + ".consumer_instances",
		AssignmentsTable:  schema + ".consumer_assignments",
		CheckpointsTable:  schema + ".consumer_checkpoints",
		LeaderLeasesTable: schema + ".consumer_leader_leases",
	}
	if err := consumermigrations.GeneratePostgres(config); err != nil {
		t.Fatalf("generate %s consumer migration: %v", schema, err)
	}

	sqlBytes, err := os.ReadFile(filepath.Join(outputDir, config.OutputFilename))
	if err != nil {
		t.Fatalf("read %s consumer migration: %v", schema, err)
	}

	return sqlBytes
}

func TestSchemaQualifiedConsumerTables(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	if _, err := controlDB.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, infraSchema)); err != nil {
		t.Fatalf("drop %s schema: %v", infraSchema, err)
	}
	t.Cleanup(func() {
		_, _ = controlDB.Exec(context.Background(), fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, infraSchema))
	})

	ddl := generateConsumerSQLForSchema(t, t.TempDir(), infraSchema)
	if _, err := controlDB.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("execute schema-qualified consumer migration: %v", err)
	}

	var gapSkipTableCount int
	if err := controlDB.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM information_schema.tables
		WHERE table_schema = $1 AND table_name = 'projection_gap_skips'
	`, infraSchema).Scan(&gapSkipTableCount); err != nil {
		t.Fatalf("check projection_gap_skips absence: %v", err)
	}
	if gapSkipTableCount != 0 {
		t.Fatalf("found %d projection_gap_skips tables in schema %s, want 0", gapSkipTableCount, infraSchema)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("schema-proj", "consumer-1", nil)

	options := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyLease),
		consumerpkg.WithInstancesTable(infraSchema+".consumer_instances"),
		consumerpkg.WithAssignmentsTable(infraSchema+".consumer_assignments"),
		consumerpkg.WithCheckpointsTable(infraSchema+".consumer_checkpoints"),
		consumerpkg.WithLeaderLeasesTable(infraSchema+".consumer_leader_leases"),
	)
	harness := startTestConsumerWithProjections(t, "consumer-1",
		[]consumerpkg.TxProjection{projection},
		options...,
	)

	appended := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		checkpoint, err := consumerpostgres.GetCheckpoint(ctx, controlDB, infraSchema+".consumer_checkpoints", projection.Name())
		if err != nil {
			return err
		}
		if checkpoint != latest {
			return fmt.Errorf("%s checkpoint=%+v want %+v", infraSchema, checkpoint, latest)
		}
		return nil
	})

	if checkpoint, err := consumerpostgres.GetCheckpoint(ctx, controlDB, consumerpostgres.DefaultCheckpointsTable, projection.Name()); !errors.Is(err, consumerpostgres.ErrCheckpointNotFound) {
		t.Fatalf("default public checkpoint=%+v (err=%v), want ErrCheckpointNotFound", checkpoint, err)
	}

	harness.stop(t)
}

func TestMissingCheckpointHaltsInsteadOfReplaying(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("missing-cp-proj", "consumer-1", nil)

	options := append(defaultConsumerOptions(), consumerpkg.WithMaxConsecutiveFailures(1))
	harness := startTestConsumerWithProjections(t, "consumer-1",
		[]consumerpkg.TxProjection{projection},
		options...,
	)

	first := appendTestEvents(t, controlDB, eventStore, 1, "Order")
	firstCursor := cursorOf(first)
	waitForErr(t, defaultWaitTimeout, func() error {
		cp, err := consumerpostgres.GetCheckpoint(ctx, controlDB, consumerpostgres.DefaultCheckpointsTable, projection.Name())
		if err != nil {
			return err
		}
		if cp != firstCursor {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, firstCursor)
		}
		return nil
	})

	if _, err := controlDB.Exec(ctx, `DELETE FROM consumer_checkpoints WHERE handler_name = $1`, projection.Name()); err != nil {
		t.Fatalf("delete checkpoint row: %v", err)
	}

	appendTestEvents(t, controlDB, eventStore, 1, "Order")

	exitErr := harness.awaitExit(t, defaultWaitTimeout)
	if !errors.Is(exitErr, consumerpkg.ErrConsecutiveFailures) || !errors.Is(exitErr, consumerpostgres.ErrCheckpointNotFound) {
		t.Fatalf("daemon exit error = %v, want ErrConsecutiveFailures wrapping ErrCheckpointNotFound", exitErr)
	}
	if rows := getHandledRows(t, controlDB, projection.Name()); len(rows) != 1 {
		t.Fatalf("handled rows after checkpoint deletion = %d, want 1 (no replay from 0)", len(rows))
	}
}

func TestMultiSchemaAdvisoryLeaderIsolation(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	schemas := []string{"ctx_a", "ctx_b"}
	for _, schema := range schemas {
		if _, err := controlDB.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schema)); err != nil {
			t.Fatalf("drop %s schema: %v", schema, err)
		}
		schemaName := schema
		t.Cleanup(func() {
			_, _ = controlDB.Exec(context.Background(), fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schemaName))
		})

		ddl := generateConsumerSQLForSchema(t, t.TempDir(), schema)
		if _, err := controlDB.Exec(ctx, string(ddl)); err != nil {
			t.Fatalf("execute %s consumer migration: %v", schema, err)
		}
	}

	projA := newTestProjection("proj-a", "consumer-a", []string{"OrderA"})
	projB := newTestProjection("proj-b", "consumer-b", []string{"OrderB"})

	optsA := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyAdvisory),
		consumerpkg.WithInstancesTable("ctx_a.consumer_instances"),
		consumerpkg.WithAssignmentsTable("ctx_a.consumer_assignments"),
		consumerpkg.WithCheckpointsTable("ctx_a.consumer_checkpoints"),
		consumerpkg.WithLeaderLeasesTable("ctx_a.consumer_leader_leases"),
	)
	optsB := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyAdvisory),
		consumerpkg.WithInstancesTable("ctx_b.consumer_instances"),
		consumerpkg.WithAssignmentsTable("ctx_b.consumer_assignments"),
		consumerpkg.WithCheckpointsTable("ctx_b.consumer_checkpoints"),
		consumerpkg.WithLeaderLeasesTable("ctx_b.consumer_leader_leases"),
	)

	harnessA := startTestConsumerWithProjections(t, "consumer-a",
		[]consumerpkg.TxProjection{projA},
		optsA...,
	)
	harnessB := startTestConsumerWithProjections(t, "consumer-b",
		[]consumerpkg.TxProjection{projB},
		optsB...,
	)

	keyA, err := consumerpostgres.DeriveLeaderLockKey("ctx_a.consumer_instances", "ctx_a.consumer_assignments", "ctx_a.consumer_checkpoints")
	if err != nil {
		t.Fatalf("DeriveLeaderLockKey(ctx_a) error = %v", err)
	}
	keyB, err := consumerpostgres.DeriveLeaderLockKey("ctx_b.consumer_instances", "ctx_b.consumer_assignments", "ctx_b.consumer_checkpoints")
	if err != nil {
		t.Fatalf("DeriveLeaderLockKey(ctx_b) error = %v", err)
	}
	if keyA == keyB {
		t.Fatalf("derived lock keys unexpectedly equal: %d", keyA)
	}

	waitForErr(t, defaultWaitTimeout, func() error {
		if !harnessA.daemon.IsLeader() || !harnessB.daemon.IsLeader() {
			return fmt.Errorf("leaders not both elected: a=%v b=%v", harnessA.daemon.IsLeader(), harnessB.daemon.IsLeader())
		}
		var lockCount int
		if err := controlDB.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM pg_locks
			WHERE locktype = 'advisory'
			  AND ((classid::bigint << 32) | objid::bigint) IN ($1, $2)
		`, keyA, keyB).Scan(&lockCount); err != nil {
			return err
		}
		if lockCount != 2 {
			return fmt.Errorf("advisory lock count=%d, want 2 distinct keys (%d, %d)", lockCount, keyA, keyB)
		}
		return nil
	})

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "OrderA", Count: 2},
		testEventBatch{StreamType: "OrderB", Count: 3},
	)
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		cpA, err := consumerpostgres.GetCheckpoint(ctx, controlDB, "ctx_a.consumer_checkpoints", projA.Name())
		if err != nil {
			return err
		}
		if cpA != latest {
			return fmt.Errorf("ctx_a checkpoint=%+v want %+v", cpA, latest)
		}
		cpB, err := consumerpostgres.GetCheckpoint(ctx, controlDB, "ctx_b.consumer_checkpoints", projB.Name())
		if err != nil {
			return err
		}
		if cpB != latest {
			return fmt.Errorf("ctx_b checkpoint=%+v want %+v", cpB, latest)
		}
		return nil
	})

	harnessA.stop(t)
	harnessB.stop(t)

	// Verify explicit WithLeaderLockKey override acquires that exact PostgreSQL advisory lock key.
	const customLockKey int64 = 9876543210987654
	projCustom := newTestProjection("proj-custom", "consumer-custom", []string{"OrderA"})
	optsCustom := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyAdvisory),
		consumerpkg.WithLeaderLockKey(customLockKey),
		consumerpkg.WithInstancesTable("ctx_a.consumer_instances"),
		consumerpkg.WithAssignmentsTable("ctx_a.consumer_assignments"),
		consumerpkg.WithCheckpointsTable("ctx_a.consumer_checkpoints"),
	)
	harnessCustom := startTestConsumerWithProjections(t, "consumer-custom",
		[]consumerpkg.TxProjection{projCustom},
		optsCustom...,
	)

	waitForErr(t, defaultWaitTimeout, func() error {
		if !harnessCustom.daemon.IsLeader() {
			return fmt.Errorf("custom key daemon not leader yet")
		}
		var count int
		if err := controlDB.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM pg_locks
			WHERE locktype = 'advisory'
			  AND ((classid::bigint << 32) | objid::bigint) = $1
		`, customLockKey).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("custom advisory lock count=%d, want 1", count)
		}
		return nil
	})

	harnessCustom.stop(t)
}
