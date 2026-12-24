package consumer

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"

	"eventsalsa.dev/consumer/failure"
)

func TestRegistryResolvesFailurePolicyByShape(t *testing.T) {
	tests := []struct {
		name       string
		projection any
		want       FailurePolicy
	}{
		{"transactional per-event", &stubTxProjection{name: "a"}, FailurePolicyFailFast},
		{"detached per-event", &stubDetachedProjection{name: "b"}, FailurePolicyRetry},
		{"transactional batch", &stubBatchProjection{name: "c"}, FailurePolicyFailFast},
		{"detached batch", &stubDetachedBatchProjection{name: "d"}, FailurePolicyRetry},
		{"reactor", &stubReactor{name: "e"}, FailurePolicyRetry},
		{"tx reactor", &stubTxReactor{name: "f"}, FailurePolicyFailFast},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry()
			if err := registry.Add(tc.projection); err != nil {
				t.Fatalf("Add() error = %v", err)
			}

			if got := registry.registrations[0].policy; got != tc.want {
				t.Fatalf("policy = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegistryFailurePolicyOverride(t *testing.T) {
	registry := NewRegistry()
	if err := registry.AddTxProjection(&stubTxProjection{name: "a"}, WithFailurePolicy(FailurePolicyRetry)); err != nil {
		t.Fatalf("AddTxProjection() error = %v", err)
	}

	if got := registry.registrations[0].policy; got != FailurePolicyRetry {
		t.Fatalf("policy = %v, want the explicit FailurePolicyRetry", got)
	}
}

func TestRegistryTxReactorFailurePolicyAndMaxRetries(t *testing.T) {
	t.Run("default FailurePolicyFailFast", func(t *testing.T) {
		r := NewRegistry()
		if err := r.AddTxReactor(&stubTxReactor{name: "txr-default"}); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		got := r.registrations[0]
		if got.policy != FailurePolicyFailFast {
			t.Fatalf("policy = %v, want FailurePolicyFailFast", got.policy)
		}
		if got.partialCommit {
			t.Fatal("partialCommit = true, want false")
		}
	})

	t.Run("explicit FailurePolicyRetry override", func(t *testing.T) {
		r := NewRegistry()
		if err := r.AddTxReactor(&stubTxReactor{name: "txr-retry"}, WithFailurePolicy(FailurePolicyRetry)); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		if got := r.registrations[0].policy; got != FailurePolicyRetry {
			t.Fatalf("policy = %v, want FailurePolicyRetry", got)
		}
	})

	t.Run("WithMaxRetries defaults to FailurePolicyRetry and keeps partialCommit false", func(t *testing.T) {
		r := NewRegistry()
		if err := r.AddTxReactor(&stubTxReactor{name: "txr-bounded"}, WithMaxRetries(3)); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		got := r.registrations[0]
		if got.policy != FailurePolicyRetry {
			t.Fatalf("policy = %v, want FailurePolicyRetry", got.policy)
		}
		if got.maxRetries != 3 {
			t.Fatalf("maxRetries = %d, want 3", got.maxRetries)
		}
		if got.partialCommit {
			t.Fatal("partialCommit = true, want false")
		}
	})

	t.Run("WithMaxRetries conflicts with explicit FailurePolicyFailFast", func(t *testing.T) {
		if err := NewRegistry().AddTxReactor(
			&stubTxReactor{name: "txr-conflict"},
			WithMaxRetries(3),
			WithFailurePolicy(FailurePolicyFailFast),
		); !errors.Is(err, ErrConflictingFailurePolicy) {
			t.Fatalf("error = %v, want ErrConflictingFailurePolicy", err)
		}
	})

	t.Run("negative WithMaxRetries rejected", func(t *testing.T) {
		if err := NewRegistry().AddTxReactor(
			&stubTxReactor{name: "txr-neg"},
			WithMaxRetries(-1),
		); !errors.Is(err, ErrInvalidMaxRetries) {
			t.Fatalf("error = %v, want ErrInvalidMaxRetries", err)
		}
	})
}

func TestRegistryStoresPoisonHandler(t *testing.T) {
	handler := func(context.Context, string, []store.PersistedEvent, error) error { return nil }

	registry := NewRegistry()
	if err := registry.AddDetachedProjection(&stubDetachedProjection{name: "a"}, WithPoisonHandler(handler)); err != nil {
		t.Fatalf("AddDetachedProjection() error = %v", err)
	}

	if registry.registrations[0].poison == nil {
		t.Fatal("poison handler was not stored")
	}
}

func TestSkipPoisonBatchAdvancesCheckpoint(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	entry := registrationForTest(t, &stubDetachedProjection{name: "poison-skip"})
	daemon := &Daemon{
		id:     instanceID,
		db:     openStubDB(t, state),
		store:  &stubConsumerStore{},
		config: Config{BatchSize: 10, Logger: store.NoOpLogger{}},
	}

	target := store.Cursor{TransactionID: 12, GlobalPosition: 5}
	failed := &batchError{
		cause:  failure.Permanent(errors.New("malformed document")),
		rows:   []store.PersistedEvent{unitTestEvent(1, "order")},
		target: target,
	}

	if err := daemon.skipPoisonBatch(context.Background(), entry, failed); err != nil {
		t.Fatalf("skipPoisonBatch() error = %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.execCalls != 1 {
		t.Fatalf("execCalls = %d, want 1 (checkpoint save)", state.execCalls)
	}
	if state.commitCalls != 1 {
		t.Fatalf("commitCalls = %d, want 1", state.commitCalls)
	}
	if len(state.execArgs) != 1 || len(state.execArgs[0]) != 3 {
		t.Fatalf("execArgs = %#v, want 3 checkpoint save args", state.execArgs)
	}
	if state.execArgs[0][0] != "poison-skip" || state.execArgs[0][1] != "12" || state.execArgs[0][2] != int64(5) {
		t.Fatalf("execArgs[0] = %#v, want [poison-skip 12 5]", state.execArgs[0])
	}
}

func TestSkipPoisonBatchNoOpWhenCheckpointAlreadyAhead(t *testing.T) {
	tests := []struct {
		name       string
		checkpoint store.Cursor
		target     store.Cursor
	}{
		{
			name:       "same transaction higher position",
			checkpoint: store.Cursor{TransactionID: 10, GlobalPosition: 10},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 5},
		},
		{
			name:       "higher transaction lower position",
			checkpoint: store.Cursor{TransactionID: 11, GlobalPosition: 2},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 99},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			instanceID := uuid.New()
			state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: tc.checkpoint}
			entry := registrationForTest(t, &stubDetachedProjection{name: "poison-ahead"})
			daemon := &Daemon{
				id:     instanceID,
				db:     openStubDB(t, state),
				store:  &stubConsumerStore{},
				config: Config{BatchSize: 10, Logger: store.NoOpLogger{}},
			}

			failed := &batchError{cause: failure.Permanent(errors.New("malformed")), target: tc.target}

			if err := daemon.skipPoisonBatch(context.Background(), entry, failed); err != nil {
				t.Fatalf("skipPoisonBatch() error = %v", err)
			}

			state.mu.Lock()
			defer state.mu.Unlock()
			if state.execCalls != 0 {
				t.Fatalf("execCalls = %d, want 0 when the checkpoint is already past the target", state.execCalls)
			}
			if state.commitCalls != 0 {
				t.Fatalf("commitCalls = %d, want 0 when nothing was written", state.commitCalls)
			}
		})
	}
}

func TestBatchErrorCarriesBatchAndClassification(t *testing.T) {
	inner := &batchError{
		cause:  failure.Permanent(errors.New("bad document")),
		rows:   []store.PersistedEvent{unitTestEvent(1, "order")},
		target: store.Cursor{TransactionID: 9, GlobalPosition: 3},
	}
	wrapped := fmt.Errorf("projection loop: %w", inner)

	var extracted *batchError
	if !errors.As(wrapped, &extracted) {
		t.Fatal("errors.As did not find the batchError")
	}
	if extracted.target != (store.Cursor{TransactionID: 9, GlobalPosition: 3}) || len(extracted.rows) != 1 {
		t.Fatalf("extracted = %#v, want target {9, 3} and one event", extracted)
	}
	if !failure.IsPermanent(wrapped) {
		t.Fatal("wrapped permanent batch error is not reported as permanent")
	}
	if !errors.Is(wrapped, inner.cause) {
		t.Fatal("batchError does not unwrap to its cause")
	}
}

type trackingCheckpointPool struct {
	*stubPgxPool
}

type trackingCheckpointTx struct {
	*stubPgxTx
	pending   store.Cursor
	hasUpdate bool
}

//nolint:gocritic // hugeParam: implements PgxPool interface
func (p *trackingCheckpointPool) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := p.stubPgxPool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	stubTx, ok := tx.(*stubPgxTx)
	if !ok {
		return nil, fmt.Errorf("unexpected tx type %T", tx)
	}
	return &trackingCheckpointTx{stubPgxTx: stubTx}, nil
}

func (tx *trackingCheckpointTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	tag, err := tx.stubPgxTx.Exec(ctx, sql, arguments...)
	if err != nil {
		return tag, err
	}
	if strings.Contains(sql, "INSERT INTO consumer_checkpoints") && len(arguments) == 3 {
		txIDStr, txOK := arguments[1].(string)
		pos, posOK := arguments[2].(int64)
		if !txOK || !posOK {
			return tag, nil
		}
		txID, parseErr := strconv.ParseUint(txIDStr, 10, 64)
		if parseErr == nil {
			tx.pending = store.Cursor{TransactionID: txID, GlobalPosition: pos}
			tx.hasUpdate = true
		}
	}
	return tag, nil
}

func (tx *trackingCheckpointTx) Commit(ctx context.Context) error {
	if err := tx.stubPgxTx.Commit(ctx); err != nil {
		return err
	}
	if tx.hasUpdate {
		tx.state.mu.Lock()
		if tx.state.checkpoint.Before(tx.pending) {
			tx.state.checkpoint = tx.pending
		}
		tx.state.mu.Unlock()
	}
	return nil
}

type cursorFilteredStore struct {
	events []store.PersistedEvent
}

func (s *cursorFilteredStore) ReadEvents(_ context.Context, _ pgx.Tx, after store.Cursor, limit int) ([]store.PersistedEvent, error) {
	var out []store.PersistedEvent
	for i := range s.events {
		ev := s.events[i]
		if !after.Before(cursorOfEvent(ev)) {
			continue
		}
		out = append(out, ev)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *cursorFilteredStore) GetHead(_ context.Context, _ pgx.Tx) (store.Cursor, error) {
	if len(s.events) == 0 {
		return store.Cursor{}, nil
	}
	return cursorOfEvent(s.events[len(s.events)-1]), nil
}

type scriptedUnitReactor struct {
	name string
	mu   sync.Mutex
	fn   func(event store.PersistedEvent, attempt int) error

	attempts map[int64]int
}

func (r *scriptedUnitReactor) Name() string { return r.name }

//nolint:gocritic // hugeParam: implements Reactor contract
func (r *scriptedUnitReactor) React(_ context.Context, event store.PersistedEvent) error {
	r.mu.Lock()
	if r.attempts == nil {
		r.attempts = make(map[int64]int)
	}
	r.attempts[event.GlobalPosition]++
	attempt := r.attempts[event.GlobalPosition]
	r.mu.Unlock()

	return r.fn(event, attempt)
}

func (r *scriptedUnitReactor) AttemptCount(pos int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempts[pos]
}

func TestRunHandlerBoundedRetries_ReactorExhaustsToPoisonAndContinues(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

	events := []store.PersistedEvent{
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "Order"},
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 3, StreamType: "Order"},
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 4, StreamType: "Order"},
	}
	eventStore := &cursorFilteredStore{events: events}

	reactor := &scriptedUnitReactor{
		name: "reactor-poison",
		fn: func(event store.PersistedEvent, _ int) error {
			if event.GlobalPosition == 3 {
				return failure.Retryable(errors.New("webhook 503"))
			}
			return nil
		},
	}

	var poisonMu sync.Mutex
	var poisonEvents [][]store.PersistedEvent
	observer := &recordingObserver{}

	registry := NewRegistry()
	if err := registry.AddReactor(
		reactor,
		WithMaxRetries(2),
		WithPoisonHandler(func(_ context.Context, _ string, evs []store.PersistedEvent, _ error) error {
			poisonMu.Lock()
			defer poisonMu.Unlock()
			poisonEvents = append(poisonEvents, append([]store.PersistedEvent(nil), evs...))
			return nil
		}),
	); err != nil {
		t.Fatalf("AddReactor() error = %v", err)
	}

	d := &Daemon{
		id:             instanceID,
		db:             pool,
		store:          eventStore,
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		config: Config{
			BatchSize:       10,
			PollInterval:    2 * time.Millisecond,
			MaxPollInterval: 5 * time.Millisecond,
			BatchPause:      time.Millisecond,
			Logger:          store.NoOpLogger{},
			Observer:        observer,
		},
	}

	controlCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runHandler(controlCtx, context.Background(), context.Background(), registry.registrations[0])
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state.mu.Lock()
		cp := state.checkpoint
		state.mu.Unlock()
		if cp.GlobalPosition == 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	state.mu.Lock()
	finalCP := state.checkpoint
	state.mu.Unlock()
	if finalCP.GlobalPosition != 4 {
		t.Fatalf("final checkpoint = %+v, want pos 4", finalCP)
	}

	if got := reactor.AttemptCount(1); got != 1 {
		t.Fatalf("pos 1 attempts = %d, want 1 (prefix committed)", got)
	}
	if got := reactor.AttemptCount(2); got != 1 {
		t.Fatalf("pos 2 attempts = %d, want 1 (prefix committed)", got)
	}
	if got := reactor.AttemptCount(3); got != 3 {
		t.Fatalf("pos 3 attempts = %d, want 3 (1 initial + 2 retries)", got)
	}
	if got := reactor.AttemptCount(4); got != 1 {
		t.Fatalf("pos 4 attempts = %d, want 1 after poison skip", got)
	}

	poisonMu.Lock()
	if len(poisonEvents) != 1 || len(poisonEvents[0]) != 1 || poisonEvents[0][0].GlobalPosition != 3 {
		t.Fatalf("poisonEvents = %+v, want single isolated event pos 3", poisonEvents)
	}
	poisonMu.Unlock()

	poisonStats := observer.PoisonSkipped()
	if len(poisonStats) != 1 || !poisonStats[0].IsReactor || poisonStats[0].EventCount != 1 || poisonStats[0].TargetPosition != 3 {
		t.Fatalf("poisonStats = %+v, want single reactor event pos 3", poisonStats)
	}
	degraded := observer.Degraded()
	if len(degraded) != 2 || !degraded[0].IsReactor || degraded[0].ConsecutiveFailures != 1 || degraded[1].ConsecutiveFailures != 2 {
		t.Fatalf("degraded = %+v, want 2 degraded retry events before retry 2 exhausted on attempt 3", degraded)
	}
	select {
	case fatalErr := <-d.fatalErrCh:
		t.Fatalf("unexpected fatal daemon error: %v", fatalErr)
	default:
	}
}

func TestRunHandlerBoundedRetries_ExhaustsDeadlineAndUnclassifiedToStopWithoutPoison(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded},
		{name: "unclassified error", err: errors.New("bad payload")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			instanceID := uuid.New()
			state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
			pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

			events := []store.PersistedEvent{
				{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
				{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "Order"},
			}
			eventStore := &cursorFilteredStore{events: events}

			reactor := &scriptedUnitReactor{
				name: "reactor-stop",
				fn: func(event store.PersistedEvent, _ int) error {
					if event.GlobalPosition == 2 {
						return tc.err
					}
					return nil
				},
			}

			observer := &recordingObserver{}
			registry := NewRegistry()
			if err := registry.AddReactor(reactor, WithMaxRetries(2)); err != nil {
				t.Fatalf("AddReactor() error = %v", err)
			}

			d := &Daemon{
				id:             instanceID,
				db:             pool,
				store:          eventStore,
				dispatcher:     &testDispatcher{},
				fatalErrCh:     make(chan error, 1),
				failedHandlers: make(map[string]error),
				config: Config{
					BatchSize:       10,
					PollInterval:    2 * time.Millisecond,
					MaxPollInterval: 5 * time.Millisecond,
					BatchPause:      time.Millisecond,
					Logger:          store.NoOpLogger{},
					Observer:        observer,
				},
			}

			done := make(chan struct{})
			go func() {
				defer close(done)
				d.runHandler(context.Background(), context.Background(), context.Background(), registry.registrations[0])
			}()

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("runHandler did not stop after exhausting max retries without poison handler")
			}

			if !d.handlerFailed(reactor.Name()) {
				t.Fatal("handlerFailed = false, want true so assignment loop does not restart stopped handler")
			}
			if got := reactor.AttemptCount(1); got != 1 {
				t.Fatalf("pos 1 attempts = %d, want 1", got)
			}
			if got := reactor.AttemptCount(2); got != 3 {
				t.Fatalf("pos 2 attempts = %d, want 3 (1 initial + 2 retries)", got)
			}

			state.mu.Lock()
			cp := state.checkpoint
			state.mu.Unlock()
			if cp.GlobalPosition != 1 {
				t.Fatalf("checkpoint = %+v, want pos 1 (failing pos 2 must not be skipped without poison handler)", cp)
			}

			degraded := observer.Degraded()
			if len(degraded) != 3 || !degraded[2].IsReactor || degraded[2].ConsecutiveFailures != 3 {
				t.Fatalf("degraded = %+v, want 3 events culminating at ConsecutiveFailures=3", degraded)
			}
			select {
			case fatalErr := <-d.fatalErrCh:
				t.Fatalf("unexpected fatal daemon error: %v", fatalErr)
			default:
			}
		})
	}
}

func TestRunHandlerBoundedRetries_BudgetResetsAfterRecovery(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

	events := []store.PersistedEvent{
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 2, StreamType: "Order"},
	}
	eventStore := &cursorFilteredStore{events: events}

	reactor := &scriptedUnitReactor{
		name: "reactor-reset",
		fn: func(event store.PersistedEvent, attempt int) error {
			// Pos 1 fails once and recovers; Pos 2 fails once and recovers.
			// WithMaxRetries(1) permits 1 retry per event cleanly when budget resets.
			if attempt == 1 {
				return errors.New("blip")
			}
			return nil
		},
	}

	registry := NewRegistry()
	if err := registry.AddReactor(reactor, WithMaxRetries(1)); err != nil {
		t.Fatalf("AddReactor() error = %v", err)
	}

	d := &Daemon{
		id:             instanceID,
		db:             pool,
		store:          eventStore,
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		config: Config{
			BatchSize:       10,
			PollInterval:    2 * time.Millisecond,
			MaxPollInterval: 5 * time.Millisecond,
			BatchPause:      time.Millisecond,
			Logger:          store.NoOpLogger{},
		},
	}

	controlCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runHandler(controlCtx, context.Background(), context.Background(), registry.registrations[0])
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state.mu.Lock()
		cp := state.checkpoint
		state.mu.Unlock()
		if cp.GlobalPosition == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	if d.handlerFailed(reactor.Name()) {
		t.Fatal("handlerFailed = true, want recovery on both events via fresh per-event retry budget")
	}
	if got := reactor.AttemptCount(1); got != 2 {
		t.Fatalf("pos 1 attempts = %d, want 2", got)
	}
	if got := reactor.AttemptCount(2); got != 2 {
		t.Fatalf("pos 2 attempts = %d, want 2", got)
	}
}

type scriptedReadStore struct {
	mu      sync.Mutex
	events  []store.PersistedEvent
	readFn  func(call int) error
	reads   int
	reached chan struct{}
	target  int
}

func (s *scriptedReadStore) ReadEvents(_ context.Context, _ pgx.Tx, after store.Cursor, limit int) ([]store.PersistedEvent, error) {
	s.mu.Lock()
	s.reads++
	call := s.reads
	fn := s.readFn
	events := s.events
	target := s.target
	reached := s.reached
	s.mu.Unlock()

	if target > 0 && call == target && reached != nil {
		close(reached)
	}
	if fn != nil {
		if err := fn(call); err != nil {
			return nil, err
		}
	}

	var out []store.PersistedEvent
	for i := range events {
		ev := events[i]
		cur := store.Cursor{TransactionID: ev.TransactionID, GlobalPosition: ev.GlobalPosition}
		if after.Before(cur) {
			out = append(out, ev)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *scriptedReadStore) GetHead(_ context.Context, _ pgx.Tx) (store.Cursor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return store.Cursor{}, nil
	}
	last := s.events[len(s.events)-1]
	return store.Cursor{TransactionID: last.TransactionID, GlobalPosition: last.GlobalPosition}, nil
}

func (s *scriptedReadStore) ReadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

func TestRunHandlerBoundedRetries_NonBatchErrorsDoNotExhaustBudget(t *testing.T) {
	t.Run("transient ReadEvents errors do not stop handler or invoke poison", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

		eventStore := &scriptedReadStore{
			target:  5,
			reached: make(chan struct{}),
			readFn: func(int) error {
				return errors.New("transient read error")
			},
		}

		var poisonCalls int
		var poisonMu sync.Mutex
		reactor := &scriptedUnitReactor{
			name: "reactor-read-err",
			fn:   func(store.PersistedEvent, int) error { return nil },
		}

		registry := NewRegistry()
		if err := registry.AddReactor(
			reactor,
			WithMaxRetries(2),
			WithPoisonHandler(func(context.Context, string, []store.PersistedEvent, error) error {
				poisonMu.Lock()
				poisonCalls++
				poisonMu.Unlock()
				return nil
			}),
		); err != nil {
			t.Fatalf("AddReactor() error = %v", err)
		}

		d := &Daemon{
			id:             instanceID,
			db:             pool,
			store:          eventStore,
			dispatcher:     &testDispatcher{},
			fatalErrCh:     make(chan error, 1),
			failedHandlers: make(map[string]error),
			config: Config{
				BatchSize:       10,
				PollInterval:    2 * time.Millisecond,
				MaxPollInterval: 5 * time.Millisecond,
				BatchPause:      time.Millisecond,
				Logger:          store.NoOpLogger{},
			},
		}

		controlCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			d.runHandler(controlCtx, context.Background(), context.Background(), registry.registrations[0])
		}()

		select {
		case <-eventStore.reached:
		case <-done:
			t.Fatalf("runHandler stopped prematurely after %d reads", eventStore.ReadCount())
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("timed out waiting for transient read retries")
		}

		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("runHandler did not stop after cancellation")
		}

		if d.handlerFailed(reactor.Name()) {
			t.Fatal("handlerFailed = true, want false for non-batch ReadEvents errors")
		}
		poisonMu.Lock()
		gotPoison := poisonCalls
		poisonMu.Unlock()
		if gotPoison != 0 {
			t.Fatalf("poisonCalls = %d, want 0", gotPoison)
		}
		if got := eventStore.ReadCount(); got < 5 {
			t.Fatalf("readCalls = %d, want >= 5", got)
		}
		select {
		case fatalErr := <-d.fatalErrCh:
			t.Fatalf("unexpected fatal daemon error: %v", fatalErr)
		default:
		}
	})

	t.Run("interleaved ReadEvents error preserves full batch retry budget", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

		eventStore := &scriptedReadStore{
			events: []store.PersistedEvent{
				{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
			},
			readFn: func(call int) error {
				// Inject a transient read error between the first and second batch attempts.
				if call == 2 {
					return errors.New("transient read blip")
				}
				return nil
			},
		}

		reactor := &scriptedUnitReactor{
			name: "reactor-interleaved",
			fn: func(store.PersistedEvent, int) error {
				return errors.New("handler boom")
			},
		}

		registry := NewRegistry()
		if err := registry.AddReactor(reactor, WithMaxRetries(2)); err != nil {
			t.Fatalf("AddReactor() error = %v", err)
		}

		d := &Daemon{
			id:             instanceID,
			db:             pool,
			store:          eventStore,
			dispatcher:     &testDispatcher{},
			fatalErrCh:     make(chan error, 1),
			failedHandlers: make(map[string]error),
			config: Config{
				BatchSize:       10,
				PollInterval:    2 * time.Millisecond,
				MaxPollInterval: 5 * time.Millisecond,
				BatchPause:      time.Millisecond,
				Logger:          store.NoOpLogger{},
			},
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			d.runHandler(context.Background(), context.Background(), context.Background(), registry.registrations[0])
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("runHandler did not stop after exhausting batch retries")
		}

		if !d.handlerFailed(reactor.Name()) {
			t.Fatal("handlerFailed = false, want true after exhausting batch retries")
		}
		if got := reactor.AttemptCount(1); got != 3 {
			t.Fatalf("pos 1 attempts = %d, want 3 (1 initial + 2 retries)", got)
		}
		if got := eventStore.ReadCount(); got != 4 {
			t.Fatalf("readCalls = %d, want 4 (3 batch attempts + 1 transient read error)", got)
		}
	})
}

func TestRunHandlerBoundedRetries_PreservesBackoffAcrossWakeups(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}

	events := []store.PersistedEvent{
		{EventID: uuid.New(), TransactionID: 10, GlobalPosition: 1, StreamType: "Order"},
	}
	eventStore := &cursorFilteredStore{events: events}

	var mu sync.Mutex
	var attemptTimes []time.Time
	reactor := &scriptedUnitReactor{
		name: "reactor-backoff-wakeup",
		fn: func(store.PersistedEvent, int) error {
			mu.Lock()
			attemptTimes = append(attemptTimes, time.Now())
			mu.Unlock()
			return errors.New("still failing")
		},
	}

	registry := NewRegistry()
	if err := registry.AddReactor(reactor, WithMaxRetries(3)); err != nil {
		t.Fatalf("AddReactor() error = %v", err)
	}

	wakeupCh := make(chan struct{}, 1)
	stopWakeups := make(chan struct{})
	wakeupsDone := make(chan struct{})
	go func() {
		defer close(wakeupsDone)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopWakeups:
				return
			case <-ticker.C:
				select {
				case wakeupCh <- struct{}{}:
				default:
				}
			}
		}
	}()
	defer func() {
		close(stopWakeups)
		<-wakeupsDone
	}()

	d := &Daemon{
		id:             instanceID,
		db:             pool,
		store:          eventStore,
		dispatcher:     &testDispatcher{ch: wakeupCh},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		config: Config{
			BatchSize:       10,
			PollInterval:    40 * time.Millisecond,
			MaxPollInterval: time.Second,
			BatchPause:      time.Millisecond,
			Logger:          store.NoOpLogger{},
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.runHandler(context.Background(), context.Background(), context.Background(), registry.registrations[0])
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("runHandler did not stop after exhausting max retries")
	}

	if !d.handlerFailed(reactor.Name()) {
		t.Fatal("handlerFailed = false, want true after exhausting retries")
	}

	mu.Lock()
	times := append([]time.Time(nil), attemptTimes...)
	mu.Unlock()

	if len(times) != 4 {
		t.Fatalf("attempts = %d, want 4 (1 initial + 3 retries)", len(times))
	}

	minGaps := []time.Duration{
		60 * time.Millisecond,  // expected 80ms
		120 * time.Millisecond, // expected 160ms
		240 * time.Millisecond, // expected 320ms
	}
	for i, minGap := range minGaps {
		if gap := times[i+1].Sub(times[i]); gap < minGap {
			t.Fatalf("gap between attempt %d and %d = %v, want >= %v", i+1, i+2, gap, minGap)
		}
	}
	if total := times[3].Sub(times[0]); total < 450*time.Millisecond {
		t.Fatalf("total elapsed = %v, want >= 450ms across exponential backoff", total)
	}
}
