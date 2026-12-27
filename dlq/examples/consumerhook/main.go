// Command consumerhook demonstrates integrating eventsalsa.dev/dlq with
// eventsalsa.dev/consumer using WithPoisonHandler, failure.Permanent,
// WithMaxRetries, idempotent RecordBatch capture, non-blocking partial-batch
// poison isolation, and Redrive / Discard after recovery.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	consumermigrations "eventsalsa.dev/consumer/migrations"
	"eventsalsa.dev/dlq"
	dlqmigrations "eventsalsa.dev/dlq/migrations"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	orderStreamType = "Order"
	eventPlaced     = "OrderPlaced"
	reactorName     = "order_webhook_reactor"
	maxRetries      = 1
)

type orderPlacedPayload struct {
	OrderID    string `json:"order_id"`
	TotalCents int64  `json:"total_cents"`
}

type eventEnvelopeMeta struct {
	StreamType     string `json:"stream_type"`
	StreamID       string `json:"stream_id"`
	EventType      string `json:"event_type"`
	StreamVersion  int64  `json:"stream_version"`
	GlobalPosition int64  `json:"global_position"`
	EventVersion   int    `json:"event_version"`
}

func buildConsumerDLQEntries(handlerName string, events []store.PersistedEvent, cause error, retries int) ([]dlq.NewEntry, error) {
	errorClass := dlq.ErrorClassRetriesExhausted
	attempts := 1 + retries
	if failure.IsPermanent(cause) {
		errorClass = dlq.ErrorClassPermanent
		attempts = 1
	}

	errMsg := ""
	if cause != nil {
		errMsg = cause.Error()
	}

	entries := make([]dlq.NewEntry, len(events))
	for i := range events {
		ev := events[i]
		meta, err := json.Marshal(eventEnvelopeMeta{
			StreamType:     ev.StreamType,
			StreamID:       ev.StreamID,
			StreamVersion:  ev.StreamVersion,
			EventType:      ev.EventType,
			EventVersion:   ev.EventVersion,
			GlobalPosition: ev.GlobalPosition,
		})
		if err != nil {
			return nil, fmt.Errorf("marshal envelope metadata for event %s: %w", ev.EventID, err)
		}

		entries[i] = dlq.NewEntry{
			Queue:          handlerName,
			Source:         ev.StreamType + "/" + ev.EventType,
			OriginalID:     ev.EventID.String(),
			IdempotencyKey: fmt.Sprintf("%s:%d", handlerName, ev.GlobalPosition),
			SubjectID:      ev.StreamID,
			ErrorClass:     errorClass,
			ErrorMessage:   errMsg,
			Attempts:       attempts,
			Payload:        ev.Payload,
			Metadata:       meta,
		}
	}
	return entries, nil
}

// newConsumerPoisonHandler adapts eventsalsa.dev/consumer's PoisonHandler to
// postgres.DLQ.RecordBatch so poisoned events are persisted durably before the
// daemon advances the checkpoint. Returning an error stops the handler rather
// than dropping events.
func newConsumerPoisonHandler(pool *pgxpool.Pool, q *dlqpostgres.DLQ, retries int) consumer.PoisonHandler {
	return func(ctx context.Context, handlerName string, events []store.PersistedEvent, cause error) error {
		entries, err := buildConsumerDLQEntries(handlerName, events, cause, retries)
		if err != nil {
			return fmt.Errorf("build dlq entries: %w", err)
		}
		if _, err := q.RecordBatch(ctx, pool, entries); err != nil {
			return fmt.Errorf("record poison batch: %w", err)
		}
		return nil
	}
}

type orderWebhookReactor struct {
	delivered      map[string]orderPlacedPayload
	mu             sync.Mutex
	downstreamDown atomic.Bool
}

func newOrderWebhookReactor(downstreamDown bool) *orderWebhookReactor {
	r := &orderWebhookReactor{
		delivered: make(map[string]orderPlacedPayload),
	}
	r.downstreamDown.Store(downstreamDown)
	return r
}

func (r *orderWebhookReactor) Name() string {
	return reactorName
}

func (r *orderWebhookReactor) React(_ context.Context, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.Reactor signature
	return r.deliver(event.Payload)
}

func (r *orderWebhookReactor) deliver(raw []byte) error {
	var payload orderPlacedPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return failure.Permanent(fmt.Errorf("decode %s payload: %w", eventPlaced, err))
	}
	if payload.OrderID == "" {
		return failure.Permanent(errors.New("order payload missing order_id"))
	}
	if r.downstreamDown.Load() && payload.OrderID == "order-flaky" {
		return failure.Retryable(errors.New("webhook endpoint 503"))
	}

	r.mu.Lock()
	r.delivered[payload.OrderID] = payload
	r.mu.Unlock()
	return nil
}

func (r *orderWebhookReactor) snapshot() map[string]orderPlacedPayload {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]orderPlacedPayload, len(r.delivered))
	for k, v := range r.delivered {
		out[k] = v
	}
	return out
}

func bootstrapSchemas(ctx context.Context, pool *pgxpool.Pool) error {
	storeDDL, err := storemigrations.SQL(nil)
	if err != nil {
		return fmt.Errorf("generate store schema: %w", err)
	}
	if _, execErr := pool.Exec(ctx, storeDDL); execErr != nil {
		return fmt.Errorf("apply store schema: %w", execErr)
	}

	tmpDir, err := os.MkdirTemp("", "eventsalsa-dlq-consumerhook-*")
	if err != nil {
		return fmt.Errorf("create temp migration dir: %w", err)
	}
	defer func() {
		//nolint:errcheck // Best-effort cleanup of temp migration directory.
		_ = os.RemoveAll(tmpDir)
	}()

	consumerCfg := consumermigrations.DefaultConfig()
	consumerCfg.OutputFolder = tmpDir
	consumerCfg.OutputFilename = "consumer.sql"
	if genErr := consumermigrations.GeneratePostgres(&consumerCfg); genErr != nil {
		return fmt.Errorf("generate consumer schema: %w", genErr)
	}
	consumerDDL, err := os.ReadFile(filepath.Join(tmpDir, consumerCfg.OutputFilename)) //nolint:gosec // G304: path built from os.MkdirTemp and constant filename
	if err != nil {
		return fmt.Errorf("read consumer schema: %w", err)
	}
	if _, execErr := pool.Exec(ctx, string(consumerDDL)); execErr != nil {
		return fmt.Errorf("apply consumer schema: %w", execErr)
	}

	dlqCfg := dlqmigrations.DefaultConfig()
	dlqDDL, err := dlqmigrations.SQL(&dlqCfg)
	if err != nil {
		return fmt.Errorf("generate dlq schema: %w", err)
	}
	if _, execErr := pool.Exec(ctx, dlqDDL); execErr != nil {
		return fmt.Errorf("apply dlq schema: %w", execErr)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL environment variable is required")
	}

	q, err := dlqpostgres.New()
	if err != nil {
		return fmt.Errorf("new dlq: %w", err)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	if bootErr := bootstrapSchemas(ctx, pool); bootErr != nil {
		return bootErr
	}

	_, err = runWorkflow(ctx, pool, q)
	return err
}

func runWorkflow(ctx context.Context, pool *pgxpool.Pool, q *dlqpostgres.DLQ) (map[string]orderPlacedPayload, error) {
	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor := newOrderWebhookReactor(true)

	daemon, err := newConsumerDaemon(pool, eventStore, q, reactor)
	if err != nil {
		return nil, err
	}

	daemonCtx, daemonCancel := context.WithCancel(ctx)
	daemonDone := make(chan error, 1)
	go func() {
		daemonDone <- daemon.Start(daemonCtx)
	}()
	stopDaemon := func() error {
		daemonCancel()
		waitErr := <-daemonDone
		if waitErr != nil && !errors.Is(waitErr, context.Canceled) {
			return waitErr
		}
		return nil
	}
	stopped := false
	defer func() {
		if !stopped {
			_ = stopDaemon() //nolint:errcheck // Best-effort cleanup on early return.
		}
	}()

	readyCtx, cancelReady := context.WithTimeout(daemonCtx, 10*time.Second)
	defer cancelReady()
	if waitErr := daemon.WaitReady(readyCtx); waitErr != nil {
		return nil, fmt.Errorf("wait daemon ready: %w", waitErr)
	}

	if appendErr := appendSampleEvents(ctx, pool, eventStore); appendErr != nil {
		return nil, appendErr
	}

	if waitErr := waitForInitialCapture(ctx, pool, q, reactor); waitErr != nil {
		return nil, waitErr
	}

	if stopErr := stopDaemon(); stopErr != nil {
		return nil, fmt.Errorf("stop daemon: %w", stopErr)
	}
	stopped = true

	if recErr := recoverEntries(ctx, pool, q, reactor); recErr != nil {
		return nil, recErr
	}
	return reactor.snapshot(), nil
}

func newConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	q *dlqpostgres.DLQ,
	reactor *orderWebhookReactor,
) (*consumer.Daemon, error) {
	registry := consumer.NewRegistry()
	if err := registry.AddReactor(
		reactor,
		consumer.OnStreamTypes(orderStreamType),
		consumer.WithStartFromBeginning(),
		consumer.WithMaxRetries(maxRetries),
		consumer.WithPoisonHandler(newConsumerPoisonHandler(pool, q, maxRetries)),
	); err != nil {
		return nil, fmt.Errorf("register reactor: %w", err)
	}

	daemon, err := consumer.New(
		pool,
		eventStore,
		registry,
		consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
		consumer.WithDispatcherStrategy(consumer.DispatcherStrategyPoll),
		consumer.WithBatchSize(10),
		consumer.WithPollInterval(50*time.Millisecond),
		consumer.WithMaxPollInterval(200*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithHeartbeatInterval(250*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
		consumer.WithShutdownTimeout(5*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("new daemon: %w", err)
	}
	return daemon, nil
}

func waitForInitialCapture(ctx context.Context, pool *pgxpool.Pool, q *dlqpostgres.DLQ, reactor *orderWebhookReactor) error {
	if err := waitForCondition(ctx, 20*time.Second, func() (bool, error) {
		snap := reactor.snapshot()
		if _, ok := snap["order-1"]; !ok {
			return false, nil
		}
		if _, ok := snap["order-2"]; !ok {
			return false, nil
		}
		entries, listErr := q.List(ctx, pool, dlq.ListFilter{Queue: reactorName})
		if listErr != nil {
			return false, listErr
		}
		return len(entries) == 2, nil
	}); err != nil {
		return fmt.Errorf("wait for initial delivery and dlq capture: %w", err)
	}
	return nil
}

func recoverEntries(ctx context.Context, pool *pgxpool.Pool, q *dlqpostgres.DLQ, reactor *orderWebhookReactor) error {
	entries, err := q.List(ctx, pool, dlq.ListFilter{Queue: reactorName})
	if err != nil {
		return fmt.Errorf("list dlq entries: %w", err)
	}
	flakyEntry, badEntry, err := classifyEntries(entries)
	if err != nil {
		return err
	}

	reactor.downstreamDown.Store(false)
	redriven, err := q.Redrive(
		ctx,
		pool,
		flakyEntry.ID,
		dlq.RedriverFunc(func(_ context.Context, entry dlq.Entry) error {
			return reactor.deliver(entry.Payload)
		}),
		dlq.WithActor("ops-cli"),
		dlq.WithNote("webhook endpoint recovered"),
	)
	if err != nil {
		return fmt.Errorf("redrive flaky entry: %w", err)
	}
	fmt.Printf("Redriven %s with outcome %s\n", redriven.ID, redriven.Outcome)

	discarded, err := q.Discard(ctx, pool, badEntry.ID, dlq.DiscardOptions{
		Actor: "oncall",
		Note:  "malformed payload",
	})
	if err != nil {
		return fmt.Errorf("discard bad entry: %w", err)
	}
	fmt.Printf("Discarded %s with outcome %s\n", discarded.ID, discarded.Outcome)
	return nil
}

func appendSampleEvents(ctx context.Context, pool *pgxpool.Pool, eventStore *storepostgres.Store) error {
	samples := []struct {
		streamID string
		payload  []byte
	}{
		{"order-1", []byte(`{"order_id":"order-1","total_cents":1500}`)},
		{"order-bad", []byte(`{not-json`)},
		{"order-flaky", []byte(`{"order_id":"order-flaky","total_cents":2900}`)},
		{"order-2", []byte(`{"order_id":"order-2","total_cents":4200}`)},
	}

	for _, s := range samples {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin tx for %s: %w", s.streamID, err)
		}
		_, err = eventStore.Append(ctx, tx, store.NoStream(), []store.Event{
			{
				StreamType:   orderStreamType,
				StreamID:     s.streamID,
				EventID:      uuid.New(),
				EventType:    eventPlaced,
				EventVersion: 1,
				Payload:      s.payload,
				Metadata:     []byte(`{}`),
				CreatedAt:    time.Now().UTC(),
			},
		})
		if err != nil {
			_ = tx.Rollback(ctx) //nolint:errcheck // Primary append error takes precedence.
			return fmt.Errorf("append %s: %w", s.streamID, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit %s: %w", s.streamID, err)
		}
	}
	return nil
}

func classifyEntries(entries []dlq.Entry) (flaky, bad dlq.Entry, err error) {
	var hasFlaky, hasBad bool
	for i := range entries {
		switch entries[i].ErrorClass {
		case dlq.ErrorClassRetriesExhausted:
			flaky = entries[i]
			hasFlaky = true
		case dlq.ErrorClassPermanent:
			bad = entries[i]
			hasBad = true
		default:
			// Ignore other standard or custom ErrorClass values in this example.
		}
	}
	if !hasFlaky || !hasBad {
		return dlq.Entry{}, dlq.Entry{}, fmt.Errorf("expected both %s and %s entries, got %d entries", dlq.ErrorClassRetriesExhausted, dlq.ErrorClassPermanent, len(entries))
	}
	return flaky, bad, nil
}

func waitForCondition(ctx context.Context, timeout time.Duration, check func() (bool, error)) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		ok, err := check()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return waitCtx.Err()
		case <-ticker.C:
		}
	}
}
