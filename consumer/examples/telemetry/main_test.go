//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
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

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type recordingObserver struct {
	consumer.NoopObserver
	mu       sync.Mutex
	batches  []consumer.BatchStats
	degraded []consumer.DegradedStats
	poisoned []consumer.PoisonBatchStats
}

func (r *recordingObserver) OnBatchProcessed(_ context.Context, stats consumer.BatchStats) { //nolint:gocritic // hugeParam: matches Observer interface contract
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, stats)
}

func (r *recordingObserver) OnHandlerDegraded(_ context.Context, stats consumer.DegradedStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degraded = append(r.degraded, stats)
}

func (r *recordingObserver) OnPoisonBatchSkipped(_ context.Context, stats consumer.PoisonBatchStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.poisoned = append(r.poisoned, stats)
}

func (r *recordingObserver) snapshot() ([]consumer.BatchStats, []consumer.DegradedStats, []consumer.PoisonBatchStats) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]consumer.BatchStats(nil), r.batches...),
		append([]consumer.DegradedStats(nil), r.degraded...),
		append([]consumer.PoisonBatchStats(nil), r.poisoned...)
}

func TestTelemetry_SlogBridgeAndShapeFlags(t *testing.T) {
	ctx := context.Background()
	db := testdb.OpenPool(t, 8)
	if err := bootstrapSchema(ctx, db); err != nil {
		t.Fatalf("bootstrap schema: %v", err)
	}
	if _, err := db.Exec(ctx, `
		TRUNCATE events, stream_heads, consumer_assignments, consumer_leader_leases,
			consumer_instances, consumer_checkpoints, telemetry_orders
	`); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}

	var logBuf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	recorder := &recordingObserver{}

	var retryAttempts atomic.Int32
	reactor := &OrderAuditReactor{
		logger: logger,
		react: func(_ context.Context, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.Reactor signature
			switch event.EventType {
			case "OrderRetryOnce":
				if retryAttempts.Add(1) == 1 {
					return failure.Retryable(errors.New("transient webhook timeout"))
				}
				return nil
			case "OrderPoison":
				return failure.Permanent(errors.New("invalid payload schema"))
			default:
				return nil
			}
		},
	}

	var poisonedCount atomic.Int32
	poisonHandler := func(_ context.Context, _ string, events []store.PersistedEvent, _ error) error {
		poisonedCount.Add(int32(len(events)))
		return nil
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	daemon, err := newTelemetryDaemon(db, eventStore, logger, reactor, poisonHandler, recorder)
	if err != nil {
		t.Fatalf("newTelemetryDaemon: %v", err)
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

	streamID := "ord-" + uuid.New().String()[:8]
	if err := appendOrderEvent(ctx, db, eventStore, streamID, "OrderRetryOnce", store.NoStream()); err != nil {
		t.Fatalf("append OrderRetryOnce: %v", err)
	}
	if err := appendOrderEvent(ctx, db, eventStore, streamID, "OrderPoison", store.Exact(1)); err != nil {
		t.Fatalf("append OrderPoison: %v", err)
	}

	testdb.WaitFor(t, 12*time.Second, func() error {
		if poisonedCount.Load() != 1 {
			return fmt.Errorf("poisonedCount=%d want 1", poisonedCount.Load())
		}
		var projected int64
		if qErr := db.QueryRow(ctx, `SELECT event_count FROM telemetry_orders WHERE order_id = $1`, streamID).Scan(&projected); qErr != nil {
			return qErr
		}
		if projected != 2 {
			return fmt.Errorf("projected=%d want 2", projected)
		}
		for _, h := range []string{"orders_summary", "orders_audit_reactor"} {
			cp, cpErr := consumerpostgres.GetCheckpoint(ctx, db, consumerpostgres.DefaultCheckpointsTable, h)
			if cpErr != nil {
				return cpErr
			}
			if cp.GlobalPosition < 2 {
				return fmt.Errorf("%s checkpoint pos=%d want >= 2", h, cp.GlobalPosition)
			}
		}
		return nil
	})

	batches, degraded, poisoned := recorder.snapshot()
	var sawProjBatch, sawReactorBatch bool
	for _, b := range batches {
		if b.HandlerName == "orders_summary" && !b.Detached && !b.IsReactor {
			sawProjBatch = true
		}
		if b.HandlerName == "orders_audit_reactor" && b.Detached && b.IsReactor {
			sawReactorBatch = true
		}
	}
	if !sawProjBatch || !sawReactorBatch {
		t.Fatalf("missing expected BatchStats flags: proj=%t reactor=%t batches=%+v", sawProjBatch, sawReactorBatch, batches)
	}

	var sawDegradedReactor bool
	for _, d := range degraded {
		if d.HandlerName == "orders_audit_reactor" && d.IsReactor {
			sawDegradedReactor = true
		}
	}
	if !sawDegradedReactor {
		t.Fatalf("missing degraded IsReactor=true event: %+v", degraded)
	}

	var sawPoisonReactor bool
	for _, p := range poisoned {
		if p.HandlerName == "orders_audit_reactor" && p.IsReactor && p.EventCount == 1 {
			sawPoisonReactor = true
		}
	}
	if !sawPoisonReactor {
		t.Fatalf("missing poison IsReactor=true event: %+v", poisoned)
	}

	logs := logBuf.String()
	for _, want := range []string{
		`"msg":"instance registered"`,
		`"detached":false,"is_reactor":false`,
		`"detached":true,"is_reactor":true`,
		`"msg":"handler degraded"`,
		`"msg":"poison batch skipped"`,
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected slog output to contain %s\nlogs:\n%s", want, logs)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon exited with error: %v", err)
	}
}
