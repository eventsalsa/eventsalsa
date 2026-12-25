package command

import (
	"math"
	"testing"
	"time"
)

func TestJitteredDelay_BoundsAndOverflowSafety(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		attempt    int
		base       time.Duration
		maxBackoff time.Duration
		wantMax    time.Duration
	}{
		{
			name:       "base at MaxInt64",
			attempt:    1,
			base:       math.MaxInt64,
			maxBackoff: math.MaxInt64,
			wantMax:    math.MaxInt64,
		},
		{
			name:       "doubled base clamped to MaxInt64",
			attempt:    2,
			base:       math.MaxInt64/2 + 1,
			maxBackoff: math.MaxInt64,
			wantMax:    math.MaxInt64,
		},
		{
			name:       "half MaxInt64 clamped to MaxInt64",
			attempt:    2,
			base:       math.MaxInt64 / 2,
			maxBackoff: math.MaxInt64,
			wantMax:    math.MaxInt64,
		},
		{
			name:       "high attempt shift clamped to MaxInt64",
			attempt:    31,
			base:       math.MaxInt64 / 4,
			maxBackoff: math.MaxInt64,
			wantMax:    math.MaxInt64,
		},
		{
			name:       "zero base returns zero",
			attempt:    1,
			base:       0,
			maxBackoff: math.MaxInt64,
			wantMax:    0,
		},
		{
			name:       "negative base returns zero",
			attempt:    1,
			base:       -1,
			maxBackoff: math.MaxInt64,
			wantMax:    0,
		},
		{
			name:       "unit ceiling returns zero or one",
			attempt:    1,
			base:       1,
			maxBackoff: 1,
			wantMax:    1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for range 64 {
				d := jitteredDelay(tc.attempt, tc.base, tc.maxBackoff)
				if d < 0 || d > tc.wantMax {
					t.Fatalf("jitteredDelay(%d, %d, %d) = %d, want in [0, %d]", tc.attempt, tc.base, tc.maxBackoff, d, tc.wantMax)
				}
			}
		})
	}
}
