package snapshot_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
)

func TestRepository_Load_ValidatesMetadataBeforeRestore(t *testing.T) {
	ctx := context.Background()

	spyTransformer := func(calls *int) snapshot.PayloadTransformer {
		return snapshot.FuncTransformer(
			func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
				return payload, nil
			},
			func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
				*calls++
				return payload, nil
			},
		)
	}

	fullReplayReader := func(t *testing.T, events ...store.PersistedEvent) *mockStreamReader {
		t.Helper()
		return &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil || toVersion != nil {
					t.Fatalf("expected full replay (from=nil, to=nil), got from=%v to=%v", fromVersion, toVersion)
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     events,
				}, nil
			},
		}
	}

	mustMarshalEvent := func(t *testing.T, ev userEvent) []byte {
		t.Helper()
		data, err := json.Marshal(ev)
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		return data
	}

	t.Run("uncompressed v1 snapshot under v2 gzip config without upcaster skips before restorePayload", func(t *testing.T) {
		restoreCalls := 0
		logger := &mockLogger{}
		var rejectedReason string
		var rejectedErr error

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 2
		cfg.Logger = logger
		cfg.FailOnCorruptSnapshot = true
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.Gzip(),
			spyTransformer(&restoreCalls),
		}
		cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, err error) {
			rejectedReason = reason
			rejectedErr = err
		}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       []byte(`{"id":"u-1","name":"UncompressedV1"}`),
				}, nil
			},
		}
		reader := fullReplayReader(t, store.PersistedEvent{
			StreamVersion: 1,
			Payload:       mustMarshalEvent(t, userEvent{Name: "Replayed"}),
		})

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, nil, "u-1")
		if err != nil {
			t.Fatalf("expected fallback replay to succeed even with FailOnCorruptSnapshot=true, got: %v", err)
		}
		if restoreCalls != 0 {
			t.Errorf("expected 0 restore calls, got %d", restoreCalls)
		}
		if res.SnapshotHit || res.Upcasted || res.SnapshotSchemaVersion != 0 {
			t.Errorf("expected snapshot miss result, got hit=%v upcasted=%v schemaVer=%d",
				res.SnapshotHit, res.Upcasted, res.SnapshotSchemaVersion)
		}
		if res.StreamVersion != 1 || res.EventsReplayed != 1 || res.State.Name != "Replayed" {
			t.Errorf("unexpected replayed result: version=%d replayed=%d name=%q",
				res.StreamVersion, res.EventsReplayed, res.State.Name)
		}
		if logger.debugCalls == 0 {
			t.Error("expected debug log for missing upcaster")
		}
		if !strings.Contains(rejectedReason, "no upcaster found for schema version 1 in chain") {
			t.Errorf("unexpected rejected reason: %q", rejectedReason)
		}
		if rejectedErr != nil {
			t.Errorf("expected nil rejectedErr, got: %v", rejectedErr)
		}
	})

	t.Run("missing middle upcaster step skips before restorePayload", func(t *testing.T) {
		restoreCalls := 0
		upcastCalls := 0
		logger := &mockLogger{}
		var rejectedReason string

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 4
		cfg.Logger = logger
		cfg.FailOnCorruptSnapshot = true
		cfg.Transformers = []snapshot.PayloadTransformer{spyTransformer(&restoreCalls)}
		cfg.Upcasters = map[int]snapshot.Upcaster{
			1: func(_ int, payload []byte) ([]byte, error) {
				upcastCalls++
				return payload, nil
			},
			3: func(_ int, payload []byte) ([]byte, error) {
				upcastCalls++
				return payload, nil
			},
		}
		cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, _ error) {
			rejectedReason = reason
		}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       []byte(`{"id":"u-1","name":"V1"}`),
				}, nil
			},
		}
		reader := fullReplayReader(t, store.PersistedEvent{
			StreamVersion: 1,
			Payload:       mustMarshalEvent(t, userEvent{Name: "ReplayedV4"}),
		})

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, nil, "u-1")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if restoreCalls != 0 {
			t.Errorf("expected 0 restore calls, got %d", restoreCalls)
		}
		if upcastCalls != 0 {
			t.Errorf("expected 0 upcast calls, got %d", upcastCalls)
		}
		if res.SnapshotHit || res.State.Name != "ReplayedV4" {
			t.Errorf("unexpected result: hit=%v name=%q", res.SnapshotHit, res.State.Name)
		}
		if logger.debugCalls == 0 {
			t.Error("expected debug log for missing middle upcaster")
		}
		if !strings.Contains(rejectedReason, "no upcaster found for schema version 2 in chain") {
			t.Errorf("unexpected rejected reason: %q", rejectedReason)
		}
	})

	t.Run("empty zero snapshot skips resolveSnapshot and replays cleanly", func(t *testing.T) {
		for _, failOnCorrupt := range []bool{false, true} {
			name := "failOnCorrupt=false"
			if failOnCorrupt {
				name = "failOnCorrupt=true"
			}
			t.Run(name, func(t *testing.T) {
				restoreCalls := 0
				logger := &mockLogger{}
				rejectedCalls := 0

				cfg := defaultTestConfig()
				cfg.SchemaVersion = 2
				cfg.Logger = logger
				cfg.FailOnCorruptSnapshot = failOnCorrupt
				cfg.Transformers = []snapshot.PayloadTransformer{spyTransformer(&restoreCalls)}
				cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) {
					rejectedCalls++
				}

				snapStore := &mockSnapshotStore{
					getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
						return snapshot.Snapshot{}, nil
					},
				}
				reader := fullReplayReader(t, store.PersistedEvent{
					StreamVersion: 1,
					Payload:       mustMarshalEvent(t, userEvent{Name: "Replayed"}),
				})

				repo, err := snapshot.NewRepository(reader, snapStore, cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				res, err := repo.Load(ctx, nil, "u-1")
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				if restoreCalls != 0 {
					t.Errorf("expected 0 restore calls, got %d", restoreCalls)
				}
				if rejectedCalls != 0 {
					t.Errorf("expected 0 OnSnapshotRejected calls, got %d", rejectedCalls)
				}
				if logger.errorCalls != 0 || logger.debugCalls != 0 {
					t.Errorf("expected no logs on empty cache miss, got error=%d debug=%d",
						logger.errorCalls, logger.debugCalls)
				}
				if res.SnapshotHit || res.StreamVersion != 1 || res.State.Name != "Replayed" {
					t.Errorf("unexpected result: hit=%v version=%d name=%q",
						res.SnapshotHit, res.StreamVersion, res.State.Name)
				}
			})
		}
	})

	t.Run("invalid snapshot metadata logs and replays in resilient mode and fails in strict mode", func(t *testing.T) {
		snapPayload, err := json.Marshal(&userState{ID: "u-1", Name: "OverflowSnap", Email: "snap@example.com"})
		if err != nil {
			t.Fatalf("marshal snapshot payload: %v", err)
		}

		cases := []struct {
			name       string
			snap       snapshot.Snapshot
			wantReason string
		}{
			{
				name: "zero stream version with non-empty payload",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: 0,
					SchemaVersion: 0,
					Payload:       []byte(`{"id":"u-1","name":"ZeroVersion"}`),
				},
				wantReason: "invalid snapshot stream version 0",
			},
			{
				name: "zero stream version with non-zero schema version",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: 0,
					SchemaVersion: 1,
					Payload:       nil,
				},
				wantReason: "invalid snapshot stream version 0",
			},
			{
				name: "negative stream version",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: -1,
					SchemaVersion: 1,
					Payload:       []byte(`{"id":"u-1","name":"Negative"}`),
				},
				wantReason: "invalid snapshot stream version -1",
			},
			{
				name: "stream version MaxInt64",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: math.MaxInt64,
					SchemaVersion: 1,
					Payload:       snapPayload,
				},
				wantReason: "snapshot stream version 9223372036854775807 exceeds maximum supported version",
			},
			{
				name: "schema version zero",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: 5,
					SchemaVersion: 0,
					Payload:       []byte(`{"id":"u-1","name":"InvalidSchema"}`),
				},
				wantReason: "invalid snapshot schema version 0",
			},
			{
				name: "schema version negative",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: 5,
					SchemaVersion: -2,
					Payload:       []byte(`{"id":"u-1","name":"InvalidSchema"}`),
				},
				wantReason: "invalid snapshot schema version -2",
			},
			{
				name: "schema version greater than repository schema version",
				snap: snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "u-1",
					StreamVersion: 5,
					SchemaVersion: 3,
					Payload:       []byte(`{"id":"u-1","name":"Future"}`),
				},
				wantReason: "snapshot schema version is newer than configured repository schema version",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name+"/failOnCorrupt=false", func(t *testing.T) {
				restoreCalls := 0
				logger := &mockLogger{}
				var rejectedReason string
				var rejectedErr error

				cfg := defaultTestConfig()
				cfg.SchemaVersion = 2
				cfg.Logger = logger
				cfg.FailOnCorruptSnapshot = false
				cfg.Transformers = []snapshot.PayloadTransformer{spyTransformer(&restoreCalls)}
				cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, err error) {
					rejectedReason = reason
					rejectedErr = err
				}

				snapStore := &mockSnapshotStore{
					getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
						return tc.snap, nil
					},
				}
				reader := fullReplayReader(t,
					store.PersistedEvent{StreamVersion: 1, Payload: mustMarshalEvent(t, userEvent{Name: "Alice"})},
					store.PersistedEvent{StreamVersion: 2, Payload: mustMarshalEvent(t, userEvent{Email: "alice@example.com"})},
				)

				repo, err := snapshot.NewRepository(reader, snapStore, cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				res, err := repo.Load(ctx, nil, "u-1")
				if err != nil {
					t.Fatalf("expected resilient fallback, got: %v", err)
				}
				if restoreCalls != 0 {
					t.Errorf("expected 0 restore calls, got %d", restoreCalls)
				}
				if res.SnapshotHit || res.SnapshotVersion != 0 {
					t.Errorf("expected snapshot miss, got hit=%v snapshotVersion=%d", res.SnapshotHit, res.SnapshotVersion)
				}
				if res.StreamVersion != 2 || res.EventsReplayed != 2 {
					t.Errorf("expected StreamVersion=2 EventsReplayed=2, got version=%d replayed=%d",
						res.StreamVersion, res.EventsReplayed)
				}
				if res.State.Name != "Alice" || res.State.Email != "alice@example.com" {
					t.Errorf("unexpected replayed state: %+v", res.State)
				}
				if logger.errorCalls == 0 {
					t.Error("expected error log for invalid snapshot metadata")
				}
				if rejectedReason != tc.wantReason {
					t.Errorf("rejected reason = %q, want %q", rejectedReason, tc.wantReason)
				}
				if rejectedErr != nil {
					t.Errorf("expected nil rejectedErr, got: %v", rejectedErr)
				}
			})

			t.Run(tc.name+"/failOnCorrupt=true", func(t *testing.T) {
				restoreCalls := 0
				readCalls := 0
				logger := &mockLogger{}
				rejectedCalls := 0

				cfg := defaultTestConfig()
				cfg.SchemaVersion = 2
				cfg.Logger = logger
				cfg.FailOnCorruptSnapshot = true
				cfg.Transformers = []snapshot.PayloadTransformer{spyTransformer(&restoreCalls)}
				cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) {
					rejectedCalls++
				}

				snapStore := &mockSnapshotStore{
					getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
						return tc.snap, nil
					},
				}
				reader := &mockStreamReader{
					readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
						readCalls++
						return store.Stream{}, nil
					},
				}

				repo, err := snapshot.NewRepository(reader, snapStore, cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				_, err = repo.Load(ctx, nil, "u-1")
				if err == nil {
					t.Fatal("expected ErrCorruptSnapshot error, got nil")
				}
				if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
					t.Errorf("expected error wrapping ErrCorruptSnapshot, got: %v", err)
				}
				if !strings.Contains(err.Error(), tc.wantReason) {
					t.Errorf("expected error containing %q, got: %v", tc.wantReason, err)
				}
				if strings.Contains(err.Error(), "%!w") {
					t.Errorf("unexpected malformed format verb in error: %v", err)
				}
				if restoreCalls != 0 {
					t.Errorf("expected 0 restore calls, got %d", restoreCalls)
				}
				if readCalls != 0 {
					t.Errorf("expected 0 ReadStream calls, got %d", readCalls)
				}
				if logger.errorCalls != 0 {
					t.Errorf("expected 0 error logs in strict mode, got %d", logger.errorCalls)
				}
				if rejectedCalls != 0 {
					t.Errorf("expected 0 OnSnapshotRejected calls in strict mode, got %d", rejectedCalls)
				}
			})
		}
	})

	t.Run("missing upcaster with canceled context returns context error before restorePayload", func(t *testing.T) {
		restoreCalls := 0
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 2
		cfg.Transformers = []snapshot.PayloadTransformer{spyTransformer(&restoreCalls)}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       []byte(`{"id":"u-1","name":"V1"}`),
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(&mockStreamReader{}, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(canceledCtx, nil, "u-1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		if restoreCalls != 0 {
			t.Errorf("expected 0 restore calls, got %d", restoreCalls)
		}
	})

	t.Run("stream version MaxInt64-1 loads delta starting at MaxInt64", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "u-1", Name: "NearMax"})
		if err != nil {
			t.Fatalf("marshal snapshot payload: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: math.MaxInt64 - 1,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion == nil || *fromVersion != math.MaxInt64 || toVersion != nil {
					t.Fatalf("expected delta read from=%d to=nil, got from=%v to=%v", math.MaxInt64, fromVersion, toVersion)
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamVersion: math.MaxInt64, Payload: mustMarshalEvent(t, userEvent{Email: "max@example.com"})},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, nil, "u-1")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !res.SnapshotHit || res.SnapshotVersion != math.MaxInt64-1 {
			t.Errorf("expected snapshot hit at %d, got hit=%v version=%d",
				math.MaxInt64-1, res.SnapshotHit, res.SnapshotVersion)
		}
		if res.StreamVersion != math.MaxInt64 || res.EventsReplayed != 1 {
			t.Errorf("expected StreamVersion=%d EventsReplayed=1, got version=%d replayed=%d",
				math.MaxInt64, res.StreamVersion, res.EventsReplayed)
		}
		if res.State.Name != "NearMax" || res.State.Email != "max@example.com" {
			t.Errorf("unexpected state: %+v", res.State)
		}
	})
}
