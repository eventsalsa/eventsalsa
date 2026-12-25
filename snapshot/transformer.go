package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"

	"github.com/jackc/pgx/v5"
)

// PayloadTransformer transforms raw snapshot payload bytes on write and read paths.
// Examples include wire compression (e.g. Gzip), envelope encryption, or framing.
// Transformers operate strictly outside the schema versioning boundary; upcasters always
// operate on restored plaintext bytes.
type PayloadTransformer interface {
	// Transform applies the transformation to plaintext payload bytes before storage (e.g., compress).
	Transform(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)

	// Restore reverses the transformation on stored bytes to produce plaintext bytes (e.g., decompress).
	Restore(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)
}

const defaultMaxGzipDecompressedBytes = 64 << 20 // 64 MiB safety cap against decompression bombs (G110).

type gzipTransformer struct {
	level         int
	maxDecompress int64
}

func validateGzipLevel(level int) error {
	if level < gzip.HuffmanOnly || level > gzip.BestCompression {
		return fmt.Errorf(
			"gzip compression level must be between %d and %d (got %d)",
			gzip.HuffmanOnly,
			gzip.BestCompression,
			level,
		)
	}
	return nil
}

// Gzip returns a PayloadTransformer that compresses payloads using gzip.
// At most one compression level can be provided (defaulting to gzip.DefaultCompression).
// It returns an error if more than one level is passed or if the level is outside
// [gzip.HuffmanOnly, gzip.BestCompression].
// Decompression is capped at 64 MiB by default to guard against decompression bombs;
// use GzipWithMaxBytes to customize the limit.
func Gzip(level ...int) (PayloadTransformer, error) {
	if len(level) > 1 {
		return nil, fmt.Errorf("gzip accepts at most 1 compression level (got %d)", len(level))
	}
	lvl := gzip.DefaultCompression
	if len(level) == 1 {
		lvl = level[0]
	}
	return GzipWithMaxBytes(lvl, defaultMaxGzipDecompressedBytes)
}

// GzipWithMaxBytes returns a gzip PayloadTransformer with an explicit positive cap
// on decompressed payload size. It returns an error if level is outside
// [gzip.HuffmanOnly, gzip.BestCompression] or if maxBytes is <= 0.
func GzipWithMaxBytes(level int, maxBytes int64) (PayloadTransformer, error) {
	if err := validateGzipLevel(level); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("gzip max decompressed bytes must be > 0 (got %d)", maxBytes)
	}
	return &gzipTransformer{
		level:         level,
		maxDecompress: maxBytes,
	}, nil
}

func (g *gzipTransformer) Transform(_ context.Context, _ pgx.Tx, _ PayloadMeta, payload []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, g.level)
	if err != nil {
		return nil, fmt.Errorf("gzip new writer failed: %w", err)
	}
	if _, err := w.Write(payload); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("gzip write failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("gzip close failed: %w", err)
	}
	return buf.Bytes(), nil
}

func (g *gzipTransformer) Restore(_ context.Context, _ pgx.Tx, _ PayloadMeta, payload []byte) ([]byte, error) {
	if g.maxDecompress <= 0 {
		return nil, fmt.Errorf("gzip max decompressed bytes must be > 0 (got %d)", g.maxDecompress)
	}
	r, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("gzip new reader failed: %w", err)
	}

	limit := g.maxDecompress
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit = limit + 1
	}
	decompressed, readErr := io.ReadAll(io.LimitReader(r, readLimit))
	closeErr := r.Close()
	if readErr != nil {
		return nil, fmt.Errorf("gzip read failed: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("gzip close failed: %w", closeErr)
	}
	if int64(len(decompressed)) > limit {
		return nil, fmt.Errorf("gzip decompressed payload exceeds limit of %d bytes", limit)
	}
	return decompressed, nil
}

type funcTransformer struct {
	transform func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)
	restore   func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)
}

func (f *funcTransformer) Transform(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error) {
	if f.transform == nil {
		return nil, fmt.Errorf("transform func cannot be nil")
	}
	return f.transform(ctx, tx, meta, payload)
}

func (f *funcTransformer) Restore(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error) {
	if f.restore == nil {
		return nil, fmt.Errorf("restore func cannot be nil")
	}
	return f.restore(ctx, tx, meta, payload)
}

// FuncTransformer creates a PayloadTransformer from explicit transaction- and metadata-aware
// transform and restore functions.
func FuncTransformer(
	transform func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error),
	restore func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error),
) PayloadTransformer {
	return &funcTransformer{
		transform: transform,
		restore:   restore,
	}
}

// PureTransformer creates a PayloadTransformer from pure transform and restore functions
// that do not require context, transaction, or metadata access.
func PureTransformer(
	transform func(payload []byte) ([]byte, error),
	restore func(payload []byte) ([]byte, error),
) PayloadTransformer {
	var tr func(context.Context, pgx.Tx, PayloadMeta, []byte) ([]byte, error)
	if transform != nil {
		tr = func(_ context.Context, _ pgx.Tx, _ PayloadMeta, payload []byte) ([]byte, error) {
			return transform(payload)
		}
	}
	var rs func(context.Context, pgx.Tx, PayloadMeta, []byte) ([]byte, error)
	if restore != nil {
		rs = func(_ context.Context, _ pgx.Tx, _ PayloadMeta, payload []byte) ([]byte, error) {
			return restore(payload)
		}
	}
	return FuncTransformer(tr, rs)
}
