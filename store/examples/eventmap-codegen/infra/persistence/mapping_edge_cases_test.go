package persistence

import (
	"errors"
	"io"
	"strings"
	"testing"

	"eventsalsa.dev/store"
	v1 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v1"
	v2 "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events/v2"
)

func TestEventMap_UnknownEventsTypedNilAndInterfaceMismatch(t *testing.T) {
	t.Parallel()

	if _, err := EventTypeOf(struct{}{}); !errors.Is(err, store.ErrUnknownEvent) {
		t.Fatalf("EventTypeOf unknown err = %v, want store.ErrUnknownEvent", err)
	}
	if _, err := FromESEvent(store.PersistedEvent{EventType: "Missing", EventVersion: 1}); !errors.Is(
		err, store.ErrUnknownEvent,
	) {
		t.Fatalf("FromESEvent unknown type err = %v, want store.ErrUnknownEvent", err)
	}
	if _, err := FromESEvent(store.PersistedEvent{EventType: "UserRegistered", EventVersion: 99}); !errors.Is(
		err, store.ErrUnknownEvent,
	) {
		t.Fatalf("FromESEvent unknown version err = %v, want store.ErrUnknownEvent", err)
	}

	var nilPtr *v1.UserDeleted
	if _, _, _, err := MarshalEvent(nilPtr); err == nil {
		t.Fatal("expected error marshaling typed nil pointer")
	}
	if _, err := ToESEvents("User", "u-1", []*v1.UserDeleted{nilPtr}); err == nil {
		t.Fatal("expected error in ToESEvents for typed nil pointer")
	}

	pe := store.PersistedEvent{EventType: "UserDeleted", EventVersion: 1, Payload: []byte(`{}`)}
	_, asErr := FromESEventAs[io.Reader](pe)
	if asErr == nil || !strings.Contains(asErr.Error(), "io.Reader") {
		t.Fatalf("FromESEventAs[io.Reader] err = %v, want error naming io.Reader", asErr)
	}
}

func TestEventMap_BlankCausalIDsAndUpcastDecoder(t *testing.T) {
	t.Parallel()

	if _, err := ToUserDeletedV1("User", "u-1", v1.UserDeleted{Reason: "test"}, WithTraceID("   ")); !errors.Is(
		err, store.ErrEmptyTraceID,
	) {
		t.Fatalf("WithTraceID blank err = %v, want store.ErrEmptyTraceID", err)
	}
	if _, err := ToUserDeletedV1("User", "u-1", v1.UserDeleted{Reason: "test"}, WithCausationID("")); !errors.Is(
		err, store.ErrEmptyCausationID,
	) {
		t.Fatalf("WithCausationID blank err = %v, want store.ErrEmptyCausationID", err)
	}

	if _, err := NewDecoder(Upcasters{}); err == nil {
		t.Fatal("NewDecoder expected error for nil upcaster callback")
	}

	dec, err := NewDecoder(Upcasters{
		UserRegisteredV1ToV2: func(ev v1.UserRegistered) (v2.UserRegistered, error) {
			return v2.UserRegistered{
				Email:        ev.Email,
				Name:         ev.Name,
				Country:      "UNKNOWN",
				RegisteredAt: 42,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewDecoder() failed: %v", err)
	}

	v1PE := store.PersistedEvent{
		EventType:    "UserRegistered",
		EventVersion: 1,
		Payload:      []byte(`{"email":"a@example.com","name":"Alice"}`),
	}
	if _, err := FromESEvent(v1PE); err == nil {
		t.Fatal("expected FromESEvent to fail closed for upcasted UserRegistered v1")
	}
	if _, err := FromUserRegisteredV1(v1PE); err == nil {
		t.Fatal("expected FromUserRegisteredV1 to fail closed for upcasted UserRegistered v1")
	}

	got, err := DecodeWith[v2.UserRegistered](dec, v1PE)
	if err != nil {
		t.Fatalf("DecodeWith[v2.UserRegistered] failed: %v", err)
	}
	if got.Email != "a@example.com" || got.Name != "Alice" || got.Country != "UNKNOWN" || got.RegisteredAt != 42 {
		t.Fatalf("unexpected upcasted event: %+v", got)
	}
}
