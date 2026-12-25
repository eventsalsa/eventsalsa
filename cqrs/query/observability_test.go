package query_test

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/query"
)

func TestObservabilityMiddleware(t *testing.T) {
	t.Parallel()

	type lookupQ struct{}

	for _, tc := range []struct {
		name    string
		opts    []query.ObservabilityOption
		wantErr error
	}{
		{
			name:    "nil option",
			opts:    []query.ObservabilityOption{nil},
			wantErr: cqrs.ErrNilOption,
		},
		{
			name:    "nil ID generator",
			opts:    []query.ObservabilityOption{query.WithIDGenerator(nil)},
			wantErr: cqrs.ErrNilIDGenerator,
		},
		{
			name: "nil ID generator followed by valid option",
			opts: []query.ObservabilityOption{
				query.WithIDGenerator(nil),
				query.WithIDGenerator(func() string { return "valid-trace" }),
			},
			wantErr: cqrs.ErrNilIDGenerator,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mw, err := query.ObservabilityMiddleware(tc.opts...)
			if mw != nil || !errors.Is(err, tc.wantErr) {
				t.Fatalf("ObservabilityMiddleware = (%v, %v), want (nil, %v)", mw, err, tc.wantErr)
			}
		})
	}

	for _, badID := range []string{"", "   \t"} {
		t.Run("rejects empty or whitespace ID "+badID, func(t *testing.T) {
			t.Parallel()
			mw, err := query.ObservabilityMiddleware(query.WithIDGenerator(func() string {
				return badID
			}))
			if err != nil {
				t.Fatalf("ObservabilityMiddleware: %v", err)
			}
			bus, err := query.NewBus(query.WithMiddleware(mw))
			if err != nil {
				t.Fatalf("NewBus: %v", err)
			}
			called := false
			query.MustRegister(bus, query.Func[lookupQ, cqrs.Observability](
				func(ctx context.Context, _ lookupQ) (cqrs.Observability, error) {
					called = true
					obs, _ := cqrs.ObservabilityFromContext(ctx)
					return obs, nil
				},
			))
			if _, execErr := query.Execute[cqrs.Observability](context.Background(), bus, lookupQ{}); !errors.Is(execErr, cqrs.ErrEmptyID) {
				t.Fatalf("Execute err = %v, want %v", execErr, cqrs.ErrEmptyID)
			}
			if called {
				t.Fatal("handler must not run when ID generator returns empty/whitespace ID")
			}
		})
	}

	t.Run("mints TraceID when absent and preserves existing causal fields", func(t *testing.T) {
		t.Parallel()

		calls := 0
		obsMW, err := query.ObservabilityMiddleware(
			query.WithIDGenerator(func() string {
				calls++
				return "custom-trace"
			}),
		)
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}
		bus, err := query.NewBus(
			query.WithMiddleware(obsMW),
		)
		if err != nil {
			t.Fatalf("NewBus: %v", err)
		}

		query.MustRegister(bus, query.Func[lookupQ, cqrs.Observability](
			func(ctx context.Context, _ lookupQ) (cqrs.Observability, error) {
				obs, _ := cqrs.ObservabilityFromContext(ctx)
				return obs, nil
			},
		))

		// Custom generator invoked when TraceID is unset without fabricating CommandID
		gotCustom, execErr := query.Execute[cqrs.Observability](context.Background(), bus, lookupQ{})
		if execErr != nil {
			t.Fatalf("Execute custom: %v", execErr)
		}
		if gotCustom.TraceID != "custom-trace" || gotCustom.CommandID != "" || gotCustom.CausationID != "" {
			t.Fatalf("unexpected minted observability: %+v", gotCustom)
		}

		// Existing TraceID, CommandID, and CausationID are preserved untouched without calling generator
		seedCtx := cqrs.WithObservability(context.Background(), cqrs.Observability{
			TraceID:     "incoming-trace",
			CommandID:   "cmd-9",
			CausationID: "cmd-8",
		})
		preserved, execErr := query.Execute[cqrs.Observability](seedCtx, bus, lookupQ{})
		if execErr != nil {
			t.Fatalf("Execute preserved: %v", execErr)
		}
		if preserved.TraceID != "incoming-trace" || preserved.CommandID != "cmd-9" || preserved.CausationID != "cmd-8" {
			t.Fatalf("existing observability mutated: %+v", preserved)
		}
		if calls != 1 {
			t.Fatalf("expected generator called once, got %d", calls)
		}
	})
}
