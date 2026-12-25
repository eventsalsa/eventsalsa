package command_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
)

type testCreateCmd struct {
	ID string
}

type testCmdInterface interface {
	isTestCmd()
}

type typedNilHandler struct{}

func (h *typedNilHandler) Handle(_ context.Context, _ testCreateCmd) error {
	return nil
}

func TestWrapAndNilGuards(t *testing.T) {
	t.Parallel()

	if _, err := command.Wrap[testCreateCmd](nil); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("got %v, want ErrNilHandler", err)
	}
	var nilFn command.Func[testCreateCmd]
	if _, err := command.Wrap[testCreateCmd](nilFn); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("got %v, want ErrNilHandler for typed nil func", err)
	}
	var nilStruct *typedNilHandler
	if _, err := command.Wrap[testCreateCmd](nilStruct); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("got %v, want ErrNilHandler for typed nil struct ptr", err)
	}

	var order []string
	mw := func(name string) command.Middleware {
		return func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				order = append(order, name+":before")
				err := next(ctx, cmd)
				order = append(order, name+":after")
				return err
			}
		}
	}

	wrapped, err := command.Wrap(
		command.Func[testCreateCmd](func(_ context.Context, cmd testCreateCmd) error {
			order = append(order, "handler:"+cmd.ID)
			return nil
		}),
		mw("outer"),
		nil,
		mw("inner"),
	)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	if handleErr := wrapped.Handle(context.Background(), testCreateCmd{ID: "c1"}); handleErr != nil {
		t.Fatalf("Handle: %v", handleErr)
	}

	want := []string{"outer:before", "inner:before", "handler:c1", "inner:after", "outer:after"}
	if !slices.Equal(order, want) {
		t.Fatalf("got order %v, want %v", order, want)
	}

	// Middleware altering cmd to an incompatible type fails type assertion cleanly.
	corrupted, err := command.Wrap(
		command.Func[testCreateCmd](func(context.Context, testCreateCmd) error { return nil }),
		func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, _ any) error {
				return next(ctx, "wrong-type")
			}
		},
	)
	if err != nil {
		t.Fatalf("Wrap corrupted: %v", err)
	}
	if handleErr := corrupted.Handle(context.Background(), testCreateCmd{ID: "c1"}); handleErr == nil {
		t.Fatal("expected type mismatch error when middleware replaces command type")
	}
}

func TestBus_RegistrationAndPreDispatchFailures(t *testing.T) {
	t.Parallel()

	var nilBus *command.Bus
	if err := command.Register(nilBus, command.Func[testCreateCmd](func(context.Context, testCreateCmd) error {
		return nil
	})); !errors.Is(err, cqrs.ErrNilBus) {
		t.Fatalf("got %v, want ErrNilBus", err)
	}
	if err := nilBus.Dispatch(context.Background(), testCreateCmd{}); !errors.Is(err, cqrs.ErrNilBus) {
		t.Fatalf("nilBus.Dispatch got %v, want ErrNilBus", err)
	}

	bus, err := command.NewBus(nil)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	if err := command.Register[testCreateCmd](bus, nil); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("got %v, want ErrNilHandler", err)
	}
	if err := command.Register(bus, command.Func[testCmdInterface](func(context.Context, testCmdInterface) error {
		return nil
	})); !errors.Is(err, cqrs.ErrInvalidMessageType) {
		t.Fatalf("interface type registration got %v, want ErrInvalidMessageType", err)
	}

	noop := command.Func[testCreateCmd](func(context.Context, testCreateCmd) error { return nil })
	if err := command.Register(bus, noop); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := command.Register(bus, noop); !errors.Is(err, cqrs.ErrDuplicateHandler) {
		t.Fatalf("duplicate Register got %v, want ErrDuplicateHandler", err)
	}

	// Pre-dispatch checks: nil, typed-nil ptr, value-vs-pointer mismatch, pre-canceled ctx, nil ctx panic
	if err := bus.Dispatch(context.Background(), nil); !errors.Is(err, command.ErrNilCommand) {
		t.Fatalf("nil command got %v, want ErrNilCommand", err)
	}
	var nilPtrCmd *testCreateCmd
	if err := bus.Dispatch(context.Background(), nilPtrCmd); !errors.Is(err, command.ErrNilCommand) {
		t.Fatalf("typed nil pointer got %v, want ErrNilCommand", err)
	}
	if err := bus.Dispatch(context.Background(), &testCreateCmd{ID: "ptr"}); !errors.Is(err, cqrs.ErrNoHandler) {
		t.Fatalf("pointer mismatch got %v, want ErrNoHandler", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := bus.Dispatch(ctx, testCreateCmd{ID: "1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx got %v, want context.Canceled", err)
	}

	t.Run("nil ctx fails loudly instead of defaulting to Background", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Fatal("expected Dispatch(nil, ...) to panic")
			}
		}()
		//nolint:staticcheck // SA1012: verifying strict non-nil context contract
		if dErr := bus.Dispatch(nil, testCreateCmd{ID: "nil-ctx"}); dErr != nil {
			t.Fatalf("expected panic on nil ctx, got err=%v", dErr)
		}
	})
}

func TestBus_MustRegisterPanicsOnInvalid(t *testing.T) {
	t.Parallel()

	bus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[testCreateCmd](func(context.Context, testCreateCmd) error {
		return nil
	}))

	defer func() {
		if recover() == nil {
			t.Fatal("expected MustRegister to panic on duplicate registration")
		}
	}()
	command.MustRegister(bus, command.Func[testCreateCmd](func(context.Context, testCreateCmd) error {
		return nil
	}))
}

func TestBus_ErrorPoliciesAndMiddlewareOrder(t *testing.T) {
	t.Parallel()

	type domainCmd struct{ Fail string }

	errDomain := errors.New("guest not verified")
	errInfra := errors.New("database unreachable")

	t.Run("default passthrough classifies rejections, invokes hook, and returns errors", func(t *testing.T) {
		t.Parallel()

		var rejectedSeen []error
		var mwTrace []string
		bus, err := command.NewBus(
			command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
				return func(ctx context.Context, cmd any) error {
					mwTrace = append(mwTrace, "bus")
					return next(ctx, cmd)
				}
			}),
			command.WithErrorClassifier(func(e error) error {
				if errors.Is(e, errDomain) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		command.MustRegister(bus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
			mwTrace = append(mwTrace, "handler")
			switch c.Fail {
			case "classified":
				return errDomain
			case "marked":
				return command.Reject(errors.New("explicit rejection"))
			case "infra":
				return errInfra
			default:
				return nil
			}
		}), func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				mwTrace = append(mwTrace, "route")
				return next(ctx, cmd)
			}
		})

		dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "classified"})
		if !errors.Is(dErr, errDomain) || !command.IsRejected(dErr) {
			t.Fatalf("classified domain rejection must return classified rejected error, got %v", dErr)
		}
		if !slices.Equal(mwTrace, []string{"bus", "route", "handler"}) {
			t.Fatalf("unexpected middleware execution order: %v", mwTrace)
		}
		markedErr := bus.Dispatch(context.Background(), domainCmd{Fail: "marked"})
		if !command.IsRejected(markedErr) {
			t.Fatalf("explicit Reject error must return rejected error, got %v", markedErr)
		}
		if len(rejectedSeen) != 2 || !errors.Is(rejectedSeen[0], errDomain) || !command.IsRejected(rejectedSeen[0]) || !command.IsRejected(rejectedSeen[1]) {
			t.Fatalf("expected 2 classified rejections in hook, got %v", rejectedSeen)
		}

		infraErr := bus.Dispatch(context.Background(), domainCmd{Fail: "infra"})
		if !errors.Is(infraErr, errInfra) || command.IsRejected(infraErr) {
			t.Fatalf("infra fault must surface unmarked, got %v", infraErr)
		}
		if len(rejectedSeen) != 2 {
			t.Fatalf("infra fault must not invoke onRejected, got %d", len(rejectedSeen))
		}
	})

	t.Run("MaskRejections masks Reject/classified rejections and surfaces infra faults", func(t *testing.T) {
		t.Parallel()

		var rejectedSeen []error
		bus, err := command.NewBus(
			command.WithStrictOpaqueDispatch(nil),
			command.WithMaskRejections(),
			command.WithErrorClassifier(func(e error) error {
				if errors.Is(e, errDomain) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		command.MustRegister(bus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
			switch c.Fail {
			case "classified":
				return errDomain
			case "marked":
				return command.Reject(errors.New("explicit rejection"))
			case "infra":
				return errInfra
			default:
				return nil
			}
		}))

		if dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "classified"}); dErr != nil {
			t.Fatalf("classified domain rejection must return nil, got %v", dErr)
		}
		if dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "marked"}); dErr != nil {
			t.Fatalf("explicit Reject error must return nil, got %v", dErr)
		}
		if len(rejectedSeen) != 2 || !errors.Is(rejectedSeen[0], errDomain) || !command.IsRejected(rejectedSeen[1]) {
			t.Fatalf("expected 2 rejections in hook, got %v", rejectedSeen)
		}

		infraErr := bus.Dispatch(context.Background(), domainCmd{Fail: "infra"})
		if !errors.Is(infraErr, errInfra) {
			t.Fatalf("infra fault must surface, got %v", infraErr)
		}
		if len(rejectedSeen) != 2 {
			t.Fatalf("infra fault must not invoke onRejected, got %d", len(rejectedSeen))
		}
	})

	t.Run("StrictOpaque requires non-nil sink, classifies errors, and masks all post-lookup errors", func(t *testing.T) {
		t.Parallel()

		if _, err := command.NewBus(command.WithStrictOpaqueDispatch(nil)); !errors.Is(err, command.ErrNilErrorSink) {
			t.Fatalf("nil sink got %v, want ErrNilErrorSink", err)
		}

		var sunk []error
		var rejectedCalls int
		bus, err := command.NewBus(
			command.WithErrorClassifier(func(e error) error {
				if errors.Is(e, errDomain) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(context.Context, any, error) {
				rejectedCalls++
			}),
			command.WithStrictOpaqueDispatch(func(_ context.Context, _ any, e error) {
				sunk = append(sunk, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		command.MustRegister(bus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
			switch c.Fail {
			case "infra":
				return errInfra
			case "classified":
				return errDomain
			default:
				return command.Reject(errDomain)
			}
		}))

		if dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "infra"}); dErr != nil {
			t.Fatalf("strict opaque must return nil on infra error, got %v", dErr)
		}
		if dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "classified"}); dErr != nil {
			t.Fatalf("strict opaque must return nil on classified domain error, got %v", dErr)
		}
		if dErr := bus.Dispatch(context.Background(), domainCmd{Fail: "domain"}); dErr != nil {
			t.Fatalf("strict opaque must return nil on domain error, got %v", dErr)
		}
		if len(sunk) != 3 ||
			!errors.Is(sunk[0], errInfra) || command.IsRejected(sunk[0]) ||
			!errors.Is(sunk[1], errDomain) || !command.IsRejected(sunk[1]) ||
			!errors.Is(sunk[2], errDomain) || !command.IsRejected(sunk[2]) {
			t.Fatalf("expected classified errors in sink, got %v", sunk)
		}
		if rejectedCalls != 0 {
			t.Fatalf("strict opaque must not invoke onRejected hook, got %d calls", rejectedCalls)
		}
	})

	t.Run("deprecated PassthroughErrors returns classified errors and invokes onRejected", func(t *testing.T) {
		t.Parallel()

		var rejectedSeen []error
		bus, err := command.NewBus(
			command.WithMaskRejections(),
			//nolint:staticcheck // SA1019: verifying backward-compatible deprecated option
			command.WithPassthroughErrors(),
			command.WithErrorClassifier(func(e error) error {
				if errors.Is(e, errDomain) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
			if c.Fail == "infra" {
				return errInfra
			}
			return errDomain
		}))

		got := bus.Dispatch(context.Background(), domainCmd{Fail: "domain"})
		if !errors.Is(got, errDomain) || !command.IsRejected(got) {
			t.Fatalf("expected classified rejected errDomain, got %v", got)
		}
		if len(rejectedSeen) != 1 || !errors.Is(rejectedSeen[0], errDomain) {
			t.Fatalf("expected 1 rejection in hook, got %v", rejectedSeen)
		}
		if infraGot := bus.Dispatch(context.Background(), domainCmd{Fail: "infra"}); !errors.Is(infraGot, errInfra) {
			t.Fatalf("expected errInfra, got %v", infraGot)
		}
	})

	t.Run("classifier returning nil or non-rejected error, omitted hook, and corrupted bus cmd", func(t *testing.T) {
		t.Parallel()

		errMapped := errors.New("mapped non-rejected fault")
		classifier := command.WithErrorClassifier(func(e error) error {
			switch {
			case errors.Is(e, errInfra):
				return nil
			case e.Error() == "transform":
				return fmt.Errorf("%w: %w", errMapped, e)
			default:
				return e
			}
		})
		corruptMW := command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				if d, ok := cmd.(domainCmd); ok && d.Fail == "corrupt-type" {
					return next(ctx, 42)
				}
				return next(ctx, cmd)
			}
		})

		defaultBus, err := command.NewBus(corruptMW, classifier)
		if err != nil {
			t.Fatalf("NewBus default: %v", err)
		}
		maskedBus, err := command.NewBus(command.WithMaskRejections(), classifier)
		if err != nil {
			t.Fatalf("NewBus masked: %v", err)
		}
		for _, b := range []*command.Bus{defaultBus, maskedBus} {
			command.MustRegister(b, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
				switch c.Fail {
				case "rejected-no-hook":
					return command.Reject(errDomain)
				case "infra":
					return errInfra
				case "transform":
					return errors.New("transform")
				default:
					return nil
				}
			}))
		}

		// Rejection with nil onRejected returns rejected error on default bus and masks to nil on masked bus.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "rejected-no-hook"}); !errors.Is(dErr, errDomain) || !command.IsRejected(dErr) {
			t.Fatalf("expected rejected error without onRejected hook on default bus, got %v", dErr)
		}
		if dErr := maskedBus.Dispatch(context.Background(), domainCmd{Fail: "rejected-no-hook"}); dErr != nil {
			t.Fatalf("expected nil return without onRejected hook on masked bus, got %v", dErr)
		}
		// Classifier returning nil preserves original err across policies.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "infra"}); !errors.Is(dErr, errInfra) {
			t.Fatalf("expected original errInfra when classifier returns nil on default bus, got %v", dErr)
		}
		if dErr := maskedBus.Dispatch(context.Background(), domainCmd{Fail: "infra"}); !errors.Is(dErr, errInfra) {
			t.Fatalf("expected original errInfra when classifier returns nil on masked bus, got %v", dErr)
		}
		// Classifier transforming a non-rejected error preserves the classified error across policies.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "transform"}); !errors.Is(dErr, errMapped) {
			t.Fatalf("expected mapped error on default bus, got %v", dErr)
		}
		if dErr := maskedBus.Dispatch(context.Background(), domainCmd{Fail: "transform"}); !errors.Is(dErr, errMapped) {
			t.Fatalf("expected mapped error on masked bus, got %v", dErr)
		}
		// Bus middleware replacing cmd type fails Register handler type assertion.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "corrupt-type"}); dErr == nil {
			t.Fatal("expected type mismatch error when bus middleware replaces command type")
		}
	})

	t.Run("ErrorClassifier runs before middlewares so RetryMiddleware and observers see IsRejected immediately", func(t *testing.T) {
		t.Parallel()

		var classifierCalls int
		var middlewareSawRejected bool
		var attempts int

		observerMW := func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				err := next(ctx, cmd)
				middlewareSawRejected = command.IsRejected(err)
				return err
			}
		}

		retryMW := command.RetryMiddleware(command.RetryConfig{
			MaxAttempts: 3,
			BaseBackoff: time.Millisecond,
			MaxBackoff:  2 * time.Millisecond,
			RetryIf: func(err error) bool {
				return !command.IsRejected(err)
			},
		})

		bus, err := command.NewBus(
			command.WithErrorClassifier(func(e error) error {
				classifierCalls++
				if errors.Is(e, errDomain) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithMiddleware(observerMW, retryMW),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		errOuter := errors.New("outer commit failure")
		outerFailMW := func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				if err := next(ctx, cmd); err != nil {
					return err
				}
				return errOuter
			}
		}

		var outerClassifierCalls int
		busWithOuterMW, err := command.NewBus(
			command.WithErrorClassifier(func(e error) error {
				outerClassifierCalls++
				if errors.Is(e, errOuter) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithMiddleware(outerFailMW),
		)
		if err != nil {
			t.Fatalf("NewBus outer: %v", err)
		}

		command.MustRegister(bus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
			attempts++
			if c.Fail == "domain" {
				return errDomain
			}
			return nil
		}))
		command.MustRegister(busWithOuterMW, command.Func[domainCmd](func(_ context.Context, _ domainCmd) error {
			return nil
		}))

		got := bus.Dispatch(context.Background(), domainCmd{Fail: "domain"})
		if !errors.Is(got, errDomain) || !command.IsRejected(got) {
			t.Fatalf("expected classified errDomain, got %v", got)
		}
		if attempts != 1 {
			t.Fatalf("RetryMiddleware retried classified domain rejection (%d attempts), want 1", attempts)
		}
		if !middlewareSawRejected {
			t.Fatal("outer middleware did not observe IsRejected(err) == true")
		}
		if classifierCalls != 1 {
			t.Fatalf("classifierCalls = %d, want 1", classifierCalls)
		}

		outerGot := busWithOuterMW.Dispatch(context.Background(), domainCmd{})
		if !errors.Is(outerGot, errOuter) || !command.IsRejected(outerGot) {
			t.Fatalf("expected outer middleware failure to be classified, got %v", outerGot)
		}
		if outerClassifierCalls != 1 {
			t.Fatalf("outerClassifierCalls = %d, want 1", outerClassifierCalls)
		}
	})
}

type uncomparableErr struct {
	tags []string
}

func (e uncomparableErr) Error() string {
	return "uncomparable error"
}

type anyFieldErr struct {
	detail any
}

func (e anyFieldErr) Error() string {
	return "any-field error"
}

func TestBus_ErrorClassifierReplacedError(t *testing.T) {
	t.Parallel()

	type cmd struct{}

	t.Run("custom middleware replacing handler error is classified", func(t *testing.T) {
		t.Parallel()

		errHandler := errors.New("handler failure")
		errReplaced := errors.New("replaced failure")
		var seen []error
		var rejectedSeen []error

		bus, err := command.NewBus(
			command.WithErrorClassifier(func(e error) error {
				seen = append(seen, e)
				if errors.Is(e, errReplaced) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
			command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
				return func(ctx context.Context, c any) error {
					if nextErr := next(ctx, c); nextErr != nil {
						return errReplaced
					}
					return nil
				}
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
			return errHandler
		}))

		got := bus.Dispatch(context.Background(), cmd{})
		if !errors.Is(got, errReplaced) || !command.IsRejected(got) {
			t.Fatalf("got %v, want rejected errReplaced", got)
		}
		if len(seen) != 2 || !errors.Is(seen[0], errHandler) || !errors.Is(seen[1], errReplaced) {
			t.Fatalf("classifier saw %v, want [errHandler errReplaced]", seen)
		}
		if len(rejectedSeen) != 1 || !errors.Is(rejectedSeen[0], errReplaced) || !command.IsRejected(rejectedSeen[0]) {
			t.Fatalf("onRejected saw %v, want [rejected errReplaced]", rejectedSeen)
		}
	})

	t.Run("RetryMiddleware canceling context during backoff wait is classified", func(t *testing.T) {
		t.Parallel()

		errRetryable := errors.New("retryable failure")
		var seen []error
		var rejectedSeen []error
		attempts := 0

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		bus, err := command.NewBus(
			command.WithErrorClassifier(func(e error) error {
				seen = append(seen, e)
				if errors.Is(e, context.Canceled) {
					return command.Reject(e)
				}
				return e
			}),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
			command.WithMiddleware(command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 500 * time.Millisecond,
				MaxBackoff:  time.Second,
				RetryIf: func(e error) bool {
					return errors.Is(e, errRetryable)
				},
			})),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
			attempts++
			cancel()
			return errRetryable
		}))

		start := time.Now()
		got := bus.Dispatch(ctx, cmd{})
		elapsed := time.Since(start)
		if !errors.Is(got, context.Canceled) || !command.IsRejected(got) {
			t.Fatalf("got %v, want rejected context.Canceled", got)
		}
		if attempts != 1 || elapsed > 200*time.Millisecond {
			t.Fatalf("expected immediate cancellation exit, got attempts=%d elapsed=%v", attempts, elapsed)
		}
		if len(seen) != 2 || !errors.Is(seen[0], errRetryable) || !errors.Is(seen[1], context.Canceled) {
			t.Fatalf("classifier saw %v, want [errRetryable context.Canceled]", seen)
		}
		if len(rejectedSeen) != 1 || !errors.Is(rejectedSeen[0], context.Canceled) || !command.IsRejected(rejectedSeen[0]) {
			t.Fatalf("onRejected saw %v, want [rejected context.Canceled]", rejectedSeen)
		}
	})

	t.Run("unmodified handler error is classified once", func(t *testing.T) {
		t.Parallel()

		errHandler := errors.New("handler failure")

		for _, tc := range []struct {
			name     string
			classify func(error) error
			wantRej  bool
		}{
			{
				name:     "classifier wraps error",
				classify: command.Reject,
				wantRej:  true,
			},
			{
				name: "classifier returns nil",
				classify: func(error) error {
					return nil
				},
				wantRej: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				var seen []error
				bus, err := command.NewBus(
					command.WithErrorClassifier(func(e error) error {
						seen = append(seen, e)
						return tc.classify(e)
					}),
					command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
						return func(ctx context.Context, c any) error {
							return next(ctx, c)
						}
					}),
				)
				if err != nil {
					t.Fatalf("NewBus: %v", err)
				}
				command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
					return errHandler
				}))

				got := bus.Dispatch(context.Background(), cmd{})
				if !errors.Is(got, errHandler) {
					t.Fatalf("got %v, want errHandler", got)
				}
				if command.IsRejected(got) != tc.wantRej {
					t.Fatalf("IsRejected(got) = %v, want %v", command.IsRejected(got), tc.wantRej)
				}
				if len(seen) != 1 || !errors.Is(seen[0], errHandler) {
					t.Fatalf("classifier saw %v, want single errHandler", seen)
				}
			})
		}
	})

	t.Run("uncomparable errors compare safely without panicking", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name        string
			handlerErr  error
			replaceErr  error
			wantClasses int
		}{
			{
				name:        "struct with slice field returned unmodified",
				handlerErr:  uncomparableErr{tags: []string{"a"}},
				wantClasses: 1,
			},
			{
				name:        "struct with slice field replaced by distinct value",
				handlerErr:  uncomparableErr{tags: []string{"a"}},
				replaceErr:  uncomparableErr{tags: []string{"b"}},
				wantClasses: 2,
			},
			{
				name:        "struct with uncomparable interface field returned unmodified",
				handlerErr:  anyFieldErr{detail: []string{"a"}},
				wantClasses: 1,
			},
			{
				name:        "struct with uncomparable interface field replaced by distinct value",
				handlerErr:  anyFieldErr{detail: []string{"a"}},
				replaceErr:  anyFieldErr{detail: []string{"b"}},
				wantClasses: 2,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				var seen []error
				opts := []command.BusOption{
					command.WithErrorClassifier(func(e error) error {
						seen = append(seen, e)
						return nil
					}),
				}
				if tc.replaceErr != nil {
					opts = append(opts, command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
						return func(ctx context.Context, c any) error {
							if nextErr := next(ctx, c); nextErr != nil {
								return tc.replaceErr
							}
							return nil
						}
					}))
				}

				bus, err := command.NewBus(opts...)
				if err != nil {
					t.Fatalf("NewBus: %v", err)
				}
				command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
					return tc.handlerErr
				}))

				got := bus.Dispatch(context.Background(), cmd{})
				if got == nil {
					t.Fatal("expected non-nil error")
				}
				if len(seen) != tc.wantClasses {
					t.Fatalf("classifier saw %d errors (%v), want %d", len(seen), seen, tc.wantClasses)
				}
			})
		}
	})
}
