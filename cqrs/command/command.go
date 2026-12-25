package command

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/internal/cqrsutil"
)

// Handler executes a strongly typed command C within a service boundary.
// Handlers return error so middlewares (transactions, retries, observability) can react reliably.
type Handler[C any] interface {
	Handle(ctx context.Context, cmd C) error
}

// Func adapts an ordinary function into a Handler[C].
type Func[C any] func(ctx context.Context, cmd C) error

// Handle invokes f(ctx, cmd).
func (f Func[C]) Handle(ctx context.Context, cmd C) error {
	return f(ctx, cmd)
}

// UntypedFunc executes a type-erased command payload inside middleware chains.
type UntypedFunc func(ctx context.Context, cmd any) error

// Middleware wraps command execution with cross-cutting concerns.
type Middleware func(next UntypedFunc) UntypedFunc

// Chain composes middlewares in outermost-first execution order, returning
// cqrs.ErrNilMiddleware if any entry is nil.
func Chain(mws ...Middleware) (Middleware, error) {
	return cqrsutil.Chain(cqrs.ErrNilMiddleware, mws...)
}

type wrappedHandler[C any] interface {
	unwrap() Func[C]
}

type decoratedHandler[C any] struct {
	inner Func[C]
}

func (d decoratedHandler[C]) Handle(ctx context.Context, cmd C) error {
	return d.inner(cqrsutil.EnterCommandScope(ctx), cmd)
}

func (d decoratedHandler[C]) unwrap() Func[C] {
	return d.inner
}

func unwrapHandler[C any](h Handler[C]) Func[C] {
	if wh, ok := any(h).(wrappedHandler[C]); ok {
		return wh.unwrap()
	}
	return h.Handle
}

// Wrap decorates typed handler h with non-generic middlewares while preserving its
// strongly typed Handler[C] interface.
func Wrap[C any](h Handler[C], mws ...Middleware) (Handler[C], error) {
	if cqrsutil.IsNilValue(h) {
		return nil, cqrs.ErrNilHandler
	}
	inner := unwrapHandler(h)
	chain, err := Chain(mws...)
	if err != nil {
		return nil, err
	}
	wrapped := chain(func(ctx context.Context, raw any) error {
		cmd, ok := raw.(C)
		if !ok {
			return fmt.Errorf("command: unexpected type %T", raw)
		}
		return inner(ctx, cmd)
	})
	return decoratedHandler[C]{
		inner: func(ctx context.Context, cmd C) error {
			return wrapped(ctx, cmd)
		},
	}, nil
}

type busConfig struct {
	classifier   func(error) error
	onRejected   func(ctx context.Context, cmd any, err error)
	onError      func(ctx context.Context, cmd any, err error)
	middlewares  []Middleware
	strictOpaque bool
}

// BusOption configures a Bus.
type BusOption func(*busConfig) error

// WithMiddleware attaches middlewares applied to every command dispatched through the bus,
// executing outermost-first around per-command middlewares. Any nil entry returns
// cqrs.ErrNilMiddleware.
func WithMiddleware(mws ...Middleware) BusOption {
	return func(c *busConfig) error {
		for i, mw := range mws {
			if mw == nil {
				return fmt.Errorf("%w: index %d", cqrs.ErrNilMiddleware, i)
			}
		}
		c.middlewares = append(c.middlewares, mws...)
		return nil
	}
}

// WithErrorClassifier maps non-nil errors returned by handlers and middlewares across all
// dispatch policies (for example wrapping domain sentinels with Reject so IsRejected and
// WithOnRejected recognize them consistently). Returning nil preserves the original error.
// A nil callback returns ErrNilErrorClassifier.
func WithErrorClassifier(fn func(error) error) BusOption {
	return func(c *busConfig) error {
		if fn == nil {
			return ErrNilErrorClassifier
		}
		c.classifier = fn
		return nil
	}
}

// WithOnRejected registers an observer invoked whenever a command fails with a rejected
// error (IsRejected returns true after optional WithErrorClassifier mapping) under the
// default passthrough dispatch policy. A nil callback returns ErrNilOnRejected.
func WithOnRejected(fn func(ctx context.Context, cmd any, err error)) BusOption {
	return func(c *busConfig) error {
		if fn == nil {
			return ErrNilOnRejected
		}
		c.onRejected = fn
		return nil
	}
}

// WithStrictOpaqueDispatch masks all post-lookup handler and middleware errors cleanly,
// forwarding non-nil failures (after optional WithErrorClassifier mapping) to onError and
// returning nil to Dispatch callers. A nil onError callback returns ErrNilErrorSink.
func WithStrictOpaqueDispatch(onError func(ctx context.Context, cmd any, err error)) BusOption {
	return func(c *busConfig) error {
		if onError == nil {
			return ErrNilErrorSink
		}
		c.strictOpaque = true
		c.onError = onError
		return nil
	}
}

// Bus dispatches concrete commands to typed handlers wrapped in shared middlewares
// with deterministic boundary error semantics.
type Bus struct {
	handlers     map[reflect.Type]UntypedFunc
	chain        Middleware
	classifier   func(error) error
	onRejected   func(ctx context.Context, cmd any, err error)
	onError      func(ctx context.Context, cmd any, err error)
	mu           sync.RWMutex
	strictOpaque bool
}

// NewBus constructs a Bus configured with opts.
//
// By default, Dispatch uses passthrough error semantics: post-lookup handler and middleware
// errors run through any WithErrorClassifier, rejected errors notify any WithOnRejected
// observer, and the resulting error is returned to the caller. Use WithStrictOpaqueDispatch
// to mask all post-lookup errors at the bus boundary.
func NewBus(opts ...BusOption) (*Bus, error) {
	var cfg busConfig
	for i, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("%w: index %d", cqrs.ErrNilOption, i)
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}
	chain, err := Chain(cfg.middlewares...)
	if err != nil {
		return nil, err
	}

	return &Bus{
		handlers:     make(map[reflect.Type]UntypedFunc),
		chain:        chain,
		classifier:   cfg.classifier,
		onRejected:   cfg.onRejected,
		onError:      cfg.onError,
		strictOpaque: cfg.strictOpaque,
	}, nil
}

type classifyStateKey struct{}

type classifyState struct {
	classified error
}

// sameError reports whether a and b represent the same error value without
// panicking on uncomparable dynamic types (including structs whose interface
// fields hold uncomparable values).
func sameError(a, b error) bool {
	if a == nil || b == nil {
		return a == b
	}
	ta := reflect.TypeOf(a)
	if ta != reflect.TypeOf(b) {
		return false
	}
	if ta.Comparable() {
		var same, panicked bool
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			same = a == b
		}()
		if !panicked {
			return same
		}
	}
	//nolint:govet // deepequalerrors: checking exact value equality, not errors.Is chain membership
	return reflect.DeepEqual(a, b)
}

func classifyStateFromContext(ctx context.Context) (*classifyState, bool) {
	if ctx == nil {
		return nil, false
	}
	st, ok := ctx.Value(classifyStateKey{}).(*classifyState)
	return st, ok && st != nil
}

// Register binds a handler for concrete command type C onto bus with optional
// command-specific middlewares. Returns cqrs.ErrInvalidMessageType if C is an interface
// type and cqrs.ErrDuplicateHandler if C is already registered.
func Register[C any](bus *Bus, h Handler[C], mws ...Middleware) error {
	if bus == nil {
		return cqrs.ErrNilBus
	}
	if cqrsutil.IsNilValue(h) {
		return cqrs.ErrNilHandler
	}
	cmdType, err := cqrsutil.ConcreteMessageType[C](cqrs.ErrInvalidMessageType)
	if err != nil {
		return err
	}

	inner := unwrapHandler(h)
	routeChain, err := Chain(mws...)
	if err != nil {
		return err
	}
	entry := bus.chain(routeChain(func(ctx context.Context, raw any) error {
		cmd, ok := raw.(C)
		if !ok {
			return fmt.Errorf("command: unexpected type %T", raw)
		}
		st, hasState := classifyStateFromContext(ctx)
		if hasState {
			st.classified = nil
		}
		handleErr := inner(ctx, cmd)
		if handleErr == nil {
			return nil
		}
		classified := bus.classifyError(handleErr)
		if hasState {
			st.classified = classified
		}
		return classified
	}))

	bus.mu.Lock()
	defer bus.mu.Unlock()

	if _, exists := bus.handlers[cmdType]; exists {
		return fmt.Errorf("%w: %s", cqrs.ErrDuplicateHandler, cmdType)
	}
	bus.handlers[cmdType] = entry
	return nil
}

// MustRegister behaves like Register and panics on invalid registration.
func MustRegister[C any](bus *Bus, h Handler[C], mws ...Middleware) {
	if err := Register(bus, h, mws...); err != nil {
		panic(err)
	}
}

// Dispatch invokes the registered handler for cmd's exact dynamic type and applies the
// configured boundary error policy (passthrough by default, or masking via
// WithStrictOpaqueDispatch). Callers must pass a non-nil ctx.
func (b *Bus) Dispatch(ctx context.Context, cmd any) error {
	if b == nil {
		return cqrs.ErrNilBus
	}
	if cqrsutil.IsNilMessage(cmd) {
		return ErrNilCommand
	}

	cmdType := reflect.TypeOf(cmd)
	b.mu.RLock()
	handler, ok := b.handlers[cmdType]
	b.mu.RUnlock()
	if !ok {
		return fmt.Errorf("%w: %s", cqrs.ErrNoHandler, cmdType)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	var st classifyState
	dispatchCtx := context.WithValue(cqrsutil.EnterCommandScope(ctx), classifyStateKey{}, &st)

	err := handler(dispatchCtx, cmd)
	if err == nil {
		return nil
	}

	classified := err
	if !sameError(err, st.classified) {
		classified = b.classifyError(err)
	}
	if b.strictOpaque {
		if b.onError != nil {
			b.onError(ctx, cmd, classified)
		}
		return nil
	}
	b.notifyRejected(ctx, cmd, classified)
	return classified
}

func (b *Bus) classifyError(err error) error {
	if err == nil {
		return nil
	}
	if b.classifier != nil {
		if mapped := b.classifier(err); mapped != nil {
			return mapped
		}
	}
	return err
}

func (b *Bus) notifyRejected(ctx context.Context, cmd any, err error) {
	if !IsRejected(err) {
		return
	}
	if b.onRejected != nil {
		b.onRejected(ctx, cmd, err)
	}
}
