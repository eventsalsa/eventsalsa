//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func TestMain(m *testing.M) {
	ctx := context.Background()

	if os.Getenv("TESTCONTAINERS") == "false" {
		os.Exit(m.Run())
	}

	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("eventsalsa_consumer_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start postgres testcontainer: %v\n", err)
		os.Exit(1)
	}

	host, err := pgContainer.Host(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to get postgres container host: %v\n", err)
		_ = pgContainer.Terminate(ctx)
		os.Exit(1)
	}

	port, err := pgContainer.MappedPort(ctx, "5432/tcp")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to get postgres container port: %v\n", err)
		_ = pgContainer.Terminate(ctx)
		os.Exit(1)
	}

	_ = os.Setenv("POSTGRES_HOST", host)
	_ = os.Setenv("POSTGRES_PORT", port.Port())
	_ = os.Setenv("POSTGRES_USER", "postgres")
	_ = os.Setenv("POSTGRES_PASSWORD", "postgres")
	_ = os.Setenv("POSTGRES_DB", "eventsalsa_consumer_test")

	code := m.Run()

	if err := pgContainer.Terminate(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "failed to terminate postgres testcontainer: %v\n", err)
	}

	os.Exit(code)
}

const (
	testWaitInterval        = 50 * time.Millisecond
	defaultWaitTimeout      = 12 * time.Second
	consumerShutdownTimeout = 10 * time.Second
)

type testEventBatch struct {
	StreamType string
	StreamID   string
	Count      int
}

type controlledAppend struct {
	tx     pgx.Tx
	events []store.PersistedEvent
}

type failurePlan struct {
	err       error
	remaining int
}

type testProjection struct {
	name          string
	instanceLabel string
	streamTypes   []string
	handleErr     error

	mu              sync.Mutex
	processedEvents []store.PersistedEvent
	attempts        map[int64]int
	failures        map[int64]failurePlan
}

type testProjectionEventRow struct {
	ProjectionName string
	GlobalPosition int64
	StreamType     string
	StreamID       string
	EventType      string
	HandledBy      string
	AttemptNo      int
}

type testConsumerHarness struct {
	label       string
	daemon      *consumerpkg.Daemon
	cancel      context.CancelFunc
	done        chan struct{}
	result      error
	exitChecked bool
	stopOnce    sync.Once
}

func openTestDB(t testing.TB) *pgxpool.Pool {
	t.Helper()

	return openTestDBWithMaxConns(t, 8)
}

func openTestDBWithMaxConns(t testing.TB, maxConns int32) *pgxpool.Pool {
	t.Helper()

	return openTestDBWithAppName(t, maxConns, "")
}

func openTestDBWithAppName(t testing.TB, maxConns int32, appName string) *pgxpool.Pool {
	t.Helper()

	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		host = "localhost"
	}

	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		port = "5432"
	}

	user := os.Getenv("POSTGRES_USER")
	if user == "" {
		user = "postgres"
	}

	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		password = "postgres"
	}

	dbName := os.Getenv("POSTGRES_DB")
	if dbName == "" {
		dbName = "eventsalsa_consumer_test"
	}

	connStr := fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=disable",
		user,
		password,
		host,
		port,
		dbName,
	)

	ctx := context.Background()
	config, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		t.Fatalf("parse test db config: %v", err)
	}

	config.MaxConns = maxConns
	if appName != "" {
		config.ConnConfig.RuntimeParams["application_name"] = appName
	}

	if os.Getenv("PGX_TEST_SIMPLE_PROTOCOL") == "true" {
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	switch os.Getenv("PGX_TEST_QUERY_EXEC_MODE") {
	case "cache_statement":
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	case "cache_describe":
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	case "describe_exec":
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	case "exec":
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	case "simple_protocol":
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}

	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("connect to test db: %v", err)
	}

	pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
	defer pingCancel()

	if err := db.Ping(pingCtx); err != nil {
		db.Close()
		t.Fatalf("ping test db: %v", err)
	}

	return db
}

func setupSchema(t testing.TB, db *pgxpool.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := db.Exec(ctx, `
DROP TABLE IF EXISTS test_projection_events CASCADE;
DROP TABLE IF EXISTS consumer_leader_leases CASCADE;
DROP TABLE IF EXISTS consumer_checkpoints CASCADE;
DROP TABLE IF EXISTS consumer_assignments CASCADE;
DROP TABLE IF EXISTS consumer_instances CASCADE;
DROP TABLE IF EXISTS stream_heads CASCADE;
DROP TABLE IF EXISTS events CASCADE;
`)
	if err != nil {
		t.Fatalf("drop existing schema: %v", err)
	}

	tmpDir := t.TempDir()
	storeSQL := generateStoreSQL(t, tmpDir)

	if _, err := db.Exec(ctx, string(storeSQL)); err != nil {
		t.Fatalf("execute store migration: %v", err)
	}

	consumerSQL := generateConsumerSQL(t, tmpDir)

	if _, err := db.Exec(ctx, string(consumerSQL)); err != nil {
		t.Fatalf("execute consumer migration: %v", err)
	}

	_, err = db.Exec(ctx, `
CREATE TABLE test_projection_events (
seq BIGSERIAL NOT NULL,
projection_name TEXT NOT NULL,
global_position BIGINT NOT NULL,
stream_type TEXT NOT NULL,
stream_id TEXT NOT NULL,
event_type TEXT NOT NULL,
handled_by TEXT NOT NULL,
attempt_no INT NOT NULL,
created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
PRIMARY KEY (projection_name, global_position)
)
`)
	if err != nil {
		t.Fatalf("create test read model table: %v", err)
	}
}

func cleanupTables(t testing.TB, db *pgxpool.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := db.Exec(ctx, `
TRUNCATE TABLE
test_projection_events,
consumer_leader_leases,
consumer_checkpoints,
consumer_assignments,
consumer_instances,
stream_heads,
events
RESTART IDENTITY CASCADE
`); err != nil {
		t.Fatalf("cleanup tables: %v", err)
	}
}

func appendTestEvents(t testing.TB, db *pgxpool.Pool, eventStore *storepostgres.Store, count int, streamType string) []store.PersistedEvent {
	t.Helper()

	return appendTestEventBatches(t, db, eventStore, testEventBatch{
		StreamType: streamType,
		Count:      count,
	})
}

func appendTestEventBatches(t testing.TB, db *pgxpool.Pool, eventStore *storepostgres.Store, batches ...testEventBatch) []store.PersistedEvent {
	t.Helper()

	ctx := context.Background()
	appended := make([]store.PersistedEvent, 0)

	for _, batch := range batches {
		if batch.Count <= 0 {
			continue
		}

		streamID := batch.StreamID
		if streamID == "" {
			streamID = uuid.New().String()
		}

		events := make([]store.Event, 0, batch.Count)
		for idx := range batch.Count {
			events = append(events, store.Event{
				StreamType:   batch.StreamType,
				StreamID:     streamID,
				EventID:      uuid.New(),
				EventType:    fmt.Sprintf("%s.event.%d", batch.StreamType, idx+1),
				EventVersion: 1,
				Payload:      []byte(fmt.Sprintf(`{"stream_type":%q,"event_number":%d}`, batch.StreamType, idx+1)),
				Metadata:     []byte(`{}`),
				CreatedAt:    time.Now().UTC(),
			})
		}

		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatalf("begin append transaction: %v", err)
		}

		result, err := eventStore.Append(ctx, tx, store.NoStream(), events)
		if err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("append test events: %v", err)
		}

		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit append transaction: %v", err)
		}

		appended = append(appended, result.Events...)
	}

	sort.Slice(appended, func(i, j int) bool {
		return appended[i].GlobalPosition < appended[j].GlobalPosition
	})

	return appended
}

func beginControlledAppend(t testing.TB, db *pgxpool.Pool, eventStore *storepostgres.Store, batch testEventBatch) *controlledAppend {
	t.Helper()

	ctx := context.Background()
	streamID := batch.StreamID
	if streamID == "" {
		streamID = uuid.New().String()
	}

	events := make([]store.Event, 0, batch.Count)
	for idx := range batch.Count {
		events = append(events, store.Event{
			StreamType:   batch.StreamType,
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    fmt.Sprintf("%s.event.%d", batch.StreamType, idx+1),
			EventVersion: 1,
			Payload:      []byte(fmt.Sprintf(`{"stream_type":%q,"event_number":%d}`, batch.StreamType, idx+1)),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now().UTC(),
		})
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin controlled append transaction: %v", err)
	}

	result, err := eventStore.Append(ctx, tx, store.NoStream(), events)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("controlled append: %v", err)
	}

	return &controlledAppend{
		tx:     tx,
		events: append([]store.PersistedEvent(nil), result.Events...),
	}
}

func (c *controlledAppend) Commit(t testing.TB) {
	t.Helper()

	if err := c.tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit controlled append transaction: %v", err)
	}
}

func (c *controlledAppend) Rollback(t testing.TB) {
	t.Helper()

	if err := c.tx.Rollback(context.Background()); err != nil {
		t.Fatalf("rollback controlled append transaction: %v", err)
	}
}

func waitFor(t testing.TB, timeout time.Duration, condition func() bool, msg string) {
	t.Helper()

	waitForErr(t, timeout, func() error {
		if condition() {
			return nil
		}
		return errors.New(msg)
	})
}

func waitForErr(t testing.TB, timeout time.Duration, fn func() error) {
	t.Helper()

	if timeout <= 0 {
		timeout = defaultWaitTimeout
	}

	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		lastErr = fn()
		if lastErr == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s: %v", timeout, lastErr)
		}
		time.Sleep(testWaitInterval)
	}
}

func newTestProjection(name, instanceLabel string, streamTypes []string) *testProjection {
	return &testProjection{
		name:          name,
		instanceLabel: instanceLabel,
		streamTypes:   append([]string(nil), streamTypes...),
		attempts:      make(map[int64]int),
		failures:      make(map[int64]failurePlan),
	}
}

func (c *testProjection) Name() string {
	return c.name
}

func (c *testProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	c.mu.Lock()
	c.attempts[event.GlobalPosition]++
	attemptNo := c.attempts[event.GlobalPosition]
	handleErr := c.handleErr
	plan, shouldFail := c.failures[event.GlobalPosition]
	if shouldFail {
		if plan.remaining > 0 {
			plan.remaining--
		}
		if plan.remaining == 0 {
			delete(c.failures, event.GlobalPosition)
		} else {
			c.failures[event.GlobalPosition] = plan
		}
	}
	c.mu.Unlock()

	if handleErr != nil {
		return handleErr
	}

	if shouldFail {
		return plan.err
	}

	_, err := tx.Exec(ctx, `
INSERT INTO test_projection_events (
projection_name,
global_position,
stream_type,
stream_id,
event_type,
handled_by,
attempt_no
) VALUES ($1, $2, $3, $4, $5, $6, $7)
`, c.name, event.GlobalPosition, event.StreamType, event.StreamID, event.EventType, c.instanceLabel, attemptNo)
	if err != nil {
		return fmt.Errorf("insert test projection row: %w", err)
	}

	c.mu.Lock()
	c.processedEvents = append(c.processedEvents, event)
	c.mu.Unlock()

	return nil
}

func (c *testProjection) FailTimes(position int64, attempts int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.failures[position] = failurePlan{err: err, remaining: attempts}
}

func (c *testProjection) FailUntilCleared(position int64, err error) {
	c.FailTimes(position, -1, err)
}

func (c *testProjection) ClearFailure(position int64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.failures, position)
}

func (c *testProjection) AttemptCount(position int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.attempts[position]
}

func (c *testProjection) ProcessedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.processedEvents)
}

func startTestConsumer(t *testing.T, label string, projections []*testProjection, opts ...consumerpkg.Option) *testConsumerHarness {
	t.Helper()

	registry := consumerpkg.NewRegistry()
	for _, p := range projections {
		var err error
		if len(p.streamTypes) > 0 {
			err = registry.AddTxProjection(p, consumerpkg.OnStreamTypes(p.streamTypes...))
		} else {
			err = registry.AddTxProjection(p)
		}
		if err != nil {
			t.Fatalf("register projection %s: %v", p.Name(), err)
		}
	}

	return startTestConsumerFromRegistry(t, label, registry, 8, opts...)
}

func startTestConsumerFromRegistry(
	t *testing.T,
	label string,
	registry *consumerpkg.Registry,
	maxConns int32,
	opts ...consumerpkg.Option,
) *testConsumerHarness {
	t.Helper()

	db := openTestDBWithMaxConns(t, maxConns)
	t.Cleanup(func() {
		db.Close()
	})

	return startTestConsumerWithPool(t, label, db, registry, opts...)
}

// startTestConsumerWithProjections starts a daemon from already-built
// projections, which is how custom (non-testProjection) handlers are wired.
func startTestConsumerWithProjections(
	t *testing.T,
	label string,
	projections []consumerpkg.TxProjection,
	opts ...consumerpkg.Option,
) *testConsumerHarness {
	t.Helper()

	return startTestConsumerWithTables(t, label, projections, consumerpostgres.DefaultInstancesTable, opts...)
}

// startTestConsumerWithTables is startTestConsumerWithProjections with a
// configurable instances table, for schema-qualified configurations.
func startTestConsumerWithTables(
	t *testing.T,
	label string,
	projections []consumerpkg.TxProjection,
	instancesTable string,
	opts ...consumerpkg.Option,
) *testConsumerHarness {
	t.Helper()

	db := openTestDBWithMaxConns(t, 8)
	t.Cleanup(func() {
		db.Close()
	})

	// FromHandlers takes ...any, so a []Projection slice cannot be spread into it.
	handlers := make([]any, 0, len(projections))
	for _, projection := range projections {
		handlers = append(handlers, projection)
	}

	return startTestConsumerWithPoolAndTable(t, label, db, consumerpkg.FromHandlers(handlers...), instancesTable, opts...)
}

func startTestConsumerWithPool(
	t *testing.T,
	label string,
	pool consumerpkg.PgxPool,
	registry *consumerpkg.Registry,
	opts ...consumerpkg.Option,
) *testConsumerHarness {
	t.Helper()

	return startTestConsumerWithPoolAndTable(t, label, pool, registry, consumerpostgres.DefaultInstancesTable, opts...)
}

func startTestConsumerWithPoolAndTable(
	t *testing.T,
	label string,
	pool consumerpkg.PgxPool,
	registry *consumerpkg.Registry,
	instancesTable string,
	opts ...consumerpkg.Option,
) *testConsumerHarness {
	t.Helper()

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	daemon := consumerpkg.New(pool, eventStore, registry, opts...)
	ctx, cancel := context.WithCancel(context.Background())
	harness := &testConsumerHarness{
		label:  label,
		daemon: daemon,
		cancel: cancel,
		done:   make(chan struct{}),
	}

	go func() {
		harness.result = daemon.Start(ctx)
		close(harness.done)
	}()

	t.Cleanup(func() {
		harness.stop(t)
	})

	waitForErr(t, defaultWaitTimeout, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		var count int
		err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE instance_id = $1`, instancesTable), pgUUID(daemon.ID())).Scan(&count)
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("consumer %s not registered yet", label)
		}
		return nil
	})

	return harness
}

func (h *testConsumerHarness) stop(tb testing.TB) {
	tb.Helper()

	h.stopOnce.Do(func() {
		h.daemon.Stop()
		h.cancel()

		select {
		case <-h.done:
			if h.result != nil && !h.exitChecked &&
				!errors.Is(h.result, context.Canceled) &&
				!errors.Is(h.result, consumerpostgres.ErrInstanceRegistrationMissing) {
				tb.Fatalf("consumer %s stopped with error: %v", h.label, h.result)
			}
		case <-time.After(consumerShutdownTimeout):
			tb.Fatalf("timeout waiting for consumer %s to stop", h.label)
		}
	})
}

// awaitExit waits for the daemon to return on its own and hands back the error,
// so tests can assert fatal shutdown paths.
func (h *testConsumerHarness) awaitExit(tb testing.TB, timeout time.Duration) error {
	tb.Helper()

	h.exitChecked = true

	select {
	case <-h.done:
		return h.result
	case <-time.After(timeout):
		tb.Fatalf("timeout waiting for consumer %s to exit", h.label)
		return nil
	}
}

func defaultConsumerOptions() []consumerpkg.Option {
	return []consumerpkg.Option{
		consumerpkg.WithBatchSize(50),
		consumerpkg.WithPollInterval(50 * time.Millisecond),
		consumerpkg.WithMaxPollInterval(200 * time.Millisecond),
		consumerpkg.WithDispatcherInterval(50 * time.Millisecond),
		consumerpkg.WithHeartbeatInterval(100 * time.Millisecond),
		consumerpkg.WithHeartbeatTimeout(500 * time.Millisecond),
		consumerpkg.WithRebalanceInterval(200 * time.Millisecond),
		consumerpkg.WithBatchPause(10 * time.Millisecond),
	}
}

func cursorOf(events []store.PersistedEvent) store.Cursor {
	if len(events) == 0 {
		return store.Cursor{}
	}
	last := events[len(events)-1]
	return store.Cursor{
		TransactionID:  last.TransactionID,
		GlobalPosition: last.GlobalPosition,
	}
}

func cursorOfEvent(event store.PersistedEvent) store.Cursor {
	return store.Cursor{
		TransactionID:  event.TransactionID,
		GlobalPosition: event.GlobalPosition,
	}
}

func latestHead(t testing.TB, db *pgxpool.Pool, eventStore *storepostgres.Store) store.Cursor {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	tx, err := db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatalf("begin latest head tx: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	head, err := eventStore.GetHead(ctx, tx)
	if err != nil {
		t.Fatalf("get settled head: %v", err)
	}

	return head
}

func getCheckpoint(t testing.TB, db *pgxpool.Pool, projectionName string) store.Cursor {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cursor, err := consumerpostgres.GetCheckpoint(ctx, db, consumerpostgres.DefaultCheckpointsTable, projectionName)
	if err != nil {
		t.Fatalf("get checkpoint for %s: %v", projectionName, err)
	}

	return cursor
}

func seedCheckpoint(t testing.TB, db *pgxpool.Pool, projectionName string, cursor store.Cursor) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin seed checkpoint tx: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := consumerpostgres.SaveCheckpoint(ctx, tx, consumerpostgres.DefaultCheckpointsTable, projectionName, cursor); err != nil {
		t.Fatalf("seed checkpoint for %s: %v", projectionName, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit seed checkpoint for %s: %v", projectionName, err)
	}
}

func getAssignments(t testing.TB, db *pgxpool.Pool) []consumerpostgres.HandlerAssignment {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	assignments, err := consumerpostgres.GetAssignments(ctx, db, consumerpostgres.DefaultAssignmentsTable)
	if err != nil {
		t.Fatalf("get assignments: %v", err)
	}

	return assignments
}

func assignedProjectionCounts(assignments []consumerpostgres.HandlerAssignment) map[uuid.UUID]int {
	counts := make(map[uuid.UUID]int)
	for _, assignment := range assignments {
		if assignment.Assigned {
			counts[assignment.InstanceID]++
		}
	}
	return counts
}

func getHandledRows(t testing.TB, db *pgxpool.Pool, projectionName string) []testProjectionEventRow {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	rows, err := db.Query(ctx, `
SELECT projection_name, global_position, stream_type, stream_id, event_type, handled_by, attempt_no
FROM test_projection_events
WHERE projection_name = $1
ORDER BY global_position ASC
`, projectionName)
	if err != nil {
		t.Fatalf("query handled rows for %s: %v", projectionName, err)
	}
	defer rows.Close()

	result := make([]testProjectionEventRow, 0)
	for rows.Next() {
		var row testProjectionEventRow
		if err := rows.Scan(
			&row.ProjectionName,
			&row.GlobalPosition,
			&row.StreamType,
			&row.StreamID,
			&row.EventType,
			&row.HandledBy,
			&row.AttemptNo,
		); err != nil {
			t.Fatalf("scan handled row for %s: %v", projectionName, err)
		}
		result = append(result, row)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("iterate handled rows for %s: %v", projectionName, err)
	}

	return result
}

func getHandledPositionsInOrder(t testing.TB, db *pgxpool.Pool, projectionName string) []int64 {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	rows, err := db.Query(ctx, `
SELECT global_position
FROM test_projection_events
WHERE projection_name = $1
ORDER BY seq ASC
`, projectionName)
	if err != nil {
		t.Fatalf("query ordered handled positions for %s: %v", projectionName, err)
	}
	defer rows.Close()

	positions := make([]int64, 0)
	for rows.Next() {
		var pos int64
		if err := rows.Scan(&pos); err != nil {
			t.Fatalf("scan handled position for %s: %v", projectionName, err)
		}
		positions = append(positions, pos)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate ordered handled positions for %s: %v", projectionName, err)
	}

	return positions
}

func handledByAfter(t testing.TB, db *pgxpool.Pool, cutoff int64) []string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	rows, err := db.Query(ctx, `
SELECT DISTINCT handled_by
FROM test_projection_events
WHERE global_position > $1
ORDER BY handled_by ASC
`, cutoff)
	if err != nil {
		t.Fatalf("query handled_by after %d: %v", cutoff, err)
	}
	defer rows.Close()

	labels := make([]string, 0)
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			t.Fatalf("scan handled_by label: %v", err)
		}
		labels = append(labels, label)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("iterate handled_by labels: %v", err)
	}

	return labels
}

func countInstanceRows(t testing.TB, db *pgxpool.Pool) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var count int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consumer_instances`).Scan(&count); err != nil {
		t.Fatalf("count instance rows: %v", err)
	}

	return count
}

func instanceRowExists(t testing.TB, db *pgxpool.Pool, instanceID uuid.UUID) bool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var count int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consumer_instances WHERE instance_id = $1`, pgUUID(instanceID)).Scan(&count); err != nil {
		t.Fatalf("check instance row %s: %v", instanceID, err)
	}

	return count == 1
}

func insertInstanceRow(t testing.TB, db *pgxpool.Pool, instanceID uuid.UUID, heartbeatAt time.Time) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := db.Exec(ctx, `
INSERT INTO consumer_instances (instance_id, heartbeat_at, created_at, updated_at)
VALUES ($1, $2, NOW(), NOW())
`, pgUUID(instanceID), heartbeatAt)
	if err != nil {
		t.Fatalf("insert instance row %s: %v", instanceID, err)
	}
}

func assignProjectionToInstance(t testing.TB, db *pgxpool.Pool, projectionName string, instanceID uuid.UUID) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := db.Exec(ctx, `
UPDATE consumer_assignments
SET instance_id = $1, updated_at = NOW()
WHERE handler_name = $2
`, pgUUID(instanceID), projectionName)
	if err != nil {
		t.Fatalf("assign projection %s to instance %s: %v", projectionName, instanceID, err)
	}
}

func generateStoreSQL(t testing.TB, outputDir string) []byte {
	t.Helper()

	config := &storemigrations.Config{
		OutputFolder:     outputDir,
		OutputFilename:   "store.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
	}
	if err := storemigrations.GeneratePostgres(config); err != nil {
		t.Fatalf("generate store migration: %v", err)
	}

	sqlBytes, err := os.ReadFile(fmt.Sprintf("%s/%s", outputDir, config.OutputFilename))
	if err != nil {
		t.Fatalf("read store migration: %v", err)
	}

	return sqlBytes
}

func generateConsumerSQL(t testing.TB, outputDir string) []byte {
	t.Helper()

	config := &consumermigrations.Config{
		OutputFolder:      outputDir,
		OutputFilename:    "consumer.sql",
		InstancesTable:    consumerpostgres.DefaultInstancesTable,
		AssignmentsTable:  consumerpostgres.DefaultAssignmentsTable,
		CheckpointsTable:  consumerpostgres.DefaultCheckpointsTable,
		LeaderLeasesTable: consumerpostgres.DefaultLeaderLeasesTable,
	}
	if err := consumermigrations.GeneratePostgres(config); err != nil {
		t.Fatalf("generate consumer migration: %v", err)
	}

	sqlBytes, err := os.ReadFile(fmt.Sprintf("%s/%s", outputDir, config.OutputFilename))
	if err != nil {
		t.Fatalf("read consumer migration: %v", err)
	}

	return sqlBytes
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
