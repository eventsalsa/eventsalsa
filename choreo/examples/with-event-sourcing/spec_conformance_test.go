package witheventsourcing_test

import (
	"path/filepath"
	"testing"

	"eventsalsa.dev/choreo"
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

	lintDiags := lint.Analyze(ws, lint.Config{})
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

	report, err := spec.Verify(ws, live, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("spec conformance failed with %d mismatch(es): %+v", len(report.Mismatches), report.Mismatches)
	}
}
