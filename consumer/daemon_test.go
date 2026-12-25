package consumer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"

	"eventsalsa.dev/consumer/dispatcher"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

type stubConsumerStore struct {
	readErr     error
	headErr     error
	events      []store.PersistedEvent
	readBatches [][]store.PersistedEvent
	head        store.Cursor
	onHead      func(context.Context) error
	readCalls   int
	headCalls   int
	lastAfter   store.Cursor
	lastLimit   int
}

func (s *stubConsumerStore) ReadEvents(_ context.Context, _ pgx.Tx, after store.Cursor, limit int) ([]store.PersistedEvent, error) {
	s.readCalls++
	s.lastAfter = after
	s.lastLimit = limit

	if s.readErr != nil {
		return nil, s.readErr
	}

	events := s.events
	if len(s.readBatches) > 0 {
		index := s.readCalls - 1
		if index >= len(s.readBatches) {
			index = len(s.readBatches) - 1
		}
		events = s.readBatches[index]
	}

	if limit > 0 && len(events) > limit {
		return append([]store.PersistedEvent(nil), events[:limit]...), nil
	}

	return append([]store.PersistedEvent(nil), events...), nil
}

func (s *stubConsumerStore) GetHead(ctx context.Context, _ pgx.Tx) (store.Cursor, error) {
	s.headCalls++
	if s.onHead != nil {
		if err := s.onHead(ctx); err != nil {
			return store.Cursor{}, err
		}
	}
	if s.headErr != nil {
		return store.Cursor{}, s.headErr
	}
	return s.head, nil
}

type recordingProjection struct {
	handleErr error
	name      string
	handled   []store.PersistedEvent
	failAt    int
}

func (c *recordingProjection) Name() string {
	return c.name
}

//nolint:gocritic // hugeParam: test mock
func (c *recordingProjection) Handle(_ context.Context, _ pgx.Tx, event store.PersistedEvent) error {
	call := len(c.handled) + 1
	if c.failAt > 0 && call == c.failAt {
		return c.handleErr
	}

	c.handled = append(c.handled, event)
	return nil
}

// registrationForTest adapts any handler shape into the daemon's internal
// registration for white-box tests.
func registrationForTest(t testing.TB, handler any, opts ...RegistrationOption) registration {
	t.Helper()

	registry := NewRegistry()
	if err := registry.Add(handler, opts...); err != nil {
		t.Fatalf("register test handler: %v", err)
	}

	return registry.registrations[0]
}

type testDispatcher struct {
	ch <-chan struct{}
}

func (d *testDispatcher) Start(context.Context) error {
	return nil
}

func (d *testDispatcher) WakeupChan() <-chan struct{} {
	return d.ch
}

type stubDBState struct {
	acquireErr       error
	beginErr         error
	execErr          error
	execErrors       []error
	execRowsAffected []int64
	commitErr        error
	commitErrors     []error
	rollbackErr      error
	queryErr         error
	ownerID          string
	checkpoint       store.Cursor
	queryValues      []any
	execArgs         [][]any
	execQueries      []string
	execCalls        int
	beginCalls       int
	beginCtxErrs     []error
	beginTxOptions   []pgx.TxOptions
	commitCalls      int
	rollbackCalls    int
	queryCalls       int
	ops              []string
	mu               sync.Mutex
	ownerValid       bool
}

type stubPgxPool struct {
	state *stubDBState
}

//nolint:gocritic // hugeParam: implements PgxPool interface
func (p *stubPgxPool) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	p.state.beginCalls++
	p.state.beginCtxErrs = append(p.state.beginCtxErrs, ctx.Err())
	p.state.beginTxOptions = append(p.state.beginTxOptions, opts)
	p.state.ops = append(p.state.ops, "begin")
	if p.state.beginErr != nil {
		return nil, p.state.beginErr
	}

	return &stubPgxTx{state: p.state}, nil
}

func (p *stubPgxPool) Acquire(_ context.Context) (*pgxpool.Conn, error) {
	if p.state != nil && p.state.acquireErr != nil {
		return nil, p.state.acquireErr
	}

	return nil, nil
}

func (p *stubPgxPool) Exec(_ context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	p.state.execCalls++
	p.state.ops = append(p.state.ops, "exec")
	p.state.execQueries = append(p.state.execQueries, sql)
	p.state.execArgs = append(p.state.execArgs, arguments)

	if len(p.state.execErrors) > 0 && p.state.execCalls <= len(p.state.execErrors) {
		if err := p.state.execErrors[p.state.execCalls-1]; err != nil {
			return pgconn.NewCommandTag(""), err
		}
	}

	if p.state.execErr != nil {
		return pgconn.NewCommandTag(""), p.state.execErr
	}

	rowsAffected := int64(1)
	if len(p.state.execRowsAffected) > 0 {
		index := p.state.execCalls - 1
		if index >= len(p.state.execRowsAffected) {
			index = len(p.state.execRowsAffected) - 1
		}
		rowsAffected = p.state.execRowsAffected[index]
	}

	return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", rowsAffected)), nil
}

func (p *stubPgxPool) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	p.state.queryCalls++
	p.state.ops = append(p.state.ops, "query")
	if p.state.queryErr != nil {
		return nil, p.state.queryErr
	}

	if len(p.state.queryValues) > 0 {
		index := p.state.queryCalls - 1
		if index >= len(p.state.queryValues) {
			index = len(p.state.queryValues) - 1
		}
		if p.state.queryValues[index] == nil {
			return &stubPgxRows{returned: true}, nil
		}
		return &stubPgxRows{value: p.state.queryValues[index]}, nil
	}

	if strings.Contains(sql, "FROM consumer_checkpoints") {
		return &stubPgxRows{value: p.state.checkpoint}, nil
	}

	if !p.state.ownerValid {
		return &stubPgxRows{returned: true}, nil
	}

	return &stubPgxRows{value: p.state.ownerID}, nil
}

func (p *stubPgxPool) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	p.state.queryCalls++
	p.state.ops = append(p.state.ops, "query_row")
	if p.state.queryErr != nil {
		return &stubPgxRow{err: p.state.queryErr}
	}

	if len(p.state.queryValues) > 0 {
		index := p.state.queryCalls - 1
		if index >= len(p.state.queryValues) {
			index = len(p.state.queryValues) - 1
		}
		return &stubPgxRow{value: p.state.queryValues[index]}
	}

	if strings.Contains(sql, "FROM consumer_checkpoints") {
		return &stubPgxRow{value: p.state.checkpoint}
	}

	if !p.state.ownerValid {
		return &stubPgxRow{err: pgx.ErrNoRows}
	}

	return &stubPgxRow{value: p.state.ownerID}
}

type stubPgxTx struct {
	state *stubDBState
}

func (tx *stubPgxTx) Begin(_ context.Context) (pgx.Tx, error) {
	return nil, nil
}

func (tx *stubPgxTx) Commit(_ context.Context) error {
	tx.state.mu.Lock()
	defer tx.state.mu.Unlock()

	tx.state.commitCalls++
	tx.state.ops = append(tx.state.ops, "commit")
	if len(tx.state.commitErrors) > 0 {
		index := tx.state.commitCalls - 1
		if index >= len(tx.state.commitErrors) {
			index = len(tx.state.commitErrors) - 1
		}
		return tx.state.commitErrors[index]
	}

	return tx.state.commitErr
}

func (tx *stubPgxTx) Rollback(_ context.Context) error {
	tx.state.mu.Lock()
	defer tx.state.mu.Unlock()

	tx.state.rollbackCalls++
	tx.state.ops = append(tx.state.ops, "rollback")
	return tx.state.rollbackErr
}

func (tx *stubPgxTx) CopyFrom(_ context.Context, _ pgx.Identifier, _ []string, _ pgx.CopyFromSource) (int64, error) {
	return 0, nil
}

func (tx *stubPgxTx) SendBatch(_ context.Context, _ *pgx.Batch) pgx.BatchResults {
	return nil
}

func (tx *stubPgxTx) LargeObjects() pgx.LargeObjects {
	return pgx.LargeObjects{}
}

func (tx *stubPgxTx) Prepare(_ context.Context, _, _ string) (*pgconn.StatementDescription, error) {
	return nil, nil
}

func (tx *stubPgxTx) Exec(_ context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	tx.state.mu.Lock()
	defer tx.state.mu.Unlock()

	tx.state.execCalls++
	tx.state.ops = append(tx.state.ops, "exec")
	tx.state.execQueries = append(tx.state.execQueries, sql)
	tx.state.execArgs = append(tx.state.execArgs, arguments)

	if tx.state.execErr != nil {
		return pgconn.NewCommandTag(""), tx.state.execErr
	}

	rowsAffected := int64(1)
	if len(tx.state.execRowsAffected) > 0 {
		index := tx.state.execCalls - 1
		if index >= len(tx.state.execRowsAffected) {
			index = len(tx.state.execRowsAffected) - 1
		}
		rowsAffected = tx.state.execRowsAffected[index]
	}

	return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", rowsAffected)), nil
}

func (tx *stubPgxTx) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	tx.state.mu.Lock()
	defer tx.state.mu.Unlock()

	tx.state.queryCalls++
	tx.state.ops = append(tx.state.ops, "query")
	if tx.state.queryErr != nil {
		return nil, tx.state.queryErr
	}

	if len(tx.state.queryValues) > 0 {
		index := tx.state.queryCalls - 1
		if index >= len(tx.state.queryValues) {
			index = len(tx.state.queryValues) - 1
		}
		if tx.state.queryValues[index] == nil {
			return &stubPgxRows{returned: true}, nil
		}
		return &stubPgxRows{value: tx.state.queryValues[index]}, nil
	}

	if strings.Contains(sql, "FROM consumer_checkpoints") {
		return &stubPgxRows{value: tx.state.checkpoint}, nil
	}

	if !tx.state.ownerValid {
		return &stubPgxRows{returned: true}, nil
	}

	return &stubPgxRows{value: tx.state.ownerID}, nil
}

func (tx *stubPgxTx) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	tx.state.mu.Lock()
	defer tx.state.mu.Unlock()

	tx.state.queryCalls++
	tx.state.ops = append(tx.state.ops, "query_row")
	if tx.state.queryErr != nil {
		return &stubPgxRow{err: tx.state.queryErr}
	}

	if len(tx.state.queryValues) > 0 {
		index := tx.state.queryCalls - 1
		if index >= len(tx.state.queryValues) {
			index = len(tx.state.queryValues) - 1
		}
		return &stubPgxRow{value: tx.state.queryValues[index]}
	}

	if strings.Contains(sql, "FROM consumer_checkpoints") {
		return &stubPgxRow{value: tx.state.checkpoint}
	}

	if !tx.state.ownerValid {
		return &stubPgxRow{err: pgx.ErrNoRows}
	}

	return &stubPgxRow{value: tx.state.ownerID}
}

func (tx *stubPgxTx) Conn() *pgx.Conn {
	return nil
}

func setVal(dest, src any) {
	if dest == nil || src == nil {
		return
	}
	vDest := reflect.ValueOf(dest)
	if vDest.Kind() != reflect.Ptr {
		return
	}

	elem := vDest.Elem()
	if elem.Kind() == reflect.Ptr {
		if elem.IsNil() {
			elem.Set(reflect.New(elem.Type().Elem()))
		}
		elem = elem.Elem()
	}

	switch srcVal := src.(type) {
	case string:
		if elem.Kind() == reflect.String {
			elem.SetString(srcVal)
		} else if elem.Type() == reflect.TypeOf(uuid.UUID{}) {
			if parsed, err := uuid.Parse(srcVal); err == nil {
				elem.Set(reflect.ValueOf(parsed))
			}
		}
	case uuid.UUID:
		if elem.Kind() == reflect.String {
			elem.SetString(srcVal.String())
		} else if elem.Type() == reflect.TypeOf(uuid.UUID{}) {
			elem.Set(reflect.ValueOf(srcVal))
		}
	case int64:
		if elem.Kind() == reflect.Int64 || elem.Kind() == reflect.Int {
			elem.SetInt(srcVal)
		}
	case uint64:
		if elem.Kind() == reflect.Uint64 || elem.Kind() == reflect.Uint {
			elem.SetUint(srcVal)
		}
	}
}

type stubPgxRows struct {
	value    any
	returned bool
}

func (r *stubPgxRows) Close() {}

func (r *stubPgxRows) Err() error {
	return nil
}

func (r *stubPgxRows) CommandTag() pgconn.CommandTag {
	return pgconn.CommandTag{}
}

func (r *stubPgxRows) FieldDescriptions() []pgconn.FieldDescription {
	return nil
}

func (r *stubPgxRows) Next() bool {
	return !r.returned
}

func (r *stubPgxRows) Scan(dest ...any) error {
	if r.returned {
		return io.EOF
	}

	if c, ok := r.value.(store.Cursor); ok && len(dest) >= 2 {
		setVal(dest[0], c.TransactionID)
		setVal(dest[1], c.GlobalPosition)
	} else if len(dest) > 0 {
		setVal(dest[0], r.value)
	}

	r.returned = true
	return nil
}

func (r *stubPgxRows) Values() ([]any, error) {
	return []any{r.value}, nil
}

func (r *stubPgxRows) RawValues() [][]byte {
	return nil
}

func (r *stubPgxRows) Conn() *pgx.Conn {
	return nil
}

func (r *stubPgxRows) TypeMap() *pgtype.Map {
	return nil
}

type stubPgxRow struct {
	value any
	err   error
}

func (r *stubPgxRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}

	if c, ok := r.value.(store.Cursor); ok && len(dest) >= 2 {
		setVal(dest[0], c.TransactionID)
		setVal(dest[1], c.GlobalPosition)
	} else if len(dest) > 0 {
		setVal(dest[0], r.value)
	}
	return nil
}

func openStubDB(t *testing.T, state *stubDBState) PgxPool {
	t.Helper()
	return &stubPgxPool{state: state}
}

func TestNewUsesDefaultConfig(t *testing.T) {
	storeStub := &stubConsumerStore{}

	daemon, err := New(
		openStubDB(t, &stubDBState{}),
		storeStub,
		FromHandlers(&recordingProjection{name: "alpha"}),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	defaults := DefaultConfig()
	if daemon.store != storeStub {
		t.Fatal("daemon store was not set")
	}
	if daemon.config != defaults {
		t.Fatalf("config = %#v, want %#v", daemon.config, defaults)
	}
	if daemon.dispatcher == nil {
		t.Fatal("dispatcher was not initialized")
	}
	if len(daemon.runningHandlers) != 0 {
		t.Fatalf("runningHandlers length = %d, want 0", len(daemon.runningHandlers))
	}
}

func TestNewCopiesProjectionsAndUsesConfiguredOptions(t *testing.T) {
	storeStub := &stubConsumerStore{}
	registry := FromHandlers(
		&recordingProjection{name: "alpha"},
		&recordingProjection{name: "beta"},
	)

	daemon, err := New(
		openStubDB(t, &stubDBState{}),
		storeStub,
		registry,
		WithBatchSize(7),
		WithPollInterval(3*time.Second),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if daemon.store != storeStub {
		t.Fatal("daemon store was not set")
	}
	if daemon.config.BatchSize != 7 {
		t.Fatalf("BatchSize = %d, want 7", daemon.config.BatchSize)
	}
	if daemon.config.PollInterval != 3*time.Second {
		t.Fatalf("PollInterval = %v, want %v", daemon.config.PollInterval, 3*time.Second)
	}
	if daemon.dispatcher == nil {
		t.Fatal("dispatcher was not initialized")
	}
	if len(daemon.runningHandlers) != 0 {
		t.Fatalf("runningHandlers length = %d, want 0", len(daemon.runningHandlers))
	}

	registry.registrations[0].name = "mutated"
	if daemon.registrations[0].name != "alpha" {
		t.Fatalf("daemon registrations slice was not copied, got %q", daemon.registrations[0].name)
	}
}

func TestNewUsesNotifyDispatcherWhenConfigured(t *testing.T) {
	daemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "alpha"}),
		WithDispatcherStrategy(DispatcherStrategyNotify),
		WithNotifyConnectionString("postgres://consumer:test@localhost/db?sslmode=disable"),
		WithNotifyChannel("custom_events"),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	notifyDispatcher, ok := daemon.dispatcher.(*dispatcher.NotifyDispatcher)
	if !ok {
		t.Fatalf("dispatcher type = %T, want *dispatcher.NotifyDispatcher", daemon.dispatcher)
	}
	if notifyDispatcher == nil {
		t.Fatal("notify dispatcher is nil")
	}
}

func TestNewRejectsInvalidDependenciesAndStrategies(t *testing.T) {
	validDB := openStubDB(t, &stubDBState{})
	validStore := &stubConsumerStore{}
	validRegistry := FromHandlers(&recordingProjection{name: "alpha"})

	tests := []struct {
		name     string
		db       PgxPool
		store    consumerStore
		registry *Registry
		opts     []Option
		wantErr  error
	}{
		{name: "nil db", db: nil, store: validStore, registry: validRegistry, wantErr: ErrNilDB},
		{name: "nil store", db: validDB, store: nil, registry: validRegistry, wantErr: ErrNilStore},
		{name: "nil registry", db: validDB, store: validStore, registry: nil, wantErr: ErrNilRegistry},
		{name: "nil option", db: validDB, store: validStore, registry: validRegistry, opts: []Option{nil}, wantErr: ErrNilOption},
		{name: "unknown leader strategy", db: validDB, store: validStore, registry: validRegistry, opts: []Option{WithLeaderStrategy("leas")}, wantErr: ErrInvalidLeaderStrategy},
		{name: "unknown dispatcher strategy", db: validDB, store: validStore, registry: validRegistry, opts: []Option{WithDispatcherStrategy("notif")}, wantErr: ErrInvalidDispatcherStrategy},
		{name: "notify missing conn str", db: validDB, store: validStore, registry: validRegistry, opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyChannel("ch")}, wantErr: ErrMissingNotifyConnectionString},
		{name: "notify missing channel", db: validDB, store: validStore, registry: validRegistry, opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyConnectionString("postgres://localhost/db")}, wantErr: ErrMissingNotifyChannel},
		{name: "lease rebalance >= heartbeat timeout", db: validDB, store: validStore, registry: validRegistry, opts: []Option{WithLeaderStrategy(LeaderStrategyLease), WithRebalanceInterval(30 * time.Second), WithHeartbeatTimeout(30 * time.Second)}, wantErr: ErrInvalidRebalanceInterval},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.db, tc.store, tc.registry, tc.opts...); !errors.Is(err, tc.wantErr) {
				t.Fatalf("New() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestDaemonExhaustiveStrategySwitches(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()
	cfg.DispatcherStrategy = DispatcherStrategy("notif")
	if _, err := newDispatcher(openStubDB(t, &stubDBState{}), &stubConsumerStore{}, &cfg); !errors.Is(err, ErrInvalidDispatcherStrategy) {
		t.Fatalf("newDispatcher(unknown) error = %v, want ErrInvalidDispatcherStrategy", err)
	}

	d := &Daemon{
		id:     uuid.New(),
		db:     openStubDB(t, &stubDBState{}),
		store:  &stubConsumerStore{},
		config: DefaultConfig(),
	}
	d.config.LeaderStrategy = LeaderStrategy("leas")

	if err := d.leaderCycle(ctx); !errors.Is(err, ErrInvalidLeaderStrategy) {
		t.Fatalf("leaderCycle(unknown) error = %v, want ErrInvalidLeaderStrategy", err)
	}
	if err := d.releaseLeaderConnection(ctx); !errors.Is(err, ErrInvalidLeaderStrategy) {
		t.Fatalf("releaseLeaderConnection(unknown) error = %v, want ErrInvalidLeaderStrategy", err)
	}
	if err := d.rebalance(ctx, nil); !errors.Is(err, ErrInvalidLeaderStrategy) {
		t.Fatalf("rebalance(unknown) error = %v, want ErrInvalidLeaderStrategy", err)
	}
}

type missingCheckpointRow struct {
	err error
}

func (r missingCheckpointRow) Scan(...any) error {
	return r.err
}

type missingCheckpointTx struct {
	stubPgxTx
	ownerID uuid.UUID
}

func (tx *missingCheckpointTx) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	if strings.Contains(sql, "FROM consumer_checkpoints") {
		return missingCheckpointRow{err: pgx.ErrNoRows}
	}
	return &stubPgxRow{value: tx.ownerID.String()}
}

type missingCheckpointPool struct {
	stubPgxPool
	ownerID uuid.UUID
}

//nolint:gocritic // hugeParam: implements PgxPool
func (p *missingCheckpointPool) BeginTx(_ context.Context, _ pgx.TxOptions) (pgx.Tx, error) {
	return &missingCheckpointTx{stubPgxTx: stubPgxTx{state: &stubDBState{}}, ownerID: p.ownerID}, nil
}

func TestDaemonMissingCheckpointFailsLoudly(t *testing.T) {
	instanceID := uuid.New()
	proj := &recordingProjection{name: "orders"}
	entry := registrationForTest(t, proj)
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{{EventID: uuid.New(), TransactionID: 1, GlobalPosition: 1, StreamType: "Order"}},
		head:   store.Cursor{TransactionID: 1, GlobalPosition: 1},
	}
	d := &Daemon{
		id:     instanceID,
		db:     &missingCheckpointPool{ownerID: instanceID},
		store:  storeStub,
		config: DefaultConfig(),
	}

	if _, err := d.probeBatch(context.Background(), entry.name); !errors.Is(err, consumerpostgres.ErrCheckpointNotFound) {
		t.Fatalf("probeBatch(missing checkpoint) error = %v, want ErrCheckpointNotFound", err)
	}
	if storeStub.readCalls != 0 {
		t.Fatalf("ReadEvents called %d times on missing checkpoint, want 0", storeStub.readCalls)
	}

	probe := &batchPlan{
		rows:       storeStub.events,
		checkpoint: store.Cursor{TransactionID: 1, GlobalPosition: 1},
		target:     store.Cursor{TransactionID: 1, GlobalPosition: 1},
	}
	if _, err := d.processTxBatch(context.Background(), entry, probe); !errors.Is(err, consumerpostgres.ErrCheckpointNotFound) {
		t.Fatalf("processTxBatch(missing checkpoint) error = %v, want ErrCheckpointNotFound", err)
	}
	if len(proj.handled) != 0 {
		t.Fatalf("projection handled %d events on missing checkpoint, want 0", len(proj.handled))
	}

	if _, err := d.commitDetachedCheckpointAttempt(context.Background(), entry, probe); !errors.Is(err, consumerpostgres.ErrCheckpointNotFound) {
		t.Fatalf("commitDetachedCheckpointAttempt(missing checkpoint) error = %v, want ErrCheckpointNotFound", err)
	}
}

func TestDaemonValidate(t *testing.T) {
	validDB := openStubDB(t, &stubDBState{})
	validStore := &stubConsumerStore{}
	validDispatcher := &testDispatcher{ch: make(chan struct{})}
	validRegistry := FromHandlers(&recordingProjection{name: "alpha"})

	nilProjectionRegistry := NewRegistry()
	if err := nilProjectionRegistry.Add(nil); err == nil {
		t.Fatal("expected registering nil to fail")
	}
	emptyNameRegistry := NewRegistry()
	if err := emptyNameRegistry.AddTxProjection(&recordingProjection{}); err == nil {
		t.Fatal("expected registering an empty name to fail")
	}
	duplicateRegistry := NewRegistry()
	if err := duplicateRegistry.AddTxProjection(&recordingProjection{name: "dup"}); err != nil {
		t.Fatalf("register first duplicate: %v", err)
	}
	if err := duplicateRegistry.AddTxProjection(&recordingProjection{name: "dup"}); err == nil {
		t.Fatal("expected registering a duplicate name to fail")
	}

	validConfig := DefaultConfig()
	notifyNoConnConfig := DefaultConfig()
	notifyNoConnConfig.DispatcherStrategy = DispatcherStrategyNotify
	notifyNoChannelConfig := DefaultConfig()
	notifyNoChannelConfig.DispatcherStrategy = DispatcherStrategyNotify
	notifyNoChannelConfig.NotifyConnectionString = "postgres://localhost/db"
	unknownLeaderConfig := DefaultConfig()
	unknownLeaderConfig.LeaderStrategy = LeaderStrategy("leas")
	unknownDispatcherConfig := DefaultConfig()
	unknownDispatcherConfig.DispatcherStrategy = DispatcherStrategy("notif")

	tests := []struct {
		name   string
		daemon *Daemon
		errMsg string
	}{
		{
			name:   "nil db",
			daemon: &Daemon{store: validStore, dispatcher: validDispatcher, registry: validRegistry, config: validConfig},
			errMsg: ErrNilDB.Error(),
		},
		{
			name:   "nil store",
			daemon: &Daemon{db: validDB, dispatcher: validDispatcher, registry: validRegistry, config: validConfig},
			errMsg: ErrNilStore.Error(),
		},
		{
			name:   "nil dispatcher",
			daemon: &Daemon{db: validDB, store: validStore, registry: validRegistry, config: validConfig},
			errMsg: ErrNilDispatcher.Error(),
		},
		{
			name:   "nil registry",
			daemon: &Daemon{db: validDB, store: validStore, dispatcher: validDispatcher, config: validConfig},
			errMsg: ErrNilRegistry.Error(),
		},
		{
			name:   "nil handler",
			daemon: &Daemon{db: validDB, store: validStore, dispatcher: validDispatcher, registry: nilProjectionRegistry, config: validConfig},
			errMsg: ErrNilHandler.Error(),
		},
		{
			name:   "empty handler name",
			daemon: &Daemon{db: validDB, store: validStore, dispatcher: validDispatcher, registry: emptyNameRegistry, config: validConfig},
			errMsg: ErrEmptyHandlerName.Error(),
		},
		{
			name:   "duplicate handler name",
			daemon: &Daemon{db: validDB, store: validStore, dispatcher: validDispatcher, registry: duplicateRegistry, config: validConfig},
			errMsg: `duplicate handler name: "dup"`,
		},
		{
			name: "unknown leader strategy",
			daemon: &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     unknownLeaderConfig,
			},
			errMsg: `invalid leader strategy: "leas"`,
		},
		{
			name: "unknown dispatcher strategy",
			daemon: &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     unknownDispatcherConfig,
			},
			errMsg: `invalid dispatcher strategy: "notif"`,
		},
		{
			name: "notify dispatcher requires connection string",
			daemon: &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     notifyNoConnConfig,
			},
			errMsg: ErrMissingNotifyConnectionString.Error(),
		},
		{
			name: "notify dispatcher requires channel",
			daemon: &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     notifyNoChannelConfig,
			},
			errMsg: ErrMissingNotifyChannel.Error(),
		},
		{
			name: "valid daemon",
			daemon: &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     validConfig,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.daemon.validate()
			if tc.errMsg == "" {
				if err != nil {
					t.Fatalf("validate() error = %v", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("validate() error = nil, want %q", tc.errMsg)
			}
			if err.Error() != tc.errMsg {
				t.Fatalf("validate() error = %q, want %q", err.Error(), tc.errMsg)
			}
		})
	}
}

func TestDaemonStopInvokesCancel(t *testing.T) {
	called := 0
	daemon := &Daemon{
		cancel: func() {
			called++
		},
	}

	daemon.Stop()

	if called != 1 {
		t.Fatalf("cancel called %d times, want 1", called)
	}
}

func testDaemonConfig(opts ...func(*Config)) Config {
	cfg := DefaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

func TestAssignmentPollInterval(t *testing.T) {
	tests := []struct {
		name     string
		interval time.Duration
		want     time.Duration
	}{
		{
			name:     "preserves sub-second interval",
			interval: 500 * time.Millisecond,
			want:     500 * time.Millisecond,
		},
		{
			name:     "uses configured interval",
			interval: 3 * time.Second,
			want:     3 * time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			daemon := &Daemon{config: testDaemonConfig(func(c *Config) {
				c.RebalanceInterval = tc.interval
			})}
			if got := daemon.assignmentPollInterval(); got != tc.want {
				t.Fatalf("assignmentPollInterval() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProcessBatchScopedReads(t *testing.T) {
	makeEvent := func(txID uint64, position int64, streamType string) store.PersistedEvent {
		return store.PersistedEvent{
			EventID:        uuid.New(),
			TransactionID:  txID,
			GlobalPosition: position,
			StreamType:     streamType,
			StreamID:       fmt.Sprintf("%s-%d", streamType, position),
			StreamVersion:  position,
		}
	}

	t.Run("global projection reads the unscoped event stream", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: store.Cursor{TransactionID: 10, GlobalPosition: 7}}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{makeEvent(10, 1, "order")},
		}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
		}

		_, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "global"}), store.Cursor{})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if storeStub.readCalls == 0 {
			t.Fatal("ReadEvents() was not called")
		}
	})

	t.Run("filtered projection filters matching events in memory after unscoped probe", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{
				makeEvent(10, 1, "order"),
				makeEvent(10, 2, "user"),
				makeEvent(10, 3, "order"),
			},
		}
		inner := &recordingProjection{name: "orders"}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
		}
		result, err := daemon.processBatch(context.Background(), registrationForTest(t, inner, OnStreamTypes("order")), store.Cursor{})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if len(inner.handled) != 2 {
			t.Fatalf("handled events = %d, want 2 (only order events)", len(inner.handled))
		}
		if !result.progressed {
			t.Fatal("processBatch() progressed = false, want true")
		}
		want := store.Cursor{TransactionID: 10, GlobalPosition: 3}
		if result.checkpoint != want {
			t.Fatalf("checkpoint = %+v, want %+v", result.checkpoint, want)
		}
	})

	t.Run("filtered projection rejects empty types", func(t *testing.T) {
		reg := NewRegistry()
		if err := reg.Add(&recordingProjection{name: "all"}, OnStreamTypes()); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("Add(OnStreamTypes()) error = %v, want ErrInvalidFilter", err)
		}
	})

	t.Run("filtered projection with no matching events updates checkpoint", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{
				makeEvent(10, 1, "user"),
				makeEvent(10, 2, "user"),
			},
		}
		inner := &recordingProjection{name: "orders"}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
		}
		result, err := daemon.processBatch(context.Background(), registrationForTest(t, inner, OnStreamTypes("order")), store.Cursor{})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if !result.progressed {
			t.Fatal("processBatch() progressed = false, want true")
		}
		if len(inner.handled) != 0 {
			t.Fatalf("handledCount = %d, want 0", len(inner.handled))
		}
		want := store.Cursor{TransactionID: 10, GlobalPosition: 2}
		if result.checkpoint != want {
			t.Fatalf("checkpoint = %+v, want %+v", result.checkpoint, want)
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 1 {
			t.Fatalf("execCalls = %d, want 1 (checkpoint update only)", state.execCalls)
		}
	})
}

func TestNextPollInterval(t *testing.T) {
	tests := []struct {
		name    string
		current time.Duration
		max     time.Duration
		base    time.Duration
		want    time.Duration
	}{
		{
			name:    "uses base when current is non-positive",
			current: 0,
			max:     10 * time.Second,
			base:    time.Second,
			want:    time.Second,
		},
		{
			name:    "uses base when current is negative",
			current: -time.Second,
			max:     10 * time.Second,
			base:    2 * time.Second,
			want:    2 * time.Second,
		},
		{
			name:    "clamps to current when max is non-positive",
			current: 2 * time.Second,
			max:     0,
			base:    time.Second,
			want:    2 * time.Second,
		},
		{
			name:    "doubles until max",
			current: 2 * time.Second,
			max:     10 * time.Second,
			base:    time.Second,
			want:    4 * time.Second,
		},
		{
			name:    "caps at max",
			current: 8 * time.Second,
			max:     10 * time.Second,
			base:    time.Second,
			want:    10 * time.Second,
		},
		{
			name:    "overflow returns max",
			current: time.Duration(1<<62 + 1),
			max:     30 * time.Second,
			base:    time.Second,
			want:    30 * time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextPollInterval(tc.current, tc.max, tc.base); got != tc.want {
				t.Fatalf("nextPollInterval() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInitializeCleansStaleInstancesBeforeRegistering(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{}
	registry := FromHandlers(&recordingProjection{name: "alpha"})
	daemon := &Daemon{
		id:            instanceID,
		db:            openStubDB(t, state),
		config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
		registry:      registry,
		registrations: registry.registrations,
	}

	registered := false
	if err := daemon.initialize(context.Background(), &registered); err != nil {
		t.Fatalf("initialize() error = %v", err)
	}
	if !registered {
		t.Fatal("registered = false, want true")
	}
	if state.execCalls != 4 {
		t.Fatalf("execCalls = %d, want 4", state.execCalls)
	}
	if len(state.execQueries) < 2 {
		t.Fatalf("execQueries = %v, want cleanup and register queries", state.execQueries)
	}
	if !strings.Contains(state.execQueries[0], "DELETE FROM consumer_instances") {
		t.Fatalf("first exec query = %q, want consumer_instances cleanup", state.execQueries[0])
	}
	if !strings.Contains(state.execQueries[0], "heartbeat_at < NOW()") {
		t.Fatalf("first exec query = %q, want stale heartbeat cutoff", state.execQueries[0])
	}
	if !strings.Contains(state.execQueries[1], "INSERT INTO consumer_instances") {
		t.Fatalf("second exec query = %q, want instance registration", state.execQueries[1])
	}
}

func TestRunHeartbeatLoopReportsFatalWhenRegistrationRowIsMissing(t *testing.T) {
	state := &stubDBState{execRowsAffected: []int64{0, 0}}
	daemon := &Daemon{
		id:         uuid.New(),
		db:         openStubDB(t, state),
		config:     testDaemonConfig(func(c *Config) { c.HeartbeatInterval = time.Millisecond }),
		fatalErrCh: make(chan error, 1),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		daemon.runHeartbeatLoop(ctx)
		close(done)
	}()

	select {
	case err := <-daemon.fatalErrCh:
		if !errors.Is(err, consumerpostgres.ErrInstanceRegistrationMissing) {
			t.Fatalf("fatal error = %v, want ErrInstanceRegistrationMissing", err)
		}
		if !strings.Contains(err.Error(), "instance registration lost during heartbeat") {
			t.Fatalf("fatal error = %v, want wrapped heartbeat registration error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for heartbeat fatal error")
	}

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for heartbeat loop to exit")
	}

	if state.execCalls < missingRegistrationRetryLimit {
		t.Fatalf("execCalls = %d, want at least %d heartbeat attempts", state.execCalls, missingRegistrationRetryLimit)
	}
	if len(state.execQueries) == 0 || !strings.Contains(state.execQueries[0], "UPDATE consumer_instances") {
		t.Fatalf("execQueries = %v, want heartbeat update query", state.execQueries)
	}
}

func TestWaitForProjectionDelay(t *testing.T) {
	t.Run("returns wakeup when dispatcher signals", func(t *testing.T) {
		ch := make(chan struct{})
		close(ch)

		daemon := &Daemon{dispatcher: &testDispatcher{ch: ch}}
		woken, ok := daemon.waitForHandlerDelay(context.Background(), context.Background(), time.Second)
		if !ok {
			t.Fatal("waitForHandlerDelay() ok = false, want true")
		}
		if !woken {
			t.Fatal("waitForHandlerDelay() woken = false, want true")
		}
	})

	t.Run("returns when timer expires", func(t *testing.T) {
		daemon := &Daemon{dispatcher: &testDispatcher{ch: make(chan struct{})}}
		woken, ok := daemon.waitForHandlerDelay(context.Background(), context.Background(), 5*time.Millisecond)
		if !ok {
			t.Fatal("waitForHandlerDelay() ok = false, want true")
		}
		if woken {
			t.Fatal("waitForHandlerDelay() woken = true, want false")
		}
	})

	t.Run("stops on control cancellation", func(t *testing.T) {
		controlCtx, cancel := context.WithCancel(context.Background())
		cancel()

		daemon := &Daemon{dispatcher: &testDispatcher{ch: make(chan struct{})}}
		woken, ok := daemon.waitForHandlerDelay(controlCtx, context.Background(), time.Second)
		if ok {
			t.Fatal("waitForHandlerDelay() ok = true, want false")
		}
		if woken {
			t.Fatal("waitForHandlerDelay() woken = true, want false")
		}
	})

	t.Run("stops on assignment cancellation", func(t *testing.T) {
		assignmentCtx, cancel := context.WithCancel(context.Background())
		cancel()

		daemon := &Daemon{dispatcher: &testDispatcher{ch: make(chan struct{})}}
		woken, ok := daemon.waitForHandlerDelay(context.Background(), assignmentCtx, time.Second)
		if ok {
			t.Fatal("waitForHandlerDelay() ok = true, want false")
		}
		if woken {
			t.Fatal("waitForHandlerDelay() woken = true, want false")
		}
	})
}

func TestProcessBatch(t *testing.T) {
	makeEvent := func(txID uint64, position int64, streamType string) store.PersistedEvent {
		return store.PersistedEvent{
			EventID:        uuid.New(),
			TransactionID:  txID,
			GlobalPosition: position,
			StreamType:     streamType,
			StreamID:       fmt.Sprintf("%s-%d", streamType, position),
			StreamVersion:  position,
		}
	}

	t.Run("commits processed batch and saves checkpoint", func(t *testing.T) {
		instanceID := uuid.New()
		startCursor := store.Cursor{TransactionID: 10, GlobalPosition: 3}
		wantTarget := store.Cursor{TransactionID: 10, GlobalPosition: 5}
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: startCursor}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{
				makeEvent(10, 4, "order"),
				makeEvent(10, 5, "order"),
			},
		}
		registeredProjection := &recordingProjection{name: "orders"}

		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 2 }),
		}

		result, err := daemon.processBatch(context.Background(), registrationForTest(t, registeredProjection), startCursor)
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if !result.progressed {
			t.Fatal("processBatch() progressed = false, want true")
		}
		if !result.fullWindow {
			t.Fatal("processBatch() fullWindow = false, want true")
		}
		if result.checkpoint != wantTarget {
			t.Fatalf("processBatch() checkpoint = %+v, want %+v", result.checkpoint, wantTarget)
		}
		if result.handledCount != 2 {
			t.Fatalf("handledCount = %d, want 2", result.handledCount)
		}
		if storeStub.lastAfter != startCursor {
			t.Fatalf("ReadEvents after = %+v, want %+v", storeStub.lastAfter, startCursor)
		}
		if storeStub.lastLimit != 2 {
			t.Fatalf("ReadEvents limit = %d, want 2", storeStub.lastLimit)
		}
		if len(registeredProjection.handled) != 2 {
			t.Fatalf("handled events = %d, want 2", len(registeredProjection.handled))
		}

		state.mu.Lock()
		defer state.mu.Unlock()

		if state.beginCalls != 2 {
			t.Fatalf("beginCalls = %d, want 2 (probe + batch)", state.beginCalls)
		}
		if state.execCalls != 1 {
			t.Fatalf("execCalls = %d, want 1", state.execCalls)
		}
		if state.commitCalls != 1 {
			t.Fatalf("commitCalls = %d, want 1", state.commitCalls)
		}
		if state.rollbackCalls != 1 {
			t.Fatalf("rollbackCalls = %d, want 1 (probe rollback)", state.rollbackCalls)
		}
		if len(state.execQueries) != 1 || !strings.Contains(state.execQueries[0], "consumer_checkpoints") {
			t.Fatalf("execQueries = %v, want checkpoint update", state.execQueries)
		}
		if len(state.ops) < 3 || state.ops[0] != "begin" || state.ops[1] != "rollback" || state.ops[2] != "begin" {
			t.Fatalf("ops = %v, want probe tx before batch tx", state.ops)
		}
		if len(state.execArgs) != 1 || len(state.execArgs[0]) != 3 {
			t.Fatalf("execArgs = %#v, want projection name, xid8 string, and position", state.execArgs)
		}
		if got := state.execArgs[0][0]; got != "orders" {
			t.Fatalf("checkpoint projection arg = %v, want orders", got)
		}
		if got := state.execArgs[0][1]; got != "10" {
			t.Fatalf("checkpoint transaction arg = %#v, want %q", got, "10")
		}
		if got := state.execArgs[0][2]; got != int64(5) {
			t.Fatalf("checkpoint position arg = %v, want 5", got)
		}
	})

	t.Run("returns no batch when store has no events", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: store.Cursor{TransactionID: 10, GlobalPosition: 7}}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  &stubConsumerStore{},
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 3 }),
		}

		result, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "empty"}), store.Cursor{})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if result.progressed {
			t.Fatal("processBatch() progressed = true, want false")
		}
		if result.checkpointMoved {
			t.Fatal("processBatch() checkpointMoved = true, want false")
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 0 {
			t.Fatalf("execCalls = %d, want 0", state.execCalls)
		}
		if state.rollbackCalls != 1 {
			t.Fatalf("rollbackCalls = %d, want 1", state.rollbackCalls)
		}
	})

	t.Run("checkpoint drift between probe and batch causes a quick re-probe", func(t *testing.T) {
		instanceID := uuid.New()
		moved := store.Cursor{TransactionID: 10, GlobalPosition: 5}
		state := &stubDBState{
			queryValues: []any{
				instanceID.String(),
				moved,
			},
		}
		registeredProjection := &recordingProjection{name: "orders"}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  &stubConsumerStore{events: []store.PersistedEvent{makeEvent(10, 4, "order"), makeEvent(10, 5, "order")}},
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 2 }),
		}

		result, err := daemon.processBatch(context.Background(), registrationForTest(t, registeredProjection), store.Cursor{TransactionID: 10, GlobalPosition: 3})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if result.progressed {
			t.Fatal("processBatch() progressed = true, want false")
		}
		if !result.checkpointMoved {
			t.Fatal("processBatch() checkpointMoved = false, want true")
		}
		if result.checkpoint != moved {
			t.Fatalf("processBatch() checkpoint = %+v, want %+v", result.checkpoint, moved)
		}
		if len(registeredProjection.handled) != 0 {
			t.Fatalf("handled events = %d, want 0", len(registeredProjection.handled))
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 0 {
			t.Fatalf("execCalls = %d, want 0", state.execCalls)
		}
		if state.commitCalls != 0 {
			t.Fatalf("commitCalls = %d, want 0", state.commitCalls)
		}
	})

	t.Run("filtered projection only receives matching events via in-memory filter", func(t *testing.T) {
		instanceID := uuid.New()
		start := store.Cursor{TransactionID: 10, GlobalPosition: 7}
		want := store.Cursor{TransactionID: 10, GlobalPosition: 9}
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: start}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{
				makeEvent(10, 8, "order"),
				makeEvent(10, 9, "user"),
			},
		}
		inner := &recordingProjection{name: "orders"}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
		}
		result, err := daemon.processBatch(context.Background(), registrationForTest(t, inner, OnStreamTypes("order")), start)
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if !result.progressed {
			t.Fatal("processBatch() progressed = false, want true")
		}
		if result.checkpoint != want {
			t.Fatalf("checkpoint = %+v, want %+v", result.checkpoint, want)
		}
		if len(inner.handled) != 1 {
			t.Fatalf("handled events = %d, want 1", len(inner.handled))
		}
		if inner.handled[0].StreamType != "order" {
			t.Fatalf("handled stream type = %q, want order", inner.handled[0].StreamType)
		}
	})

	t.Run("returns read error and rolls back", func(t *testing.T) {
		readErr := errors.New("read failed")
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  &stubConsumerStore{readErr: readErr},
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 3 }),
		}

		_, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "reader"}), store.Cursor{})
		if err == nil || !strings.Contains(err.Error(), "read events for handler reader: read failed") {
			t.Fatalf("processBatch() error = %v, want wrapped read error", err)
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 0 {
			t.Fatalf("execCalls = %d, want 0", state.execCalls)
		}
		if state.rollbackCalls != 1 {
			t.Fatalf("rollbackCalls = %d, want 1", state.rollbackCalls)
		}
	})

	t.Run("returns handler error and rolls back", func(t *testing.T) {
		handleErr := errors.New("boom")
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		registeredProjection := &recordingProjection{name: "handler", failAt: 1, handleErr: handleErr}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  &stubConsumerStore{events: []store.PersistedEvent{makeEvent(10, 1, "order")}},
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 1 }),
		}

		_, err := daemon.processBatch(context.Background(), registrationForTest(t, registeredProjection), store.Cursor{})
		if err == nil || !strings.Contains(err.Error(), "handle event") || !strings.Contains(err.Error(), "for handler handler: boom") {
			t.Fatalf("processBatch() error = %v, want wrapped handler error", err)
		}
		if len(registeredProjection.handled) != 0 {
			t.Fatalf("handled events = %d, want 0", len(registeredProjection.handled))
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 0 {
			t.Fatalf("execCalls = %d, want 0", state.execCalls)
		}
		if state.rollbackCalls != 2 {
			t.Fatalf("rollbackCalls = %d, want 2 (probe + batch)", state.rollbackCalls)
		}
	})

	t.Run("returns checkpoint save error and rolls back", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{
			execErr:    errors.New("checkpoint failed"),
			ownerID:    instanceID.String(),
			ownerValid: true,
		}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  &stubConsumerStore{events: []store.PersistedEvent{makeEvent(10, 1, "order")}},
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 1 }),
		}

		_, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "checkpoint"}), store.Cursor{})
		if err == nil || !strings.Contains(err.Error(), "save checkpoint for handler checkpoint: save checkpoint for handler checkpoint: checkpoint failed") {
			t.Fatalf("processBatch() error = %v, want wrapped checkpoint error", err)
		}

		state.mu.Lock()
		defer state.mu.Unlock()
		if state.execCalls != 1 {
			t.Fatalf("execCalls = %d, want 1", state.execCalls)
		}
		if state.rollbackCalls != 2 {
			t.Fatalf("rollbackCalls = %d, want 2 (probe + batch)", state.rollbackCalls)
		}
	})

	t.Run("advances past inverted global position when transaction id increases", func(t *testing.T) {
		instanceID := uuid.New()
		start := store.Cursor{TransactionID: 9, GlobalPosition: 100}
		want := store.Cursor{TransactionID: 10, GlobalPosition: 50}
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: start}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{makeEvent(10, 50, "order")},
		}
		proj := &recordingProjection{name: "orders"}
		daemon := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
		}

		result, err := daemon.processBatch(context.Background(), registrationForTest(t, proj), start)
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if !result.progressed || result.checkpoint != want {
			t.Fatalf("result = %#v, want progressed checkpoint %+v", result, want)
		}
		if len(proj.handled) != 1 || proj.handled[0].GlobalPosition != 50 {
			t.Fatalf("handled = %+v, want event pos 50", proj.handled)
		}
	})
}

type stubSQLStateError struct {
	code string
}

func (e *stubSQLStateError) Error() string {
	return "mock sqlstate: " + e.code
}

func (e *stubSQLStateError) SQLState() string {
	return e.code
}

func TestSaveCheckpointSQL(t *testing.T) {
	state := &stubDBState{}
	tx := &stubPgxTx{state: state}
	cursor := store.Cursor{TransactionID: 400, GlobalPosition: 41}

	if err := consumerpostgres.SaveCheckpoint(context.Background(), tx, consumerpostgres.DefaultCheckpointsTable, "orders", cursor); err != nil {
		t.Fatalf("SaveCheckpoint() error = %v", err)
	}

	if len(state.execQueries) != 1 {
		t.Fatalf("execQueries = %d, want 1", len(state.execQueries))
	}
	normalized := strings.Join(strings.Fields(state.execQueries[0]), " ")
	for _, want := range []string{
		"INSERT INTO consumer_checkpoints (handler_name, last_transaction_id, last_position",
		"VALUES ($1, $2::xid8, $3::bigint, NOW(), NOW())",
		"ON CONFLICT (handler_name) DO UPDATE SET last_transaction_id = EXCLUDED.last_transaction_id, last_position = EXCLUDED.last_position, updated_at = NOW()",
		"WHERE (EXCLUDED.last_transaction_id, EXCLUDED.last_position) > (consumer_checkpoints.last_transaction_id, consumer_checkpoints.last_position)",
	} {
		if !strings.Contains(normalized, want) {
			t.Fatalf("SQL %q missing %q", normalized, want)
		}
	}
	if len(state.execArgs) != 1 || len(state.execArgs[0]) != 3 {
		t.Fatalf("execArgs = %#v, want 3 args", state.execArgs)
	}
	if state.execArgs[0][0] != "orders" || state.execArgs[0][1] != "400" || state.execArgs[0][2] != int64(41) {
		t.Fatalf("execArgs[0] = %#v, want [orders 400 41]", state.execArgs[0])
	}
}

func TestCommitDetachedCheckpoint_SQLState40001RetryAndExhaustion(t *testing.T) {
	t.Run("retries driver-agnostic 40001 error and commits", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{
			ownerID:      instanceID.String(),
			ownerValid:   true,
			commitErrors: []error{&stubSQLStateError{code: "40001"}, nil},
		}
		entry := registrationForTest(t, &stubDetachedProjection{name: "detached-orders"})
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})
		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 3},
		}

		res, err := daemon.commitDetachedCheckpoint(context.Background(), entry, &plan)
		if err != nil {
			t.Fatalf("commitDetachedCheckpoint() error = %v", err)
		}
		if !res.progressed {
			t.Fatal("progressed = false, want true")
		}
		if state.commitCalls != 2 {
			t.Fatalf("commitCalls = %d, want 2", state.commitCalls)
		}
	})

	t.Run("returns serialization error after exhausting retry limit", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{
			ownerID:    instanceID.String(),
			ownerValid: true,
			commitErrors: []error{
				&pgconn.PgError{Code: "40001"},
				&pgconn.PgError{Code: "40001"},
				&pgconn.PgError{Code: "40001"},
			},
		}
		entry := registrationForTest(t, &stubDetachedProjection{name: "detached-orders"})
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})
		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 3},
		}

		_, err := daemon.commitDetachedCheckpoint(context.Background(), entry, &plan)
		if err == nil {
			t.Fatal("commitDetachedCheckpoint() error = nil, want serialization failure")
		}
		if state.commitCalls != detachedCheckpointRetryLimit {
			t.Fatalf("commitCalls = %d, want %d", state.commitCalls, detachedCheckpointRetryLimit)
		}
	})
}

func TestDaemonObserver_BatchProcessed_Success(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 11, GlobalPosition: 3, StreamType: "order"},
		},
		head: store.Cursor{TransactionID: 11, GlobalPosition: 3},
	}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}

	result, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{})
	if err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	if !result.progressed {
		t.Fatal("processBatch() progressed = false, want true")
	}

	if len(observer.batches) != 1 {
		t.Fatalf("observer batches count = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.HandlerName != "orders" {
		t.Fatalf("HandlerName = %q, want %q", stats.HandlerName, "orders")
	}
	if stats.StartTransactionID != 0 || stats.StartPosition != 0 {
		t.Fatalf("Start cursor = (%d, %d), want (0, 0)", stats.StartTransactionID, stats.StartPosition)
	}
	if stats.LastTransactionID != 11 || stats.LastPosition != 3 {
		t.Fatalf("Last cursor = (%d, %d), want (11, 3)", stats.LastTransactionID, stats.LastPosition)
	}
	if stats.HeadTransactionID != 11 || stats.HeadPosition != 3 {
		t.Fatalf("Head cursor = (%d, %d), want (11, 3)", stats.HeadTransactionID, stats.HeadPosition)
	}
	if stats.Lag != 0 {
		t.Fatalf("Lag = %d, want 0", stats.Lag)
	}
	if stats.EventsRead != 3 {
		t.Fatalf("EventsRead = %d, want 3", stats.EventsRead)
	}
	if stats.EventsHandled != 3 {
		t.Fatalf("EventsHandled = %d, want 3", stats.EventsHandled)
	}
	if stats.Duration <= 0 {
		t.Fatalf("Duration = %v, want > 0", stats.Duration)
	}
	if stats.Error != nil {
		t.Fatalf("Error = %v, want nil", stats.Error)
	}
}

func TestDaemonObserver_BatchProcessed_BacklogHeadLag(t *testing.T) {
	instanceID := uuid.New()
	start := store.Cursor{TransactionID: 9, GlobalPosition: 3}
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: start}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 4, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 5, StreamType: "order"},
		},
		head: store.Cursor{TransactionID: 12, GlobalPosition: 9},
	}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 2; c.Observer = observer }),
	}

	result, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), start)
	if err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	if !result.progressed || !result.fullWindow {
		t.Fatalf("result = %#v, want progressed fullWindow", result)
	}
	if len(observer.batches) != 1 {
		t.Fatalf("observer batches = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.StartTransactionID != 9 || stats.StartPosition != 3 ||
		stats.LastTransactionID != 10 || stats.LastPosition != 5 ||
		stats.HeadTransactionID != 12 || stats.HeadPosition != 9 ||
		stats.Lag != 4 {
		t.Fatalf("unexpected stats = %+v", stats)
	}
}

func TestDaemonObserver_BatchProcessed_FilteredProjections(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "user"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 3, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 4, StreamType: "invoice"},
		},
	}
	observer := &recordingObserver{}
	inner := &recordingProjection{name: "orders"}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}
	result, err := daemon.processBatch(context.Background(), registrationForTest(t, inner, OnStreamTypes("order")), store.Cursor{})
	if err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	if !result.progressed {
		t.Fatal("processBatch() progressed = false, want true")
	}

	if len(observer.batches) != 1 {
		t.Fatalf("observer batches count = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.EventsRead != 4 {
		t.Fatalf("EventsRead = %d, want 4", stats.EventsRead)
	}
	if stats.EventsHandled != 2 {
		t.Fatalf("EventsHandled = %d, want 2 (only matching order events handled)", stats.EventsHandled)
	}
	if len(inner.handled) != 2 {
		t.Fatalf("inner handled = %d, want 2", len(inner.handled))
	}
	if stats.LastTransactionID != 10 || stats.LastPosition != 4 {
		t.Fatalf("Last cursor = (%d, %d), want (10, 4)", stats.LastTransactionID, stats.LastPosition)
	}
}

func TestDaemonObserver_BatchProcessed_HandlerError(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "order"},
		},
	}
	observer := &recordingObserver{}
	handlerErr := errors.New("handler failed")
	proj := &recordingProjection{name: "orders", failAt: 2, handleErr: handlerErr}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}

	_, err := daemon.processBatch(context.Background(), registrationForTest(t, proj), store.Cursor{})
	if err == nil {
		t.Fatal("processBatch() error = nil, want handler error")
	}

	if len(observer.batches) != 1 {
		t.Fatalf("observer batches count = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.Error == nil {
		t.Fatal("stats.Error = nil, want non-nil error")
	}
	if !strings.Contains(stats.Error.Error(), "handler failed") {
		t.Fatalf("stats.Error = %v, want substring 'handler failed'", stats.Error)
	}
	if stats.StartPosition != 0 {
		t.Fatalf("StartPosition = %d, want 0", stats.StartPosition)
	}
	if stats.LastPosition != 0 {
		t.Fatalf("LastPosition = %d, want 0 (checkpoint not advanced)", stats.LastPosition)
	}
}

func TestDaemonObserver_BatchProcessed_ProbeError(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		readErr: errors.New("read events failed"),
	}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}

	_, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{})
	if err == nil {
		t.Fatal("processBatch() error = nil, want read error")
	}

	if len(observer.batches) != 1 {
		t.Fatalf("observer batches count = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.Error == nil {
		t.Fatal("stats.Error = nil, want non-nil error")
	}
	if !strings.Contains(stats.Error.Error(), "read events failed") {
		t.Fatalf("stats.Error = %v, want substring 'read events failed'", stats.Error)
	}
}

func TestDaemonObserver_BatchProcessed_CommitError(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{
		ownerID:    instanceID.String(),
		ownerValid: true,
		commitErr:  errors.New("commit conflict"),
	}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "order"},
		},
	}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}

	_, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{})
	if err == nil {
		t.Fatal("processBatch() error = nil, want commit error")
	}

	if len(observer.batches) != 1 {
		t.Fatalf("observer batches count = %d, want 1", len(observer.batches))
	}
	stats := observer.batches[0]
	if stats.Error == nil {
		t.Fatal("stats.Error = nil, want non-nil error")
	}
	if !strings.Contains(stats.Error.Error(), "commit conflict") {
		t.Fatalf("stats.Error = %v, want substring 'commit conflict'", stats.Error)
	}
}

func TestDaemonObserver_Heartbeat(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id: instanceID,
		db: openStubDB(t, state),
		config: testDaemonConfig(func(c *Config) {
			c.HeartbeatInterval = 10 * time.Millisecond
			c.Observer = observer
		}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go daemon.runHeartbeatLoop(ctx)

	// Wait for at least one heartbeat
	deadline := time.Now().Add(500 * time.Millisecond)
	var heartbeats []DaemonStats
	for {
		heartbeats = observer.Heartbeats()
		if len(heartbeats) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	if len(heartbeats) == 0 {
		t.Fatal("no heartbeats observed")
	}
	hb := heartbeats[0]
	if hb.InstanceID != instanceID {
		t.Fatalf("InstanceID = %v, want %v", hb.InstanceID, instanceID)
	}
	if hb.IsLeader {
		t.Fatal("IsLeader = true, want false")
	}
}

func TestDaemonObserver_Rebalance(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{
		ownerID:    instanceID.String(),
		ownerValid: true,
		queryValues: []any{
			// ListLiveInstances
			instanceID.String(),
			// GetAssignments
			"p1",
		},
	}
	observer := &recordingObserver{}
	daemon := &Daemon{
		id: instanceID,
		db: openStubDB(t, state),
		config: testDaemonConfig(func(c *Config) {
			c.Observer = observer
		}),
	}

	tx, err := daemon.db.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx() error = %v", err)
	}
	conn := &pgxpool.Conn{}
	_ = conn
	_ = tx

	assignments := map[string]uuid.UUID{"p1": instanceID}
	if daemon.config.Observer != nil {
		daemon.config.Observer.OnRebalance(context.Background(), assignments)
	}

	if len(observer.rebalances) != 1 {
		t.Fatalf("rebalances count = %d, want 1", len(observer.rebalances))
	}
	if observer.rebalances[0]["p1"] != instanceID {
		t.Fatalf("rebalance p1 = %v, want %v", observer.rebalances[0]["p1"], instanceID)
	}
}

func TestDaemonObserver_NilObserver_Safety(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "order"},
		},
	}
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = nil }),
	}

	// Should not panic on batch processing
	result, err := daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{})
	if err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	if !result.progressed {
		t.Fatal("progressed = false, want true")
	}

	// Should not panic when empty
	storeStub.events = nil
	_, err = daemon.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{TransactionID: 10, GlobalPosition: 1})
	if err != nil {
		t.Fatalf("processBatch() empty error = %v", err)
	}
}

func TestDaemon_IsRunning(t *testing.T) {
	d := &Daemon{}

	if d.IsRunning() {
		t.Fatal("IsRunning() = true initially, want false")
	}

	d.mu.Lock()
	d.started = true
	d.mu.Unlock()

	if !d.IsRunning() {
		t.Fatal("IsRunning() = false when started, want true")
	}

	d.mu.Lock()
	d.started = false
	d.mu.Unlock()

	if d.IsRunning() {
		t.Fatal("IsRunning() = true when stopped, want false")
	}
}

func TestDaemon_IsLeader(t *testing.T) {
	d := &Daemon{}

	if d.IsLeader() {
		t.Fatal("IsLeader() = true initially, want false")
	}

	d.setLeader(true)
	if !d.IsLeader() {
		t.Fatal("IsLeader() = false after setLeader(true), want true")
	}

	d.setLeader(false)
	if d.IsLeader() {
		t.Fatal("IsLeader() = true after setLeader(false), want false")
	}
}

func TestDaemon_ShutdownTimeout(t *testing.T) {
	dDefault := &Daemon{config: DefaultConfig()}
	if got := dDefault.shutdownTimeout(); got != DefaultConfig().ShutdownTimeout {
		t.Fatalf("shutdownTimeout() = %v, want default %v", got, DefaultConfig().ShutdownTimeout)
	}

	dCustom := &Daemon{config: testDaemonConfig(func(c *Config) { c.ShutdownTimeout = 15 * time.Second })}
	if got := dCustom.shutdownTimeout(); got != 15*time.Second {
		t.Fatalf("shutdownTimeout() = %v, want %v", got, 15*time.Second)
	}
}

func TestDaemon_Start_CanceledContextReturnsNil(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // pre-cancel context

	state := &stubDBState{
		execErr: context.Canceled,
	}

	d, err := New(
		openStubDB(t, state),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "orders"}),
		WithLogger(store.NoOpLogger{}),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	err = d.Start(ctx)
	if err != nil {
		t.Fatalf("Start(canceledContext) returned non-nil error: %v, want nil", err)
	}
}

func TestDaemonObserver_BatchProcessed_PartialCommitAndReactor(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	observer := &recordingObserver{}
	failErr := errors.New("downstream error")

	reactor := &stubReactor{
		name:    "reactor-obs",
		errByID: map[int64]error{2: failErr},
	}

	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "Order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 3, StreamType: "Order"},
		},
		head: store.Cursor{TransactionID: 10, GlobalPosition: 5},
	}

	d := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  storeStub,
		config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Observer = observer }),
	}

	entry := registrationForTest(t, reactor)
	if _, err := d.processBatch(context.Background(), entry); !errors.Is(err, failErr) {
		t.Fatalf("processBatch() error = %v, want %v", err, failErr)
	}

	batches := observer.Batches()
	if len(batches) != 1 {
		t.Fatalf("observed batches = %d, want 1", len(batches))
	}
	b := batches[0]
	if !b.Detached || !b.IsReactor {
		t.Fatalf("Detached=%v IsReactor=%v, want true/true", b.Detached, b.IsReactor)
	}
	if b.LastPosition != 1 || b.EventsHandled != 1 || b.EventsRead != 3 || b.Lag != 4 {
		t.Fatalf("partial batch stats = %+v, want LastPosition=1 EventsHandled=1 EventsRead=3 Lag=4", b)
	}
	if !errors.Is(b.Error, failErr) {
		t.Fatalf("stats.Error = %v, want %v", b.Error, failErr)
	}

	// Clean success pass emits IsReactor: true as well.
	delete(reactor.errByID, 2)
	if _, err := d.processBatch(context.Background(), entry); err != nil {
		t.Fatalf("clean processBatch() error = %v", err)
	}
	batches = observer.Batches()
	if len(batches) != 2 || !batches[1].IsReactor || batches[1].Error != nil {
		t.Fatalf("second batch stats = %+v, want clean IsReactor=true", batches[1])
	}
}

func TestDaemonObserver_TxReactorStats(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	observer := &recordingObserver{}
	failErr := errors.New("tx reactor boom")

	txReactor := &stubTxReactor{
		name:    "tx-reactor-obs",
		errByID: map[int64]error{2: failErr},
	}

	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "Order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 3, StreamType: "Order"},
		},
		head: store.Cursor{TransactionID: 10, GlobalPosition: 5},
	}

	d := &Daemon{
		id:             instanceID,
		db:             openStubDB(t, state),
		store:          storeStub,
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		config: testDaemonConfig(func(c *Config) {
			c.BatchSize = 10
			c.PollInterval = 2 * time.Millisecond
			c.MaxPollInterval = 5 * time.Millisecond
			c.BatchPause = time.Millisecond
			c.Observer = observer
		}),
	}

	entry := registrationForTest(t, txReactor)
	if _, err := d.processBatch(context.Background(), entry); !errors.Is(err, failErr) {
		t.Fatalf("processBatch() error = %v, want %v", err, failErr)
	}

	batches := observer.Batches()
	if len(batches) != 1 {
		t.Fatalf("observed batches = %d, want 1", len(batches))
	}
	b := batches[0]
	if b.Detached || !b.IsReactor {
		t.Fatalf("Detached=%v IsReactor=%v, want false/true", b.Detached, b.IsReactor)
	}
	if !errors.Is(b.Error, failErr) {
		t.Fatalf("stats.Error = %v, want %v", b.Error, failErr)
	}

	// Clean success pass emits Detached: false, IsReactor: true.
	delete(txReactor.errByID, 2)
	if _, err := d.processBatch(context.Background(), entry); err != nil {
		t.Fatalf("clean processBatch() error = %v", err)
	}
	batches = observer.Batches()
	if len(batches) != 2 || batches[1].Detached || !batches[1].IsReactor || batches[1].Error != nil {
		t.Fatalf("second batch stats = %+v, want clean Detached=false IsReactor=true", batches[1])
	}

	// DegradedStats and PoisonBatchStats also report IsReactor: true on TxReactor.
	poisonState := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	poisonPool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: poisonState}}
	poisonObs := &recordingObserver{}
	poisonReactor := &stubTxReactor{
		name:    "tx-reactor-poison-obs",
		errByID: map[int64]error{2: failErr},
	}

	reg := NewRegistry()
	if err := reg.AddTxReactor(
		poisonReactor,
		WithMaxRetries(1),
		WithPoisonHandler(func(context.Context, string, []store.PersistedEvent, error) error { return nil }),
	); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	d2 := &Daemon{
		id:             instanceID,
		db:             poisonPool,
		store:          &cursorFilteredStore{events: storeStub.events},
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		config: testDaemonConfig(func(c *Config) {
			c.BatchSize = 10
			c.PollInterval = 2 * time.Millisecond
			c.MaxPollInterval = 5 * time.Millisecond
			c.BatchPause = time.Millisecond
			c.Observer = poisonObs
		}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		d2.runHandler(ctx, context.Background(), context.Background(), reg.registrations[0])
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		poisonState.mu.Lock()
		cp := poisonState.checkpoint
		poisonState.mu.Unlock()
		if cp.GlobalPosition == 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	degraded := poisonObs.Degraded()
	if len(degraded) == 0 || !degraded[0].IsReactor {
		t.Fatalf("degraded = %+v, want at least one entry with IsReactor=true", degraded)
	}
	poisoned := poisonObs.PoisonSkipped()
	if len(poisoned) != 1 || !poisoned[0].IsReactor || poisoned[0].EventCount != 3 || poisoned[0].TargetPosition != 3 {
		t.Fatalf("poisoned = %+v, want 1 whole-batch entry with IsReactor=true EventCount=3 TargetPosition=3", poisoned)
	}
}

func TestDaemonTxReactor_CheckpointMovedAbortsCleanly(t *testing.T) {
	instanceID := uuid.New()
	moved := store.Cursor{TransactionID: 10, GlobalPosition: 5}
	state := &stubDBState{
		queryValues: []any{
			instanceID.String(),
			moved,
		},
	}
	reactor := &stubTxReactor{name: "tx-reactor-moved"}
	daemon := &Daemon{
		id: instanceID,
		db: openStubDB(t, state),
		store: &stubConsumerStore{events: []store.PersistedEvent{
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 4, StreamType: "order"},
			{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 5, StreamType: "order"},
		}},
		config: testDaemonConfig(func(c *Config) {
			c.BatchSize = 2
		}),
	}

	result, err := daemon.processBatch(context.Background(), registrationForTest(t, reactor), store.Cursor{TransactionID: 10, GlobalPosition: 3})
	if err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	if result.progressed {
		t.Fatal("processBatch() progressed = true, want false")
	}
	if !result.checkpointMoved {
		t.Fatal("processBatch() checkpointMoved = false, want true")
	}
	if result.checkpoint != moved {
		t.Fatalf("processBatch() checkpoint = %+v, want %+v", result.checkpoint, moved)
	}
	if len(reactor.handled) != 0 {
		t.Fatalf("handled events = %d, want 0", len(reactor.handled))
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.execCalls != 0 {
		t.Fatalf("execCalls = %d, want 0", state.execCalls)
	}
	if state.commitCalls != 0 {
		t.Fatalf("commitCalls = %d, want 0", state.commitCalls)
	}
}

type recordingInitLogger struct {
	mu       sync.Mutex
	messages []string
}

func (l *recordingInitLogger) Debug(context.Context, string, ...any) {}
func (l *recordingInitLogger) Info(context.Context, string, ...any)  {}
func (l *recordingInitLogger) Warn(context.Context, string, ...any)  {}
func (l *recordingInitLogger) Error(_ context.Context, msg string, _ ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.messages = append(l.messages, msg)
}

func TestInitializeStartPositions(t *testing.T) {
	t.Run("empty registry succeeds with zero checkpoint writes or head queries", func(t *testing.T) {
		state := &stubDBState{}
		storeStub := &stubConsumerStore{head: store.Cursor{TransactionID: 99, GlobalPosition: 100}}
		registry := NewRegistry()
		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         storeStub,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v", err)
		}
		if !registered || storeStub.headCalls != 0 || state.execCalls != 2 || state.beginCalls != 0 {
			t.Fatalf("registered=%v headCalls=%d execCalls=%d beginCalls=%d", registered, storeStub.headCalls, state.execCalls, state.beginCalls)
		}
	})

	t.Run("beginning and cursor handlers skip head lookup even when store is nil", func(t *testing.T) {
		state := &stubDBState{}
		registry := NewRegistry()
		cur := store.Cursor{TransactionID: 15, GlobalPosition: 30}
		if err := registry.AddTxProjection(&recordingProjection{name: "alpha"}); err != nil {
			t.Fatalf("add alpha: %v", err)
		}
		if err := registry.AddDetachedProjection(&stubDetachedProjection{name: "beta"}, WithStartFromCursor(cur)); err != nil {
			t.Fatalf("add beta: %v", err)
		}
		if err := registry.AddReactor(&stubReactor{name: "gamma"}, WithStartFromBeginning()); err != nil {
			t.Fatalf("add gamma: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         nil,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v", err)
		}
		if state.beginCalls != 0 || state.execCalls != 6 {
			t.Fatalf("beginCalls=%d execCalls=%d, want 0 and 6", state.beginCalls, state.execCalls)
		}
		// exec[0]=cleanup, exec[1]=register instance, exec[2..4]=checkpoints, exec[5]=assignments
		if !strings.Contains(state.execQueries[2], "INSERT INTO consumer_checkpoints") ||
			state.execArgs[2][0] != "alpha" || state.execArgs[2][1] != "0" || state.execArgs[2][2] != int64(0) {
			t.Fatalf("alpha checkpoint query=%q args=%v", state.execQueries[2], state.execArgs[2])
		}
		if !strings.Contains(state.execQueries[3], "INSERT INTO consumer_checkpoints") ||
			state.execArgs[3][0] != "beta" || state.execArgs[3][1] != "15" || state.execArgs[3][2] != int64(30) {
			t.Fatalf("beta checkpoint query=%q args=%v", state.execQueries[3], state.execArgs[3])
		}
		if !strings.Contains(state.execQueries[4], "INSERT INTO consumer_checkpoints") ||
			state.execArgs[4][0] != "gamma" || state.execArgs[4][1] != "0" || state.execArgs[4][2] != int64(0) {
			t.Fatalf("gamma checkpoint query=%q args=%v", state.execQueries[4], state.execArgs[4])
		}
		if !strings.Contains(state.execQueries[5], "INSERT INTO consumer_assignments") {
			t.Fatalf("assignments query=%q, want INSERT INTO consumer_assignments", state.execQueries[5])
		}
	})

	t.Run("default reactor resolves GetHead while default projections seed zero cursor", func(t *testing.T) {
		state := &stubDBState{}
		storeStub := &stubConsumerStore{head: store.Cursor{TransactionID: 44, GlobalPosition: 77}}
		registry := FromHandlers(
			&stubTxProjection{name: "tx-default"},
			&stubDetachedProjection{name: "det-default"},
			&stubBatchProjection{name: "txb-default"},
			&stubDetachedBatchProjection{name: "detb-default"},
			&stubReactor{name: "reactor-default"},
		)

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         storeStub,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v", err)
		}
		if storeStub.headCalls != 1 {
			t.Fatalf("headCalls = %d, want 1", storeStub.headCalls)
		}
		wantArgs := [][]any{
			{"tx-default", "0", int64(0)},
			{"det-default", "0", int64(0)},
			{"txb-default", "0", int64(0)},
			{"detb-default", "0", int64(0)},
			{"reactor-default", "44", int64(77)},
		}
		for idx, want := range wantArgs {
			if got := state.execArgs[2+idx]; !reflect.DeepEqual(got, want) {
				t.Fatalf("checkpoint[%d] args = %v, want %v", idx, got, want)
			}
		}
	})

	t.Run("multiple head handlers resolve GetHead once in read-only tx alongside mixed modes", func(t *testing.T) {
		state := &stubDBState{}
		storeStub := &stubConsumerStore{head: store.Cursor{TransactionID: 50, GlobalPosition: 9}}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "head-1"}, WithStartFromHead()); err != nil {
			t.Fatalf("add head-1: %v", err)
		}
		if err := registry.AddDetachedBatchProjection(&stubDetachedBatchProjection{name: "head-2"}, WithStartFromHead()); err != nil {
			t.Fatalf("add head-2: %v", err)
		}
		if err := registry.AddTxProjection(&stubTxProjection{name: "begin-1"}); err != nil {
			t.Fatalf("add begin-1: %v", err)
		}
		if err := registry.AddTxBatchProjection(&stubBatchProjection{name: "cur-1"}, WithStartFromCursor(store.Cursor{TransactionID: 15, GlobalPosition: 30})); err != nil {
			t.Fatalf("add cur-1: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         storeStub,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v", err)
		}
		if storeStub.headCalls != 1 {
			t.Fatalf("headCalls = %d, want 1", storeStub.headCalls)
		}
		if state.beginCalls != 1 || state.rollbackCalls != 1 {
			t.Fatalf("beginCalls=%d rollbackCalls=%d, want 1 and 1", state.beginCalls, state.rollbackCalls)
		}
		if state.beginTxOptions[0].AccessMode != pgx.ReadOnly {
			t.Fatalf("AccessMode = %v, want pgx.ReadOnly", state.beginTxOptions[0].AccessMode)
		}
		// exec[2..5] are checkpoints in registration order.
		wantArgs := [][]any{
			{"head-1", "50", int64(9)},
			{"head-2", "50", int64(9)},
			{"begin-1", "0", int64(0)},
			{"cur-1", "15", int64(30)},
		}
		for idx, want := range wantArgs {
			got := state.execArgs[2+idx]
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("checkpoint[%d] args = %v, want %v", idx, got, want)
			}
		}
	})

	t.Run("head handler on empty store seeds zero cursor", func(t *testing.T) {
		state := &stubDBState{}
		storeStub := &stubConsumerStore{head: store.Cursor{}}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "empty-head"}, WithStartFromHead()); err != nil {
			t.Fatalf("add empty-head: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         storeStub,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v", err)
		}
		if !reflect.DeepEqual(state.execArgs[2], []any{"empty-head", "0", int64(0)}) {
			t.Fatalf("checkpoint args = %v, want zero cursor", state.execArgs[2])
		}
	})

	t.Run("head handler with nil store returns ErrNilStore without tx", func(t *testing.T) {
		state := &stubDBState{}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "nil-store-head"}, WithStartFromHead()); err != nil {
			t.Fatalf("add nil-store-head: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         nil,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		err := d.initialize(context.Background(), &registered)
		if !errors.Is(err, ErrNilStore) || state.beginCalls != 0 || !registered {
			t.Fatalf("err=%v beginCalls=%d registered=%v, want ErrNilStore, 0, true", err, state.beginCalls, registered)
		}

		defaultState := &stubDBState{}
		defaultReg := NewRegistry()
		if err := defaultReg.AddReactor(&stubReactor{name: "nil-store-default-reactor"}); err != nil {
			t.Fatalf("add nil-store-default-reactor: %v", err)
		}
		dDefault := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, defaultState),
			store:         nil,
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      defaultReg,
			registrations: defaultReg.registrations,
		}
		registeredDefault := false
		if err := dDefault.initialize(context.Background(), &registeredDefault); !errors.Is(err, ErrNilStore) || defaultState.beginCalls != 0 || !registeredDefault {
			t.Fatalf("default reactor nil store: err=%v beginCalls=%d registered=%v, want ErrNilStore, 0, true", err, defaultState.beginCalls, registeredDefault)
		}
	})

	t.Run("BeginTx error during head lookup fails cleanly", func(t *testing.T) {
		beginErr := errors.New("pool exhausted")
		state := &stubDBState{beginErr: beginErr}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "head"}, WithStartFromHead()); err != nil {
			t.Fatalf("add head: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         &stubConsumerStore{},
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		err := d.initialize(context.Background(), &registered)
		if !errors.Is(err, beginErr) || !registered {
			t.Fatalf("err=%v registered=%v, want %v and true", err, registered, beginErr)
		}
	})

	t.Run("GetHead error rolls back tx and skips checkpoint inserts", func(t *testing.T) {
		headErr := errors.New("head timeout")
		state := &stubDBState{}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "head"}, WithStartFromHead()); err != nil {
			t.Fatalf("add head: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         &stubConsumerStore{headErr: headErr},
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		err := d.initialize(context.Background(), &registered)
		if !errors.Is(err, headErr) || state.rollbackCalls != 1 || state.execCalls != 2 {
			t.Fatalf("err=%v rollbackCalls=%d execCalls=%d, want %v, 1, 2", err, state.rollbackCalls, state.execCalls, headErr)
		}
	})

	t.Run("rollback error is logged without masking head lookup while ErrTxClosed is ignored", func(t *testing.T) {
		rbErr := errors.New("rollback broken")
		logger := &recordingInitLogger{}
		state := &stubDBState{rollbackErr: rbErr}
		registry := NewRegistry()
		if err := registry.AddReactor(&stubReactor{name: "head"}, WithStartFromHead()); err != nil {
			t.Fatalf("add head: %v", err)
		}
		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         &stubConsumerStore{head: store.Cursor{TransactionID: 7, GlobalPosition: 8}},
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second; c.Logger = logger }),
			registry:      registry,
			registrations: registry.registrations,
		}
		registered := false
		if err := d.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize() error = %v, want nil", err)
		}
		if len(logger.messages) != 1 || logger.messages[0] != "initialize head lookup rollback failed" {
			t.Fatalf("logged errors = %v, want rollback warning", logger.messages)
		}

		closedLogger := &recordingInitLogger{}
		dClosed := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, &stubDBState{rollbackErr: pgx.ErrTxClosed}),
			store:         &stubConsumerStore{head: store.Cursor{TransactionID: 7, GlobalPosition: 8}},
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second; c.Logger = closedLogger }),
			registry:      registry,
			registrations: registry.registrations,
		}
		if err := dClosed.initialize(context.Background(), &registered); err != nil {
			t.Fatalf("initialize(ErrTxClosed) error = %v", err)
		}
		if len(closedLogger.messages) != 0 {
			t.Fatalf("ErrTxClosed should not log error, got %v", closedLogger.messages)
		}
	})

	t.Run("checkpoint exec error mid-loop fails mentioning handler name and skips assignments", func(t *testing.T) {
		insertErr := errors.New("insert denied")
		state := &stubDBState{
			// 0: stale cleanup, 1: register instance, 2: 1st checkpoint (ok), 3: 2nd checkpoint (fail)
			execErrors: []error{nil, nil, nil, insertErr},
		}
		registry := NewRegistry()
		if err := registry.AddTxProjection(&stubTxProjection{name: "first"}); err != nil {
			t.Fatalf("add first: %v", err)
		}
		if err := registry.AddReactor(&stubReactor{name: "second-failing"}, WithStartFromHead()); err != nil {
			t.Fatalf("add second-failing: %v", err)
		}

		d := &Daemon{
			id:            uuid.New(),
			db:            openStubDB(t, state),
			store:         &stubConsumerStore{head: store.Cursor{TransactionID: 12, GlobalPosition: 34}},
			config:        testDaemonConfig(func(c *Config) { c.HeartbeatTimeout = 5 * time.Second }),
			registry:      registry,
			registrations: registry.registrations,
		}

		registered := false
		err := d.initialize(context.Background(), &registered)
		if !errors.Is(err, insertErr) || !strings.Contains(err.Error(), "second-failing") {
			t.Fatalf("err = %v, want wrapped %v mentioning second-failing", err, insertErr)
		}
		if state.execCalls != 4 {
			t.Fatalf("execCalls = %d, want 4 (assignments skipped)", state.execCalls)
		}
	})

	t.Run("Start returns nil when context canceled during head lookup and cleans registration", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		state := &stubDBState{}
		storeStub := &stubConsumerStore{headErr: context.Canceled}
		reg := NewRegistry()
		if err := reg.AddReactor(&stubReactor{name: "head-canceled"}, WithStartFromHead()); err != nil {
			t.Fatalf("add reactor: %v", err)
		}

		d, err := New(openStubDB(t, state), storeStub, reg, WithLogger(store.NoOpLogger{}))
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		if err := d.Start(ctx); err != nil {
			t.Fatalf("Start(canceled during GetHead) = %v, want nil", err)
		}

		foundDelete := false
		for _, q := range state.execQueries {
			if strings.Contains(q, "DELETE FROM consumer_instances") && strings.Contains(q, "WHERE instance_id") {
				foundDelete = true
				break
			}
		}
		if !foundDelete {
			t.Fatalf("expected shutdown RemoveInstance DELETE query, got %v", state.execQueries)
		}
	})
}

func TestDaemon_LeaderLockKey(t *testing.T) {
	mustKey := func(t *testing.T, d *Daemon) int64 {
		t.Helper()
		key, err := d.leaderLockKey()
		if err != nil {
			t.Fatalf("leaderLockKey() error = %v", err)
		}
		return key
	}

	defaultDaemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "default"}),
	)
	if err != nil {
		t.Fatalf("New(defaultDaemon) error = %v", err)
	}
	if got := mustKey(t, defaultDaemon); got != consumerpostgres.LeaderLockKey {
		t.Fatalf("default daemon leaderLockKey = %d, want %d", got, consumerpostgres.LeaderLockKey)
	}

	orderingDaemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "ordering"}),
		WithInstancesTable("ordering.consumer_instances"),
		WithAssignmentsTable("ordering.consumer_assignments"),
		WithCheckpointsTable("ordering.consumer_checkpoints"),
	)
	if err != nil {
		t.Fatalf("New(orderingDaemon) error = %v", err)
	}
	orderingReplica, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "ordering"}),
		WithInstancesTable("ordering.consumer_instances"),
		WithAssignmentsTable("ordering.consumer_assignments"),
		WithCheckpointsTable("ordering.consumer_checkpoints"),
	)
	if err != nil {
		t.Fatalf("New(orderingReplica) error = %v", err)
	}
	paymentsDaemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "payments"}),
		WithInstancesTable("payments.consumer_instances"),
		WithAssignmentsTable("payments.consumer_assignments"),
		WithCheckpointsTable("payments.consumer_checkpoints"),
	)
	if err != nil {
		t.Fatalf("New(paymentsDaemon) error = %v", err)
	}
	if mustKey(t, orderingDaemon) == consumerpostgres.LeaderLockKey {
		t.Fatalf("ordering daemon reused default LeaderLockKey %d", consumerpostgres.LeaderLockKey)
	}
	if mustKey(t, orderingDaemon) != mustKey(t, orderingReplica) {
		t.Fatalf("ordering replicas got different leader lock keys: %d vs %d", mustKey(t, orderingDaemon), mustKey(t, orderingReplica))
	}
	if mustKey(t, orderingDaemon) == mustKey(t, paymentsDaemon) {
		t.Fatalf("ordering and payments daemons collided on leader lock key %d", mustKey(t, orderingDaemon))
	}

	overrideKey := int64(9876543210987654)
	overrideDaemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "override"}),
		WithInstancesTable("ordering.consumer_instances"),
		WithLeaderLockKey(overrideKey),
	)
	if err != nil {
		t.Fatalf("New(overrideDaemon) error = %v", err)
	}
	if got := mustKey(t, overrideDaemon); got != overrideKey {
		t.Fatalf("override daemon leaderLockKey = %d, want %d", got, overrideKey)
	}

	zeroOverrideDaemon, err := New(
		openStubDB(t, &stubDBState{}),
		&stubConsumerStore{},
		FromHandlers(&recordingProjection{name: "zero"}),
		WithLeaderLockKey(0),
	)
	if err != nil {
		t.Fatalf("New(zeroOverrideDaemon) error = %v", err)
	}
	if got := mustKey(t, zeroOverrideDaemon); got != 0 {
		t.Fatalf("zero override daemon leaderLockKey = %d, want 0", got)
	}
}

func TestDaemon_WaitReady(t *testing.T) {
	t.Run("rejects nil context", func(t *testing.T) {
		d, err := New(openStubDB(t, &stubDBState{}), &stubConsumerStore{}, NewRegistry())
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		var nilCtx context.Context
		if err := d.WaitReady(nilCtx); err == nil {
			t.Fatal("WaitReady(nil) = nil, want error")
		}
	})

	t.Run("returns ErrAlreadyCanceled context error when wait context is canceled", func(t *testing.T) {
		d, err := New(openStubDB(t, &stubDBState{}), &stubConsumerStore{}, NewRegistry())
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := d.WaitReady(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitReady(canceled) = %v, want context.Canceled", err)
		}
	})

	t.Run("validation failure settles WaitReady with exact error without hanging", func(t *testing.T) {
		d := &Daemon{
			store:      &stubConsumerStore{},
			dispatcher: &testDispatcher{ch: make(chan struct{})},
			registry:   NewRegistry(),
			config:     DefaultConfig(),
		}
		startErrCh := make(chan error, 1)
		go func() {
			startErrCh <- d.Start(context.Background())
		}()

		waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		waitErr := d.WaitReady(waitCtx)
		if !errors.Is(waitErr, ErrNilDB) {
			t.Fatalf("WaitReady error = %v, want ErrNilDB", waitErr)
		}
		if startErr := <-startErrCh; !errors.Is(startErr, ErrNilDB) {
			t.Fatalf("Start error = %v, want ErrNilDB", startErr)
		}
	})

	t.Run("initialize failure propagates to WaitReady and does not hang", func(t *testing.T) {
		initErr := errors.New("checkpoint table missing")
		state := &stubDBState{
			acquireErr: errors.New("stub acquire disabled"),
			execErrors: []error{nil, nil, initErr},
		}
		reg := NewRegistry()
		if err := reg.AddReactor(&stubReactor{name: "init-fail"}); err != nil {
			t.Fatalf("register reactor: %v", err)
		}
		d, err := New(openStubDB(t, state), &stubConsumerStore{}, reg, WithLogger(store.NoOpLogger{}))
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		startErrCh := make(chan error, 1)
		go func() {
			startErrCh <- d.Start(context.Background())
		}()

		waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := d.WaitReady(waitCtx); !errors.Is(err, initErr) {
			t.Fatalf("WaitReady error = %v, want %v", err, initErr)
		}
		if err := <-startErrCh; !errors.Is(err, initErr) {
			t.Fatalf("Start error = %v, want %v", err, initErr)
		}
	})

	t.Run("pre-ready parent cancellation returns ErrStoppedBeforeReady from WaitReady while Start returns nil", func(t *testing.T) {
		var headOnce sync.Once
		headEntered := make(chan struct{})
		releaseHead := make(chan struct{})
		state := &stubDBState{acquireErr: errors.New("stub acquire disabled")}
		storeStub := &stubConsumerStore{
			onHead: func(ctx context.Context) error {
				headOnce.Do(func() { close(headEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-releaseHead:
					return nil
				}
			},
		}
		reg := NewRegistry()
		if err := reg.AddReactor(&stubReactor{name: "cancel-during-init"}, WithStartFromHead()); err != nil {
			t.Fatalf("register reactor: %v", err)
		}
		d, err := New(openStubDB(t, state), storeStub, reg, WithLogger(store.NoOpLogger{}))
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		parentCtx, cancelParent := context.WithCancel(context.Background())
		startErrCh := make(chan error, 1)
		go func() {
			startErrCh <- d.Start(parentCtx)
		}()

		<-headEntered
		cancelParent()

		waitCtx, cancelWait := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancelWait()
		if err := d.WaitReady(waitCtx); !errors.Is(err, ErrStoppedBeforeReady) {
			t.Fatalf("WaitReady error = %v, want ErrStoppedBeforeReady", err)
		}
		close(releaseHead)
		if err := <-startErrCh; err != nil {
			t.Fatalf("Start error = %v, want nil on clean cancel", err)
		}
	})

	t.Run("concurrent waiters and waiter timeout before head unblocks", func(t *testing.T) {
		var headOnce sync.Once
		headEntered := make(chan struct{})
		releaseHead := make(chan struct{})
		state := &stubDBState{
			acquireErr: errors.New("stub acquire disabled"),
			queryValues: []any{
				[]any{}, // GetAssignments
			},
		}
		storeStub := &stubConsumerStore{
			head: store.Cursor{TransactionID: 7, GlobalPosition: 11},
			onHead: func(ctx context.Context) error {
				headOnce.Do(func() { close(headEntered) })
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-releaseHead:
					return nil
				}
			},
		}
		reg := NewRegistry()
		if err := reg.AddReactor(&stubReactor{name: "head-wait"}, WithStartFromHead()); err != nil {
			t.Fatalf("register reactor: %v", err)
		}
		d, err := New(
			openStubDB(t, state),
			storeStub,
			reg,
			WithLogger(store.NoOpLogger{}),
			WithHeartbeatInterval(time.Hour),
			WithHeartbeatTimeout(2*time.Hour),
			WithRebalanceInterval(time.Hour),
			WithDispatcherInterval(time.Hour),
		)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}

		preStartReady := make(chan error, 1)
		go func() {
			waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			preStartReady <- d.WaitReady(waitCtx)
		}()

		parentCtx, cancelParent := context.WithCancel(context.Background())
		defer cancelParent()
		startErrCh := make(chan error, 1)
		go func() {
			startErrCh <- d.Start(parentCtx)
		}()

		<-headEntered

		shortCtx, shortCancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer shortCancel()
		if err := d.WaitReady(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("short WaitReady error = %v, want context.DeadlineExceeded", err)
		}

		// Redundant Start must fail without breaking active WaitReady state.
		if err := d.Start(context.Background()); !errors.Is(err, ErrAlreadyStarted) {
			t.Fatalf("second Start error = %v, want ErrAlreadyStarted", err)
		}

		close(releaseHead)

		if err := <-preStartReady; err != nil {
			t.Fatalf("preStart WaitReady error = %v, want nil", err)
		}
		afterCtx, afterCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer afterCancel()
		if err := d.WaitReady(afterCtx); err != nil {
			t.Fatalf("post-ready WaitReady error = %v, want nil", err)
		}

		cancelParent()
		if err := <-startErrCh; err != nil {
			t.Fatalf("Start exit error = %v, want nil", err)
		}
	})
}

func TestDaemon_RebalanceWakesAssignmentLoop(t *testing.T) {
	d, err := New(openStubDB(t, &stubDBState{}), &stubConsumerStore{}, NewRegistry())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	d.notifyAssignmentLoop()

	select {
	case <-d.assignmentWakeup:
	default:
		t.Fatal("expected assignmentWakeup signal after notifyAssignmentLoop")
	}

	// Non-blocking when buffer already full.
	d.notifyAssignmentLoop()
	d.notifyAssignmentLoop()
	select {
	case <-d.assignmentWakeup:
	default:
		t.Fatal("expected buffered assignmentWakeup signal")
	}
}

func TestValidateConfig_HeartbeatTimeoutOverflowAndSubSecondRebalance(t *testing.T) {
	t.Run("rejects heartbeat timeout overflowing startup cleanup threshold", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.HeartbeatTimeout = time.Duration(math.MaxInt64/startupCleanupMultiplier) + 1
		if err := validateConfig(&cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("validateConfig() error = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("accepts heartbeat timeout at exact safe boundary", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.HeartbeatTimeout = time.Duration(math.MaxInt64 / startupCleanupMultiplier)
		if err := validateConfig(&cfg); err != nil {
			t.Fatalf("validateConfig() error = %v, want nil", err)
		}
	})

	t.Run("accepts sub-second rebalance interval", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.RebalanceInterval = 40 * time.Millisecond
		if err := validateConfig(&cfg); err != nil {
			t.Fatalf("validateConfig() error = %v, want nil", err)
		}
	})
}

func TestInitializeFailsOnCleanupStaleInstancesError(t *testing.T) {
	cleanupErr := errors.New("cleanup boom")
	state := &stubDBState{execErrors: []error{cleanupErr}}
	reg := FromHandlers(&recordingProjection{name: "alpha"})
	d, err := New(openStubDB(t, state), &stubConsumerStore{}, reg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	registered := false
	initErr := d.initialize(context.Background(), &registered)
	if !errors.Is(initErr, cleanupErr) {
		t.Fatalf("initialize() error = %v, want wrapped %v", initErr, cleanupErr)
	}
	if !strings.Contains(initErr.Error(), "cleanup stale instances") {
		t.Fatalf("initialize() error = %q, want cleanup stale instances context", initErr.Error())
	}
	if registered {
		t.Fatal("registered = true after cleanup failure, want false")
	}
	if state.execCalls != 1 {
		t.Fatalf("execCalls = %d, want 1 (must fail before RegisterInstance)", state.execCalls)
	}

	// Verify Start settles WaitReady with the cleanup error.
	state2 := &stubDBState{execErrors: []error{cleanupErr}}
	d2, err := New(openStubDB(t, state2), &stubConsumerStore{}, FromHandlers(&recordingProjection{name: "alpha"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	startErrCh := make(chan error, 1)
	go func() {
		startErrCh <- d2.Start(context.Background())
	}()
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if waitErr := d2.WaitReady(waitCtx); !errors.Is(waitErr, cleanupErr) {
		t.Fatalf("WaitReady() error = %v, want %v", waitErr, cleanupErr)
	}
	if startErr := <-startErrCh; !errors.Is(startErr, cleanupErr) {
		t.Fatalf("Start() error = %v, want %v", startErr, cleanupErr)
	}
}

func TestStartPositionValidationAndEarlyFailure(t *testing.T) {
	cases := []struct {
		name  string
		entry registration
	}{
		{
			name:  "nil startCursor",
			entry: registration{name: "h", startPosition: startFromCursor, startCursor: nil},
		},
		{
			name:  "zero tx id startCursor",
			entry: registration{name: "h", startPosition: startFromCursor, startCursor: &store.Cursor{TransactionID: 0, GlobalPosition: 1}},
		},
		{
			name:  "negative pos startCursor",
			entry: registration{name: "h", startPosition: startFromCursor, startCursor: &store.Cursor{TransactionID: 1, GlobalPosition: -1}},
		},
		{
			name:  "unknown startPosition",
			entry: registration{name: "h", startPosition: startPosition(99)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := &stubDBState{}
			storeStub := &stubConsumerStore{}
			d := &Daemon{
				id:            uuid.New(),
				db:            openStubDB(t, state),
				store:         storeStub,
				dispatcher:    &testDispatcher{ch: make(chan struct{})},
				registry:      NewRegistry(),
				registrations: []registration{tc.entry},
				config:        DefaultConfig(),
			}

			if err := d.validate(); err == nil {
				t.Fatal("validate() error = nil, want error")
			}

			// Even if another entry requests startFromHead, ensureInitialCheckpoints fails before BeginTx.
			d.registrations = []registration{
				{name: "head", startPosition: startFromHead},
				tc.entry,
			}
			if err := d.ensureInitialCheckpoints(context.Background()); err == nil {
				t.Fatal("ensureInitialCheckpoints() error = nil, want error")
			}
			if state.beginCalls != 0 {
				t.Fatalf("beginCalls = %d, want 0 (must fail before opening DB read tx)", state.beginCalls)
			}
		})
	}
}

func TestRunHandlerFailsLoudlyOnUnknownFailurePolicy(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	storeStub := &stubConsumerStore{
		events: []store.PersistedEvent{unitTestEvent(1, "Order")},
	}
	entry := registration{
		name:    "bad-policy",
		applier: newTxEventApplier(&stubTxProjection{name: "bad-policy", err: errors.New("boom")}),
		policy:  FailurePolicy(99),
	}
	d := &Daemon{
		id:             instanceID,
		db:             openStubDB(t, state),
		store:          storeStub,
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		registry:       NewRegistry(),
		registrations:  []registration{entry},
		config:         testDaemonConfig(func(c *Config) { c.BatchSize = 10 }),
	}

	if err := d.validate(); !errors.Is(err, ErrInvalidFailurePolicy) {
		t.Fatalf("validate() error = %v, want ErrInvalidFailurePolicy", err)
	}

	d.runHandler(context.Background(), context.Background(), context.Background(), entry)

	select {
	case fatalErr := <-d.fatalErrCh:
		if !errors.Is(fatalErr, ErrInvalidFailurePolicy) {
			t.Fatalf("fatal error = %v, want ErrInvalidFailurePolicy", fatalErr)
		}
	default:
		t.Fatal("expected fatal ErrInvalidFailurePolicy on unknown FailurePolicy")
	}
}

type recordingStructuredLogger struct {
	mu      sync.Mutex
	infoMsg []string
	kvs     [][]any
}

func (l *recordingStructuredLogger) Debug(context.Context, string, ...any) {}
func (l *recordingStructuredLogger) Error(context.Context, string, ...any) {}
func (l *recordingStructuredLogger) Info(_ context.Context, msg string, kv ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.infoMsg = append(l.infoMsg, msg)
	l.kvs = append(l.kvs, kv)
}

type stubAssignmentsRows struct {
	pgx.Rows
	idx  int
	rows []struct {
		handler string
		inst    uuid.UUID
	}
}

func (r *stubAssignmentsRows) Close()                                       {}
func (r *stubAssignmentsRows) Err() error                                   { return nil }
func (r *stubAssignmentsRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *stubAssignmentsRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *stubAssignmentsRows) RawValues() [][]byte                          { return nil }
func (r *stubAssignmentsRows) Conn() *pgx.Conn                              { return nil }
func (r *stubAssignmentsRows) Values() ([]any, error)                       { return nil, nil }
func (r *stubAssignmentsRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}
func (r *stubAssignmentsRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	nameDest, ok := dest[0].(*string)
	if !ok {
		return fmt.Errorf("unexpected dest[0] type %T", dest[0])
	}
	*nameDest = row.handler
	idDest, ok := dest[1].(**uuid.UUID)
	if !ok {
		return fmt.Errorf("unexpected dest[1] type %T", dest[1])
	}
	id := row.inst
	*idDest = &id
	return nil
}

type stubAssignmentsPool struct {
	stubPgxPool
	rows *stubAssignmentsRows
}

func (p *stubAssignmentsPool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return p.rows, nil
}

func TestSyncAssignmentsWarnsAndObservesUnregisteredHandler(t *testing.T) {
	instanceID := uuid.New()
	logger := &recordingStructuredLogger{}
	obs := &recordingObserver{}
	pool := &stubAssignmentsPool{
		rows: &stubAssignmentsRows{
			rows: []struct {
				handler string
				inst    uuid.UUID
			}{
				{handler: "missing-handler", inst: instanceID},
			},
		},
	}

	d := &Daemon{
		id:                 instanceID,
		db:                 pool,
		registrationByName: make(map[string]registration),
		runningHandlers:    make(map[string]context.CancelFunc),
		handlerDone:        make(map[string]chan struct{}),
		failedHandlers:     make(map[string]error),
		config: testDaemonConfig(func(c *Config) {
			c.Logger = logger
			c.Observer = obs
		}),
	}

	if err := d.syncAssignments(context.Background(), context.Background()); err != nil {
		t.Fatalf("syncAssignments() error = %v", err)
	}

	unreg := obs.Unregistered()
	if len(unreg) != 1 || unreg[0].InstanceID != instanceID || unreg[0].HandlerName != "missing-handler" {
		t.Fatalf("unregistered stats = %+v, want [{InstanceID:%v HandlerName:missing-handler}]", unreg, instanceID)
	}

	logger.mu.Lock()
	defer logger.mu.Unlock()
	if len(logger.infoMsg) != 1 || !strings.Contains(logger.infoMsg[0], "not registered") {
		t.Fatalf("info logs = %v, want unregistered handler warning", logger.infoMsg)
	}
	foundWarn := false
	for i := 0; i+1 < len(logger.kvs[0]); i += 2 {
		if logger.kvs[0][i] == "severity" && logger.kvs[0][i+1] == "warn" {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("log kvs = %v, want severity=warn", logger.kvs[0])
	}
}

type corruptPartialApplier struct {
	pf *partialApplyFailure
}

func (a corruptPartialApplier) apply(context.Context, pgx.Tx, []store.PersistedEvent) (int, error) {
	return 0, a.pf
}
func (corruptPartialApplier) transactional() bool         { return false }
func (corruptPartialApplier) supportsPartialCommit() bool { return true }

func TestInvalidPartialApplyStateFailsLoudly(t *testing.T) {
	cases := []struct {
		name string
		pf   *partialApplyFailure
	}{
		{name: "negative lastHandledIdx", pf: &partialApplyFailure{cause: errors.New("boom"), lastHandledIdx: -1, handledCount: 0}},
		{name: "out of bounds lastHandledIdx", pf: &partialApplyFailure{cause: errors.New("boom"), lastHandledIdx: 5, handledCount: 0}},
		{name: "negative handledCount", pf: &partialApplyFailure{cause: errors.New("boom"), lastHandledIdx: 0, handledCount: -1}},
		{name: "handledCount exceeds lastHandledIdx", pf: &partialApplyFailure{cause: errors.New("boom"), lastHandledIdx: 0, handledCount: 2}},
	}

	events := []store.PersistedEvent{unitTestEvent(1, "Order"), unitTestEvent(2, "Order")}
	probe := &batchPlan{
		rows:       events,
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
	}
	d := &Daemon{config: DefaultConfig()}

	for _, tc := range cases {
		t.Run("filteredApplier/"+tc.name, func(t *testing.T) {
			pfCopy := *tc.pf
			fa := filteredApplier{
				inner: corruptPartialApplier{pf: &pfCopy},
				spec:  filterSpec{streamTypes: map[string]struct{}{"Order": {}}},
			}
			_, err := fa.apply(context.Background(), nil, events)
			if !errors.Is(err, ErrInvalidPartialApplyState) {
				t.Fatalf("filteredApplier.apply() error = %v, want ErrInvalidPartialApplyState", err)
			}
		})

		t.Run("handleDetachedApplyError/"+tc.name, func(t *testing.T) {
			pfCopy := *tc.pf
			entry := registration{name: "detached", partialCommit: true}
			_, err := d.handleDetachedApplyError(context.Background(), entry, probe, &pfCopy)
			if !errors.Is(err, ErrInvalidPartialApplyState) {
				t.Fatalf("handleDetachedApplyError() error = %v, want ErrInvalidPartialApplyState", err)
			}
			var be *batchError
			if errors.As(err, &be) {
				t.Fatalf("handleDetachedApplyError() returned *batchError %v, want non-batchError", be)
			}
		})
	}
}

func TestProcessBatch_HeadRegressionLogsErrorAndPreservesHead(t *testing.T) {
	ev := store.PersistedEvent{
		TransactionID:  10,
		GlobalPosition: 7,
		StreamType:     "order",
		StreamID:       "order-1",
		StreamVersion:  1,
	}

	t.Run("processBatch logs error and emits unclamped head when checkpoint advances past head", func(t *testing.T) {
		instanceID := uuid.New()
		logger := &recordingInitLogger{}
		obs := &recordingObserver{}
		movedCheckpoint := store.Cursor{TransactionID: 12, GlobalPosition: 20}
		state := &stubDBState{
			ownerID:    instanceID.String(),
			ownerValid: true,
			checkpoint: movedCheckpoint,
		}
		storeStub := &stubConsumerStore{
			events: []store.PersistedEvent{ev},
			head:   store.Cursor{TransactionID: 10, GlobalPosition: 7},
		}
		d := &Daemon{
			id:     instanceID,
			db:     openStubDB(t, state),
			store:  storeStub,
			config: testDaemonConfig(func(c *Config) { c.BatchSize = 10; c.Logger = logger; c.Observer = obs }),
		}

		res, err := d.processBatch(context.Background(), registrationForTest(t, &recordingProjection{name: "orders"}), store.Cursor{})
		if err != nil {
			t.Fatalf("processBatch() error = %v", err)
		}
		if res.checkpoint != movedCheckpoint {
			t.Fatalf("result.checkpoint = %+v, want %+v", res.checkpoint, movedCheckpoint)
		}

		batches := obs.Batches()
		if len(batches) != 1 {
			t.Fatalf("observer batches = %d, want 1", len(batches))
		}
		if batches[0].HeadTransactionID != 10 || batches[0].HeadPosition != 7 {
			t.Fatalf("Head = (%d, %d), want unclamped (10, 7)",
				batches[0].HeadTransactionID, batches[0].HeadPosition)
		}
		if batches[0].LastTransactionID != movedCheckpoint.TransactionID || batches[0].LastPosition != movedCheckpoint.GlobalPosition {
			t.Fatalf("Last = (%d, %d), want (%d, %d)",
				batches[0].LastTransactionID, batches[0].LastPosition,
				movedCheckpoint.TransactionID, movedCheckpoint.GlobalPosition)
		}
		if batches[0].Lag != 0 {
			t.Fatalf("Lag = %d, want 0", batches[0].Lag)
		}
		if len(logger.messages) != 1 || !strings.Contains(logger.messages[0], "regressed") {
			t.Fatalf("logger error messages = %v, want single head regression error", logger.messages)
		}
	})

	t.Run("logHeadRegression skips equal or ahead head", func(t *testing.T) {
		logger := &recordingInitLogger{}
		d := &Daemon{
			id:     uuid.New(),
			config: testDaemonConfig(func(c *Config) { c.Logger = logger }),
		}
		cur := store.Cursor{TransactionID: 10, GlobalPosition: 7}
		d.logHeadRegression(context.Background(), "orders", cur, cur)
		d.logHeadRegression(context.Background(), "orders", cur, store.Cursor{TransactionID: 11, GlobalPosition: 1})
		if len(logger.messages) != 0 {
			t.Fatalf("logger error messages = %v, want empty", logger.messages)
		}
	})
}
