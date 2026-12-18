package snapshot

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Codec converts a state value to and from its payload bytes within a transaction context.
type Codec[T any] interface {
	// Encode returns the serialized payload for state.
	Encode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, state T) ([]byte, error)

	// Decode returns the state deserialized from payload. meta provides the target
	// stream coordinates and schema version, allowing implementations to perform
	// transactional lookups or validate that the decoded state belongs to the requested stream.
	Decode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) (T, error)
}

type jsonCodec[T any] struct{}

func (j jsonCodec[T]) Encode(_ context.Context, _ pgx.Tx, _ PayloadMeta, state T) ([]byte, error) {
	return json.Marshal(state)
}

func (j jsonCodec[T]) Decode(_ context.Context, _ pgx.Tx, _ PayloadMeta, payload []byte) (T, error) {
	var state T
	if err := json.Unmarshal(payload, &state); err != nil {
		return state, err
	}
	return state, nil
}

// JSON returns a default Codec backed by standard library encoding/json.
// It handles both value and pointer state types and automatically honors
// json.Marshaler and json.Unmarshaler implementations.
func JSON[T any]() Codec[T] {
	return jsonCodec[T]{}
}

type funcCodec[T any] struct {
	encode func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, state T) ([]byte, error)
	decode func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) (T, error)
}

func (f funcCodec[T]) Encode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, state T) ([]byte, error) {
	if f.encode == nil {
		return nil, fmt.Errorf("encode func cannot be nil")
	}
	return f.encode(ctx, tx, meta, state)
}

func (f funcCodec[T]) Decode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) (T, error) {
	if f.decode == nil {
		var zero T
		return zero, fmt.Errorf("decode func cannot be nil")
	}
	return f.decode(ctx, tx, meta, payload)
}

// FuncCodec creates a Codec from explicit transaction- and metadata-aware encode and decode functions.
func FuncCodec[T any](
	encode func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, state T) ([]byte, error),
	decode func(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) (T, error),
) Codec[T] {
	return funcCodec[T]{
		encode: encode,
		decode: decode,
	}
}

// PureCodec creates a Codec from pure encode and decode functions that do not
// require context, transaction, or full metadata access.
// decode receives meta.StreamID so implementations can validate stream ownership.
func PureCodec[T any](
	encode func(state T) ([]byte, error),
	decode func(streamID string, payload []byte) (T, error),
) Codec[T] {
	var enc func(context.Context, pgx.Tx, PayloadMeta, T) ([]byte, error)
	if encode != nil {
		enc = func(_ context.Context, _ pgx.Tx, _ PayloadMeta, state T) ([]byte, error) {
			return encode(state)
		}
	}
	var dec func(context.Context, pgx.Tx, PayloadMeta, []byte) (T, error)
	if decode != nil {
		dec = func(_ context.Context, _ pgx.Tx, meta PayloadMeta, payload []byte) (T, error) {
			return decode(meta.StreamID, payload)
		}
	}
	return FuncCodec(enc, dec)
}
