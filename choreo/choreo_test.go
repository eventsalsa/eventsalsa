package choreo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"eventsalsa.dev/choreo"
)

func TestRecorder_HTTPEntrypointMetadataAndDeterminism(t *testing.T) {
	t.Parallel()

	fixed := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	buildWithHTTP := func() *choreo.Snapshot {
		rec := choreo.NewRecorder(choreo.WithRecorderClock(func() time.Time { return fixed }))
		mux := http.NewServeMux()
		mux.HandleFunc("POST /orders/{id}/place", func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			err := rec.BoundedContext("ordering").RunInStep(ctx, &choreo.Step{
				Kind:     choreo.KindCommand,
				Name:     "PlaceOrder",
				Metadata: map[string]any{"messageId": "volatile-1", "sku": "SKU-1"},
			}, func(cmdCtx context.Context) error {
				_, _ = rec.BoundedContext("ordering").RecordStepCtx(cmdCtx, &choreo.Step{
					Kind:      choreo.KindEvent,
					Name:      "OrderPlaced",
					Timestamp: fixed.Add(time.Second).Format(time.RFC3339),
				})
				return nil
			})
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		})

		srv := choreo.HTTPMiddleware(rec, "ordering", mux)
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/orders/ord-1/place", http.NoBody)
		req.Header.Set(choreo.HeaderFlow, "happy-place")
		rr := httptest.NewRecorder()
		srv.ServeHTTP(rr, req)

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		return snap
	}

	buildDirect := func() *choreo.Snapshot {
		rec := choreo.NewRecorder(choreo.WithRecorderClock(func() time.Time { return fixed }))
		ctx := choreo.WithFlowKey(context.Background(), "happy-place")
		if err := rec.BoundedContext("ordering").RunInStep(ctx, &choreo.Step{
			Kind:     choreo.KindCommand,
			Name:     "PlaceOrder",
			Metadata: map[string]any{"sku": "SKU-1"},
		}, func(cmdCtx context.Context) error {
			rec.BoundedContext("ordering").RecordStep(cmdCtx, &choreo.Step{
				Kind: choreo.KindEvent,
				Name: "OrderPlaced",
			})
			return nil
		}); err != nil {
			t.Fatalf("RunInStep direct failed: %v", err)
		}
		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("compile direct failed: %v", err)
		}
		return snap
	}

	withHTTP := buildWithHTTP()
	direct := buildDirect()

	findByName := func(nodes []choreo.Node, name string) (choreo.Node, bool) {
		for _, n := range nodes {
			if n.Name == name {
				return n, true
			}
		}
		return choreo.Node{}, false
	}

	httpCmd, ok := findByName(withHTTP.Nodes, "PlaceOrder")
	if !ok {
		t.Fatal("missing PlaceOrder in HTTP snapshot")
	}
	directCmd, ok := findByName(direct.Nodes, "PlaceOrder")
	if !ok {
		t.Fatal("missing PlaceOrder in direct snapshot")
	}
	if httpCmd.ID != directCmd.ID {
		t.Fatalf("HTTP entrypoint invariance violated: %q != %q", httpCmd.ID, directCmd.ID)
	}
	if !httpCmd.PublicCommand {
		t.Fatal("expected PlaceOrder from HTTP to have PublicCommand = true")
	}
	if httpCmd.ParentID != "" {
		t.Fatalf("expected public root command without transport node parent, got %q", httpCmd.ParentID)
	}
	if got := httpCmd.Metadata["entrypoint"]; got != "POST /orders/{id}/place" {
		t.Fatalf("expected entrypoint metadata %q, got %#v", "POST /orders/{id}/place", got)
	}
	if _, leaked := httpCmd.Metadata["messageId"]; leaked {
		t.Fatal("expected messageId to be scrubbed")
	}

	httpEvt, _ := findByName(withHTTP.Nodes, "OrderPlaced")
	directEvt, _ := findByName(direct.Nodes, "OrderPlaced")
	if httpEvt.ID != directEvt.ID {
		t.Fatalf("downstream event ID mismatch: %q != %q", httpEvt.ID, directEvt.ID)
	}
	if len(withHTTP.Flows) != 1 || withHTTP.Flows[0].AnchorNodeID != httpCmd.ID {
		t.Fatalf("expected flow anchor on public command %q, got %+v", httpCmd.ID, withHTTP.Flows)
	}
}

func TestCanonicalize_DeterministicAcrossConcurrentExecution(t *testing.T) {
	t.Parallel()

	runScenario := func(reverseOrder bool) []byte {
		rec := choreo.NewRecorder()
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

func TestCanonicalize_FallbackParentAndDeliveryPrefixRejection(t *testing.T) {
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
			ID:               "in-1",
			ParentID:         "missing-outbox-node",
			FallbackParentID: "edge-1",
			TraceID:          "t-async",
			FlowKey:          "async-reject",
			BC:               "payments",
			Kind:             choreo.KindBoundary,
			BoundaryRole:     choreo.BoundaryInboundACL,
			Contract:         "orders.integration.placed.v1",
			Name:             "OrderPlacedInbound",
			Outcome:          choreo.OutcomeSucceeded,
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
		},
		{
			ID:       "pol-1",
			ParentID: "evt-1",
			TraceID:  "t-async",
			FlowKey:  "async-reject",
			BC:       "ordering",
			Kind:     choreo.KindPolicy,
			Name:     "PaymentPolicy",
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
	if !byName["CollectPayment"].PublicCommand {
		t.Fatal("delivery-prefix command must be promoted to PublicCommand")
	}
	if byName["CancelOrder"].PublicCommand {
		t.Fatal("downstream reactive command must remain PublicCommand = false")
	}
	if byName["OrderPlacedInbound"].ParentID != byName["PaymentRequestedWebhook"].ID {
		t.Fatalf("expected FallbackParentID attachment onto webhook boundary, got parent %q", byName["OrderPlacedInbound"].ParentID)
	}
}

func TestCanonicalize_RetryPruningVsValidMultiStepsAndCycles(t *testing.T) {
	t.Parallel()

	raw := []choreo.RawNode{
		{ID: "r-fail", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeRejected, Error: "occ"},
		{ID: "r-fail-child", ParentID: "r-fail", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindEvent, Name: "Aborted"},
		{ID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "r-ok-child", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderConfirmed"},
		{ID: "item-1", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "AddItem", Outcome: choreo.OutcomeSucceeded},
		{ID: "item-2", ParentID: "r-ok", TraceID: "t1", FlowKey: "retry", BC: "ordering", Kind: choreo.KindCommand, Name: "AddItem", Outcome: choreo.OutcomeSucceeded},
	}

	snap, err := choreo.Canonicalize(raw)
	if err != nil {
		t.Fatalf("Canonicalize failed: %v", err)
	}
	for _, n := range snap.Nodes {
		if n.Name == "Aborted" {
			t.Fatal("superseded failed retry child should be pruned")
		}
	}
	addCount := 0
	for _, n := range snap.Nodes {
		if n.Name == "AddItem" {
			addCount++
		}
	}
	if addCount != 2 {
		t.Fatalf("AddItem count = %d, want 2 (valid repeated calls must not collapse)", addCount)
	}

	cycleNodes := []choreo.RawNode{
		{ID: "a", ParentID: "b", TraceID: "c1", BC: "x", Kind: choreo.KindPolicy, Name: "P1"},
		{ID: "b", ParentID: "a", TraceID: "c1", BC: "x", Kind: choreo.KindCommand, Name: "C1"},
	}
	if _, cycleErr := choreo.Canonicalize(cycleNodes); cycleErr == nil {
		t.Fatal("expected cycle detection error")
	}
}

func TestRecorder_MultiProcessRawDirRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(choreo.EnvRawDir, dir)

	rec1 := choreo.NewRecorder()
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

	rec2 := choreo.NewRecorder()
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
