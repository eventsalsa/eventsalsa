// Package integration_test contains integration tests for the Postgres adapter.
// These tests require a running PostgreSQL instance.
//
// Run with: go test -tags=integration ./postgres/integration_test/...
//
//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
	"eventsalsa.dev/store/migrations"
	"eventsalsa.dev/store/postgres"
)

func TestAppendEvents(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create test events
	streamID := uuid.New().String()
	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "TestEventCreated",
			EventVersion: 1,
			Payload:      []byte(`{"test":"data"}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "TestEventUpdated",
			EventVersion: 1,
			Payload:      []byte(`{"test":"updated"}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	// Use NoStream() for creating a new stream
	result, err := pgStore.Append(ctx, tx, store.NoStream(), events)
	if err != nil {
		t.Fatalf("Failed to append events: %v", err)
	}

	if len(result.GlobalPositions) != len(events) {
		t.Errorf("Expected %d positions, got %d", len(events), len(result.GlobalPositions))
	}

	// Verify positions are sequential
	for i := 1; i < len(result.GlobalPositions); i++ {
		if result.GlobalPositions[i] != result.GlobalPositions[i-1]+1 {
			t.Errorf("Positions not sequential: %v", result.GlobalPositions)
		}
	}

	// Verify persisted events have stream versions set
	if len(result.Events) != len(events) {
		t.Errorf("Expected %d persisted events, got %d", len(events), len(result.Events))
	}
	if result.Events[0].StreamVersion != 1 {
		t.Errorf("Expected first event to have version 1, got %d", result.Events[0].StreamVersion)
	}
	if result.Events[1].StreamVersion != 2 {
		t.Errorf("Expected second event to have version 2, got %d", result.Events[1].StreamVersion)
	}

	// Verify FromVersion and ToVersion
	if result.FromVersion() != 0 {
		t.Errorf("Expected FromVersion=0 for new stream, got %d", result.FromVersion())
	}
	if result.ToVersion() != 2 {
		t.Errorf("Expected ToVersion=2, got %d", result.ToVersion())
	}

	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit: %v", err)
	}
}

func TestAppendEvents_OptimisticConcurrency(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	str := postgres.NewStore(postgres.DefaultStoreConfig())

	streamID := uuid.New().String()

	event1 := store.Event{
		StreamType:   "TestStream",
		StreamID:     streamID,
		EventID:      uuid.New(),
		EventType:    "TestEventCreated",
		EventVersion: 1,
		Payload:      []byte(`{}`),
		Metadata:     []byte(`{}`),
		CreatedAt:    time.Now(),
	}

	// First, append an event successfully to establish version 1
	tx1, _ := db.BeginTx(ctx, nil)
	_, err := str.Append(ctx, tx1, store.NoStream(), []store.Event{event1})
	if err != nil {
		t.Fatalf("First append failed: %v", err)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatalf("First transaction commit failed: %v", err)
	}

	// Now try to manually insert a duplicate version to simulate optimistic concurrency conflict
	// This simulates what happens when two processes both read MAX(version)=1, both try to insert version=2
	event2 := store.Event{
		StreamType:   "TestStream",
		StreamID:     streamID,
		EventID:      uuid.New(),
		EventType:    "TestEventUpdated",
		EventVersion: 1,
		Payload:      []byte(`{}`),
		Metadata:     []byte(`{}`),
		CreatedAt:    time.Now(),
	}

	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx) //nolint:errcheck // cleanup

	// Manually insert with version=1 (which already exists) to trigger unique constraint violation
	_, err = tx2.Exec(ctx, `
		INSERT INTO events (
			stream_type, stream_id, stream_version,
			event_id, event_type, event_version,
			payload, metadata, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, event2.StreamType, event2.StreamID, int64(1), // Use version 1 which already exists
		event2.EventID, event2.EventType, event2.EventVersion,
		event2.Payload, string(event2.Metadata), event2.CreatedAt)

	// The insert should fail immediately with unique constraint violation
	if err == nil {
		t.Fatal("Expected unique constraint violation, got nil")
	}

	// Verify it's the right kind of error
	if !postgres.IsUniqueViolation(err) {
		t.Errorf("Expected unique violation error, got: %v", err)
	}
}

func TestReadEvents(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Append some events
	streamID1 := uuid.New().String()
	streamID2 := uuid.New().String()

	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID1,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID2,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx, store.Any(), events[:1])
	if err != nil {
		t.Fatalf("Failed to append first event: %v", err)
	}
	_, err = pgStore.Append(ctx, tx, store.Any(), events[1:])
	if err != nil {
		t.Fatalf("Failed to append second event: %v", err)
	}
	tx.Commit(ctx)

	// Read events
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	readEvents, err := pgStore.ReadEvents(ctx, tx2, store.Cursor{}, 10)
	if err != nil {
		t.Fatalf("Failed to read events: %v", err)
	}

	if len(readEvents) != 2 {
		t.Errorf("Expected 2 events, got %d", len(readEvents))
	}

	// Verify ordering
	if readEvents[0].GlobalPosition >= readEvents[1].GlobalPosition {
		t.Error("Events not ordered by global position")
	}
}

func TestReadEvents_MVCCVisibilityHorizonPreventsOutOfOrderSkip(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	newEvent := func(streamType, eventType string) store.Event {
		return store.Event{
			StreamType:   streamType,
			StreamID:     uuid.New().String(),
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		}
	}

	txA, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin first transaction: %v", err)
	}
	defer func() {
		_ = txA.Rollback(ctx)
	}()

	resultA, err := pgStore.Append(ctx, txA, store.NoStream(), []store.Event{newEvent("User", "UserCreated")})
	if err != nil {
		t.Fatalf("Failed to append first event: %v", err)
	}

	txB, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin second transaction: %v", err)
	}
	defer func() {
		_ = txB.Rollback(ctx)
	}()

	resultB, err := pgStore.Append(ctx, txB, store.NoStream(), []store.Event{newEvent("Order", "OrderPlaced")})
	if err != nil {
		t.Fatalf("Failed to append second event: %v", err)
	}

	posA := resultA.GlobalPositions[0]
	posB := resultB.GlobalPositions[0]
	if posA >= posB {
		t.Fatalf("Expected first transaction to allocate lower position than second: %d >= %d", posA, posB)
	}

	if err := txB.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit second transaction: %v", err)
	}

	readTx1, err := db.BeginTx(ctx, &txOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("Failed to begin read transaction before first commit: %v", err)
	}
	defer func() {
		_ = readTx1.Rollback(ctx)
	}()

	visibleBeforeFirstCommit, err := pgStore.ReadEvents(ctx, readTx1, store.Cursor{}, 10)
	if err != nil {
		t.Fatalf("Failed to read events before first commit: %v", err)
	}
	if len(visibleBeforeFirstCommit) != 0 {
		t.Fatalf("Expected 0 visible events while older txA holds xmin, got %d", len(visibleBeforeFirstCommit))
	}

	headBeforeCommit, err := pgStore.GetHead(ctx, readTx1)
	if err != nil {
		t.Fatalf("GetHead before first commit failed: %v", err)
	}
	if !headBeforeCommit.IsZero() {
		t.Fatalf("Expected zero head cursor while older txA holds xmin, got %+v", headBeforeCommit)
	}

	if err := txA.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit first transaction: %v", err)
	}

	readTx2, err := db.BeginTx(ctx, &txOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("Failed to begin read transaction after both commits: %v", err)
	}
	defer func() {
		_ = readTx2.Rollback(ctx)
	}()

	allEvents, err := pgStore.ReadEvents(ctx, readTx2, store.Cursor{}, 10)
	if err != nil {
		t.Fatalf("Failed to read all events after both commits: %v", err)
	}

	if len(allEvents) != 2 {
		t.Fatalf("Expected both events to be visible after both commits, got %d", len(allEvents))
	}
	if allEvents[0].GlobalPosition != posA || allEvents[1].GlobalPosition != posB {
		t.Fatalf("Expected final visible ordering [%d, %d], got [%d, %d]",
			posA, posB, allEvents[0].GlobalPosition, allEvents[1].GlobalPosition)
	}
}

func TestReadEvents_RollbackUnblocksLaterCommittedEventsImmediately(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	newEvent := func(streamType, eventType string) store.Event {
		return store.Event{
			StreamType:   streamType,
			StreamID:     uuid.New().String(),
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		}
	}

	txRolledBack, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin rollback transaction: %v", err)
	}
	defer func() {
		_ = txRolledBack.Rollback(ctx)
	}()

	rolledBackResult, err := pgStore.Append(ctx, txRolledBack, store.NoStream(), []store.Event{newEvent("User", "UserCreated")})
	if err != nil {
		t.Fatalf("Failed to append rolled back event: %v", err)
	}

	txCommitted, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to begin committed transaction: %v", err)
	}
	defer func() {
		_ = txCommitted.Rollback(ctx)
	}()

	committedResult, err := pgStore.Append(ctx, txCommitted, store.NoStream(), []store.Event{newEvent("Order", "OrderPlaced")})
	if err != nil {
		t.Fatalf("Failed to append committed event: %v", err)
	}

	rolledBackPos := rolledBackResult.GlobalPositions[0]
	committedPos := committedResult.GlobalPositions[0]
	if rolledBackPos >= committedPos {
		t.Fatalf("Expected rolled back transaction to allocate lower position than committed one: %d >= %d",
			rolledBackPos, committedPos)
	}

	if err := txRolledBack.Rollback(ctx); err != nil {
		t.Fatalf("Failed to roll back first transaction: %v", err)
	}
	if err := txCommitted.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit second transaction: %v", err)
	}

	readTx, err := db.BeginTx(ctx, &txOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("Failed to begin read transaction: %v", err)
	}
	defer func() {
		_ = readTx.Rollback(ctx)
	}()

	visibleEvents, err := pgStore.ReadEvents(ctx, readTx, store.Cursor{}, 10)
	if err != nil {
		t.Fatalf("Failed to read visible events: %v", err)
	}

	if len(visibleEvents) != 1 {
		t.Fatalf("Expected one committed event after rollback, got %d", len(visibleEvents))
	}
	if visibleEvents[0].GlobalPosition != committedPos {
		t.Fatalf("Expected committed event to have position %d, got %d", committedPos, visibleEvents[0].GlobalPosition)
	}

	var count int
	if err := readTx.QueryRow(ctx, `SELECT COUNT(*) FROM events WHERE global_position = $1`, rolledBackPos).Scan(&count); err != nil {
		t.Fatalf("Failed to check rolled back position visibility: %v", err)
	}
	if count != 0 {
		t.Fatalf("Expected rolled back position %d to be absent, count=%d", rolledBackPos, count)
	}

	headCursor, err := pgStore.GetHead(ctx, readTx)
	if err != nil {
		t.Fatalf("Failed to read settled head cursor: %v", err)
	}
	if headCursor.GlobalPosition != committedPos || headCursor.TransactionID == 0 {
		t.Fatalf("Expected head cursor GlobalPosition=%d with non-zero TransactionID, got %+v", committedPos, headCursor)
	}
}

func TestReadEvents_Pagination(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Append multiple events
	for i := 0; i < 5; i++ {
		event := store.Event{
			StreamType:   "TestStream",
			StreamID:     uuid.New().String(),
			EventID:      uuid.New(),
			EventType:    fmt.Sprintf("Event%d", i),
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		}

		tx, _ := db.BeginTx(ctx, nil)
		_, err := pgStore.Append(ctx, tx, store.Any(), []store.Event{event})
		if err != nil {
			t.Fatalf("Failed to append event: %v", err)
		}
		tx.Commit(ctx)
	}

	// Read first batch
	tx1, _ := db.BeginTx(ctx, nil)
	defer tx1.Rollback(ctx)

	batch1, err := pgStore.ReadEvents(ctx, tx1, store.Cursor{}, 2)
	if err != nil {
		t.Fatalf("Failed to read first batch: %v", err)
	}

	if len(batch1) != 2 {
		t.Errorf("Expected 2 events in first batch, got %d", len(batch1))
	}

	// Read second batch
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	last := batch1[len(batch1)-1]
	batch2, err := pgStore.ReadEvents(ctx, tx2, store.Cursor{
		TransactionID:  last.TransactionID,
		GlobalPosition: last.GlobalPosition,
	}, 2)
	if err != nil {
		t.Fatalf("Failed to read second batch: %v", err)
	}

	if len(batch2) != 2 {
		t.Errorf("Expected 2 events in second batch, got %d", len(batch2))
	}

	// Verify no overlap
	for _, e1 := range batch1 {
		for _, e2 := range batch2 {
			if e1.GlobalPosition == e2.GlobalPosition {
				t.Error("Batches have overlapping events")
			}
		}
	}
}

func TestStreamVersionTracking(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	streamID := uuid.New().String()

	// Append first batch of events
	events1 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx1, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx1, store.Any(), events1)
	if err != nil {
		t.Fatalf("First append failed: %v", err)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatalf("First commit failed: %v", err)
	}

	// Verify stream_heads has correct version
	var stmVersion int64
	err = db.QueryRowContext(ctx, `
		SELECT stream_version 
		FROM stream_heads 
		WHERE stream_type = $1 AND stream_id = $2
	`, "TestStream", streamID).Scan(&stmVersion)
	if err != nil {
		t.Fatalf("Failed to query stream_heads: %v", err)
	}
	if stmVersion != 2 {
		t.Errorf("Expected stream version 2, got %d", stmVersion)
	}

	// Append second batch of events
	events2 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event3",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx2, _ := db.BeginTx(ctx, nil)
	_, err = pgStore.Append(ctx, tx2, store.Any(), events2)
	if err != nil {
		t.Fatalf("Second append failed: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatalf("Second commit failed: %v", err)
	}

	// Verify stream_heads was updated
	err = db.QueryRowContext(ctx, `
		SELECT stream_version 
		FROM stream_heads 
		WHERE stream_type = $1 AND stream_id = $2
	`, "TestStream", streamID).Scan(&stmVersion)
	if err != nil {
		t.Fatalf("Failed to query stream_heads: %v", err)
	}
	if stmVersion != 3 {
		t.Errorf("Expected stream version 3, got %d", stmVersion)
	}

	// Verify events have correct versions
	rows, err := db.QueryContext(ctx, `
		SELECT stream_version 
		FROM events 
		WHERE stream_type = $1 AND stream_id = $2 
		ORDER BY stream_version
	`, "TestStream", streamID)
	if err != nil {
		t.Fatalf("Failed to query events: %v", err)
	}
	defer rows.Close()

	expectedVersions := []int64{1, 2, 3}
	var versions []int64
	for rows.Next() {
		var version int64
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("Failed to scan version: %v", err)
		}
		versions = append(versions, version)
	}

	if len(versions) != len(expectedVersions) {
		t.Errorf("Expected %d events, got %d", len(expectedVersions), len(versions))
	}

	for i, expected := range expectedVersions {
		if i >= len(versions) {
			break
		}
		if versions[i] != expected {
			t.Errorf("Event %d: expected version %d, got %d", i, expected, versions[i])
		}
	}
}

func TestStreamVersionTracking_MultipleStreams(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create events for two different streams
	stream1 := uuid.New().String()
	stream2 := uuid.New().String()

	events1 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     stream1,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	events2 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     stream2,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	// Append events for both streams
	tx1, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx1, store.Any(), events1)
	if err != nil {
		t.Fatalf("Failed to append events for stream1: %v", err)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit stream1: %v", err)
	}

	tx2, _ := db.BeginTx(ctx, nil)
	_, err = pgStore.Append(ctx, tx2, store.Any(), events2)
	if err != nil {
		t.Fatalf("Failed to append events for stream2: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatalf("Failed to commit stream2: %v", err)
	}

	// Verify both streams have version 1
	var version1, version2 int64
	err = db.QueryRowContext(ctx, `
		SELECT stream_version 
		FROM stream_heads 
		WHERE stream_type = $1 AND stream_id = $2
	`, "TestStream", stream1).Scan(&version1)
	if err != nil {
		t.Fatalf("Failed to query version for stream1: %v", err)
	}

	err = db.QueryRowContext(ctx, `
		SELECT stream_version 
		FROM stream_heads 
		WHERE stream_type = $1 AND stream_id = $2
	`, "TestStream", stream2).Scan(&version2)
	if err != nil {
		t.Fatalf("Failed to query version for stream2: %v", err)
	}

	if version1 != 1 {
		t.Errorf("Expected stream1 version 1, got %d", version1)
	}
	if version2 != 1 {
		t.Errorf("Expected stream2 version 1, got %d", version2)
	}

	// Verify stream_heads has exactly 2 rows
	var count int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM stream_heads`).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to count stream_heads: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected 2 rows in stream_heads, got %d", count)
	}
}

func TestReadStream_FullStream(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create test events for one stream
	streamID := uuid.New().String()
	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{"data":"1"}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{"data":"2"}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event3",
			EventVersion: 1,
			Payload:      []byte(`{"data":"3"}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx, store.Any(), events)
	if err != nil {
		t.Fatalf("Failed to append events: %v", err)
	}
	tx.Commit(ctx)

	// Read full stream
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	stream, err := pgStore.ReadStream(ctx, tx2, "TestStream", streamID, nil, nil)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if stream.Len() != 3 {
		t.Errorf("Expected 3 events, got %d", stream.Len())
	}

	// Verify stream version
	if stream.Version() != 3 {
		t.Errorf("Expected stream version 3, got %d", stream.Version())
	}

	// Verify events are ordered by stream_version
	for i, event := range stream.Events {
		expectedVersion := int64(i + 1)
		if event.StreamVersion != expectedVersion {
			t.Errorf("Event %d: expected version %d, got %d", i, expectedVersion, event.StreamVersion)
		}
		if event.StreamID != streamID {
			t.Errorf("Event %d: wrong stream ID", i)
		}
		if event.StreamType != "TestStream" {
			t.Errorf("Event %d: wrong stream type", i)
		}
	}
}

func TestReadStream_WithFromVersion(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create test events
	streamID := uuid.New().String()
	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event3",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx, store.Any(), events)
	if err != nil {
		t.Fatalf("Failed to append events: %v", err)
	}
	tx.Commit(ctx)

	// Read from version 2 onwards
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	fromVersion := int64(2)
	stream, err := pgStore.ReadStream(ctx, tx2, "TestStream", streamID, &fromVersion, nil)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if stream.Len() != 2 {
		t.Errorf("Expected 2 events, got %d", stream.Len())
	}

	// Verify stream version (should be the last event's version)
	if stream.Version() != 3 {
		t.Errorf("Expected stream version 3, got %d", stream.Version())
	}

	// Verify we got versions 2 and 3
	if len(stream.Events) > 0 && stream.Events[0].StreamVersion != 2 {
		t.Errorf("First event: expected version 2, got %d", stream.Events[0].StreamVersion)
	}
	if len(stream.Events) > 1 && stream.Events[1].StreamVersion != 3 {
		t.Errorf("Second event: expected version 3, got %d", stream.Events[1].StreamVersion)
	}
}

func TestReadStream_WithToVersion(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create test events
	streamID := uuid.New().String()
	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event3",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx, store.Any(), events)
	if err != nil {
		t.Fatalf("Failed to append events: %v", err)
	}
	tx.Commit(ctx)

	// Read up to version 2
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	toVersion := int64(2)
	stream, err := pgStore.ReadStream(ctx, tx2, "TestStream", streamID, nil, &toVersion)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if stream.Len() != 2 {
		t.Errorf("Expected 2 events, got %d", stream.Len())
	}

	// Verify stream version (should be 2 since we read up to version 2)
	if stream.Version() != 2 {
		t.Errorf("Expected stream version 2, got %d", stream.Version())
	}

	// Verify we got versions 1 and 2
	if len(stream.Events) > 0 && stream.Events[0].StreamVersion != 1 {
		t.Errorf("First event: expected version 1, got %d", stream.Events[0].StreamVersion)
	}
	if len(stream.Events) > 1 && stream.Events[1].StreamVersion != 2 {
		t.Errorf("Second event: expected version 2, got %d", stream.Events[1].StreamVersion)
	}
}

func TestReadStream_WithVersionRange(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create test events
	streamID := uuid.New().String()
	events := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event3",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event4",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx, store.Any(), events)
	if err != nil {
		t.Fatalf("Failed to append events: %v", err)
	}
	tx.Commit(ctx)

	// Read versions 2-3
	tx2, _ := db.BeginTx(ctx, nil)
	defer tx2.Rollback(ctx)

	fromVersion := int64(2)
	toVersion := int64(3)
	stream, err := pgStore.ReadStream(ctx, tx2, "TestStream", streamID, &fromVersion, &toVersion)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if stream.Len() != 2 {
		t.Errorf("Expected 2 events, got %d", stream.Len())
	}

	// Verify stream version (should be 3 since we read up to version 3)
	if stream.Version() != 3 {
		t.Errorf("Expected stream version 3, got %d", stream.Version())
	}

	// Verify we got versions 2 and 3
	if len(stream.Events) > 0 && stream.Events[0].StreamVersion != 2 {
		t.Errorf("First event: expected version 2, got %d", stream.Events[0].StreamVersion)
	}
	if len(stream.Events) > 1 && stream.Events[1].StreamVersion != 3 {
		t.Errorf("Second event: expected version 3, got %d", stream.Events[1].StreamVersion)
	}
}

func TestReadStream_EmptyResult(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Don't append any events

	// Try to read non-existent stream
	tx, _ := db.BeginTx(ctx, nil)
	defer tx.Rollback(ctx)

	nonExistentID := uuid.New().String()
	stream, err := pgStore.ReadStream(ctx, tx, "TestStream", nonExistentID, nil, nil)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if !stream.IsEmpty() {
		t.Errorf("Expected empty stream, got %d events", stream.Len())
	}

	if stream.Version() != 0 {
		t.Errorf("Expected version 0 for empty stream, got %d", stream.Version())
	}
}

func TestReadStream_MultipleStreams(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create events for two streams
	stream1 := uuid.New().String()
	stream2 := uuid.New().String()

	events1 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     stream1,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
		{
			StreamType:   "TestStream",
			StreamID:     stream1,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	events2 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     stream2,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx1, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx1, store.Any(), events1)
	if err != nil {
		t.Fatalf("Failed to append events for stream1: %v", err)
	}
	tx1.Commit(ctx)

	tx2, _ := db.BeginTx(ctx, nil)
	_, err = pgStore.Append(ctx, tx2, store.Any(), events2)
	if err != nil {
		t.Fatalf("Failed to append events for stream2: %v", err)
	}
	tx2.Commit(ctx)

	// Read stream1 stream
	tx3, _ := db.BeginTx(ctx, nil)
	defer tx3.Rollback(ctx)

	stream1Result, err := pgStore.ReadStream(ctx, tx3, "TestStream", stream1, nil, nil)
	if err != nil {
		t.Fatalf("Failed to read stream1: %v", err)
	}

	if stream1Result.Len() != 2 {
		t.Errorf("Expected 2 events for stream1, got %d", stream1Result.Len())
	}

	// Read stream2 stream
	stream2Result, err := pgStore.ReadStream(ctx, tx3, "TestStream", stream2, nil, nil)
	if err != nil {
		t.Fatalf("Failed to read stream2: %v", err)
	}

	if stream2Result.Len() != 1 {
		t.Errorf("Expected 1 event for stream2, got %d", stream2Result.Len())
	}

	// Verify no cross-contamination
	for _, e := range stream1Result.Events {
		if e.StreamID != stream1 {
			t.Error("stream1 contains event from different stream")
		}
	}
	for _, e := range stream2Result.Events {
		if e.StreamID != stream2 {
			t.Error("stream2 contains event from different stream")
		}
	}
}

func TestReadStream_Ordering(t *testing.T) {
	db := getTestDB(t)
	defer db.Close()

	setupTestTables(t, db)

	ctx := context.Background()
	pgStore := postgres.NewStore(postgres.DefaultStoreConfig())

	// Create events in batches to ensure ordering is by stream_version not global_position
	streamID := uuid.New().String()

	// First batch
	events1 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event1",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx1, _ := db.BeginTx(ctx, nil)
	_, err := pgStore.Append(ctx, tx1, store.Any(), events1)
	if err != nil {
		t.Fatalf("Failed to append first batch: %v", err)
	}
	tx1.Commit(ctx)

	// Append event for different stream in between
	otherStream := uuid.New().String()
	eventsOther := []store.Event{
		{
			StreamType:   "OtherStream",
			StreamID:     otherStream,
			EventID:      uuid.New(),
			EventType:    "OtherEvent",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx2, _ := db.BeginTx(ctx, nil)
	_, err = pgStore.Append(ctx, tx2, store.Any(), eventsOther)
	if err != nil {
		t.Fatalf("Failed to append other event: %v", err)
	}
	tx2.Commit(ctx)

	// Second batch for our stream
	events2 := []store.Event{
		{
			StreamType:   "TestStream",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Event2",
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	tx3, _ := db.BeginTx(ctx, nil)
	_, err = pgStore.Append(ctx, tx3, store.Any(), events2)
	if err != nil {
		t.Fatalf("Failed to append second batch: %v", err)
	}
	tx3.Commit(ctx)

	// Read the stream
	tx4, _ := db.BeginTx(ctx, nil)
	defer tx4.Rollback(ctx)

	stream, err := pgStore.ReadStream(ctx, tx4, "TestStream", streamID, nil, nil)
	if err != nil {
		t.Fatalf("Failed to read stream: %v", err)
	}

	if stream.Len() != 2 {
		t.Errorf("Expected 2 events, got %d", stream.Len())
	}

	// Verify stream version
	if stream.Version() != 2 {
		t.Errorf("Expected stream version 2, got %d", stream.Version())
	}

	// Verify ordering by stream_version (should be 1, 2)
	for i, event := range stream.Events {
		expectedVersion := int64(i + 1)
		if event.StreamVersion != expectedVersion {
			t.Errorf("Event %d: expected version %d, got %d", i, expectedVersion, event.StreamVersion)
		}
	}

	// Verify global positions are NOT necessarily sequential (due to interleaved stream)
	if len(stream.Events) == 2 {
		if stream.Events[1].GlobalPosition == stream.Events[0].GlobalPosition+1 {
			// This might happen, but we're just documenting that ordering is by stream_version
			t.Log("Note: global positions happen to be sequential, but ordering is guaranteed by stream_version")
		}
	}
}

// ──────────────────────────────────────────────────────────────────────────────

func openSimpleProtocolTestDB(t *testing.T) testDB {
	t.Helper()
	t.Setenv("PGX_TEST_QUERY_EXEC_MODE", "simple_protocol")
	db := getTestDB(t)
	t.Cleanup(db.Close)
	setupTestTables(t, db)
	return db
}

func makeSimpleEvent(streamID, evType string, id uuid.UUID) store.Event {
	return store.Event{
		StreamType:   "TestOrder",
		StreamID:     streamID,
		EventID:      id,
		EventType:    evType,
		EventVersion: 1,
		Payload:      []byte(`{"ok":true}`),
		TraceID:      store.NullString{String: "trace-" + streamID, Valid: true},
		CausationID:  store.NullString{String: "cause-" + streamID, Valid: true},
		Metadata:     []byte(`{"src":"integration"}`),
		CreatedAt:    time.Now().UTC(),
	}
}

func TestAppend_DuplicateEventIDReturnsErrDuplicateEventID(t *testing.T) {
	db := openSimpleProtocolTestDB(t)
	ctx := context.Background()
	es := postgres.NewStore(postgres.DefaultStoreConfig())
	dupID := uuid.New()

	tx1, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	if _, appendErr := es.Append(ctx, tx1, store.NoStream(), []store.Event{
		makeSimpleEvent("dup-a", "Created", dupID),
	}); appendErr != nil {
		t.Fatalf("seed event: %v", appendErr)
	}
	if commitErr := tx1.Commit(ctx); commitErr != nil {
		t.Fatalf("commit tx1: %v", commitErr)
	}

	tx2, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	defer func() {
		if rbErr := tx2.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			t.Errorf("rollback tx2: %v", rbErr)
		}
	}()

	_, err = es.Append(ctx, tx2, store.NoStream(), []store.Event{
		makeSimpleEvent("dup-b", "ReusedID", dupID),
	})
	if !errors.Is(err, store.ErrDuplicateEventID) || errors.Is(err, store.ErrOptimisticConcurrency) {
		t.Fatalf("duplicate event_id err = %v, want ErrDuplicateEventID only", err)
	}
}

func TestAppend_ResultNormalizesNullStringsAndEmptyMetadata(t *testing.T) {
	db := openSimpleProtocolTestDB(t)
	ctx := context.Background()
	es := postgres.NewStore(postgres.DefaultStoreConfig())

	t.Run("invalid null strings with stale text normalize to NULL", func(t *testing.T) {
		streamID := "norm-" + uuid.New().String()

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer func() {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				t.Errorf("rollback: %v", rbErr)
			}
		}()

		ev := store.Event{
			StreamType:   "TestOrder",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "Normalized",
			EventVersion: 1,
			Payload:      []byte(`{"k":1}`),
			Metadata:     []byte{},
			TraceID:      store.NullString{String: "stale-unvalid", Valid: false},
			CausationID:  store.NullString{String: "stale-cause", Valid: false},
			CreatedAt:    time.Now().UTC(),
		}
		res, err := es.Append(ctx, tx, store.NoStream(), []store.Event{ev})
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
		readBack, err := es.ReadStream(ctx, tx, "TestOrder", streamID, nil, nil)
		if err != nil {
			t.Fatalf("ReadStream: %v", err)
		}
		if len(res.Events) != 1 || len(readBack.Events) != 1 {
			t.Fatalf("unexpected event counts append=%d read=%d", len(res.Events), len(readBack.Events))
		}

		gotA, gotR := res.Events[0], readBack.Events[0]
		if gotA.TraceID != gotR.TraceID || gotA.TraceID.String != "" || gotA.TraceID.Valid {
			t.Fatalf("TraceID mismatch append=%+v read=%+v", gotA.TraceID, gotR.TraceID)
		}
		if gotA.CausationID != gotR.CausationID || gotA.CausationID.String != "" || gotA.CausationID.Valid {
			t.Fatalf("CausationID mismatch append=%+v read=%+v", gotA.CausationID, gotR.CausationID)
		}
		if len(gotA.Metadata) != 0 || len(gotR.Metadata) != 0 {
			t.Fatalf("Metadata mismatch append=%v read=%v", gotA.Metadata, gotR.Metadata)
		}
	})

	rejectCases := []struct {
		name      string
		traceID   store.NullString
		causation store.NullString
		wantErr   error
	}{
		{
			name:    "valid empty trace_id rejected before reserve",
			traceID: store.NullString{String: "", Valid: true},
			wantErr: store.ErrEmptyTraceID,
		},
		{
			name:    "valid whitespace trace_id rejected before reserve",
			traceID: store.NullString{String: "   ", Valid: true},
			wantErr: store.ErrEmptyTraceID,
		},
		{
			name:      "valid empty causation_id rejected before reserve",
			causation: store.NullString{String: "", Valid: true},
			wantErr:   store.ErrEmptyCausationID,
		},
		{
			name:      "valid whitespace causation_id rejected before reserve",
			causation: store.NullString{String: "\t ", Valid: true},
			wantErr:   store.ErrEmptyCausationID,
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			streamID := "norm-rej-" + uuid.New().String()

			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("begin tx: %v", err)
			}
			defer func() {
				if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
					t.Errorf("rollback: %v", rbErr)
				}
			}()

			ev := store.Event{
				StreamType:   "TestOrder",
				StreamID:     streamID,
				EventID:      uuid.New(),
				EventType:    "Normalized",
				EventVersion: 1,
				Payload:      []byte(`{"k":1}`),
				Metadata:     []byte{},
				TraceID:      tc.traceID,
				CausationID:  tc.causation,
				CreatedAt:    time.Now().UTC(),
			}
			_, err = es.Append(ctx, tx, store.NoStream(), []store.Event{ev})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Append() error = %v, want %v", err, tc.wantErr)
			}

			var headCount int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM stream_heads WHERE stream_type = $1 AND stream_id = $2`, "TestOrder", streamID).Scan(&headCount); err != nil {
				t.Fatalf("count stream_heads: %v", err)
			}
			if headCount != 0 {
				t.Fatalf("stream_heads rows = %d, want 0", headCount)
			}
		})
	}
}

func TestAppend_EventIDLogTableClassifiesUniqueViolations(t *testing.T) {
	db := getTestDB(t)
	t.Cleanup(db.Close)

	ctx := context.Background()
	const (
		eventsTable = "event_id_log"
		headsTable  = "event_id_log_heads"
	)

	if _, err := db.Exec(ctx, fmt.Sprintf(`
		DROP TABLE IF EXISTS %s CASCADE;
		DROP TABLE IF EXISTS %s CASCADE;
	`, headsTable, eventsTable)); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(ctx, fmt.Sprintf(`
			DROP TABLE IF EXISTS %s CASCADE;
			DROP TABLE IF EXISTS %s CASCADE;
		`, headsTable, eventsTable)); err != nil {
			t.Errorf("cleanup drop tables: %v", err)
		}
	})

	ddl, err := migrations.SQL(&migrations.Config{
		EventsTable:      eventsTable,
		StreamHeadsTable: headsTable,
	})
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, err := db.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply DDL: %v", err)
	}

	var occConstraint string
	if err := db.QueryRow(ctx, `
		SELECT conname FROM pg_constraint
		WHERE conrelid = $1::regclass AND contype = 'u' AND array_length(conkey, 1) = 3
	`, eventsTable).Scan(&occConstraint); err != nil {
		t.Fatalf("query occ constraint: %v", err)
	}
	if occConstraint != "event_id_log_stream_type_stream_id_stream_version_key" {
		t.Fatalf("occ constraint = %q, want %q", occConstraint, "event_id_log_stream_type_stream_id_stream_version_key")
	}

	es := postgres.NewStore(postgres.NewStoreConfig(
		postgres.WithEventsTable(eventsTable),
		postgres.WithStreamHeadsTable(headsTable),
	))

	seedID := uuid.New()
	tx1, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	if _, appendErr := es.Append(ctx, tx1, store.NoStream(), []store.Event{
		makeSimpleEvent("occ-stream", "Created", seedID),
	}); appendErr != nil {
		t.Fatalf("seed event: %v", appendErr)
	}
	if commitErr := tx1.Commit(ctx); commitErr != nil {
		t.Fatalf("commit tx1: %v", commitErr)
	}

	t.Run("duplicate event_id returns ErrDuplicateEventID", func(t *testing.T) {
		tx2, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin tx2: %v", err)
		}
		defer func() {
			if rbErr := tx2.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				t.Errorf("rollback tx2: %v", rbErr)
			}
		}()

		_, err = es.Append(ctx, tx2, store.NoStream(), []store.Event{
			makeSimpleEvent("other-stream", "ReusedID", seedID),
		})
		if !errors.Is(err, store.ErrDuplicateEventID) || errors.Is(err, store.ErrOptimisticConcurrency) {
			t.Fatalf("duplicate event_id err = %v, want ErrDuplicateEventID only", err)
		}
	})

	t.Run("occ unique constraint returns ErrOptimisticConcurrency", func(t *testing.T) {
		// Remove the stream head so Append reaches INSERT INTO event_id_log
		// and hits event_id_log_stream_type_stream_id_stream_version_key.
		tx2, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin tx2: %v", err)
		}
		defer func() {
			if rbErr := tx2.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				t.Errorf("rollback tx2: %v", rbErr)
			}
		}()

		if _, err := tx2.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE stream_type = $1 AND stream_id = $2`, headsTable), "TestOrder", "occ-stream"); err != nil {
			t.Fatalf("delete stream head: %v", err)
		}

		_, err = es.Append(ctx, tx2, store.NoStream(), []store.Event{
			makeSimpleEvent("occ-stream", "VersionConflict", uuid.New()),
		})
		if !errors.Is(err, store.ErrOptimisticConcurrency) || errors.Is(err, store.ErrDuplicateEventID) {
			t.Fatalf("occ violation err = %v, want ErrOptimisticConcurrency only", err)
		}
	})
}
