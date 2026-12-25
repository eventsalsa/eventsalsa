package snapshot

import (
	"compress/gzip"
	"context"
	"strings"
	"testing"
)

func TestGzipTransformer_RestoreRejectsNonPositiveCap(t *testing.T) {
	ctx := context.Background()
	meta := PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 1, SchemaVersion: 1}

	gtValid, err := Gzip()
	if err != nil {
		t.Fatalf("Gzip failed: %v", err)
	}
	validCompressed, err := gtValid.Transform(ctx, nil, meta, []byte("small payload"))
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}

	for _, tc := range []struct {
		name    string
		maxCap  int64
		payload []byte
	}{
		{name: "zero cap with valid payload", maxCap: 0, payload: validCompressed},
		{name: "negative cap with valid payload", maxCap: -5, payload: validCompressed},
		{name: "zero cap with invalid payload", maxCap: 0, payload: []byte("not-gzip")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := &gzipTransformer{
				level:         gzip.DefaultCompression,
				maxDecompress: tc.maxCap,
			}
			_, err := gt.Restore(ctx, nil, meta, tc.payload)
			if err == nil || !strings.Contains(err.Error(), "must be > 0") {
				t.Fatalf("expected error containing 'must be > 0', got: %v", err)
			}
		})
	}
}

func TestGzipTransformer_TransformRejectsInvalidLevel(t *testing.T) {
	ctx := context.Background()
	meta := PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 1, SchemaVersion: 1}

	gt := &gzipTransformer{
		level:         9999,
		maxDecompress: defaultMaxGzipDecompressedBytes,
	}
	_, err := gt.Transform(ctx, nil, meta, []byte("data"))
	if err == nil || !strings.Contains(err.Error(), "gzip new writer failed") {
		t.Fatalf("expected gzip new writer error, got: %v", err)
	}
}
