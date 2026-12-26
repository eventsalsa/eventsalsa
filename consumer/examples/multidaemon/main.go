// Package main demonstrates running multiple schema-isolated consumer daemons
// in a single process using errgroup, LeaderStrategyLease, DispatcherStrategyNotify
// paired with storepostgres.WithNotifyChannel, and OnEventTypes filtering.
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
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
)

// DomainConfig holds schema-qualified store, consumer, and notify settings for one domain daemon.
type DomainConfig struct {
	Schema           string
	NotifyChannel    string
	EventsTable      string
	StreamHeadsTable string
	InstancesTable   string
	AssignmentsTable string
	CheckpointsTable string
	LeasesTable      string
	ReadModelTable   string
	HandlerName      string
	EventType        string
}

func domainConfig(schema, notifyChannel, handlerName, eventType string) *DomainConfig {
	return &DomainConfig{
		Schema:           schema,
		NotifyChannel:    notifyChannel,
		EventsTable:      schema + ".events",
		StreamHeadsTable: schema + ".stream_heads",
		InstancesTable:   schema + ".consumer_instances",
		AssignmentsTable: schema + ".consumer_assignments",
		CheckpointsTable: schema + ".consumer_checkpoints",
		LeasesTable:      schema + ".consumer_leader_leases",
		ReadModelTable:   schema + ".processed_events",
		HandlerName:      handlerName,
		EventType:        eventType,
	}
}

func validateDomainConfig(cfg *DomainConfig) error {
	if cfg == nil {
		return errors.New("domain config must not be nil")
	}
	if strings.TrimSpace(cfg.Schema) == "" {
		return errors.New("domain schema must not be empty")
	}
	if strings.TrimSpace(cfg.NotifyChannel) == "" {
		return errors.New("domain notify channel must not be empty")
	}
	if strings.TrimSpace(cfg.HandlerName) == "" {
		return errors.New("domain handler name must not be empty")
	}
	if strings.TrimSpace(cfg.EventType) == "" {
		return errors.New("domain event type must not be empty")
	}
	return nil
}

// DomainProjection writes matched event IDs into the domain's isolated read-model table.
type DomainProjection struct {
	name           string
	readModelTable string
}

// Name returns the unique handler identifier within its domain consumer namespace.
func (p *DomainProjection) Name() string {
	return p.name
}

// Handle persists the matched event ID inside tx.
func (p *DomainProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxProjection signature
	//nolint:gosec // G201: table identifier originates from static DomainConfig schema constants
	query := fmt.Sprintf(`
		INSERT INTO %s (event_id, stream_id, event_type, global_position, created_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (event_id) DO NOTHING
	`, p.readModelTable)
	if _, err := tx.Exec(ctx, query, event.EventID, event.StreamID, event.EventType, event.GlobalPosition); err != nil {
		return fmt.Errorf("upsert %s: %w", p.readModelTable, err)
	}
	return nil
}

func bootstrapDomainSchema(ctx context.Context, db *pgxpool.Pool, cfg *DomainConfig) error {
	if err := validateDomainConfig(cfg); err != nil {
		return err
	}

	storeDDL, err := storemigrations.SQL(&storemigrations.Config{
		EventsTable:      cfg.EventsTable,
		StreamHeadsTable: cfg.StreamHeadsTable,
	})
	if err != nil {
		return fmt.Errorf("generate %s store schema: %w", cfg.Schema, err)
	}
	if _, execErr := db.Exec(ctx, storeDDL); execErr != nil {
		return fmt.Errorf("apply %s store schema: %w", cfg.Schema, execErr)
	}

	tmpDir, err := os.MkdirTemp("", "eventsalsa-consumer-multidaemon-*")
	if err != nil {
		return fmt.Errorf("create temp migration dir: %w", err)
	}
	defer func() {
		//nolint:errcheck // Best-effort cleanup of temp migration directory.
		_ = os.RemoveAll(tmpDir)
	}()

	migCfg := &consumermigrations.Config{
		OutputFolder:      tmpDir,
		OutputFilename:    cfg.Schema + "_consumer.sql",
		InstancesTable:    cfg.InstancesTable,
		AssignmentsTable:  cfg.AssignmentsTable,
		CheckpointsTable:  cfg.CheckpointsTable,
		LeaderLeasesTable: cfg.LeasesTable,
	}
	if genErr := consumermigrations.GeneratePostgres(migCfg); genErr != nil {
		return fmt.Errorf("generate %s consumer schema: %w", cfg.Schema, genErr)
	}
	consumerDDL, err := os.ReadFile(filepath.Join(tmpDir, migCfg.OutputFilename)) //nolint:gosec // G304: path built from os.MkdirTemp and domain schema name
	if err != nil {
		return fmt.Errorf("read %s consumer schema: %w", cfg.Schema, err)
	}
	if _, err := db.Exec(ctx, string(consumerDDL)); err != nil {
		return fmt.Errorf("apply %s consumer schema: %w", cfg.Schema, err)
	}

	//nolint:gosec // G201: table identifier originates from static DomainConfig schema constants
	readModelDDL := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
			event_id UUID PRIMARY KEY,
			stream_id TEXT NOT NULL,
			event_type TEXT NOT NULL,
			global_position BIGINT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`, cfg.ReadModelTable)
	if _, err := db.Exec(ctx, readModelDDL); err != nil {
		return fmt.Errorf("apply %s read-model schema: %w", cfg.Schema, err)
	}
	return nil
}

func newDomainRuntime(db *pgxpool.Pool, connStr string, cfg *DomainConfig) (*storepostgres.Store, *consumer.Daemon, error) {
	if err := validateDomainConfig(cfg); err != nil {
		return nil, nil, err
	}

	eventStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable(cfg.EventsTable),
		storepostgres.WithStreamHeadsTable(cfg.StreamHeadsTable),
		storepostgres.WithNotifyChannel(cfg.NotifyChannel),
	))

	registry := consumer.NewRegistry()
	if err := registry.AddTxProjection(
		&DomainProjection{name: cfg.HandlerName, readModelTable: cfg.ReadModelTable},
		consumer.OnEventTypes(cfg.EventType),
		consumer.WithStartFromBeginning(),
	); err != nil {
		return nil, nil, fmt.Errorf("register %s projection: %w", cfg.HandlerName, err)
	}

	daemon, err := consumer.New(
		db,
		eventStore,
		registry,
		consumer.WithDispatcherStrategy(consumer.DispatcherStrategyNotify),
		consumer.WithNotifyConnectionString(connStr),
		consumer.WithNotifyChannel(cfg.NotifyChannel),
		consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
		consumer.WithInstancesTable(cfg.InstancesTable),
		consumer.WithAssignmentsTable(cfg.AssignmentsTable),
		consumer.WithCheckpointsTable(cfg.CheckpointsTable),
		consumer.WithLeaderLeasesTable(cfg.LeasesTable),
		consumer.WithBatchSize(50),
		consumer.WithPollInterval(2*time.Second),
		consumer.WithMaxPollInterval(5*time.Second),
		consumer.WithHeartbeatInterval(250*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
		consumer.WithShutdownTimeout(5*time.Second),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("construct %s daemon: %w", cfg.Schema, err)
	}
	return eventStore, daemon, nil
}

func appendDomainEvent(ctx context.Context, db *pgxpool.Pool, eventStore *storepostgres.Store, streamType, streamID, eventType string) error {
	payload, err := json.Marshal(map[string]string{"stream_id": streamID, "event_type": eventType})
	if err != nil {
		return err
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		//nolint:errcheck // Rollback after commit returns pgx.ErrTxClosed.
		_ = tx.Rollback(ctx)
	}()

	if _, err := eventStore.Append(ctx, tx, store.NoStream(), []store.Event{
		{
			StreamType:   streamType,
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func main() {
	os.Exit(run())
}

func waitForGroup(stop context.CancelFunc, g *errgroup.Group) {
	stop()
	if waitErr := g.Wait(); waitErr != nil && !errors.Is(waitErr, context.Canceled) {
		slog.Error("daemon shutdown error", "error", waitErr)
	}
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

	orderingCfg := domainConfig("ordering", "ordering_events", "ordering_summary", "OrderPlaced")
	paymentsCfg := domainConfig("payments", "payments_events", "payments_summary", "PaymentCaptured")

	for _, cfg := range []*DomainConfig{orderingCfg, paymentsCfg} {
		if bootErr := bootstrapDomainSchema(ctx, db, cfg); bootErr != nil {
			slog.Error("bootstrap domain schema failed", "schema", cfg.Schema, "error", bootErr)
			return 1
		}
	}

	orderingStore, orderingDaemon, err := newDomainRuntime(db, connStr, orderingCfg)
	if err != nil {
		slog.Error("construct ordering runtime failed", "error", err)
		return 1
	}
	paymentsStore, paymentsDaemon, err := newDomainRuntime(db, connStr, paymentsCfg)
	if err != nil {
		slog.Error("construct payments runtime failed", "error", err)
		return 1
	}

	g, gCtx := errgroup.WithContext(ctx)
	for _, d := range []*consumer.Daemon{orderingDaemon, paymentsDaemon} {
		g.Go(func() error {
			return d.Start(gCtx)
		})
	}

	readyCtx, cancelReady := context.WithTimeout(gCtx, 10*time.Second)
	defer cancelReady()
	for _, d := range []*consumer.Daemon{orderingDaemon, paymentsDaemon} {
		if err := d.WaitReady(readyCtx); err != nil {
			slog.Error("daemon failed readiness", "error", err)
			waitForGroup(stop, g)
			return 1
		}
	}

	if err := appendDomainEvent(ctx, db, orderingStore, "Order", uuid.New().String(), "OrderPlaced"); err != nil {
		slog.Error("append ordering event failed", "error", err)
		waitForGroup(stop, g)
		return 1
	}
	if err := appendDomainEvent(ctx, db, paymentsStore, "Payment", uuid.New().String(), "PaymentCaptured"); err != nil {
		slog.Error("append payments event failed", "error", err)
		waitForGroup(stop, g)
		return 1
	}

	slog.Info("multi-daemon worker running with lease election and LISTEN/NOTIFY; press Ctrl+C to stop")
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("multi-daemon worker exited with error", "error", err)
		return 1
	}
	return 0
}
