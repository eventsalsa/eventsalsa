// Package main demonstrates how to use the Observer interface to instrument
// eventsalsa/consumer with structured logging and metrics adapters.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

// LoggingObserver logs batch and lifecycle events using structured logging (slog).
type LoggingObserver struct {
	logger *slog.Logger
}

//nolint:gocritic // hugeParam: matches Observer interface contract
func (l *LoggingObserver) OnBatchProcessed(ctx context.Context, stats consumer.BatchStats) {
	if stats.Error != nil {
		l.logger.ErrorContext(ctx, "batch processing failed",
			"handler", stats.HandlerName,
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

func (l *LoggingObserver) OnHeartbeat(ctx context.Context, stats consumer.DaemonStats) {
	l.logger.DebugContext(ctx, "heartbeat refreshed",
		"instance_id", stats.InstanceID,
		"is_leader", stats.IsLeader,
	)
}

func (l *LoggingObserver) OnHandlerDegraded(ctx context.Context, stats consumer.DegradedStats) {
	l.logger.WarnContext(ctx, "handler degraded",
		"handler", stats.HandlerName,
		"consecutive_failures", stats.ConsecutiveFailures,
		"first_failure_at", stats.FirstFailureAt,
		"error", stats.LastError,
	)
}

func (l *LoggingObserver) OnPoisonBatchSkipped(ctx context.Context, stats consumer.PoisonBatchStats) {
	l.logger.ErrorContext(ctx, "poison batch skipped",
		"handler", stats.HandlerName,
		"target_tx_id", stats.TargetTransactionID,
		"target_position", stats.TargetPosition,
		"event_count", stats.EventCount,
		"error", stats.Cause,
	)
}

func (l *LoggingObserver) OnRebalance(ctx context.Context, assignments map[string]uuid.UUID) {
	l.logger.InfoContext(ctx, "rebalance assignments updated",
		"assignments_count", len(assignments),
	)
}

func (l *LoggingObserver) OnUnregisteredHandlerAssigned(ctx context.Context, stats consumer.UnregisteredHandlerStats) {
	l.logger.WarnContext(ctx, "assigned handler is not registered on this instance; skipping",
		"instance_id", stats.InstanceID,
		"handler", stats.HandlerName,
	)
}

// MetricsObserver demonstrates an in-memory / Prometheus adapter embedding NoopObserver
// to implement only the methods it cares about.
type MetricsObserver struct {
	consumer.NoopObserver
}

//nolint:gocritic // hugeParam: matches Observer interface contract
func (m *MetricsObserver) OnBatchProcessed(_ context.Context, stats consumer.BatchStats) {
	status := "success"
	if stats.Error != nil {
		status = "error"
	}

	// Example metrics emission (e.g. prometheus / otel):
	// batchDurationHistogram.WithLabelValues(stats.HandlerName, status).Observe(stats.Duration.Seconds())
	// lagGauge.WithLabelValues(stats.HandlerName).Set(float64(stats.Lag))
	// checkpointPositionGauge.WithLabelValues(stats.HandlerName).Set(float64(stats.LastPosition))
	// eventsHandledCounter.WithLabelValues(stats.HandlerName).Add(float64(stats.EventsHandled))
	_ = status
	fmt.Printf("[METRICS] %s batch: lag=%d, handled=%d, duration=%v\n",
		stats.HandlerName, stats.Lag, stats.EventsHandled, stats.Duration)
}

type ExampleProjection struct{}

func (p *ExampleProjection) Name() string {
	return "orders_summary"
}

func (p *ExampleProjection) Handle(_ context.Context, _ pgx.Tx, _ store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxProjection signature
	return nil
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
		connStr = "postgres://postgres:postgres@localhost:5432/eventsalsa_test?sslmode=disable" //nolint:gosec // G101: local development example default DSN
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		return 1
	}
	defer db.Close()

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	// Combine structured logging and metrics using MultiObserver
	loggingObs := &LoggingObserver{logger: slog.Default()}
	metricsObs := &MetricsObserver{}
	compositeObserver, err := consumer.MultiObserver(loggingObs, metricsObs)
	if err != nil {
		slog.Error("failed to compose observers", "error", err)
		return 1
	}

	registry := consumer.NewRegistry()
	if regErr := registry.Add(&ExampleProjection{}, consumer.OnStreamTypes("Order")); regErr != nil {
		slog.Error("failed to register handler", "error", regErr)
		return 1
	}

	daemon, err := consumer.New(
		db,
		eventStore,
		registry,
		consumer.WithBatchSize(100),
		consumer.WithPollInterval(500*time.Millisecond),
		consumer.WithObserver(compositeObserver),
	)
	if err != nil {
		slog.Error("failed to construct consumer daemon", "error", err)
		return 1
	}

	slog.Info("starting consumer daemon with telemetry observer...")
	if err := daemon.Start(ctx); err != nil {
		slog.Error("daemon exited with error", "error", err)
		return 1
	}
	return 0
}
