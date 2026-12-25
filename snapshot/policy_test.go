package snapshot_test

import (
	"math"
	"testing"

	"eventsalsa.dev/snapshot"
)

func TestSnapshotPolicy(t *testing.T) {
	t.Run("EveryNEvents", func(t *testing.T) {
		policy := snapshot.EveryNEvents(100)

		// 1. Not enough events: snapshot at v100, current at v150, 20 new events (total delta 50+20=70 < 100)
		res := snapshot.Result[*userState]{
			StreamVersion:   150,
			SnapshotVersion: 100,
			SnapshotHit:     true,
		}
		if res.ShouldSnapshot(policy, 20) {
			t.Errorf("expected EveryNEvents(100) to return false for 70 events delta")
		}

		// 2. Exactly reaches threshold: delta 50 + 50 appended = 100
		if !res.ShouldSnapshot(policy, 50) {
			t.Errorf("expected EveryNEvents(100) to return true for 100 events delta")
		}

		// 3. Multi-event batch jumps over threshold: delta 50 + 65 appended = 115 >= 100
		if !res.ShouldSnapshot(policy, 65) {
			t.Errorf("expected EveryNEvents(100) to return true for 115 events delta (batch jump)")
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
		if !noSnapRes.ShouldSnapshot(policy, 25) {
			t.Errorf("expected EveryNEvents(100) to return true for 105 events since inception")
		}

		// 6. Invalid n (<= 0) returns false
		zeroPolicy := snapshot.EveryNEvents(0)
		if res.ShouldSnapshot(zeroPolicy, 1000) {
			t.Errorf("expected EveryNEvents(0) to return false")
		}

		// 7. Nil policy returns false
		if res.ShouldSnapshot(nil, 1000) {
			t.Errorf("expected nil policy to return false")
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
			{
				name:            "negative threshold does not trigger snapshot",
				n:               -5,
				streamVersion:   100,
				snapshotVersion: 0,
				appendedCount:   100,
				want:            false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := snapshot.EveryNEvents(tc.n)(tc.streamVersion, tc.snapshotVersion, tc.appendedCount)
				if got != tc.want {
					t.Errorf("EveryNEvents(%d)(%d, %d, %d) = %v, want %v",
						tc.n, tc.streamVersion, tc.snapshotVersion, tc.appendedCount, got, tc.want)
				}
			})
		}
	})

	t.Run("Never", func(t *testing.T) {
		policy := snapshot.Never()
		res := snapshot.Result[*userState]{
			StreamVersion:   1000,
			SnapshotVersion: 0,
		}
		if res.ShouldSnapshot(policy, 1000) {
			t.Errorf("expected Never() to return false")
		}
	})
}
