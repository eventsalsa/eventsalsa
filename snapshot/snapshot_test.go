package snapshot_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"eventsalsa.dev/snapshot"
)

func TestSnapshot_Fields(t *testing.T) {
	now := time.Now()
	snap := snapshot.Snapshot{
		CreatedAt:     now,
		StreamType:    "User",
		StreamID:      "u-1",
		Payload:       []byte(`{"name":"Alice"}`),
		StreamVersion: 5,
		SchemaVersion: 1,
	}

	if snap.StreamType != "User" || snap.StreamID != "u-1" {
		t.Errorf("unexpected stream identifier: %s/%s", snap.StreamType, snap.StreamID)
	}
	if snap.StreamVersion != 5 || snap.SchemaVersion != 1 {
		t.Errorf("unexpected versions: stream=%d, schema=%d", snap.StreamVersion, snap.SchemaVersion)
	}
	if !snap.CreatedAt.Equal(now) {
		t.Errorf("unexpected CreatedAt: %v", snap.CreatedAt)
	}
}

func TestPayloadMeta_Fields(t *testing.T) {
	meta := snapshot.PayloadMeta{
		StreamType:    "Order",
		StreamID:      "ord-42",
		StreamVersion: 17,
		SchemaVersion: 3,
	}

	if meta.StreamType != "Order" || meta.StreamID != "ord-42" {
		t.Errorf("unexpected stream identifier: %s/%s", meta.StreamType, meta.StreamID)
	}
	if meta.StreamVersion != 17 || meta.SchemaVersion != 3 {
		t.Errorf("unexpected versions: stream=%d, schema=%d", meta.StreamVersion, meta.SchemaVersion)
	}
}

func TestErrCorruptSnapshot(t *testing.T) {
	if snapshot.ErrCorruptSnapshot == nil {
		t.Fatal("expected non-nil ErrCorruptSnapshot")
	}
	if snapshot.ErrCorruptSnapshot.Error() != "corrupt snapshot" {
		t.Errorf("expected 'corrupt snapshot', got %q", snapshot.ErrCorruptSnapshot.Error())
	}
	wrapped := fmt.Errorf("bad payload: %w", snapshot.ErrCorruptSnapshot)
	if !errors.Is(wrapped, snapshot.ErrCorruptSnapshot) {
		t.Error("expected wrapped error to match ErrCorruptSnapshot")
	}
}

func TestResult_Data(t *testing.T) {
	res := snapshot.Result[string]{
		State:                 "test-data",
		StreamVersion:         10,
		SnapshotVersion:       8,
		EventsReplayed:        2,
		SnapshotSchemaVersion: 1,
		SnapshotHit:           true,
		Upcasted:              false,
	}

	if res.Data() != "test-data" {
		t.Errorf("expected Data() = 'test-data', got %q", res.Data())
	}

	alias := snapshot.LoadResult[string]{
		State: "test-data",
	}
	if alias.Data() != "test-data" {
		t.Errorf("expected alias Data() = 'test-data', got %q", alias.Data())
	}
}
