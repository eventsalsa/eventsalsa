package viewer_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/viewer"
)

func buildTestSnapshot(t *testing.T) *choreo.Snapshot {
	t.Helper()
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "cmd-1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true},
		{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced"},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	return snap
}

func TestRenderSnapshot_BundledAndCDN(t *testing.T) {
	t.Parallel()

	snap := buildTestSnapshot(t)

	bundled, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot bundled: %v", err)
	}
	bundledStr := string(bundled)
	if !strings.Contains(bundledStr, "cytoscape") || !strings.Contains(bundledStr, "snapAclsToBoundaries") || !strings.Contains(bundledStr, "attachBoundaryStickyListeners") || !strings.Contains(bundledStr, `id="flowFooter"`) || !strings.Contains(bundledStr, `id="toggleSnapGrid"`) || !strings.Contains(bundledStr, `id="toggleFlowGrouping"`) || !strings.Contains(bundledStr, "buildUniqueRootDataset") {
		t.Fatal("bundled viewer output missing embedded Cytoscape, fixed flow footer, or sticky ACL helpers")
	}
	if strings.Contains(bundledStr, "cdn.jsdelivr.net") {
		t.Fatal("bundled viewer must not emit external CDN URLs")
	}
	for _, forbidden := range []string{`"endpoint"`, "SUCCEEDED", "Bridge Labels", "ACL Boundary", `id="mode-badge"`, "flow-endpoint", "entrypoint"} {
		if strings.Contains(bundledStr, forbidden) {
			t.Fatalf("viewer output must not contain removed label %q", forbidden)
		}
	}

	cdn, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: false})
	if err != nil {
		t.Fatalf("RenderSnapshot CDN: %v", err)
	}
	if !strings.Contains(string(cdn), "cdn.jsdelivr.net/npm/cytoscape@") {
		t.Fatal("non-bundled viewer must emit pinned CDN URL")
	}

	d, err := diff.Compare(snap, snap, diff.WithRefs("main", "feat/test"))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	outPath := filepath.Join(t.TempDir(), "diff.html")
	if writeErr := viewer.RenderDiffFile(outPath, d, viewer.Options{BundleAssets: true}); writeErr != nil {
		t.Fatalf("RenderDiffFile: %v", writeErr)
	}
	raw, readErr := os.ReadFile(outPath)
	if readErr != nil || !strings.Contains(string(raw), `"mode":"diff"`) {
		t.Fatalf("expected valid diff HTML payload in %s", outPath)
	}
}
