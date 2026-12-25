package query_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/query"
)

type testProfileQuery struct {
	ID string
}

type testProfileResult struct {
	Name string
}

type wrongProfileResult struct {
	Other int
}

type testQueryInterface interface {
	isQuery()
}

type nilQueryHandler struct{}

func (h *nilQueryHandler) Handle(_ context.Context, _ testProfileQuery) (testProfileResult, error) {
	return testProfileResult{}, nil
}

func TestWrapAndNilGuards(t *testing.T) {
	t.Parallel()

	if _, err := query.Wrap[testProfileQuery, testProfileResult](nil); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("got %v, want ErrNilHandler", err)
	}
	var nilFn query.Func[testProfileQuery, testProfileResult]
	if _, err := query.Wrap[testProfileQuery, testProfileResult](nilFn); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("typed nil func got %v, want ErrNilHandler", err)
	}
	var nilStruct *nilQueryHandler
	if _, err := query.Wrap[testProfileQuery, testProfileResult](nilStruct); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("typed nil struct got %v, want ErrNilHandler", err)
	}

	var trace []string
	mw1 := func(next query.UntypedFunc) query.UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			trace = append(trace, "mw1")
			return next(ctx, q)
		}
	}
	mw2 := func(next query.UntypedFunc) query.UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			trace = append(trace, "mw2")
			return next(ctx, q)
		}
	}
	wrapped, err := query.Wrap(
		query.Func[testProfileQuery, testProfileResult](func(_ context.Context, q testProfileQuery) (testProfileResult, error) {
			trace = append(trace, "handler")
			return testProfileResult{Name: "Ada:" + q.ID}, nil
		}),
		mw1,
		mw2,
	)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	res, handleErr := wrapped.Handle(context.Background(), testProfileQuery{ID: "42"})
	if handleErr != nil {
		t.Fatalf("Handle: %v", handleErr)
	}
	if res.Name != "Ada:42" || !slices.Equal(trace, []string{"mw1", "mw2", "handler"}) {
		t.Fatalf("unexpected res=%+v trace=%v", res, trace)
	}

	// Nil middlewares rejected by Chain, Wrap, WithMiddleware, and Register.
	if _, err := query.Chain(mw1, nil); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Chain(mw1, nil) got %v, want ErrNilMiddleware with index 1", err)
	}
	if _, err := query.Wrap(
		query.Func[testProfileQuery, testProfileResult](func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{}, nil
		}),
		mw1,
		nil,
	); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Wrap(nil middleware) got %v, want ErrNilMiddleware with index 1", err)
	}
	if _, err := query.NewBus(query.WithMiddleware(mw1, nil)); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("NewBus(WithMiddleware(nil)) got %v, want ErrNilMiddleware with index 1", err)
	}
	strictBus, err := query.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if err := query.Register(
		strictBus,
		query.Func[testProfileQuery, testProfileResult](func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{}, nil
		}),
		nil,
	); !errors.Is(err, cqrs.ErrNilMiddleware) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("Register(nil middleware) got %v, want ErrNilMiddleware with index 0", err)
	}

	// Wrap propagates handler errors and rejects middleware-corrupted result types.
	errQuery := errors.New("query failed")
	wrappedErr, err := query.Wrap(
		query.Func[testProfileQuery, testProfileResult](func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{}, errQuery
		}),
	)
	if err != nil {
		t.Fatalf("Wrap err path: %v", err)
	}
	if _, hErr := wrappedErr.Handle(context.Background(), testProfileQuery{}); !errors.Is(hErr, errQuery) {
		t.Fatalf("Wrap error propagation got %v, want %v", hErr, errQuery)
	}

	wrappedCorrupted, err := query.Wrap(
		query.Func[testProfileQuery, testProfileResult](func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{Name: "ok"}, nil
		}),
		func(next query.UntypedFunc) query.UntypedFunc {
			return func(ctx context.Context, q any) (any, error) {
				if _, nextErr := next(ctx, q); nextErr != nil {
					return nil, nextErr
				}
				return "wrong-result-type", nil
			}
		},
	)
	if err != nil {
		t.Fatalf("Wrap corrupted path: %v", err)
	}
	if _, hErr := wrappedCorrupted.Handle(context.Background(), testProfileQuery{}); !errors.Is(
		hErr, query.ErrInvalidResultType,
	) {
		t.Fatalf("Wrap corrupted result got %v, want ErrInvalidResultType", hErr)
	}
}

func TestBus_ExecuteHappyAndFailPaths(t *testing.T) {
	t.Parallel()

	var nilBus *query.Bus
	if err := query.Register(nilBus, query.Func[testProfileQuery, testProfileResult](
		func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{}, nil
		},
	)); !errors.Is(err, cqrs.ErrNilBus) {
		t.Fatalf("got %v, want ErrNilBus", err)
	}
	if _, err := query.Execute[testProfileResult](context.Background(), nilBus, testProfileQuery{}); !errors.Is(err, cqrs.ErrNilBus) {
		t.Fatalf("nilBus Execute got %v, want ErrNilBus", err)
	}

	if _, err := query.NewBus(nil); !errors.Is(err, cqrs.ErrNilOption) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("NewBus(nil) got %v, want ErrNilOption with index 0", err)
	}

	errRead := errors.New("read replica down")
	var mwOrder []string
	bus, err := query.NewBus(
		query.WithMiddleware(func(next query.UntypedFunc) query.UntypedFunc {
			return func(ctx context.Context, q any) (any, error) {
				mwOrder = append(mwOrder, "bus")
				return next(ctx, q)
			}
		}),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	if err := query.Register[testProfileQuery, testProfileResult](bus, nil); !errors.Is(err, cqrs.ErrNilHandler) {
		t.Fatalf("nil handler got %v, want ErrNilHandler", err)
	}
	if err := query.Register(bus, query.Func[testQueryInterface, testProfileResult](
		func(context.Context, testQueryInterface) (testProfileResult, error) {
			return testProfileResult{}, nil
		},
	)); !errors.Is(err, cqrs.ErrInvalidMessageType) {
		t.Fatalf("interface query type got %v, want ErrInvalidMessageType", err)
	}

	query.MustRegister(bus, query.Func[testProfileQuery, testProfileResult](
		func(_ context.Context, q testProfileQuery) (testProfileResult, error) {
			mwOrder = append(mwOrder, "handler")
			if q.ID == "fail" {
				return testProfileResult{}, errRead
			}
			return testProfileResult{Name: "guest-" + q.ID}, nil
		},
	), func(next query.UntypedFunc) query.UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			mwOrder = append(mwOrder, "route")
			return next(ctx, q)
		}
	})

	if err := query.Register(bus, query.Func[testProfileQuery, testProfileResult](
		func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{}, nil
		},
	)); !errors.Is(err, cqrs.ErrDuplicateHandler) {
		t.Fatalf("duplicate Register got %v, want ErrDuplicateHandler", err)
	}

	// Happy path with Q inferred from argument
	got, qErr := query.Execute[testProfileResult](context.Background(), bus, testProfileQuery{ID: "7"})
	if qErr != nil {
		t.Fatalf("Execute: %v", qErr)
	}
	if got.Name != "guest-7" || !slices.Equal(mwOrder, []string{"bus", "route", "handler"}) {
		t.Fatalf("unexpected query result=%+v mwOrder=%v", got, mwOrder)
	}

	// Handler error passes straight through
	if _, qErr = query.Execute[testProfileResult](context.Background(), bus, testProfileQuery{ID: "fail"}); !errors.Is(qErr, errRead) {
		t.Fatalf("got %v, want %v", qErr, errRead)
	}

	// Unregistered query
	type unknownQuery struct{}
	if _, qErr = query.Execute[testProfileResult](context.Background(), bus, unknownQuery{}); !errors.Is(qErr, cqrs.ErrNoHandler) {
		t.Fatalf("unknown query got %v, want ErrNoHandler", qErr)
	}

	// Registered result type mismatch
	if _, qErr = query.Execute[wrongProfileResult](context.Background(), bus, testProfileQuery{ID: "7"}); !errors.Is(qErr, query.ErrInvalidResultType) {
		t.Fatalf("result type mismatch got %v, want ErrInvalidResultType", qErr)
	}

	// Pre-canceled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, qErr = query.Execute[testProfileResult](ctx, bus, testProfileQuery{ID: "7"}); !errors.Is(qErr, context.Canceled) {
		t.Fatalf("canceled query got %v, want context.Canceled", qErr)
	}

	t.Run("nil ctx fails loudly instead of defaulting to Background", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Fatal("expected Execute(nil, ...) to panic")
			}
		}()
		//nolint:staticcheck // SA1012: verifying strict non-nil context contract
		if _, qErr := query.Execute[testProfileResult](nil, bus, testProfileQuery{ID: "7"}); qErr != nil {
			t.Fatalf("expected panic on nil ctx, got err=%v", qErr)
		}
	})
}

func TestBus_PointerQueryAndNilReturnSafety(t *testing.T) {
	t.Parallel()

	type getPtrQuery struct{ ID string }

	bus, err := query.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	query.MustRegister(bus, query.Func[*getPtrQuery, *testProfileResult](
		func(_ context.Context, q *getPtrQuery) (*testProfileResult, error) {
			if q.ID == "missing" {
				return nil, nil
			}
			return &testProfileResult{Name: q.ID}, nil
		},
	))

	// Typed nil query pointer rejected upfront
	var nilQuery *getPtrQuery
	if _, qErr := query.Execute[*testProfileResult](context.Background(), bus, nilQuery); !errors.Is(qErr, query.ErrNilQuery) {
		t.Fatalf("typed nil query got %v, want ErrNilQuery", qErr)
	}

	// Nil pointer result handled safely as typed nil return
	res, qErr := query.Execute[*testProfileResult](context.Background(), bus, &getPtrQuery{ID: "missing"})
	if qErr != nil || res != nil {
		t.Fatalf("got (%v, %v), want (nil, nil)", res, qErr)
	}

	// Middleware corrupting return type triggers ErrInvalidResultType
	badBus, badErr := query.NewBus(query.WithMiddleware(func(next query.UntypedFunc) query.UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			if _, innerErr := next(ctx, q); innerErr != nil {
				return nil, innerErr
			}
			return "corrupted-string", nil
		}
	}))
	if badErr != nil {
		t.Fatalf("unexpected error building badBus: %v", badErr)
	}
	query.MustRegister(badBus, query.Func[testProfileQuery, testProfileResult](
		func(context.Context, testProfileQuery) (testProfileResult, error) {
			return testProfileResult{Name: "ok"}, nil
		},
	))
	if _, qErr := query.Execute[testProfileResult](context.Background(), badBus, testProfileQuery{}); !errors.Is(qErr, query.ErrInvalidResultType) {
		t.Fatalf("corrupted middleware result got %v, want ErrInvalidResultType", qErr)
	}
}

func nilResultMiddleware(_ query.UntypedFunc) query.UntypedFunc {
	return func(context.Context, any) (any, error) {
		return nil, nil
	}
}

func assertNilMiddlewareRejected[R any](t *testing.T) {
	t.Helper()

	var zero R
	handler := query.Func[testProfileQuery, R](func(context.Context, testProfileQuery) (R, error) {
		return zero, nil
	})

	wrapped, err := query.Wrap(handler, nilResultMiddleware)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if _, hErr := wrapped.Handle(context.Background(), testProfileQuery{}); !errors.Is(
		hErr, query.ErrInvalidResultType,
	) {
		t.Fatalf("Wrap[%T] nil middleware got %v, want ErrInvalidResultType", zero, hErr)
	}

	bus, err := query.NewBus(query.WithMiddleware(nilResultMiddleware))
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	query.MustRegister(bus, handler)
	if _, qErr := query.Execute[R](context.Background(), bus, testProfileQuery{}); !errors.Is(
		qErr, query.ErrInvalidResultType,
	) {
		t.Fatalf("Execute[%T] nil middleware got %v, want ErrInvalidResultType", zero, qErr)
	}
}

func assertNilMiddlewareAccepted[R any](t *testing.T, isNil func(R) bool) {
	t.Helper()

	var zero R
	handler := query.Func[testProfileQuery, R](func(context.Context, testProfileQuery) (R, error) {
		return zero, nil
	})

	wrapped, err := query.Wrap(handler, nilResultMiddleware)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	gotWrap, hErr := wrapped.Handle(context.Background(), testProfileQuery{})
	if hErr != nil || !isNil(gotWrap) {
		t.Fatalf("Wrap[%T] nil middleware got (%#v, %v), want (nil, nil)", zero, gotWrap, hErr)
	}

	bus, err := query.NewBus(query.WithMiddleware(nilResultMiddleware))
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	query.MustRegister(bus, handler)
	gotExec, qErr := query.Execute[R](context.Background(), bus, testProfileQuery{})
	if qErr != nil || !isNil(gotExec) {
		t.Fatalf("Execute[%T] nil middleware got (%#v, %v), want (nil, nil)", zero, gotExec, qErr)
	}
}

func TestNilMiddlewareResult(t *testing.T) {
	t.Parallel()

	t.Run("non-nillable int", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareRejected[int](t)
	})
	t.Run("non-nillable string", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareRejected[string](t)
	})
	t.Run("non-nillable struct", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareRejected[testProfileResult](t)
	})

	t.Run("nillable pointer", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[*testProfileResult](t, func(v *testProfileResult) bool { return v == nil })
	})
	t.Run("nillable slice", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[[]string](t, func(v []string) bool { return v == nil })
	})
	t.Run("nillable map", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[map[string]int](t, func(v map[string]int) bool { return v == nil })
	})
	t.Run("nillable func", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[func()](t, func(v func()) bool { return v == nil })
	})
	t.Run("nillable chan", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[chan int](t, func(v chan int) bool { return v == nil })
	})
	t.Run("nillable any", func(t *testing.T) {
		t.Parallel()
		assertNilMiddlewareAccepted[any](t, func(v any) bool { return v == nil })
	})
}

func TestBus_MustRegisterPanics(t *testing.T) {
	t.Parallel()

	bus, err := query.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected MustRegister to panic on nil handler")
		}
	}()
	query.MustRegister[testProfileQuery, testProfileResult](bus, nil)
}
