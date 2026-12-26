package codec

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eventsalsa.dev/store"
	v1 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v1"
	v2 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v2"
)

func TestCustomCodec_RoundTripAndValidation(t *testing.T) {
	t.Parallel()

	if _, err := NewCodec(CustomCodecs[string]{}); err == nil {
		t.Fatal("NewCodec expected error for nil callbacks")
	}

	makeFieldCodec := func() CustomCodecs[string] {
		return CustomCodecs[string]{
			UserRegisteredV1Email: FieldCodec[string, v1.UserRegistered, string]{
				Encode: func(_ context.Context, prefix, _, _ string, _ v1.UserRegistered, val string) (json.RawMessage, error) {
					return json.Marshal(prefix + val)
				},
				Decode: func(_ context.Context, prefix string, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
					var s string
					if err := json.Unmarshal(raw, &s); err != nil {
						return "", err
					}
					return strings.TrimPrefix(s, prefix), nil
				},
			},
			UserRegisteredV2Email: FieldCodec[string, v2.UserRegistered, string]{
				Encode: func(_ context.Context, prefix, _, _ string, _ v2.UserRegistered, val string) (json.RawMessage, error) {
					return json.Marshal(prefix + val)
				},
				Decode: func(_ context.Context, prefix string, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
					var s string
					if err := json.Unmarshal(raw, &s); err != nil {
						return "", err
					}
					return strings.TrimPrefix(s, prefix), nil
				},
			},
		}
	}

	c, err := NewCodec(makeFieldCodec())
	if err != nil {
		t.Fatalf("NewCodec() failed: %v", err)
	}

	ctx := t.Context()
	if _, err := c.Encode(ctx, "enc:", "User", "u-1", v1.UserRegistered{Email: "a@example.com"}, WithTraceID(" ")); !errors.Is(
		err, store.ErrEmptyTraceID,
	) {
		t.Fatalf("Encode blank trace ID err = %v, want store.ErrEmptyTraceID", err)
	}
	if _, err := c.Encode(ctx, "enc:", "User", "u-1", v1.UserRegistered{Email: "a@example.com"}, WithCausationID("")); !errors.Is(
		err, store.ErrEmptyCausationID,
	) {
		t.Fatalf("Encode blank causation ID err = %v, want store.ErrEmptyCausationID", err)
	}

	encoded, err := c.Encode(ctx, "enc:", "User", "u-1", v1.UserRegistered{
		Email: "alice@example.com",
		Name:  "Alice",
	}, WithTraceID("tr-1"), WithCausationID("cmd-1"))
	if err != nil {
		t.Fatalf("Encode v1 failed: %v", err)
	}
	if !strings.Contains(string(encoded.Payload), `"enc:alice@example.com"`) {
		t.Fatalf("expected encoded email prefix, got %s", encoded.Payload)
	}

	pe := store.PersistedEvent{
		EventType:    encoded.EventType,
		EventVersion: encoded.EventVersion,
		Payload:      encoded.Payload,
	}
	decoded, err := DecodeAs[v1.UserRegistered](ctx, c, "enc:", pe)
	if err != nil {
		t.Fatalf("DecodeAs v1 failed: %v", err)
	}
	if decoded.Email != "alice@example.com" || decoded.Name != "Alice" {
		t.Fatalf("unexpected decoded v1 event: %+v", decoded)
	}
}
