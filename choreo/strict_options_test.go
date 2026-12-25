package choreo_test

import (
	"testing"
	"time"

	"eventsalsa.dev/choreo"
)

func TestCanonicalize_StrictCompileOptions(t *testing.T) {
	t.Parallel()

	raw := []choreo.RawNode{
		{
			ID:      "n1",
			TraceID: "t1",
			BC:      "ordering",
			Kind:    choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
			Metadata: map[string]any{
				"traceNote": "drop-me",
				"keep":      "yes",
			},
		},
	}

	rejectCases := []struct {
		name string
		opts []choreo.CompileOption
	}{
		{name: "nil option", opts: []choreo.CompileOption{nil}},
		{name: "empty canonical timestamp", opts: []choreo.CompileOption{choreo.WithCanonicalTimestamp("")}},
		{name: "whitespace canonical timestamp", opts: []choreo.CompileOption{choreo.WithCanonicalTimestamp("   \t  ")}},
		{name: "zero max causal depth", opts: []choreo.CompileOption{choreo.WithMaxCausalDepth(0)}},
		{name: "negative max causal depth", opts: []choreo.CompileOption{choreo.WithMaxCausalDepth(-5)}},
		{name: "empty scrub keys slice", opts: []choreo.CompileOption{choreo.WithScrubKeys()}},
		{name: "blank scrub key", opts: []choreo.CompileOption{choreo.WithScrubKeys("   ")}},
		{name: "mixed valid and blank scrub key", opts: []choreo.CompileOption{choreo.WithScrubKeys("valid", "")}},
		{name: "valid followed by nil option", opts: []choreo.CompileOption{choreo.WithLiveTimestamps(), nil}},
	}
	for _, tc := range rejectCases {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := choreo.Canonicalize(raw, tc.opts...); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	t.Run("accept valid options", func(t *testing.T) {
		t.Parallel()
		const wantTS = "2026-06-01T12:00:00Z"
		snap, err := choreo.Canonicalize(
			raw,
			choreo.WithCanonicalTimestamp(wantTS),
			choreo.WithMaxCausalDepth(8),
			choreo.WithScrubKeys("  traceNote  "),
			choreo.WithPruneSupersededRetries(),
		)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if snap.GeneratedAt != wantTS || snap.Nodes[0].Timestamp != wantTS {
			t.Fatalf("timestamps = (generated=%q node=%q), want %q", snap.GeneratedAt, snap.Nodes[0].Timestamp, wantTS)
		}
		if _, exists := snap.Nodes[0].Metadata["traceNote"]; exists {
			t.Fatalf("expected traceNote scrubbed, got %+v", snap.Nodes[0].Metadata)
		}
		if snap.Nodes[0].Metadata["keep"] != "yes" {
			t.Fatalf("expected keep preserved, got %+v", snap.Nodes[0].Metadata)
		}
	})

	t.Run("accept live timestamps", func(t *testing.T) {
		t.Parallel()
		if _, err := choreo.Canonicalize(raw, choreo.WithLiveTimestamps()); err != nil {
			t.Fatalf("Canonicalize(WithLiveTimestamps): %v", err)
		}
	})
}

func TestNewRecorder_StrictOptions(t *testing.T) {
	t.Parallel()

	rejectCases := []struct {
		name string
		opts []choreo.RecorderOption
	}{
		{name: "nil option", opts: []choreo.RecorderOption{nil}},
		{name: "nil clock", opts: []choreo.RecorderOption{choreo.WithRecorderClock(nil)}},
		{name: "empty raw dir", opts: []choreo.RecorderOption{choreo.WithRawDir("")}},
		{name: "whitespace raw dir", opts: []choreo.RecorderOption{choreo.WithRawDir("  \n\t ")}},
		{name: "valid followed by invalid option", opts: []choreo.RecorderOption{choreo.WithRawDir("/tmp/raw"), nil}},
	}
	for _, tc := range rejectCases {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if rec, err := choreo.NewRecorder(tc.opts...); err == nil || rec != nil {
				t.Fatalf("NewRecorder(%s) = (%v, %v), want (nil, error)", tc.name, rec, err)
			}
		})
	}

	t.Run("accept valid options", func(t *testing.T) {
		t.Parallel()
		fixed := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
		rec, err := choreo.NewRecorder(
			choreo.WithRecorderClock(func() time.Time { return fixed }),
			choreo.WithRawDir("  /tmp/choreo-raw  "),
		)
		if err != nil || rec == nil {
			t.Fatalf("NewRecorder valid = (%v, %v), want non-nil recorder and nil error", rec, err)
		}
	})
}
