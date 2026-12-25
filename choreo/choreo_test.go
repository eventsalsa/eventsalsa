package choreo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"eventsalsa.dev/choreo"
)

func TestRecorder_PublicCommandDeterminismAndScrubbing(t *testing.T) {
	t.Parallel()

	fixed := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	buildTrace := func(extraMeta map[string]any, stepTS string) *choreo.Snapshot {
		rec, recErr := choreo.NewRecorder(choreo.WithRecorderClock(func() time.Time { return fixed }))
		if recErr != nil {
			t.Fatalf("NewRecorder: %v", recErr)
		}
		ctx := choreo.WithFlowKey(context.Background(), "happy-place")
		meta := map[string]any{"sku": "SKU-1"}
		for k, v := range extraMeta {
			meta[k] = v
		}
		if err := rec.BoundedContext("ordering").RunInStep(ctx, &choreo.Step{
			Kind:     choreo.KindCommand,
			Name:     "PlaceOrder",
			Metadata: meta,
		}, func(cmdCtx context.Context) error {
			rec.BoundedContext("ordering").RecordStep(cmdCtx, &choreo.Step{
				Kind:      choreo.KindEvent,
				Name:      "OrderPlaced",
				Timestamp: stepTS,
			})
			return nil
		}); err != nil {
			t.Fatalf("RunInStep failed: %v", err)
		}
		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		return snap
	}

	first := buildTrace(map[string]any{"messageId": "volatile-1"}, fixed.Add(time.Second).Format(time.RFC3339))
	second := buildTrace(nil, "")

	findByName := func(nodes []choreo.Node, name string) (choreo.Node, bool) {
		for _, n := range nodes {
			if n.Name == name {
				return n, true
			}
		}
		return choreo.Node{}, false
	}

	firstCmd, ok := findByName(first.Nodes, "PlaceOrder")
	if !ok {
		t.Fatal("missing PlaceOrder in first snapshot")
	}
	secondCmd, ok := findByName(second.Nodes, "PlaceOrder")
	if !ok {
		t.Fatal("missing PlaceOrder in second snapshot")
	}
	if firstCmd.ID != secondCmd.ID {
		t.Fatalf("canonical root command invariance violated: %q != %q", firstCmd.ID, secondCmd.ID)
	}
	if firstCmd.ParentID != "" {
		t.Fatalf("expected entry root command without parent, got %q", firstCmd.ParentID)
	}
	if _, leaked := firstCmd.Metadata["messageId"]; leaked {
		t.Fatal("expected messageId to be scrubbed")
	}

	firstEvt, _ := findByName(first.Nodes, "OrderPlaced")
	secondEvt, _ := findByName(second.Nodes, "OrderPlaced")
	if firstEvt.ID != secondEvt.ID {
		t.Fatalf("downstream event ID mismatch: %q != %q", firstEvt.ID, secondEvt.ID)
	}
	if len(first.Flows) != 1 || first.Flows[0].AnchorNodeID != firstCmd.ID {
		t.Fatalf("expected flow anchor on public command %q, got %+v", firstCmd.ID, first.Flows)
	}
}

func TestCanonicalize_DeterministicAcrossConcurrentExecution(t *testing.T) {
	t.Parallel()

	runScenario := func(reverseOrder bool) []byte {
		rec, recErr := choreo.NewRecorder()
		if recErr != nil {
			t.Fatalf("NewRecorder: %v", recErr)
		}
		var wg sync.WaitGroup

		items := []string{"ItemB", "ItemA"}
		if reverseOrder {
			items = []string{"ItemA", "ItemB"}
		}

		ctx := choreo.WithFlowKey(context.Background(), "concurrent")
		if err := rec.BoundedContext("ordering").RunInStep(ctx, &choreo.Step{
			Kind: choreo.KindCommand,
			Name: "CreateOrder",
		}, func(cmdCtx context.Context) error {
			for _, it := range items {
				wg.Add(1)
				go func(name string) {
					defer wg.Done()
					rec.BoundedContext("ordering").RecordStep(cmdCtx, &choreo.Step{
						Kind: choreo.KindEvent,
						Name: name,
					})
				}(it)
			}
			wg.Wait()
			return nil
		}); err != nil {
			t.Fatalf("RunInStep failed: %v", err)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		return raw
	}

	a := runScenario(false)
	b := runScenario(true)
	if !bytes.Equal(a, b) {
		t.Fatalf("snapshots are not deterministic:\n%s\nvs\n%s", a, b)
	}
}

func TestCanonicalize_StrictParentLinksAndDeliveryPrefixRejection(t *testing.T) {
	t.Parallel()

	raw := []choreo.RawNode{
		{
			ID:           "edge-1",
			TraceID:      "t-async",
			FlowKey:      "async-reject",
			BC:           "gateway",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Contract:     "gateway.payment_requested.v1",
			Name:         "PaymentRequestedWebhook",
			Outcome:      choreo.OutcomeSucceeded,
		},
		{
			ID:           "in-1",
			ParentID:     "edge-1",
			TraceID:      "t-async",
			FlowKey:      "async-reject",
			BC:           "payments",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Contract:     "orders.integration.placed.v1",
			Name:         "OrderPlacedInbound",
			Outcome:      choreo.OutcomeSucceeded,
		},
		{
			ID:       "cmd-1",
			ParentID: "in-1",
			TraceID:  "t-async",
			FlowKey:  "async-reject",
			BC:       "payments",
			Kind:     choreo.KindCommand,
			Name:     "CollectPayment",
			Outcome:  choreo.OutcomeRejected,
			Error:    "card declined",
		},
		{
			ID:       "evt-1",
			ParentID: "cmd-1",
			TraceID:  "t-async",
			FlowKey:  "async-reject",
			BC:       "payments",
			Kind:     choreo.KindEvent,
			Name:     "PaymentDeclined",
			Outcome:  choreo.OutcomeSucceeded,
		},
		{
			ID:       "pol-1",
			ParentID: "evt-1",
			TraceID:  "t-async",
			FlowKey:  "async-reject",
			BC:       "ordering",
			Kind:     choreo.KindPolicy,
			Name:     "PaymentPolicy",
			Outcome:  choreo.OutcomeSucceeded,
		},
		{
			ID:       "cmd-2",
			ParentID: "pol-1",
			TraceID:  "t-async",
			FlowKey:  "async-reject",
			BC:       "ordering",
			Kind:     choreo.KindCommand,
			Name:     "CancelOrder",
			Outcome:  choreo.OutcomeRejected,
			Error:    "already canceled",
		},
	}

	snap, err := choreo.Canonicalize(raw)
	if err != nil {
		t.Fatalf("Canonicalize failed: %v", err)
	}
	if len(snap.Flows) != 1 {
		t.Fatalf("flows = %d, want 1", len(snap.Flows))
	}
	if snap.Flows[0].Outcome != choreo.OutcomeRejected {
		t.Fatalf("flow outcome = %q, want rejected", snap.Flows[0].Outcome)
	}
	if snap.Flows[0].Name != "CollectPayment" {
		t.Fatalf("flow anchor name = %q, want CollectPayment", snap.Flows[0].Name)
	}

	byName := make(map[string]choreo.Node)
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}
	if byName["OrderPlacedInbound"].ParentID != byName["PaymentRequestedWebhook"].ID {
		t.Fatalf("expected direct ParentID attachment onto webhook boundary, got parent %q", byName["OrderPlacedInbound"].ParentID)
	}
	// Ingress boundary invariance: CollectPayment sits directly under inbound boundary with no domain ancestor.
	if byName["CollectPayment"].ID == "" || strings.Contains(byName["CollectPayment"].ID, "/") {
		t.Fatalf("delivery-prefix command ID must remain root-scoped, got %q", byName["CollectPayment"].ID)
	}
	if !strings.Contains(byName["CancelOrder"].ID, "/") {
		t.Fatalf("downstream reactive command ID must nest under causal parent, got %q", byName["CancelOrder"].ID)
	}

	t.Run("rejects missing parent ID", func(t *testing.T) {
		t.Parallel()

		missing := []choreo.RawNode{
			{
				ID:       "in-1",
				ParentID: "missing-outbox-node",
				TraceID:  "t-async",
				BC:       "payments",
				Kind:     choreo.KindBoundary,
				Name:     "OrderPlacedInbound",
				Outcome:  choreo.OutcomeSucceeded,
			},
		}
		if _, err := choreo.Canonicalize(missing); err == nil {
			t.Fatal("expected error for missing ParentID")
		}
		if _, err := choreo.Canonicalize(missing, choreo.WithPruneSupersededRetries()); err == nil {
			t.Fatal("expected error for missing ParentID with retry pruning enabled")
		}
	})

	t.Run("rejects self-referential parent ID", func(t *testing.T) {
		t.Parallel()

		self := []choreo.RawNode{
			{
				ID:       "self-1",
				ParentID: "self-1",
				TraceID:  "t-self",
				BC:       "payments",
				Kind:     choreo.KindCommand,
				Name:     "CollectPayment",
				Outcome:  choreo.OutcomeSucceeded,
			},
		}
		if _, err := choreo.Canonicalize(self); err == nil {
			t.Fatal("expected error for self-referential ParentID")
		}
		if _, err := choreo.Canonicalize(self, choreo.WithPruneSupersededRetries()); err == nil {
			t.Fatal("expected error for self-referential ParentID with retry pruning enabled")
		}
	})
}

func TestCanonicalize_RetryPruningVsValidMultiStepsAndCycles(t *testing.T) {
	t.Parallel()

	raw := []choreo.RawNode{
		{ID: "r-fail-childless", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeRejected, Error: "occ"},
		{ID: "r-fail-with-child", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeRejected, Error: "occ"},
		{ID: "r-fail-child", ParentID: "r-fail-with-child", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindEvent, Name: "Aborted", Outcome: choreo.OutcomeSucceeded},
		{ID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "r-ok-child", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded},
		{ID: "item-1", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "AddItem", Outcome: choreo.OutcomeSucceeded},
		{ID: "item-2", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "AddItem", Outcome: choreo.OutcomeSucceeded},
	}

	snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
	if err != nil {
		t.Fatalf("Canonicalize failed: %v", err)
	}
	confirmRejected := 0
	foundAborted := false
	addCount := 0
	for _, n := range snap.Nodes {
		if n.Name == "ConfirmOrder" && n.Outcome == choreo.OutcomeRejected {
			confirmRejected++
		}
		if n.Name == "Aborted" {
			foundAborted = true
		}
		if n.Name == "AddItem" {
			addCount++
		}
	}
	if confirmRejected != 1 {
		t.Fatalf("rejected ConfirmOrder count = %d, want 1 (childless pruned, child-bearing preserved): %+v", confirmRejected, snap.Nodes)
	}
	if !foundAborted {
		t.Fatal("failed attempt child Aborted must be preserved")
	}
	if addCount != 2 {
		t.Fatalf("AddItem count = %d, want 2 (valid repeated calls must not collapse)", addCount)
	}

	cycleNodes := []choreo.RawNode{
		{ID: "a", ParentID: "b", TraceID: "c1", BC: "x", Kind: choreo.KindPolicy, Name: "P1", Outcome: choreo.OutcomeSucceeded},
		{ID: "b", ParentID: "a", TraceID: "c1", BC: "x", Kind: choreo.KindCommand, Name: "C1", Outcome: choreo.OutcomeSucceeded},
	}
	if _, cycleErr := choreo.Canonicalize(cycleNodes); cycleErr == nil {
		t.Fatal("expected cycle detection error")
	}
}

func TestRecorder_MultiProcessRawDirRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(choreo.EnvRawDir, dir)

	rec1, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	ctx1 := choreo.WithFlowKey(context.Background(), "split")
	if err := rec1.BoundedContext("ordering").RunInStep(ctx1, &choreo.Step{
		StepID: "evt-root",
		Kind:   choreo.KindEvent,
		Name:   "OrderPlaced",
	}, func(_ context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("RunInStep rec1: %v", err)
	}
	if err := rec1.WriteSnapshotOrRaw(filepath.Join(dir, "unused.json")); err != nil {
		t.Fatalf("WriteSnapshotOrRaw rec1: %v", err)
	}

	rec2, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	errRun := rec2.BoundedContext("payments").RunInStep(context.Background(), &choreo.Step{
		ParentID: "evt-root",
		FlowKey:  "split",
		Kind:     choreo.KindPolicy,
		Name:     "CollectionPolicy",
	}, func(pCtx context.Context) error {
		rec2.BoundedContext("payments").RecordStep(pCtx, &choreo.Step{
			Kind: choreo.KindCommand,
			Name: "CollectPayment",
		})
		return errors.New("temporary issue")
	})
	if errRun == nil {
		t.Fatal("expected callback error")
	}
	if err := rec2.FlushRaw(""); err != nil {
		t.Fatalf("FlushRaw rec2: %v", err)
	}

	rawNodes, err := choreo.ReadRawDir(dir)
	if err != nil {
		t.Fatalf("ReadRawDir: %v", err)
	}
	snap, err := choreo.Canonicalize(rawNodes)
	if err != nil {
		t.Fatalf("Canonicalize raw dir: %v", err)
	}
	outPath := filepath.Join(dir, "snapshot.json")
	if err := choreo.WriteSnapshotFile(outPath, snap); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	loaded, err := choreo.ReadSnapshotFile(outPath)
	if err != nil {
		t.Fatalf("ReadSnapshotFile: %v", err)
	}
	if len(loaded.Nodes) != 3 {
		t.Fatalf("loaded nodes = %d, want 3", len(loaded.Nodes))
	}
}

func TestCanonicalize_ActorDoesNotChurnDownstreamIDs(t *testing.T) {
	t.Parallel()

	compileWithActor := func(actor string) *choreo.Snapshot {
		snap, err := choreo.Canonicalize([]choreo.RawNode{
			{
				ID:      "cmd-1",
				TraceID: "t1",
				FlowKey: "cancel",
				Actor:   actor,
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "CancelOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
			{
				ID:       "evt-1",
				ParentID: "cmd-1",
				TraceID:  "t1",
				FlowKey:  "cancel",
				BC:       "ordering",
				Kind:     choreo.KindEvent,
				Name:     "OrderCanceled",
				Outcome:  choreo.OutcomeSucceeded,
			},
		})
		if err != nil {
			t.Fatalf("Canonicalize(%q): %v", actor, err)
		}
		return snap
	}

	cust := compileWithActor(" Customer ")
	agent := compileWithActor("SupportAgent")

	if cust.Nodes[0].ID != agent.Nodes[0].ID || cust.Nodes[1].ID != agent.Nodes[1].ID {
		t.Fatalf("actor edit churned canonical IDs: cust=%v agent=%v", cust.Nodes, agent.Nodes)
	}
	if len(cust.Flows) != 1 || cust.Flows[0].Actor != "Customer" {
		t.Fatalf("expected actor propagated on Flow, got %+v", cust.Flows)
	}
	eff := (&choreo.Node{Actor: "SupportAgent", Actors: []string{"Customer", "SupportAgent"}}).EffectiveActors()
	if len(eff) != 2 || eff[0] != "Customer" || eff[1] != "SupportAgent" {
		t.Fatalf("EffectiveActors() = %v, want [Customer SupportAgent]", eff)
	}
}

func TestCanonicalize_KindPolicyDomainBoundaryAndDelivery(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	bc := rec.BoundedContext("ordering")
	err := bc.RunInStep(t.Context(), &choreo.Step{
		FlowKey: "order",
		Kind:    choreo.KindCommand,
		Name:    "PlaceOrder",
	}, func(ctx context.Context) error {
		evCtx, _ := bc.RecordStepCtx(ctx, &choreo.Step{
			Kind: choreo.KindEvent,
			Name: "OrderPlaced",
		})
		bc.RecordStepCtx(evCtx, &choreo.Step{
			Kind:      choreo.KindProjection,
			Name:      "OrderSummary",
			ReadModel: "ordering.order_summaries",
			Delivery:  choreo.DeliveryAsync,
		})
		polCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{
			Kind: choreo.KindPolicy,
			Name: "OrderNotificationPolicy",
		})
		bc.RecordStepCtx(polCtx, &choreo.Step{
			Kind: choreo.KindCommand,
			Name: "NotifyExternal",
		})
		return nil
	})
	if err != nil {
		t.Fatalf("RunInStep: %v", err)
	}

	snap, err := choreo.Canonicalize(rec.RawNodes())
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}
	if got := byName["OrderSummary"].Delivery; got != choreo.DeliveryAsync {
		t.Fatalf("OrderSummary Delivery = %q, want %q", got, choreo.DeliveryAsync)
	}
	polNode := byName["OrderNotificationPolicy"]
	if polNode.Kind != choreo.KindPolicy {
		t.Fatalf("OrderNotificationPolicy = %+v, want KindPolicy", polNode)
	}
	if !strings.Contains(byName["NotifyExternal"].ID, "/") {
		t.Fatalf("command dispatched by KindPolicy must nest under causal parent, got %q", byName["NotifyExternal"].ID)
	}
}

func TestCanonicalize_ExternalSystemsOutboundAndWebhookRoots(t *testing.T) {
	t.Parallel()

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		// Outbound flow: AuthorizePayment -> PaymentAuthorized -> ChargePolicy -> OutboundACL -> Stripe
		{ID: "c1", TraceID: "t-out", FlowKey: "card-auth", Actor: "Customer", BC: "payments", Kind: choreo.KindCommand, Name: "AuthorizePayment", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t-out", FlowKey: "card-auth", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentAuthorized", Outcome: choreo.OutcomeSucceeded},
		{ID: "p1", ParentID: "e1", TraceID: "t-out", FlowKey: "card-auth", BC: "payments", Kind: choreo.KindPolicy, Name: "ChargePolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "acl-out", ParentID: "p1", TraceID: "t-out", FlowKey: "card-auth", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Stripe Charge ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "ext-out", ParentID: "acl-out", TraceID: "t-out", FlowKey: "card-auth", BC: "", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},

		// Inbound webhook flow: Stripe -> InboundACL -> HandleStripeWebhook (anchor) -> PaymentCaptured
		{ID: "ext-in", TraceID: "t-in", FlowKey: "stripe-webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "acl-in", ParentID: "ext-in", TraceID: "t-in", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "cmd-in", ParentID: "acl-in", TraceID: "t-in", FlowKey: "stripe-webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleStripeWebhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "ev-in", ParentID: "cmd-in", TraceID: "t-in", FlowKey: "stripe-webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	if len(snap.Flows) != 2 {
		t.Fatalf("Flows len = %d, want 2: %+v", len(snap.Flows), snap.Flows)
	}

	var webhookFlow *choreo.Flow
	for i := range snap.Flows {
		if snap.Flows[i].FlowKey == "stripe-webhook" {
			webhookFlow = &snap.Flows[i]
		}
	}
	if webhookFlow == nil || webhookFlow.Name != "HandleStripeWebhook" || webhookFlow.External != "Stripe" {
		t.Fatalf("expected webhook Flow anchored cleanly at HandleStripeWebhook from Stripe, got %+v", webhookFlow)
	}

	var foundExtOut bool
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindExternal && n.BC != "" {
			t.Fatalf("KindExternal node %q must have empty BC, got %q", n.Name, n.BC)
		}
		if n.Kind == choreo.KindExternal && strings.Contains(n.ParentID, "Stripe%20Charge%20ACL") {
			foundExtOut = true
		}
	}
	if !foundExtOut {
		t.Fatalf("expected outbound KindExternal node parented by Stripe Charge ACL, got %+v", snap.Nodes)
	}

	eff := (&choreo.Node{External: "Stripe", Externals: []string{"Adyen", "Stripe"}}).EffectiveExternals()
	if len(eff) != 2 || eff[0] != "Adyen" || eff[1] != "Stripe" {
		t.Fatalf("EffectiveExternals() = %v, want [Adyen Stripe]", eff)
	}
}

func TestRecorder_RunInStepPanicSettledAsRejected(t *testing.T) {
	t.Parallel()

	t.Run("records rejected outcome and panic message before re-panicking", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("payments")
		ctx := choreo.WithFlowKey(context.Background(), "charge-panic")

		var recovered any
		func() {
			defer func() {
				recovered = recover()
			}()
			if err := bc.RunInStep(ctx, &choreo.Step{
				StepID: "attempt-panic",
				Kind:   choreo.KindCommand,
				Name:   "ChargeCard",
			}, func(_ context.Context) error {
				panic("unexpected gateway panic")
			}); err != nil {
				t.Errorf("unexpected RunInStep error: %v", err)
			}
		}()

		if recovered != "unexpected gateway panic" {
			t.Fatalf("recovered = %v, want %q", recovered, "unexpected gateway panic")
		}

		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("raw nodes = %d, want 1", len(raw))
		}
		if raw[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("raw outcome = %q, want %q", raw[0].Outcome, choreo.OutcomeRejected)
		}
		if raw[0].Error != "unexpected gateway panic" {
			t.Fatalf("raw error = %q, want %q", raw[0].Error, "unexpected gateway panic")
		}

		// Distinct rejected error remains alongside the panic rejection under both default and opt-in pruning.
		rec.AppendRaw(choreo.RawNode{
			ID:      "attempt-rejected",
			TraceID: raw[0].TraceID,
			FlowKey: raw[0].FlowKey,
			BC:      raw[0].BC,
			Kind:    raw[0].Kind,
			Name:    raw[0].Name,
			Outcome: choreo.OutcomeRejected,
			Error:   "card declined",
		})
		// Duplicate rejection with the same normalized error collapses when retry pruning is enabled.
		rec.AppendRaw(choreo.RawNode{
			ID:      "attempt-panic-dup",
			TraceID: raw[0].TraceID,
			FlowKey: raw[0].FlowKey,
			BC:      raw[0].BC,
			Kind:    raw[0].Kind,
			Name:    raw[0].Name,
			Outcome: choreo.OutcomeRejected,
			Error:   "  unexpected gateway panic  ",
		})

		defaultSnap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile default: %v", err)
		}
		if len(defaultSnap.Nodes) != 3 {
			t.Fatalf("default canonical nodes = %d, want 3: %+v", len(defaultSnap.Nodes), defaultSnap.Nodes)
		}

		snap, err := rec.Compile(choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Compile with pruning: %v", err)
		}
		if len(snap.Nodes) != 2 {
			t.Fatalf("pruned canonical nodes = %d, want 2: %+v", len(snap.Nodes), snap.Nodes)
		}
		if snap.Nodes[0].Outcome != choreo.OutcomeRejected || snap.Nodes[0].Error != "card declined" {
			t.Fatalf("first node = %+v, want rejected with %q", snap.Nodes[0], "card declined")
		}
		if snap.Nodes[1].Outcome != choreo.OutcomeRejected || strings.TrimSpace(snap.Nodes[1].Error) != "unexpected gateway panic" {
			t.Fatalf("second node = %+v, want rejected with %q", snap.Nodes[1], "unexpected gateway panic")
		}
		if len(snap.Flows) != 1 || snap.Flows[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("flows = %+v, want single rejected flow", snap.Flows)
		}
	})

	t.Run("records rejected outcome on panic(nil) before re-panicking", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("payments")

		var recovered any
		func() {
			defer func() {
				recovered = recover()
			}()
			if err := bc.RunInStep(context.Background(), &choreo.Step{
				StepID: "attempt-nil-panic",
				Kind:   choreo.KindCommand,
				Name:   "ChargeCard",
			}, func(_ context.Context) error {
				panic(nil)
			}); err != nil {
				t.Errorf("unexpected RunInStep error: %v", err)
			}
		}()

		if recovered == nil {
			t.Fatal("expected panic(nil) to be re-panicked")
		}
		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("raw nodes = %d, want 1", len(raw))
		}
		if raw[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("raw outcome = %q, want %q", raw[0].Outcome, choreo.OutcomeRejected)
		}
		if raw[0].Error == "" {
			t.Fatal("expected non-empty error for panic(nil)")
		}
	})

	t.Run("records runtime.Goexit cleanly without panicking", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("payments")

		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := bc.RunInStep(context.Background(), &choreo.Step{
				StepID: "attempt-goexit",
				Kind:   choreo.KindCommand,
				Name:   "ChargeCard",
			}, func(_ context.Context) error {
				runtime.Goexit()
				return nil
			}); err != nil {
				t.Errorf("unexpected RunInStep error: %v", err)
			}
		}()
		<-done

		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("raw nodes = %d, want 1", len(raw))
		}
		if raw[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("raw outcome = %q, want %q", raw[0].Outcome, choreo.OutcomeRejected)
		}
		if raw[0].Error != "runtime.Goexit" {
			t.Fatalf("raw error = %q, want %q", raw[0].Error, "runtime.Goexit")
		}
	})

	t.Run("propagates non-string panic value intact", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("payments")
		sentinel := errors.New("boom sentinel")

		var recovered any
		func() {
			defer func() {
				recovered = recover()
			}()
			if err := bc.RunInStep(context.Background(), &choreo.Step{
				StepID: "attempt-sentinel-panic",
				Kind:   choreo.KindCommand,
				Name:   "ChargeCard",
			}, func(_ context.Context) error {
				panic(sentinel)
			}); err != nil {
				t.Errorf("unexpected RunInStep error: %v", err)
			}
		}()

		errVal, ok := recovered.(error)
		if !ok || !errors.Is(errVal, sentinel) {
			t.Fatalf("recovered = %#v, want sentinel %v", recovered, sentinel)
		}
		raw := rec.RawNodes()
		if len(raw) != 1 {
			t.Fatalf("raw nodes = %d, want 1", len(raw))
		}
		if raw[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("raw outcome = %q, want %q", raw[0].Outcome, choreo.OutcomeRejected)
		}
		if raw[0].Error != sentinel.Error() {
			t.Fatalf("raw error = %q, want %q", raw[0].Error, sentinel.Error())
		}
	})
}

func TestRecorder_StrictStepValidationAndOutcomeOverride(t *testing.T) {
	t.Parallel()

	t.Run("nil bounded context and nil recorder remain no-op", func(t *testing.T) {
		t.Parallel()

		var nilBC *choreo.BoundedContext
		called := false
		if err := nilBC.RunInStep(context.Background(), nil, func(_ context.Context) error {
			called = true
			return nil
		}); err != nil {
			t.Fatalf("nilBC.RunInStep: %v", err)
		}
		if !called {
			t.Fatal("expected nilBC.RunInStep to invoke callback")
		}
		if _, id := nilBC.RecordStepCtx(context.Background(), nil); id != "" {
			t.Fatalf("nilBC.RecordStepCtx id = %q, want empty", id)
		}

		zeroBC := &choreo.BoundedContext{}
		called = false
		if err := zeroBC.RunInStep(context.Background(), nil, func(_ context.Context) error {
			called = true
			return nil
		}); err != nil {
			t.Fatalf("zeroBC.RunInStep: %v", err)
		}
		if !called {
			t.Fatal("expected zeroBC.RunInStep to invoke callback")
		}
		if _, id := zeroBC.RecordStepCtx(context.Background(), nil); id != "" {
			t.Fatalf("zeroBC.RecordStepCtx id = %q, want empty", id)
		}
	})

	t.Run("RunInStep rejects nil step without invoking callback", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("ordering")
		called := false
		err := bc.RunInStep(context.Background(), nil, func(_ context.Context) error {
			called = true
			return nil
		})
		if err == nil {
			t.Fatal("expected error for nil step")
		}
		if called {
			t.Fatal("callback must not run when step is nil")
		}
	})

	t.Run("RecordStepCtx records error on nil step", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("ordering")
		if id := bc.RecordStep(context.Background(), nil); id != "" {
			t.Fatalf("RecordStep(nil) = %q, want empty", id)
		}
		if _, err := rec.Compile(); err == nil {
			t.Fatal("expected Compile error after RecordStep(nil)")
		}
	})

	t.Run("RecordStepCtx records error for OutcomeSucceeded with non-empty error", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		bc := rec.BoundedContext("ordering")
		bc.RecordStep(context.Background(), &choreo.Step{
			StepID:  "bad-succeeded",
			Kind:    choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
			Error:   "boom",
		})
		if _, err := rec.Compile(); err == nil {
			t.Fatal("expected Compile error for OutcomeSucceeded with error text")
		}
	})

	t.Run("RunInStep forces OutcomeRejected on error, panic, and Goexit", func(t *testing.T) {
		t.Parallel()

		t.Run("callback error", func(t *testing.T) {
			t.Parallel()
			rec, recErr := choreo.NewRecorder()
			if recErr != nil {
				t.Fatalf("NewRecorder: %v", recErr)
			}
			bc := rec.BoundedContext("ordering")
			wantErr := errors.New("rejected by domain")
			err := bc.RunInStep(context.Background(), &choreo.Step{
				StepID:  "err-step",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			}, func(_ context.Context) error {
				return wantErr
			})
			if !errors.Is(err, wantErr) {
				t.Fatalf("err = %v, want %v", err, wantErr)
			}
			raw := rec.RawNodes()
			if len(raw) != 1 || raw[0].Outcome != choreo.OutcomeRejected || raw[0].Error != wantErr.Error() {
				t.Fatalf("raw = %+v, want rejected with %q", raw, wantErr.Error())
			}
		})

		t.Run("panic", func(t *testing.T) {
			t.Parallel()
			rec, recErr := choreo.NewRecorder()
			if recErr != nil {
				t.Fatalf("NewRecorder: %v", recErr)
			}
			bc := rec.BoundedContext("ordering")
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				if err := bc.RunInStep(context.Background(), &choreo.Step{
					StepID:  "panic-step",
					Kind:    choreo.KindCommand,
					Name:    "PlaceOrder",
					Outcome: choreo.OutcomeSucceeded,
				}, func(_ context.Context) error {
					panic("crash")
				}); err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			}()
			if recovered != "crash" {
				t.Fatalf("recovered = %v, want %q", recovered, "crash")
			}
			raw := rec.RawNodes()
			if len(raw) != 1 || raw[0].Outcome != choreo.OutcomeRejected || raw[0].Error != "crash" {
				t.Fatalf("raw = %+v, want rejected with %q", raw, "crash")
			}
		})

		t.Run("runtime.Goexit", func(t *testing.T) {
			t.Parallel()
			rec, recErr := choreo.NewRecorder()
			if recErr != nil {
				t.Fatalf("NewRecorder: %v", recErr)
			}
			bc := rec.BoundedContext("ordering")
			done := make(chan struct{})
			go func() {
				defer close(done)
				if err := bc.RunInStep(context.Background(), &choreo.Step{
					StepID:  "goexit-step",
					Kind:    choreo.KindCommand,
					Name:    "PlaceOrder",
					Outcome: choreo.OutcomeSucceeded,
				}, func(_ context.Context) error {
					runtime.Goexit()
					return nil
				}); err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			}()
			<-done
			raw := rec.RawNodes()
			if len(raw) != 1 || raw[0].Outcome != choreo.OutcomeRejected || raw[0].Error != "runtime.Goexit" {
				t.Fatalf("raw = %+v, want rejected with runtime.Goexit", raw)
			}
		})
	})

	t.Run("reused StepID never overwrites earlier span and fails Compile", func(t *testing.T) {
		t.Parallel()

		t.Run("nested RunInStep", func(t *testing.T) {
			t.Parallel()
			rec, recErr := choreo.NewRecorder()
			if recErr != nil {
				t.Fatalf("NewRecorder: %v", recErr)
			}
			bc := rec.BoundedContext("ordering")
			err := bc.RunInStep(context.Background(), &choreo.Step{
				StepID: "dup-id",
				Kind:   choreo.KindCommand,
				Name:   "Outer",
			}, func(ctx context.Context) error {
				return bc.RunInStep(ctx, &choreo.Step{
					StepID: "dup-id",
					Kind:   choreo.KindEvent,
					Name:   "Inner",
				}, func(_ context.Context) error {
					return nil
				})
			})
			if err != nil {
				t.Fatalf("RunInStep: %v", err)
			}
			if raw := rec.RawNodes(); len(raw) != 2 {
				t.Fatalf("raw len = %d, want 2: %+v", len(raw), raw)
			}
			if _, err := rec.Compile(); err == nil {
				t.Fatal("expected Compile error for duplicate StepID in nested RunInStep")
			}
		})

		t.Run("repeated RecordStep", func(t *testing.T) {
			t.Parallel()
			rec, recErr := choreo.NewRecorder()
			if recErr != nil {
				t.Fatalf("NewRecorder: %v", recErr)
			}
			bc := rec.BoundedContext("ordering")
			bc.RecordStep(context.Background(), &choreo.Step{
				StepID: "dup-leaf",
				Kind:   choreo.KindEvent,
				Name:   "First",
			})
			bc.RecordStep(context.Background(), &choreo.Step{
				StepID: "dup-leaf",
				Kind:   choreo.KindEvent,
				Name:   "Second",
			})
			raw := rec.RawNodes()
			if len(raw) != 2 || raw[0].Name != "First" || raw[1].Name != "Second" {
				t.Fatalf("raw = %+v, want both First and Second preserved", raw)
			}
			if _, err := rec.Compile(); err == nil {
				t.Fatal("expected Compile error for duplicate StepID in RecordStep")
			}
		})
	})
}

func TestRecorder_BindingsStrictnessAndTrimming(t *testing.T) {
	t.Parallel()

	t.Run("nil recorder is safe no-op", func(t *testing.T) {
		t.Parallel()
		var nilRec *choreo.Recorder
		nilRec.BindCorrelation("k", "s")
		nilRec.BindTraceState("k", choreo.TraceState{TraceID: "t"})
		if _, ok := nilRec.LookupCorrelation("k"); ok {
			t.Fatal("expected false from nil LookupCorrelation")
		}
		if _, ok := nilRec.LookupTraceState("k"); ok {
			t.Fatal("expected false from nil LookupTraceState")
		}
	})

	t.Run("correlation trims keys, allows idempotent rebind, rejects conflict", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		rec.BindCorrelation("  cmd:1  ", "  step-1  ")
		rec.BindCorrelation("cmd:1", "step-1")
		got, ok := rec.LookupCorrelation(" cmd:1 ")
		if !ok || got != "step-1" {
			t.Fatalf("LookupCorrelation = (%q, %v), want (%q, true)", got, ok, "step-1")
		}
		if _, err := rec.Compile(); err != nil {
			t.Fatalf("unexpected Compile error after idempotent rebind: %v", err)
		}

		rec.BindCorrelation("cmd:1", "step-2")
		if got, ok := rec.LookupCorrelation("cmd:1"); !ok || got != "step-1" {
			t.Fatalf("first binding must be preserved: got (%q, %v)", got, ok)
		}
		if _, err := rec.Compile(); err == nil {
			t.Fatal("expected Compile error on conflicting correlation binding")
		}
	})

	t.Run("trace state trims keys, allows idempotent rebind, rejects conflict", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		st1 := choreo.TraceState{TraceID: "t1", CurrentStepID: "s1", FlowKey: "f1"}
		st2 := choreo.TraceState{TraceID: "t1", CurrentStepID: "s2", FlowKey: "f1"}
		rec.BindTraceState("  evt:1  ", st1)
		rec.BindTraceState("evt:1", st1)
		got, ok := rec.LookupTraceState(" evt:1 ")
		if !ok || got != st1 {
			t.Fatalf("LookupTraceState = (%+v, %v), want (%+v, true)", got, ok, st1)
		}
		if _, err := rec.Compile(); err != nil {
			t.Fatalf("unexpected Compile error after idempotent rebind: %v", err)
		}

		rec.BindTraceState("evt:1", st2)
		if got, ok := rec.LookupTraceState("evt:1"); !ok || got != st1 {
			t.Fatalf("first trace state binding must be preserved: got (%+v, %v)", got, ok)
		}
		if _, err := rec.Compile(); err == nil {
			t.Fatal("expected Compile error on conflicting trace state binding")
		}
	})

	t.Run("empty bindings record errors joined by Compile", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		rec.BindCorrelation("   ", "step-1")
		rec.BindCorrelation("cmd:1", "   ")
		rec.BindTraceState("   ", choreo.TraceState{TraceID: "t1"})
		_, err := rec.Compile()
		if err == nil {
			t.Fatal("expected Compile error for empty bindings")
		}
		msg := err.Error()
		if !strings.Contains(msg, "BindCorrelation") || !strings.Contains(msg, "BindTraceState") {
			t.Fatalf("expected joined binding errors, got: %s", msg)
		}
	})
}

func TestReadSnapshotFile_Validation(t *testing.T) {
	t.Parallel()

	baseSnapshot := func() choreo.Snapshot {
		return choreo.Snapshot{
			Version:     choreo.SnapshotVersion,
			GeneratedAt: choreo.DefaultCanonicalTimestamp,
			Nodes: []choreo.Node{
				{ID: "n1", TraceID: "trace-1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Timestamp: choreo.DefaultCanonicalTimestamp},
			},
			Edges: []choreo.Edge{
				{From: "n1", To: "n2", TraceID: "trace-1"},
			},
			Flows: []choreo.Flow{
				{TraceID: "trace-1", AnchorNodeID: "n1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded, NodeCount: 1},
			},
		}
	}

	writeSnap := func(t *testing.T, snap choreo.Snapshot) string {
		t.Helper()
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		path := filepath.Join(t.TempDir(), "snap.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		return path
	}

	t.Run("accepts valid snapshot", func(t *testing.T) {
		t.Parallel()
		path := writeSnap(t, baseSnapshot())
		if _, err := choreo.ReadSnapshotFile(path); err != nil {
			t.Fatalf("ReadSnapshotFile: %v", err)
		}
	})

	cases := []struct {
		name   string
		mutate func(*choreo.Snapshot)
	}{
		{"wrong version", func(s *choreo.Snapshot) { s.Version = "2" }},
		{"empty version", func(s *choreo.Snapshot) { s.Version = "  " }},
		{"node empty id", func(s *choreo.Snapshot) { s.Nodes[0].ID = "  " }},
		{"node duplicate id", func(s *choreo.Snapshot) { s.Nodes = append(s.Nodes, s.Nodes[0]) }},
		{"node empty traceId", func(s *choreo.Snapshot) { s.Nodes[0].TraceID = "" }},
		{"node invalid kind", func(s *choreo.Snapshot) { s.Nodes[0].Kind = "bogus" }},
		{"edge empty from", func(s *choreo.Snapshot) { s.Edges[0].From = "" }},
		{"edge empty to", func(s *choreo.Snapshot) { s.Edges[0].To = " " }},
		{"edge empty traceId", func(s *choreo.Snapshot) { s.Edges[0].TraceID = "" }},
		{"flow empty traceId", func(s *choreo.Snapshot) { s.Flows[0].TraceID = "" }},
		{"flow empty anchorNodeId", func(s *choreo.Snapshot) { s.Flows[0].AnchorNodeID = " " }},
		{"flow invalid kind", func(s *choreo.Snapshot) { s.Flows[0].Kind = "unknown" }},
		{"flow empty name", func(s *choreo.Snapshot) { s.Flows[0].Name = "" }},
		{"flow invalid outcome", func(s *choreo.Snapshot) { s.Flows[0].Outcome = "pending" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snap := baseSnapshot()
			tc.mutate(&snap)
			path := writeSnap(t, snap)
			if _, err := choreo.ReadSnapshotFile(path); err == nil {
				t.Fatalf("expected ReadSnapshotFile error for %s", tc.name)
			}
		})
	}
}
