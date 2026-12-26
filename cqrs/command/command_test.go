package command_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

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

	// Nil middlewares rejected by Chain, Wrap, WithMiddleware, and Register.
	if _, err := command.Chain(mw("outer"), nil); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Chain(outer, nil) got %v, want ErrNilMiddleware with index 1", err)
	}
	if _, err := command.Wrap(
		command.Func[testCreateCmd](func(context.Context, testCreateCmd) error { return nil }),
		mw("outer"),
		nil,
	); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Wrap(nil middleware) got %v, want ErrNilMiddleware with index 1", err)
	}
	if _, err := command.NewBus(command.WithMiddleware(mw("outer"), nil)); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("NewBus(WithMiddleware(nil)) got %v, want ErrNilMiddleware with index 1", err)
	}
	strictBus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if err := command.Register(
		strictBus,
		command.Func[testCreateCmd](func(context.Context, testCreateCmd) error { return nil }),
		nil,
	); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("Register(nil middleware) got %v, want ErrNilMiddleware with index 0", err)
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

	if _, err := command.NewBus(nil); !errors.Is(err, cqrs.ErrNilOption) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("NewBus(nil) got %v, want ErrNilOption with index 0", err)
	}
	if _, err := command.NewBus(command.WithOnRejected(nil)); !errors.Is(err, command.ErrNilOnRejected) {
		t.Fatalf("WithOnRejected(nil) got %v, want ErrNilOnRejected", err)
	}

	bus, err := command.NewBus()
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
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			if errors.Is(e, errDomain) {
				return command.Reject(e)
			}
			return e
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(
				func(next command.UntypedFunc) command.UntypedFunc {
					return func(ctx context.Context, cmd any) error {
						mwTrace = append(mwTrace, "bus")
						return next(ctx, cmd)
					}
				},
				classifyMW,
			),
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

	t.Run("StrictOpaque requires non-nil sink, classifies errors, and masks all post-lookup errors", func(t *testing.T) {
		t.Parallel()

		if _, err := command.NewBus(command.WithStrictOpaqueDispatch(nil)); !errors.Is(err, command.ErrNilErrorSink) {
			t.Fatalf("nil sink got %v, want ErrNilErrorSink", err)
		}

		var sunk []error
		var rejectedCalls int
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			if errors.Is(e, errDomain) {
				return command.Reject(e)
			}
			return e
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}
		bus, err := command.NewBus(
			command.WithMiddleware(classifyMW),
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

	t.Run("classifier returning nil or non-rejected error, omitted hook, and corrupted bus cmd", func(t *testing.T) {
		t.Parallel()

		errMapped := errors.New("mapped non-rejected fault")
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			switch {
			case errors.Is(e, errInfra):
				return nil
			case e.Error() == "transform":
				return fmt.Errorf("%w: %w", errMapped, e)
			default:
				return e
			}
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}
		corruptMW := command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				if d, ok := cmd.(domainCmd); ok && d.Fail == "corrupt-type" {
					return next(ctx, 42)
				}
				return next(ctx, cmd)
			}
		})

		defaultBus, err := command.NewBus(corruptMW, command.WithMiddleware(classifyMW))
		if err != nil {
			t.Fatalf("NewBus default: %v", err)
		}
		command.MustRegister(defaultBus, command.Func[domainCmd](func(_ context.Context, c domainCmd) error {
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

		// Rejection with nil onRejected returns rejected error on default bus.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "rejected-no-hook"}); !errors.Is(dErr, errDomain) || !command.IsRejected(dErr) {
			t.Fatalf("expected rejected error without onRejected hook on default bus, got %v", dErr)
		}
		// Classifier returning nil preserves original err.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "infra"}); !errors.Is(dErr, errInfra) {
			t.Fatalf("expected original errInfra when classifier returns nil on default bus, got %v", dErr)
		}
		// Classifier transforming a non-rejected error preserves the classified error.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "transform"}); !errors.Is(dErr, errMapped) {
			t.Fatalf("expected mapped error on default bus, got %v", dErr)
		}
		// Bus middleware replacing cmd type fails Register handler type assertion.
		if dErr := defaultBus.Dispatch(context.Background(), domainCmd{Fail: "corrupt-type"}); dErr == nil {
			t.Fatal("expected type mismatch error when bus middleware replaces command type")
		}
	})
}
