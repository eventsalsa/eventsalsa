package consumer

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
)

func TestValidate_LeaseStrategyRebalanceInterval(t *testing.T) {
	validDB := openStubDB(t, &stubDBState{})
	validStore := &stubConsumerStore{}
	validDispatcher := &testDispatcher{ch: make(chan struct{})}
	validRegistry := FromHandlers(&recordingProjection{name: "alpha"})

	withConfig := func(mutate func(*Config)) Config {
		cfg := DefaultConfig()
		mutate(&cfg)
		return cfg
	}

	tests := []struct {
		name    string
		config  Config
		wantErr error
	}{
		{
			name: "lease strategy rejects rebalance equal to heartbeat timeout",
			config: withConfig(func(c *Config) {
				c.LeaderStrategy = LeaderStrategyLease
				c.HeartbeatInterval = time.Second
				c.RebalanceInterval = 5 * time.Second
				c.HeartbeatTimeout = 5 * time.Second
			}),
			wantErr: ErrInvalidRebalanceInterval,
		},
		{
			name: "lease strategy rejects rebalance greater than heartbeat timeout",
			config: withConfig(func(c *Config) {
				c.LeaderStrategy = LeaderStrategyLease
				c.HeartbeatInterval = time.Second
				c.RebalanceInterval = 10 * time.Second
				c.HeartbeatTimeout = 5 * time.Second
			}),
			wantErr: ErrInvalidRebalanceInterval,
		},
		{
			name: "lease strategy accepts rebalance strictly less than heartbeat timeout",
			config: withConfig(func(c *Config) {
				c.LeaderStrategy = LeaderStrategyLease
				c.HeartbeatInterval = time.Second
				c.RebalanceInterval = 4 * time.Second
				c.HeartbeatTimeout = 5 * time.Second
			}),
		},
		{
			name: "lease strategy rejects unset heartbeat timeout",
			config: withConfig(func(c *Config) {
				c.LeaderStrategy = LeaderStrategyLease
				c.RebalanceInterval = 5 * time.Second
				c.HeartbeatTimeout = 0
			}),
			wantErr: ErrInvalidConfig,
		},
		{
			name: "advisory strategy allows rebalance greater than heartbeat timeout",
			config: withConfig(func(c *Config) {
				c.LeaderStrategy = LeaderStrategyAdvisory
				c.HeartbeatInterval = 100 * time.Millisecond
				c.RebalanceInterval = time.Hour
				c.HeartbeatTimeout = 500 * time.Millisecond
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := &Daemon{
				db:         validDB,
				store:      validStore,
				dispatcher: validDispatcher,
				registry:   validRegistry,
				config:     tc.config,
			}
			err := d.validate()
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("validate() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("validate() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

type restartStubDB struct {
	mu           sync.Mutex
	ownerID      uuid.UUID
	handlerName  string
	assignActive bool
}

//nolint:gocritic // hugeParam: implements PgxPool interface
func (db *restartStubDB) BeginTx(_ context.Context, _ pgx.TxOptions) (pgx.Tx, error) {
	return &stubPgxTx{state: &stubDBState{}}, nil
}

func (db *restartStubDB) Acquire(_ context.Context) (*pgxpool.Conn, error) {
	return nil, errors.New("acquire unused")
}

func (db *restartStubDB) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.NewCommandTag("OK 1"), nil
}

func (db *restartStubDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	db.mu.Lock()
	active := db.assignActive
	owner := db.ownerID
	name := db.handlerName
	db.mu.Unlock()

	if strings.Contains(sql, "FROM consumer_assignments") && active {
		return &assignmentStubRows{name: name, owner: owner}, nil
	}
	return &stubPgxRows{returned: true}, nil
}

func (db *restartStubDB) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	return &stubPgxRow{err: pgx.ErrNoRows}
}

type assignmentStubRows struct {
	pgx.Rows
	name     string
	owner    uuid.UUID
	returned bool
}

func (r *assignmentStubRows) Close()     {}
func (r *assignmentStubRows) Err() error { return nil }
func (r *assignmentStubRows) Next() bool {
	if r.returned {
		return false
	}
	r.returned = true
	return true
}

func (r *assignmentStubRows) Scan(dest ...any) error {
	if p, ok := dest[0].(*string); ok {
		*p = r.name
	}
	if p, ok := dest[1].(**uuid.UUID); ok {
		owner := r.owner
		*p = &owner
	}
	return nil
}

type blockingDetachedHandler struct {
	name    string
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (h *blockingDetachedHandler) Name() string { return h.name }

//nolint:gocritic // hugeParam: implements DetachedProjection interface
func (h *blockingDetachedHandler) Handle(_ context.Context, _ store.PersistedEvent) error {
	h.once.Do(func() { close(h.entered) })
	<-h.release
	return nil
}

type threadSafeConsumerStore struct {
	mu     sync.Mutex
	events []store.PersistedEvent
	head   store.Cursor
}

func (s *threadSafeConsumerStore) ReadEvents(_ context.Context, _ pgx.Tx, _ store.Cursor, limit int) ([]store.PersistedEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if limit > 0 && len(s.events) > limit {
		return append([]store.PersistedEvent(nil), s.events[:limit]...), nil
	}
	return append([]store.PersistedEvent(nil), s.events...), nil
}

func (s *threadSafeConsumerStore) GetHead(_ context.Context, _ pgx.Tx) (store.Cursor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.head, nil
}

func TestStart_ForcedShutdownRestartRejectedUntilWorkersExit(t *testing.T) {
	handler := &blockingDetachedHandler{
		name:    "stuck-detached",
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}

	reg := NewRegistry()
	if err := reg.AddDetachedProjection(handler); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	db := &restartStubDB{
		handlerName:  handler.name,
		assignActive: true,
	}
	storeStub := &threadSafeConsumerStore{
		events: []store.PersistedEvent{
			{TransactionID: 1, GlobalPosition: 1, StreamType: "Order", StreamID: "s1", EventType: "Created"},
		},
		head: store.Cursor{TransactionID: 1, GlobalPosition: 1},
	}

	d, err := New(
		db,
		storeStub,
		reg,
		WithLogger(store.NoOpLogger{}),
		WithLeaderStrategy(LeaderStrategyLease),
		WithHeartbeatInterval(time.Hour),
		WithHeartbeatTimeout(2*time.Hour),
		WithRebalanceInterval(time.Hour),
		WithDispatcherInterval(time.Hour),
		WithPollInterval(10*time.Millisecond),
		WithMaxPollInterval(20*time.Millisecond),
		WithShutdownTimeout(40*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	db.ownerID = d.ID()

	parentCtx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()

	start1Done := make(chan error, 1)
	go func() {
		start1Done <- d.Start(parentCtx1)
	}()

	select {
	case <-handler.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for detached handler to start")
	}

	cancel1()

	select {
	case err := <-start1Done:
		if err != nil {
			t.Fatalf("Start #1 error = %v, want nil", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for forced shutdown of Start #1")
	}

	// Capture state created by Start #1 and verify Start #2 does not overwrite it while unwinding.
	d.mu.Lock()
	fatalCh1 := d.fatalErrCh
	leaderDone1 := d.leaderDone
	d.mu.Unlock()

	err = d.Start(context.Background())
	if !errors.Is(err, ErrAlreadyStarted) {
		t.Fatalf("Start #2 during draining error = %v, want ErrAlreadyStarted", err)
	}
	if !strings.Contains(err.Error(), "draining") {
		t.Fatalf("Start #2 error = %q, want draining detail", err.Error())
	}

	d.mu.Lock()
	if d.fatalErrCh != fatalCh1 {
		d.mu.Unlock()
		t.Fatal("Start #2 overwrote fatalErrCh while Start #1 workers were still running")
	}
	if d.leaderDone != leaderDone1 {
		d.mu.Unlock()
		t.Fatal("Start #2 overwrote leaderDone while Start #1 workers were still running")
	}
	d.mu.Unlock()

	// Concurrent reportFatal during unwinding must remain race-free.
	d.reportFatal(errors.New("late fatal error from run 1"))

	// Stop assigning rows before Start #2 so it shuts down promptly.
	db.mu.Lock()
	db.assignActive = false
	db.mu.Unlock()

	close(handler.release)

	deadline := time.Now().Add(3 * time.Second)
	for {
		d.mu.Lock()
		active := d.activeWorkers
		d.mu.Unlock()
		if active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for activeWorkers to reach 0, got %d", active)
		}
		time.Sleep(5 * time.Millisecond)
	}

	parentCtx2, cancel2 := context.WithCancel(context.Background())
	start2Done := make(chan error, 1)
	go func() {
		start2Done <- d.Start(parentCtx2)
	}()

	readyCtx, readyCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer readyCancel()
	if err := d.WaitReady(readyCtx); err != nil {
		t.Fatalf("Start #2 WaitReady error = %v", err)
	}

	cancel2()
	select {
	case err := <-start2Done:
		if err != nil {
			t.Fatalf("Start #2 error = %v, want nil", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for Start #2 shutdown")
	}
}

func TestReportFatal_ConcurrentWithStartAndRestart(t *testing.T) {
	reg := NewRegistry()
	if err := reg.AddTxProjection(&recordingProjection{name: "alpha"}); err != nil {
		t.Fatalf("register projection: %v", err)
	}

	db := &restartStubDB{assignActive: false}
	d, err := New(
		db,
		&threadSafeConsumerStore{},
		reg,
		WithLogger(store.NoOpLogger{}),
		WithLeaderStrategy(LeaderStrategyLease),
		WithHeartbeatInterval(time.Hour),
		WithHeartbeatTimeout(2*time.Hour),
		WithRebalanceInterval(time.Hour),
		WithDispatcherInterval(time.Hour),
		WithShutdownTimeout(time.Second),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	fatalErr := errors.New("concurrent fatal")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					d.reportFatal(fatalErr)
				}
			}
		}()
	}

	for range 5 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- d.Start(ctx)
		}()

		select {
		case err := <-done:
			if err != nil && !errors.Is(err, fatalErr) {
				cancel()
				t.Fatalf("Start error = %v, want nil or %v", err, fatalErr)
			}
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("timeout waiting for Start exit under concurrent reportFatal")
		}
		cancel()
	}

	close(stop)
	wg.Wait()
}
