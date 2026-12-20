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
	if err := diff.Check(dRemoved, diff.CheckConfig{
		FailOnRemovedNodes:  true,
		DeprecatedContracts: map[string]bool{"ordering.integration.placed.v1": true},
	}); err == nil {
		t.Fatal("expected FailOnRemovedNodes to still fail even when removed contract is deprecated")
	}
}

func TestCompare_ContractDedupAndCheckMatrix(t *testing.T) {
	t.Parallel()

	placedNodes := []choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1"},
		{ID: "a1", ParentID: "i1", TraceID: "t1", FlowKey: "f1", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1"},
	}

	t.Run("brand new contract across 3 roles counts as 1 changed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize(placedNodes[:2])
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want 1 changed / 0 removed", d.Summary)
		}
	})

	t.Run("removing contract from one flow when another keeps all roles counts as 0", func(t *testing.T) {
		t.Parallel()
		bothFlows := append([]choreo.RawNode(nil), placedNodes...)
		bothFlows = append(bothFlows,
			choreo.RawNode{ID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindCommand, Name: "RetryPlace", PublicCommand: true},
			choreo.RawNode{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
			choreo.RawNode{ID: "o2", ParentID: "e2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
			choreo.RawNode{ID: "i2", ParentID: "o2", TraceID: "t2", FlowKey: "f2", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed v1", Contract: "ordering.integration.placed.v1"},
			choreo.RawNode{ID: "a2", ParentID: "i2", TraceID: "t2", FlowKey: "f2", BC: "billing", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "In", Contract: "ordering.integration.placed.v1"},
		)
		base, err := choreo.Canonicalize(bothFlows)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 0 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want 0 changed / 0 removed", d.Summary)
		}
	})

	t.Run("removing single boundary role counts as 1 removed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize(placedNodes)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes[:4]) // drop InboundACL only
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("got %+v, want 1 changed / 1 removed", d.Summary)
		}
	})

	t.Run("removing two distinct contracts across roles counts as 2", func(t *testing.T) {
		t.Parallel()
		baseNodes := append([]choreo.RawNode(nil), placedNodes...)
		baseNodes = append(baseNodes,
			choreo.RawNode{ID: "o2", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out2", Contract: "ordering.integration.second.v1"},
			choreo.RawNode{ID: "i2", ParentID: "o2", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Second v1", Contract: "ordering.integration.second.v1"},
		)
		base, err := choreo.Canonicalize(baseNodes)
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize(placedNodes[:2])
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 2 {
			t.Fatalf("got %+v, want 2 changed / 2 removed", d.Summary)
		}
		// Partial deprecation fails naming only the non-deprecated contract.
		err = diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"ordering.integration.placed.v1": true},
		})
		if err == nil {
			t.Fatal("expected Check to fail on active second.v1")
		}
		if !strings.Contains(err.Error(), "ordering.integration.second.v1") || strings.Contains(err.Error(), "ordering.integration.placed.v1") {
			t.Fatalf("expected error naming only second.v1, got %v", err)
		}
	})

	t.Run("blank contract ID is not suppressed by empty key in DeprecatedContracts", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Nameless", Contract: ""},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"": true},
		}); err == nil {
			t.Fatal("expected blank contract ID not to be suppressed by empty DeprecatedContracts key")
		}
	})

	t.Run("whitespace-padded removed contract matches trimmed DeprecatedContracts entry", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Padded", Contract: "  ordering.integration.legacy.v1  "},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if err := diff.Check(d, diff.CheckConfig{
			FailOnRemovedContracts: true,
			DeprecatedContracts:    map[string]bool{"ordering.integration.legacy.v1": true},
		}); err != nil {
			t.Fatalf("expected trimmed contract ID to match DeprecatedContracts, got %v", err)
		}
	})

	t.Run("contract version bump plus second added role counts as 2 changed and 1 removed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1"},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v2"},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v2"},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		// v1 removed (1) + v2 added across 2 boundary roles deduplicated to (1).
		if d.Summary.ChangedContracts != 2 || d.Summary.RemovedContracts != 1 {
			t.Fatalf("got %+v, want ChangedContracts=2 RemovedContracts=1", d.Summary)
		}
	})

	t.Run("in-place mapping change plus duplicate existing contract node counts as 1 changed", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1", Mapping: "v1-map"},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true},
			{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Placed", Contract: "ordering.integration.placed.v1", Mapping: "v2-map"},
			{ID: "o1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.ChangedContracts != 1 || d.Summary.RemovedContracts != 0 {
			t.Fatalf("got %+v, want ChangedContracts=1 RemovedContracts=0", d.Summary)
		}
	})

	t.Run("reordering rejected probes yields zero diff changes", func(t *testing.T) {
		t.Parallel()
		a := choreo.RawNode{ID: "a", TraceID: "t1", FlowKey: "rejects", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true, Outcome: choreo.OutcomeRejected, Error: "alpha"}
		b := choreo.RawNode{ID: "b", TraceID: "t2", FlowKey: "rejects", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", PublicCommand: true, Outcome: choreo.OutcomeRejected, Error: "zeta"}
		base, err := choreo.Canonicalize([]choreo.RawNode{a, b})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{b, a})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		d, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 {
			t.Fatalf("reordering rejected probes produced diff noise: %+v", d.Summary)
		}
	})

	t.Run("WithStructural ignores metadata, mapping, and error but catches real drift", func(t *testing.T) {
		t.Parallel()
		base, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true, Outcome: choreo.OutcomeRejected, Error: ""},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
			{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Mapping: "domain.Placed -> placed.v1"},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline},
		})
		if err != nil {
			t.Fatalf("Canonicalize base: %v", err)
		}
		head, err := choreo.Canonicalize([]choreo.RawNode{
			{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true, Outcome: choreo.OutcomeRejected, Error: "ordering: empty order"},
			{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed", Metadata: map[string]any{"eventVersion": 1, "streamVersion": 3}},
			{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1", Mapping: "domain.Placed -> placed.v1 (Protobuf)"},
			{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline},
		})
		if err != nil {
			t.Fatalf("Canonicalize head: %v", err)
		}
		full, err := diff.Compare(base, head)
		if err != nil {
			t.Fatalf("Compare full: %v", err)
		}
		if full.Summary.ChangedNodes != 3 {
			t.Fatalf("default Compare should report 3 changed nodes (error, metadata, mapping), got %+v", full.Summary)
		}
		structural, err := diff.Compare(base, head, nil, diff.WithStructural())
		if err != nil {
			t.Fatalf("Compare structural: %v", err)
		}
		if structural.Summary.ChangedNodes != 0 || structural.Summary.TouchedFlows != 0 {
			t.Fatalf("WithStructural should ignore metadata/mapping/error, got %+v", structural.Summary)
		}

		// Real drift on every structural field must still be caught in structural mode.
		fieldCases := []struct {
			name   string
			mutate func([]choreo.RawNode) []choreo.RawNode
		}{
			{
				name: "outcome",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].Outcome = choreo.OutcomeSucceeded
					return n
				},
			},
			{
				name: "readModel",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].ReadModel = "ordering.other_table"
					return n
				},
			},
			{
				name: "operation",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].Operation = "delete"
					return n
				},
			},
			{
				name: "delivery",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].Delivery = choreo.DeliveryAsync
					return n
				},
			},
			{
				name: "actor",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].Actor = "SupportAgent"
					return n
				},
			},
			{
				name: "external",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[0].External = "Webhook"
					return n
				},
			},
			{
				name: "contract",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[2].Contract = "ordering.integration.placed.v2"
					return n
				},
			},
			{
				name: "boundaryRole",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[2].BoundaryRole = choreo.BoundaryInboundACL
					return n
				},
			},
			{
				name: "edge reparented",
				mutate: func(n []choreo.RawNode) []choreo.RawNode {
					n[3].ParentID = "c1"
					return n
				},
			},
		}
		for _, tc := range fieldCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				nodes := []choreo.RawNode{
					{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", PublicCommand: true, Outcome: choreo.OutcomeRejected},
					{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindEvent, Name: "Placed"},
					{ID: "b1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Out", Contract: "ordering.integration.placed.v1"},
					{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline},
				}
				nodes = tc.mutate(nodes)
				mutated, mErr := choreo.Canonicalize(nodes)
				if mErr != nil {
					t.Fatalf("Canonicalize(%s): %v", tc.name, mErr)
				}
				driftDiff, dErr := diff.Compare(base, mutated, diff.WithStructural())
				if dErr != nil {
					t.Fatalf("Compare(%s): %v", tc.name, dErr)
				}
				s := driftDiff.Summary
				if s.ChangedNodes+s.AddedNodes+s.RemovedNodes+s.AddedEdges+s.RemovedEdges == 0 {
					t.Fatalf("WithStructural failed to detect %s drift: %+v", tc.name, s)
				}
			})
		}
	})
}

func TestCompare_SiblingReturnCopyRootsWithVolatileCommandID(t *testing.T) {
	t.Parallel()

	makeSnap := func(succCmdID, noopCmdID string, reverse bool) *choreo.Snapshot {
		t.Helper()
		succeeded := make([]choreo.RawNode, 0, 3)
		succeeded = append(succeeded,
			choreo.RawNode{
				ID:            "c-succ",
				TraceID:       "t-succ",
				FlowKey:       "duplicate-return-noop",
				Actor:         "Clerk",
				BC:            "loans",
				Kind:          choreo.KindCommand,
				Name:          "ReturnCopy",
				PublicCommand: true,
				Outcome:       choreo.OutcomeSucceeded,
				Metadata:      map[string]any{"commandId": succCmdID},
			},
			choreo.RawNode{
				ID:       "e-succ",
				ParentID: "c-succ",
				TraceID:  "t-succ",
				FlowKey:  "duplicate-return-noop",
				BC:       "loans",
				Kind:     choreo.KindEvent,
				Name:     "CopyReturned",
				Outcome:  choreo.OutcomeSucceeded,
				Metadata: map[string]any{"eventId": "ev-" + succCmdID},
			},
		)
		noop := choreo.RawNode{
			ID:            "c-noop",
			TraceID:       "t-noop",
			FlowKey:       "duplicate-return-noop",
			Actor:         "Clerk",
			BC:            "loans",
			Kind:          choreo.KindCommand,
			Name:          "ReturnCopy",
			PublicCommand: true,
			Outcome:       choreo.OutcomeSucceeded,
			Metadata:      map[string]any{"commandId": noopCmdID},
		}
		var raw []choreo.RawNode
		if reverse {
			raw = append([]choreo.RawNode{noop}, succeeded...)
		} else {
			succeeded = append(succeeded, noop)
			raw = succeeded
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		return snap
	}

	base := makeSnap("zzzz-9999", "0000-1111", false)
	head := makeSnap("1111-aaaa", "ffff-bbbb", true)
	d, err := diff.Compare(base, head)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if d.Summary.AddedNodes != 0 || d.Summary.RemovedNodes != 0 || d.Summary.ChangedNodes != 0 ||
		d.Summary.AddedEdges != 0 || d.Summary.RemovedEdges != 0 || d.Summary.TouchedFlows != 0 {
		t.Fatalf("expected 0 diff changes across volatile commandIds and input order, got %+v", d.Summary)
	}
}
