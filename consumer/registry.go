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
	// implement any of the four consumer handler interfaces.
	ErrUnknownHandlerShape = errors.New("value does not implement a known handler shape")

	// ErrEmptyHandlerName indicates that a handler has an empty name.
	ErrEmptyHandlerName = errors.New("handler name is empty")

	// ErrDuplicateHandlerName indicates that a handler name was registered twice.
	ErrDuplicateHandlerName = errors.New("duplicate handler name")
)

// registration is a consumer handler bound to the applier that normalizes its shape.
type registration struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	name    string
	applier applier
	policy  FailurePolicy
	poison  PoisonHandler
}

// Registry collects the consumer handlers for a Daemon and selects the right
// processing path for each handler shape. Build one with NewRegistry, register
// handlers with Add or one of the typed Add* methods, then pass it to New.
//
// A concrete type can implement only one shape, because Go does not allow two
// methods with the same name on a type. Registration therefore never has to
// choose between shapes.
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
// one's handler shape the same way Add does, so any of the four consumer
// handler shapes can be passed.
//
// The parameter is variadic any, so a typed handler slice cannot be spread into
// it. Callers that hold such a slice convert it to []any first.
//
// It is a convenience for registering handlers that need no filter, failure
// policy, or poison handler. Handlers that need any of those are registered
// with NewRegistry and the typed Add* methods.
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

// Add registers a handler and infers its shape. It returns an error
// for nil values, empty or duplicate names, and values that implement none of
// the four consumer handler interfaces.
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
	default:
		return r.record(fmt.Errorf("%w: %T", ErrUnknownHandlerShape, handler))
	}
}

// AddTxProjection registers a transactional per-event projection.
func (r *Registry) AddTxProjection(p TxProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newTxEventApplier(p), opts...)
}

// AddDetachedProjection registers a projection or handler whose destination is
// outside the daemon's PostgreSQL transaction. The daemon applies it with no
// transaction held.
func (r *Registry) AddDetachedProjection(p DetachedProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newDetachedEventApplier(p), opts...)
}

// AddTxBatchProjection registers a transactional projection that applies a whole batch in one call.
func (r *Registry) AddTxBatchProjection(p TxBatchProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newTxBatchApplier(p), opts...)
}

// AddDetachedBatchProjection registers a batch handler whose destination is
// outside the daemon's PostgreSQL transaction.
func (r *Registry) AddDetachedBatchProjection(p DetachedBatchProjection, opts ...RegistrationOption) error {
	if isNilValue(p) {
		return r.record(ErrNilHandler)
	}

	return r.add(p.Name(), newDetachedBatchApplier(p), opts...)
}

func (r *Registry) add(name string, a applier, opts ...RegistrationOption) error {
	if strings.TrimSpace(name) == "" {
		return r.record(ErrEmptyHandlerName)
	}

	if _, exists := r.names[name]; exists {
		return r.record(fmt.Errorf("%w: %q", ErrDuplicateHandlerName, name))
	}

	var cfg registrationConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	r.names[name] = struct{}{}
	r.registrations = append(r.registrations, registration{
		name:    name,
		applier: wrapFilters(a, cfg.filterSpec),
		policy:  resolveFailurePolicy(cfg, a),
		poison:  cfg.poison,
	})

	return nil
}

// resolveFailurePolicy applies the shape-derived default when the caller did not
// pick a policy: transactional projections fail fast, detached ones retry.
func resolveFailurePolicy(cfg registrationConfig, a applier) FailurePolicy {
	if cfg.policySet {
		return cfg.policy
	}

	if a.transactional() {
		return FailurePolicyFailFast
	}

	return FailurePolicyRetry
}

func (r *Registry) record(err error) error {
	if r.err == nil {
		r.err = err
	}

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
	policy    FailurePolicy
	policySet bool
	poison    PoisonHandler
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
	// transactional handlers, where repeated failures usually indicate a bug.
	FailurePolicyFailFast FailurePolicy = iota

	// FailurePolicyRetry backs off and retries the batch without ever treating the
	// failure as fatal, reporting degradation through the observer. This is the
	// default for detached handlers, whose failures are usually transient
	// failures of a remote destination.
	FailurePolicyRetry
)

// PoisonHandler is called when a handler returns an error classified as
// Permanent and a poison handler is registered for it.
//
// It receives the whole failing batch, so a batch that contains one bad event
// sends every event in that batch to the handler. Returning nil tells the daemon
// the batch has been recorded and may be skipped: the checkpoint advances past
// the batch and the handler continues. Returning an error stops the
// handler.
//
// See the package documentation for the durability and idempotency caveats.
type PoisonHandler func(ctx context.Context, handlerName string, events []store.PersistedEvent, cause error) error

// WithFailurePolicy overrides the failure policy for a handler. The default is
// FailurePolicyFailFast for transactional handlers and FailurePolicyRetry for
// detached handlers.
func WithFailurePolicy(policy FailurePolicy) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.policy = policy
		cfg.policySet = true
	}
}

// WithPoisonHandler registers a dead-letter callback invoked when the handler
// returns a Permanent error. See PoisonHandler for the contract.
func WithPoisonHandler(handler PoisonHandler) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.poison = handler
	}
}

// OnStreamTypes limits a handler to the given stream types. Events from other
// stream types are skipped while checkpoints still advance across the read window.
func OnStreamTypes(streamTypes ...string) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.streamTypes = stringSet(streamTypes)
	}
}

// OnEventTypes limits a handler to the given event types. Events with other
// event types are skipped while checkpoints still advance across the read window.
func OnEventTypes(eventTypes ...string) RegistrationOption {
	return func(cfg *registrationConfig) {
		cfg.eventTypes = stringSet(eventTypes)
	}
}

func stringSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}

	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}

	return set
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
