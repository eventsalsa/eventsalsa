package snapshot

import (
	"errors"
	"fmt"
	"math"
)

// ErrInvalidSnapshotInterval indicates EveryNEvents was called with a non-positive interval (n <= 0).
var ErrInvalidSnapshotInterval = errors.New("snapshot interval must be > 0")

// ErrNilPolicy indicates ShouldSnapshot was called with a nil Policy.
var ErrNilPolicy = errors.New("snapshot policy cannot be nil")

// Policy evaluates whether a snapshot should be persisted following an append operation.
// It receives the stream version at load time, the snapshot version at load time (0 if miss),
// and the number of events appended to the stream.
type Policy func(streamVersionAtLoad, snapshotVersionAtLoad int64, appendedCount int64) bool

// EveryNEvents returns a policy that triggers a snapshot whenever the number of events
// since the last snapshot (including newly appended events) is greater than or equal to n.
// It returns an error wrapping ErrInvalidSnapshotInterval when n <= 0.
func EveryNEvents(n int64) (Policy, error) {
	if n <= 0 {
		return nil, fmt.Errorf("%w (got %d)", ErrInvalidSnapshotInterval, n)
	}
	return func(streamVersionAtLoad, snapshotVersionAtLoad int64, appendedCount int64) bool {
		// Compare (streamVersionAtLoad + appendedCount) >= (snapshotVersionAtLoad + n)
		// in exact radix-2^63 signed pairs to avoid int64 overflow or underflow.
		lhsHi, lhsLo := addInt64Pair(streamVersionAtLoad, appendedCount)
		rhsHi, rhsLo := addInt64Pair(snapshotVersionAtLoad, n)
		return lhsHi > rhsHi || (lhsHi == rhsHi && lhsLo >= rhsLo)
	}, nil
}

// addInt64Pair returns (hi, lo) such that a+b == hi*2^63 + lo with 0 <= lo <= math.MaxInt64.
func addInt64Pair(a, b int64) (hi, lo int64) {
	ha, la := splitInt64(a)
	hb, lb := splitInt64(b)
	hi = ha + hb
	if la > math.MaxInt64-lb {
		return hi + 1, la - (math.MaxInt64 - lb) - 1
	}
	return hi, la + lb
}

func splitInt64(v int64) (hi, lo int64) {
	if v < 0 {
		return -1, v - math.MinInt64
	}
	return 0, v
}

// Never returns a policy that never triggers a snapshot.
func Never() Policy {
	return func(_, _, _ int64) bool { return false }
}

// ShouldSnapshot evaluates whether the given policy triggers a snapshot after appending appendedCount events.
// It returns ErrNilPolicy when policy is nil.
func (r Result[T]) ShouldSnapshot(policy Policy, appendedCount int64) (bool, error) {
	if policy == nil {
		return false, ErrNilPolicy
	}
	return policy(r.StreamVersion, r.SnapshotVersion, appendedCount), nil
}
