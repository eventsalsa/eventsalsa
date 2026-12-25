package snapshot_test

import (
	"errors"
	"math"
	"testing"

	"eventsalsa.dev/snapshot"
)

func TestSnapshotPolicy(t *testing.T) {
	t.Run("EveryNEvents", func(t *testing.T) {
		policy, err := snapshot.EveryNEvents(100)
		if err != nil {
			t.Fatalf("EveryNEvents(100) unexpected error: %v", err)
		}

		// 1. Not enough events: snapshot at v100, current at v150, 20 new events (total delta 50+20=70 < 100)
		res := snapshot.Result[*userState]{
			StreamVersion:   150,
			SnapshotVersion: 100,
			SnapshotHit:     true,
		}
		if got, err := res.ShouldSnapshot(policy, 20); err != nil || got {
			t.Errorf("ShouldSnapshot(policy, 20) = (%v, %v), want (false, nil)", got, err)
		}

		// 2. Exactly reaches threshold: delta 50 + 50 appended = 100
		if got, err := res.ShouldSnapshot(policy, 50); err != nil || !got {
			t.Errorf("ShouldSnapshot(policy, 50) = (%v, %v), want (true, nil)", got, err)
		}

		// 3. Multi-event batch jumps over threshold: delta 50 + 65 appended = 115 >= 100
		if got, err := res.ShouldSnapshot(policy, 65); err != nil || !got {
			t.Errorf("ShouldSnapshot(policy, 65) = (%v, %v), want (true, nil)", got, err)
		}

		// 4. Direct policy call
		if !policy(150, 100, 65) {
			t.Errorf("expected direct policy call to return true")
		}

		// 5. No snapshot loaded: snapshotVersion=0, streamVersion=80, 25 appended = 105 >= 100
		noSnapRes := snapshot.Result[*userState]{
			StreamVersion:   80,
			SnapshotVersion: 0,
			SnapshotHit:     false,
		}
		if got, err := noSnapRes.ShouldSnapshot(policy, 25); err != nil || !got {
			t.Errorf("ShouldSnapshot(policy, 25) = (%v, %v), want (true, nil)", got, err)
		}

		// 6. Invalid n (<= 0) returns ErrInvalidSnapshotInterval
		for _, badN := range []int64{0, -1, math.MinInt64} {
			p, err := snapshot.EveryNEvents(badN)
			if p != nil || !errors.Is(err, snapshot.ErrInvalidSnapshotInterval) {
				t.Errorf("EveryNEvents(%d) = (%v, %v), want (nil, ErrInvalidSnapshotInterval)", badN, p, err)
			}
		}

		// 7. Nil policy returns ErrNilPolicy
		if got, err := res.ShouldSnapshot(nil, 1000); got || !errors.Is(err, snapshot.ErrNilPolicy) {
			t.Errorf("ShouldSnapshot(nil, 1000) = (%v, %v), want (false, ErrNilPolicy)", got, err)
		}
	})

	t.Run("EveryNEvents overflow and boundary cases", func(t *testing.T) {
		tests := []struct {
			name            string
			n               int64
			streamVersion   int64
			snapshotVersion int64
			appendedCount   int64
			want            bool
		}{
			{
				name:            "addition overflow triggers snapshot",
				n:               10,
				streamVersion:   math.MaxInt64,
				snapshotVersion: 0,
				appendedCount:   1,
				want:            true,
			},
			{
				name:            "subtraction overflow with negative snapshot version triggers snapshot",
				n:               10,
				streamVersion:   math.MaxInt64,
				snapshotVersion: -1,
				appendedCount:   0,
				want:            true,
			},
			{
				name:            "subtraction overflow with MinInt64 snapshot version triggers snapshot",
				n:               10,
				streamVersion:   0,
				snapshotVersion: math.MinInt64,
				appendedCount:   0,
				want:            true,
			},
			{
				name:            "negative underflow does not trigger snapshot",
				n:               1,
				streamVersion:   math.MinInt64,
				snapshotVersion: math.MaxInt64,
				appendedCount:   1,
				want:            false,
			},
			{
				name:            "MaxInt64 stream version offset by MinInt64 appended does not trigger",
				n:               1,
				streamVersion:   math.MaxInt64,
				snapshotVersion: 0,
				appendedCount:   math.MinInt64,
				want:            false,
			},
			{
				name:            "exact threshold at MaxInt64 triggers snapshot",
				n:               math.MaxInt64,
				streamVersion:   math.MaxInt64,
				snapshotVersion: math.MinInt64,
				appendedCount:   math.MinInt64,
				want:            true,
			},
			{
				name:            "inverted versions offset past threshold trigger snapshot",
				n:               10,
				streamVersion:   5,
				snapshotVersion: 10,
				appendedCount:   20,
				want:            true,
			},
			{
				name:            "inverted versions reaching exact threshold trigger snapshot",
				n:               10,
				streamVersion:   5,
				snapshotVersion: 10,
				appendedCount:   15,
				want:            true,
			},
			{
				name:            "inverted versions below threshold do not trigger snapshot",
				n:               10,
				streamVersion:   5,
				snapshotVersion: 10,
				appendedCount:   10,
				want:            false,
			},
			{
				name:            "negative appended count below threshold does not trigger snapshot",
				n:               10,
				streamVersion:   100,
				snapshotVersion: 0,
				appendedCount:   -95,
				want:            false,
			},
			{
				name:            "existing delta meeting threshold with zero appended triggers snapshot",
				n:               10,
				streamVersion:   15,
				snapshotVersion: 0,
				appendedCount:   0,
				want:            true,
			},
			{
				name:            "zero delta does not trigger snapshot",
				n:               1,
				streamVersion:   0,
				snapshotVersion: 0,
				appendedCount:   0,
				want:            false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				policy, err := snapshot.EveryNEvents(tc.n)
				if err != nil {
					t.Fatalf("EveryNEvents(%d) unexpected error: %v", tc.n, err)
				}
				got := policy(tc.streamVersion, tc.snapshotVersion, tc.appendedCount)
				if got != tc.want {
					t.Errorf("EveryNEvents(%d)(%d, %d, %d) = %v, want %v",
						tc.n, tc.streamVersion, tc.snapshotVersion, tc.appendedCount, got, tc.want)
				}
			})
		}

		t.Run("negative threshold returns ErrInvalidSnapshotInterval", func(t *testing.T) {
			policy, err := snapshot.EveryNEvents(-5)
			if policy != nil || !errors.Is(err, snapshot.ErrInvalidSnapshotInterval) {
				t.Fatalf("EveryNEvents(-5) = (%v, %v), want (nil, ErrInvalidSnapshotInterval)", policy, err)
			}
		})
	})

	t.Run("Never", func(t *testing.T) {
		policy := snapshot.Never()
		res := snapshot.Result[*userState]{
			StreamVersion:   1000,
			SnapshotVersion: 0,
		}
		if got, err := res.ShouldSnapshot(policy, 1000); err != nil || got {
			t.Errorf("ShouldSnapshot(Never(), 1000) = (%v, %v), want (false, nil)", got, err)
		}
	})
}
