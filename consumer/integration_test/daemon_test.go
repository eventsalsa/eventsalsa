//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"
	"uuid"

	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func TestConsumer_SingleConsumerMultipleProjections(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projectionAll := newTestProjection("projection-all", "consumer-1", nil)
	projectionAccounts := newTestProjection("projection-accounts", "consumer-1", []string{"Account"})
	projectionOrders := newTestProjection("projection-orders", "consumer-1", []string{"Order"})

	consumer := startTestConsumer(t, "consumer-1", []*testProjection{projectionAll, projectionAccounts, projectionOrders}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 3 {
			return fmt.Errorf("expected 3 assignments, got %d", len(assignments))
		}
		for _, assignment := range assignments {
			if !assignment.Assigned || assignment.InstanceID != consumer.daemon.ID() {
				return fmt.Errorf("projection %s not assigned to consumer-1 yet", assignment.HandlerName)
			}
		}
		return nil
	})

	appended := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "Account", Count: 3},
		testEventBatch{StreamType: "Order", Count: 2},
	)
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if rows := getHandledRows(t, controlDB, projectionAll.Name()); len(rows) != 5 {
			return fmt.Errorf("projection-all handled %d rows, want 5", len(rows))
		}
		if rows := getHandledRows(t, controlDB, projectionAccounts.Name()); len(rows) != 3 {
			return fmt.Errorf("projection-accounts handled %d rows, want 3", len(rows))
		}
		if rows := getHandledRows(t, controlDB, projectionOrders.Name()); len(rows) != 2 {
			return fmt.Errorf("projection-orders handled %d rows, want 2", len(rows))
		}
		if checkpoint := getCheckpoint(t, controlDB, projectionAll.Name()); checkpoint != latest {
			return fmt.Errorf("projection-all checkpoint=%+v want %+v", checkpoint, latest)
		}
		if checkpoint := getCheckpoint(t, controlDB, projectionAccounts.Name()); checkpoint != latest {
			return fmt.Errorf("projection-accounts checkpoint=%+v want %+v (MVCC horizon cursor)", checkpoint, latest)
		}
		if checkpoint := getCheckpoint(t, controlDB, projectionOrders.Name()); checkpoint != latest {
			return fmt.Errorf("projection-orders checkpoint=%+v want %+v (MVCC horizon cursor)", checkpoint, latest)
		}
		return nil
	})
}

func TestRebalance_ScaleUp_ConsumersReassignWithoutDuplication(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	consumer1Projections := []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
		newTestProjection("projection-3", "consumer-1", nil),
		newTestProjection("projection-4", "consumer-1", nil),
	}
	consumer1 := startTestConsumer(t, "consumer-1", consumer1Projections, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer1.daemon.ID()] != 4 {
			return fmt.Errorf("consumer-1 has %d projections, want 4", counts[consumer1.daemon.ID()])
		}
		return nil
	})

	initial := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "Account", Count: 3},
		testEventBatch{StreamType: "Order", Count: 2},
	)
	initialLatestPos := initial[len(initial)-1].GlobalPosition

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 5 {
				return fmt.Errorf("%s handled %d rows, want 5", name, len(rows))
			}
		}
		return nil
	})

	consumer2Projections := []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
		newTestProjection("projection-3", "consumer-2", nil),
		newTestProjection("projection-4", "consumer-2", nil),
	}
	consumer2 := startTestConsumer(t, "consumer-2", consumer2Projections, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if len(counts) != 2 {
			return fmt.Errorf("expected 2 consumers in assignment map, got %d", len(counts))
		}
		values := []int{counts[consumer1.daemon.ID()], counts[consumer2.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("assignment split=%v want [2 2]", values)
		}
		return nil
	})

	more := appendTestEvents(t, controlDB, eventStore, 3, "Invoice")
	finalLatest := cursorOf(more)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 8 {
				return fmt.Errorf("%s handled %d rows, want 8", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != finalLatest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, finalLatest)
			}
		}
		labels := handledByAfter(t, controlDB, initialLatestPos)
		if len(labels) != 2 || labels[0] != "consumer-1" || labels[1] != "consumer-2" {
			return fmt.Errorf("post-rebalance events handled by %v, want both consumers", labels)
		}
		return nil
	})
}

func TestRebalance_ScaleDown_ConsumerStops_SurvivorOwnsAllProjections(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
		newTestProjection("projection-3", "consumer-1", nil),
		newTestProjection("projection-4", "consumer-1", nil),
	}, defaultConsumerOptions()...)
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
		newTestProjection("projection-3", "consumer-2", nil),
		newTestProjection("projection-4", "consumer-2", nil),
	}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		values := []int{counts[consumer1.daemon.ID()], counts[consumer2.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("assignment split=%v want [2 2]", values)
		}
		return nil
	})

	first := appendTestEvents(t, controlDB, eventStore, 2, "Customer")
	firstLatestPos := first[len(first)-1].GlobalPosition
	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 2 {
				return fmt.Errorf("%s handled %d rows, want 2", name, len(rows))
			}
		}
		return nil
	})

	consumer2.stop(t)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer1.daemon.ID()] != 4 || len(counts) != 1 {
			return fmt.Errorf("survivor assignments=%v, want consumer-1 => 4", counts)
		}
		if consumers := countInstanceRows(t, controlDB); consumers != 1 {
			return fmt.Errorf("consumer_instances has %d rows, want 1", consumers)
		}
		return nil
	})

	more := appendTestEvents(t, controlDB, eventStore, 3, "Customer")
	finalLatest := cursorOf(more)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 5 {
				return fmt.Errorf("%s handled %d rows, want 5", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != finalLatest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, finalLatest)
			}
		}
		labels := handledByAfter(t, controlDB, firstLatestPos)
		if len(labels) != 1 || labels[0] != "consumer-1" {
			return fmt.Errorf("post-scale-down events handled by %v, want only consumer-1", labels)
		}
		return nil
	})
}

func TestConsumerStartupCleanup_RemovesVeryStaleInstanceRows(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	projection := newTestProjection("projection-cleanup-stale", "consumer-1", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := consumerpostgres.EnsureHandlersRegistered(ctx, controlDB, consumerpostgres.DefaultAssignmentsTable, []string{projection.Name()}); err != nil {
		t.Fatalf("ensure projection registered: %v", err)
	}

	staleInstanceID := uuid.New()
	insertInstanceRow(t, controlDB, staleInstanceID, time.Now().Add(-5*time.Second))
	assignProjectionToInstance(t, controlDB, projection.Name(), staleInstanceID)

	consumer := startTestConsumer(t, "consumer-1", []*testProjection{projection},
		append(defaultConsumerOptions(), consumerpkg.WithHeartbeatTimeout(2*time.Second))...,
	)

	waitForErr(t, defaultWaitTimeout, func() error {
		if instanceRowExists(t, controlDB, staleInstanceID) {
			return fmt.Errorf("stale instance row %s still exists", staleInstanceID)
		}
		if !instanceRowExists(t, controlDB, consumer.daemon.ID()) {
			return fmt.Errorf("instance row %s not registered yet", consumer.daemon.ID())
		}
		if consumers := countInstanceRows(t, controlDB); consumers != 1 {
			return fmt.Errorf("consumer_instances has %d rows, want 1", consumers)
		}

		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer.daemon.ID() {
			return fmt.Errorf("assignments=%v want projection assigned to new instance", assignments)
		}

		return nil
	})
}

func TestConsumerStartupCleanup_PreservesRowsNewerThanCleanupThreshold(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	projection := newTestProjection("projection-cleanup-preserve", "consumer-1", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := consumerpostgres.EnsureHandlersRegistered(ctx, controlDB, consumerpostgres.DefaultAssignmentsTable, []string{projection.Name()}); err != nil {
		t.Fatalf("ensure projection registered: %v", err)
	}

	staleButRetainedInstanceID := uuid.New()
	insertInstanceRow(t, controlDB, staleButRetainedInstanceID, time.Now().Add(-3*time.Second))
	assignProjectionToInstance(t, controlDB, projection.Name(), staleButRetainedInstanceID)

	consumer := startTestConsumer(t, "consumer-1", []*testProjection{projection},
		append(defaultConsumerOptions(), consumerpkg.WithHeartbeatTimeout(2*time.Second))...,
	)

	waitForErr(t, defaultWaitTimeout, func() error {
		if !instanceRowExists(t, controlDB, staleButRetainedInstanceID) {
			return fmt.Errorf("instance row %s was removed, want retained", staleButRetainedInstanceID)
		}
		if !instanceRowExists(t, controlDB, consumer.daemon.ID()) {
			return fmt.Errorf("instance row %s not registered yet", consumer.daemon.ID())
		}
		if consumers := countInstanceRows(t, controlDB); consumers != 2 {
			return fmt.Errorf("consumer_instances has %d rows, want 2", consumers)
		}

		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer.daemon.ID() {
			return fmt.Errorf("assignments=%v want projection assigned to new instance", assignments)
		}

		return nil
	})
}

func TestDispatcher_WakeupDispatcher_IdleProjectionsWakePromptly(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("projection-idle", "consumer-1", nil)
	consumer := startTestConsumer(t, "consumer-1", []*testProjection{
		projection,
	},
		append(defaultConsumerOptions(),
			consumerpkg.WithPollInterval(5*time.Second),
			consumerpkg.WithMaxPollInterval(5*time.Second),
		)...,
	)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer.daemon.ID() {
			return fmt.Errorf("projection not assigned to consumer-1 yet")
		}
		return nil
	})

	time.Sleep(1500 * time.Millisecond)

	start := time.Now()
	appended := appendTestEvents(t, controlDB, eventStore, 1, "Wakeup")
	latest := cursorOf(appended)

	waitForErr(t, 2*time.Second, func() error {
		rows := getHandledRows(t, controlDB, projection.Name())
		if len(rows) != 1 {
			return fmt.Errorf("projection handled %d rows, want 1", len(rows))
		}
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v", checkpoint, latest)
		}
		return nil
	})

	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("dispatcher wakeup took %s; expected processing well before the 5s poll interval", elapsed)
	}
}

func TestTransactionalIntegrity_MidBatchFailureRollsBackAndRetriesFromCheckpoint(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("projection-fail-once", "consumer-1", nil)
	consumer := startTestConsumer(t, "consumer-1", []*testProjection{projection}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer.daemon.ID() {
			return fmt.Errorf("projection not assigned to consumer-1 yet")
		}
		return nil
	})

	appended := appendTestEvents(t, controlDB, eventStore, 3, "Payment")
	projection.FailUntilCleared(appended[1].GlobalPosition, errors.New("boom"))
	lastCursor := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if projection.AttemptCount(appended[1].GlobalPosition) < 1 {
			return fmt.Errorf("failing event was not attempted yet")
		}
		if projection.AttemptCount(appended[0].GlobalPosition) < 1 {
			return fmt.Errorf("first event was not attempted yet")
		}
		if rows := getHandledRows(t, controlDB, projection.Name()); len(rows) != 0 {
			return fmt.Errorf("read model has %d committed rows, want 0 before retry succeeds", len(rows))
		}
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); !checkpoint.IsZero() {
			return fmt.Errorf("checkpoint=%+v want zero while projection is failing", checkpoint)
		}
		return nil
	})

	projection.ClearFailure(appended[1].GlobalPosition)

	waitForErr(t, defaultWaitTimeout, func() error {
		rows := getHandledRows(t, controlDB, projection.Name())
		if len(rows) != 3 {
			return fmt.Errorf("committed rows=%d want 3", len(rows))
		}
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != lastCursor {
			return fmt.Errorf("checkpoint=%+v want %+v", checkpoint, lastCursor)
		}
		if projection.AttemptCount(appended[0].GlobalPosition) < 2 {
			return fmt.Errorf("first event attempts=%d want at least 2 to prove retry from same checkpoint", projection.AttemptCount(appended[0].GlobalPosition))
		}
		return nil
	})
}

func TestCheckpointCorrectness_RestartResumesFromPersistedCheckpoint(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
	}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer1.daemon.ID()] != 2 {
			return fmt.Errorf("consumer-1 assignments=%v want 2 projections", counts)
		}
		return nil
	})

	first := appendTestEvents(t, controlDB, eventStore, 3, "Shipment")
	firstLatest := cursorOf(first)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 3 {
				return fmt.Errorf("%s handled %d rows, want 3", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != firstLatest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, firstLatest)
			}
		}
		return nil
	})

	consumer1.stop(t)

	second := appendTestEvents(t, controlDB, eventStore, 2, "Shipment")
	finalLatest := cursorOf(second)

	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
	}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer2.daemon.ID()] != 2 || len(counts) != 1 {
			return fmt.Errorf("consumer-2 assignments=%v want all projections", counts)
		}
		return nil
	})

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2"} {
			rows := getHandledRows(t, controlDB, name)
			if len(rows) != 5 {
				return fmt.Errorf("%s handled %d rows, want 5", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != finalLatest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, finalLatest)
			}
		}
		labels := handledByAfter(t, controlDB, firstLatest.GlobalPosition)
		if len(labels) != 1 || labels[0] != "consumer-2" {
			return fmt.Errorf("post-restart events handled by %v want only consumer-2", labels)
		}
		return nil
	})
}

func TestLeaderFailover_NewLeaderElectedAndRebalancingContinues(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
		newTestProjection("projection-3", "consumer-1", nil),
		newTestProjection("projection-4", "consumer-1", nil),
	}, defaultConsumerOptions()...)
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
		newTestProjection("projection-3", "consumer-2", nil),
		newTestProjection("projection-4", "consumer-2", nil),
	}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		values := []int{counts[consumer1.daemon.ID()], counts[consumer2.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("assignment split=%v want [2 2]", values)
		}
		return nil
	})

	consumer1.stop(t)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer2.daemon.ID()] != 4 || len(counts) != 1 {
			return fmt.Errorf("post-failover assignments=%v want consumer-2 => 4", counts)
		}
		return nil
	})

	consumer3 := startTestConsumer(t, "consumer-3", []*testProjection{
		newTestProjection("projection-1", "consumer-3", nil),
		newTestProjection("projection-2", "consumer-3", nil),
		newTestProjection("projection-3", "consumer-3", nil),
		newTestProjection("projection-4", "consumer-3", nil),
	}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if len(counts) != 2 {
			return fmt.Errorf("expected 2 consumers after replacement, got %v", counts)
		}
		values := []int{counts[consumer2.daemon.ID()], counts[consumer3.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("replacement split=%v want [2 2]", values)
		}
		return nil
	})

	appended := appendTestEvents(t, controlDB, eventStore, 2, "Invoice")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 2 {
				return fmt.Errorf("%s handled %d rows, want 2", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != latest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, latest)
			}
		}
		labels := handledByAfter(t, controlDB, 0)
		if len(labels) != 2 {
			return fmt.Errorf("handled_by=%v want two active consumers", labels)
		}
		return nil
	})
}

func TestLeaseLeaderFailover_NewLeaderElectedAndRebalancingContinues(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	options := append(defaultConsumerOptions(), consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyLease))

	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
		newTestProjection("projection-3", "consumer-1", nil),
		newTestProjection("projection-4", "consumer-1", nil),
	}, options...)
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
		newTestProjection("projection-3", "consumer-2", nil),
		newTestProjection("projection-4", "consumer-2", nil),
	}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		values := []int{counts[consumer1.daemon.ID()], counts[consumer2.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("assignment split=%v want [2 2]", values)
		}
		return nil
	})

	consumer1.stop(t)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer2.daemon.ID()] != 4 || len(counts) != 1 {
			return fmt.Errorf("post-failover assignments=%v want consumer-2 => 4", counts)
		}
		return nil
	})

	consumer3 := startTestConsumer(t, "consumer-3", []*testProjection{
		newTestProjection("projection-1", "consumer-3", nil),
		newTestProjection("projection-2", "consumer-3", nil),
		newTestProjection("projection-3", "consumer-3", nil),
		newTestProjection("projection-4", "consumer-3", nil),
	}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if len(counts) != 2 {
			return fmt.Errorf("expected 2 consumers after replacement, got %v", counts)
		}
		values := []int{counts[consumer2.daemon.ID()], counts[consumer3.daemon.ID()]}
		sort.Ints(values)
		if values[0] != 2 || values[1] != 2 {
			return fmt.Errorf("replacement split=%v want [2 2]", values)
		}
		return nil
	})

	appended := appendTestEvents(t, controlDB, eventStore, 2, "Invoice")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"projection-1", "projection-2", "projection-3", "projection-4"} {
			if rows := getHandledRows(t, controlDB, name); len(rows) != 2 {
				return fmt.Errorf("%s handled %d rows, want 2", name, len(rows))
			}
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != latest {
				return fmt.Errorf("%s checkpoint=%+v want %+v", name, checkpoint, latest)
			}
		}
		labels := handledByAfter(t, controlDB, 0)
		if len(labels) != 2 {
			return fmt.Errorf("handled_by=%v want two active consumers", labels)
		}
		return nil
	})
}

func TestLeaseLeader_UncleanCrash_SurvivorTakesOver(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	options := append(defaultConsumerOptions(), consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyLease))

	// Start only one consumer first, it will become leader
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
	}, options...)

	// Wait for consumer1 to become leader
	waitForErr(t, defaultWaitTimeout, func() error {
		leaderID, _, err := consumerpostgres.GetLease(context.Background(), controlDB, consumerpostgres.DefaultLeaderLeasesTable)
		if err != nil {
			return err
		}
		if leaderID != consumer1.daemon.ID() {
			return fmt.Errorf("expected consumer-1 (%s) to be leader, got %s", consumer1.daemon.ID(), leaderID)
		}
		return nil
	})

	// Start consumer2 (standby)
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
	}, options...)

	// Confirm consumer2 does not become leader (consumer1 is still leader)
	time.Sleep(300 * time.Millisecond)
	leaderID, _, err := consumerpostgres.GetLease(context.Background(), controlDB, consumerpostgres.DefaultLeaderLeasesTable)
	if err != nil {
		t.Fatalf("failed to query lease: %v", err)
	}
	if leaderID != consumer1.daemon.ID() {
		t.Fatalf("expected consumer-1 to remain leader, got %s", leaderID)
	}

	// Now stop consumer1. To simulate an unclean crash (where it doesn't release the lease),
	// we will manually overwrite the lease table row to assign it to a fake dead leader
	// with an active lease expiring in 400ms.
	consumer1.stop(t)

	fakeLeaderID := uuid.New()
	ctx := context.Background()
	_, err = controlDB.Exec(ctx, `
		INSERT INTO consumer_instances (instance_id, heartbeat_at, created_at, updated_at)
		VALUES ($1, NOW(), NOW(), NOW())
	`, pgUUID(fakeLeaderID))
	if err != nil {
		t.Fatalf("failed to register fake leader: %v", err)
	}

	_, err = controlDB.Exec(ctx, `
		INSERT INTO consumer_leader_leases (lease_key, leader_id, expires_at, updated_at)
		VALUES ('leader', $1, NOW() + INTERVAL '400 milliseconds', NOW())
		ON CONFLICT (lease_key) DO UPDATE
		SET leader_id = EXCLUDED.leader_id,
		    expires_at = EXCLUDED.expires_at,
		    updated_at = EXCLUDED.updated_at
	`, pgUUID(fakeLeaderID))
	if err != nil {
		t.Fatalf("failed to inject fake leader lease: %v", err)
	}

	// Verify consumer2 is still not the leader immediately (since the fake lease is still active)
	time.Sleep(100 * time.Millisecond)
	currentLeader, _, err := consumerpostgres.GetLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable)
	if err != nil {
		t.Fatalf("query current lease: %v", err)
	}
	if currentLeader != fakeLeaderID {
		t.Fatalf("expected lease to still be held by fake leader %s, got %s", fakeLeaderID, currentLeader)
	}

	// Wait for the fake lease to expire and consumer2 to take over
	waitForErr(t, 2*time.Second, func() error {
		leader, _, err := consumerpostgres.GetLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable)
		if err != nil {
			return err
		}
		if leader != consumer2.daemon.ID() {
			return fmt.Errorf("expected consumer-2 (%s) to take over leadership, got %s", consumer2.daemon.ID(), leader)
		}
		return nil
	})

	// Once consumer2 becomes leader, it should rebalance and assign the projections to itself
	waitForErr(t, defaultWaitTimeout, func() error {
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer2.daemon.ID()] != 2 || len(counts) != 1 {
			return fmt.Errorf("expected consumer-2 to take all 2 assignments, got %v", counts)
		}
		return nil
	})

	consumer2.stop(t)
}

func TestLeaseLeader_CascadingDelete_SchemaConstraint(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	instanceID := uuid.New()

	// 1. Insert instance node
	_, err := controlDB.Exec(ctx, `
		INSERT INTO consumer_instances (instance_id, heartbeat_at, created_at, updated_at)
		VALUES ($1, NOW(), NOW(), NOW())
	`, pgUUID(instanceID))
	if err != nil {
		t.Fatalf("failed to insert instance: %v", err)
	}

	// 2. Insert lease pointing to instance
	_, err = controlDB.Exec(ctx, `
		INSERT INTO consumer_leader_leases (lease_key, leader_id, expires_at)
		VALUES ('leader', $1, NOW() + INTERVAL '1 hour')
	`, pgUUID(instanceID))
	if err != nil {
		t.Fatalf("failed to insert lease: %v", err)
	}

	// 3. Delete instance node
	_, err = controlDB.Exec(ctx, `
		DELETE FROM consumer_instances WHERE instance_id = $1
	`, pgUUID(instanceID))
	if err != nil {
		t.Fatalf("failed to delete instance: %v", err)
	}

	// 4. Get lease and assert it was deleted (which GetLease returns as uuid.Nil() because there is no row anymore)
	leaderID, _, err := consumerpostgres.GetLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable)
	if err != nil {
		t.Fatalf("failed to get lease: %v", err)
	}
	if leaderID != uuid.Nil() {
		t.Fatalf("expected leader lease to be cascadingly deleted (GetLease returns uuid.Nil), got %s", leaderID)
	}
}

func TestLeaseLeader_ReleaseLease_Success(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	instanceID := uuid.New()

	// 1. Insert instance node
	_, err := controlDB.Exec(ctx, `
		INSERT INTO consumer_instances (instance_id, heartbeat_at, created_at, updated_at)
		VALUES ($1, NOW(), NOW(), NOW())
	`, pgUUID(instanceID))
	if err != nil {
		t.Fatalf("failed to insert instance: %v", err)
	}

	// 2. Try to acquire lease
	acquired, err := consumerpostgres.TryAcquireLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable, instanceID, 1*time.Hour)
	if err != nil {
		t.Fatalf("failed to acquire lease: %v", err)
	}
	if !acquired {
		t.Fatalf("expected lease to be acquired")
	}

	// 3. Release lease and verify it does not trigger foreign key constraint error
	err = consumerpostgres.ReleaseLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable, instanceID)
	if err != nil {
		t.Fatalf("failed to release lease: %v", err)
	}

	// 4. Verify leader_id in database is NULL (not uuid.Nil or any other value)
	var leaderIDStr *string
	err = controlDB.QueryRow(ctx, `
		SELECT leader_id FROM consumer_leader_leases WHERE lease_key = 'leader'
	`).Scan(&leaderIDStr)
	if err != nil {
		t.Fatalf("failed to query leader_id directly: %v", err)
	}
	if leaderIDStr != nil {
		t.Fatalf("expected leader_id database column to be NULL, but got %q", *leaderIDStr)
	}

	// 5. GetLease should return uuid.Nil()
	leaderID, _, err := consumerpostgres.GetLease(ctx, controlDB, consumerpostgres.DefaultLeaderLeasesTable)
	if err != nil {
		t.Fatalf("failed to get lease: %v", err)
	}
	if leaderID != uuid.Nil() {
		t.Fatalf("expected GetLease to return uuid.Nil, got %s", leaderID)
	}
}

func TestConsumer_SplitBrain_OwnershipLost(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	// 1. Start consumer-1 with a projection. Consumer-1 will become leader and assign the projection to itself.
	projection := newTestProjection("projection-split-brain", "consumer-1", nil)
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{projection}, defaultConsumerOptions()...)

	// Wait for projection assignment to consumer-1
	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer1.daemon.ID() {
			return fmt.Errorf("projection not assigned to consumer-1 yet")
		}
		return nil
	})

	// Append first event
	appended := appendTestEvents(t, controlDB, eventStore, 1, "Invoice")
	latestPos := appended[len(appended)-1].GlobalPosition
	latestCursor := cursorOf(appended)

	// Verify consumer-1 processes first event
	waitForErr(t, defaultWaitTimeout, func() error {
		rows := getHandledRows(t, controlDB, projection.Name())
		if len(rows) != 1 || rows[0].GlobalPosition != latestPos {
			return fmt.Errorf("handled rows=%v want position %d", rows, latestPos)
		}
		return nil
	})

	// Delete consumer-1's registration instance row.
	// This simulates consumer-1 being considered dead or dropped by the cluster.
	_, err := controlDB.Exec(context.Background(), "DELETE FROM consumer_instances WHERE instance_id = $1", pgUUID(consumer1.daemon.ID()))
	if err != nil {
		t.Fatalf("failed to delete consumer-1 registration: %v", err)
	}

	// Manually reassign ownership in the database to a different instance ID
	newInstanceID := uuid.New()
	insertInstanceRow(t, controlDB, newInstanceID, time.Now())
	assignProjectionToInstance(t, controlDB, projection.Name(), newInstanceID)

	// Append second event
	moreAppended := appendTestEvents(t, controlDB, eventStore, 1, "Invoice")
	moreLatest := cursorOf(moreAppended)

	// Verify that consumer-1 does NOT process the second event because it lost ownership
	time.Sleep(1200 * time.Millisecond)
	rows := getHandledRows(t, controlDB, projection.Name())
	if len(rows) != 1 {
		t.Fatalf("expected handled rows to stay at 1, but got %d (consumer-1 processed event after losing ownership)", len(rows))
	}
	checkpoint := getCheckpoint(t, controlDB, projection.Name())
	if checkpoint != latestCursor {
		t.Fatalf("expected checkpoint to stay at %+v, but got %+v (moreLatest=%+v)", latestCursor, checkpoint, moreLatest)
	}

	consumer1.stop(t)
}

func TestLeaderFailover_AdvisoryLock_UncleanCrash(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	options := append(defaultConsumerOptions(), consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyAdvisory))

	// Start consumer-1 first so it acquires the advisory lock and both initial assignments deterministically.
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
		newTestProjection("projection-2", "consumer-1", nil),
	}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		if !consumer1.daemon.IsLeader() {
			return fmt.Errorf("consumer-1 is not leader yet")
		}
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer1.daemon.ID()] != 2 || len(counts) != 1 {
			return fmt.Errorf("consumer-1 assignments=%v want 2", counts)
		}
		return nil
	})

	// Retrieve the pg backend PID holding consumer-1's advisory lock before starting standby.
	var pid int
	waitForErr(t, defaultWaitTimeout, func() error {
		return controlDB.QueryRow(context.Background(), `
			SELECT pid FROM pg_locks
			WHERE locktype = 'advisory'
			  AND ((classid::bigint << 32) | objid::bigint) = $1
			LIMIT 1
		`, consumerpostgres.LeaderLockKey).Scan(&pid)
	})

	// Start consumer-2 (standby) and confirm balanced 1/1 assignments while consumer-1 remains leader.
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
		newTestProjection("projection-2", "consumer-2", nil),
	}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		if !consumer1.daemon.IsLeader() || consumer2.daemon.IsLeader() {
			return fmt.Errorf("leaders=(%v, %v), want (true, false)", consumer1.daemon.IsLeader(), consumer2.daemon.IsLeader())
		}
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer1.daemon.ID()] != 1 || counts[consumer2.daemon.ID()] != 1 || len(counts) != 2 {
			return fmt.Errorf("pre-crash assignments=%v want [1, 1]", counts)
		}
		return nil
	})

	// Terminate the database session of consumer-1's leader connection (unclean crash).
	_, err := controlDB.Exec(context.Background(), "SELECT pg_terminate_backend($1)", pid)
	if err != nil {
		t.Fatalf("failed to terminate leader backend session: %v", err)
	}

	// Cancel consumer1's context to simulate the process dying.
	consumer1.cancel()

	// Verify consumer-2 takes over leadership and both assignments.
	waitForErr(t, defaultWaitTimeout, func() error {
		if !consumer2.daemon.IsLeader() {
			return fmt.Errorf("consumer-2 is not leader yet")
		}
		counts := assignedProjectionCounts(getAssignments(t, controlDB))
		if counts[consumer2.daemon.ID()] != 2 || len(counts) != 1 {
			return fmt.Errorf("post-crash assignments=%v want consumer-2 => 2", counts)
		}
		return nil
	})

	consumer1.stop(t)
	consumer2.stop(t)
}

func TestLeaseLeader_HeartbeatRenewalHiccupAndSelfDemotion(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	options := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyLease),
		consumerpkg.WithHeartbeatInterval(100*time.Millisecond),
		consumerpkg.WithHeartbeatTimeout(800*time.Millisecond),
	)

	// Start consumer-1 (becomes leader)
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection("projection-1", "consumer-1", nil),
	}, options...)

	// Wait for consumer-1 to become leader
	waitForErr(t, defaultWaitTimeout, func() error {
		leaderID, _, err := consumerpostgres.GetLease(context.Background(), controlDB, consumerpostgres.DefaultLeaderLeasesTable)
		if err != nil {
			return err
		}
		if leaderID != consumer1.daemon.ID() {
			return fmt.Errorf("expected consumer-1 to be leader")
		}
		return nil
	})

	// Start consumer-2 (standby)
	consumer2 := startTestConsumer(t, "consumer-2", []*testProjection{
		newTestProjection("projection-1", "consumer-2", nil),
	}, options...)

	// Force-delete consumer-1 node row. This will cause lease renewal updates to fail due to foreign key constraint violation.
	_, err := controlDB.Exec(context.Background(), "DELETE FROM consumer_instances WHERE instance_id = $1", pgUUID(consumer1.daemon.ID()))
	if err != nil {
		t.Fatalf("failed to delete consumer-1: %v", err)
	}

	// Verify that consumer-2 takes over as leader after the HeartbeatTimeout has elapsed
	waitForErr(t, 2*time.Second, func() error {
		leaderID, _, err := consumerpostgres.GetLease(context.Background(), controlDB, consumerpostgres.DefaultLeaderLeasesTable)
		if err != nil {
			return err
		}
		if leaderID != consumer2.daemon.ID() {
			return fmt.Errorf("expected consumer-2 to take over leadership, got %s", leaderID)
		}
		return nil
	})

	consumer1.stop(t)
	consumer2.stop(t)
}

func TestDispatcher_NotifyDispatcher_Reconnection(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("projection-notify-reconnect", "consumer-1", nil)

	// Construct connection string for notifications
	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		host = "localhost"
	}
	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		port = "5432"
	}
	user := os.Getenv("POSTGRES_USER")
	if user == "" {
		user = "postgres"
	}
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		password = "postgres"
	}
	dbName := os.Getenv("POSTGRES_DB")
	if dbName == "" {
		dbName = "eventsalsa_consumer_test"
	}
	connStr := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, password, host, port, dbName)

	options := append(defaultConsumerOptions(),
		consumerpkg.WithDispatcherStrategy(consumerpkg.DispatcherStrategyNotify),
		consumerpkg.WithNotifyConnectionString(connStr),
		consumerpkg.WithNotifyChannel("test_events"),
		consumerpkg.WithPollInterval(5*time.Second),
		consumerpkg.WithMaxPollInterval(5*time.Second),
	)

	// Start consumer-1
	consumer1 := startTestConsumer(t, "consumer-1", []*testProjection{projection}, options...)

	// Wait for projection assignment
	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned || assignments[0].InstanceID != consumer1.daemon.ID() {
			return fmt.Errorf("projection not assigned yet")
		}
		return nil
	})

	// Find the database session PID of the NotifyDispatcher listener
	var pid int
	waitForErr(t, defaultWaitTimeout, func() error {
		err := controlDB.QueryRow(context.Background(), `
			SELECT pid FROM pg_stat_activity 
			WHERE query LIKE 'LISTEN%' AND pid <> pg_backend_pid() 
			LIMIT 1
		`).Scan(&pid)
		return err
	})

	// Terminate the listener backend session to simulate connection drop
	_, err := controlDB.Exec(context.Background(), "SELECT pg_terminate_backend($1)", pid)
	if err != nil {
		t.Fatalf("failed to terminate listener connection: %v", err)
	}

	// Wait for the NotifyDispatcher to detect and reconnect (1.5 seconds)
	time.Sleep(1500 * time.Millisecond)

	// Append event and verify wakeup occurs promptly (well before the 5s polling interval)
	start := time.Now()
	appended := appendTestEvents(t, controlDB, eventStore, 1, "Wakeup")
	latest := cursorOf(appended)

	waitForErr(t, 2*time.Second, func() error {
		rows := getHandledRows(t, controlDB, projection.Name())
		if len(rows) != 1 {
			return fmt.Errorf("projection handled %d rows, want 1", len(rows))
		}
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v", checkpoint, latest)
		}
		return nil
	})

	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("dispatcher reconnection wakeup took %s; expected prompt wakeup after reconnection", elapsed)
	}

	consumer1.stop(t)
}
