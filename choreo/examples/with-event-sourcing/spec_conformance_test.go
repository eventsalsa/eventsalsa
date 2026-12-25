package witheventsourcing_test

import (
	"path/filepath"
	"slices"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

func TestChoreoSpecMatchesCommittedLiveTrace(t *testing.T) {
	t.Parallel()

	ws, parseDiags, err := spec.LoadPath("specs")
	if err != nil {
		t.Fatalf("LoadPath(specs): %v", err)
	}
	if len(parseDiags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", parseDiags)
	}

	lintDiags, err := lint.Analyze(ws, lint.Config{})
	if err != nil {
		t.Fatalf("lint.Analyze: %v", err)
	}
	if len(lintDiags) > 0 {
		t.Fatalf("unexpected lint diagnostics: %+v", lintDiags)
	}

	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	if len(compiled.Flows) == 0 || len(compiled.Nodes) == 0 {
		t.Fatalf("expected non-empty compiled spec snapshot")
	}

	live, err := choreo.ReadSnapshotFile(filepath.Join("artifacts", "choreography-trace.json"))
	if err != nil {
		t.Fatalf("ReadSnapshotFile: %v", err)
	}
	for _, n := range live.Nodes {
		if string(n.Kind) == "reactor" {
			t.Fatalf("committed trace still contains legacy reactor node: %+v", n)
		}
	}

	report, err := spec.Verify(ws, live, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("spec conformance failed with %d mismatch(es): %+v", len(report.Mismatches), report.Mismatches)
	}

	// Spec-to-trace structural diff must report zero drift on a conforming live trace.
	parityDiff, err := diff.Compare(compiled, live, diff.WithStructural())
	if err != nil {
		t.Fatalf("diff.Compare(compiled, live, WithStructural): %v", err)
	}
	s := parityDiff.Summary
	if s.AddedNodes != 0 || s.RemovedNodes != 0 || s.ChangedNodes != 0 || s.AddedEdges != 0 || s.RemovedEdges != 0 || s.TouchedFlows != 0 {
		t.Fatalf("expected +0/-0/~0 structural parity diff, got %+v", s)
	}

	// Verify catches drift between specs and the live trace.
	drifted := *live
	drifted.Nodes = slices.Clone(live.Nodes)
	drifted.Nodes = append(drifted.Nodes, choreo.Node{
		ID:      "undeclared-pol",
		TraceID: live.Nodes[0].TraceID,
		FlowKey: live.Nodes[0].FlowKey,
		BC:      "ordering",
		Kind:    choreo.KindPolicy,
		Name:    "UndeclaredPolicy",
	})
	driftReport, err := spec.Verify(ws, &drifted, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify(drifted): %v", err)
	}
	if driftReport.OK {
		t.Fatal("expected spec.Verify to reject undeclared node in drifted trace")
	}
	driftDiff, err := diff.Compare(compiled, &drifted, diff.WithStructural())
	if err != nil {
		t.Fatalf("diff.Compare(compiled, drifted, WithStructural): %v", err)
	}
	if driftDiff.Summary.AddedNodes == 0 {
		t.Fatalf("expected structural parity diff to detect undeclared node, got %+v", driftDiff.Summary)
	}
}
