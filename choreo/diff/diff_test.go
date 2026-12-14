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
			ID:            "cmd-1",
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

func TestCompare_RetainsProjectionsAndComputesFieldDiffs(t *testing.T) {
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

	var sawCommand, sawProjection, sawRemoved, sawChanged bool
	for _, n := range d.Nodes {
		switch n.Kind {
		case choreo.KindCommand:
			if n.PublicCommand {
				sawCommand = true
			}
		case choreo.KindProjection:
			sawProjection = true
		case choreo.KindBoundary:
			if n.Status == diff.StatusRemoved && n.Contract == "ordering.legacy.v0" {
				sawRemoved = true
			}
			if n.Status == diff.StatusChanged && len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "mapping" {
				sawChanged = true
			}
		case choreo.KindEvent, choreo.KindPolicy, choreo.KindReactor:
		}
	}
	if !sawCommand || !sawProjection {
		t.Fatalf("diff must retain command (%v) and projection (%v) nodes", sawCommand, sawProjection)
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

func TestCompare_DetectsSurgicalActorChanges(t *testing.T) {
	t.Parallel()

	makeSnap := func(actor string) *choreo.Snapshot {
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:            "cmd-1",
				TraceID:       "t1",
				FlowKey:       "cancel",
				Actor:         actor,
				BC:            "ordering",
				Kind:          choreo.KindCommand,
				Name:          "CancelOrder",
				PublicCommand: true,
			},
			{
				ID:       "evt-1",
				ParentID: "cmd-1",
				TraceID:  "t1",
				FlowKey:  "cancel",
				BC:       "ordering",
				Kind:     choreo.KindEvent,
				Name:     "OrderCanceled",
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	d, err := diff.Compare(makeSnap("Customer"), makeSnap("SupportAgent"))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 1 || d.Summary.TouchedFlows != 1 {
		t.Fatalf("expected surgical 1-node actor change, got summary %+v", d.Summary)
	}
	var matched bool
	for _, n := range d.Nodes {
		if n.Name == "CancelOrder" && n.Status == diff.StatusChanged &&
			len(n.ChangedFields) == 1 && n.ChangedFields[0].Field == "actor" &&
			n.ChangedFields[0].Before == "Customer" && n.ChangedFields[0].After == "SupportAgent" {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("missing expected actor FieldChange in %+v", d.Nodes)
	}
}

func TestCompare_DetectsDeliveryChangesWithReactorNodes(t *testing.T) {
	t.Parallel()

	makeSnap := func(delivery string) *choreo.Snapshot {
		return &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true},
				{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced"},
				{ID: "proj-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindProjection, Name: "OrderSummary", Delivery: delivery},
				{ID: "react-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindReactor, Name: "WebhookRelay"},
			},
			Edges: []choreo.Edge{
				{From: "cmd-1", To: "evt-1"},
				{From: "evt-1", To: "proj-1"},
				{From: "evt-1", To: "react-1"},
			},
		}
	}

	d, err := diff.Compare(makeSnap(choreo.DeliveryInline), makeSnap(choreo.DeliveryAsync))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.ChangedNodes != 1 {
		t.Fatalf("ChangedNodes = %d, want 1", d.Summary.ChangedNodes)
	}
	var sawDelivery bool
	for _, n := range d.Nodes {
		for _, fc := range n.ChangedFields {
			if fc.Field == "delivery" && fc.Before == "inline" && fc.After == "async" {
				sawDelivery = true
			}
		}
	}
	if !sawDelivery {
		t.Fatalf("missing expected delivery change in %+v", d.Nodes)
	}
}
