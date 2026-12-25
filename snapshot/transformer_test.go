package snapshot_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
)

func TestGzipTransformer(t *testing.T) {
	ctx := context.Background()
	meta := snapshot.PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 1, SchemaVersion: 1}

	t.Run("default compression roundtrip", func(t *testing.T) {
		gt, err := snapshot.Gzip()
		if err != nil {
			t.Fatalf("Gzip failed: %v", err)
		}
		original := []byte(strings.Repeat("payload data to be compressed with gzip ", 50))

		compressed, err := gt.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}

		if len(compressed) < 2 || compressed[0] != 0x1f || compressed[1] != 0x8b {
			t.Errorf("expected gzip magic bytes, got %x %x", compressed[0], compressed[1])
		}

		if len(compressed) >= len(original) {
			t.Errorf("expected compression to reduce size: original %d, compressed %d", len(original), len(compressed))
		}

		restored, err := gt.Restore(ctx, nil, meta, compressed)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}

		if !bytes.Equal(restored, original) {
			t.Errorf("restored payload does not match original")
		}
	})

	t.Run("custom compression level", func(t *testing.T) {
		gtBestSpeed, err := snapshot.Gzip(gzip.BestSpeed)
		if err != nil {
			t.Fatalf("Gzip(BestSpeed) failed: %v", err)
		}
		gtBestCompression, err := snapshot.Gzip(gzip.BestCompression)
		if err != nil {
			t.Fatalf("Gzip(BestCompression) failed: %v", err)
		}
		original := []byte(strings.Repeat("test repetitively compressible text data ", 100))

		speedCompressed, err := gtBestSpeed.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform (BestSpeed) failed: %v", err)
		}

		bestCompressed, err := gtBestCompression.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform (BestCompression) failed: %v", err)
		}

		restoredSpeed, err := gtBestSpeed.Restore(ctx, nil, meta, speedCompressed)
		if err != nil {
			t.Fatalf("Restore (BestSpeed) failed: %v", err)
		}
		if !bytes.Equal(restoredSpeed, original) {
			t.Errorf("restored payload mismatch for BestSpeed")
		}

		restoredBest, err := gtBestCompression.Restore(ctx, nil, meta, bestCompressed)
		if err != nil {
			t.Fatalf("Restore (BestCompression) failed: %v", err)
		}
		if !bytes.Equal(restoredBest, original) {
			t.Errorf("restored payload mismatch for BestCompression")
		}
	})

	t.Run("valid compression levels", func(t *testing.T) {
		original := []byte(strings.Repeat("valid gzip level roundtrip payload ", 20))
		for _, tc := range []struct {
			name  string
			level int
		}{
			{name: "HuffmanOnly", level: gzip.HuffmanOnly},
			{name: "NoCompression", level: gzip.NoCompression},
			{name: "DefaultCompression", level: gzip.DefaultCompression},
			{name: "BestSpeed", level: gzip.BestSpeed},
			{name: "BestCompression", level: gzip.BestCompression},
		} {
			t.Run(tc.name, func(t *testing.T) {
				gt, err := snapshot.Gzip(tc.level)
				if err != nil {
					t.Fatalf("Gzip(%d) failed: %v", tc.level, err)
				}
				compressed, err := gt.Transform(ctx, nil, meta, original)
				if err != nil {
					t.Fatalf("Transform failed: %v", err)
				}
				restored, err := gt.Restore(ctx, nil, meta, compressed)
				if err != nil {
					t.Fatalf("Restore failed: %v", err)
				}
				if !bytes.Equal(restored, original) {
					t.Errorf("restored payload mismatch for level %s (%d)", tc.name, tc.level)
				}
			})
		}
	})

	t.Run("multiple compression levels returns error", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			levels []int
			want   string
		}{
			{name: "two levels", levels: []int{gzip.BestSpeed, gzip.BestCompression}, want: "got 2"},
			{name: "three levels", levels: []int{gzip.NoCompression, gzip.DefaultCompression, gzip.BestCompression}, want: "got 3"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				gt, err := snapshot.Gzip(tc.levels...)
				if err == nil || !strings.Contains(err.Error(), "at most 1 compression level") || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected error mentioning at most 1 compression level and %q, got: %v", tc.want, err)
				}
				if gt != nil {
					t.Errorf("expected nil transformer on error, got: %#v", gt)
				}
			})
		}
	})

	t.Run("invalid compression level returns error upfront", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			level int
		}{
			{name: "below HuffmanOnly", level: gzip.HuffmanOnly - 1},
			{name: "above BestCompression", level: gzip.BestCompression + 1},
			{name: "far out of range", level: 9999},
		} {
			t.Run(tc.name, func(t *testing.T) {
				gt, err := snapshot.Gzip(tc.level)
				if err == nil || !strings.Contains(err.Error(), "gzip compression level must be between") {
					t.Fatalf("expected invalid compression level error for %d, got: %v", tc.level, err)
				}
				if gt != nil {
					t.Errorf("expected nil transformer on error, got: %#v", gt)
				}
			})
		}
	})

	t.Run("GzipWithMaxBytes invalid compression level returns error", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			level int
		}{
			{name: "below HuffmanOnly", level: gzip.HuffmanOnly - 1},
			{name: "above BestCompression", level: gzip.BestCompression + 1},
			{name: "far out of range", level: 9999},
		} {
			t.Run(tc.name, func(t *testing.T) {
				gt, err := snapshot.GzipWithMaxBytes(tc.level, 1024)
				if err == nil || !strings.Contains(err.Error(), "gzip compression level must be between") {
					t.Fatalf("expected invalid compression level error for %d, got: %v", tc.level, err)
				}
				if gt != nil {
					t.Errorf("expected nil transformer on error, got: %#v", gt)
				}
			})
		}
	})

	t.Run("restore non-gzip payload returns error", func(t *testing.T) {
		gt, err := snapshot.Gzip()
		if err != nil {
			t.Fatalf("Gzip failed: %v", err)
		}
		_, err = gt.Restore(ctx, nil, meta, []byte("this is not gzipped"))
		if err == nil || !strings.Contains(err.Error(), "gzip new reader failed") {
			t.Errorf("expected gzip new reader error, got: %v", err)
		}
	})

	t.Run("restore truncated gzip payload returns error", func(t *testing.T) {
		gt, err := snapshot.Gzip()
		if err != nil {
			t.Fatalf("Gzip failed: %v", err)
		}
		compressed, err := gt.Transform(ctx, nil, meta, []byte(strings.Repeat("hello world", 20)))
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		truncated := compressed[:len(compressed)/2]
		_, err = gt.Restore(ctx, nil, meta, truncated)
		if err == nil || !strings.Contains(err.Error(), "gzip read failed") {
			t.Errorf("expected gzip read failed error, got: %v", err)
		}
	})

	t.Run("restore enforces configured max decompressed size", func(t *testing.T) {
		gt, err := snapshot.GzipWithMaxBytes(gzip.DefaultCompression, 16)
		if err != nil {
			t.Fatalf("GzipWithMaxBytes failed: %v", err)
		}
		original := []byte(strings.Repeat("a", 128))
		compressed, err := gt.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		_, err = gt.Restore(ctx, nil, meta, compressed)
		if err == nil || !strings.Contains(err.Error(), "exceeds limit of 16 bytes") {
			t.Errorf("expected max size limit error, got: %v", err)
		}
	})

	t.Run("restore accepts payload equal to configured max decompressed size", func(t *testing.T) {
		gt, err := snapshot.GzipWithMaxBytes(gzip.DefaultCompression, 16)
		if err != nil {
			t.Fatalf("GzipWithMaxBytes failed: %v", err)
		}
		original := []byte("0123456789abcdef")
		compressed, err := gt.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		restored, err := gt.Restore(ctx, nil, meta, compressed)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		if !bytes.Equal(restored, original) {
			t.Errorf("restored payload mismatch: got %q, want %q", restored, original)
		}
	})

	t.Run("restore rejects payload one byte over configured max decompressed size", func(t *testing.T) {
		gt, err := snapshot.GzipWithMaxBytes(gzip.DefaultCompression, 16)
		if err != nil {
			t.Fatalf("GzipWithMaxBytes failed: %v", err)
		}
		original := []byte("0123456789abcdefg")
		compressed, err := gt.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		_, err = gt.Restore(ctx, nil, meta, compressed)
		if err == nil || !strings.Contains(err.Error(), "exceeds limit of 16 bytes") {
			t.Errorf("expected max size limit error, got: %v", err)
		}
	})

	t.Run("restore round-trips with MaxInt64 maxBytes", func(t *testing.T) {
		gt, err := snapshot.GzipWithMaxBytes(gzip.DefaultCompression, math.MaxInt64)
		if err != nil {
			t.Fatalf("GzipWithMaxBytes failed: %v", err)
		}
		original := []byte(strings.Repeat("payload data with MaxInt64 limit ", 10))
		compressed, err := gt.Transform(ctx, nil, meta, original)
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		restored, err := gt.Restore(ctx, nil, meta, compressed)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		if !bytes.Equal(restored, original) {
			t.Errorf("restored payload mismatch: got %q, want %q", restored, original)
		}
	})

	t.Run("non-positive maxBytes returns error", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			maxBytes int64
		}{
			{name: "zero", maxBytes: 0},
			{name: "negative one", maxBytes: -1},
			{name: "min int64", maxBytes: math.MinInt64},
		} {
			t.Run(tc.name, func(t *testing.T) {
				gt, err := snapshot.GzipWithMaxBytes(gzip.DefaultCompression, tc.maxBytes)
				if err == nil || !strings.Contains(err.Error(), "must be > 0") {
					t.Fatalf("expected error containing 'must be > 0', got: %v", err)
				}
				if gt != nil {
					t.Errorf("expected nil transformer on error, got: %#v", gt)
				}
			})
		}
	})
}

func TestFuncTransformer(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "ctx-val")
	tx := &mockTx{id: "tx-tr"}
	meta := snapshot.PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 9, SchemaVersion: 2}

	t.Run("successful transform and restore forwards ctx, tx, and meta", func(t *testing.T) {
		ft := snapshot.FuncTransformer(
			func(gotCtx context.Context, gotTx pgx.Tx, gotMeta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
				if gotCtx.Value(ctxKey{}) != "ctx-val" || gotTx != tx || gotMeta != meta {
					return nil, errors.New("transform arguments not forwarded")
				}
				return append([]byte("prefix:"), payload...), nil
			},
			func(gotCtx context.Context, gotTx pgx.Tx, gotMeta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
				if gotCtx.Value(ctxKey{}) != "ctx-val" || gotTx != tx || gotMeta != meta {
					return nil, errors.New("restore arguments not forwarded")
				}
				if !bytes.HasPrefix(payload, []byte("prefix:")) {
					return nil, errors.New("missing prefix")
				}
				return bytes.TrimPrefix(payload, []byte("prefix:")), nil
			},
		)

		transformed, err := ft.Transform(ctx, tx, meta, []byte("hello"))
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		if string(transformed) != "prefix:hello" {
			t.Errorf("expected 'prefix:hello', got %q", string(transformed))
		}

		restored, err := ft.Restore(ctx, tx, meta, transformed)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		if string(restored) != "hello" {
			t.Errorf("expected 'hello', got %q", string(restored))
		}
	})

	t.Run("nil transform function returns error", func(t *testing.T) {
		ft := snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			return payload, nil
		})
		_, err := ft.Transform(ctx, tx, meta, []byte("hello"))
		if err == nil || !strings.Contains(err.Error(), "transform func cannot be nil") {
			t.Errorf("expected nil transform error, got: %v", err)
		}
	})

	t.Run("nil restore function returns error", func(t *testing.T) {
		ft := snapshot.FuncTransformer(func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, payload []byte) ([]byte, error) {
			return payload, nil
		}, nil)
		_, err := ft.Restore(ctx, tx, meta, []byte("hello"))
		if err == nil || !strings.Contains(err.Error(), "restore func cannot be nil") {
			t.Errorf("expected nil restore error, got: %v", err)
		}
	})
}

func TestPureTransformer(t *testing.T) {
	ctx := context.Background()
	meta := snapshot.PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 1, SchemaVersion: 1}

	t.Run("successful transform and restore", func(t *testing.T) {
		pt := snapshot.PureTransformer(
			func(payload []byte) ([]byte, error) {
				return append([]byte("pure:"), payload...), nil
			},
			func(payload []byte) ([]byte, error) {
				if !bytes.HasPrefix(payload, []byte("pure:")) {
					return nil, errors.New("missing pure prefix")
				}
				return bytes.TrimPrefix(payload, []byte("pure:")), nil
			},
		)

		transformed, err := pt.Transform(ctx, nil, meta, []byte("world"))
		if err != nil {
			t.Fatalf("Transform failed: %v", err)
		}
		if string(transformed) != "pure:world" {
			t.Errorf("expected 'pure:world', got %q", string(transformed))
		}

		restored, err := pt.Restore(ctx, nil, meta, transformed)
		if err != nil {
			t.Fatalf("Restore failed: %v", err)
		}
		if string(restored) != "world" {
			t.Errorf("expected 'world', got %q", string(restored))
		}
	})

	t.Run("nil transform function returns error", func(t *testing.T) {
		pt := snapshot.PureTransformer(nil, func(payload []byte) ([]byte, error) {
			return payload, nil
		})
		_, err := pt.Transform(ctx, nil, meta, []byte("hello"))
		if err == nil || !strings.Contains(err.Error(), "transform func cannot be nil") {
			t.Errorf("expected nil transform error, got: %v", err)
		}
	})

	t.Run("nil restore function returns error", func(t *testing.T) {
		pt := snapshot.PureTransformer(func(payload []byte) ([]byte, error) {
			return payload, nil
		}, nil)
		_, err := pt.Restore(ctx, nil, meta, []byte("hello"))
		if err == nil || !strings.Contains(err.Error(), "restore func cannot be nil") {
			t.Errorf("expected nil restore error, got: %v", err)
		}
	})
}

func TestRepository_Transformers_RoundTrip(t *testing.T) {
	ctx := context.Background()

	cfg := defaultTestConfig()
	cfg.Transformers = []snapshot.PayloadTransformer{mustGzip(t)}

	var storedSnapshot snapshot.Snapshot
	snapStore := &mockSnapshotStore{
		putFunc: func(_ context.Context, _ pgx.Tx, snap *snapshot.Snapshot) error {
			storedSnapshot = *snap
			return nil
		},
		getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
			return storedSnapshot, nil
		},
	}

	reader := &mockStreamReader{
		readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
			if fromVersion != nil && toVersion != nil && *fromVersion == 5 && *toVersion == 5 {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events: []store.PersistedEvent{
						{StreamType: streamType, StreamID: streamID, StreamVersion: 5},
					},
				}, nil
			}
			return store.Stream{StreamType: streamType, StreamID: streamID}, nil
		},
	}

	repo, err := snapshot.NewRepository(reader, snapStore, cfg)
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	origState := &userState{ID: "user-1", Name: "Alice", Email: "alice@example.com"}
	if err := repo.Save(ctx, nil, "user-1", 5, origState); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if len(storedSnapshot.Payload) < 2 || storedSnapshot.Payload[0] != 0x1f || storedSnapshot.Payload[1] != 0x8b {
		t.Fatalf("expected stored snapshot payload to be gzipped, got %x %x", storedSnapshot.Payload[0], storedSnapshot.Payload[1])
	}

	res, err := repo.Load(ctx, nil, "user-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !res.SnapshotHit {
		t.Errorf("expected SnapshotHit = true")
	}
	if res.SnapshotVersion != 5 {
		t.Errorf("expected SnapshotVersion = 5, got %d", res.SnapshotVersion)
	}
	if res.StreamVersion != 5 {
		t.Errorf("expected StreamVersion = 5, got %d", res.StreamVersion)
	}
	if res.State.Name != "Alice" || res.State.Email != "alice@example.com" {
		t.Errorf("unexpected loaded state: %+v", res.State)
	}
}

func TestRepository_Transformers_Ordering(t *testing.T) {
	ctx := context.Background()

	t1 := snapshot.PureTransformer(
		func(payload []byte) ([]byte, error) {
			return append([]byte("[T1]"), append(payload, []byte("[/T1]")...)...), nil
		},
		func(payload []byte) ([]byte, error) {
			if !bytes.HasPrefix(payload, []byte("[T1]")) || !bytes.HasSuffix(payload, []byte("[/T1]")) {
				return nil, fmt.Errorf("T1 restore: missing [T1] wrapper, got %q", string(payload))
			}
			trimmed := bytes.TrimPrefix(payload, []byte("[T1]"))
			trimmed = bytes.TrimSuffix(trimmed, []byte("[/T1]"))
			return trimmed, nil
		},
	)

	t2 := snapshot.PureTransformer(
		func(payload []byte) ([]byte, error) {
			return append([]byte("[T2]"), append(payload, []byte("[/T2]")...)...), nil
		},
		func(payload []byte) ([]byte, error) {
			if !bytes.HasPrefix(payload, []byte("[T2]")) || !bytes.HasSuffix(payload, []byte("[/T2]")) {
				return nil, fmt.Errorf("T2 restore: missing [T2] wrapper, got %q", string(payload))
			}
			trimmed := bytes.TrimPrefix(payload, []byte("[T2]"))
			trimmed = bytes.TrimSuffix(trimmed, []byte("[/T2]"))
			return trimmed, nil
		},
	)

	cfg := defaultTestConfig()
	cfg.Transformers = []snapshot.PayloadTransformer{t1, t2}

	var storedSnapshot snapshot.Snapshot
	snapStore := &mockSnapshotStore{
		putFunc: func(_ context.Context, _ pgx.Tx, snap *snapshot.Snapshot) error {
			storedSnapshot = *snap
			return nil
		},
		getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
			return storedSnapshot, nil
		},
	}

	reader := &mockStreamReader{
		readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
			if fromVersion != nil && toVersion != nil && *fromVersion == 3 && *toVersion == 3 {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamType: streamType, StreamID: streamID, StreamVersion: 3}},
				}, nil
			}
			return store.Stream{StreamType: streamType, StreamID: streamID}, nil
		},
	}

	repo, err := snapshot.NewRepository(reader, snapStore, cfg)
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	if err := repo.Save(ctx, nil, "user-order", 3, &userState{ID: "user-order", Name: "OrderTest"}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	storedStr := string(storedSnapshot.Payload)
	if !strings.HasPrefix(storedStr, "[T2][T1]") || !strings.HasSuffix(storedStr, "[/T1][/T2]") {
		t.Fatalf("expected stored payload wrapped as [T2][T1]...[/T1][/T2], got %q", storedStr)
	}

	res, err := repo.Load(ctx, nil, "user-order")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if res.State.Name != "OrderTest" {
		t.Errorf("expected state name 'OrderTest', got %q", res.State.Name)
	}
}

func TestRepository_Transformers_WithUpcasters(t *testing.T) {
	ctx := context.Background()

	gt := mustGzip(t)

	s1Plaintext := []byte(`{"id":"u-upcast","name":"OldName"}`)
	s1Compressed, err := gt.Transform(ctx, nil, snapshot.PayloadMeta{}, s1Plaintext)
	if err != nil {
		t.Fatalf("compress s1: %v", err)
	}

	snapStore := &mockSnapshotStore{
		getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
			return snapshot.Snapshot{
				StreamType:    streamType,
				StreamID:      streamID,
				StreamVersion: 5,
				SchemaVersion: 1,
				Payload:       s1Compressed,
			}, nil
		},
	}

	reader := &mockStreamReader{
		readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
			if fromVersion != nil && toVersion != nil && *fromVersion == 5 && *toVersion == 5 {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamType: streamType, StreamID: streamID, StreamVersion: 5}},
				}, nil
			}
			return store.Stream{StreamType: streamType, StreamID: streamID}, nil
		},
	}

	var upcasterReceivedPayload []byte
	cfg := defaultTestConfig()
	cfg.SchemaVersion = 2
	cfg.Transformers = []snapshot.PayloadTransformer{mustGzip(t)}
	cfg.Upcasters = map[int]snapshot.Upcaster{
		1: func(_ int, payload []byte) ([]byte, error) {
			upcasterReceivedPayload = payload
			var data map[string]any
			if err := json.Unmarshal(payload, &data); err != nil {
				return nil, fmt.Errorf("upcaster received non-JSON/compressed payload: %w", err)
			}
			name, ok := data["name"].(string)
			if !ok {
				return nil, errors.New("name field is not a string")
			}
			data["name"] = name + "Upcasted"
			return json.Marshal(data)
		},
	}

	repo, err := snapshot.NewRepository(reader, snapStore, cfg)
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	res, err := repo.Load(ctx, nil, "u-upcast")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !res.SnapshotHit {
		t.Errorf("expected SnapshotHit = true")
	}
	if !res.Upcasted {
		t.Errorf("expected Upcasted = true")
	}
	if res.SnapshotSchemaVersion != 1 {
		t.Errorf("expected SnapshotSchemaVersion = 1, got %d", res.SnapshotSchemaVersion)
	}
	if res.State.Name != "OldNameUpcasted" {
		t.Errorf("expected 'OldNameUpcasted', got %q", res.State.Name)
	}
	if !bytes.Equal(upcasterReceivedPayload, s1Plaintext) {
		t.Errorf("expected upcaster to receive plaintext %q, got %q", string(s1Plaintext), string(upcasterReceivedPayload))
	}
}

func TestRepository_PayloadMeta_And_Tx_Propagation(t *testing.T) {
	ctx := context.Background()
	tx := &mockTx{id: "tx-meta"}

	t.Run("Save passes config.SchemaVersion and tx to Encode and Transform", func(t *testing.T) {
		var encodeMeta, transformMeta snapshot.PayloadMeta
		var encodeTx, transformTx pgx.Tx

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 3
		cfg.Codec = snapshot.FuncCodec(
			func(_ context.Context, gotTx pgx.Tx, meta snapshot.PayloadMeta, s *userState) ([]byte, error) {
				encodeTx = gotTx
				encodeMeta = meta
				return json.Marshal(s)
			},
			nil,
		)
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(
				func(_ context.Context, gotTx pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
					transformTx = gotTx
					transformMeta = meta
					return payload, nil
				},
				nil,
			),
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamVersion: 7}},
				}, nil
			},
		}

		repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		if err := repo.Save(ctx, tx, "u-meta", 7, &userState{ID: "u-meta", Name: "Alice"}); err != nil {
			t.Fatalf("Save failed: %v", err)
		}

		wantMeta := snapshot.PayloadMeta{
			StreamType:    "User",
			StreamID:      "u-meta",
			StreamVersion: 7,
			SchemaVersion: 3,
		}
		if encodeTx != tx || transformTx != tx {
			t.Errorf("expected tx %v to be forwarded to Encode (%v) and Transform (%v)", tx, encodeTx, transformTx)
		}
		if encodeMeta != wantMeta {
			t.Errorf("Encode meta mismatch: got %+v, want %+v", encodeMeta, wantMeta)
		}
		if transformMeta != wantMeta {
			t.Errorf("Transform meta mismatch: got %+v, want %+v", transformMeta, wantMeta)
		}
	})

	t.Run("Load passes snap.SchemaVersion to Restore and config.SchemaVersion to Decode", func(t *testing.T) {
		var restoreMeta, decodeMeta snapshot.PayloadMeta
		var restoreTx, decodeTx pgx.Tx

		v1Payload, err := json.Marshal(&userState{ID: "u-meta", Name: "Alice"})
		if err != nil {
			t.Fatalf("marshal v1 payload: %v", err)
		}

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
				// Simulate a mock store returning stale/missing StreamType/StreamID fields to prove
				// Repository populates PayloadMeta from config.StreamType and requested id.
				return snapshot.Snapshot{
					StreamVersion: 5,
					SchemaVersion: 1,
					Payload:       append([]byte("aad:"), v1Payload...),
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

		cfg := defaultTestConfig()
		cfg.SchemaVersion = 3
		cfg.Upcasters = map[int]snapshot.Upcaster{
			1: func(_ int, p []byte) ([]byte, error) { return p, nil },
			2: func(_ int, p []byte) ([]byte, error) { return p, nil },
		}
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(
				nil,
				func(_ context.Context, gotTx pgx.Tx, meta snapshot.PayloadMeta, payload []byte) ([]byte, error) {
					restoreTx = gotTx
					restoreMeta = meta
					return bytes.TrimPrefix(payload, []byte("aad:")), nil
				},
			),
		}
		cfg.Codec = snapshot.FuncCodec(
			nil,
			func(_ context.Context, gotTx pgx.Tx, meta snapshot.PayloadMeta, payload []byte) (*userState, error) {
				decodeTx = gotTx
				decodeMeta = meta
				var s userState
				if err := json.Unmarshal(payload, &s); err != nil {
					return nil, err
				}
				return &s, nil
			},
		)

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, tx, "u-meta")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if !res.SnapshotHit || !res.Upcasted {
			t.Fatalf("expected SnapshotHit=true and Upcasted=true, got hit=%v, upcasted=%v", res.SnapshotHit, res.Upcasted)
		}

		wantRestoreMeta := snapshot.PayloadMeta{
			StreamType:    "User",
			StreamID:      "u-meta",
			StreamVersion: 5,
			SchemaVersion: 1,
		}
		wantDecodeMeta := snapshot.PayloadMeta{
			StreamType:    "User",
			StreamID:      "u-meta",
			StreamVersion: 5,
			SchemaVersion: 3,
		}
		if restoreTx != tx || decodeTx != tx {
			t.Errorf("expected tx %v to be forwarded to Restore (%v) and Decode (%v)", tx, restoreTx, decodeTx)
		}
		if restoreMeta != wantRestoreMeta {
			t.Errorf("Restore meta mismatch: got %+v, want %+v", restoreMeta, wantRestoreMeta)
		}
		if decodeMeta != wantDecodeMeta {
			t.Errorf("Decode meta mismatch: got %+v, want %+v", decodeMeta, wantDecodeMeta)
		}
	})
}

func TestRepository_Transformers_ErrorHandling(t *testing.T) {
	ctx := context.Background()

	t.Run("Save returns error when transformer fails", func(t *testing.T) {
		putCalled := false
		snapStore := &mockSnapshotStore{
			putFunc: func(_ context.Context, _ pgx.Tx, _ *snapshot.Snapshot) error {
				putCalled = true
				return nil
			},
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _, _ *int64) (store.Stream, error) {
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamType: streamType, StreamID: streamID, StreamVersion: 1}},
				}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.PureTransformer(
				func(_ []byte) ([]byte, error) {
					return nil, errors.New("simulated transform failure")
				},
				func(payload []byte) ([]byte, error) {
					return payload, nil
				},
			),
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		err = repo.Save(ctx, nil, "u-1", 1, &userState{ID: "u-1", Name: "Test"})
		if err == nil || !strings.Contains(err.Error(), "transformer 0 failed to transform snapshot payload") {
			t.Errorf("expected transformer error on save, got: %v", err)
		}
		if putCalled {
			t.Errorf("expected snapshot store Put not to be called on transform failure")
		}
	})

	t.Run("Load falls back to stream replay on restore error by default", func(t *testing.T) {
		var rejectedReason string
		var rejectedErr error

		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 10,
					SchemaVersion: 1,
					Payload:       []byte("corrupt-data"),
				}, nil
			},
		}

		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				if fromVersion == nil {
					evPayload, err := json.Marshal(userEvent{Name: "ReplayedFromEvents"})
					if err != nil {
						return store.Stream{}, err
					}
					return store.Stream{
						StreamType: streamType,
						StreamID:   streamID,
						Events: []store.PersistedEvent{
							{StreamType: streamType, StreamID: streamID, StreamVersion: 1, Payload: evPayload},
						},
					}, nil
				}
				return store.Stream{StreamType: streamType, StreamID: streamID}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.Transformers = []snapshot.PayloadTransformer{mustGzip(t)}
		cfg.OnSnapshotRejected = func(_ context.Context, _, reason string, err error) {
			rejectedReason = reason
			rejectedErr = err
		}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(ctx, nil, "u-corrupt")
		if err != nil {
			t.Fatalf("Load fallback failed: %v", err)
		}
		if res.SnapshotHit {
			t.Errorf("expected SnapshotHit = false")
		}
		if res.State.Name != "ReplayedFromEvents" {
			t.Errorf("expected state from replay 'ReplayedFromEvents', got %q", res.State.Name)
		}
		if !strings.Contains(rejectedReason, "transformer 0 failed to restore snapshot payload") {
			t.Errorf("expected rejected reason for transformer restore, got %q", rejectedReason)
		}
		if rejectedErr == nil {
			t.Errorf("expected non-nil rejectedErr")
		}
	})

	t.Run("Load fails fast on restore error when FailOnCorruptSnapshot=true", func(t *testing.T) {
		snapStore := &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 10,
					SchemaVersion: 1,
					Payload:       []byte("corrupt-data"),
				}, nil
			},
		}

		reader := &mockStreamReader{}
		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = true
		cfg.Transformers = []snapshot.PayloadTransformer{mustGzip(t)}

		repo, err := snapshot.NewRepository(reader, snapStore, cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		_, err = repo.Load(ctx, nil, "u-corrupt")
		if err == nil || !strings.Contains(err.Error(), "transformer 0 failed to restore snapshot payload") {
			t.Errorf("expected error containing 'transformer 0 failed to restore snapshot payload', got: %v", err)
		}
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected error wrapping ErrCorruptSnapshot, got: %v", err)
		}
	})
}
