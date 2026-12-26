// Package main demonstrates instrumenting eventsalsa/consumer with Observer,
// MultiObserver, NoopObserver, and a structured slog bridge via consumer.WithLogger.
package main

import (
	"context"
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

// slogLogger adapts *slog.Logger to store.Logger so daemon internals emit structured logs.
type slogLogger struct {
	logger *slog.Logger
}

func newSlogLogger(logger *slog.Logger) store.Logger {
	return &slogLogger{logger: logger}
}

func (l *slogLogger) Debug(ctx context.Context, msg string, keyvals ...any) {
	l.logger.DebugContext(ctx, msg, keyvals...)
}

func (l *slogLogger) Info(ctx context.Context, msg string, keyvals ...any) {
	l.logger.InfoContext(ctx, msg, keyvals...)
}

func (l *slogLogger) Error(ctx context.Context, msg string, keyvals ...any) {
	l.logger.ErrorContext(ctx, msg, keyvals...)
}

// LoggingObserver logs batch and lifecycle events using structured logging (slog),
// including Detached on BatchStats and IsReactor on BatchStats, DegradedStats, and PoisonBatchStats.
type LoggingObserver struct {
	logger *slog.Logger
}

// OnBatchProcessed logs execution metrics, cursor progress, lag, and handler shape flags.
//
//nolint:gocritic // hugeParam: matches Observer interface contract
func (l *LoggingObserver) OnBatchProcessed(ctx context.Context, stats consumer.BatchStats) {
	if stats.Error != nil {
		l.logger.ErrorContext(ctx, "batch processing failed",
			"handler", stats.HandlerName,
			"detached", stats.Detached,
			"is_reactor", stats.IsReactor,
			"start_tx_id", stats.StartTransactionID,
			"start_pos", stats.StartPosition,
			"last_tx_id", stats.LastTransactionID,
			"last_pos", stats.LastPosition,
			"duration", stats.Duration,
			"error", stats.Error,
		)
		return
	}

	l.logger.InfoContext(ctx, "batch processed successfully",
		"handler", stats.HandlerName,
		"detached", stats.Detached,
		"is_reactor", stats.IsReactor,
		"start_tx_id", stats.StartTransactionID,
		"start_pos", stats.StartPosition,
		"last_tx_id", stats.LastTransactionID,
		"last_pos", stats.LastPosition,
		"head_tx_id", stats.HeadTransactionID,
		"head_pos", stats.HeadPosition,
		"lag", stats.Lag,
		"events_read", stats.EventsRead,
		"events_handled", stats.EventsHandled,
		"duration", stats.Duration,
	)
}

// OnHeartbeat logs instance heartbeat health and leadership state.
func (l *LoggingObserver) OnHeartbeat(ctx context.Context, stats consumer.DaemonStats) {
	l.logger.DebugContext(ctx, "heartbeat refreshed",
		"instance_id", stats.InstanceID,
		"is_leader", stats.IsLeader,
	)
}

// OnHandlerDegraded logs non-fatal handler degradation including IsReactor.
func (l *LoggingObserver) OnHandlerDegraded(ctx context.Context, stats consumer.DegradedStats) {
	l.logger.WarnContext(ctx, "handler degraded",
		"handler", stats.HandlerName,
		"is_reactor", stats.IsReactor,
		"consecutive_failures", stats.ConsecutiveFailures,
		"first_failure_at", stats.FirstFailureAt,
		"error", stats.LastError,
	)
}

// OnPoisonBatchSkipped logs skipped poison batches or isolated reactor events including IsReactor.
func (l *LoggingObserver) OnPoisonBatchSkipped(ctx context.Context, stats consumer.PoisonBatchStats) {
	l.logger.ErrorContext(ctx, "poison batch skipped",
		"handler", stats.HandlerName,
		"is_reactor", stats.IsReactor,
		"target_tx_id", stats.TargetTransactionID,
		"target_position", stats.TargetPosition,
		"event_count", stats.EventCount,
		"error", stats.Cause,
	)
}

// OnRebalance logs handler assignment rebalances.
func (l *LoggingObserver) OnRebalance(ctx context.Context, assignments map[string]uuid.UUID) {
	l.logger.InfoContext(ctx, "rebalance assignments updated",
		"assignments_count", len(assignments),
	)
}

// OnUnregisteredHandlerAssigned logs assignments that cannot run on this instance.
func (l *LoggingObserver) OnUnregisteredHandlerAssigned(ctx context.Context, stats consumer.UnregisteredHandlerStats) {
	l.logger.WarnContext(ctx, "assigned handler is not registered on this instance; skipping",
		"instance_id", stats.InstanceID,
		"handler", stats.HandlerName,
	)
}

// MetricsObserver demonstrates an in-memory / Prometheus adapter embedding NoopObserver
// to implement only the callbacks it cares about.
type MetricsObserver struct {
	consumer.NoopObserver
}

// OnBatchProcessed emits a metrics summary line for each processed batch.
//
//nolint:gocritic // hugeParam: matches Observer interface contract
func (m *MetricsObserver) OnBatchProcessed(_ context.Context, stats consumer.BatchStats) {
	status := "success"
	if stats.Error != nil {
		status = "error"
	}

	fmt.Printf("[METRICS] %s (status=%s, detached=%t, is_reactor=%t): lag=%d, handled=%d, duration=%v\n",
		stats.HandlerName, status, stats.Detached, stats.IsReactor, stats.Lag, stats.EventsHandled, stats.Duration)
}

// OrdersSummaryProjection maintains a real SQL row count per Order stream.
type OrdersSummaryProjection struct{}

// Name returns the unique handler name.
func (p *OrdersSummaryProjection) Name() string {
	return "orders_summary"
}

// Handle upserts the order's projected event count inside tx.
func (p *OrdersSummaryProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxProjection signature
	_, err := tx.Exec(ctx, `
		INSERT INTO telemetry_orders (order_id, event_count, last_event_type, updated_at)
		VALUES ($1, 1, $2, NOW())
		ON CONFLICT (order_id) DO UPDATE
		SET event_count = telemetry_orders.event_count + 1,
			last_event_type = EXCLUDED.last_event_type,
			updated_at = NOW()
	`, event.StreamID, event.EventType)
	if err != nil {
		return fmt.Errorf("upsert telemetry_orders for %s: %w", event.StreamID, err)
	}
	return nil
}

// OrderAuditReactor reacts outside the daemon transaction to log settled order events.
type OrderAuditReactor struct {
	logger *slog.Logger
	react  func(ctx context.Context, event store.PersistedEvent) error
}

// Name returns the unique reactor name.
func (r *OrderAuditReactor) Name() string {
	return "orders_audit_reactor"
}

// React processes a settled Order event without holding a daemon database transaction.
func (r *OrderAuditReactor) React(ctx context.Context, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.Reactor signature
	if r.react != nil {
		return r.react(ctx, event)
	}
	r.logger.InfoContext(ctx, "order audit reactor handled event",
		"stream_id", event.StreamID,
		"event_type", event.EventType,
		"position", event.GlobalPosition,
	)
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

	tmpDir, err := os.MkdirTemp("", "eventsalsa-consumer-telemetry-*")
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

	if _, err := db.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS telemetry_orders (
			order_id TEXT PRIMARY KEY,
			event_count BIGINT NOT NULL,
			last_event_type TEXT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return fmt.Errorf("apply telemetry_orders schema: %w", err)
	}
	return nil
}

func newTelemetryDaemon(
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	logger *slog.Logger,
	reactor *OrderAuditReactor,
	poisonHandler consumer.PoisonHandler,
	extraObserver consumer.Observer,
) (*consumer.Daemon, error) {
	observers := []consumer.Observer{
		&LoggingObserver{logger: logger},
		&MetricsObserver{},
	}
	if extraObserver != nil {
		observers = append(observers, extraObserver)
	}
	compositeObserver, err := consumer.MultiObserver(observers...)
	if err != nil {
		return nil, fmt.Errorf("compose observers: %w", err)
	}

	registry := consumer.NewRegistry()
	if err := registry.AddTxProjection(
		&OrdersSummaryProjection{},
		consumer.OnStreamTypes("Order"),
		consumer.WithStartFromBeginning(),
	); err != nil {
		return nil, fmt.Errorf("register projection: %w", err)
	}

	reactorOpts := []consumer.RegistrationOption{
		consumer.OnStreamTypes("Order"),
		consumer.WithMaxRetries(1),
	}
	if poisonHandler != nil {
		reactorOpts = append(reactorOpts, consumer.WithPoisonHandler(poisonHandler))
	}
	if err := registry.AddReactor(reactor, reactorOpts...); err != nil {
		return nil, fmt.Errorf("register reactor: %w", err)
	}

	return consumer.New(
		db,
		eventStore,
		registry,
		consumer.WithBatchSize(100),
		consumer.WithPollInterval(50*time.Millisecond),
		consumer.WithMaxPollInterval(200*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithHeartbeatInterval(250*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
		consumer.WithLogger(newSlogLogger(logger)),
		consumer.WithObserver(compositeObserver),
	)
}

func appendOrderEvent(ctx context.Context, db *pgxpool.Pool, eventStore *storepostgres.Store, streamID, eventType string, expected store.ExpectedVersion) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback after commit returns pgx.ErrTxClosed.
		_ = tx.Rollback(ctx)
	}()

	if _, err := eventStore.Append(ctx, tx, expected, []store.Event{
		{
			StreamType:   "Order",
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      []byte(fmt.Sprintf(`{"order_id":%q}`, streamID)),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}); err != nil {
		return fmt.Errorf("append event: %w", err)
	}
	return tx.Commit(ctx)
}

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	connStr := os.Getenv("DATABASE_URL")
	if connStr == "" {
		// #nosec G101 -- local development example default DSN
		connStr = "postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable" //nolint:gosec // G101: local development example default DSN
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		return 1
	}
	defer db.Close()

	if err = bootstrapSchema(ctx, db); err != nil {
		logger.Error("failed to bootstrap schema", "error", err)
		return 1
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	poisonHandler := func(pCtx context.Context, handlerName string, events []store.PersistedEvent, cause error) error {
		logger.ErrorContext(pCtx, "poison event recorded",
			"handler", handlerName,
			"event_count", len(events),
			"error", cause,
		)
		return nil
	}

	daemon, err := newTelemetryDaemon(db, eventStore, logger, &OrderAuditReactor{logger: logger}, poisonHandler, nil)
	if err != nil {
		logger.Error("failed to construct consumer daemon", "error", err)
		return 1
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- daemon.Start(ctx)
	}()

	readyCtx, cancelReady := context.WithTimeout(ctx, 10*time.Second)
	defer cancelReady()
	if err := daemon.WaitReady(readyCtx); err != nil {
		logger.Error("daemon failed readiness", "error", err)
		stop()
		if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
			logger.Error("daemon exited with error", "error", startErr)
		}
		return 1
	}

	if err := appendOrderEvent(ctx, db, eventStore, "ord-"+uuid.New().String()[:8], "OrderPlaced", store.NoStream()); err != nil {
		logger.Error("failed to append sample order event", "error", err)
		stop()
		if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
			logger.Error("daemon exited with error", "error", startErr)
		}
		return 1
	}

	logger.Info("consumer daemon running with slog bridge and telemetry observer")
	if err := <-errCh; err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("daemon exited with error", "error", err)
		return 1
	}
	return 0
}
