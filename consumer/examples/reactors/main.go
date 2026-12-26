// Package main demonstrates DetachedProjection (with WithPartialBatchCommit),
// DetachedBatchProjection, Reactor (with WithStartFromHead, failure.Retryable,
// failure.Permanent, WithMaxRetries, and WithPoisonHandler), and TxReactor
// (atomic local SQL outbox writes inside the daemon transaction).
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
	"sync"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	consumermigrations "eventsalsa.dev/consumer/migrations"
)

const (
	orderStreamType = "Order"
	eventPlaced     = "OrderPlaced"
	eventDisputed   = "OrderDisputed"
)

// OrderPayload is the JSON payload for Order events in this example.
type OrderPayload struct {
	OrderID    string `json:"order_id"`
	WebhookURL string `json:"webhook_url,omitempty"`
	TotalCents int64  `json:"total_cents"`
}

func decodeOrder(event store.PersistedEvent) (OrderPayload, error) { //nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
	var p OrderPayload
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return OrderPayload{}, failure.Permanent(fmt.Errorf("decode %s payload: %w", event.EventType, err))
	}
	if p.OrderID == "" {
		return OrderPayload{}, failure.Permanent(fmt.Errorf("%s payload missing order_id", event.EventType))
	}
	return p, nil
}

// SearchDocument represents an indexed order document stored outside PostgreSQL.
type SearchDocument struct {
	OrderID       string
	EventType     string
	StreamVersion int64
	TotalCents    int64
}

// SearchSink abstracts an external search index (e.g., Elasticsearch or Typesense).
type SearchSink interface {
	Upsert(ctx context.Context, doc SearchDocument) error
}

// InMemorySearchSink stores documents idempotently by OrderID using StreamVersion as a guard.
type InMemorySearchSink struct {
	docs    map[string]SearchDocument
	onApply func(doc SearchDocument) error
	mu      sync.Mutex
}

// NewInMemorySearchSink creates an empty in-memory search sink.
func NewInMemorySearchSink() *InMemorySearchSink {
	return &InMemorySearchSink{docs: make(map[string]SearchDocument)}
}

// Upsert stores doc if its StreamVersion is newer than the currently indexed document.
func (s *InMemorySearchSink) Upsert(_ context.Context, doc SearchDocument) error {
	if s.onApply != nil {
		if err := s.onApply(doc); err != nil {
			return err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.docs[doc.OrderID]; ok && existing.StreamVersion >= doc.StreamVersion {
		return nil
	}
	s.docs[doc.OrderID] = doc
	return nil
}

// Docs returns a copy of indexed documents.
func (s *InMemorySearchSink) Docs() map[string]SearchDocument {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]SearchDocument, len(s.docs))
	for k, v := range s.docs {
		out[k] = v
	}
	return out
}

// SearchIndexProjection is a DetachedProjection that updates an external search sink
// with no daemon transaction held.
type SearchIndexProjection struct {
	sink SearchSink
}

// Name returns the unique handler identifier.
func (p *SearchIndexProjection) Name() string {
	return "order_search_detached"
}

// Handle decodes the event and upserts it into the external search sink.
func (p *SearchIndexProjection) Handle(ctx context.Context, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.DetachedProjection signature
	payload, err := decodeOrder(event)
	if err != nil {
		return err
	}
	return p.sink.Upsert(ctx, SearchDocument{
		OrderID:       payload.OrderID,
		EventType:     event.EventType,
		StreamVersion: event.StreamVersion,
		TotalCents:    payload.TotalCents,
	})
}

// BulkSink abstracts an external bulk analytics destination.
type BulkSink interface {
	IndexBatch(ctx context.Context, events []store.PersistedEvent) error
}

// InMemoryBulkSink deduplicates applied events by EventID.
type InMemoryBulkSink struct {
	seen       map[uuid.UUID]struct{}
	received   []store.PersistedEvent
	batchSizes []int
	mu         sync.Mutex
}

// NewInMemoryBulkSink creates an empty idempotent bulk sink.
func NewInMemoryBulkSink() *InMemoryBulkSink {
	return &InMemoryBulkSink{seen: make(map[uuid.UUID]struct{})}
}

// IndexBatch records each unseen event from events and tracks batch sizes.
func (s *InMemoryBulkSink) IndexBatch(_ context.Context, events []store.PersistedEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batchSizes = append(s.batchSizes, len(events))
	for i := range events {
		ev := events[i]
		if _, dup := s.seen[ev.EventID]; dup {
			continue
		}
		s.seen[ev.EventID] = struct{}{}
		s.received = append(s.received, ev)
	}
	return nil
}

// Snapshot returns copies of recorded events and observed batch sizes.
func (s *InMemoryBulkSink) Snapshot() (events []store.PersistedEvent, batchSizes []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]store.PersistedEvent(nil), s.received...), append([]int(nil), s.batchSizes...)
}

// AnalyticsBulkProjection is a DetachedBatchProjection that forwards event batches
// outside any daemon transaction.
type AnalyticsBulkProjection struct {
	sink BulkSink
}

// Name returns the unique handler identifier.
func (p *AnalyticsBulkProjection) Name() string {
	return "order_analytics_detached_batch"
}

// Handle sends the batch to the external bulk sink.
func (p *AnalyticsBulkProjection) Handle(ctx context.Context, events []store.PersistedEvent) error {
	return p.sink.IndexBatch(ctx, events)
}

// OrderWebhookReactor is a transaction-free Reactor that dispatches external notifications
// and classifies transient vs permanent failures with the consumer/failure package.
type OrderWebhookReactor struct {
	deliver func(ctx context.Context, event store.PersistedEvent, payload OrderPayload) error
}

// Name returns the unique reactor identifier.
func (r *OrderWebhookReactor) Name() string {
	return "order_webhook_reactor"
}

// React sends a webhook for a single settled event outside any daemon transaction.
func (r *OrderWebhookReactor) React(ctx context.Context, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.Reactor signature
	payload, err := decodeOrder(event)
	if err != nil {
		return err
	}
	if r.deliver == nil {
		slog.InfoContext(ctx, "webhook delivered", "order_id", payload.OrderID, "event_type", event.EventType)
		return nil
	}
	return r.deliver(ctx, event, payload)
}

// OrderOutboxReactor is a TxReactor that writes local SQL outbox rows atomically inside
// the daemon transaction alongside the checkpoint update.
type OrderOutboxReactor struct {
	beforeInsert func(ctx context.Context, event store.PersistedEvent) error
}

// Name returns the unique reactor identifier.
func (r *OrderOutboxReactor) Name() string {
	return "order_outbox_tx_reactor"
}

// React inserts a row into order_outbox inside tx. Implementations never commit,
// roll back, or perform network I/O inside tx.
func (r *OrderOutboxReactor) React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxReactor signature
	payload, err := decodeOrder(event)
	if err != nil {
		return err
	}
	if r.beforeInsert != nil {
		if hookErr := r.beforeInsert(ctx, event); hookErr != nil {
			return hookErr
		}
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO order_outbox (event_id, order_id, event_type, payload, created_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (event_id) DO NOTHING
	`, event.EventID, payload.OrderID, event.EventType, event.Payload)
	if err != nil {
		return fmt.Errorf("insert order_outbox for %s: %w", payload.OrderID, err)
	}
	return nil
}

// DLQRecord captures a dead-lettered event or batch sent to a PoisonHandler.
type DLQRecord struct {
	Cause       error
	HandlerName string
	Events      []store.PersistedEvent
}

func bootstrapSchema(ctx context.Context, db *pgxpool.Pool) error {
	storeDDL, err := storemigrations.SQL(nil)
	if err != nil {
		return fmt.Errorf("generate store schema: %w", err)
	}
	if _, execErr := db.Exec(ctx, storeDDL); execErr != nil {
		return fmt.Errorf("apply store schema: %w", execErr)
	}

	tmpDir, err := os.MkdirTemp("", "eventsalsa-consumer-reactors-*")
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
		CREATE TABLE IF NOT EXISTS order_outbox (
			event_id UUID PRIMARY KEY,
			order_id TEXT NOT NULL,
			event_type TEXT NOT NULL,
			payload BYTEA NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return fmt.Errorf("apply order_outbox schema: %w", err)
	}
	return nil
}

type daemonDeps struct {
	searchProj  *SearchIndexProjection
	bulkProj    *AnalyticsBulkProjection
	webhook     *OrderWebhookReactor
	outbox      *OrderOutboxReactor
	searchDLQ   consumer.PoisonHandler
	webhookDLQ  consumer.PoisonHandler
	extraOpts   []consumer.Option
	batchSize   int
	pollEvery   time.Duration
	maxPollBack time.Duration
}

func newReactorsDaemon(db *pgxpool.Pool, eventStore *storepostgres.Store, deps *daemonDeps) (*consumer.Daemon, error) {
	registry := consumer.NewRegistry()
	if err := registry.AddDetachedProjection(
		deps.searchProj,
		consumer.OnStreamTypes(orderStreamType),
		consumer.WithStartFromBeginning(),
		consumer.WithPartialBatchCommit(),
		consumer.WithPoisonHandler(deps.searchDLQ),
	); err != nil {
		return nil, fmt.Errorf("register SearchIndexProjection: %w", err)
	}

	if err := registry.AddDetachedBatchProjection(
		deps.bulkProj,
		consumer.OnStreamTypes(orderStreamType),
		consumer.WithStartFromBeginning(),
	); err != nil {
		return nil, fmt.Errorf("register AnalyticsBulkProjection: %w", err)
	}

	if err := registry.AddReactor(
		deps.webhook,
		consumer.OnStreamTypes(orderStreamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(2),
		consumer.WithPoisonHandler(deps.webhookDLQ),
	); err != nil {
		return nil, fmt.Errorf("register OrderWebhookReactor: %w", err)
	}

	if err := registry.AddTxReactor(
		deps.outbox,
		consumer.OnEventTypes(eventPlaced),
	); err != nil {
		return nil, fmt.Errorf("register OrderOutboxReactor: %w", err)
	}

	opts := make([]consumer.Option, 0, 7+len(deps.extraOpts))
	opts = append(opts,
		consumer.WithBatchSize(deps.batchSize),
		consumer.WithPollInterval(deps.pollEvery),
		consumer.WithMaxPollInterval(deps.maxPollBack),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithHeartbeatInterval(500*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
	)
	opts = append(opts, deps.extraOpts...)
	return consumer.New(db, eventStore, registry, opts...)
}

func appendOrderEvent(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *storepostgres.Store,
	expected store.ExpectedVersion,
	orderID, eventType string,
	payload OrderPayload,
) (store.AppendResult, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("marshal %s: %w", eventType, err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback after commit returns pgx.ErrTxClosed.
		_ = tx.Rollback(ctx)
	}()

	res, err := eventStore.Append(ctx, tx, expected, []store.Event{
		{
			StreamType:   orderStreamType,
			StreamID:     orderID,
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

	logDLQ := func(pCtx context.Context, handlerName string, events []store.PersistedEvent, cause error) error {
		slog.ErrorContext(pCtx, "dead-lettered event", "handler", handlerName, "count", len(events), "error", cause)
		return nil
	}

	deps := &daemonDeps{
		searchProj:  &SearchIndexProjection{sink: NewInMemorySearchSink()},
		bulkProj:    &AnalyticsBulkProjection{sink: NewInMemoryBulkSink()},
		webhook:     &OrderWebhookReactor{},
		outbox:      &OrderOutboxReactor{},
		searchDLQ:   logDLQ,
		webhookDLQ:  logDLQ,
		batchSize:   50,
		pollEvery:   50 * time.Millisecond,
		maxPollBack: 250 * time.Millisecond,
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	daemon, err := newReactorsDaemon(db, eventStore, deps)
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
	if _, err := appendOrderEvent(ctx, db, eventStore, store.NoStream(), orderID, eventPlaced, OrderPayload{
		OrderID:    orderID,
		TotalCents: 7500,
	}); err != nil {
		slog.Error("append sample OrderPlaced failed", "error", err)
		stop()
		if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
			slog.Error("daemon exited with error", "error", startErr)
		}
		return 1
	}

	slog.Info("detached projections and reactors running; press Ctrl+C to stop", "order_id", orderID)
	if err := <-errCh; err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("daemon exited with error", "error", err)
		return 1
	}
	return 0
}
