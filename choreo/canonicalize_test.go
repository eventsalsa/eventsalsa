package choreo_test

import (
	"testing"

	"eventsalsa.dev/choreo"
)

func TestCanonicalize_DeterministicRejectedProbeOrder(t *testing.T) {
	t.Parallel()

	probeA := choreo.RawNode{
		ID:            "a",
		TraceID:       "t1",
		FlowKey:       "rejects",
		BC:            "ordering",
		Kind:          choreo.KindCommand,
		Name:          "PlaceOrder",
		PublicCommand: true,
		Outcome:       choreo.OutcomeRejected,
		Error:         "alpha rejected",
	}
	probeB := choreo.RawNode{
		ID:            "b",
		TraceID:       "t2",
		FlowKey:       "rejects",
		BC:            "ordering",
		Kind:          choreo.KindCommand,
		Name:          "PlaceOrder",
		PublicCommand: true,
		Outcome:       choreo.OutcomeRejected,
		Error:         "zeta rejected",
	}

	s1, err := choreo.Canonicalize([]choreo.RawNode{probeA, probeB})
	if err != nil {
		t.Fatalf("Canonicalize s1: %v", err)
	}
	s2, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeA})
	if err != nil {
		t.Fatalf("Canonicalize s2: %v", err)
	}
	if len(s1.Nodes) != 2 || len(s2.Nodes) != 2 {
		t.Fatalf("expected 2 rejected nodes in each snapshot, got %d / %d", len(s1.Nodes), len(s2.Nodes))
	}
	for i := range s1.Nodes {
		if s1.Nodes[i].ID != s2.Nodes[i].ID || s1.Nodes[i].Error != s2.Nodes[i].Error {
			t.Fatalf("nondeterministic rejected probe ordering at %d: %+v vs %+v", i, s1.Nodes[i], s2.Nodes[i])
		}
	}
}
