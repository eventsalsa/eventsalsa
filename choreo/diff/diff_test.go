package diff_test

import (
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
)

func sampleSnapshot(t *testing.T, includeProjection, includeRemovedContract, alterMapping bool) *choreo.Snapshot {
	t.Helper()
	raw := []choreo.RawNode{
		{
			ID:      "ep-1",
			TraceID: "t1",
			FlowKey: "place-order",
			BC:      "ordering",
			Kind:    choreo.KindEndpoint,
			Name:    "POST /orders",
		},
		{
			ID:            "cmd-1",
			ParentID:      "ep-1",
			TraceID:       "t1",
			FlowKey:       "place-order",
			BC:            "ordering",
			Kind:          choreo.KindCommand,
			Name:          "PlaceOrder",
			PublicCommand: true,
		},
		{
			ID:       "evt-1",
			ParentID: "cmd-1",
			TraceID:  "t1",
			FlowKey:  "place-order",
			BC:       "ordering",
			Kind:     choreo.KindEvent,
			Name:     "OrderPlaced",
		},
	}
	if includeProjection {
		raw = append(raw, choreo.RawNode{
			ID:        "proj-1",
			ParentID:  "evt-1",
			TraceID:   "t1",
			FlowKey:   "place-order",
			BC:        "ordering",
			Kind:      choreo.KindProjection,
			Name:      "OrderSummaryProjection",
			ReadModel: "ordering.order_summaries",
			Operation: "upsert",
		})
	}
	if includeRemovedContract {
		raw = append(raw, choreo.RawNode{
			ID:           "bnd-legacy",
			ParentID:     "evt-1",
			TraceID:      "t1",
			FlowKey:      "place-order",
			BC:           "ordering",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Contract:     "ordering.legacy.v0",
			Name:         "LegacyOrderPlaced",
		})
	}
	mapping := "OrderPlaced -> CollectPayment"
	if alterMapping {
		mapping = "OrderPlaced -> CollectPayment + PriorityTier"
	}
	raw = append(raw, choreo.RawNode{
		ID:           "bnd-in",
		ParentID:     "evt-1",
		TraceID:      "t1",
		FlowKey:      "place-order",
		BC:           "payments",
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryInboundACL,
		Contract:     "ordering.integration.order_placed.v1",
		Mapping:      mapping,
		Name:         "PaymentOrderPlaced",
	})

	snap, err := choreo.Canonicalize(raw)
	if err != nil {
		t.Fatalf("Canonicalize failed: %v", err)
	}
	return snap
}

func TestCompare_RetainsEndpointsProjectionsAndComputesFieldDiffs(t *testing.T) {
	t.Parallel()

	base := sampleSnapshot(t, true, true, false)
	head := sampleSnapshot(t, true, false, true)

	d, err := diff.Compare(base, head, diff.WithRefs("main", "feat/choreo"))
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}

	if d.Summary.RemovedNodes != 1 || d.Summary.RemovedContracts != 1 {
		t.Fatalf("unexpected removed counts: %+v", d.Summary)
	}
	if d.Summary.ChangedNodes != 1 {
		t.Fatalf("changedNodes = %d, want 1", d.Summary.ChangedNodes)
	}
	if d.Summary.TouchedFlows != 1 {
		t.Fatalf("touchedFlows = %d, want 1", d.Summary.TouchedFlows)
	}

	var sawEndpoint, sawProjection, sawRemoved, sawChanged bool
	for _, n := range d.Nodes {
		switch n.Kind {
		case choreo.KindEndpoint:
			sawEndpoint = true
		case choreo.KindProjection:
			sawProjection = true
		case choreo.KindBoundary:
			if n.Status == diff.StatusRemoved && n.Contract == "ordering.legacy.v0" {
				sawRemoved = true
			}
			if n.Status == diff.StatusChanged && len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "mapping" {
				sawChanged = true
			}
		case choreo.KindCommand, choreo.KindEvent, choreo.KindPolicy:
		}
	}
	if !sawEndpoint || !sawProjection {
		t.Fatalf("diff must retain endpoint (%v) and projection (%v) nodes", sawEndpoint, sawProjection)
	}
	if !sawRemoved || !sawChanged {
		t.Fatalf("expected removed (%v) and changed (%v) boundaries", sawRemoved, sawChanged)
	}

	md := diff.RenderMarkdown(d)
	for _, want := range []string{"## Choreography Diff Summary", "feat/choreo", "ordering.legacy.v0", "PriorityTier", "flowchart LR"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
		t.Fatal("expected Check to fail on removed contract")
	}

	outPath := filepath.Join(t.TempDir(), "diff.json")
	if err := diff.WriteDiffFile(outPath, d); err != nil {
		t.Fatalf("WriteDiffFile failed: %v", err)
	}
	loaded, err := diff.ReadDiffFile(outPath)
	if err != nil {
		t.Fatalf("ReadDiffFile failed: %v", err)
	}
	if loaded.Summary.RemovedContracts != 1 {
		t.Fatalf("reloaded RemovedContracts = %d, want 1", loaded.Summary.RemovedContracts)
	}
}
