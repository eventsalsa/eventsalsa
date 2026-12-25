package snapshot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
)

func TestNewRepository_Validation(t *testing.T) {
	validCfg := defaultTestConfig()
	reader := &mockStreamReader{}
	snapStore := &mockSnapshotStore{}

	tests := []struct {
		name      string
		reader    store.StreamReader
		store     snapshot.Store
		cfgMod    func(c *snapshot.RepositoryConfig[*userState])
		wantErr   bool
		errSubstr string
	}{
		{
			name:      "nil reader",
			reader:    nil,
			store:     snapStore,
			wantErr:   true,
			errSubstr: "event store reader cannot be nil",
		},
		{
			name:      "nil snapshot store",
			reader:    reader,
			store:     nil,
			wantErr:   true,
			errSubstr: "snapshot store cannot be nil",
		},
		{
			name:   "empty stream type",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.StreamType = ""
			},
			wantErr:   true,
			errSubstr: "stream type cannot be empty",
		},
		{
			name:   "nil initializer",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.Initializer = nil
			},
			wantErr:   true,
			errSubstr: "initializer cannot be nil",
		},
		{
			name:   "nil apply batch",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.ApplyBatch = nil
			},
			wantErr:   true,
			errSubstr: "apply batch cannot be nil",
		},
		{
			name:   "nil codec",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.Codec = nil
			},
			wantErr:   true,
			errSubstr: "codec cannot be nil",
		},
		{
			name:   "zero schema version",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 0
			},
			wantErr:   true,
			errSubstr: "schema version must be >= 1",
		},
		{
			name:   "negative schema version",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = -1
			},
			wantErr:   true,
			errSubstr: "schema version must be >= 1",
		},
		{
			name:   "upcaster source schema version zero",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					0: func(_ int, payload []byte) ([]byte, error) { return payload, nil },
				}
			},
			wantErr:   true,
			errSubstr: "upcaster source schema version must be >= 1",
		},
		{
			name:   "upcaster source schema version negative",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					-1: func(_ int, payload []byte) ([]byte, error) { return payload, nil },
				}
			},
			wantErr:   true,
			errSubstr: "upcaster source schema version must be >= 1",
		},
		{
			name:   "upcaster source schema version equals repository version",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					2: func(_ int, payload []byte) ([]byte, error) { return payload, nil },
				}
			},
			wantErr:   true,
			errSubstr: "cannot be >= repository schema version",
		},
		{
			name:   "upcaster source schema version greater than repository version",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					3: func(_ int, payload []byte) ([]byte, error) { return payload, nil },
				}
			},
			wantErr:   true,
			errSubstr: "cannot be >= repository schema version",
		},
		{
			name:   "nil upcaster function",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					1: nil,
				}
			},
			wantErr:   true,
			errSubstr: "nil upcaster configured for schema version 1",
		},
		{
			name:   "valid upcaster configuration",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.SchemaVersion = 2
				c.Upcasters = map[int]snapshot.Upcaster{
					1: func(_ int, payload []byte) ([]byte, error) { return payload, nil },
				}
			},
			wantErr: false,
		},
		{
			name:   "nil transformer in configuration",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.Transformers = []snapshot.PayloadTransformer{nil}
			},
			wantErr:   true,
			errSubstr: "nil transformer configured at index 0",
		},
		{
			name:   "valid transformer configuration",
			reader: reader,
			store:  snapStore,
			cfgMod: func(c *snapshot.RepositoryConfig[*userState]) {
				c.Transformers = []snapshot.PayloadTransformer{snapshot.Gzip()}
			},
			wantErr: false,
		},
		{
			name:    "valid configuration",
			reader:  reader,
			store:   snapStore,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCfg
			if tt.cfgMod != nil {
				tt.cfgMod(&cfg)
			}
			repo, err := snapshot.NewRepository(tt.reader, tt.store, cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.errSubstr)
				}
				if tt.errSubstr != "" && err.Error() != tt.errSubstr {
					t.Logf("got error: %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if repo == nil {
					t.Fatal("expected non-nil repository")
				}
			}
		})
	}
}

func TestRepository_Load(t *testing.T) {
	ctx := context.Background()

	t.Run("empty stream and no snapshot", func(t *testing.T) {
		cfg := defaultTestConfig()
		reader := &mockStreamReader{}
		snapStore := &mockSnapshotStore{}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("new repository: %v", err)
		}

		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if res.StreamVersion != 0 {
			t.Errorf("expected version 0, got %d", res.StreamVersion)
		}
		if res.State.ID != "user-1" {
			t.Errorf("expected ID 'user-1', got %s", res.State.ID)
		}
	})

	t.Run("snapshot get error", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{}, errors.New("db query error")
			},
		}

		repo, err := snapshot.NewRepository(&mockStreamReader{}, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("snapshot unmarshal error fallback by default", func(t *testing.T) {
		logger := &mockLogger{}
		cfg := defaultTestConfig()
		cfg.Logger = logger

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       []byte("invalid-json"),
				}, nil
			},
		}

		var requestedFromVersion *int64
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				requestedFromVersion = fromVersion
				evPayload, err := json.Marshal(userEvent{Name: "Bob"})
				if err != nil {
					return store.Stream{}, err
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{
							StreamType:    streamType,
							StreamID:      streamID,
							StreamVersion: 1,
							Payload:       evPayload,
						},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("expected fallback to succeed, got error: %v", err)
		}
		if requestedFromVersion != nil {
			t.Errorf("expected fromVersion to be nil for full replay, got %v", *requestedFromVersion)
		}
		if res.StreamVersion != 1 {
			t.Errorf("expected version 1, got %d", res.StreamVersion)
		}
		if res.State.Name != "Bob" {
			t.Errorf("expected state name 'Bob', got %q", res.State.Name)
		}
		if logger.errorCalls == 0 {
			t.Errorf("expected logger.Error to be called on corrupt snapshot payload")
		}
	})

	t.Run("snapshot unmarshal error with FailOnCorruptSnapshot", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = true

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       []byte("invalid-json"),
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(&mockStreamReader{}, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil {
			t.Fatal("expected error on invalid json payload when FailOnCorruptSnapshot=true, got nil")
		}
	})

	t.Run("valid snapshot with delta events", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Alice", Email: "alice@example.com"})
		if err != nil {
			t.Fatalf("marshal snapshot payload: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 3,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}

		var requestedFromVersion *int64
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				requestedFromVersion = fromVersion
				evPayload, err := json.Marshal(userEvent{Name: "Alice Smith"})
				if err != nil {
					return store.Stream{}, err
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{
							StreamType:    streamType,
							StreamID:      streamID,
							StreamVersion: 4,
							Payload:       evPayload,
						},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if requestedFromVersion == nil || *requestedFromVersion != 4 {
			t.Fatalf("expected fromVersion 4, got %v", requestedFromVersion)
		}
		if res.StreamVersion != 4 {
			t.Errorf("expected final version 4, got %d", res.StreamVersion)
		}
		if res.State.Name != "Alice Smith" || res.State.Email != "alice@example.com" {
			t.Errorf("unexpected state: %+v", res.State)
		}
	})

	t.Run("schema version mismatch triggers full replay", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.SchemaVersion = 2 // Current schema is v2

		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "OldAlice"})
		if err != nil {
			t.Fatalf("marshal snapshot payload: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5,
					SchemaVersion: 1, // Stored snapshot is v1
					Payload:       snapPayload,
				}, nil
			},
		}

		var requestedFromVersion *int64
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				requestedFromVersion = fromVersion
				ev1, err := json.Marshal(userEvent{Name: "Alice", Email: "alice@example.com"})
				if err != nil {
					return store.Stream{}, err
				}
				ev2, err := json.Marshal(userEvent{Name: "Alice S."})
				if err != nil {
					return store.Stream{}, err
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamVersion: 1, Payload: ev1},
						{StreamVersion: 2, Payload: ev2},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if requestedFromVersion != nil {
			t.Errorf("expected fromVersion nil (replay from beginning), got %v", requestedFromVersion)
		}
		if res.StreamVersion != 2 {
			t.Errorf("expected version 2, got %d", res.StreamVersion)
		}
		if res.State.Name != "Alice S." {
			t.Errorf("expected Name 'Alice S.', got %s", res.State.Name)
		}
	})

	t.Run("stored snapshot schema version greater than repository schema version is ignored", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.SchemaVersion = 2
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 5,
					SchemaVersion: 3,
					Payload:       []byte(`{}`),
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				if fromVersion != nil {
					t.Fatalf("expected full replay fromVersion nil, got %v", fromVersion)
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}
		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if res.SnapshotHit {
			t.Error("expected SnapshotHit = false")
		}
	})

	t.Run("read stream error", func(t *testing.T) {
		cfg := defaultTestConfig()
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				return store.Stream{}, errors.New("read stream failed")
			},
		}

		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("apply batch error", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.ApplyBatch = func(_ context.Context, _ pgx.Tx, _ *userState, _ []store.PersistedEvent) (*userState, error) {
			return nil, errors.New("apply event failed")
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					Events: []store.PersistedEvent{{StreamVersion: 1, Payload: []byte("{}")}},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil {
			t.Fatal("expected error from ApplyBatch, got nil")
		}
	})
}

func TestRepository_Save(t *testing.T) {
	ctx := context.Background()
	cfg := defaultTestConfig()

	t.Run("invalid version", func(t *testing.T) {
		repo, err := snapshot.NewRepository(&mockStreamReader{}, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}

		if err := repo.Save(ctx, nil, "user-1", 0, &userState{ID: "user-1"}); err == nil {
			t.Error("expected error for version 0")
		}
		if err := repo.Save(ctx, nil, "user-1", -1, &userState{ID: "user-1"}); err == nil {
			t.Error("expected error for negative version")
		}
	})

	t.Run("codec encode error", func(t *testing.T) {
		cfgErr := cfg
		cfgErr.Codec = snapshot.PureCodec(
			func(_ *userState) ([]byte, error) {
				return nil, errors.New("encode error")
			},
			nil,
		)
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamVersion: 5}},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfgErr)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		err = repo.Save(ctx, nil, "user-1", 5, &userState{ID: "user-1"})
		if err == nil || !strings.Contains(err.Error(), "failed to encode snapshot") {
			t.Fatalf("expected encode error, got: %v", err)
		}
	})

	t.Run("put store error", func(t *testing.T) {
		snapStore := &mockSnapshotStore{
			putFunc: func(_ context.Context, _ pgx.Tx, _ *snapshot.Snapshot) error {
				return errors.New("put failed")
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamVersion: 5}},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		err = repo.Save(ctx, nil, "user-1", 5, &userState{ID: "user-1"})
		if err == nil || !strings.Contains(err.Error(), "put failed") {
			t.Fatalf("expected store put error, got: %v", err)
		}
	})

	t.Run("successful save", func(t *testing.T) {
		var savedSnap *snapshot.Snapshot
		snapStore := &mockSnapshotStore{
			putFunc: func(_ context.Context, _ pgx.Tx, snap *snapshot.Snapshot) error {
				savedSnap = snap
				return nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil && toVersion != nil && *fromVersion == 10 && *toVersion == 10 {
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events:     []store.PersistedEvent{{StreamVersion: 10}},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		u := &userState{ID: "user-1", Name: "Alice", Email: "alice@example.com"}
		err = repo.Save(ctx, nil, "user-1", 10, u)
		if err != nil {
			t.Fatalf("Save failed: %v", err)
		}

		if savedSnap == nil {
			t.Fatal("expected saved snapshot, got nil")
		}
		if savedSnap.StreamType != "User" {
			t.Errorf("expected StreamType 'User', got %s", savedSnap.StreamType)
		}
		if savedSnap.StreamID != "user-1" {
			t.Errorf("expected StreamID 'user-1', got %s", savedSnap.StreamID)
		}
		if savedSnap.StreamVersion != 10 {
			t.Errorf("expected StreamVersion 10, got %d", savedSnap.StreamVersion)
		}
		if savedSnap.SchemaVersion != 1 {
			t.Errorf("expected SchemaVersion 1, got %d", savedSnap.SchemaVersion)
		}
		var decoded userState
		if err := json.Unmarshal(savedSnap.Payload, &decoded); err != nil {
			t.Fatalf("unmarshal payload failed: %v", err)
		}
		if decoded.Name != "Alice" {
			t.Errorf("expected payload name 'Alice', got %s", decoded.Name)
		}
	})

	t.Run("version not found in event log rejects save", func(t *testing.T) {
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}
		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		u := &userState{ID: "user-1", Name: "Alice"}
		err = repo.Save(ctx, nil, "user-1", 10, u)
		if err == nil {
			t.Fatal("expected error saving at non-existent version, got nil")
		}
		if !strings.Contains(err.Error(), "stream version does not exist in event log") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("verify stream error during save propagates", func(t *testing.T) {
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				return store.Stream{}, errors.New("read error")
			},
		}
		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		u := &userState{ID: "user-1", Name: "Alice"}
		err = repo.Save(ctx, nil, "user-1", 10, u)
		if err == nil {
			t.Fatal("expected error propagating reader error, got nil")
		}
		if !strings.Contains(err.Error(), "failed to verify stream version") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestRepository_Load_Result(t *testing.T) {
	ctx := context.Background()

	t.Run("snapshot hit with delta events", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 3,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				evPayload, err := json.Marshal(userEvent{Email: "alice@example.com"})
				if err != nil {
					return store.Stream{}, err
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamType: streamType, StreamID: streamID, StreamVersion: 4, Payload: evPayload},
						{StreamType: streamType, StreamID: streamID, StreamVersion: 5, Payload: evPayload},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if !res.SnapshotHit {
			t.Errorf("expected SnapshotHit to be true")
		}
		if res.SnapshotVersion != 3 {
			t.Errorf("expected SnapshotVersion 3, got %d", res.SnapshotVersion)
		}
		if res.StreamVersion != 5 {
			t.Errorf("expected StreamVersion 5, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 2 {
			t.Errorf("expected EventsReplayed 2, got %d", res.EventsReplayed)
		}
		if res.State.Name != "Alice" || res.State.Email != "alice@example.com" {
			t.Errorf("unexpected state: %+v", res.State)
		}
		if res.Data().Name != "Alice" {
			t.Errorf("expected res.Data() to equal res.State")
		}
	})

	t.Run("snapshot hit at head with zero events replayed", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil && toVersion != nil && *fromVersion == 5 && *toVersion == 5 {
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events:     []store.PersistedEvent{{StreamVersion: 5}},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if !res.SnapshotHit {
			t.Errorf("expected SnapshotHit to be true")
		}
		if res.SnapshotVersion != 5 {
			t.Errorf("expected SnapshotVersion 5, got %d", res.SnapshotVersion)
		}
		if res.StreamVersion != 5 {
			t.Errorf("expected StreamVersion 5, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 0 {
			t.Errorf("expected EventsReplayed 0, got %d", res.EventsReplayed)
		}
	})

	t.Run("snapshot ahead of stream log falls back to full replay", func(t *testing.T) {
		logger := &mockLogger{}
		cfg := defaultTestConfig()
		cfg.Logger = logger

		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Phantom"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5000,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}

		ev1, err := json.Marshal(userEvent{Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		ev2, err := json.Marshal(userEvent{Email: "alice@example.com"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				// Snapshot head verification (fromVersion=5000, toVersion=5000) -> not found (empty)
				if fromVersion != nil && toVersion != nil && *fromVersion == 5000 && *toVersion == 5000 {
					return store.Stream{StreamType: streamType, StreamID: streamID}, nil
				}
				// Delta read (fromVersion=5001, toVersion=nil) -> empty
				if fromVersion != nil && *fromVersion == 5001 {
					return store.Stream{StreamType: streamType, StreamID: streamID}, nil
				}
				// Full stream replay (fromVersion=nil, toVersion=nil) -> events 1 and 2
				if fromVersion == nil && toVersion == nil {
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events: []store.PersistedEvent{
							{StreamType: streamType, StreamID: streamID, StreamVersion: 1, Payload: ev1},
							{StreamType: streamType, StreamID: streamID, StreamVersion: 2, Payload: ev2},
						},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if res.SnapshotHit {
			t.Errorf("expected SnapshotHit to be false")
		}
		if res.SnapshotVersion != 0 {
			t.Errorf("expected SnapshotVersion 0, got %d", res.SnapshotVersion)
		}
		if res.StreamVersion != 2 {
			t.Errorf("expected StreamVersion 2, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 2 {
			t.Errorf("expected EventsReplayed 2, got %d", res.EventsReplayed)
		}
		if res.State.Name != "Alice" || res.State.Email != "alice@example.com" {
			t.Errorf("unexpected state: %+v", res.State)
		}
		if logger.errorCalls == 0 {
			t.Errorf("expected logger.Error to be called when snapshot is ahead of stream")
		}
	})

	t.Run("orphan snapshot on empty stream falls back to initial state", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Ghost"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 42,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if res.SnapshotHit {
			t.Errorf("expected SnapshotHit to be false")
		}
		if res.SnapshotVersion != 0 {
			t.Errorf("expected SnapshotVersion 0, got %d", res.SnapshotVersion)
		}
		if res.StreamVersion != 0 {
			t.Errorf("expected StreamVersion 0, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 0 {
			t.Errorf("expected EventsReplayed 0, got %d", res.EventsReplayed)
		}
		if res.State.Name != "" || res.State.ID != "user-1" {
			t.Errorf("expected initial state, got %+v", res.State)
		}
	})

	t.Run("verify snapshot in stream error propagates", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil && toVersion != nil && *fromVersion == 5 && *toVersion == 5 {
					return store.Stream{}, errors.New("read verify failed")
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil || !strings.Contains(err.Error(), "failed to verify snapshot version in stream") {
			t.Fatalf("expected verify error propagation, got: %v", err)
		}
	})

	t.Run("fallback full replay error propagates", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapPayload, err := json.Marshal(&userState{ID: "user-1", Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    "User",
					StreamID:      "user-1",
					StreamVersion: 50,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion == nil && toVersion == nil {
					return store.Stream{}, errors.New("full replay read failed")
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		_, err = repo.Load(ctx, nil, "user-1")
		if err == nil || !strings.Contains(err.Error(), "failed to replay full stream") {
			t.Fatalf("expected full replay error propagation, got: %v", err)
		}
	})

	t.Run("snapshot miss (empty stream)", func(t *testing.T) {
		cfg := defaultTestConfig()
		snapStore := &mockSnapshotStore{}
		reader := &mockStreamReader{}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository failed: %v", err)
		}
		res, err := repo.Load(ctx, nil, "user-1")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if res.SnapshotHit {
			t.Errorf("expected SnapshotHit to be false")
		}
		if res.SnapshotVersion != 0 {
			t.Errorf("expected SnapshotVersion 0, got %d", res.SnapshotVersion)
		}
		if res.StreamVersion != 0 {
			t.Errorf("expected StreamVersion 0, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 0 {
			t.Errorf("expected EventsReplayed 0, got %d", res.EventsReplayed)
		}
	})
}

func TestRepository_VersionValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("Save succeeds when Version matches expected version", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.Version = func(_ *userState) int64 {
			return 10
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamVersion: 10},
					},
				}, nil
			},
		}
		snapStore := &mockSnapshotStore{}
		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		err = repo.Save(ctx, nil, "u-1", 10, &userState{ID: "u-1", Name: "Alice"})
		if err != nil {
			t.Fatalf("expected Save to succeed, got: %v", err)
		}
	})

	t.Run("Save fails when Version does not match expected version", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.Version = func(_ *userState) int64 {
			return 9 // Mismatched version
		}

		reader := &mockStreamReader{}
		snapStore := &mockSnapshotStore{}
		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		err = repo.Save(ctx, nil, "u-1", 10, &userState{ID: "u-1", Name: "Alice"})
		if err == nil || !strings.Contains(err.Error(), "state version 9 does not match save version 10") {
			t.Fatalf("expected version mismatch error, got: %v", err)
		}
	})
}

func TestRepository_OnSnapshotRejected(t *testing.T) {
	ctx := context.Background()

	t.Run("triggers OnSnapshotRejected on corrupt decode", func(t *testing.T) {
		var rejectedStreamID, rejectedReason string
		var rejectedErr error

		cfg := defaultTestConfig()
		cfg.OnSnapshotRejected = func(_ context.Context, streamID, reason string, err error) {
			rejectedStreamID = streamID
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
					Payload:       []byte("invalid json"),
				}, nil
			},
		}

		reader := &mockStreamReader{}
		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(ctx, nil, "user-corrupt")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}

		if rejectedStreamID != "user-corrupt" {
			t.Errorf("expected rejectedStreamID = 'user-corrupt', got %q", rejectedStreamID)
		}
		if rejectedReason != "failed to decode snapshot payload" {
			t.Errorf("expected reason 'failed to decode snapshot payload', got %q", rejectedReason)
		}
		if rejectedErr == nil {
			t.Errorf("expected non-nil rejectedErr")
		}
	})

	t.Run("triggers OnSnapshotRejected on newer schema version", func(t *testing.T) {
		var rejectedReason string
		logger := &mockLogger{}

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 1
		cfg.Logger = logger
		cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, _ error) {
			rejectedReason = reason
		}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 5,
					SchemaVersion: 2, // Newer than cfg.SchemaVersion (1)
					Payload:       []byte(`{"id":"u1"}`),
				}, nil
			},
		}

		reader := &mockStreamReader{}
		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(ctx, nil, "user-newer-schema")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}

		if logger.errorCalls == 0 {
			t.Error("expected logger.Error to be called on newer schema version")
		}
		if rejectedReason != "snapshot schema version is newer than configured repository schema version" {
			t.Errorf("expected reason 'snapshot schema version is newer than configured repository schema version', got %q", rejectedReason)
		}
	})

	t.Run("triggers OnSnapshotRejected when snapshot version not found in event log", func(t *testing.T) {
		var rejectedReason string

		payload, err := json.Marshal(&userState{ID: "u-1", Name: "Valid"})
		if err != nil {
			t.Fatalf("Marshal payload: %v", err)
		}
		cfg := defaultTestConfig()
		cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, _ error) {
			rejectedReason = reason
		}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 50,
					SchemaVersion: 1,
					Payload:       payload,
				}, nil
			},
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				// fromVersion 51 -> empty delta
				// verify check at 50 -> empty stream (head does not reach 50)
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(ctx, nil, "u-1")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}

		if rejectedReason != "snapshot version 50 not found in event log" {
			t.Errorf("expected reason 'snapshot version 50 not found in event log', got %q", rejectedReason)
		}
	})
}

func TestRepository_ApplyBatch(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "batch-ctx")
	tx := &mockTx{id: "batch-tx"}

	t.Run("calls ApplyBatch once with full batch and forwards ctx and tx", func(t *testing.T) {
		var batchCalls int
		var receivedBatch []store.PersistedEvent
		var receivedTx pgx.Tx
		var receivedCtxVal any

		cfg := defaultTestConfig()
		cfg.ApplyBatch = func(gotCtx context.Context, gotTx pgx.Tx, s *userState, events []store.PersistedEvent) (*userState, error) {
			batchCalls++
			receivedCtxVal = gotCtx.Value(ctxKey{})
			receivedTx = gotTx
			receivedBatch = events
			for i := range events {
				var ev userEvent
				if err := json.Unmarshal(events[i].Payload, &ev); err != nil {
					return nil, err
				}
				if ev.Name != "" {
					s.Name = ev.Name
				}
				if ev.Email != "" {
					s.Email = ev.Email
				}
			}
			return s, nil
		}

		ev1, err := json.Marshal(userEvent{Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal ev1: %v", err)
		}
		ev2, err := json.Marshal(userEvent{Email: "alice@example.com"})
		if err != nil {
			t.Fatalf("marshal ev2: %v", err)
		}
		ev3, err := json.Marshal(userEvent{Name: "Alice Updated"})
		if err != nil {
			t.Fatalf("marshal ev3: %v", err)
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamVersion: 1, Payload: ev1},
						{StreamVersion: 2, Payload: ev2},
						{StreamVersion: 3, Payload: ev3},
					},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, tx, "u-batch")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}

		if batchCalls != 1 {
			t.Errorf("expected ApplyBatch to be called once, got %d", batchCalls)
		}
		if len(receivedBatch) != 3 {
			t.Errorf("expected batch of 3 events, got %d", len(receivedBatch))
		}
		if receivedCtxVal != "batch-ctx" {
			t.Errorf("expected ctx forwarded to ApplyBatch, got %v", receivedCtxVal)
		}
		if receivedTx != tx {
			t.Errorf("expected tx forwarded to ApplyBatch, got %v", receivedTx)
		}
		if res.StreamVersion != 3 {
			t.Errorf("expected StreamVersion 3, got %d", res.StreamVersion)
		}
		if res.EventsReplayed != 3 {
			t.Errorf("expected EventsReplayed 3, got %d", res.EventsReplayed)
		}
		if res.State.Name != "Alice Updated" || res.State.Email != "alice@example.com" {
			t.Errorf("unexpected state: %+v", res.State)
		}
	})

	t.Run("does not invoke ApplyBatch when zero events are returned", func(t *testing.T) {
		batchCalls := 0
		cfg := defaultTestConfig()
		cfg.ApplyBatch = func(_ context.Context, _ pgx.Tx, s *userState, _ []store.PersistedEvent) (*userState, error) {
			batchCalls++
			return s, nil
		}

		snapPayload, err := json.Marshal(&userState{ID: "u-head", Name: "AtHead"})
		if err != nil {
			t.Fatalf("marshal snapshot: %v", err)
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 4,
					SchemaVersion: 1,
					Payload:       snapPayload,
				}, nil
			},
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil && toVersion != nil && *fromVersion == 4 && *toVersion == 4 {
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events:     []store.PersistedEvent{{StreamVersion: 4}},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, tx, "u-head")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if batchCalls != 0 {
			t.Errorf("expected 0 ApplyBatch calls when stream has no delta events, got %d", batchCalls)
		}
		if res.StreamVersion != 4 {
			t.Errorf("expected StreamVersion 4, got %d", res.StreamVersion)
		}
	})
}

func TestRepository_SkipStreamVerification(t *testing.T) {
	ctx := context.Background()

	t.Run("skips ReadStream existence query when SkipStreamVerification=true", func(t *testing.T) {
		readCalls := 0
		var savedSnap *snapshot.Snapshot

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				readCalls++
				return store.Stream{}, errors.New("ReadStream must not be called")
			},
		}
		snapStore := &mockSnapshotStore{
			putFunc: func(_ context.Context, _ pgx.Tx, snap *snapshot.Snapshot) error {
				savedSnap = snap
				return nil
			},
		}

		cfg := defaultTestConfig()
		cfg.SkipStreamVerification = true

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		if err := repo.Save(ctx, nil, "u-skip", 8, &userState{ID: "u-skip", Name: "Fast"}); err != nil {
			t.Fatalf("Save failed: %v", err)
		}
		if readCalls != 0 {
			t.Errorf("expected 0 ReadStream calls when SkipStreamVerification=true, got %d", readCalls)
		}
		if savedSnap == nil || savedSnap.StreamVersion != 8 {
			t.Errorf("expected saved snapshot at version 8, got %+v", savedSnap)
		}
	})

	t.Run("still enforces version > 0 and Version parity when SkipStreamVerification=true", func(t *testing.T) {
		cfg := defaultTestConfig()
		cfg.SkipStreamVerification = true
		cfg.Version = func(_ *userState) int64 { return 5 }

		repo, err := snapshot.NewRepository(&mockStreamReader{}, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		if err := repo.Save(ctx, nil, "u-skip", 0, &userState{ID: "u-skip"}); err == nil {
			t.Error("expected error for version 0")
		}
		if err := repo.Save(ctx, nil, "u-skip", 6, &userState{ID: "u-skip"}); err == nil || !strings.Contains(err.Error(), "does not match save version") {
			t.Errorf("expected version mismatch error, got: %v", err)
		}
	})
}

func TestRepository_ResolveSnapshot_ErrorHardening(t *testing.T) {
	makeSnapStore := func(schemaVer int, payload []byte) *mockSnapshotStore {
		return &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 10,
					SchemaVersion: schemaVer,
					Payload:       payload,
				}, nil
			},
		}
	}

	assertNoFallback := func(t *testing.T, readCalls int, rejectedCalled bool, err error) {
		t.Helper()
		if readCalls != 0 {
			t.Errorf("expected ReadStream NOT to be called, got %d calls", readCalls)
		}
		if rejectedCalled {
			t.Error("expected OnSnapshotRejected NOT to be called on fatal error")
		}
		if errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected fatal error NOT to be wrapped as ErrCorruptSnapshot, got: %v", err)
		}
	}

	t.Run("FailOnCorruptSnapshot=false fails fast on context.Canceled from Restore", func(t *testing.T) {
		readCalls := 0
		rejectedCalled := false
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				readCalls++
				return store.Stream{}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalled = true }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, context.Canceled
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("x")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(context.Background(), nil, "u-1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
		assertNoFallback(t, readCalls, rejectedCalled, err)
	})

	t.Run("FailOnCorruptSnapshot=false fails fast when ctx is canceled before/during Restore error", func(t *testing.T) {
		readCalls := 0
		rejectedCalled := false
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				readCalls++
				return store.Stream{}, nil
			},
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalled = true }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, errors.New("aborted read")
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("x")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(ctx, nil, "u-1")
		if err == nil {
			t.Fatal("expected error when ctx is canceled, got nil")
		}
		assertNoFallback(t, readCalls, rejectedCalled, err)
	})

	t.Run("FailOnCorruptSnapshot=false fails fast on context.DeadlineExceeded from Restore", func(t *testing.T) {
		readCalls := 0
		rejectedCalled := false
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				readCalls++
				return store.Stream{}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalled = true }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, context.DeadlineExceeded
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("x")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(context.Background(), nil, "u-1")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
		}
		assertNoFallback(t, readCalls, rejectedCalled, err)
	})

	t.Run("FailOnCorruptSnapshot=false fails fast on *pgconn.PgError from Restore", func(t *testing.T) {
		readCalls := 0
		rejectedCalled := false
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
				readCalls++
				return store.Stream{}, nil
			},
		}

		pgErrOrig := &pgconn.PgError{Code: "40001", Message: "could not serialize access due to concurrent update"}
		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalled = true }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, pgErrOrig
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("x")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(context.Background(), nil, "u-1")
		var gotPgErr *pgconn.PgError
		if !errors.As(err, &gotPgErr) || gotPgErr.Code != "40001" {
			t.Fatalf("expected *pgconn.PgError 40001, got: %v", err)
		}
		assertNoFallback(t, readCalls, rejectedCalled, err)
	})

	t.Run("FailOnCorruptSnapshot=false fails fast on *pgconn.PgError and context.Canceled from Codec.Decode", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			retErr  error
			checkFn func(t *testing.T, err error)
		}{
			{
				name:   "pgconn.PgError",
				retErr: &pgconn.PgError{Code: "25P02", Message: "current transaction is aborted"},
				checkFn: func(t *testing.T, err error) {
					t.Helper()
					var pgErr *pgconn.PgError
					if !errors.As(err, &pgErr) || pgErr.Code != "25P02" {
						t.Fatalf("expected *pgconn.PgError 25P02, got: %v", err)
					}
				},
			},
			{
				name:   "context.Canceled",
				retErr: context.Canceled,
				checkFn: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("expected context.Canceled, got: %v", err)
					}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				readCalls := 0
				rejectedCalled := false
				reader := &mockStreamReader{
					readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
						readCalls++
						return store.Stream{}, nil
					},
				}

				cfg := defaultTestConfig()
				cfg.FailOnCorruptSnapshot = false
				cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalled = true }
				cfg.Codec = snapshot.FuncCodec[*userState](
					nil,
					func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) (*userState, error) {
						return nil, tc.retErr
					},
				)

				repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("{}")), cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				_, err = repo.Load(context.Background(), nil, "u-1")
				tc.checkFn(t, err)
				assertNoFallback(t, readCalls, rejectedCalled, err)
			})
		}
	})

	t.Run("FailOnCorruptSnapshot=false falls back cleanly on ErrCorruptSnapshot", func(t *testing.T) {
		var rejectedErr error
		evPayload, err := json.Marshal(userEvent{Name: "Recovered"})
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				if fromVersion != nil {
					t.Fatalf("expected full replay fromVersion=nil, got %v", *fromVersion)
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamVersion: 1, Payload: evPayload}},
				}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, err error) { rejectedErr = err }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, snapshot.ErrCorruptSnapshot
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("bad-mac")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(context.Background(), nil, "u-1")
		if err != nil {
			t.Fatalf("expected resilient fallback, got: %v", err)
		}
		if res.SnapshotHit || res.State.Name != "Recovered" || res.StreamVersion != 1 {
			t.Errorf("unexpected fallback result: %+v", res)
		}
		if !errors.Is(rejectedErr, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected rejectedErr to match ErrCorruptSnapshot, got: %v", rejectedErr)
		}
	})

	t.Run("FailOnCorruptSnapshot=true wraps non-fatal errors with ErrCorruptSnapshot without duplicating", func(t *testing.T) {
		baseErr := errors.New("tampered auth tag")
		alreadyWrapped := errors.Join(snapshot.ErrCorruptSnapshot, baseErr)

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = true
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, alreadyWrapped
			}),
		}

		repo, err := snapshot.NewRepository(&mockStreamReader{}, makeSnapStore(1, []byte("bad")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(context.Background(), nil, "u-1")
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) || !errors.Is(err, baseErr) {
			t.Fatalf("expected both ErrCorruptSnapshot and baseErr in chain, got: %v", err)
		}
		if strings.Count(err.Error(), snapshot.ErrCorruptSnapshot.Error()) != 1 {
			t.Errorf("expected single ErrCorruptSnapshot message in error string, got %q", err.Error())
		}
	})
}

func TestNewRepository_ClonesUpcastersAndTransformers(t *testing.T) {
	ctx := context.Background()
	rawV1 := []byte(`{"id":"u-clone","name":"Alice"}`)
	gz := snapshot.Gzip()
	metaV1 := snapshot.PayloadMeta{
		StreamType:    "User",
		StreamID:      "u-clone",
		StreamVersion: 1,
		SchemaVersion: 1,
	}
	compressedV1, err := gz.Transform(ctx, nil, metaV1, rawV1)
	if err != nil {
		t.Fatalf("Gzip.Transform: %v", err)
	}

	newFixture := func() (*snapshot.Repository[*userState], snapshot.RepositoryConfig[*userState]) {
		t.Helper()
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
				if fromVersion != nil && toVersion != nil && *fromVersion == 1 && *toVersion == 1 {
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events:     []store.PersistedEvent{{StreamVersion: 1}},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 1,
					SchemaVersion: 1,
					Payload:       compressedV1,
				}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 2
		cfg.FailOnCorruptSnapshot = true
		cfg.SkipStreamVerification = true
		cfg.Upcasters = map[int]snapshot.Upcaster{
			1: func(_ int, payload []byte) ([]byte, error) {
				var m map[string]any
				if err := json.Unmarshal(payload, &m); err != nil {
					return nil, err
				}
				m["email"] = "alice@example.com"
				return json.Marshal(m)
			},
		}
		cfg.Transformers = []snapshot.PayloadTransformer{gz}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}
		return repo, cfg
	}

	t.Run("post-construction mutation does not affect Load or Save", func(t *testing.T) {
		repo, cfg := newFixture()
		cfg.Upcasters[1] = nil
		cfg.Transformers[0] = nil

		res, err := repo.Load(ctx, nil, "u-clone")
		if err != nil {
			t.Fatalf("Load after config mutation: %v", err)
		}
		if !res.SnapshotHit || !res.Upcasted {
			t.Fatalf("expected SnapshotHit and Upcasted true, got %+v", res)
		}
		if res.State.Name != "Alice" || res.State.Email != "alice@example.com" {
			t.Fatalf("unexpected state after Load: %+v", res.State)
		}

		if err := repo.Save(ctx, nil, "u-clone", 1, res.State); err != nil {
			t.Fatalf("Save after config mutation: %v", err)
		}
	})

	t.Run("concurrent mutation during Load is race-free", func(t *testing.T) {
		repo, cfg := newFixture()

		const iterations = 64
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start
			for i := range iterations {
				cfg.Upcasters[1] = nil
				cfg.Upcasters[i+2] = nil
				delete(cfg.Upcasters, i+2)
				cfg.Transformers[0] = nil
			}
		}()

		errCh := make(chan error, 1)
		go func() {
			defer wg.Done()
			<-start
			for range iterations {
				res, loadErr := repo.Load(ctx, nil, "u-clone")
				if loadErr != nil {
					errCh <- loadErr
					return
				}
				if !res.SnapshotHit || !res.Upcasted || res.State.Email != "alice@example.com" {
					errCh <- errors.New("unexpected snapshot load result during concurrent config mutation")
					return
				}
			}
		}()

		close(start)
		wg.Wait()
		close(errCh)

		if err := <-errCh; err != nil {
			t.Fatalf("concurrent Load failed: %v", err)
		}
	})
}
