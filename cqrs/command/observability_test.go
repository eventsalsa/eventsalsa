package command_test

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
)

func TestObservabilityMiddleware(t *testing.T) {
	t.Parallel()

	type parentCmd struct{}
	type childCmd struct{}

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(obsMW),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	var parentObs, childObs, siblingObs cqrs.Observability

	if regErr := command.Register(bus, command.Func[childCmd](func(ctx context.Context, _ childCmd) error {
		obs, ok := cqrs.ObservabilityFromContext(ctx)
		if !ok {
			return errors.New("missing observability on child")
		}
		if childObs.CommandID == "" {
			childObs = obs
		} else {
			siblingObs = obs
		}
		return nil
	})); regErr != nil {
		t.Fatalf("Register child: %v", regErr)
	}

	if regErr := command.Register(bus, command.Func[parentCmd](func(ctx context.Context, _ parentCmd) error {
		obs, ok := cqrs.ObservabilityFromContext(ctx)
		if !ok {
			return errors.New("missing observability on parent")
		}
		parentObs = obs
		if dErr := bus.Dispatch(ctx, childCmd{}); dErr != nil {
			return dErr
		}
		return bus.Dispatch(ctx, childCmd{})
	})); regErr != nil {
		t.Fatalf("Register parent: %v", regErr)
	}

	seedCtx := cqrs.WithTraceID(context.Background(), "incoming-trace")
	if dErr := bus.Dispatch(seedCtx, parentCmd{}); dErr != nil {
		t.Fatalf("Dispatch parent: %v", dErr)
	}

	if parentObs.TraceID != "incoming-trace" || parentObs.CommandID == "" || parentObs.CausationID != "" {
		t.Fatalf("unexpected parent observability: %+v", parentObs)
	}
	if childObs.TraceID != "incoming-trace" ||
		childObs.CausationID != parentObs.CommandID ||
		childObs.CommandID == "" ||
		childObs.CommandID == parentObs.CommandID {
		t.Fatalf("unexpected child observability: %+v (parent=%+v)", childObs, parentObs)
	}
	if siblingObs.CausationID != parentObs.CommandID || siblingObs.CommandID == childObs.CommandID {
		t.Fatalf("expected sibling child to keep parent as cause with fresh CommandID: %+v", siblingObs)
	}
}

func TestObservabilityMiddleware_StrictOptionsAndIDGenerator(t *testing.T) {
	t.Parallel()

	type ping struct{}

	for _, tc := range []struct {
		name    string
		opts    []command.ObservabilityOption
		wantErr error
	}{
		{
			name:    "nil option",
			opts:    []command.ObservabilityOption{nil},
			wantErr: cqrs.ErrNilOption,
		},
		{
			name:    "nil ID generator",
			opts:    []command.ObservabilityOption{command.WithIDGenerator(nil)},
			wantErr: cqrs.ErrNilIDGenerator,
		},
		{
			name: "nil ID generator followed by valid option",
			opts: []command.ObservabilityOption{
				command.WithIDGenerator(nil),
				command.WithIDGenerator(func() string { return "valid-id" }),
			},
			wantErr: cqrs.ErrNilIDGenerator,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mw, err := command.ObservabilityMiddleware(tc.opts...)
			if mw != nil || !errors.Is(err, tc.wantErr) {
				t.Fatalf("ObservabilityMiddleware = (%v, %v), want (nil, %v)", mw, err, tc.wantErr)
			}
		})
	}

	for _, badID := range []string{"", "   \t"} {
		t.Run("rejects empty or whitespace ID "+badID, func(t *testing.T) {
			t.Parallel()
			mw, err := command.ObservabilityMiddleware(command.WithIDGenerator(func() string {
				return badID
			}))
			if err != nil {
				t.Fatalf("ObservabilityMiddleware: %v", err)
			}
			called := false
			h, err := command.Wrap(command.Func[ping](func(context.Context, ping) error {
				called = true
				return nil
			}), mw)
			if err != nil {
				t.Fatalf("Wrap: %v", err)
			}
			if handleErr := h.Handle(context.Background(), ping{}); !errors.Is(handleErr, cqrs.ErrEmptyID) {
				t.Fatalf("Handle err = %v, want %v", handleErr, cqrs.ErrEmptyID)
			}
			if called {
				t.Fatal("handler must not run when ID generator returns empty/whitespace ID")
			}
		})
	}

	t.Run("custom generator and seeded causation", func(t *testing.T) {
		t.Parallel()
		seq := 0
		mw, err := command.ObservabilityMiddleware(command.WithIDGenerator(func() string {
			seq++
			if seq == 1 {
				return "id-gen-trace"
			}
			return "id-gen-cmd"
		}))
		if err != nil {
			t.Fatalf("ObservabilityMiddleware: %v", err)
		}

		var got cqrs.Observability
		h, err := command.Wrap(command.Func[ping](func(ctx context.Context, _ ping) error {
			got, _ = cqrs.ObservabilityFromContext(ctx)
			return nil
		}), mw)
		if err != nil {
			t.Fatalf("Wrap: %v", err)
		}
		if handleErr := h.Handle(context.Background(), ping{}); handleErr != nil {
			t.Fatalf("Handle: %v", handleErr)
		}
		if got.TraceID != "id-gen-trace" || got.CommandID != "id-gen-cmd" {
			t.Fatalf("unexpected observability: %+v", got)
		}

		// Pre-seeded CausationID and TraceID are preserved when parent CommandID is absent.
		seedCause := cqrs.WithObservability(context.Background(), cqrs.Observability{
			TraceID:     "seeded-trace",
			CausationID: "external-cause-99",
		})
		if handleErr := h.Handle(seedCause, ping{}); handleErr != nil {
			t.Fatalf("Handle with seeded causation: %v", handleErr)
		}
		if got.CausationID != "external-cause-99" || got.TraceID != "seeded-trace" || got.CommandID == "" {
			t.Fatalf("unexpected seeded causation observability: %+v", got)
		}
	})
}
