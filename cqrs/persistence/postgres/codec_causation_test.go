package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

func TestFuncAndEventMapCodec(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	var emptyCodec postgres.FuncEventCodec[any]
	if _, err := emptyCodec.Encode(ctx, nil, "Order", "1", []any{orderAdded{Delta: 1}}); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("empty Encode err = %v, want ErrNilCodec", err)
	}
	if _, err := emptyCodec.Decode(ctx, nil, []store.PersistedEvent{{}}); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("empty Decode err = %v, want ErrNilCodec", err)
	}

	encodeOnly := postgres.FuncEventCodec[any]{
		EncodeFunc: jsonAccountCodec().Encode,
	}
	if _, err := encodeOnly.Decode(ctx, nil, []store.PersistedEvent{{}}); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("encodeOnly Decode err = %v, want ErrNilCodec", err)
	}
	decodeOnly := postgres.FuncEventCodec[any]{
		DecodeFunc: jsonAccountCodec().Decode,
	}
	if _, err := decodeOnly.Encode(ctx, nil, "Order", "1", []any{orderAdded{Delta: 1}}); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("decodeOnly Encode err = %v, want ErrNilCodec", err)
	}

	// FuncEventCodec forwards explicit DBTX (such as pgx.Tx) to batch callbacks.
	liveTx := &spyTx{db: &spyDB{}, id: 7}
	var encDB, decDB postgres.DBTX
	txForwardCodec := postgres.FuncEventCodec[any]{
		EncodeFunc: func(c context.Context, db postgres.DBTX, st, id string, evs []any) ([]store.Event, error) {
			encDB = db
			return jsonAccountCodec().Encode(c, db, st, id, evs)
		},
		DecodeFunc: func(c context.Context, db postgres.DBTX, pes []store.PersistedEvent) ([]any, error) {
			decDB = db
			return jsonAccountCodec().Decode(c, db, pes)
		},
	}
	if _, err := txForwardCodec.Encode(ctx, liveTx, "Order", "ord-tx", []any{orderAdded{Delta: 1}}); err != nil {
		t.Fatalf("txForwardCodec.Encode: %v", err)
	}
	if _, err := txForwardCodec.Decode(ctx, liveTx, []store.PersistedEvent{{Payload: []byte(`{"delta":1}`)}}); err != nil {
		t.Fatalf("txForwardCodec.Decode: %v", err)
	}
	if encDB != pgx.Tx(liveTx) || decDB != pgx.Tx(liveTx) {
		t.Fatalf("DBTX forwarding = (%v, %v), want liveTx %v", encDB, decDB, liveTx)
	}

	if _, err := postgres.NewEventMapCodec[any](nil, func(store.PersistedEvent) (any, error) { return nil, nil }); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("NewEventMapCodec(nil marshal) err = %v, want ErrNilCodec", err)
	}
	if _, err := postgres.NewEventMapCodec[any](func(any) (string, int, []byte, error) { return "", 0, nil, nil }, nil); !errors.Is(err, postgres.ErrNilCodec) {
		t.Fatalf("NewEventMapCodec(nil unmarshal) err = %v, want ErrNilCodec", err)
	}

	marshalErr := errors.New("marshal boom")
	unmarshalErr := errors.New("unmarshal boom")
	codec, err := postgres.NewEventMapCodec(
		func(e any) (string, int, []byte, error) {
			ev, ok := e.(orderAdded)
			if !ok {
				return "", 0, nil, marshalErr
			}
			b, mErr := json.Marshal(ev)
			return "OrderAdded", 2, b, mErr
		},
		func(pe store.PersistedEvent) (any, error) {
			var ev orderAdded
			if uErr := json.Unmarshal(pe.Payload, &ev); uErr != nil {
				return nil, unmarshalErr
			}
			return ev, nil
		},
	)
	if err != nil {
		t.Fatalf("NewEventMapCodec: %v", err)
	}

	encoded, err := codec.Encode(ctx, nil, "Order", "ord-1", []any{orderAdded{Delta: 42}, orderAdded{Delta: 8}})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if len(encoded) != 2 || encoded[0].StreamType != "Order" || encoded[0].StreamID != "ord-1" ||
		encoded[0].EventType != "OrderAdded" || encoded[0].EventVersion != 2 {
		t.Fatalf("unexpected encoded metadata: %+v", encoded)
	}
	if _, err := codec.Encode(ctx, nil, "Order", "ord-1", []any{"bad-type"}); !errors.Is(err, marshalErr) {
		t.Fatalf("expected marshalErr, got: %v", err)
	}

	decoded, err := codec.Decode(ctx, nil, []store.PersistedEvent{{Payload: encoded[0].Payload}, {Payload: encoded[1].Payload}})
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !slices.Equal(decoded, []any{orderAdded{Delta: 42}, orderAdded{Delta: 8}}) {
		t.Fatalf("decoded = %#v, want [Delta:42, Delta:8]", decoded)
	}
	if _, err := codec.Decode(ctx, nil, []store.PersistedEvent{{Payload: []byte(`{invalid`)}}); !errors.Is(err, unmarshalErr) {
		t.Fatalf("expected unmarshalErr, got: %v", err)
	}

	// Concrete generic event type E != any works identically.
	typedCodec, err := postgres.NewEventMapCodec(
		func(e any) (string, int, []byte, error) {
			b, mErr := json.Marshal(e)
			return "OrderAdded", 1, b, mErr
		},
		func(pe store.PersistedEvent) (orderAdded, error) {
			var ev orderAdded
			uErr := json.Unmarshal(pe.Payload, &ev)
			return ev, uErr
		},
	)
	if err != nil {
		t.Fatalf("NewEventMapCodec[orderAdded]: %v", err)
	}
	encTyped, err := typedCodec.Encode(ctx, nil, "Order", "ord-typed", []orderAdded{{Delta: 99}})
	if err != nil {
		t.Fatalf("typedCodec.Encode: %v", err)
	}
	decTyped, err := typedCodec.Decode(ctx, nil, []store.PersistedEvent{{Payload: encTyped[0].Payload}})
	if err != nil || len(decTyped) != 1 || decTyped[0].Delta != 99 {
		t.Fatalf("typedCodec.Decode = (%+v, %v), want Delta=99", decTyped, err)
	}
}

func TestContextWithEventCausation(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()

	// Normal persisted event sets TraceID from pe and CausationID = pe.EventID while clearing CommandID.
	parent := cqrs.WithObservability(context.Background(), cqrs.Observability{
		TraceID:     "outer-trace",
		CommandID:   "stale-cmd",
		CausationID: "stale-cause",
	})
	child, err := postgres.ContextWithEventCausation(parent, store.PersistedEvent{
		EventID:     eventID,
		TraceID:     store.NullString{String: "ev-trace", Valid: true},
		CausationID: store.NullString{String: "upstream-cause", Valid: true},
	})
	if err != nil {
		t.Fatalf("ContextWithEventCausation: %v", err)
	}
	obs, ok := cqrs.ObservabilityFromContext(child)
	if !ok || obs.TraceID != "ev-trace" || obs.CausationID != eventID.String() || obs.CommandID != "" {
		t.Fatalf("unexpected child obs = %+v", obs)
	}

	// command.ObservabilityMiddleware promotes pe.EventID directly onto downstream CausationID.
	var seen cqrs.Observability
	obsMW, err := command.ObservabilityMiddleware(
		command.WithIDGenerator(func() string { return "downstream-cmd-id" }),
	)
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	bus, err := command.NewBus(command.WithMiddleware(obsMW))
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[string](func(ctx context.Context, _ string) error {
		seen, _ = cqrs.ObservabilityFromContext(ctx)
		return nil
	}))
	if dispatchErr := bus.Dispatch(child, "go"); dispatchErr != nil {
		t.Fatalf("Dispatch: %v", dispatchErr)
	}
	if seen.TraceID != "ev-trace" || seen.CausationID != eventID.String() || seen.CommandID != "downstream-cmd-id" {
		t.Fatalf("downstream obs = %+v, want trace=ev-trace causation=%s cmd=downstream-cmd-id", seen, eventID.String())
	}

	// Empty/invalid pe.TraceID preserves outer trace while still requiring pe.EventID.
	preserved, err := postgres.ContextWithEventCausation(
		cqrs.WithTraceID(context.Background(), "kept-trace"),
		store.PersistedEvent{
			EventID: eventID,
			TraceID: store.NullString{String: "", Valid: true},
		},
	)
	if err != nil {
		t.Fatalf("ContextWithEventCausation preserved trace: %v", err)
	}
	pObs, _ := cqrs.ObservabilityFromContext(preserved)
	if pObs.TraceID != "kept-trace" || pObs.CausationID != eventID.String() {
		t.Fatalf("preserved obs = %+v, want trace=kept-trace causation=%s", pObs, eventID.String())
	}

	// Nil EventID is rejected loudly even when pe.CausationID is set.
	if _, err := postgres.ContextWithEventCausation(parent, store.PersistedEvent{
		CausationID: store.NullString{String: "parent-ev", Valid: true},
	}); !errors.Is(err, postgres.ErrNilEventID) {
		t.Fatalf("nil EventID with CausationID err = %v, want %v", err, postgres.ErrNilEventID)
	}
	if _, err := postgres.ContextWithEventCausation(parent, store.PersistedEvent{}); !errors.Is(err, postgres.ErrNilEventID) {
		t.Fatalf("zero PersistedEvent err = %v, want %v", err, postgres.ErrNilEventID)
	}

	// Nil ctx is rejected loudly.
	if _, err := postgres.ContextWithEventCausation(nil, store.PersistedEvent{EventID: eventID}); !errors.Is(err, persistence.ErrNilContext) { //nolint:staticcheck // SA1012: testing nil ctx rejection
		t.Fatalf("nil ctx err = %v, want %v", err, persistence.ErrNilContext)
	}
}
