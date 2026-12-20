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
		case choreo.KindEvent, choreo.KindPolicy, choreo.KindExternal:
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

func TestCompare_DetectsDeliveryChangesWithPolicyNodes(t *testing.T) {
	t.Parallel()

	makeSnap := func(delivery string) *choreo.Snapshot {
		return &choreo.Snapshot{
			Nodes: []choreo.Node{
				{ID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true},
				{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced"},
				{ID: "proj-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindProjection, Name: "OrderSummary", Delivery: delivery},
				{ID: "pol-1", ParentID: "evt-1", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindPolicy, Name: "WebhookPolicy"},
			},
			Edges: []choreo.Edge{
				{From: "cmd-1", To: "evt-1"},
				{From: "evt-1", To: "proj-1"},
				{From: "evt-1", To: "pol-1"},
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

func TestCompare_IgnoresVolatileMetadataAndRetainsMigratedContracts(t *testing.T) {
	t.Parallel()

	snapWith := func(cmdID, streamID, v1FlowContract, extraLegacyFlowContract string, ver int) *choreo.Snapshot {
		raw := []choreo.RawNode{
			{
				ID:            "cmd-1",
				TraceID:       "t1",
				FlowKey:       "primary",
				BC:            "expense",
				Kind:          choreo.KindCommand,
				Name:          "ApproveExpense",
				PublicCommand: true,
				Metadata:      map[string]any{"commandId": cmdID},
			},
			{
				ID:       "evt-1",
				ParentID: "cmd-1",
				TraceID:  "t1",
				FlowKey:  "primary",
				BC:       "expense",
				Kind:     choreo.KindEvent,
				Name:     "ExpenseApproved",
				Metadata: map[string]any{"streamID": streamID, "eventVersion": ver},
			},
			{
				ID:           "bnd-1",
				ParentID:     "evt-1",
				TraceID:      "t1",
				FlowKey:      "primary",
				BC:           "expense",
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Contract:     v1FlowContract,
				Name:         "ExpenseApprovedContract",
			},
		}
		if extraLegacyFlowContract != "" {
			raw = append(raw,
				choreo.RawNode{
					ID:            "cmd-legacy",
					TraceID:       "t2",
					FlowKey:       "legacy-v1",
					BC:            "expense",
					Kind:          choreo.KindCommand,
					Name:          "ApproveExpense",
					PublicCommand: true,
					Metadata:      map[string]any{"commandId": "legacy-" + cmdID},
				},
				choreo.RawNode{
					ID:           "bnd-legacy",
					ParentID:     "cmd-legacy",
					TraceID:      "t2",
					FlowKey:      "legacy-v1",
					BC:           "expense",
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryIntegrationEvent,
					Contract:     extraLegacyFlowContract,
					Name:         "ExpenseApprovedContract",
				},
			)
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	// Same structure with different volatile commandId/streamID must report zero changes.
	base := snapWith("cmd-run-1", "stream-run-1", "expense.integration.expense_approved.v1", "", 1)
	sameRun := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v1", "", 1)
	noDiff, err := diff.Compare(base, sameRun)
	if err != nil {
		t.Fatalf("Compare identical runs: %v", err)
	}
	if noDiff.Summary.ChangedNodes != 0 || noDiff.Summary.TouchedFlows != 0 {
		t.Fatalf("expected zero changes across fresh volatile IDs, got summary %+v", noDiff.Summary)
	}

	// Semantic metadata difference (eventVersion) still triggers StatusChanged.
	verHead := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v1", "", 2)
	verDiff, err := diff.Compare(base, verHead)
	if err != nil {
		t.Fatalf("Compare semantic metadata: %v", err)
	}
	if verDiff.Summary.ChangedNodes != 1 || verDiff.Summary.TouchedFlows != 1 {
		t.Fatalf("expected 1 semantic metadata change, got %+v", verDiff.Summary)
	}

	// Switching primary flow from v1 -> v2 while legacy-v1 keeps emitting v1 must not fail -fail-on-removed-contracts.
	evolvedHead := snapWith("cmd-run-2", "stream-run-2", "expense.integration.expense_approved.v2", "expense.integration.expense_approved.v1", 2)
	evolvedDiff, err := diff.Compare(base, evolvedHead)
	if err != nil {
		t.Fatalf("Compare evolved head: %v", err)
	}
	if evolvedDiff.Summary.RemovedContracts != 0 {
		t.Fatalf("expected RemovedContracts = 0 when contract survives in another flow, got %+v", evolvedDiff.Summary)
	}
	if err := diff.Check(evolvedDiff, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("expected FailOnRemovedContracts to pass when v1 contract remains active in head: %v", err)
	}
}

func TestCompare_ExternalSystemsDoNotTriggerRemovedContracts(t *testing.T) {
	t.Parallel()

	base, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Authorize", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Authorized"},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindPolicy, Name: "GatewayPolicy"},
		{ID: "a1", ParentID: "p1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "SendGrid ACL", External: "SendGrid"},
		{ID: "x1", ParentID: "a1", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "SendGrid"},
	})
	if err != nil {
		t.Fatalf("Canonicalize base: %v", err)
	}

	head, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindCommand, Name: "Authorize", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindEvent, Name: "Authorized"},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindPolicy, Name: "GatewayPolicy"},
		{ID: "a2", ParentID: "p1", TraceID: "t1", FlowKey: "pay", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Postmark ACL", External: "Postmark"},
		{ID: "x2", ParentID: "a2", TraceID: "t1", FlowKey: "pay", BC: "", Kind: choreo.KindExternal, Name: "Postmark"},
	})
	if err != nil {
		t.Fatalf("Canonicalize head: %v", err)
	}

	d, err := diff.Compare(base, head)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 2 || d.Summary.RemovedNodes != 2 {
		t.Fatalf("expected 2 added and 2 removed external/ACL nodes, got %+v", d.Summary)
	}
	if d.Summary.ChangedContracts != 0 || d.Summary.RemovedContracts != 0 {
		t.Fatalf("swapping external gateways must not count as removed/changed published contracts, got %+v", d.Summary)
	}
	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("FailOnRemovedContracts failed unexpectedly on external gateway swap: %v", err)
	}
	md := diff.RenderMarkdown(d)
	if !strings.Contains(md, "SendGrid") || !strings.Contains(md, "Postmark") {
		t.Fatalf("markdown diff missing external gateway details:\n%s", md)
	}
}

func TestCompare_ContractCountsDeduplicatedAndDeprecatedAllowed(t *testing.T) {
	t.Parallel()

	base, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1"},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1"},
	})
	if err != nil {
		t.Fatalf("Canonicalize base: %v", err)
	}

	// Adding a second flow that references the exact same unchanged contract must report 0 changed contracts.
	headAddedFlow, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1"},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1"},
		{ID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindCommand, Name: "RetryPlace", PublicCommand: true},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
		{ID: "o2", ParentID: "e2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
		{ID: "i2", ParentID: "o2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1"},
		{ID: "a2", ParentID: "i2", TraceID: "t2", FlowKey: "f2", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1"},
	})
	if err != nil {
		t.Fatalf("Canonicalize headAddedFlow: %v", err)
	}
	dAdded, err := diff.Compare(base, headAddedFlow)
	if err != nil {
		t.Fatalf("Compare added flow: %v", err)
	}
	if dAdded.Summary.ChangedContracts != 0 || dAdded.Summary.RemovedContracts != 0 {
		t.Fatalf("unchanged contract in new flow must not inflate contract counts: %+v", dAdded.Summary)
	}

	// Removing one contract across all 3 boundary roles counts as 1 changed / 1 removed,
	// and Check skips it when explicitly listed in DeprecatedContracts.
	headRemoved, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
	})
	if err != nil {
		t.Fatalf("Canonicalize headRemoved: %v", err)
	}
	dRemoved, err := diff.Compare(base, headRemoved)
	if err != nil {
		t.Fatalf("Compare removed: %v", err)
	}
	if dRemoved.Summary.ChangedContracts != 1 || dRemoved.Summary.RemovedContracts != 1 {
		t.Fatalf("expected 1 changed / 1 removed unique contract, got %+v", dRemoved.Summary)
	}
	if err := diff.Check(dRemoved, diff.CheckConfig{FailOnRemovedContracts: true}); err == nil {
		t.Fatal("expected Check to fail without DeprecatedContracts")
	}
	if err := diff.Check(dRemoved, diff.CheckConfig{
		FailOnRemovedContracts: true,
		DeprecatedContracts:    map[string]bool{"ordering.integration.placed.v1": true},
	}); err != nil {
		t.Fatalf("expected Check to allow deprecated contract tombstone, got %v", err)
	}
}
