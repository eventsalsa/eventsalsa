//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func TestComprehensiveScaleUpAndDown(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	projectionNames := make([]string, 25)
	for i := range projectionNames {
		projectionNames[i] = fmt.Sprintf("projection-%02d", i+1)
	}

	makeProjections := func(instanceLabel string) []*testProjection {
		projections := make([]*testProjection, 0, len(projectionNames))
		for _, projectionName := range projectionNames {
			projections = append(projections, newTestProjection(projectionName, instanceLabel, nil))
		}
		return projections
	}

	activeConsumers := make([]*testConsumerHarness, 0, 7)
	allPositions := make([]int64, 0, 30)
	var latestCursor store.Cursor

	runRebalanceAssertions := func() {
		t.Helper()

		time.Sleep(2 * time.Second)

		instanceIDs := instanceIDsFromHarnesses(activeConsumers)
		waitForErr(t, defaultWaitTimeout, func() error {
			if err := checkBalancedAssignments(t, controlDB, len(activeConsumers), len(projectionNames), instanceIDs); err != nil {
				return err
			}
			if err := checkFreshHeartbeats(controlDB, instanceIDs, 2*time.Second); err != nil {
				return err
			}
			if len(allPositions) > 0 {
				if err := checkProjectionsCaughtUp(t, controlDB, projectionNames, len(allPositions), latestCursor); err != nil {
					return err
				}
			}
			return nil
		})

		assertBalancedAssignments(t, controlDB, len(activeConsumers), len(projectionNames), instanceIDs)
	}

	runProcessingStep := func(streamType string, expectedLabels []string) {
		t.Helper()

		cutoff := int64(0)
		if len(allPositions) > 0 {
			cutoff = allPositions[len(allPositions)-1]
		}

		appended := appendTestEvents(t, controlDB, eventStore, 5, streamType)
		for _, event := range appended {
			allPositions = append(allPositions, event.GlobalPosition)
		}
		latestCursor = cursorOf(appended)
		expectedCount := len(allPositions)

		waitForErr(t, defaultWaitTimeout, func() error {
			return checkProjectionsProcessedStep(t, controlDB, projectionNames, expectedCount, latestCursor, cutoff, expectedLabels)
		})
	}

	consumer1 := startTestConsumer(t, "consumer-1", makeProjections("consumer-1"), defaultConsumerOptions()...)
	activeConsumers = append(activeConsumers, consumer1)
	runRebalanceAssertions()
	runProcessingStep("ScaleUp01", []string{"consumer-1"})

	consumer2 := startTestConsumer(t, "consumer-2", makeProjections("consumer-2"), defaultConsumerOptions()...)
	activeConsumers = append(activeConsumers, consumer2)
	runRebalanceAssertions()
	runProcessingStep("ScaleUp02", consumerLabelsFromHarnesses(activeConsumers))

	consumer3 := startTestConsumer(t, "consumer-3", makeProjections("consumer-3"), defaultConsumerOptions()...)
	activeConsumers = append(activeConsumers, consumer3)
	runRebalanceAssertions()
	runProcessingStep("ScaleUp03", consumerLabelsFromHarnesses(activeConsumers))

	consumer4 := startTestConsumer(t, "consumer-4", makeProjections("consumer-4"), defaultConsumerOptions()...)
	consumer5 := startTestConsumer(t, "consumer-5", makeProjections("consumer-5"), defaultConsumerOptions()...)
	activeConsumers = append(activeConsumers, consumer4, consumer5)
	runRebalanceAssertions()
	runProcessingStep("ScaleUp04", consumerLabelsFromHarnesses(activeConsumers))

	consumer6 := startTestConsumer(t, "consumer-6", makeProjections("consumer-6"), defaultConsumerOptions()...)
	consumer7 := startTestConsumer(t, "consumer-7", makeProjections("consumer-7"), defaultConsumerOptions()...)
	activeConsumers = append(activeConsumers, consumer6, consumer7)
	runRebalanceAssertions()
	runProcessingStep("ScaleUp05", consumerLabelsFromHarnesses(activeConsumers))

	waitForErr(t, defaultWaitTimeout, func() error {
		return checkFreshHeartbeats(controlDB, instanceIDsFromHarnesses(activeConsumers), 2*time.Second)
	})

	consumer6.stop(t)
	consumer7.stop(t)
	activeConsumers = []*testConsumerHarness{consumer1, consumer2, consumer3, consumer4, consumer5}
	runRebalanceAssertions()

	consumer4.stop(t)
	consumer5.stop(t)
	activeConsumers = []*testConsumerHarness{consumer1, consumer2, consumer3}
	runRebalanceAssertions()

	consumer2.stop(t)
	consumer3.stop(t)
	activeConsumers = []*testConsumerHarness{consumer1}
	runRebalanceAssertions()
	runProcessingStep("ScaleDownFinal", []string{"consumer-1"})

	if head := latestHead(t, controlDB, eventStore); head != latestCursor {
		t.Fatalf("latest head=%+v want %+v", head, latestCursor)
	}

	assertAllEventsProcessedOnce(t, controlDB, projectionNames, allPositions, latestCursor)
}

func assertBalancedAssignments(t *testing.T, db *pgxpool.Pool, expectedInstances int, totalProjections int, instanceIDs []uuid.UUID) {
	t.Helper()

	if err := checkBalancedAssignments(t, db, expectedInstances, totalProjections, instanceIDs); err != nil {
		t.Fatal(err)
	}
}

func checkBalancedAssignments(t *testing.T, db *pgxpool.Pool, expectedInstances int, totalProjections int, instanceIDs []uuid.UUID) error {
	t.Helper()

	assignments := getAssignments(t, db)
	if len(assignments) != totalProjections {
		return fmt.Errorf("assignment rows=%d want %d", len(assignments), totalProjections)
	}

	expectedSet := make(map[uuid.UUID]struct{}, len(instanceIDs))
	for _, instanceID := range instanceIDs {
		expectedSet[instanceID] = struct{}{}
	}

	assignedCount := 0
	for _, assignment := range assignments {
		if !assignment.Assigned {
			return fmt.Errorf("projection %s is unassigned", assignment.HandlerName)
		}
		if _, ok := expectedSet[assignment.InstanceID]; !ok {
			return fmt.Errorf("projection %s assigned to unexpected instance %s", assignment.HandlerName, assignment.InstanceID)
		}
		assignedCount++
	}
	if assignedCount != totalProjections {
		return fmt.Errorf("assigned projections=%d want %d", assignedCount, totalProjections)
	}

	counts := assignedProjectionCounts(assignments)
	if len(counts) != expectedInstances {
		return fmt.Errorf("assigned instances=%d want %d (counts=%v)", len(counts), expectedInstances, counts)
	}

	minPerInstance := totalProjections / expectedInstances
	maxPerInstance := minPerInstance
	if totalProjections%expectedInstances != 0 {
		maxPerInstance++
	}

	totalAssigned := 0
	for _, instanceID := range instanceIDs {
		count := counts[instanceID]
		if count < minPerInstance || count > maxPerInstance {
			return fmt.Errorf(
				"instance %s has %d projections, want %d or %d (counts=%v)",
				instanceID,
				count,
				minPerInstance,
				maxPerInstance,
				counts,
			)
		}
		totalAssigned += count
	}
	if totalAssigned != totalProjections {
		return fmt.Errorf("total assigned=%d want %d", totalAssigned, totalProjections)
	}

	return nil
}

func assertAllEventsProcessedOnce(t *testing.T, db *pgxpool.Pool, projectionNames []string, expectedPositions []int64, latest store.Cursor) {
	t.Helper()

	for _, projectionName := range projectionNames {
		rows := getHandledRows(t, db, projectionName)
		if len(rows) != len(expectedPositions) {
			t.Fatalf("%s handled %d rows, want %d", projectionName, len(rows), len(expectedPositions))
		}

		for index, position := range expectedPositions {
			if rows[index].GlobalPosition != position {
				t.Fatalf(
					"%s row %d has global_position=%d want %d",
					projectionName,
					index,
					rows[index].GlobalPosition,
					position,
				)
			}
		}

		if checkpoint := getCheckpoint(t, db, projectionName); checkpoint != latest {
			t.Fatalf("%s checkpoint=%+v want %+v", projectionName, checkpoint, latest)
		}
	}
}

func checkProjectionsProcessedStep(t *testing.T, db *pgxpool.Pool, projectionNames []string, expectedCount int, latest store.Cursor, cutoff int64, expectedLabels []string) error {
	t.Helper()

	if err := checkProjectionsCaughtUp(t, db, projectionNames, expectedCount, latest); err != nil {
		return err
	}

	labels := handledByAfter(t, db, cutoff)
	sort.Strings(labels)

	expected := append([]string(nil), expectedLabels...)
	sort.Strings(expected)

	if len(labels) != len(expected) {
		return fmt.Errorf("handled_by labels=%v want %v", labels, expected)
	}
	for index := range expected {
		if labels[index] != expected[index] {
			return fmt.Errorf("handled_by labels=%v want %v", labels, expected)
		}
	}

	return nil
}

func checkProjectionsCaughtUp(t *testing.T, db *pgxpool.Pool, projectionNames []string, expectedCount int, latest store.Cursor) error {
	t.Helper()

	for _, projectionName := range projectionNames {
		rows := getHandledRows(t, db, projectionName)
		if len(rows) != expectedCount {
			return fmt.Errorf("%s handled %d rows, want %d", projectionName, len(rows), expectedCount)
		}
		if checkpoint := getCheckpoint(t, db, projectionName); checkpoint != latest {
			return fmt.Errorf("%s checkpoint=%+v want %+v", projectionName, checkpoint, latest)
		}
	}

	return nil
}

func checkFreshHeartbeats(db *pgxpool.Pool, instanceIDs []uuid.UUID, maxAge time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	query := fmt.Sprintf(`
SELECT instance_id, heartbeat_at
FROM %s
ORDER BY instance_id ASC
`, consumerpostgres.DefaultInstancesTable)

	rows, err := db.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("query instance heartbeats: %w", err)
	}
	defer rows.Close()

	expectedSet := make(map[uuid.UUID]struct{}, len(instanceIDs))
	for _, instanceID := range instanceIDs {
		expectedSet[instanceID] = struct{}{}
	}

	heartbeats := make(map[uuid.UUID]time.Time, len(instanceIDs))
	for rows.Next() {
		var instanceIDStr string
		var heartbeatAt time.Time
		if err := rows.Scan(&instanceIDStr, &heartbeatAt); err != nil {
			return fmt.Errorf("scan instance heartbeat: %w", err)
		}

		instanceID, err := uuid.Parse(instanceIDStr)
		if err != nil {
			return fmt.Errorf("parse instance id %q: %w", instanceIDStr, err)
		}

		heartbeats[instanceID] = heartbeatAt
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate instance heartbeats: %w", err)
	}

	if len(heartbeats) != len(instanceIDs) {
		return fmt.Errorf("consumer_instances rows=%d want %d", len(heartbeats), len(instanceIDs))
	}

	now := time.Now()
	for _, instanceID := range instanceIDs {
		heartbeatAt, ok := heartbeats[instanceID]
		if !ok {
			return fmt.Errorf("instance %s missing from consumer_instances", instanceID)
		}
		if age := now.Sub(heartbeatAt); age > maxAge {
			return fmt.Errorf("instance %s heartbeat age=%s exceeds %s", instanceID, age, maxAge)
		}
	}

	for instanceID := range heartbeats {
		if _, ok := expectedSet[instanceID]; !ok {
			return fmt.Errorf("unexpected instance %s present in consumer_instances", instanceID)
		}
	}

	return nil
}

func instanceIDsFromHarnesses(consumers []*testConsumerHarness) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(consumers))
	for _, consumer := range consumers {
		ids = append(ids, consumer.daemon.ID())
	}
	return ids
}

func consumerLabelsFromHarnesses(consumers []*testConsumerHarness) []string {
	labels := make([]string, 0, len(consumers))
	for _, consumer := range consumers {
		labels = append(labels, consumer.label)
	}
	return labels
}
