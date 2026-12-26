//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	consumerpostgres "eventsalsa.dev/consumer/postgres"

	"eventsalsa.dev/consumer/examples/internal/testdb"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.RunMain(m))
}

func TestReactorsAndDetachedShapes_AllFourShapes(t *testing.T) {
	ctx := context.Background()
	db := testdb.OpenPool(t, 12)
	if err := bootstrapSchema(ctx, db); err != nil {
		t.Fatalf("bootstrap schema: %v", err)
	}
	if _, err := db.Exec(ctx, `
		TRUNCATE events, stream_heads, consumer_assignments, consumer_leader_leases,
			consumer_instances, consumer_checkpoints, order_outbox
	`); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	// Seed a settled historical event BEFORE daemon startup.
	// Projections (WithStartFromBeginning) must see it; reactors (WithStartFromHead) must skip it.
	if _, err := appendOrderEvent(ctx, db, eventStore, store.NoStream(), "ord-history", eventPlaced, OrderPayload{
		OrderID:    "ord-history",
		TotalCents: 1000,
	}); err != nil {
		t.Fatalf("append history event: %v", err)
	}

	searchSink := NewInMemorySearchSink()
	searchSink.onApply = func(doc SearchDocument) error {
		if doc.OrderID == "ord-search-bad" {
			return failure.Permanent(errors.New("unsupported index mapping"))
		}
		return nil
	}
	bulkSink := NewInMemoryBulkSink()

	var (
		mu              sync.Mutex
		searchDLQ       []DLQRecord
		webhookDLQ      []DLQRecord
		webhookReceived []string
		retryAttempts   atomic.Int32
		exhaustAttempts atomic.Int32
	)

	deps := &daemonDeps{
		searchProj: &SearchIndexProjection{sink: searchSink},
		bulkProj:   &AnalyticsBulkProjection{sink: bulkSink},
		webhook: &OrderWebhookReactor{
			deliver: func(_ context.Context, _ store.PersistedEvent, payload OrderPayload) error {
				switch payload.OrderID {
				case "ord-retry-ok":
					if retryAttempts.Add(1) == 1 {
						return failure.Retryable(errors.New("temporary 503"))
					}
				case "ord-permanent":
					return failure.Permanent(errors.New("invalid webhook target"))
				case "ord-exhaust":
					exhaustAttempts.Add(1)
					return failure.Retryable(errors.New("always down"))
				}
				mu.Lock()
				webhookReceived = append(webhookReceived, payload.OrderID)
				mu.Unlock()
				return nil
			},
		},
		outbox: &OrderOutboxReactor{},
		searchDLQ: func(_ context.Context, name string, events []store.PersistedEvent, cause error) error {
			mu.Lock()
			searchDLQ = append(searchDLQ, DLQRecord{HandlerName: name, Events: append([]store.PersistedEvent(nil), events...), Cause: cause})
			mu.Unlock()
			return nil
		},
		webhookDLQ: func(_ context.Context, name string, events []store.PersistedEvent, cause error) error {
			mu.Lock()
			webhookDLQ = append(webhookDLQ, DLQRecord{HandlerName: name, Events: append([]store.PersistedEvent(nil), events...), Cause: cause})
			mu.Unlock()
			return nil
		},
		batchSize:   50,
		pollEvery:   50 * time.Millisecond,
		maxPollBack: 150 * time.Millisecond,
	}

	daemon, err := newReactorsDaemon(db, eventStore, deps)
	if err != nil {
		t.Fatalf("newReactorsDaemon: %v", err)
	}

	daemonCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Start(daemonCtx)
	}()

	readyCtx, readyCancel := context.WithTimeout(ctx, 10*time.Second)
	defer readyCancel()
	if err := daemon.WaitReady(readyCtx); err != nil {
		cancel()
		<-done
		t.Fatalf("WaitReady: %v", err)
	}

	liveOrders := []struct {
		id        string
		eventType string
	}{
		{"ord-live-1", eventPlaced},
		{"ord-search-bad", eventPlaced},
		{"ord-retry-ok", eventPlaced},
		{"ord-permanent", eventDisputed},
		{"ord-exhaust", eventPlaced},
		{"ord-live-final", eventPlaced},
	}
	for _, item := range liveOrders {
		if _, err := appendOrderEvent(ctx, db, eventStore, store.NoStream(), item.id, item.eventType, OrderPayload{
			OrderID:    item.id,
			TotalCents: 2500,
		}); err != nil {
			cancel()
			<-done
			t.Fatalf("append %s: %v", item.id, err)
		}
	}

	var wantHead store.Cursor
	tx, err := db.Begin(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("begin head tx: %v", err)
	}
	wantHead, err = eventStore.GetHead(ctx, tx)
	_ = tx.Rollback(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("GetHead: %v", err)
	}

	handlers := []string{
		"order_search_detached",
		"order_analytics_detached_batch",
		"order_webhook_reactor",
		"order_outbox_tx_reactor",
	}
	testdb.WaitFor(t, 15*time.Second, func() error {
		for _, h := range handlers {
			cp, cpErr := consumerpostgres.GetCheckpoint(ctx, db, consumerpostgres.DefaultCheckpointsTable, h)
			if cpErr != nil {
				return cpErr
			}
			if cp != wantHead {
				return fmt.Errorf("%s checkpoint=%+v want %+v", h, cp, wantHead)
			}
		}
		return nil
	})

	// DetachedProjection saw history + live prefix + trailing event, and isolated only ord-search-bad to DLQ.
	docs := searchSink.Docs()
	if _, ok := docs["ord-history"]; !ok {
		t.Fatal("DetachedProjection missed historical event ord-history")
	}
	if _, ok := docs["ord-live-1"]; !ok {
		t.Fatal("DetachedProjection missed prefix event ord-live-1")
	}
	if _, ok := docs["ord-live-final"]; !ok {
		t.Fatal("DetachedProjection missed trailing event ord-live-final")
	}
	if _, ok := docs["ord-search-bad"]; ok {
		t.Fatal("DetachedProjection should not have stored poisoned event ord-search-bad")
	}

	// DetachedBatchProjection saw all 7 events (1 history + 6 live).
	bulkEvents, _ := bulkSink.Snapshot()
	if len(bulkEvents) != 7 {
		t.Fatalf("DetachedBatchProjection received %d events, want 7", len(bulkEvents))
	}

	// Check isolated DLQ records.
	mu.Lock()
	searchDLQCopy := append([]DLQRecord(nil), searchDLQ...)
	webhookDLQCopy := append([]DLQRecord(nil), webhookDLQ...)
	receivedCopy := append([]string(nil), webhookReceived...)
	mu.Unlock()

	if len(searchDLQCopy) != 1 || len(searchDLQCopy[0].Events) != 1 || searchDLQCopy[0].Events[0].StreamID != "ord-search-bad" {
		t.Fatalf("search DLQ unexpected: %+v", searchDLQCopy)
	}
	if len(webhookDLQCopy) != 2 {
		t.Fatalf("webhook DLQ len=%d want 2: %+v", len(webhookDLQCopy), webhookDLQCopy)
	}
	for _, rec := range webhookDLQCopy {
		if len(rec.Events) != 1 {
			t.Fatalf("webhook DLQ record expected single isolated event, got %d", len(rec.Events))
		}
	}
	// WithMaxRetries(2) allows 1 initial attempt + 2 retries = 3 failed attempts.
	if got := exhaustAttempts.Load(); got != 3 {
		t.Fatalf("exhaustAttempts=%d want 3 (1 initial + 2 retries)", got)
	}
	if got := retryAttempts.Load(); got != 2 {
		t.Fatalf("retryAttempts=%d want 2 (1 retryable failure + 1 success)", got)
	}
	for _, id := range receivedCopy {
		if id == "ord-history" {
			t.Fatal("Reactor replayed historical settled event despite WithStartFromHead")
		}
	}

	// TxReactor skipped ord-history (WithStartFromHead default) and ord-permanent (OnEventTypes("OrderPlaced")).
	var outboxCount int
	var hasHistory, hasDisputed int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM order_outbox`).Scan(&outboxCount); err != nil {
		t.Fatalf("count order_outbox: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM order_outbox WHERE order_id = 'ord-history'`).Scan(&hasHistory); err != nil {
		t.Fatalf("check history in outbox: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM order_outbox WHERE order_id = 'ord-permanent'`).Scan(&hasDisputed); err != nil {
		t.Fatalf("check disputed in outbox: %v", err)
	}
	if outboxCount != 5 || hasHistory != 0 || hasDisputed != 0 {
		t.Fatalf("order_outbox mismatch: total=%d history=%d disputed=%d (want 5, 0, 0)", outboxCount, hasHistory, hasDisputed)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon exited with error: %v", err)
	}
}

func TestTxReactor_RollsBackOutboxOnError(t *testing.T) {
	ctx := context.Background()
	db := testdb.OpenPool(t, 8)
	if err := bootstrapSchema(ctx, db); err != nil {
		t.Fatalf("bootstrap schema: %v", err)
	}
	if _, err := db.Exec(ctx, `
		TRUNCATE events, stream_heads, consumer_assignments, consumer_leader_leases,
			consumer_instances, consumer_checkpoints, order_outbox
	`); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	failErr := errors.New("simulated constraint error on second event")
	reactor := &OrderOutboxReactor{
		beforeInsert: func(_ context.Context, event store.PersistedEvent) error {
			if event.StreamID == "ord-rb-2" {
				return failErr
			}
			return nil
		},
	}

	registry := consumer.NewRegistry()
	if err := registry.AddTxReactor(reactor, consumer.OnEventTypes(eventPlaced)); err != nil {
		t.Fatalf("AddTxReactor: %v", err)
	}
	daemon, err := consumer.New(
		db,
		eventStore,
		registry,
		consumer.WithBatchSize(10),
		consumer.WithPollInterval(50*time.Millisecond),
		consumer.WithMaxPollInterval(100*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithHeartbeatInterval(500*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
		consumer.WithMaxConsecutiveFailures(1),
	)
	if err != nil {
		t.Fatalf("consumer.New: %v", err)
	}

	daemonCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Start(daemonCtx)
	}()

	readyCtx, readyCancel := context.WithTimeout(ctx, 10*time.Second)
	defer readyCancel()
	if err := daemon.WaitReady(readyCtx); err != nil {
		cancel()
		<-done
		t.Fatalf("WaitReady: %v", err)
	}

	// Commit both events in one transaction so they share the same MVCC
	// visibility horizon and always arrive in the same TxReactor batch.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() {
		//nolint:errcheck // Rollback after commit returns pgx.ErrTxClosed.
		_ = tx.Rollback(ctx)
	}()
	for _, item := range []struct {
		orderID    string
		totalCents int64
	}{
		{orderID: "ord-rb-1", totalCents: 100},
		{orderID: "ord-rb-2", totalCents: 200},
	} {
		data, marshalErr := json.Marshal(OrderPayload{OrderID: item.orderID, TotalCents: item.totalCents})
		if marshalErr != nil {
			t.Fatalf("marshal %s: %v", item.orderID, marshalErr)
		}
		if _, appendErr := eventStore.Append(ctx, tx, store.NoStream(), []store.Event{
			{
				StreamType:   orderStreamType,
				StreamID:     item.orderID,
				EventID:      uuid.New(),
				EventType:    eventPlaced,
				EventVersion: 1,
				Payload:      data,
				Metadata:     []byte(`{}`),
				CreatedAt:    time.Now(),
			},
		}); appendErr != nil {
			t.Fatalf("append %s: %v", item.orderID, appendErr)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit rollback batch: %v", err)
	}

	select {
	case exitErr := <-done:
		if !errors.Is(exitErr, consumer.ErrConsecutiveFailures) || !errors.Is(exitErr, failErr) {
			t.Fatalf("daemon exit err=%v, want ErrConsecutiveFailures wrapping %v", exitErr, failErr)
		}
	case <-time.After(10 * time.Second):
		cancel()
		<-done
		t.Fatal("timed out waiting for TxReactor failure exit")
	}

	var count int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM order_outbox`).Scan(&count); err != nil {
		t.Fatalf("count order_outbox: %v", err)
	}
	if count != 0 {
		t.Fatalf("order_outbox persisted %d rows despite batch rollback, want 0", count)
	}
}
