package command_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
)

func TestErrorClassifierMiddleware_NilGuard(t *testing.T) {
	t.Parallel()

	if _, err := command.ErrorClassifierMiddleware(nil); !errors.Is(err, command.ErrNilErrorClassifier) {
		t.Fatalf("ErrorClassifierMiddleware(nil) got %v, want ErrNilErrorClassifier", err)
	}
}

func TestErrorClassifierMiddleware_PassThroughAndMapping(t *testing.T) {
	t.Parallel()

	type cmd struct{ Fail string }

	errDomain := errors.New("domain sentinel")
	errPublic := errors.New("public rejection")
	errRaw := errors.New("raw error")
	errTransformed := errors.New("transformed fault")

	t.Run("nil error does not invoke classifier", func(t *testing.T) {
		t.Parallel()

		called := false
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			called = true
			return e
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}

		bus, err := command.NewBus(command.WithMiddleware(classifyMW))
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
			return nil
		}))

		if dErr := bus.Dispatch(context.Background(), cmd{}); dErr != nil {
			t.Fatalf("Dispatch got %v, want nil", dErr)
		}
		if called {
			t.Fatal("classifier must not be called when next returns nil")
		}
	})

	t.Run("returning nil preserves original error", func(t *testing.T) {
		t.Parallel()

		called := 0
		classifyMW, err := command.ErrorClassifierMiddleware(func(error) error {
			called++
			return nil
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}

		bus, err := command.NewBus(command.WithMiddleware(classifyMW))
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[cmd](func(context.Context, cmd) error {
			return errRaw
		}))

		got := bus.Dispatch(context.Background(), cmd{})
		if !errors.Is(got, errRaw) || command.IsRejected(got) {
			t.Fatalf("got %v, want unmarked errRaw", got)
		}
		if called != 1 {
			t.Fatalf("classifier called %d times, want 1", called)
		}
	})

	t.Run("mapped rejection is visible to outer ObservabilityMiddleware, observers, OnRejected, and StrictOpaque", func(t *testing.T) {
		t.Parallel()

		var (
			sawTraceID    string
			sawRejected   bool
			rejectedSeen  []error
			observerOrder []string
		)

		obsMW, err := command.ObservabilityMiddleware()
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}
		observerMW := func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, c any) error {
				observerOrder = append(observerOrder, "observer:before")
				err := next(ctx, c)
				sawTraceID = cqrs.TraceIDFromContext(ctx)
				sawRejected = command.IsRejected(err)
				observerOrder = append(observerOrder, "observer:after")
				return err
			}
		}
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			observerOrder = append(observerOrder, "classify")
			switch {
			case errors.Is(e, errDomain):
				return command.Reject(errPublic)
			case errors.Is(e, errRaw):
				return fmt.Errorf("%w: %w", errTransformed, e)
			default:
				return nil
			}
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}

		bus, err := command.NewBus(
			command.WithMiddleware(obsMW, observerMW, classifyMW),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[cmd](func(_ context.Context, c cmd) error {
			observerOrder = append(observerOrder, "handler")
			if c.Fail == "domain" {
				return errDomain
			}
			return errRaw
		}))

		got := bus.Dispatch(cqrs.WithTraceID(context.Background(), "tr-1"), cmd{Fail: "domain"})
		if !errors.Is(got, errPublic) || !command.IsRejected(got) {
			t.Fatalf("got %v, want rejected errPublic", got)
		}
		if sawTraceID != "tr-1" || !sawRejected {
			t.Fatalf("outer observer saw traceID=%q rejected=%v, want tr-1/true", sawTraceID, sawRejected)
		}
		if len(rejectedSeen) != 1 || !errors.Is(rejectedSeen[0], errPublic) || !command.IsRejected(rejectedSeen[0]) {
			t.Fatalf("onRejected saw %v, want [rejected errPublic]", rejectedSeen)
		}
		wantOrder := []string{"observer:before", "handler", "classify", "observer:after"}
		if !slices.Equal(observerOrder, wantOrder) {
			t.Fatalf("order = %v, want %v", observerOrder, wantOrder)
		}

		gotRaw := bus.Dispatch(context.Background(), cmd{Fail: "raw"})
		if !errors.Is(gotRaw, errTransformed) || command.IsRejected(gotRaw) {
			t.Fatalf("got %v, want unmarked errTransformed", gotRaw)
		}
		if len(rejectedSeen) != 1 {
			t.Fatalf("non-rejected error must not trigger onRejected, got %d calls", len(rejectedSeen))
		}

		// Same middleware under StrictOpaque forwards classified rejection to onError and returns nil.
		var sunk []error
		var onRejectedCalls int
		opaqueBus, err := command.NewBus(
			command.WithMiddleware(obsMW, classifyMW),
			command.WithOnRejected(func(context.Context, any, error) {
				onRejectedCalls++
			}),
			command.WithStrictOpaqueDispatch(func(_ context.Context, _ any, e error) {
				sunk = append(sunk, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus opaque: %v", err)
		}
		command.MustRegister(opaqueBus, command.Func[cmd](func(context.Context, cmd) error {
			return errDomain
		}))
		if dErr := opaqueBus.Dispatch(context.Background(), cmd{}); dErr != nil {
			t.Fatalf("strict opaque got %v, want nil", dErr)
		}
		if len(sunk) != 1 || !errors.Is(sunk[0], errPublic) || !command.IsRejected(sunk[0]) {
			t.Fatalf("strict opaque sink saw %v, want [rejected errPublic]", sunk)
		}
		if onRejectedCalls != 0 {
			t.Fatalf("strict opaque must not invoke onRejected, got %d", onRejectedCalls)
		}
	})
}

func TestErrorClassifierMiddleware_OutsideRetryMiddleware(t *testing.T) {
	t.Parallel()

	type occCmd struct{ FailCount int }

	errConflict := errors.New("optimistic concurrency conflict")
	errPublicConflict := errors.New("please retry your request")
	const maxAttempts = 3

	t.Run("transient conflict resolved on retry never invokes classifier", func(t *testing.T) {
		t.Parallel()

		attempts := 0
		classifyCalls := 0

		obsMW, err := command.ObservabilityMiddleware()
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			classifyCalls++
			if errors.Is(e, errConflict) {
				return command.Reject(errPublicConflict)
			}
			return e
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}
		retryMW, err := command.RetryMiddleware(command.RetryConfig{
			MaxAttempts: maxAttempts,
			BaseBackoff: time.Millisecond,
			MaxBackoff:  2 * time.Millisecond,
			RetryIf: func(e error) bool {
				return errors.Is(e, errConflict)
			},
		})
		if err != nil {
			t.Fatalf("RetryMiddleware: %v", err)
		}

		bus, err := command.NewBus(command.WithMiddleware(
			obsMW,
			command.DisallowNestedCommandMiddleware(),
			classifyMW,
			retryMW,
		))
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[occCmd](func(_ context.Context, c occCmd) error {
			attempts++
			if attempts <= c.FailCount {
				return errConflict
			}
			return nil
		}))

		if dErr := bus.Dispatch(context.Background(), occCmd{FailCount: 2}); dErr != nil {
			t.Fatalf("Dispatch got %v, want nil after retry", dErr)
		}
		if attempts != maxAttempts {
			t.Fatalf("attempts = %d, want %d", attempts, maxAttempts)
		}
		if classifyCalls != 0 {
			t.Fatalf("classifyCalls = %d, want 0 when retry succeeds", classifyCalls)
		}
	})

	t.Run("exhausted OCC conflicts are retried MaxAttempts times then classified as rejection", func(t *testing.T) {
		t.Parallel()

		attempts := 0
		classifyCalls := 0
		var rejectedSeen []error

		obsMW, err := command.ObservabilityMiddleware()
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}
		classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
			classifyCalls++
			if errors.Is(e, errConflict) {
				return command.Reject(errPublicConflict)
			}
			return e
		})
		if err != nil {
			t.Fatalf("ErrorClassifierMiddleware: %v", err)
		}
		retryMW, err := command.RetryMiddleware(command.RetryConfig{
			MaxAttempts: maxAttempts,
			BaseBackoff: time.Millisecond,
			MaxBackoff:  2 * time.Millisecond,
			RetryIf: func(e error) bool {
				return errors.Is(e, errConflict)
			},
		})
		if err != nil {
			t.Fatalf("RetryMiddleware: %v", err)
		}

		bus, err := command.NewBus(
			command.WithMiddleware(
				obsMW,
				command.DisallowNestedCommandMiddleware(),
				classifyMW,
				retryMW,
			),
			command.WithOnRejected(func(_ context.Context, _ any, e error) {
				rejectedSeen = append(rejectedSeen, e)
			}),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}
		command.MustRegister(bus, command.Func[occCmd](func(context.Context, occCmd) error {
			attempts++
			return errConflict
		}))

		got := bus.Dispatch(context.Background(), occCmd{})
		if !errors.Is(got, errPublicConflict) || !command.IsRejected(got) {
			t.Fatalf("got %v, want rejected errPublicConflict", got)
		}
		if attempts != maxAttempts {
			t.Fatalf("attempts = %d, want %d", attempts, maxAttempts)
		}
		if classifyCalls != 1 {
			t.Fatalf("classifyCalls = %d, want 1 after retry exhaustion", classifyCalls)
		}
		if len(rejectedSeen) != 1 || !errors.Is(rejectedSeen[0], errPublicConflict) || !command.IsRejected(rejectedSeen[0]) {
			t.Fatalf("onRejected saw %v, want [rejected errPublicConflict]", rejectedSeen)
		}
	})
}

func TestErrorClassifierMiddleware_PanicPropagation(t *testing.T) {
	t.Parallel()

	called := false
	classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
		called = true
		return command.Reject(e)
	})
	if err != nil {
		t.Fatalf("ErrorClassifierMiddleware: %v", err)
	}

	bus, err := command.NewBus(command.WithMiddleware(classifyMW))
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[testCreateCmd](func(context.Context, testCreateCmd) error {
		panic("boom")
	}))

	defer func() {
		r := recover()
		if r != "boom" {
			t.Fatalf("recovered %v, want %q", r, "boom")
		}
		if called {
			t.Fatal("classifier must not be called on panic")
		}
	}()
	if dErr := bus.Dispatch(context.Background(), testCreateCmd{ID: "p1"}); dErr != nil {
		t.Fatalf("expected panic, got err=%v", dErr)
	}
}

func TestErrorClassifierMiddleware_WrapCompositionAndConcurrency(t *testing.T) {
	t.Parallel()

	errDomain := errors.New("wrap domain error")
	errPublic := errors.New("wrap public rejection")

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	classifyMW, err := command.ErrorClassifierMiddleware(func(e error) error {
		if errors.Is(e, errDomain) {
			return command.Reject(errPublic)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ErrorClassifierMiddleware: %v", err)
	}

	wrapped, err := command.Wrap(
		command.Func[testCreateCmd](func(_ context.Context, cmd testCreateCmd) error {
			if cmd.ID == "fail" {
				return errDomain
			}
			return nil
		}),
		obsMW,
		command.DisallowNestedCommandMiddleware(),
		classifyMW,
	)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	if got := wrapped.Handle(context.Background(), testCreateCmd{ID: "ok"}); got != nil {
		t.Fatalf("Handle(ok) got %v, want nil", got)
	}
	if got := wrapped.Handle(context.Background(), testCreateCmd{ID: "fail"}); !errors.Is(got, errPublic) || !command.IsRejected(got) {
		t.Fatalf("Handle(fail) got %v, want rejected errPublic", got)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := range workers {
		wg.Go(func() {
			if got := wrapped.Handle(context.Background(), testCreateCmd{ID: fmt.Sprintf("ok-%d", i)}); got != nil {
				errs <- got
			}
			got := wrapped.Handle(context.Background(), testCreateCmd{ID: "fail"})
			if !errors.Is(got, errPublic) || !command.IsRejected(got) {
				errs <- fmt.Errorf("got %v, want rejected errPublic", got)
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
