package consumer

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"eventsalsa.dev/store"
)

var (
	// ErrNilRegistry indicates that a daemon was created without a handler registry.
	ErrNilRegistry = errors.New("daemon requires a handler registry")

	// ErrNilHandler indicates that a nil handler was registered.
	ErrNilHandler = errors.New("handler is nil")

	// ErrUnknownHandlerShape indicates that a registered value does not
	// implement any of the consumer handler interfaces.
	ErrUnknownHandlerShape = errors.New("value does not implement a known handler shape")

	// ErrEmptyHandlerName indicates that a handler has an empty name.
	ErrEmptyHandlerName = errors.New("handler name is empty")

	// ErrDuplicateHandlerName indicates that a handler name was registered twice.
	ErrDuplicateHandlerName = errors.New("duplicate handler name")

	// ErrConflictingFailurePolicy indicates that WithMaxRetries was combined with
	// an explicit FailurePolicyFailFast policy.
	ErrConflictingFailurePolicy = errors.New("max retries cannot be combined with FailurePolicyFailFast")

	// ErrInvalidMaxRetries indicates that a negative retry limit was configured.
	ErrInvalidMaxRetries = errors.New("max retries must not be negative")

	// ErrUnsupportedPartialCommit indicates that WithPartialBatchCommit was
	// passed for a handler shape that does not process events individually outside
	// a daemon transaction.
	ErrUnsupportedPartialCommit = errors.New("partial batch commit is only supported for per-event detached handlers")

	// ErrInvalidStartCursor indicates that WithStartFromCursor was given an
	// invalid starting cursor (zero TransactionID or negative GlobalPosition).
	ErrInvalidStartCursor = errors.New("start cursor requires a positive transaction ID and non-negative global position")

	// ErrConflictingStartPosition indicates that distinct start-position options
	// were combined on the same handler registration.
	ErrConflictingStartPosition = errors.New("conflicting start position options")

	// ErrInvalidFailurePolicy indicates an unknown FailurePolicy value.
	ErrInvalidFailurePolicy = errors.New("invalid failure policy")

	// ErrInvalidFilter indicates an empty, blank, or duplicate registration filter option.
	ErrInvalidFilter = errors.New("invalid registration filter")
)

type startPosition uint8

const (
	startFromBeginning startPosition = iota
	startFromHead
	startFromCursor
)

// registration is a consumer handler bound to the applier that normalizes its shape.
// Fields are ordered pointer-first and scalar-packed so total size stays under
// gocritic's hugeParam limit (72 bytes) with zero GC alignment padding.
type registration struct {
	applier       applier
	poison        PoisonHandler
	startCursor   *store.Cursor
	name          string
	policy        FailurePolicy
	maxRetries    int
	partialCommit bool
	isReactor     bool
	startPosition startPosition
}

// Registry collects the consumer handlers for a Daemon and selects the right
// processing path for each handler shape. Build one with NewRegistry, register
// handlers with Add or one of the typed Add* methods, then pass it to New.
//
// A concrete type can implement only one projection or reactor shape cleanly.
type Registry struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	registrations []registration
	names         map[string]struct{}
	err           error
}

// NewRegistry returns an empty handler registry.
func NewRegistry() *Registry {
	return &Registry{names: make(map[string]struct{})}
}

// FromHandlers builds a registry from the given handlers, inferring each
// one's handler shape the same way Add does, so any of the consumer handler
// shapes can be passed.
//
// Projection shapes default to starting from cursor (0, 0)
// (WithStartFromBeginning), whereas Reactors and TxReactors default to starting
// from the event store's settled head (WithStartFromHead) when no checkpoint row
// exists yet. If a Reactor or TxReactor needs historical replay (or must catch
// events written before new worker pods finish WaitReady during a rolling
// rollout), register it with NewRegistry and AddReactor/AddTxReactor(...,
// WithStartFromBeginning()) or WithStartFromCursor(...).
//
// The parameter is variadic any, so a typed handler slice cannot be spread into
// it. Callers that hold such a slice convert it to []any first.
//
// It is a convenience for registering handlers that need no filter, start
// position override, failure policy, or poison handler. Handlers that need any
// of those are registered with NewRegistry and Add or the typed Add* methods.
//
// Registration errors are recorded and surfaced by Daemon.Start.
func FromHandlers(handlers ...any) *Registry {
	registry := NewRegistry()
	for _, handler := range handlers {
		//nolint:errcheck // registration errors are recorded on the registry and surfaced by Daemon.Start
		_ = registry.Add(handler)
	}

	return registry
}

// Add registers a handler and infers its shape. Projections default to starting
// from cursor (0, 0) (WithStartFromBeginning), whereas Reactors and TxReactors
// default to starting from the event store's settled head (WithStartFromHead).
// It returns an error for nil values, empty or duplicate names, conflicting
// options, and values that implement none of the consumer handler interfaces.
func (r *Registry) Add(handler any, opts ...RegistrationOption) error {
	if isNilValue(handler) {
		return r.record(ErrNilHandler)
	}

	switch typed := handler.(type) {
	case TxProjection:
		return r.AddTxProjection(typed, opts...)
	case DetachedProjection:
		return r.AddDetachedProjection(typed, opts...)
	case TxBatchProjection:
		return r.AddTxBatchProjection(typed, opts...)
	case DetachedBatchProjection:
		return r.AddDetachedBatchProjection(typed, opts...)
	case Reactor:
		return r.AddReactor(typed, opts...)
	case TxReactor:
		return r.AddTxReactor(typed, opts...)
	default:
		return r.record(fmt.Errorf("%w: %T", ErrUnknownHandlerShape, handler))
	}
}

// AddTxProjection registers a transactional per-event projection.
func (r *Registry) AddTxProjection(p TxProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newTxEventApplier(p), false, opts...)
}

// AddDetachedProjection registers a projection or handler whose destination is
// outside the daemon's PostgreSQL transaction. The daemon applies it with no
// transaction held.
func (r *Registry) AddDetachedProjection(p DetachedProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newDetachedEventApplier(p), false, opts...)
}

// AddTxBatchProjection registers a transactional projection that applies a whole batch in one call.
func (r *Registry) AddTxBatchProjection(p TxBatchProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newTxBatchApplier(p), false, opts...)
}

// AddDetachedBatchProjection registers a batch handler whose destination is
// outside the daemon's PostgreSQL transaction.
func (r *Registry) AddDetachedBatchProjection(p DetachedBatchProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newDetachedBatchApplier(p), false, opts...)
}

// AddReactor registers a transaction-free reactive handler. Reactors default to
// WithStartFromHead, FailurePolicyRetry, and partial-batch checkpointing so
// deploying a new Reactor onto an existing database skips settled history and
// succeeded prefix events never replay when a later event in the batch fails.
//
// WARNING: When historical replay is intentionally desired (such as idempotent
// workflow catch-up or rolling deployments where producers may emit events
// before worker pods complete WaitReady), pass WithStartFromBeginning or
// WithStartFromCursor explicitly. Empty stores still seed (0, 0), and tests or
// greenfield startups should wait on Daemon.WaitReady before emitting live
// events.
func (r *Registry) AddReactor(reactor Reactor, opts ...RegistrationOption) error {
	if isNilValue(reactor) {
		return r.record(ErrNilHandler)
	}

	return r.add(reactor.Name(), newReactorApplier(reactor), true, opts...)
}

// AddTxReactor registers a transactional reactive handler that executes inside
// the daemon's checkpoint transaction. Like Reactor, TxReactor defaults to
// WithStartFromHead; unlike Reactor, it rolls back the entire batch on error
// (partial-batch commit is disabled) and defaults to FailurePolicyFailFast
// unless WithFailurePolicy or WithMaxRetries(n) is supplied.
func (r *Registry) AddTxReactor(reactor TxReactor, opts ...RegistrationOption) error {
	if isNilValue(reactor) {
		return r.record(ErrNilHandler)
	}

	return r.add(reactor.Name(), newTxReactorApplier(reactor), true, opts...)
}

func (r *Registry) add(name string, a applier, isReactor bool, opts ...RegistrationOption) error {
	if strings.TrimSpace(name) == "" {
		return r.record(ErrEmptyHandlerName)
	}

	if _, exists := r.names[name]; exists {
		return r.record(fmt.Errorf("%w: %q", ErrDuplicateHandlerName, name))
	}

	var cfg registrationConfig
	for idx, opt := range opts {
		if opt == nil {
			return r.record(fmt.Errorf("option at index %d: %w", idx, ErrNilOption))
		}
		opt(&cfg)
	}

	if err := validateRegistrationConfig(&cfg, a); err != nil {
		return r.record(err)
	}

	partialCommit := (isReactor && a.supportsPartialCommit()) ||
		(cfg.partialCommitSet && cfg.partialCommit) ||
		(cfg.maxRetries > 0 && a.supportsPartialCommit())

	startPos := resolveStartPosition(&cfg, isReactor)

	var startCursorPtr *store.Cursor
	if startPos == startFromCursor {
		cur := cfg.startCursor
		startCursorPtr = &cur
	}

	r.names[name] = struct{}{}
	r.registrations = append(r.registrations, registration{
		name:          name,
		applier:       wrapFilters(a, cfg.filterSpec),
		policy:        resolveFailurePolicy(&cfg, a),
		maxRetries:    cfg.maxRetries,
		partialCommit: partialCommit,
		isReactor:     isReactor,
		poison:        cfg.poison,
		startPosition: startPos,
		startCursor:   startCursorPtr,
	})

	return nil
}

func validateRegistrationConfig(cfg *registrationConfig, a applier) error {
	if cfg.err != nil {
		return cfg.err
	}
	if cfg.maxRetriesSet && cfg.maxRetries < 0 {
		return ErrInvalidMaxRetries
	}
	if cfg.maxRetries > 0 && cfg.policySet && cfg.policy == FailurePolicyFailFast {
		return ErrConflictingFailurePolicy
	}
	if cfg.partialCommitSet && cfg.partialCommit && !a.supportsPartialCommit() {
		return ErrUnsupportedPartialCommit
	}
	if cfg.startConflict {
		return ErrConflictingStartPosition
	}
	if cfg.invalidStartCursor {
		return ErrInvalidStartCursor
	}

	return nil
}

// resolveFailurePolicy applies the default failure policy when the caller did
// not set one: bounded handlers and detached handlers retry; transactional
// handlers without WithMaxRetries fail fast.
func resolveFailurePolicy(cfg *registrationConfig, a applier) FailurePolicy {
	if cfg.policySet {
		return cfg.policy
	}

	if cfg.maxRetries > 0 || !a.transactional() {
		return FailurePolicyRetry
	}

	return FailurePolicyFailFast
}

// resolveStartPosition applies the default initial start position when the
// caller did not pass WithStartFrom*: projections start at (0, 0) so read
// models build deterministically from history, whereas reactors start at the
// settled head so new side-effecting handlers do not replay historical events.
func resolveStartPosition(cfg *registrationConfig, isReactor bool) startPosition {
	if cfg.startPositionSet {
		return cfg.startPosition
	}
	if isReactor {
		return startFromHead
	}
	return startFromBeginning
}

func (r *Registry) record(err error) error {
	if err == nil {
		return nil
	}
	r.err = errors.Join(r.err, err)

	return err
}

func (r *Registry) validate() error {
	if r == nil {
		return ErrNilRegistry
	}

	return r.err
}

// registrationConfig is the mutable state the registration options act on.
type registrationConfig struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	filterSpec
	err                error
	policy             FailurePolicy
	policySet          bool
	streamTypesSet     bool
	eventTypesSet      bool
	maxRetries         int
	maxRetriesSet      bool
	partialCommit      bool
	partialCommitSet   bool
	poison             PoisonHandler
	startPosition      startPosition
	startCursor        store.Cursor
	startPositionSet   bool
	startConflict      bool
	invalidStartCursor bool
}

func (c *registrationConfig) recordErr(err error) {
	if err == nil {
		return
	}
	c.err = errors.Join(c.err, err)
}

func (c *registrationConfig) setStartPosition(pos startPosition, cursor store.Cursor) {
	if pos == startFromCursor && (cursor.TransactionID == 0 || cursor.GlobalPosition < 0) {
		c.invalidStartCursor = true
	}
	if c.startPositionSet && (c.startPosition != pos || (pos == startFromCursor && c.startCursor != cursor)) {
		c.startConflict = true
		return
	}
	c.startPosition = pos
	c.startCursor = cursor
	c.startPositionSet = true
}

// RegistrationOption configures how a consumer handler is registered.
type RegistrationOption func(*registrationConfig)

// FailurePolicy decides what the daemon does with an unclassified batch failure.
// Errors classified through the failure package always take precedence over the
// policy.
type FailurePolicy int

const (
	// FailurePolicyFailFast stops the daemon with ErrConsecutiveFailures after
	// MaxConsecutiveFailures unclassified failures. This is the default for
	// transactional handlers without WithMaxRetries, where repeated failures
	// usually indicate a bug.
	FailurePolicyFailFast FailurePolicy = iota

	// FailurePolicyRetry backs off and retries the batch without ever treating the
	// failure as fatal, reporting degradation through the observer. This is the
	// default for detached handlers and reactors, whose failures are usually
	// transient failures of a remote destination or downstream command handler.
	FailurePolicyRetry
)

// PoisonHandler is called when a handler returns a Permanent error or exhausts
// WithMaxRetries and a poison handler is registered for it.
//
// For whole-batch handlers (including TxReactor) it receives the whole failing
// batch; for handlers with partial-batch commit enabled (including detached
// Reactors), it receives only the isolated single failing event so succeeded
// prefix events do not replay and trailing events resume cleanly. Returning nil
// tells the daemon the record succeeded and the checkpoint may advance;
// returning an error stops the handler.
//
// See the package documentation for the durability and idempotency caveats.
type PoisonHandler func(ctx context.Context, handlerName string, events []store.PersistedEvent, cause error) error

// WithFailurePolicy overrides the failure policy for a handler. The default is
// FailurePolicyFailFast for transactional handlers without WithMaxRetries and
// FailurePolicyRetry for detached handlers and reactors.
func WithFailurePolicy(policy FailurePolicy) RegistrationOption {
	return func(cfg *registrationConfig) {
		switch policy {
		case FailurePolicyFailFast, FailurePolicyRetry:
			cfg.policy = policy
			cfg.policySet = true
		default:
			cfg.recordErr(fmt.Errorf("%w: %d", ErrInvalidFailurePolicy, policy))
		}
	}
}

// WithMaxRetries bounds consecutive retryable or unclassified retry failures on
// a single failing event or batch before escalating. After the initial attempt
// and n retries fail consecutively (1 + n failed attempts), the daemon invokes
// PoisonHandler if registered and advances the checkpoint, or stops only the
// failing handler otherwise. Zero (the default) retries indefinitely.
//
// WithMaxRetries(n) with n > 0 cannot be combined with FailurePolicyFailFast,
// and defaults unspecified FailurePolicy to FailurePolicyRetry. On per-event
// detached handlers it also enables partial-batch checkpointing automatically.
func WithMaxRetries(n int) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.maxRetries = n
		cfg.maxRetriesSet = true
	}
}

// WithPartialBatchCommit enables prefix checkpointing and single-event failure
// isolation for per-event detached handlers (such as DetachedProjection).
// Detached Reactors have this behavior enabled by default; transactional
// handlers (including TxReactor) do not support partial-batch commit.
func WithPartialBatchCommit() RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.partialCommit = true
		cfg.partialCommitSet = true
	}
}

// WithPoisonHandler registers a dead-letter callback invoked when the handler
// returns a Permanent error or exhausts WithMaxRetries. See PoisonHandler for
// the contract.
func WithPoisonHandler(handler PoisonHandler) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.poison = handler
	}
}

// OnStreamTypes limits a handler to the given stream types. Events from other
// stream types are skipped while checkpoints still advance across the read window.
// Passing zero arguments, blank/whitespace values, or calling OnStreamTypes more
// than once on the same registration returns ErrInvalidFilter.
func OnStreamTypes(streamTypes ...string) RegistrationOption {
	return func(cfg *registrationConfig) {
		if cfg.streamTypesSet {
			cfg.recordErr(fmt.Errorf("%w: OnStreamTypes specified more than once", ErrInvalidFilter))
			return
		}
		set, err := parseFilterValues("OnStreamTypes", streamTypes)
		if err != nil {
			cfg.recordErr(err)
			return
		}
		cfg.streamTypes = set
		cfg.streamTypesSet = true
	}
}

// OnEventTypes limits a handler to the given event types. Events with other
// event types are skipped while checkpoints still advance across the read window.
// Passing zero arguments, blank/whitespace values, or calling OnEventTypes more
// than once on the same registration returns ErrInvalidFilter.
func OnEventTypes(eventTypes ...string) RegistrationOption {
	return func(cfg *registrationConfig) {
		if cfg.eventTypesSet {
			cfg.recordErr(fmt.Errorf("%w: OnEventTypes specified more than once", ErrInvalidFilter))
			return
		}
		set, err := parseFilterValues("OnEventTypes", eventTypes)
		if err != nil {
			cfg.recordErr(err)
			return
		}
		cfg.eventTypes = set
		cfg.eventTypesSet = true
	}
}

// WithStartFromBeginning explicitly configures a handler to initialize its
// checkpoint at the zero cursor (0, 0) when no checkpoint row exists yet,
// consuming the full event log from the start. This is the default for all
// projection shapes (TxProjection, DetachedProjection, TxBatchProjection, and
// DetachedBatchProjection), whereas Reactors and TxReactors default to
// WithStartFromHead. Pass this option to a Reactor or TxReactor when historical
// replay from position 0 is intentionally desired. Once a checkpoint row exists,
// subsequent restarts always resume from that saved checkpoint.
func WithStartFromBeginning() RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.setStartPosition(startFromBeginning, store.Cursor{})
	}
}

// WithStartFromHead configures a handler to initialize its checkpoint at the
// event store's settled head behind PostgreSQL's MVCC visibility horizon
// (HeadQuerier.GetHead) at daemon startup when no checkpoint row exists yet.
// This is the default for Reactors and TxReactors.
//
// Prior settled events are skipped, while in-flight transactions committed
// concurrently behind or after the snapshot are still delivered. Once a
// checkpoint row exists, restarts and rebalances resume from it rather than
// jumping to head. If the store has no settled events yet, the checkpoint is
// initialized at (0, 0). Callers starting producers alongside a daemon should
// wait on Daemon.WaitReady before emitting live events so the initial head
// checkpoint is established first.
//
// WARNING: Manually deleting a handler's checkpoint row from consumer_checkpoints
// puts it back in the missing-checkpoint state, so the next startup with
// WithStartFromHead skips forward to the current head instead of rebuilding from 0.
func WithStartFromHead() RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.setStartPosition(startFromHead, store.Cursor{})
	}
}

// WithStartFromCursor configures a handler to initialize its checkpoint at an
// explicit store.Cursor when no checkpoint row exists yet (for example, cutting
// over after an offline historical backfill or pinning a new Reactor to a known
// deploy cursor). Once a checkpoint row exists, subsequent restarts resume from
// that saved checkpoint.
//
// Cursor must have a positive TransactionID and non-negative GlobalPosition;
// use WithStartFromBeginning to start from (0, 0).
func WithStartFromCursor(cursor store.Cursor) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.setStartPosition(startFromCursor, cursor)
	}
}

func parseFilterValues(optionName string, values []string) (map[string]struct{}, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("%w: %s requires at least one value", ErrInvalidFilter, optionName)
	}

	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%w: %s contains an empty value", ErrInvalidFilter, optionName)
		}
		set[value] = struct{}{}
	}

	return set, nil
}

func isNilValue(value any) bool {
	if value == nil {
		return true
	}

	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
