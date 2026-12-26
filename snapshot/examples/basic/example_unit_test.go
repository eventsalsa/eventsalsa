package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
)

func TestLoadSnapshotMigrationSQL(t *testing.T) {
	sql, err := loadSnapshotMigrationSQL()
	if err != nil {
		t.Fatalf("loadSnapshotMigrationSQL() error = %v", err)
	}
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS snapshots (",
		"PRIMARY KEY (stream_type, stream_id, schema_version)",
		"CHECK (stream_version > 0)",
		"CHECK (schema_version > 0)",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("embedded snapshot SQL missing %q:\n%s", want, sql)
		}
	}
}

func TestDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if got := databaseURL(); got != defaultDatabaseURL {
		t.Errorf("empty DATABASE_URL: got %q, want %q", got, defaultDatabaseURL)
	}

	t.Setenv("DATABASE_URL", "   ")
	if got := databaseURL(); got != defaultDatabaseURL {
		t.Errorf("blank DATABASE_URL: got %q, want %q", got, defaultDatabaseURL)
	}

	want := "postgres://alice:secret@db.internal:5432/app?sslmode=require"
	t.Setenv("DATABASE_URL", want)
	if got := databaseURL(); got != want {
		t.Errorf("set DATABASE_URL: got %q, want %q", got, want)
	}
}

func TestApplyUserEvent(t *testing.T) {
	u := &User{ID: "u-1"}

	createdPayload, err := json.Marshal(UserCreated{Name: "Alice", Email: "alice@example.com"})
	if err != nil {
		t.Fatalf("marshal UserCreated: %v", err)
	}
	u, err = applyUserEvent(u, &store.PersistedEvent{
		EventType:     "UserCreated",
		EventVersion:  1,
		StreamVersion: 1,
		Payload:       createdPayload,
	})
	if err != nil {
		t.Fatalf("apply UserCreated: %v", err)
	}
	if u.Name != "Alice" || u.Email != "alice@example.com" || u.Version != 1 {
		t.Fatalf("unexpected state after UserCreated: %+v", u)
	}

	emailPayload, err := json.Marshal(UserEmailChanged{Email: "alice.hq@example.com"})
	if err != nil {
		t.Fatalf("marshal UserEmailChanged: %v", err)
	}
	u, err = applyUserEvent(u, &store.PersistedEvent{
		EventType:     "UserEmailChanged",
		EventVersion:  1,
		StreamVersion: 2,
		Payload:       emailPayload,
	})
	if err != nil {
		t.Fatalf("apply UserEmailChanged: %v", err)
	}
	if u.Email != "alice.hq@example.com" || u.Version != 2 {
		t.Fatalf("unexpected state after UserEmailChanged: %+v", u)
	}

	namePayload, err := json.Marshal(UserNameChanged{Name: "Alice Smith"})
	if err != nil {
		t.Fatalf("marshal UserNameChanged: %v", err)
	}
	u, err = applyUserEvent(u, &store.PersistedEvent{
		EventType:     "UserNameChanged",
		EventVersion:  1,
		StreamVersion: 3,
		Payload:       namePayload,
	})
	if err != nil {
		t.Fatalf("apply UserNameChanged: %v", err)
	}
	if u.Name != "Alice Smith" || u.Version != 3 {
		t.Fatalf("unexpected state after UserNameChanged: %+v", u)
	}
}

func TestApplyUserEvent_UnknownEventType(t *testing.T) {
	u := &User{ID: "u-1"}
	_, err := applyUserEvent(u, &store.PersistedEvent{
		EventType:     "UserDeleted",
		EventVersion:  1,
		StreamVersion: 4,
		Payload:       []byte(`{}`),
	})
	if err == nil {
		t.Fatal("expected error for unknown event type, got nil")
	}
	if !strings.Contains(err.Error(), "UserDeleted") {
		t.Errorf("expected unknown event type in error, got %q", err.Error())
	}
}

func TestApplyUserEvent_InvalidJSON(t *testing.T) {
	for _, eventType := range []string{"UserCreated", "UserEmailChanged", "UserNameChanged"} {
		t.Run(eventType, func(t *testing.T) {
			u := &User{ID: "u-1"}
			_, err := applyUserEvent(u, &store.PersistedEvent{
				EventType:     eventType,
				EventVersion:  1,
				StreamVersion: 1,
				Payload:       []byte(`{invalid`),
			})
			if err == nil {
				t.Fatalf("expected error for invalid JSON on %s, got nil", eventType)
			}
		})
	}
}

func TestUpcastUserV1ToV2(t *testing.T) {
	in := []byte(`{"id":"u-1","name":"Alice","email":"alice@example.com","version":5}`)
	out, err := upcastUserV1ToV2(1, in)
	if err != nil {
		t.Fatalf("upcastUserV1ToV2() error = %v", err)
	}
	var got User
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal upcasted user: %v", err)
	}
	if got.ID != "u-1" || got.Name != "Alice" || got.Email != "alice@example.com" || got.Version != 5 {
		t.Errorf("unexpected preserved fields: %+v", got)
	}
	if got.Tier != "standard" {
		t.Errorf("got tier %q, want %q", got.Tier, "standard")
	}

	if _, err := upcastUserV1ToV2(2, in); err == nil {
		t.Error("expected error when source schema version != 1")
	}
}

func TestHMACMetaTransformer(t *testing.T) {
	key, err := newRandomKey()
	if err != nil {
		t.Fatalf("newRandomKey: %v", err)
	}
	tr := newHMACMetaTransformer(key)
	ctx := context.Background()
	meta := snapshot.PayloadMeta{
		StreamType:    streamTypeUser,
		StreamID:      "u-42",
		StreamVersion: 5,
		SchemaVersion: 1,
	}
	plain := []byte(`{"id":"u-42","name":"Alice"}`)

	sealed, err := tr.Transform(ctx, nil, meta, plain)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}

	restored, err := tr.Restore(ctx, nil, meta, sealed)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !bytes.Equal(restored, plain) {
		t.Fatalf("Restore mismatch: got %q, want %q", restored, plain)
	}

	t.Run("wrong schema version", func(t *testing.T) {
		wrong := meta
		wrong.SchemaVersion = 2
		_, err := tr.Restore(ctx, nil, wrong, sealed)
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Fatalf("got err %v, want ErrCorruptSnapshot", err)
		}
	})

	t.Run("wrong stream ID", func(t *testing.T) {
		wrong := meta
		wrong.StreamID = "u-99"
		_, err := tr.Restore(ctx, nil, wrong, sealed)
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Fatalf("got err %v, want ErrCorruptSnapshot", err)
		}
	})

	t.Run("tampered body", func(t *testing.T) {
		tampered := bytes.Clone(sealed)
		tampered[len(tampered)-1] ^= 0xFF
		_, err := tr.Restore(ctx, nil, meta, tampered)
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Fatalf("got err %v, want ErrCorruptSnapshot", err)
		}
	})

	t.Run("truncated payload", func(t *testing.T) {
		_, err := tr.Restore(ctx, nil, meta, []byte("short"))
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Fatalf("got err %v, want ErrCorruptSnapshot", err)
		}
	})
}

func TestPolicyEvaluation(t *testing.T) {
	every5, err := snapshot.EveryNEvents(5)
	if err != nil {
		t.Fatalf("EveryNEvents(5): %v", err)
	}

	at4 := snapshot.Result[*User]{StreamVersion: 4, SnapshotVersion: 0}
	if ok, err := at4.ShouldSnapshot(every5, 0); err != nil || ok {
		t.Fatalf("at4 + 0: got (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := at4.ShouldSnapshot(every5, 1); err != nil || !ok {
		t.Fatalf("at4 + 1: got (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := at4.ShouldSnapshot(snapshot.Never(), 10); err != nil || ok {
		t.Fatalf("Never(): got (%v, %v), want (false, nil)", ok, err)
	}
}
