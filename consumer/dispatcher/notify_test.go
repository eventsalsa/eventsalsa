package dispatcher

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

func TestNotifyDispatcherReconcileSendsWakeupWhenPositionAdvances(t *testing.T) {
	querier := &mockHeadQuerier{heads: []store.Cursor{cur(10, 6)}}
	dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", newMockDB(), querier, store.NoOpLogger{})
	dispatcher.lastHead = cur(10, 5)

	// Capture channel before reconcile so we observe the close-and-replace signal.
	ch := dispatcher.WakeupChan()

	if err := dispatcher.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile() error = %v", err)
	}

	waitForWakeup(t, ch)
}

func TestNotifyDispatcherReconcileSendsWakeupWhenHigherXIDHasLowerPosition(t *testing.T) {
	querier := &mockHeadQuerier{heads: []store.Cursor{cur(10, 1)}}
	dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", newMockDB(), querier, store.NoOpLogger{})
	dispatcher.lastHead = cur(9, 99)

	ch := dispatcher.WakeupChan()

	if err := dispatcher.reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile() error = %v", err)
	}

	waitForWakeup(t, ch)
}

func TestNotifyDispatcherRejectsConcurrentStart(t *testing.T) {
	querier := &mockHeadQuerier{heads: []store.Cursor{cur(10, 3)}}
	dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", newMockDB(), querier, store.NoOpLogger{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- dispatcher.Start(ctx)
	}()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if querier.CallCount() > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	if err := dispatcher.Start(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("Start() error = %v, want %v", err, ErrAlreadyRunning)
	}

	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("dispatcher did not stop after cancellation")
	}
}

func TestNotifyDispatcherStartRejectsNilDB(t *testing.T) {
	dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", nil, &mockHeadQuerier{heads: []store.Cursor{cur(1, 1)}}, store.NoOpLogger{})

	if err := dispatcher.Start(context.Background()); !errors.Is(err, ErrNilDB) {
		t.Fatalf("Start() error = %v, want %v", err, ErrNilDB)
	}
}

func TestNotifyDispatcherStartRejectsEmptyConnectionString(t *testing.T) {
	for _, connStr := range []string{"", "   \t\n"} {
		dispatcher := NewNotifyDispatcher(connStr, "worker_events", newMockDB(), &mockHeadQuerier{heads: []store.Cursor{cur(1, 1)}}, store.NoOpLogger{})
		if err := dispatcher.Start(context.Background()); !errors.Is(err, ErrEmptyConnectionString) {
			t.Fatalf("Start(connStr=%q) error = %v, want %v", connStr, err, ErrEmptyConnectionString)
		}
	}
}

func TestNotifyDispatcherStartRejectsEmptyChannel(t *testing.T) {
	for _, channel := range []string{"", "   \t\n"} {
		dispatcher := NewNotifyDispatcher("postgres://unused", channel, newMockDB(), &mockHeadQuerier{heads: []store.Cursor{cur(1, 1)}}, store.NoOpLogger{})
		if err := dispatcher.Start(context.Background()); !errors.Is(err, ErrEmptyChannel) {
			t.Fatalf("Start(channel=%q) error = %v, want %v", channel, err, ErrEmptyChannel)
		}
	}
}

func TestNotifyDispatcherStartRejectsNilLogger(t *testing.T) {
	var typedNil *store.NoOpLogger
	for _, tc := range []struct {
		name   string
		logger store.Logger
	}{
		{name: "untyped nil", logger: nil},
		{name: "typed nil", logger: typedNil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", newMockDB(), &mockHeadQuerier{heads: []store.Cursor{cur(1, 1)}}, tc.logger)
			if err := dispatcher.Start(context.Background()); !errors.Is(err, ErrNilLogger) {
				t.Fatalf("Start() error = %v, want %v", err, ErrNilLogger)
			}
		})
	}
}

func TestNotifyDispatcherStartReturnsInitialQueryError(t *testing.T) {
	dispatcher := NewNotifyDispatcher(
		"postgres://unused",
		"worker_events",
		newMockDB(),
		&mockHeadQuerier{heads: []store.Cursor{{}}, errors: []error{errors.New("latest head failed")}},
		store.NoOpLogger{},
	)

	err := dispatcher.Start(context.Background())
	if err == nil {
		t.Fatal("Start() error = nil, want initialization error")
	}
	if !strings.Contains(err.Error(), "initialize notify dispatcher checkpoint: latest head failed") {
		t.Fatalf("Start() error = %v, want wrapped initialization error", err)
	}
}

func TestNotifyDispatcherReconcileDoesNotWakeWhenCursorUnchangedOrRegressing(t *testing.T) {
	for _, head := range []store.Cursor{cur(10, 5), cur(9, 99), cur(10, 4)} {
		dispatcher := NewNotifyDispatcher("postgres://unused", "worker_events", newMockDB(), &mockHeadQuerier{heads: []store.Cursor{head}}, store.NoOpLogger{})
		dispatcher.lastHead = cur(10, 5)

		ch := dispatcher.WakeupChan()
		if err := dispatcher.reconcile(context.Background()); err != nil {
			t.Fatalf("reconcile() error = %v", err)
		}

		select {
		case <-ch:
			t.Fatalf("received unexpected wakeup signal for head %+v", head)
		default:
		}

		if dispatcher.WakeupChan() != ch {
			t.Fatalf("wakeup channel changed without a cursor advance for head %+v", head)
		}
	}
}

type fakeNotifyConn struct {
	mu            sync.Mutex
	execSQLs      []string
	execErr       error
	notifications []*pgconn.Notification
	waitErr       error
	onWaitDone    func()
	waitIdx       int
	closeCalls    int
}

func (c *fakeNotifyConn) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.execSQLs = append(c.execSQLs, sql)
	return pgconn.CommandTag{}, c.execErr
}

func (c *fakeNotifyConn) WaitForNotification(_ context.Context) (*pgconn.Notification, error) {
	c.mu.Lock()
	if c.waitIdx < len(c.notifications) {
		n := c.notifications[c.waitIdx]
		c.waitIdx++
		c.mu.Unlock()
		return n, nil
	}
	err := c.waitErr
	onDone := c.onWaitDone
	c.mu.Unlock()
	if onDone != nil {
		onDone()
	}
	return nil, err
}

func (c *fakeNotifyConn) Close(_ context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeCalls++
	return nil
}

func TestNotifyDispatcherListenQuotesChannelIdentifiers(t *testing.T) {
	tests := []struct {
		name          string
		channel       string
		wantSQL       string
		notifications []*pgconn.Notification
		wantSignals   int
	}{
		{
			name:    "mixed_case_ignores_folded_lowercase",
			channel: "OrderEvents",
			wantSQL: `LISTEN "OrderEvents"`,
			notifications: []*pgconn.Notification{
				{Channel: "orderevents"},
				{Channel: "OrderEvents"},
			},
			wantSignals: 1,
		},
		{
			name:    "hyphenated",
			channel: "order-events",
			wantSQL: `LISTEN "order-events"`,
			notifications: []*pgconn.Notification{
				{Channel: "order-events"},
			},
			wantSignals: 1,
		},
		{
			name:    "embedded_double_quote",
			channel: `order"events`,
			wantSQL: `LISTEN "order""events"`,
			notifications: []*pgconn.Notification{
				{Channel: `order"events`},
			},
			wantSignals: 1,
		},
		{
			name:    "lowercase",
			channel: "worker_events",
			wantSQL: `LISTEN "worker_events"`,
			notifications: []*pgconn.Notification{
				{Channel: "worker_events"},
			},
			wantSignals: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			conn := &fakeNotifyConn{
				notifications: tc.notifications,
				waitErr:       context.Canceled,
				onWaitDone:    cancel,
			}
			d := NewNotifyDispatcher("postgres://unused", tc.channel, newMockDB(), &mockHeadQuerier{}, store.NoOpLogger{})
			notifyCh := make(chan struct{}, 2)

			d.listenNotifyWith(
				ctx,
				notifyCh,
				func(_ context.Context, _ string) (notifyListenerConn, error) {
					return conn, nil
				},
				10*time.Millisecond,
				50*time.Millisecond,
				func(_ context.Context, _ time.Duration) bool {
					t.Fatal("unexpected backoff sleep")
					return false
				},
			)

			if got := conn.execSQLs; len(got) != 1 || got[0] != tc.wantSQL {
				t.Fatalf("LISTEN SQL = %q, want [%q]", got, tc.wantSQL)
			}
			if got := len(notifyCh); got != tc.wantSignals {
				t.Fatalf("notify signals = %d, want %d", got, tc.wantSignals)
			}
			if conn.closeCalls != 1 {
				t.Fatalf("close calls = %d, want 1", conn.closeCalls)
			}
		})
	}
}

func TestNotifyDispatcherListenBacksOffAcrossFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	connectErr := errors.New("connect failed")
	listenErr := errors.New("listen failed")
	waitErr := errors.New("connection lost")

	var attempt int
	var conns []*fakeNotifyConn
	var sleeps []time.Duration

	d := NewNotifyDispatcher("postgres://unused", "order-events", newMockDB(), &mockHeadQuerier{}, store.NoOpLogger{})
	notifyCh := make(chan struct{}, 1)

	d.listenNotifyWith(
		ctx,
		notifyCh,
		func(_ context.Context, _ string) (notifyListenerConn, error) {
			attempt++
			switch attempt {
			case 1, 3:
				return nil, connectErr
			case 2, 4, 6:
				c := &fakeNotifyConn{execErr: listenErr}
				conns = append(conns, c)
				return c, nil
			case 5:
				c := &fakeNotifyConn{waitErr: waitErr}
				conns = append(conns, c)
				return c, nil
			default:
				cancel()
				return nil, context.Canceled
			}
		},
		10*time.Millisecond,
		50*time.Millisecond,
		func(sleepCtx context.Context, d time.Duration) bool {
			if sleepCtx.Err() != nil {
				return false
			}
			sleeps = append(sleeps, d)
			return true
		},
	)

	wantSleeps := []time.Duration{
		10 * time.Millisecond, // attempt 1: connect failure
		20 * time.Millisecond, // attempt 2: LISTEN failure keeps prior backoff
		40 * time.Millisecond, // attempt 3: connect failure doubles backoff
		50 * time.Millisecond, // attempt 4: LISTEN failure caps backoff at maxBackoff
		10 * time.Millisecond, // attempt 6: LISTEN failure restarts from initialBackoff after attempt 5 listened
	}
	if !reflect.DeepEqual(sleeps, wantSleeps) {
		t.Fatalf("backoff sleeps = %v, want %v", sleeps, wantSleeps)
	}

	if len(conns) != 4 {
		t.Fatalf("created connections = %d, want 4", len(conns))
	}
	for i, c := range conns {
		if c.closeCalls != 1 {
			t.Fatalf("conn[%d] close calls = %d, want 1", i, c.closeCalls)
		}
	}
}

func TestSleepWithContext(t *testing.T) {
	if !sleepWithContext(context.Background(), time.Millisecond) {
		t.Fatal("sleepWithContext(active) = false, want true")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepWithContext(canceledCtx, time.Second) {
		t.Fatal("sleepWithContext(canceled) = true, want false")
	}
}

type blockingErrorLogger struct {
	store.NoOpLogger
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	returned atomic.Bool
}

func (l *blockingErrorLogger) Error(_ context.Context, _ string, _ ...any) {
	l.once.Do(func() {
		close(l.entered)
	})
	<-l.release
	l.returned.Store(true)
}

func TestNotifyDispatcherStartWaitsForListenerExit(t *testing.T) {
	var releaseOnce sync.Once
	logger := &blockingErrorLogger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	release := func() {
		releaseOnce.Do(func() {
			close(logger.release)
		})
	}
	t.Cleanup(release)

	dispatcher := NewNotifyDispatcher(
		"://invalid",
		"worker_events",
		newMockDB(),
		&mockHeadQuerier{heads: []store.Cursor{cur(10, 3)}},
		logger,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- dispatcher.Start(ctx)
	}()

	select {
	case <-logger.entered:
	case <-time.After(time.Second):
		t.Fatal("listener did not reach logger.Error")
	}

	cancel()

	select {
	case err := <-errCh:
		t.Fatalf("Start() returned %v before listener exited", err)
	case <-time.After(50 * time.Millisecond):
	}

	if logger.returned.Load() {
		t.Fatal("listener exited before release")
	}

	release()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Start() did not return after listener exited")
	}

	if !logger.returned.Load() {
		t.Fatal("Start() returned before logger.Error completed")
	}
}
