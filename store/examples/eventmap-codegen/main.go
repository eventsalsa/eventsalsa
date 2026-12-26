package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"
	"uuid"

	"eventsalsa.dev/store"
	v1 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v1"
	v2 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v2"
	"eventsalsa.dev/store/examples/eventmap-codegen/infra/codec"
	"eventsalsa.dev/store/examples/eventmap-codegen/infra/persistence"
)

type emailVault struct {
	prefix string
}

func (v emailVault) encodeEmail(raw string) (json.RawMessage, error) {
	return json.Marshal(v.prefix + raw)
}

func (v emailVault) decodeEmail(encoded json.RawMessage) (string, error) {
	var token string
	if err := json.Unmarshal(encoded, &token); err != nil {
		return "", err
	}
	return strings.TrimPrefix(token, v.prefix), nil
}

func newUpcastingDecoder() (*persistence.Decoder, error) {
	return persistence.NewDecoder(persistence.Upcasters{
		UserRegisteredV1ToV2: func(ev v1.UserRegistered) (v2.UserRegistered, error) {
			return v2.UserRegistered{
				Email:        ev.Email,
				Name:         ev.Name,
				Country:      "UNKNOWN",
				RegisteredAt: 0,
			}, nil
		},
	})
}

func newEmailCodec() (*codec.Codec[emailVault], error) {
	return codec.NewCodec(codec.CustomCodecs[emailVault]{
		UserRegisteredV1Email: codec.FieldCodec[emailVault, v1.UserRegistered, string]{
			Encode: func(_ context.Context, v emailVault, _, _ string, _ v1.UserRegistered, val string) (json.RawMessage, error) {
				return v.encodeEmail(val)
			},
			Decode: func(_ context.Context, v emailVault, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				return v.decodeEmail(raw)
			},
		},
		UserRegisteredV2Email: codec.FieldCodec[emailVault, v2.UserRegistered, string]{
			Encode: func(_ context.Context, v emailVault, _, _ string, _ v2.UserRegistered, val string) (json.RawMessage, error) {
				return v.encodeEmail(val)
			},
			Decode: func(_ context.Context, v emailVault, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				return v.decodeEmail(raw)
			},
		},
	})
}

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, out io.Writer) error {
	_, _ = fmt.Fprintln(out, "Event Mapping Code Generation Example")
	_, _ = fmt.Fprintln(out, "=====================================")

	userID := uuid.New().String()

	esEvents, err := demoToESEventsAndMarshal(userID, out)
	if err != nil {
		return err
	}

	if causalErr := demoBlankCausalIDValidation(userID, out); causalErr != nil {
		return causalErr
	}

	persisted := toPersistedSlice(esEvents)

	if helperErr := demoFromESEventAsAndHelpers(persisted, out); helperErr != nil {
		return helperErr
	}

	decoder, err := demoUpcastDecoder(persisted, out)
	if err != nil {
		return err
	}

	if err := demoCustomFieldCodec(ctx, userID, out); err != nil {
		return err
	}

	return demoProjection(ctx, decoder, persisted, out)
}

func demoToESEventsAndMarshal(userID string, out io.Writer) ([]store.Event, error) {
	_, _ = fmt.Fprintln(out, "\n--- 1. ToESEvents and MarshalEvent ---")

	domainEvents := []any{
		v1.UserRegistered{
			Email: "alice@example.com",
			Name:  "Alice Smith",
		},
		v1.UserEmailChanged{
			OldEmail: "alice@example.com",
			NewEmail: "alice.smith@example.com",
		},
		v2.UserRegistered{
			Email:        "bob@example.com",
			Name:         "Bob Johnson",
			Country:      "USA",
			RegisteredAt: 1704067200,
		},
	}

	esEvents, err := persistence.ToESEvents(
		"User",
		userID,
		domainEvents,
		persistence.WithTraceID("trace-123"),
		persistence.WithCausationID("cmd-456"),
	)
	if err != nil {
		return nil, fmt.Errorf("convert domain events: %w", err)
	}

	evType, evVer, payload, err := persistence.MarshalEvent(v2.UserRegistered{
		Email:        "carol@example.com",
		Name:         "Carol Lee",
		Country:      "Canada",
		RegisteredAt: 1704153600,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal event: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Converted %d events via ToESEvents\n", len(esEvents))
	_, _ = fmt.Fprintf(out, "MarshalEvent: %s v%d payload=%s\n", evType, evVer, payload)
	return esEvents, nil
}

func demoBlankCausalIDValidation(userID string, out io.Writer) error {
	_, _ = fmt.Fprintln(out, "\n--- 2. Blank Causal ID Validation ---")

	_, traceErr := persistence.ToUserEmailChangedV1(
		"User",
		userID,
		v1.UserEmailChanged{OldEmail: "a@example.com", NewEmail: "b@example.com"},
		persistence.WithTraceID("   "),
	)
	if !errors.Is(traceErr, store.ErrEmptyTraceID) {
		return fmt.Errorf("expected store.ErrEmptyTraceID, got: %w", traceErr)
	}

	_, causeErr := persistence.ToUserEmailChangedV1(
		"User",
		userID,
		v1.UserEmailChanged{OldEmail: "a@example.com", NewEmail: "b@example.com"},
		persistence.WithCausationID(""),
	)
	if !errors.Is(causeErr, store.ErrEmptyCausationID) {
		return fmt.Errorf("expected store.ErrEmptyCausationID, got: %w", causeErr)
	}

	_, _ = fmt.Fprintf(out, "Rejected blank TraceID (%v) and CausationID (%v)\n", traceErr, causeErr)
	return nil
}

func demoFromESEventAsAndHelpers(persisted []store.PersistedEvent, out io.Writer) error {
	_, _ = fmt.Fprintln(out, "\n--- 3. FromESEventAs[T] and Versioned Helpers ---")

	emailChanged, err := persistence.FromESEventAs[v1.UserEmailChanged](persisted[1])
	if err != nil {
		return fmt.Errorf("FromESEventAs[v1.UserEmailChanged]: %w", err)
	}
	v2Reg, err := persistence.FromUserRegisteredV2(persisted[2])
	if err != nil {
		return fmt.Errorf("FromUserRegisteredV2: %w", err)
	}

	_, _ = fmt.Fprintf(out, "FromESEventAs[v1.UserEmailChanged]: %s -> %s\n", emailChanged.OldEmail, emailChanged.NewEmail)
	_, _ = fmt.Fprintf(out, "FromUserRegisteredV2: %s (%s)\n", v2Reg.Name, v2Reg.Country)
	return nil
}

func demoUpcastDecoder(persisted []store.PersistedEvent, out io.Writer) (*persistence.Decoder, error) {
	_, _ = fmt.Fprintln(out, "\n--- 4. -upcast: Upcasters / NewDecoder / DecodeWith ---")

	if _, err := persistence.FromESEvent(persisted[0]); err == nil {
		return nil, errors.New("expected FromESEvent to fail closed on upcasted UserRegistered v1")
	}

	decoder, err := newUpcastingDecoder()
	if err != nil {
		return nil, fmt.Errorf("create upcasting decoder: %w", err)
	}

	upcasted, err := persistence.DecodeWith[v2.UserRegistered](decoder, persisted[0])
	if err != nil {
		return nil, fmt.Errorf("DecodeWith[v2.UserRegistered]: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Upcasted UserRegistered v1 -> v2: %s (%s) country=%s\n",
		upcasted.Name, upcasted.Email, upcasted.Country)
	return decoder, nil
}

func demoCustomFieldCodec(ctx context.Context, userID string, out io.Writer) error {
	_, _ = fmt.Fprintln(out, "\n--- 5. -custom: FieldCodec / NewCodec[D] / DecodeAs ---")

	c, err := newEmailCodec()
	if err != nil {
		return fmt.Errorf("create email codec: %w", err)
	}

	vault := emailVault{prefix: "vault:"}
	orig := v2.UserRegistered{
		Email:        "dave@example.com",
		Name:         "Dave Wilson",
		Country:      "Canada",
		RegisteredAt: 1704067200,
	}

	esEvent, err := c.Encode(ctx, vault, "User", userID, orig, codec.WithTraceID("trace-custom"))
	if err != nil {
		return fmt.Errorf("encode with custom codec: %w", err)
	}

	pe := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		Payload:        esEvent.Payload,
		Metadata:       esEvent.Metadata,
		TraceID:        esEvent.TraceID,
		CausationID:    esEvent.CausationID,
		GlobalPosition: 10,
		StreamVersion:  1,
		EventVersion:   esEvent.EventVersion,
		EventID:        esEvent.EventID,
	}

	decoded, err := codec.DecodeAs[v2.UserRegistered](ctx, c, vault, pe)
	if err != nil {
		return fmt.Errorf("decode with custom codec: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Wire payload: %s\n", esEvent.Payload)
	_, _ = fmt.Fprintf(out, "Decoded email: %s\n", decoded.Email)
	return nil
}

func demoProjection(
	ctx context.Context,
	decoder *persistence.Decoder,
	persisted []store.PersistedEvent,
	out io.Writer,
) error {
	_, _ = fmt.Fprintln(out, "\n--- 6. Projection Handler with Upcasting Decoder ---")

	projection := NewUserProjection(decoder, out)
	for i := range persisted {
		if err := projection.Handle(ctx, nil, persisted[i]); err != nil {
			return fmt.Errorf("projection %s handle event %d: %w", projection.Name(), i, err)
		}
	}

	_, _ = fmt.Fprintf(out, "Projection stats: %s\n", projection.Stats())
	return nil
}

func toPersistedSlice(events []store.Event) []store.PersistedEvent {
	now := time.Now()
	persisted := make([]store.PersistedEvent, len(events))
	for i := range events {
		ev := &events[i]
		persisted[i] = store.PersistedEvent{
			CreatedAt:      now,
			StreamType:     ev.StreamType,
			EventType:      ev.EventType,
			StreamID:       ev.StreamID,
			Payload:        ev.Payload,
			Metadata:       ev.Metadata,
			TraceID:        ev.TraceID,
			CausationID:    ev.CausationID,
			GlobalPosition: int64(i + 1),
			StreamVersion:  int64(i + 1),
			EventVersion:   ev.EventVersion,
			EventID:        ev.EventID,
		}
	}
	return persisted
}
