package query_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

func TestDisallowInCommandMiddleware_BusWrapAndIsolation(t *testing.T) {
	t.Parallel()

	type writeCmd struct {
		CallQuery bool
	}
	type readQuery struct{}

	var innerRuns atomic.Int64

	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	qBus, err := query.NewBus(
		query.WithMiddleware(
			obsMW,
			query.DisallowInCommandMiddleware(),
			func(next query.UntypedFunc) query.UntypedFunc {
				return func(ctx context.Context, q any) (any, error) {
					innerRuns.Add(1)
					return next(ctx, q)
				}
			},
		),
	)
	if err != nil {
		t.Fatalf("query.NewBus: %v", err)
	}
	query.MustRegister(qBus, query.Func[readQuery, string](func(context.Context, readQuery) (string, error) {
		return "view", nil
	}))

	// Unconfigured command.Bus (zero middlewares) still propagates passive command scope.
	cmdBus, err := command.NewBus()
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(cmdBus, command.Func[writeCmd](func(ctx context.Context, c writeCmd) error {
		if !c.CallQuery {
			return nil
		}
		_, qErr := query.Execute[string](ctx, qBus, readQuery{})
		return qErr
	}))

	// Top-level query succeeds, including when synthetic Observability already has a CommandID.
	if res, qErr := query.Execute[string](context.Background(), qBus, readQuery{}); qErr != nil || res != "view" {
		t.Fatalf("top-level query got (%q, %v), want (view, nil)", res, qErr)
	}
	obsCtx := cqrs.WithObservability(context.Background(), cqrs.Observability{
		TraceID:   "trace-http-1",
		CommandID: "upstream-id-1",
	})
	if res, qErr := query.Execute[string](obsCtx, qBus, readQuery{}); qErr != nil || res != "view" {
		t.Fatalf("synthetic observability query got (%q, %v), want (view, nil)", res, qErr)
	}

	runsBeforeBlocked := innerRuns.Load()
	blockedErr := cmdBus.Dispatch(context.Background(), writeCmd{CallQuery: true})
	if !errors.Is(blockedErr, query.ErrQueryInCommand) {
		t.Fatalf("query inside command.Bus got %v, want ErrQueryInCommand", blockedErr)
	}
	if innerRuns.Load() != runsBeforeBlocked {
		t.Fatalf("expected inner query middleware skipped on blocked query, ran %d times", innerRuns.Load()-runsBeforeBlocked)
	}

	// Sequential read-after-write using the same caller context succeeds cleanly.
	callerCtx := context.Background()
	if dErr := cmdBus.Dispatch(callerCtx, writeCmd{CallQuery: false}); dErr != nil {
		t.Fatalf("clean command dispatch: %v", dErr)
	}
	if res, qErr := query.Execute[string](callerCtx, qBus, readQuery{}); qErr != nil || res != "view" {
		t.Fatalf("read-after-write query got (%q, %v), want (view, nil)", res, qErr)
	}

	// Standalone Wrap -> query.Wrap isolation also fails with ErrQueryInCommand.
	wrappedQuery, err := query.Wrap(
		query.Func[readQuery, string](func(context.Context, readQuery) (string, error) { return "wrapped-view", nil }),
		query.DisallowInCommandMiddleware(),
	)
	if err != nil {
		t.Fatalf("query.Wrap: %v", err)
	}
	wrappedCmd, err := command.Wrap(command.Func[writeCmd](func(ctx context.Context, _ writeCmd) error {
		_, hErr := wrappedQuery.Handle(ctx, readQuery{})
		return hErr
	}))
	if err != nil {
		t.Fatalf("command.Wrap: %v", err)
	}
	if hErr := wrappedCmd.Handle(context.Background(), writeCmd{}); !errors.Is(hErr, query.ErrQueryInCommand) {
		t.Fatalf("wrapped query inside wrapped command got %v, want ErrQueryInCommand", hErr)
	}
}

func TestDisallowInCommandMiddleware_NilContextAndRace(t *testing.T) {
	t.Parallel()

	called := false
	mw := query.DisallowInCommandMiddleware()(func(_ context.Context, _ any) (any, error) {
		called = true
		return "ok", nil
	})
	var nilCtx context.Context
	if got, err := mw(nilCtx, struct{}{}); err != nil || !called || got != "ok" {
		t.Fatalf("nil ctx call got (%v, %v, called=%v), want (ok, nil, true)", got, err, called)
	}

	type triggerCmd struct{}
	type lookupQ struct{}

	qBus, err := query.NewBus(query.WithMiddleware(query.DisallowInCommandMiddleware()))
	if err != nil {
		t.Fatalf("query.NewBus: %v", err)
	}
	query.MustRegister(qBus, query.Func[lookupQ, int](func(context.Context, lookupQ) (int, error) {
		return 42, nil
	}))

	cmdBus, err := command.NewBus()
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(cmdBus, command.Func[triggerCmd](func(ctx context.Context, _ triggerCmd) error {
		_, qErr := query.Execute[int](ctx, qBus, lookupQ{})
		return qErr
	}))

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := range workers {
		wg.Go(func() {
			if n, qErr := query.Execute[int](context.Background(), qBus, lookupQ{}); qErr != nil || n != 42 {
				errs <- fmt.Errorf("worker %d clean query got (%d, %v), want (42, nil)", i, n, qErr)
			}
			if dErr := cmdBus.Dispatch(context.Background(), triggerCmd{}); !errors.Is(dErr, query.ErrQueryInCommand) {
				errs <- fmt.Errorf("worker %d query-in-command got %v, want ErrQueryInCommand", i, dErr)
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
