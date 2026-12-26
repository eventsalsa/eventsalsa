// Package main demonstrates transactional consumer projections (TxProjection and
// TxBatchProjection) updating PostgreSQL read models atomically with checkpoints,
// using Daemon.WaitReady, WithStartFromBeginning, OnStreamTypes, and OnEventTypes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
)

const (
	orderStreamType = "Order"
	eventPlaced     = "OrderPlaced"
	eventShipped    = "OrderShipped"
	eventCancelled  = "OrderCancelled"
)

// OrderEventPayload is the JSON payload stored for Order domain events.
type OrderEventPayload struct {
	OrderID     string `json:"order_id"`
	TrackingNum string `json:"tracking_num,omitempty"`
	Reason      string `json:"reason,omitempty"`
	TotalCents  int64  `json:"total_cents,omitempty"`
}

func decodeOrderPayload(event store.PersistedEvent) (OrderEventPayload, error) { //nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
	var payload OrderEventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return OrderEventPayload{}, fmt.Errorf("decode %s payload for stream %s: %w", event.EventType, event.StreamID, err)
	}
	if payload.OrderID == "" {
		return OrderEventPayload{}, fmt.Errorf("%s payload for stream %s missing order_id", event.EventType, event.StreamID)
	}
	return payload, nil
}

// OrderSummaryProjection is a TxProjection that maintains one read-model row per Order
// atomically inside the consumer daemon's checkpoint transaction.
type OrderSummaryProjection struct{}

// Name returns the handler identifier used for checkpoints and assignment.
func (p *OrderSummaryProjection) Name() string {
	return "order_summary_tx"
}

// Handle updates order_summaries inside tx. Callers never commit or roll back tx.
func (p *OrderSummaryProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxProjection signature
	payload, err := decodeOrderPayload(event)
	if err != nil {
		return err
	}

	switch event.EventType {
	case eventPlaced:
		_, err = tx.Exec(ctx, `
			INSERT INTO order_summaries (order_id, status, total_cents, last_version, updated_at)
			VALUES ($1, 'placed', $2, $3, NOW())
			ON CONFLICT (order_id) DO UPDATE
			SET status = EXCLUDED.status,
				total_cents = EXCLUDED.total_cents,
				last_version = EXCLUDED.last_version,
				updated_at = NOW()
		`, payload.OrderID, payload.TotalCents, event.StreamVersion)
	case eventShipped:
		_, err = tx.Exec(ctx, `
			INSERT INTO order_summaries (order_id, status, total_cents, tracking_num, last_version, updated_at)
			VALUES ($1, 'shipped', 0, $2, $3, NOW())
			ON CONFLICT (order_id) DO UPDATE
			SET status = EXCLUDED.status,
				tracking_num = EXCLUDED.tracking_num,
				last_version = EXCLUDED.last_version,
				updated_at = NOW()
		`, payload.OrderID, payload.TrackingNum, event.StreamVersion)
	case eventCancelled:
		_, err = tx.Exec(ctx, `
			INSERT INTO order_summaries (order_id, status, total_cents, last_version, updated_at)
			VALUES ($1, 'cancelled', 0, $2, NOW())
			ON CONFLICT (order_id) DO UPDATE
			SET status = EXCLUDED.status,
				last_version = EXCLUDED.last_version,
				updated_at = NOW()
		`, payload.OrderID, event.StreamVersion)
	default:
		return fmt.Errorf("unexpected order event type %q", event.EventType)
	}

	if err != nil {
		return fmt.Errorf("upsert order summary %s: %w", payload.OrderID, err)
	}
	return nil
}

// EventTypeCounterProjection is a TxBatchProjection that aggregates a batch of matching
// events in memory and writes one multi-row upsert per batch inside tx.
type EventTypeCounterProjection struct{}

// Name returns the handler identifier used for checkpoints and assignment.
func (p *EventTypeCounterProjection) Name() string {
	return "event_type_counter_tx_batch"
}

// Handle upserts aggregated counts for the batch inside tx.
func (p *EventTypeCounterProjection) Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error {
	if len(events) == 0 {
		return nil
	}

	counts := make(map[string]int64, len(events))
	for i := range events {
		counts[events[i].EventType]++
	}

	var batch pgx.Batch
	for eventType, count := range counts {
		batch.Queue(`
			INSERT INTO event_type_counts (event_type, total_count, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (event_type) DO UPDATE
			SET total_count = event_type_counts.total_count + EXCLUDED.total_count,
				updated_at = NOW()
		`, eventType, count)
	}

	results := tx.SendBatch(ctx, &batch)
	defer func() {
		//nolint:errcheck // Close error surfaces through Exec below when a queued statement fails.
		_ = results.Close()
	}()

	for range counts {
		if _, err := results.Exec(); err != nil {
			return fmt.Errorf("upsert event type counts: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("close event type counts batch: %w", err)
	}
	return nil
}

func bootstrapSchema(ctx context.Context, db *pgxpool.Pool) error {
	storeDDL, err := storemigrations.SQL(nil)
	if err != nil {
		return fmt.Errorf("generate store schema: %w", err)
	}
	if _, execErr := db.Exec(ctx, storeDDL); execErr != nil {
		return fmt.Errorf("apply store schema: %w", execErr)
	}

	tmpDir, err := os.MkdirTemp("", "eventsalsa-consumer-basic-*")
	if err != nil {
		return fmt.Errorf("create temp migration dir: %w", err)
	}
	defer func() {
		//nolint:errcheck // Best-effort cleanup of temp migration directory.
		_ = os.RemoveAll(tmpDir)
	}()

	cfg := consumermigrations.DefaultConfig()
	cfg.OutputFolder = tmpDir
	cfg.OutputFilename = "consumer.sql"
	if genErr := consumermigrations.GeneratePostgres(&cfg); genErr != nil {
		return fmt.Errorf("generate consumer schema: %w", genErr)
	}
	consumerDDL, err := os.ReadFile(filepath.Join(tmpDir, cfg.OutputFilename)) //nolint:gosec // G304: path built from os.MkdirTemp and constant filename
	if err != nil {
		return fmt.Errorf("read consumer schema: %w", err)
	}
	if _, err := db.Exec(ctx, string(consumerDDL)); err != nil {
		return fmt.Errorf("apply consumer schema: %w", err)
	}

	readModelDDL := `
		CREATE TABLE IF NOT EXISTS order_summaries (
			order_id TEXT PRIMARY KEY,
			status TEXT NOT NULL,
			total_cents BIGINT NOT NULL,
			tracking_num TEXT NOT NULL DEFAULT '',
			last_version BIGINT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);

		CREATE TABLE IF NOT EXISTS event_type_counts (
			event_type TEXT PRIMARY KEY,
			total_count BIGINT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`
	if _, err := db.Exec(ctx, readModelDDL); err != nil {
		return fmt.Errorf("apply read-model schema: %w", err)
	}
	return nil
}

func newBasicDaemon(db *pgxpool.Pool, eventStore *storepostgres.Store) (*consumer.Daemon, error) {
	registry := consumer.NewRegistry()
	if err := registry.AddTxProjection(
		&OrderSummaryProjection{},
		consumer.OnStreamTypes(orderStreamType),
		consumer.WithStartFromBeginning(),
	); err != nil {
		return nil, fmt.Errorf("register OrderSummaryProjection: %w", err)
	}

	if err := registry.AddTxBatchProjection(
		&EventTypeCounterProjection{},
		consumer.OnEventTypes(eventPlaced, eventShipped),
		consumer.WithStartFromBeginning(),
	); err != nil {
		return nil, fmt.Errorf("register EventTypeCounterProjection: %w", err)
	}

	return consumer.New(
		db,
		eventStore,
		registry,
		consumer.WithBatchSize(50),
		consumer.WithPollInterval(50*time.Millisecond),
		consumer.WithMaxPollInterval(250*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithHeartbeatInterval(500*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
	)
}

func appendEvent(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	expected store.ExpectedVersion,
	streamType, streamID, eventType string,
	payload any,
) (store.AppendResult, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("marshal %s: %w", eventType, err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("begin append tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback after commit returns pgx.ErrTxClosed.
		_ = tx.Rollback(ctx)
	}()

	res, err := eventStore.Append(ctx, tx, expected, []store.Event{
		{
			StreamType:   streamType,
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      data,
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	})
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("append %s: %w", eventType, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return store.AppendResult{}, fmt.Errorf("commit %s: %w", eventType, err)
	}
	return res, nil
}

func seedSampleEvents(ctx context.Context, db *pgxpool.Pool, eventStore *storepostgres.Store, orderID string) error {
	placed, err := appendEvent(ctx, db, eventStore, store.NoStream(), orderStreamType, orderID, eventPlaced, OrderEventPayload{
		OrderID:    orderID,
		TotalCents: 4999,
	})
	if err != nil {
		return err
	}

	shipped, err := appendEvent(ctx, db, eventStore, store.Exact(placed.ToVersion()), orderStreamType, orderID, eventShipped, OrderEventPayload{
		OrderID:     orderID,
		TrackingNum: "TRK-1001",
	})
	if err != nil {
		return err
	}

	if _, err = appendEvent(ctx, db, eventStore, store.Exact(shipped.ToVersion()), orderStreamType, orderID, eventCancelled, OrderEventPayload{
		OrderID: orderID,
		Reason:  "duplicate",
	}); err != nil {
		return err
	}

	// Non-matching stream type: filtered out by OrderSummaryProjection and
	// EventTypeCounterProjection while both checkpoints still advance past it.
	_, err = appendEvent(ctx, db, eventStore, store.NoStream(), "Customer", uuid.New().String(), "CustomerRegistered", map[string]string{
		"tier": "standard",
	})
	return err
}

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	connStr := os.Getenv("DATABASE_URL")
	if connStr == "" {
		// #nosec G101 -- local development example default DSN
		connStr = "postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable" //nolint:gosec // G101: local development example default DSN
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		slog.Error("connect database failed", "error", err)
		return 1
	}
	defer db.Close()

	if err = bootstrapSchema(ctx, db); err != nil {
		slog.Error("bootstrap schema failed", "error", err)
		return 1
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	daemon, err := newBasicDaemon(db, eventStore)
	if err != nil {
		slog.Error("construct daemon failed", "error", err)
		return 1
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- daemon.Start(ctx)
	}()

	readyCtx, cancelReady := context.WithTimeout(ctx, 10*time.Second)
	defer cancelReady()
	if err := daemon.WaitReady(readyCtx); err != nil {
		slog.Error("daemon failed readiness", "error", err)
		stop()
		if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
			slog.Error("daemon exited with error", "error", startErr)
		}
		return 1
	}

	orderID := "ord-" + uuid.New().String()[:8]
	if err := seedSampleEvents(ctx, db, eventStore, orderID); err != nil {
		slog.Error("seed sample events failed", "error", err)
		stop()
		if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
			slog.Error("daemon exited with error", "error", startErr)
		}
		return 1
	}

	slog.Info("basic projections running; press Ctrl+C to stop", "order_id", orderID)
	if err := <-errCh; err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("daemon exited with error", "error", err)
		return 1
	}
	return 0
}
