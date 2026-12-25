package consumer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"

	"eventsalsa.dev/consumer/dispatcher"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/consumer/postgres"
)

const (
	missingRegistrationRetryLimit = 2
	startupCleanupMultiplier      = 2
	detachedCheckpointRetryLimit  = 3
)

var timeNow = time.Now

var (
	// ErrNilDB indicates that a daemon was created without a database handle.
	ErrNilDB = errors.New("daemon requires a database handle")

	// ErrNilStore indicates that a daemon was created without an event store.
	ErrNilStore = errors.New("daemon requires an event store")

	// ErrNilDispatcher indicates that a daemon was created without a dispatcher.
	ErrNilDispatcher = errors.New("daemon requires a dispatcher")

	// ErrNilOption indicates that a nil Option was passed to New.
	ErrNilOption = errors.New("daemon option cannot be nil")

	// ErrInvalidConfig indicates that one or more daemon configuration values are invalid.
	ErrInvalidConfig = errors.New("invalid daemon config")

	// ErrInvalidLeaderStrategy indicates an unknown or empty LeaderStrategy value.
	ErrInvalidLeaderStrategy = errors.New("invalid leader strategy")

	// ErrInvalidDispatcherStrategy indicates an unknown or empty DispatcherStrategy value.
	ErrInvalidDispatcherStrategy = errors.New("invalid dispatcher strategy")

	// ErrAlreadyStarted indicates that Start was called while the daemon is already running.
	ErrAlreadyStarted = errors.New("daemon already started")

	// ErrStoppedBeforeReady indicates that Start exited or Stop was called before
	// startup initialization completed.
	ErrStoppedBeforeReady = errors.New("daemon stopped before becoming ready")

	// ErrMissingNotifyConnectionString indicates that the notify dispatcher was selected without a connection string.
	ErrMissingNotifyConnectionString = errors.New("daemon notify dispatcher requires a connection string")

	// ErrMissingNotifyChannel indicates that the notify dispatcher was selected without a channel name.
	ErrMissingNotifyChannel = errors.New("daemon notify dispatcher requires a channel name")

	// ErrInvalidRebalanceInterval indicates that RebalanceInterval is not strictly less than
	// HeartbeatTimeout when using LeaderStrategyLease.
	ErrInvalidRebalanceInterval = errors.New("rebalance interval must be less than heartbeat timeout for lease leader strategy")

	// ErrConsecutiveFailures indicates that a handler exceeded the maximum allowed
	// consecutive batch failures, signaling an infrastructure-level problem.
	ErrConsecutiveFailures = errors.New("handler exceeded max consecutive failures")

	errOwnershipLost = errors.New("handler is no longer assigned to this instance")
)

// consumerStore captures the event store behavior needed by Daemon.
type consumerStore interface {
	dispatcher.HeadQuerier
	store.EventReader
}

// PgxPool abstracts the database connection pool capabilities required by the daemon.
type PgxPool interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
	Acquire(ctx context.Context) (*pgxpool.Conn, error)
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Daemon orchestrates distributed handler execution for a single consumer instance.
type Daemon struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	config             Config
	dispatcher         dispatcher.Dispatcher
	store              consumerStore
	cancel             context.CancelFunc
	processingCancel   context.CancelFunc
	fatalErrCh         chan error
	runningHandlers    map[string]context.CancelFunc
	handlerDone        map[string]chan struct{}
	failedHandlers     map[string]error
	db                 PgxPool
	leaderConn         *pgxpool.Conn
	leaderDone         chan struct{}
	startup            *startupState
	assignmentWakeup   chan struct{}
	registry           *Registry
	registrations      []registration
	registrationByName map[string]registration
	workersDone        chan struct{}
	activeWorkers      int
	mu                 sync.Mutex
	id                 uuid.UUID
	lastLeaderSuccess  time.Time
	isLeader           bool
	started            bool
}

type startupState struct {
	done    chan struct{}
	err     error
	settled bool
}

func newStartupState() *startupState {
	return &startupState{done: make(chan struct{})}
}

type processedBatch struct {
	checkpoint      store.Cursor
	handledCount    int
	progressed      bool
	checkpointMoved bool
	fullWindow      bool
}

// batchError carries the failing events, target cursor, and any prefix cursor
// already committed during a partial-batch apply so the handler loop can retry
// or escalate to a poison handler without duplicating completed work.
type batchError struct {
	cause         error
	rows          []store.PersistedEvent
	target        store.Cursor
	committed     store.Cursor
	handledBefore int
	hasCommitted  bool
}

func (e *batchError) Error() string { return e.cause.Error() }

func (e *batchError) Unwrap() error { return e.cause }

type batchPlan struct {
	rows       []store.PersistedEvent
	checkpoint store.Cursor
	target     store.Cursor
	head       store.Cursor
	fullWindow bool
}

// New constructs a Daemon with the provided database handle, event store, and
// handler registry. The registry selects the processing path for each handler
// from its shape. New validates options, strategies, required dependencies, and
// registry entries before returning the daemon.
func New(db PgxPool, eventStore consumerStore, registry *Registry, opts ...Option) (*Daemon, error) {
	config, err := applyOptions(opts...)
	if err != nil {
		return nil, err
	}

	disp, err := newDispatcher(db, eventStore, &config)
	if err != nil {
		return nil, err
	}

	daemon := &Daemon{
		id:               uuid.New(),
		db:               db,
		store:            eventStore,
		registry:         registry,
		config:           config,
		dispatcher:       disp,
		runningHandlers:  make(map[string]context.CancelFunc),
		failedHandlers:   make(map[string]error),
		handlerDone:      make(map[string]chan struct{}),
		startup:          newStartupState(),
		assignmentWakeup: make(chan struct{}, 1),
	}

	if registry != nil {
		daemon.registrations = append([]registration(nil), registry.registrations...)
		daemon.registrationByName = make(map[string]registration, len(daemon.registrations))
		for _, entry := range daemon.registrations {
			daemon.registrationByName[entry.name] = entry
		}
	}

	if err := daemon.validate(); err != nil {
		return nil, err
	}

	return daemon, nil
}

// ID returns the unique identifier of this consumer instance.
func (d *Daemon) ID() uuid.UUID {
	return d.id
}

// WaitReady blocks until the daemon completes startup initialization (instance
// registration, initial checkpoint seeding including WithStartFromHead, handler
// registration, and background loop launch), fails before becoming ready, exits
// due to pre-ready cancellation/Stop (returning ErrStoppedBeforeReady), or ctx is
// canceled.
//
// It is safe to call WaitReady concurrently from multiple goroutines, including
// before the goroutine running Start begins executing.
func (d *Daemon) WaitReady(ctx context.Context) error {
	if ctx == nil {
		return errors.New("wait ready: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	d.mu.Lock()
	state := d.ensureStartupLocked()
	done := state.done
	settled := state.settled
	err := state.err
	d.mu.Unlock()

	if settled {
		return err
	}

	select {
	case <-done:
		return state.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Start registers the instance, starts its background loops, and blocks until the
// provided context is canceled or a fatal internal error occurs.
func (d *Daemon) Start(parent context.Context) error {
	if valErr := d.validate(); valErr != nil {
		d.settleValidationFailure(valErr)
		return valErr
	}

	controlCtx, controlCancel := context.WithCancel(parent)
	processingCtx, processingCancel := context.WithCancel(context.Background())
	startup, fatalErrCh, err := d.markStarted(controlCancel, processingCancel)
	if err != nil {
		controlCancel()
		processingCancel()
		return err
	}
	defer d.markStopped()

	registered := false
	defer func() {
		controlCancel()
		d.shutdown(&registered)
	}()

	if initErr := d.initialize(controlCtx, &registered); initErr != nil {
		if controlCtx.Err() != nil && (errors.Is(initErr, context.Canceled) || errors.Is(initErr, context.DeadlineExceeded) || errors.Is(initErr, controlCtx.Err())) {
			d.settleStartup(startup, fmt.Errorf("%w: %w", ErrStoppedBeforeReady, controlCtx.Err()))
			return nil
		}
		d.settleStartup(startup, initErr)
		return initErr
	}

	leaderDone := make(chan struct{})
	d.setLeaderDone(leaderDone)

	d.startBackground(controlCtx, func() { d.runHeartbeatLoop(controlCtx) })
	d.addWorker()
	go func() {
		defer d.workerDone()
		defer close(leaderDone)

		select {
		case <-controlCtx.Done():
			return
		default:
		}

		d.runLeaderLoop(controlCtx)
	}()
	d.startBackground(controlCtx, func() { d.runAssignmentLoop(controlCtx, processingCtx) })
	d.startBackground(controlCtx, func() {
		if runErr := d.dispatcher.Start(controlCtx); runErr != nil && controlCtx.Err() == nil {
			d.reportFatal(fmt.Errorf("start dispatcher: %w", runErr))
		}
	})

	d.settleStartup(startup, nil)

	select {
	case runErr := <-fatalErrCh:
		return runErr
	case <-controlCtx.Done():
		return nil
	}
}

func (d *Daemon) initialize(ctx context.Context, registered *bool) error {
	cleanupThreshold := d.startupInstanceCleanupThreshold()
	removedRows, err := postgres.CleanupStaleInstances(ctx, d.db, d.instancesTable(), cleanupThreshold)
	if err != nil {
		return fmt.Errorf("cleanup stale instances: %w", err)
	}
	if removedRows > 0 {
		d.logger().Info(ctx,
			"cleaned stale instance registrations",
			"instance_id", d.id,
			"threshold", cleanupThreshold,
			"removed_rows", removedRows,
		)
	}

	if err := postgres.RegisterInstance(ctx, d.db, d.instancesTable(), d.id); err != nil {
		return fmt.Errorf("register instance: %w", err)
	}
	*registered = true
	d.logger().Info(ctx, "instance registered", "instance_id", d.id)

	if err := d.ensureInitialCheckpoints(ctx); err != nil {
		return err
	}

	if err := postgres.EnsureHandlersRegistered(ctx, d.db, d.assignmentsTable(), d.handlerNames()); err != nil {
		return fmt.Errorf("ensure handlers registered: %w", err)
	}

	return nil
}

func (d *Daemon) ensureInitialCheckpoints(ctx context.Context) error {
	needsHead := false
	for _, entry := range d.registrations {
		if err := validateStartPosition(entry); err != nil {
			return err
		}
		if entry.startPosition == startFromHead {
			needsHead = true
		}
	}

	var head store.Cursor
	if needsHead {
		var err error
		head, err = d.settledHead(ctx)
		if err != nil {
			return fmt.Errorf("resolve head start cursor: %w", err)
		}
	}

	for _, entry := range d.registrations {
		var initial store.Cursor
		switch entry.startPosition {
		case startFromBeginning:
			initial = store.Cursor{}
		case startFromHead:
			initial = head
		case startFromCursor:
			if entry.startCursor == nil {
				return fmt.Errorf("handler %q: %w: missing start cursor", entry.name, ErrInvalidStartCursor)
			}
			initial = *entry.startCursor
		default:
			return fmt.Errorf("handler %q: %w: unknown start position %d", entry.name, ErrInvalidStartCursor, entry.startPosition)
		}

		if err := postgres.EnsureCheckpointExistsAt(ctx, d.db, d.checkpointsTable(), entry.name, initial); err != nil {
			return err
		}
	}

	return nil
}

func (d *Daemon) settledHead(ctx context.Context) (store.Cursor, error) {
	if d.store == nil {
		return store.Cursor{}, ErrNilStore
	}

	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return store.Cursor{}, fmt.Errorf("begin head lookup transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "initialize head lookup rollback failed", "instance_id", d.id, "error", rollbackErr)
		}
	}()

	return d.store.GetHead(ctx, tx)
}

func (d *Daemon) shutdown(registered *bool) {
	logger := d.logger()
	d.stopAllHandlers()

	timeout := d.shutdownTimeout()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), timeout)
	defer shutdownCancel()

	if done := d.workersDoneChan(); done != nil {
		select {
		case <-done:
		case <-time.After(timeout):
			if processingCancel := d.getProcessingCancel(); processingCancel != nil {
				logger.Error(shutdownCtx, "daemon shutdown timed out; canceling active batches", "instance_id", d.id)
				processingCancel()
			}

			select {
			case <-done:
			case <-time.After(timeout):
				logger.Error(shutdownCtx, "daemon shutdown did not complete after forced cancellation", "instance_id", d.id)
			}
		}
	}

	// A stuck handler can keep the overall wait above from completing, but the
	// leader loop only needs to stop before the leader connection is released
	// safely, otherwise releasing it races with an in-flight rebalance.
	if leaderDone := d.getLeaderDone(); leaderDone != nil {
		select {
		case <-leaderDone:
		case <-time.After(timeout):
			logger.Error(shutdownCtx, "leader loop did not stop; skipping leader connection release", "instance_id", d.id)
			return
		}
	}

	// Waiting for in-flight batches can exhaust shutdownCtx, so give leader
	// release and instance removal their own bounded context instead of leaving
	// an advisory lock, lease, or instance registration held.
	releaseCtx, releaseCancel := context.WithTimeout(context.Background(), timeout)
	defer releaseCancel()

	if releaseErr := d.releaseLeaderConnection(releaseCtx); releaseErr != nil {
		logger.Error(releaseCtx, "failed to release leader connection", "instance_id", d.id, "error", releaseErr)
	}

	// Remove the instance registration only after handlers and the leader loop
	// have stopped so FK cascades (ON DELETE SET NULL / ON DELETE CASCADE) do
	// not strip ownership or leadership leases while work is still draining.
	if *registered {
		if removeErr := postgres.RemoveInstance(releaseCtx, d.db, d.instancesTable(), d.id); removeErr != nil {
			logger.Error(releaseCtx, "failed to remove instance registration", "instance_id", d.id, "error", removeErr)
		} else {
			logger.Info(releaseCtx, "instance removed", "instance_id", d.id)
		}
	}
}

// Stop requests shutdown of a running daemon.
func (d *Daemon) Stop() {
	d.mu.Lock()
	cancel := d.cancel
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// reportFatal sends a fatal error to the daemon's error channel and cancels
// the control context to initiate shutdown. Safe for concurrent calls; only
// the first error is captured.
func (d *Daemon) reportFatal(err error) {
	if err == nil {
		return
	}

	d.mu.Lock()
	fatalErrCh := d.fatalErrCh
	cancel := d.cancel
	d.mu.Unlock()

	if fatalErrCh != nil {
		select {
		case fatalErrCh <- err:
		default:
		}
	}

	if cancel != nil {
		cancel()
	}
}

func (d *Daemon) validate() error {
	if d.db == nil {
		return ErrNilDB
	}
	if d.store == nil {
		return ErrNilStore
	}
	if d.dispatcher == nil {
		return ErrNilDispatcher
	}
	if err := validateConfig(&d.config); err != nil {
		return err
	}

	if d.registry == nil {
		return ErrNilRegistry
	}
	if err := d.registry.validate(); err != nil {
		return err
	}

	if d.config.LeaderLockKey == nil {
		if _, err := postgres.DeriveLeaderLockKey(d.instancesTable(), d.assignmentsTable(), d.checkpointsTable()); err != nil {
			return err
		}
	}

	seen := make(map[string]struct{}, len(d.registrations))
	for idx, entry := range d.registrations {
		if strings.TrimSpace(entry.name) == "" {
			return fmt.Errorf("handler at index %d: %w", idx, ErrEmptyHandlerName)
		}

		if _, exists := seen[entry.name]; exists {
			return fmt.Errorf("%w: %q", ErrDuplicateHandlerName, entry.name)
		}

		if err := validateStartPosition(entry); err != nil {
			return err
		}

		if entry.policy != FailurePolicyFailFast && entry.policy != FailurePolicyRetry {
			return fmt.Errorf("handler %q: %w: %d", entry.name, ErrInvalidFailurePolicy, entry.policy)
		}

		seen[entry.name] = struct{}{}
	}

	return nil
}

func validateStartPosition(entry registration) error {
	switch entry.startPosition {
	case startFromBeginning, startFromHead:
		return nil
	case startFromCursor:
		if entry.startCursor == nil {
			return fmt.Errorf("handler %q: %w: missing start cursor", entry.name, ErrInvalidStartCursor)
		}
		if entry.startCursor.TransactionID == 0 || entry.startCursor.GlobalPosition < 0 {
			return fmt.Errorf("handler %q: %w", entry.name, ErrInvalidStartCursor)
		}
		return nil
	default:
		return fmt.Errorf("handler %q: %w: unknown start position %d", entry.name, ErrInvalidStartCursor, entry.startPosition)
	}
}

func (d *Daemon) ensureStartupLocked() *startupState {
	if d.startup == nil {
		d.startup = newStartupState()
	}

	return d.startup
}

func (d *Daemon) settleValidationFailure(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.started {
		return
	}

	state := d.ensureStartupLocked()
	if state.settled {
		return
	}

	state.settled = true
	state.err = err
	close(state.done)
}

func (d *Daemon) settleStartup(state *startupState, err error) {
	if state == nil {
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if state.settled {
		return
	}

	state.settled = true
	state.err = err
	close(state.done)
}

func (d *Daemon) markStarted(cancel, processingCancel context.CancelFunc) (*startupState, chan error, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.started {
		return nil, nil, ErrAlreadyStarted
	}
	if d.activeWorkers > 0 {
		return nil, nil, fmt.Errorf("%w: previous shutdown still draining", ErrAlreadyStarted)
	}

	state := d.ensureStartupLocked()
	if state.settled {
		state = newStartupState()
		d.startup = state
	}
	if d.assignmentWakeup == nil {
		d.assignmentWakeup = make(chan struct{}, 1)
	}

	fatalErrCh := make(chan error, 1)
	d.cancel = cancel
	d.processingCancel = processingCancel
	d.fatalErrCh = fatalErrCh
	d.leaderDone = nil
	d.started = true
	return state, fatalErrCh, nil
}

func (d *Daemon) markStopped() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.cancel = nil
	d.processingCancel = nil
	if d.activeWorkers == 0 {
		d.leaderDone = nil
	}
	d.started = false
}

func (d *Daemon) addWorker() {
	d.mu.Lock()
	d.addWorkerLocked()
	d.mu.Unlock()
}

func (d *Daemon) addWorkerLocked() {
	if d.activeWorkers == 0 {
		d.workersDone = make(chan struct{})
	}
	d.activeWorkers++
}

func (d *Daemon) workerDone() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.activeWorkers--
	if d.activeWorkers == 0 && d.workersDone != nil {
		close(d.workersDone)
		d.workersDone = nil
	}
}

func (d *Daemon) workersDoneChan() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.workersDone
}

func (d *Daemon) setLeaderDone(ch chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.leaderDone = ch
}

func (d *Daemon) getLeaderDone() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.leaderDone
}

func (d *Daemon) startBackground(ctx context.Context, fn func()) {
	d.addWorker()

	go func() {
		defer d.workerDone()

		select {
		case <-ctx.Done():
			return
		default:
		}

		fn()
	}()
}

func (d *Daemon) runHeartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(d.config.HeartbeatInterval)
	defer ticker.Stop()

	missingRegistrationCount := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := postgres.UpdateHeartbeat(ctx, d.db, d.instancesTable(), d.id); err != nil && ctx.Err() == nil {
				if errors.Is(err, postgres.ErrInstanceRegistrationMissing) {
					missingRegistrationCount++
					if missingRegistrationCount < missingRegistrationRetryLimit {
						d.logger().Error(ctx,
							"instance registration missing during heartbeat; retrying before shutdown",
							"instance_id", d.id,
							"attempt", missingRegistrationCount,
							"error", err,
						)
						continue
					}
					d.reportFatal(fmt.Errorf("instance registration lost during heartbeat: %w", err))
					return
				}
				missingRegistrationCount = 0
				d.logger().Error(ctx, "failed to update instance heartbeat", "instance_id", d.id, "error", err)
				continue
			}

			missingRegistrationCount = 0
			if d.config.Observer != nil {
				d.config.Observer.OnHeartbeat(ctx, DaemonStats{
					InstanceID: d.id,
					IsLeader:   d.leaderActive(),
				})
			}
		}
	}
}

func (d *Daemon) runLeaderLoop(ctx context.Context) {
	if err := d.leaderCycle(ctx); err != nil && ctx.Err() == nil {
		d.logger().Error(ctx, "leader cycle failed", "instance_id", d.id, "error", err)
	}

	ticker := time.NewTicker(d.config.RebalanceInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := d.leaderCycle(ctx); err != nil && ctx.Err() == nil {
				d.logger().Error(ctx, "leader cycle failed", "instance_id", d.id, "error", err)
			}
		}
	}
}

func (d *Daemon) leaderCycle(ctx context.Context) error {
	switch d.config.LeaderStrategy {
	case LeaderStrategyLease:
		return d.leaderCycleLease(ctx)
	case LeaderStrategyAdvisory:
		return d.leaderCycleAdvisory(ctx)
	default:
		return fmt.Errorf("%w: %q", ErrInvalidLeaderStrategy, d.config.LeaderStrategy)
	}
}

func (d *Daemon) leaderCycleAdvisory(ctx context.Context) error {
	conn, err := d.ensureLeaderConn(ctx)
	if err != nil {
		return err
	}

	if d.leaderActive() {
		if pingErr := conn.Ping(ctx); pingErr != nil {
			d.logger().Error(ctx, "leader connection ping failed; relinquishing leadership", "instance_id", d.id, "error", pingErr)
			d.dropLeaderConnection(ctx)
			return nil
		}

		return d.rebalance(ctx, conn)
	}

	lockKey, err := d.leaderLockKey()
	if err != nil {
		return err
	}

	acquired, err := postgres.TryAcquireLeaderLockWithKey(ctx, conn, lockKey)
	if err != nil {
		d.logger().Error(ctx, "failed to acquire leader lock", "instance_id", d.id, "error", err)
		d.dropLeaderConnection(ctx)
		return nil
	}

	if !acquired {
		return nil
	}

	d.setLeader(true)
	d.logger().Info(ctx, "instance became leader", "instance_id", d.id)

	if err := d.rebalance(ctx, conn); err != nil {
		return fmt.Errorf("rebalance after leader acquisition: %w", err)
	}

	return nil
}

func (d *Daemon) leaderCycleLease(ctx context.Context) error {
	now := timeNow()

	d.mu.Lock()
	lastSuccess := d.lastLeaderSuccess
	isCurrentlyLeader := d.isLeader
	d.mu.Unlock()

	// Self-demotion check: if we are leader, verify we successfully renewed within HeartbeatTimeout.
	if isCurrentlyLeader && !lastSuccess.IsZero() && now.Sub(lastSuccess) >= d.config.HeartbeatTimeout {
		d.clearLeaderLease()
		d.logger().Error(ctx, "leadership lease expired locally; relinquishing leadership", "instance_id", d.id, "last_success", lastSuccess, "elapsed", now.Sub(lastSuccess))
		return nil
	}

	acquired, err := postgres.TryAcquireLease(ctx, d.db, d.config.LeaderLeasesTable, d.id, d.config.HeartbeatTimeout)
	if err != nil {
		d.logger().Error(ctx, "failed to update leader lease in database", "instance_id", d.id, "error", err)
		return nil
	}

	if !acquired {
		if isCurrentlyLeader {
			d.clearLeaderLease()
			d.logger().Info(ctx, "instance lost leader lease; relinquishing leadership", "instance_id", d.id)
		}
		return nil
	}

	d.mu.Lock()
	d.lastLeaderSuccess = now
	d.mu.Unlock()

	if !isCurrentlyLeader {
		d.setLeader(true)
		d.logger().Info(ctx, "instance became leader (lease acquired)", "instance_id", d.id)
	}

	conn, err := d.db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("get connection for lease rebalance: %w", err)
	}
	defer conn.Release()

	if err := d.rebalance(ctx, conn); err != nil {
		return fmt.Errorf("rebalance after leader lease acquisition: %w", err)
	}

	return nil
}

func (d *Daemon) rebalance(ctx context.Context, conn *pgxpool.Conn) error {
	if err := d.validateLeaderStrategy(); err != nil {
		return err
	}

	liveInstances, err := postgres.ListLiveInstances(ctx, conn, d.instancesTable(), d.config.HeartbeatTimeout)
	if err != nil {
		return fmt.Errorf("list live instances: %w", err)
	}

	assignments, err := postgres.GetAssignments(ctx, conn, d.assignmentsTable())
	if err != nil {
		return fmt.Errorf("get assignments: %w", err)
	}

	if !postgres.NeedsRebalance(assignments, liveInstances) {
		d.logger().Debug(ctx, "rebalance skipped; assignments already balanced", "instance_id", d.id, "live_instances", len(liveInstances))
		return nil
	}

	handlerNames := make([]string, 0, len(assignments))
	for _, assignment := range assignments {
		handlerNames = append(handlerNames, assignment.HandlerName)
	}

	nextAssignments := postgres.ComputeAssignments(handlerNames, liveInstances)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin rebalance transaction: %w", err)
	}

	committed := false
	defer func() {
		if committed {
			return
		}

		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "rebalance rollback failed", "instance_id", d.id, "error", rollbackErr)
		}
	}()

	if err := d.assertLeadershipForRebalance(ctx, tx); err != nil {
		return err
	}

	if err := applyAssignments(ctx, tx, d.assignmentsTable(), nextAssignments); err != nil {
		return fmt.Errorf("apply assignments: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit rebalance transaction: %w", err)
	}
	committed = true

	d.logger().Info(ctx, "handler assignments updated", "instance_id", d.id, "live_instances", len(liveInstances), "handlers", len(handlerNames))
	d.notifyAssignmentLoop()
	if d.config.Observer != nil {
		d.config.Observer.OnRebalance(ctx, nextAssignments)
	}
	return nil
}

func (d *Daemon) validateLeaderStrategy() error {
	switch d.config.LeaderStrategy {
	case LeaderStrategyAdvisory, LeaderStrategyLease:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidLeaderStrategy, d.config.LeaderStrategy)
	}
}

func (d *Daemon) assertLeadershipForRebalance(ctx context.Context, tx pgx.Tx) error {
	switch d.config.LeaderStrategy {
	case LeaderStrategyLease:
		if err := postgres.AssertLeaseHeld(ctx, tx, d.config.LeaderLeasesTable, d.id); err != nil {
			if errors.Is(err, postgres.ErrLeaseNotHeld) {
				d.clearLeaderLease()
			}
			return fmt.Errorf("assert leader lease: %w", err)
		}
		return nil
	case LeaderStrategyAdvisory:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidLeaderStrategy, d.config.LeaderStrategy)
	}
}

func (d *Daemon) notifyAssignmentLoop() {
	d.mu.Lock()
	ch := d.assignmentWakeup
	d.mu.Unlock()
	if ch == nil {
		return
	}

	select {
	case ch <- struct{}{}:
	default:
	}
}

func (d *Daemon) runAssignmentLoop(ctx, processingCtx context.Context) {
	d.syncAndLogAssignments(ctx, processingCtx)

	d.mu.Lock()
	assignmentWakeup := d.assignmentWakeup
	d.mu.Unlock()

	ticker := time.NewTicker(d.assignmentPollInterval())
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-assignmentWakeup:
			d.syncAndLogAssignments(ctx, processingCtx)
		case <-ticker.C:
			d.syncAndLogAssignments(ctx, processingCtx)
		}
	}
}

func (d *Daemon) syncAndLogAssignments(ctx, processingCtx context.Context) {
	if err := d.syncAssignments(ctx, processingCtx); err != nil && ctx.Err() == nil {
		d.logger().Error(ctx, "assignment sync failed", "instance_id", d.id, "error", err)
	}
}

func (d *Daemon) syncAssignments(ctx, processingCtx context.Context) error {
	assignments, err := postgres.GetAssignments(ctx, d.db, d.assignmentsTable())
	if err != nil {
		return fmt.Errorf("get assignments: %w", err)
	}

	desired := make(map[string]registration, len(d.registrations))
	for _, assignment := range assignments {
		if !assignment.Assigned || assignment.InstanceID != d.id {
			continue
		}

		if d.handlerFailed(assignment.HandlerName) {
			continue
		}

		entry, ok := d.registrationFor(assignment.HandlerName)
		if !ok {
			d.logger().Info(ctx, "assigned handler is not registered on this instance; skipping",
				"severity", "warn",
				"instance_id", d.id,
				"handler", assignment.HandlerName,
			)
			if d.config.Observer != nil {
				d.config.Observer.OnUnregisteredHandlerAssigned(ctx, UnregisteredHandlerStats{
					InstanceID:  d.id,
					HandlerName: assignment.HandlerName,
				})
			}
			continue
		}

		desired[assignment.HandlerName] = entry
	}

	type handlerStart struct {
		ctx     context.Context
		done    chan struct{}
		handler registration
	}

	type handlerStop struct {
		cancel context.CancelFunc
		name   string
	}

	var toStart []handlerStart
	var toStop []handlerStop

	d.mu.Lock()
	for name, assignedHandler := range desired {
		if _, running := d.runningHandlers[name]; running {
			continue
		}

		handlerCtx, handlerCancel := context.WithCancel(context.Background()) //nolint:gosec // cancel stored in runningHandlers for later cleanup
		done := make(chan struct{})
		d.runningHandlers[name] = handlerCancel
		d.handlerDone[name] = done
		d.addWorkerLocked()
		toStart = append(toStart, handlerStart{
			handler: assignedHandler,
			ctx:     handlerCtx,
			done:    done,
		})
	}

	for name, cancel := range d.runningHandlers {
		if _, shouldRun := desired[name]; shouldRun {
			continue
		}

		toStop = append(toStop, handlerStop{
			name:   name,
			cancel: cancel,
		})
	}
	d.mu.Unlock()

	for _, stopRequest := range toStop {
		d.logger().Info(ctx, "stopping handler", "instance_id", d.id, "handler", stopRequest.name)
		stopRequest.cancel()
	}

	for _, startRequest := range toStart {
		d.logger().Info(ctx, "starting handler", "instance_id", d.id, "handler", startRequest.handler.name)

		go func(handlerCtx context.Context, done chan struct{}, entry registration) {
			defer d.workerDone()
			defer close(done)
			defer d.finishHandler(entry.name, done)

			d.runHandler(ctx, processingCtx, handlerCtx, entry)
		}(startRequest.ctx, startRequest.done, startRequest.handler)
	}

	return nil
}

//nolint:gocyclo // orchestration loop with clear structure
func (d *Daemon) runHandler(
	controlCtx, processingCtx, assignmentCtx context.Context,
	entry registration,
) {
	logger := d.logger()
	handlerName := entry.name
	basePollInterval := d.config.PollInterval
	currentPollInterval := basePollInterval
	delay := time.Duration(0)
	consecutiveFailures := 0
	batchFailures := 0
	var firstFailureAt time.Time

	logger.Info(controlCtx, "handler loop started", "instance_id", d.id, "handler", handlerName)
	defer logger.Info(context.Background(), "handler loop stopped", "instance_id", d.id, "handler", handlerName)

	for {
		if delay > 0 {
			woken, ok := d.waitForDelay(controlCtx, assignmentCtx, delay, consecutiveFailures == 0)
			if !ok {
				return
			}
			if woken {
				currentPollInterval = basePollInterval
			}
		} else {
			select {
			case <-controlCtx.Done():
				return
			case <-assignmentCtx.Done():
				return
			default:
			}
		}

		select {
		case <-controlCtx.Done():
			return
		case <-assignmentCtx.Done():
			return
		default:
		}

		result, err := d.processBatch(processingCtx, entry)
		if controlCtx.Err() != nil || assignmentCtx.Err() != nil {
			return
		}

		if err != nil {
			if errors.Is(err, errOwnershipLost) {
				logger.Info(controlCtx, "handler ownership lost; stopping handler", "instance_id", d.id, "handler", handlerName)
				return
			}

			var failedBatch *batchError
			errors.As(err, &failedBatch)
			if failedBatch != nil && failedBatch.hasCommitted {
				// Partial prefix checkpoint moved onto a new failing event; start a fresh retry budget.
				consecutiveFailures = 0
				batchFailures = 0
				firstFailureAt = time.Time{}
			}

			if firstFailureAt.IsZero() {
				firstFailureAt = timeNow()
			}
			consecutiveFailures++
			if failedBatch != nil {
				batchFailures++
			}

			retryable := failure.IsRetryable(err) ||
				errors.Is(err, context.DeadlineExceeded) ||
				errors.Is(err, context.Canceled)
			permanent := failure.IsPermanent(err)
			retriesExhausted := failedBatch != nil &&
				(retryable || entry.policy == FailurePolicyRetry) &&
				entry.maxRetries > 0 &&
				batchFailures > entry.maxRetries

			switch {
			case permanent || retriesExhausted:
				if !d.handleTerminalFailure(controlCtx, entry, firstFailureAt, consecutiveFailures, failedBatch, err, permanent) {
					return
				}

				consecutiveFailures = 0
				batchFailures = 0
				firstFailureAt = time.Time{}
				delay = 0

			case retryable || entry.policy == FailurePolicyRetry:
				logger.Error(controlCtx, "handler batch failed; retrying",
					"instance_id", d.id, "handler", handlerName,
					"error", err, "consecutive_failures", consecutiveFailures)
				d.observeDegraded(controlCtx, entry, firstFailureAt, consecutiveFailures, err)
				currentPollInterval = nextPollInterval(currentPollInterval, d.config.MaxPollInterval, basePollInterval)
				delay = currentPollInterval

			case entry.policy == FailurePolicyFailFast:
				logger.Error(controlCtx, "handler batch failed",
					"instance_id", d.id, "handler", handlerName,
					"error", err, "consecutive_failures", consecutiveFailures)

				if d.config.MaxConsecutiveFailures > 0 && consecutiveFailures >= d.config.MaxConsecutiveFailures {
					d.reportFatal(fmt.Errorf("%w: handler %s failed %d times: %w",
						ErrConsecutiveFailures, handlerName, consecutiveFailures, err))
					return
				}

				delay = currentPollInterval

			default:
				d.reportFatal(fmt.Errorf("handler %q: %w: %d", handlerName, ErrInvalidFailurePolicy, entry.policy))
				return
			}

			continue
		}

		consecutiveFailures = 0
		batchFailures = 0
		firstFailureAt = time.Time{}

		if !result.progressed {
			if result.checkpointMoved {
				currentPollInterval = basePollInterval
				delay = d.config.BatchPause
				continue
			}

			currentPollInterval = nextPollInterval(currentPollInterval, d.config.MaxPollInterval, basePollInterval)
			delay = currentPollInterval
			continue
		}

		currentPollInterval = basePollInterval

		if assignmentCtx.Err() != nil {
			return
		}

		if result.fullWindow {
			delay = d.config.BatchPause
			continue
		}

		delay = currentPollInterval
	}
}

// handleTerminalFailure resolves a Permanent failure or exhausted retry budget
// by invoking PoisonHandler (if configured) and skipping the failing batch/event,
// or stopping only the affected handler. It returns true if the failure was
// skipped and the loop may continue.
func (d *Daemon) handleTerminalFailure(
	ctx context.Context,
	entry registration,
	firstFailureAt time.Time,
	consecutiveFailures int,
	failedBatch *batchError,
	err error,
	permanent bool,
) bool {
	logger := d.logger()
	handlerName := entry.name

	if failedBatch != nil && entry.poison != nil {
		if poisonErr := entry.poison(ctx, handlerName, failedBatch.rows, failedBatch.cause); poisonErr != nil {
			logger.Error(ctx, "poison handler rejected the batch; stopping handler",
				"instance_id", d.id, "handler", handlerName, "error", poisonErr)
			d.observeDegraded(ctx, entry, firstFailureAt, consecutiveFailures, poisonErr)
			d.markHandlerFailed(handlerName, poisonErr)
			return false
		}

		if skipErr := d.skipPoisonBatch(ctx, entry, failedBatch); skipErr != nil {
			if errors.Is(skipErr, errOwnershipLost) {
				logger.Info(ctx, "handler ownership lost; stopping handler", "instance_id", d.id, "handler", handlerName)
				return false
			}
			logger.Error(ctx, "failed to skip poison batch; stopping handler",
				"instance_id", d.id, "handler", handlerName, "error", skipErr)
			d.observeDegraded(ctx, entry, firstFailureAt, consecutiveFailures, skipErr)
			d.markHandlerFailed(handlerName, skipErr)
			return false
		}

		logger.Error(ctx, "handler skipped a poison batch",
			"instance_id", d.id, "handler", handlerName,
			"target_tx_id", failedBatch.target.TransactionID,
			"target_position", failedBatch.target.GlobalPosition,
			"event_count", len(failedBatch.rows), "error", failedBatch.cause)
		d.observePoisonSkipped(ctx, entry, failedBatch)
		return true
	}

	stopMsg := "handler exhausted max retries; stopping handler"
	if permanent {
		stopMsg = "handler returned a permanent error; stopping handler"
	}
	logger.Error(ctx, stopMsg, "instance_id", d.id, "handler", handlerName, "error", err)
	d.observeDegraded(ctx, entry, firstFailureAt, consecutiveFailures, err)
	d.markHandlerFailed(handlerName, err)
	return false
}

func (d *Daemon) handlerFailed(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, failed := d.failedHandlers[name]

	return failed
}

// markHandlerFailed records that a handler stopped permanently so the
// assignment loop does not restart it until the daemon restarts.
func (d *Daemon) markHandlerFailed(name string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.failedHandlers == nil {
		d.failedHandlers = make(map[string]error)
	}

	d.failedHandlers[name] = err
}

func (d *Daemon) observeDegraded(ctx context.Context, entry registration, firstFailureAt time.Time, consecutive int, err error) {
	if d.config.Observer == nil {
		return
	}

	d.config.Observer.OnHandlerDegraded(ctx, DegradedStats{
		HandlerName:         entry.name,
		FirstFailureAt:      firstFailureAt,
		ConsecutiveFailures: consecutive,
		IsReactor:           entry.isReactor,
		LastError:           err,
	})
}

func (d *Daemon) observePoisonSkipped(ctx context.Context, entry registration, failed *batchError) {
	if d.config.Observer == nil {
		return
	}

	d.config.Observer.OnPoisonBatchSkipped(ctx, PoisonBatchStats{
		HandlerName:         entry.name,
		TargetTransactionID: failed.target.TransactionID,
		TargetPosition:      failed.target.GlobalPosition,
		EventCount:          len(failed.rows),
		IsReactor:           entry.isReactor,
		Cause:               failed.cause,
	})
}

// skipPoisonBatch advances the checkpoint past a batch whose Permanent failure a
// poison handler has recorded. The batch is not applied to the read model; the
// handler's dead-letter store is the durable record.
func (d *Daemon) skipPoisonBatch(ctx context.Context, entry registration, failed *batchError) error {
	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin poison skip transaction for handler %s: %w", entry.name, err)
	}

	committed := false
	defer func() {
		if committed {
			return
		}

		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "poison skip rollback failed", "instance_id", d.id, "handler", entry.name, "error", rollbackErr)
		}
	}()

	assigned, err := d.ensureHandlerOwnership(ctx, tx, entry.name)
	if err != nil {
		return fmt.Errorf("check ownership for handler %s: %w", entry.name, err)
	}
	if !assigned {
		return errOwnershipLost
	}

	currentCheckpoint, err := postgres.GetCheckpointForUpdate(ctx, tx, d.checkpointsTable(), entry.name)
	if err != nil {
		return fmt.Errorf("get checkpoint for handler %s: %w", entry.name, err)
	}
	if !currentCheckpoint.Before(failed.target) {
		return nil
	}

	if err := postgres.SaveCheckpoint(ctx, tx, d.checkpointsTable(), entry.name, failed.target); err != nil {
		return fmt.Errorf("save checkpoint for handler %s: %w", entry.name, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit poison skip transaction for handler %s: %w", entry.name, err)
	}
	committed = true

	return nil
}

func (d *Daemon) processBatch(
	parentCtx context.Context,
	entry registration,
	checkpointOverride ...store.Cursor,
) (processedBatch, error) {
	start := timeNow()
	ctx := parentCtx
	if d.config.BatchTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parentCtx, d.config.BatchTimeout)
		defer cancel()
	}

	probe, err := d.probeBatch(ctx, entry.name, checkpointOverride...)
	if err != nil {
		if d.config.Observer != nil {
			d.config.Observer.OnBatchProcessed(ctx, BatchStats{
				HandlerName: entry.name,
				Duration:    timeNow().Sub(start),
				Detached:    !entry.applier.transactional(),
				IsReactor:   entry.isReactor,
				Error:       err,
			})
		}
		return processedBatch{}, err
	}

	if len(probe.rows) == 0 || !probe.checkpoint.Before(probe.target) {
		return processedBatch{
			fullWindow: probe.fullWindow,
			checkpoint: probe.checkpoint,
		}, nil
	}

	result, err := d.processProbedBatch(parentCtx, ctx, entry, &probe)
	duration := timeNow().Sub(start)
	if err != nil {
		lastCursor := probe.checkpoint
		handledCount := 0
		var failedBatch *batchError
		if errors.As(err, &failedBatch) && failedBatch.hasCommitted {
			lastCursor = failedBatch.committed
			handledCount = failedBatch.handledBefore
		}
		d.logHeadRegression(ctx, entry.name, lastCursor, probe.head)
		if d.config.Observer != nil {
			stats := buildBatchStats(
				entry,
				probe.checkpoint,
				lastCursor,
				probe.head,
				len(probe.rows),
				handledCount,
				duration,
				err,
			)
			d.config.Observer.OnBatchProcessed(ctx, stats)
		}
		return processedBatch{}, err
	}

	d.logHeadRegression(ctx, entry.name, result.checkpoint, probe.head)
	if d.config.Observer != nil {
		stats := buildBatchStats(
			entry,
			probe.checkpoint,
			result.checkpoint,
			probe.head,
			len(probe.rows),
			result.handledCount,
			duration,
			nil,
		)
		d.config.Observer.OnBatchProcessed(ctx, stats)
	}

	return result, nil
}

func (d *Daemon) logHeadRegression(ctx context.Context, handlerName string, lastCursor, headCursor store.Cursor) {
	if !headCursor.Before(lastCursor) {
		return
	}
	d.logger().Error(ctx,
		"settled head cursor regressed behind checkpoint",
		"instance_id", d.id,
		"handler", handlerName,
		"last_transaction_id", lastCursor.TransactionID,
		"last_position", lastCursor.GlobalPosition,
		"head_transaction_id", headCursor.TransactionID,
		"head_position", headCursor.GlobalPosition,
	)
}

func buildBatchStats(
	entry registration,
	startCursor, lastCursor, headCursor store.Cursor,
	eventsRead, eventsHandled int,
	duration time.Duration,
	err error,
) BatchStats {
	var lag int64
	if lastCursor.Before(headCursor) {
		if headCursor.GlobalPosition > lastCursor.GlobalPosition {
			lag = headCursor.GlobalPosition - lastCursor.GlobalPosition
		} else {
			// Transaction IDs can advance ahead of global_position when
			// sequence values are assigned out of commit order; report a
			// lower bound of 1 because headCursor is strictly ahead.
			lag = 1
		}
	}

	return BatchStats{
		HandlerName:        entry.name,
		StartTransactionID: startCursor.TransactionID,
		StartPosition:      startCursor.GlobalPosition,
		LastTransactionID:  lastCursor.TransactionID,
		LastPosition:       lastCursor.GlobalPosition,
		HeadTransactionID:  headCursor.TransactionID,
		HeadPosition:       headCursor.GlobalPosition,
		Lag:                lag,
		EventsRead:         eventsRead,
		EventsHandled:      eventsHandled,
		Duration:           duration,
		Detached:           !entry.applier.transactional(),
		IsReactor:          entry.isReactor,
		Error:              err,
	}
}

func (d *Daemon) probeBatch(
	ctx context.Context,
	handlerName string,
	checkpointOverride ...store.Cursor,
) (batchPlan, error) {
	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return batchPlan{}, fmt.Errorf("begin batch probe transaction for handler %s: %w", handlerName, err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "batch probe rollback failed", "instance_id", d.id, "handler", handlerName, "error", rollbackErr)
		}
	}()

	var startCursor store.Cursor
	if len(checkpointOverride) > 0 {
		startCursor = checkpointOverride[0]
	} else {
		startCursor, err = postgres.GetCheckpoint(ctx, tx, d.checkpointsTable(), handlerName)
		if err != nil {
			return batchPlan{}, fmt.Errorf("get checkpoint for handler %s: %w", handlerName, err)
		}
	}

	rows, err := d.store.ReadEvents(ctx, tx, startCursor, d.config.BatchSize)
	if err != nil {
		return batchPlan{}, fmt.Errorf("read events for handler %s: %w", handlerName, err)
	}
	if len(rows) == 0 {
		return batchPlan{checkpoint: startCursor, target: startCursor, head: startCursor}, nil
	}

	target := cursorOfEvent(rows[len(rows)-1])
	head := target
	settledHead, err := d.store.GetHead(ctx, tx)
	if err != nil {
		return batchPlan{}, fmt.Errorf("query head for handler %s: %w", handlerName, err)
	}
	if head.Before(settledHead) {
		head = settledHead
	}

	return batchPlan{
		rows:       rows,
		checkpoint: startCursor,
		target:     target,
		head:       head,
		fullWindow: d.config.BatchSize > 0 && len(rows) >= d.config.BatchSize,
	}, nil
}

// processProbedBatch applies a probed batch either inside the daemon transaction
// or, for detached handlers, outside it.
//
// ctx is the batch context, bounded by BatchTimeout. parentCtx is the long-lived
// processing context; the detached checkpoint phase derives its own budget from
// parentCtx so a slow external apply cannot starve it.
func (d *Daemon) processProbedBatch(
	parentCtx, ctx context.Context,
	entry registration,
	probe *batchPlan,
) (processedBatch, error) {
	if !entry.applier.transactional() {
		return d.processDetachedBatch(parentCtx, ctx, entry, probe)
	}

	return d.processTxBatch(ctx, entry, probe)
}

// processTxBatch applies a batch inside one transaction so the handler state
// and the checkpoint commit atomically.
func (d *Daemon) processTxBatch(
	ctx context.Context,
	entry registration,
	probe *batchPlan,
) (processedBatch, error) {
	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return processedBatch{}, fmt.Errorf("begin transaction for handler %s: %w", entry.name, err)
	}

	committed := false
	defer func() {
		if committed {
			return
		}

		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "handler transaction rollback failed", "instance_id", d.id, "handler", entry.name, "error", rollbackErr)
		}
	}()

	assigned, err := d.ensureHandlerOwnership(ctx, tx, entry.name)
	if err != nil {
		return processedBatch{}, fmt.Errorf("check ownership for handler %s: %w", entry.name, err)
	}
	if !assigned {
		return processedBatch{}, errOwnershipLost
	}

	currentCheckpoint, err := postgres.GetCheckpointForUpdate(ctx, tx, d.checkpointsTable(), entry.name)
	if err != nil {
		return processedBatch{}, fmt.Errorf("get checkpoint for handler %s: %w", entry.name, err)
	}
	if currentCheckpoint != probe.checkpoint {
		return processedBatch{
			checkpointMoved: true,
			fullWindow:      probe.fullWindow,
			checkpoint:      currentCheckpoint,
		}, nil
	}

	handledCount, err := entry.applier.apply(ctx, tx, probe.rows)
	if err != nil {
		return processedBatch{}, &batchError{cause: err, rows: probe.rows, target: probe.target}
	}

	if err := postgres.SaveCheckpoint(ctx, tx, d.checkpointsTable(), entry.name, probe.target); err != nil {
		return processedBatch{}, fmt.Errorf("save checkpoint for handler %s: %w", entry.name, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return processedBatch{}, fmt.Errorf("commit transaction for handler %s: %w", entry.name, err)
	}
	committed = true

	return processedBatch{
		progressed:   true,
		fullWindow:   probe.fullWindow,
		checkpoint:   probe.target,
		handledCount: handledCount,
	}, nil
}

// processDetachedBatch applies the batch with no transaction held and then
// persists the checkpoint in a short transaction. Delivery is at-least-once, so
// handlers must be idempotent.
//
// It runs two phase-budgeted steps: parentCtx is the long-lived processing context
// and ctx is the batch context bounded by BatchTimeout.
//
//   - The external apply runs on ctx bounded further by DetachedApplyTimeout.
//   - The checkpoint transaction runs on parentCtx bounded by CheckpointTimeout.
//     The budget starts when the checkpoint phase starts, after the apply, so a
//     slow apply never leaves the checkpoint commit already expired.
func (d *Daemon) processDetachedBatch(
	parentCtx, ctx context.Context,
	entry registration,
	probe *batchPlan,
) (processedBatch, error) {
	if !probe.checkpoint.Before(probe.target) {
		return processedBatch{
			fullWindow: probe.fullWindow,
			checkpoint: probe.checkpoint,
		}, nil
	}

	applyCtx, cancelApply := d.detachedApplyContext(ctx)

	target := probe.target
	handledCount, err := entry.applier.apply(applyCtx, nil, probe.rows)
	cancelApply()

	if err != nil {
		return d.handleDetachedApplyError(parentCtx, entry, probe, err)
	}

	checkpointCtx, cancelCheckpoint := d.checkpointContext(parentCtx)
	defer cancelCheckpoint()

	result, err := d.commitDetachedCheckpoint(checkpointCtx, entry, probe)
	if err != nil {
		return processedBatch{}, err
	}
	if !result.progressed {
		return result, nil
	}

	result.checkpoint = target
	result.handledCount = handledCount
	result.fullWindow = probe.fullWindow

	return result, nil
}

func (d *Daemon) handleDetachedApplyError(
	parentCtx context.Context,
	entry registration,
	probe *batchPlan,
	err error,
) (processedBatch, error) {
	var pf *partialApplyFailure
	if !entry.partialCommit || !errors.As(err, &pf) {
		return processedBatch{}, &batchError{
			cause:  unwrapApplyCause(err),
			rows:   probe.rows,
			target: probe.target,
		}
	}
	if pf.lastHandledIdx < 0 || pf.lastHandledIdx >= len(probe.rows) || pf.handledCount < 0 || pf.handledCount > pf.lastHandledIdx {
		return processedBatch{}, fmt.Errorf("%w: handler %s lastHandledIdx=%d handledCount=%d batchLen=%d: %w",
			ErrInvalidPartialApplyState, entry.name, pf.lastHandledIdx, pf.handledCount, len(probe.rows), err)
	}

	failingEvent := probe.rows[pf.lastHandledIdx]
	failingRows := []store.PersistedEvent{failingEvent}
	failingTarget := cursorOfEvent(failingEvent)

	if pf.handledCount <= 0 || pf.lastHandledIdx == 0 {
		return processedBatch{}, &batchError{
			cause:  pf.cause,
			rows:   failingRows,
			target: failingTarget,
		}
	}

	prefixCursor := cursorOfEvent(probe.rows[pf.lastHandledIdx-1])
	prefixPlan := batchPlan{
		checkpoint: probe.checkpoint,
		target:     prefixCursor,
		fullWindow: probe.fullWindow,
	}

	checkpointCtx, cancelCheckpoint := d.checkpointContext(parentCtx)
	defer cancelCheckpoint()

	prefixResult, commitErr := d.commitDetachedCheckpoint(checkpointCtx, entry, &prefixPlan)
	if commitErr != nil {
		return processedBatch{}, commitErr
	}
	if prefixResult.checkpointMoved {
		return prefixResult, nil
	}

	return processedBatch{}, &batchError{
		cause:         pf.cause,
		rows:          failingRows,
		target:        failingTarget,
		committed:     prefixCursor,
		hasCommitted:  true,
		handledBefore: pf.handledCount,
	}
}

func unwrapApplyCause(err error) error {
	var pf *partialApplyFailure
	if errors.As(err, &pf) && pf.cause != nil {
		return pf.cause
	}
	return err
}

//nolint:gocritic // hugeParam: reads cursor coordinates from value event
func cursorOfEvent(event store.PersistedEvent) store.Cursor {
	return store.Cursor{
		TransactionID:  event.TransactionID,
		GlobalPosition: event.GlobalPosition,
	}
}

// detachedApplyContext bounds the external apply of a detached handler. It
// derives from the batch context, so the effective budget is
// min(BatchTimeout, DetachedApplyTimeout).
func (d *Daemon) detachedApplyContext(base context.Context) (context.Context, context.CancelFunc) {
	if d.config.DetachedApplyTimeout > 0 {
		return context.WithTimeout(base, d.config.DetachedApplyTimeout)
	}

	return base, func() {}
}

// checkpointContext bounds the post-apply checkpoint phase of a detached
// handler. It derives from the long-lived processing context rather than the
// batch context, and callers must call it after the apply so the budget is
// measured from the start of the checkpoint phase.
func (d *Daemon) checkpointContext(base context.Context) (context.Context, context.CancelFunc) {
	if d.config.CheckpointTimeout > 0 {
		return context.WithTimeout(base, d.config.CheckpointTimeout)
	}

	return base, func() {}
}

// commitDetachedCheckpoint persists the checkpoint in a short transaction. Only
// this transaction is retried on a transient serialization failure (SQLSTATE
// 40001); the external apply already happened and is not repeated here.
func (d *Daemon) commitDetachedCheckpoint(
	ctx context.Context,
	entry registration,
	probe *batchPlan,
) (processedBatch, error) {
	var lastErr error
	for attempt := 0; attempt < detachedCheckpointRetryLimit; attempt++ {
		result, err := d.commitDetachedCheckpointAttempt(ctx, entry, probe)
		if err == nil {
			return result, nil
		}

		lastErr = err
		if !isSerializationFailure(err) {
			return processedBatch{}, err
		}
	}

	return processedBatch{}, lastErr
}

func (d *Daemon) commitDetachedCheckpointAttempt(
	ctx context.Context,
	entry registration,
	probe *batchPlan,
) (processedBatch, error) {
	tx, err := d.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return processedBatch{}, fmt.Errorf("begin checkpoint transaction for handler %s: %w", entry.name, err)
	}

	committed := false
	defer func() {
		if committed {
			return
		}

		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			d.logger().Error(ctx, "detached checkpoint rollback failed", "instance_id", d.id, "handler", entry.name, "error", rollbackErr)
		}
	}()

	assigned, err := d.ensureHandlerOwnership(ctx, tx, entry.name)
	if err != nil {
		return processedBatch{}, fmt.Errorf("check ownership for handler %s: %w", entry.name, err)
	}
	if !assigned {
		return processedBatch{}, errOwnershipLost
	}

	currentCheckpoint, err := postgres.GetCheckpointForUpdate(ctx, tx, d.checkpointsTable(), entry.name)
	if err != nil {
		return processedBatch{}, fmt.Errorf("get checkpoint for handler %s: %w", entry.name, err)
	}
	if currentCheckpoint != probe.checkpoint {
		return processedBatch{
			checkpointMoved: true,
			fullWindow:      probe.fullWindow,
			checkpoint:      currentCheckpoint,
		}, nil
	}

	if err := postgres.SaveCheckpoint(ctx, tx, d.checkpointsTable(), entry.name, probe.target); err != nil {
		return processedBatch{}, fmt.Errorf("save checkpoint for handler %s: %w", entry.name, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return processedBatch{}, fmt.Errorf("commit checkpoint transaction for handler %s: %w", entry.name, err)
	}
	committed = true

	return processedBatch{progressed: true}, nil
}

func isSerializationFailure(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "40001" {
		return true
	}

	type sqlStateCarrier interface {
		SQLState() string
	}
	var carrier sqlStateCarrier
	if errors.As(err, &carrier) && carrier.SQLState() == "40001" {
		return true
	}

	return false
}

func (d *Daemon) waitForHandlerDelay(controlCtx, assignmentCtx context.Context, delay time.Duration) (woken, ok bool) {
	return d.waitForDelay(controlCtx, assignmentCtx, delay, true)
}

func (d *Daemon) waitForDelay(controlCtx, assignmentCtx context.Context, delay time.Duration, allowWakeup bool) (woken, ok bool) {
	if delay <= 0 {
		return false, true
	}

	timer := time.NewTimer(delay)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()

	var wakeupCh <-chan struct{}
	if allowWakeup {
		wakeupCh = d.dispatcher.WakeupChan()
	}

	select {
	case <-controlCtx.Done():
		return false, false
	case <-assignmentCtx.Done():
		return false, false
	case <-wakeupCh:
		return true, true
	case <-timer.C:
		return false, true
	}
}

func (d *Daemon) stopAllHandlers() {
	d.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(d.runningHandlers))
	for name, cancel := range d.runningHandlers {
		delete(d.runningHandlers, name)
		delete(d.handlerDone, name)
		d.logger().Debug(context.Background(), "canceling handler", "instance_id", d.id, "handler", name)
		cancels = append(cancels, cancel)
	}
	d.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (d *Daemon) ensureLeaderConn(ctx context.Context) (*pgxpool.Conn, error) {
	d.mu.Lock()
	if d.leaderConn != nil {
		conn := d.leaderConn
		d.mu.Unlock()
		return conn, nil
	}
	d.mu.Unlock()

	conn, err := d.db.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("open leader connection: %w", err)
	}

	d.mu.Lock()
	if d.leaderConn != nil {
		existing := d.leaderConn
		d.mu.Unlock()
		if conn != nil {
			conn.Release()
		}
		return existing, nil
	}

	d.leaderConn = conn
	d.mu.Unlock()
	return conn, nil
}

func (d *Daemon) releaseLeaderConnection(ctx context.Context) error {
	d.mu.Lock()
	conn := d.leaderConn
	wasLeader := d.isLeader
	d.leaderConn = nil
	d.isLeader = false
	d.lastLeaderSuccess = time.Time{}
	d.mu.Unlock()

	switch d.config.LeaderStrategy {
	case LeaderStrategyLease:
		if wasLeader {
			if err := postgres.ReleaseLease(ctx, d.db, d.config.LeaderLeasesTable, d.id); err != nil {
				return fmt.Errorf("release leader lease: %w", err)
			}
			d.logger().Info(ctx, "instance released leadership (lease released)", "instance_id", d.id)
		}
		return nil
	case LeaderStrategyAdvisory:
		if conn == nil {
			return nil
		}
		if !wasLeader {
			conn.Release()
			return nil
		}

		unlocked := false
		defer func() {
			if !unlocked {
				// Close the physical session before returning the wrapper so the pool
				// never hands out a connection that may still hold the advisory lock.
				_ = conn.Conn().Close(context.Background())
			}
			conn.Release()
		}()

		lockKey, err := d.leaderLockKey()
		if err != nil {
			return err
		}

		if err := postgres.ReleaseLeaderLockWithKey(ctx, conn, lockKey); err != nil {
			return err
		}
		unlocked = true

		d.logger().Info(ctx, "instance released leadership", "instance_id", d.id)
		return nil
	default:
		if conn != nil {
			conn.Release()
		}
		return fmt.Errorf("%w: %q", ErrInvalidLeaderStrategy, d.config.LeaderStrategy)
	}
}

func (d *Daemon) dropLeaderConnection(ctx context.Context) {
	d.mu.Lock()
	conn := d.leaderConn
	wasLeader := d.isLeader
	d.leaderConn = nil
	d.isLeader = false
	d.lastLeaderSuccess = time.Time{}
	d.mu.Unlock()

	if wasLeader {
		d.logger().Info(ctx, "instance lost leadership", "instance_id", d.id)
	}

	if conn != nil {
		// Close the physical session before returning the wrapper so the pool
		// never hands out a connection that may still hold the advisory lock.
		_ = conn.Conn().Close(context.Background())
		conn.Release()
	}
}

// IsRunning returns true if the daemon is currently started and running.
func (d *Daemon) IsRunning() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.started
}

// IsLeader returns true if this instance currently holds the leader role.
func (d *Daemon) IsLeader() bool {
	return d.leaderActive()
}

func (d *Daemon) leaderActive() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.isLeader
}

func (d *Daemon) setLeader(isLeader bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.isLeader = isLeader
}

func (d *Daemon) clearLeaderLease() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.isLeader = false
	d.lastLeaderSuccess = time.Time{}
}

func (d *Daemon) shutdownTimeout() time.Duration {
	return d.config.ShutdownTimeout
}

func (d *Daemon) assignmentPollInterval() time.Duration {
	return d.config.RebalanceInterval
}

func (d *Daemon) logger() store.Logger {
	return d.config.Logger
}

func (d *Daemon) handlerNames() []string {
	names := make([]string, 0, len(d.registrations))
	for _, entry := range d.registrations {
		names = append(names, entry.name)
	}

	return names
}

func (d *Daemon) registrationFor(name string) (registration, bool) {
	entry, ok := d.registrationByName[name]
	return entry, ok
}

func (d *Daemon) instancesTable() string {
	return d.config.InstancesTable
}

func (d *Daemon) assignmentsTable() string {
	return d.config.AssignmentsTable
}

func (d *Daemon) checkpointsTable() string {
	return d.config.CheckpointsTable
}

func (d *Daemon) startupInstanceCleanupThreshold() time.Duration {
	return d.config.HeartbeatTimeout * startupCleanupMultiplier
}

func (d *Daemon) finishHandler(name string, done chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if currentDone, ok := d.handlerDone[name]; ok && currentDone == done {
		delete(d.handlerDone, name)
		delete(d.runningHandlers, name)
	}
}

func (d *Daemon) getProcessingCancel() context.CancelFunc {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.processingCancel
}

func applyOptions(opts ...Option) (Config, error) {
	config := DefaultConfig()
	for idx, opt := range opts {
		if opt == nil {
			return Config{}, fmt.Errorf("option at index %d: %w", idx, ErrNilOption)
		}
		opt(&config)
	}

	if config.LeaderLockKey != nil {
		k := *config.LeaderLockKey
		config.LeaderLockKey = &k
	}

	if err := validateConfig(&config); err != nil {
		return Config{}, err
	}

	return config, nil
}

func validateConfig(config *Config) error { //nolint:gocyclo // sequential validation of independent config fields
	if config.BatchSize <= 0 {
		return fmt.Errorf("%w: batch size must be positive (got %d)", ErrInvalidConfig, config.BatchSize)
	}
	if config.PollInterval <= 0 {
		return fmt.Errorf("%w: poll interval must be positive (got %s)", ErrInvalidConfig, config.PollInterval)
	}
	if config.MaxPollInterval < config.PollInterval {
		return fmt.Errorf("%w: max poll interval (%s) must be >= poll interval (%s)",
			ErrInvalidConfig, config.MaxPollInterval, config.PollInterval)
	}
	if config.DispatcherInterval <= 0 {
		return fmt.Errorf("%w: dispatcher interval must be positive (got %s)", ErrInvalidConfig, config.DispatcherInterval)
	}
	if config.HeartbeatInterval <= 0 {
		return fmt.Errorf("%w: heartbeat interval must be positive (got %s)", ErrInvalidConfig, config.HeartbeatInterval)
	}
	if config.HeartbeatTimeout <= 0 {
		return fmt.Errorf("%w: heartbeat timeout must be positive (got %s)", ErrInvalidConfig, config.HeartbeatTimeout)
	}
	if config.HeartbeatTimeout > time.Duration(math.MaxInt64/startupCleanupMultiplier) {
		return fmt.Errorf("%w: heartbeat timeout (%s) overflows startup cleanup threshold", ErrInvalidConfig, config.HeartbeatTimeout)
	}
	if config.HeartbeatInterval >= config.HeartbeatTimeout {
		return fmt.Errorf("%w: heartbeat interval (%s) must be less than heartbeat timeout (%s)",
			ErrInvalidConfig, config.HeartbeatInterval, config.HeartbeatTimeout)
	}
	if config.RebalanceInterval <= 0 {
		return fmt.Errorf("%w: rebalance interval must be positive (got %s)", ErrInvalidConfig, config.RebalanceInterval)
	}
	if config.BatchPause < 0 {
		return fmt.Errorf("%w: batch pause must be non-negative (got %s)", ErrInvalidConfig, config.BatchPause)
	}
	if config.BatchTimeout <= 0 {
		return fmt.Errorf("%w: batch timeout must be positive (got %s)", ErrInvalidConfig, config.BatchTimeout)
	}
	if config.DetachedApplyTimeout <= 0 {
		return fmt.Errorf("%w: detached apply timeout must be positive (got %s)", ErrInvalidConfig, config.DetachedApplyTimeout)
	}
	if config.CheckpointTimeout <= 0 {
		return fmt.Errorf("%w: checkpoint timeout must be positive (got %s)", ErrInvalidConfig, config.CheckpointTimeout)
	}
	if config.ShutdownTimeout <= 0 {
		return fmt.Errorf("%w: shutdown timeout must be positive (got %s)", ErrInvalidConfig, config.ShutdownTimeout)
	}
	if config.MaxConsecutiveFailures <= 0 && !config.maxConsecutiveFailuresSet {
		return fmt.Errorf("%w: max consecutive failures must be positive unless explicitly disabled (got %d)",
			ErrInvalidConfig, config.MaxConsecutiveFailures)
	}
	if config.Logger == nil {
		return fmt.Errorf("%w: logger cannot be nil", ErrInvalidConfig)
	}
	if strings.TrimSpace(config.InstancesTable) == "" {
		return fmt.Errorf("%w: instances table cannot be empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(config.AssignmentsTable) == "" {
		return fmt.Errorf("%w: assignments table cannot be empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(config.CheckpointsTable) == "" {
		return fmt.Errorf("%w: checkpoints table cannot be empty", ErrInvalidConfig)
	}
	if strings.TrimSpace(config.LeaderLeasesTable) == "" {
		return fmt.Errorf("%w: leader leases table cannot be empty", ErrInvalidConfig)
	}

	switch config.LeaderStrategy {
	case LeaderStrategyAdvisory:
	case LeaderStrategyLease:
		if config.RebalanceInterval >= config.HeartbeatTimeout {
			return fmt.Errorf("%w: rebalance=%s heartbeat_timeout=%s",
				ErrInvalidRebalanceInterval, config.RebalanceInterval, config.HeartbeatTimeout)
		}
	default:
		return fmt.Errorf("%w: %q", ErrInvalidLeaderStrategy, config.LeaderStrategy)
	}

	switch config.DispatcherStrategy {
	case DispatcherStrategyPoll:
	case DispatcherStrategyNotify:
		if strings.TrimSpace(config.NotifyConnectionString) == "" {
			return ErrMissingNotifyConnectionString
		}
		if strings.TrimSpace(config.NotifyChannel) == "" {
			return ErrMissingNotifyChannel
		}
	default:
		return fmt.Errorf("%w: %q", ErrInvalidDispatcherStrategy, config.DispatcherStrategy)
	}

	return nil
}

func newDispatcher(db PgxPool, eventStore consumerStore, config *Config) (dispatcher.Dispatcher, error) {
	switch config.DispatcherStrategy {
	case DispatcherStrategyNotify:
		return dispatcher.NewNotifyDispatcher(
			config.NotifyConnectionString,
			config.NotifyChannel,
			db,
			eventStore,
			config.Logger,
		), nil
	case DispatcherStrategyPoll:
		return dispatcher.NewPollDispatcher(db, eventStore, config.DispatcherInterval, config.Logger), nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidDispatcherStrategy, config.DispatcherStrategy)
	}
}

func applyAssignments(ctx context.Context, tx pgx.Tx, assignmentsTable string, assignments map[string]uuid.UUID) error {
	if len(assignments) == 0 {
		//nolint:gosec // G201: table name comes from trusted configuration
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			UPDATE %s
			SET instance_id = NULL, updated_at = NOW()
			WHERE instance_id IS NOT NULL
		`, assignmentsTable)); err != nil {
			return fmt.Errorf("clear existing assignments: %w", err)
		}
		return nil
	}

	if err := postgres.SetAssignments(ctx, tx, assignmentsTable, assignments); err != nil {
		return fmt.Errorf("set assignments: %w", err)
	}

	return nil
}

func (d *Daemon) ensureHandlerOwnership(ctx context.Context, tx pgx.Tx, handlerName string) (bool, error) {
	var instanceID *uuid.UUID
	//nolint:gosec // G201: table name comes from trusted configuration
	query := fmt.Sprintf(`
		SELECT instance_id
		FROM %s
		WHERE handler_name = $1
		FOR UPDATE
	`, d.assignmentsTable())
	if err := tx.QueryRow(ctx, query, handlerName).Scan(&instanceID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return false, err
	}

	return instanceID != nil && *instanceID == d.id, nil
}

func nextPollInterval(current, maxInterval, base time.Duration) time.Duration {
	if current <= 0 {
		return base
	}
	if maxInterval <= 0 {
		maxInterval = current
	}
	if current > maxInterval/2 {
		return maxInterval
	}

	return current * 2
}

func (d *Daemon) leaderLockKey() (int64, error) {
	if d.config.LeaderLockKey != nil {
		return *d.config.LeaderLockKey, nil
	}

	return postgres.DeriveLeaderLockKey(d.instancesTable(), d.assignmentsTable(), d.checkpointsTable())
}
