package command_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eventsalsa.dev/cqrs/command"
)

func TestDisallowNestedCommandMiddleware_BusAndOrdering(t *testing.T) {
	t.Parallel()

	type parentCmd struct{ DispatchChild bool }
	type childCmd struct{}

	errTransient := errors.New("transient")
	var childHandlerRuns atomic.Int64
	var childRetries atomic.Int64
	var innerRuns atomic.Int64
	var onRejectedCalls atomic.Int64

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: time.Millisecond,
		MaxBackoff:  5 * time.Millisecond,
		RetryIf:     func(e error) bool { return errors.Is(e, errTransient) },
	})
	if err != nil {
		t.Fatalf("RetryMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			command.DisallowNestedCommandMiddleware(),
			retryMW,
			func(next command.UntypedFunc) command.UntypedFunc {
				return func(ctx context.Context, cmd any) error {
					innerRuns.Add(1)
					return next(ctx, cmd)
				}
			},
		),
		command.WithOnRejected(func(context.Context, any, error) {
			onRejectedCalls.Add(1)
		}),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	childRetryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: time.Millisecond,
		RetryIf: func(e error) bool {
			childRetries.Add(1)
			return e != nil
		},
	})
	if err != nil {
		t.Fatalf("child RetryMiddleware: %v", err)
	}
	command.MustRegister(bus, command.Func[childCmd](func(context.Context, childCmd) error {
		childHandlerRuns.Add(1)
		return nil
	}), childRetryMW)
	command.MustRegister(bus, command.Func[parentCmd](func(ctx context.Context, c parentCmd) error {
		if !c.DispatchChild {
			return nil
		}
		return bus.Dispatch(ctx, childCmd{})
	}))

	// Top-level dispatch and sequential reuse of the caller context both succeed.
	callerCtx := context.Background()
	if dErr := bus.Dispatch(callerCtx, parentCmd{}); dErr != nil {
		t.Fatalf("top-level dispatch: %v", dErr)
	}
	if dErr := bus.Dispatch(callerCtx, childCmd{}); dErr != nil {
		t.Fatalf("sequential top-level dispatch on same caller ctx: %v", dErr)
	}

	attemptsBeforeNested := childHandlerRuns.Load()
	innerBeforeNested := innerRuns.Load()

	// Nested dispatch fails fast with ErrNestedCommand before RetryMiddleware or inner middlewares run.
	nestedErr := bus.Dispatch(callerCtx, parentCmd{DispatchChild: true})
	if !errors.Is(nestedErr, command.ErrNestedCommand) {
		t.Fatalf("nested dispatch got %v, want ErrNestedCommand", nestedErr)
	}
	if command.IsRejected(nestedErr) {
		t.Fatal("ErrNestedCommand must not be classified as a domain rejection")
	}
	if onRejectedCalls.Load() != 0 {
		t.Fatalf("expected 0 OnRejected calls, got %d", onRejectedCalls.Load())
	}
	if childHandlerRuns.Load() != attemptsBeforeNested || childRetries.Load() != 0 {
		t.Fatalf("nested child handler/retry ran unexpectedly: runs=%d retries=%d",
			childHandlerRuns.Load()-attemptsBeforeNested, childRetries.Load())
	}
	// Only parentCmd enters inner middleware; childCmd hits DisallowNestedCommandMiddleware first.
	if innerRuns.Load() != innerBeforeNested+1 {
		t.Fatalf("expected inner middleware runs %d, got %d", innerBeforeNested+1, innerRuns.Load())
	}
}

func TestDisallowNestedCommandMiddleware_CrossBusRouteAndWrap(t *testing.T) {
	t.Parallel()

	type outerCmd struct{}
	type targetCmd struct{}

	busA, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus A: %v", err)
	}
	busB, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus B: %v", err)
	}

	command.MustRegister(busB, command.Func[targetCmd](func(context.Context, targetCmd) error {
		return nil
	}), command.DisallowNestedCommandMiddleware())

	command.MustRegister(busA, command.Func[outerCmd](func(ctx context.Context, _ outerCmd) error {
		return busB.Dispatch(ctx, targetCmd{})
	}))

	// Route-level guard on Bus B blocks nested dispatches originating from unguarded Bus A.
	if dErr := busA.Dispatch(context.Background(), outerCmd{}); !errors.Is(dErr, command.ErrNestedCommand) {
		t.Fatalf("cross-bus nested dispatch got %v, want ErrNestedCommand", dErr)
	}

	// Registering a Wrap-decorated handler onto a Bus must not double-enter command scope.
	wrappedDirect, err := command.Wrap(
		command.Func[targetCmd](func(context.Context, targetCmd) error { return nil }),
		command.DisallowNestedCommandMiddleware(),
	)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	doubleWrapped, err := command.Wrap(wrappedDirect, obsMW)
	if err != nil {
		t.Fatalf("Wrap twice: %v", err)
	}
	if hErr := doubleWrapped.Handle(context.Background(), targetCmd{}); hErr != nil {
		t.Fatalf("double-wrapped top-level Handle failed: %v", hErr)
	}

	busC, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus C: %v", err)
	}
	command.MustRegister(busC, doubleWrapped)
	if dErr := busC.Dispatch(context.Background(), targetCmd{}); dErr != nil {
		t.Fatalf("Register(bus, Wrap(h, DisallowNestedCommandMiddleware())) failed: %v", dErr)
	}

	// Standalone Wrap -> Wrap nesting still fails cleanly with ErrNestedCommand.
	wrappedOuter, err := command.Wrap(command.Func[outerCmd](func(ctx context.Context, _ outerCmd) error {
		return wrappedDirect.Handle(ctx, targetCmd{})
	}), command.DisallowNestedCommandMiddleware())
	if err != nil {
		t.Fatalf("Wrap outer: %v", err)
	}
	if hErr := wrappedOuter.Handle(context.Background(), outerCmd{}); !errors.Is(hErr, command.ErrNestedCommand) {
		t.Fatalf("Wrap -> Wrap nested got %v, want ErrNestedCommand", hErr)
	}
}

func TestDisallowNestedCommandMiddleware_NilContextAndRace(t *testing.T) {
	t.Parallel()

	// Direct middleware invocation with nil ctx returns no nested error and delegates cleanly.
	called := false
	mw := command.DisallowNestedCommandMiddleware()(func(_ context.Context, _ any) error {
		called = true
		return nil
	})
	var nilCtx context.Context
	if err := mw(nilCtx, struct{}{}); err != nil || !called {
		t.Fatalf("nil ctx call got (%v, called=%v), want (nil, true)", err, called)
	}

	type workCmd struct {
		Nest bool
	}

	bus, err := command.NewBus(command.WithMiddleware(command.DisallowNestedCommandMiddleware()))
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[workCmd](func(ctx context.Context, c workCmd) error {
		if !c.Nest {
			return nil
		}
		return bus.Dispatch(ctx, workCmd{Nest: false})
	}))

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := range workers {
		wg.Go(func() {
			if okErr := bus.Dispatch(context.Background(), workCmd{Nest: false}); okErr != nil {
				errs <- fmt.Errorf("worker %d clean dispatch: %w", i, okErr)
			}
			if nestErr := bus.Dispatch(context.Background(), workCmd{Nest: true}); !errors.Is(nestErr, command.ErrNestedCommand) {
				errs <- fmt.Errorf("worker %d nested dispatch got %v, want ErrNestedCommand", i, nestErr)
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
