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
	if s1.Nodes[0].Error != "alpha rejected" || s1.Nodes[1].Error != "zeta rejected" {
		t.Fatalf("expected sorted errors [alpha rejected, zeta rejected], got [%q, %q]", s1.Nodes[0].Error, s1.Nodes[1].Error)
	}
	if s1.Nodes[0].ID == s1.Nodes[1].ID {
		t.Fatalf("expected distinct canonical IDs for sibling rejected probes, both got %q", s1.Nodes[0].ID)
	}
	for i := range s1.Nodes {
		if s1.Nodes[i].ID != s2.Nodes[i].ID || s1.Nodes[i].Error != s2.Nodes[i].Error {
			t.Fatalf("nondeterministic rejected probe ordering at %d: %+v vs %+v", i, s1.Nodes[i], s2.Nodes[i])
		}
	}

	// Whitespace-padded error text sorts identically to trimmed text.
	probeAPadded := probeA
	probeAPadded.Error = "  alpha rejected  "
	sTrimmed, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeAPadded})
	if err != nil {
		t.Fatalf("Canonicalize sTrimmed: %v", err)
	}
	if len(sTrimmed.Nodes) != 2 || sTrimmed.Nodes[0].ID != s1.Nodes[0].ID || sTrimmed.Nodes[1].ID != s1.Nodes[1].ID {
		t.Fatalf("trimmed error sorting diverged: %+v vs %+v", sTrimmed.Nodes, s1.Nodes)
	}

	// Adding a third middle error inserts deterministically in sorted position.
	probeM := probeA
	probeM.ID = "m"
	probeM.TraceID = "t3"
	probeM.Error = "beta rejected"
	sThree, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeM, probeA})
	if err != nil {
		t.Fatalf("Canonicalize sThree: %v", err)
	}
	wantThree := []string{"alpha rejected", "beta rejected", "zeta rejected"}
	if len(sThree.Nodes) != len(wantThree) {
		t.Fatalf("expected 3 rejected probes, got %d", len(sThree.Nodes))
	}
	for i, want := range wantThree {
		if sThree.Nodes[i].Error != want {
			t.Fatalf("three-probe order[%d] = %q, want %q", i, sThree.Nodes[i].Error, want)
		}
	}

	// Duplicate and empty errors survive deterministically without colliding.
	empty1 := probeA
	empty1.ID = "e1"
	empty1.TraceID = "te1"
	empty1.Error = ""
	dupA := probeA
	dupA.ID = "a2"
	dupA.TraceID = "ta2"
	sDup, err := choreo.Canonicalize([]choreo.RawNode{dupA, empty1, probeA})
	if err != nil {
		t.Fatalf("Canonicalize sDup: %v", err)
	}
	sDupRev, err := choreo.Canonicalize([]choreo.RawNode{empty1, probeA, dupA})
	if err != nil {
		t.Fatalf("Canonicalize sDupRev: %v", err)
	}
	if len(sDup.Nodes) != 3 || len(sDupRev.Nodes) != 3 {
		t.Fatalf("expected 3 nodes (empty + duplicate errors), got %d / %d", len(sDup.Nodes), len(sDupRev.Nodes))
	}
	// '|' (ASCII 124) sorts after lowercase letters, so non-empty errors precede empty ones deterministically.
	if sDup.Nodes[0].Error != "alpha rejected" || sDup.Nodes[1].Error != "alpha rejected" || sDup.Nodes[2].Error != "" {
		t.Fatalf("unexpected dup/empty order: %+v", sDup.Nodes)
	}
	for i := range sDup.Nodes {
		if sDup.Nodes[i].ID != sDupRev.Nodes[i].ID || sDup.Nodes[i].Error != sDupRev.Nodes[i].Error {
			t.Fatalf("dup/empty ordering differed under input reversal at %d: %+v vs %+v", i, sDup.Nodes[i], sDupRev.Nodes[i])
		}
	}
	if sDup.Nodes[0].ID == sDup.Nodes[1].ID || sDup.Nodes[1].ID == sDup.Nodes[2].ID {
		t.Fatalf("duplicate/empty rejected probes collided on ID: %+v", sDup.Nodes)
	}
}
