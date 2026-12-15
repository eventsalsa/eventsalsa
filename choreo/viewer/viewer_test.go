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

func TestRenderActors_SnapshotAndDiff(t *testing.T) {
	t.Parallel()

	singleSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand,
			Name: "PlaceOrder", PublicCommand: true,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "cancel",
			BC: "ordering", Kind: choreo.KindCommand, Name: "CancelOrder", PublicCommand: true,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize single-actor: %v", err)
	}

	singleHTML, err := viewer.RenderSnapshot(singleSnap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot single-actor: %v", err)
	}
	singleStr := string(singleHTML)
	for _, want := range []string{
		`"actor":"Customer"`,
		`"data:image/svg+xml`,
		`buildActorStickyIcon`,
		`getActors`,
		`id="toggleActorStickies"`,
		`data-legend-kind="actor-sticky"`,
		`.actor-pill`,
	} {
		if !strings.Contains(singleStr, want) {
			t.Fatalf("single-actor rendered HTML missing %q", want)
		}
	}

	multiSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "run-customer",
			Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand,
			Name: "PlaceOrder", PublicCommand: true,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "run-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "run-support",
			Actor: "SupportAgent", BC: "ordering", Kind: choreo.KindCommand,
			Name: "PlaceOrder", PublicCommand: true,
		},
		{
			ID: "evt-2", ParentID: "cmd-2", TraceID: "t2", FlowKey: "run-support",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
		},
		{
			ID: "cmd-3", TraceID: "t3", FlowKey: "audit-multi",
			Actors: []string{"Admin", "Partner"}, BC: "audit", Kind: choreo.KindCommand,
			Name: "ExportAudit", PublicCommand: true,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize multi-actor: %v", err)
	}

	multiHTML, err := viewer.RenderSnapshot(multiSnap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot multi-actor: %v", err)
	}
	multiStr := string(multiHTML)
	for _, want := range []string{
		`"actor":"Customer"`,
		`"actor":"SupportAgent"`,
		`"actors":["Admin","Partner"]`,
		`buildUniqueRootDataset`,
		`"data:image/svg+xml`,
	} {
		if !strings.Contains(multiStr, want) {
			t.Fatalf("multi-actor rendered HTML missing %q", want)
		}
	}

	headSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			Actors: []string{"Admin", "Customer"}, BC: "ordering", Kind: choreo.KindCommand,
			Name: "PlaceOrder", PublicCommand: true,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "cancel",
			Actor: "SupportAgent", BC: "ordering", Kind: choreo.KindCommand,
			Name: "CancelOrder", PublicCommand: true,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize head-actor: %v", err)
	}

	actorDiff, err := diff.Compare(singleSnap, headSnap, diff.WithRefs("main", "feat/actors"))
	if err != nil {
		t.Fatalf("Compare actor diff: %v", err)
	}
	diffHTML, err := viewer.RenderDiff(actorDiff, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderDiff actor diff: %v", err)
	}
	diffStr := string(diffHTML)
	for _, want := range []string{
		`"mode":"diff"`,
		`"data:image/svg+xml`,
		`"actors":["Admin","Customer"]`,
		`"actor":"SupportAgent"`,
		`"before":"Customer"`,
		`"after":"Admin, Customer"`,
		`buildActorStickyIcon`,
	} {
		if !strings.Contains(diffStr, want) {
			t.Fatalf("actor diff rendered HTML missing %q", want)
		}
	}
}

func TestRenderProjectorsAndPolicies_SnapshotAndInspectorBadges(t *testing.T) {
	t.Parallel()

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindEvent, Name: "OrderPlaced",
		},
		{
			ID: "proj-inline", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindProjection, Name: "OrderSummary", ReadModel: "ordering.order_summaries",
			Operation: "upsert", Delivery: choreo.DeliveryInline,
		},
		{
			ID: "proj-async", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindProjection, Name: "OrderAnalytics", ReadModel: "ordering.order_analytics",
			Operation: "upsert", Delivery: choreo.DeliveryAsync,
		},
		{
			ID: "pol-email", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindPolicy, Name: "EmailNotificationPolicy",
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}

	rendered, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	html := string(rendered)
	for _, want := range []string{
		`data-legend-kind="policy"`,
		`node[visualKind = "policy"]`,
		`#d8b4fe`,
		`#7e22ce`,
		`node[visualKind = "projection"][delivery = "async"]`,
		`Read Model · Inline`,
		`Read Model · Async`,
		`"kind":"policy"`,
		`"delivery":"inline"`,
		`"delivery":"async"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("viewer HTML missing %q", want)
		}
	}
	if strings.Contains(html, `data-legend-kind="reactor"`) || strings.Contains(html, `node[visualKind = "reactor"]`) {
		t.Fatal("viewer HTML must not render legacy reactor legend or node styles")
	}
	if strings.Contains(html, "replaySafe") {
		t.Fatal("viewer HTML must not contain removed replaySafe property")
	}
}
