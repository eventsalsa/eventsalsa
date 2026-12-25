package trace_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

type (
	requestChargeCmd struct{ PaymentID string }
	handleInboundCmd struct{ PaymentID string }
	issueReceiptCmd  struct{ PaymentID string }
)

// chargeGateway models a production outbound port whose HTTP implementation owns
// transport details and HTTP status-to-error translation.
type chargeGateway interface {
	Charge(ctx context.Context, path string) error
}

type httpChargeGateway struct {
	baseURL string
	client  *http.Client
}

func (g *httpChargeGateway) Charge(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+path, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("gateway HTTP status %d", resp.StatusCode)
	}
	return nil
}

type tracedChargeGateway struct {
	rec      *choreo.Recorder
	next     chargeGateway
	bc       string
	external string
	opts     []trace.ExternalOption
}

func (g *tracedChargeGateway) Charge(ctx context.Context, path string) error {
	return trace.RunExternalCall(ctx, g.rec, g.bc, g.external, func(extCtx context.Context) error {
		return g.next.Charge(extCtx, path)
	}, g.opts...)
}

func TestRunExternalCall_GatewayDecoratorAndGuards(t *testing.T) {
	t.Parallel()

	var attempts int
	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		switch r.URL.Path {
		case "/fail-422":
			w.WriteHeader(http.StatusUnprocessableEntity)
		case "/fail-502":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(gatewaySrv.Close)

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	prodGateway := &httpChargeGateway{
		baseURL: gatewaySrv.URL,
		client:  gatewaySrv.Client(),
	}
	tracedGateway := &tracedChargeGateway{
		rec:      rec,
		bc:       "payments",
		external: "Stripe",
		opts: []trace.ExternalOption{
			trace.WithOutboundACL("Stripe Charge ACL"),
			trace.WithExternalMapping("payments.ChargePolicy -> Stripe Charges API"),
		},
		next: prodGateway,
	}

	// Untraced background call outside any active flow emits zero spans.
	if err := tracedGateway.Charge(context.Background(), "/health"); err != nil {
		t.Fatalf("untraced Charge: %v", err)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes for untraced background call, got %d", got)
	}

	assertRunExternalCallGuards(t, rec)

	bus, rawStore := newPaymentsCommandHarness(t, rec, nil)
	appendChargeRequested := func(flowKey, paymentID string) store.PersistedEvent {
		t.Helper()
		ctx := choreo.WithFlowKey(context.Background(), flowKey)
		if dErr := bus.Dispatch(ctx, requestChargeCmd{PaymentID: paymentID}); dErr != nil {
			t.Fatalf("Dispatch(%s): %v", flowKey, dErr)
		}
		ev := rawStore.appended[len(rawStore.appended)-1]
		return store.PersistedEvent{
			EventID:      ev.EventID,
			StreamType:   "Payment",
			StreamID:     paymentID,
			EventType:    "ChargeRequested",
			EventVersion: 1,
		}
	}

	// 1. Happy outbound HTTP call with custom ACL/mapping + default options with padded externalName.
	chargePE := appendChargeRequested("charge-flow", "pay-1")
	chargeReactor, err := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "charge_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			if err := tracedGateway.Charge(rCtx, "/charges"); err != nil {
				return err
			}
			return trace.RunExternalCall(rCtx, rec, "payments", "  SendGrid  ", func(context.Context) error {
				return nil
			})
		},
	}, trace.WithPolicyName("ChargePolicy"))
	if err != nil {
		t.Fatalf("WrapReactor charge: %v", err)
	}
	if rErr := chargeReactor.React(trace.ForEvent(context.Background(), rec, chargePE), chargePE); rErr != nil {
		t.Fatalf("React ok: %v", rErr)
	}

	// 2. Non-HTTP RunExternalCall error propagates and records rejection with default ACL/mapping.
	extErr := errors.New("smtp unavailable")
	errPE := appendChargeRequested("mailgun-failed", "pay-err")
	errReactor, err := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "err_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			return trace.RunExternalCall(rCtx, rec, "payments", "  Mailgun  ", func(context.Context) error {
				return extErr
			})
		},
	}, trace.WithPolicyName("MailgunPolicy"))
	if err != nil {
		t.Fatalf("WrapReactor mailgun: %v", err)
	}
	if rErr := errReactor.React(trace.ForEvent(context.Background(), rec, errPE), errPE); !errors.Is(rErr, extErr) {
		t.Fatalf("React mailgun error = %v, want %v", rErr, extErr)
	}

	// 3. HTTP 422 and 502 are translated to errors by httpChargeGateway and recorded as rejected.
	for _, tc := range []struct {
		flowKey   string
		paymentID string
		path      string
		wantErr   string
	}{
		{flowKey: "charge-422", paymentID: "pay-422", path: "/fail-422", wantErr: "gateway HTTP status 422"},
		{flowKey: "charge-502", paymentID: "pay-502", path: "/fail-502", wantErr: "gateway HTTP status 502"},
	} {
		pe := appendChargeRequested(tc.flowKey, tc.paymentID)
		failReactor, err := trace.WrapReactor(rec, "payments", &namedStubReactor{
			name: "fail_reactor",
			fn: func(rCtx context.Context, _ store.PersistedEvent) error {
				return tracedGateway.Charge(rCtx, tc.path)
			},
		}, trace.WithPolicyName("ChargePolicy"))
		if err != nil {
			t.Fatalf("WrapReactor fail: %v", err)
		}
		rErr := failReactor.React(trace.ForEvent(context.Background(), rec, pe), pe)
		if rErr == nil || rErr.Error() != tc.wantErr {
			t.Fatalf("React %s error = %v, want %q", tc.path, rErr, tc.wantErr)
		}
	}

	if attempts != 4 {
		t.Fatalf("gateway attempts = %d, want 4", attempts)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	assertExternalFlowNodes(t, snap.Nodes, "charge-flow", "Stripe", "Stripe Charge ACL",
		"payments.ChargePolicy -> Stripe Charges API", choreo.BoundaryOutboundACL, choreo.OutcomeSucceeded, "")
	assertExternalFlowNodes(t, snap.Nodes, "charge-flow", "SendGrid", "SendGrid Outbound ACL",
		"payments -> SendGrid", choreo.BoundaryOutboundACL, choreo.OutcomeSucceeded, "")
	assertExternalFlowNodes(t, snap.Nodes, "mailgun-failed", "Mailgun", "Mailgun Outbound ACL",
		"payments -> Mailgun", choreo.BoundaryOutboundACL, choreo.OutcomeRejected, extErr.Error())
	assertExternalFlowNodes(t, snap.Nodes, "charge-422", "Stripe", "Stripe Charge ACL",
		"payments.ChargePolicy -> Stripe Charges API", choreo.BoundaryOutboundACL, choreo.OutcomeRejected, "gateway HTTP status 422")
	assertExternalFlowNodes(t, snap.Nodes, "charge-502", "Stripe", "Stripe Charge ACL",
		"payments.ChargePolicy -> Stripe Charges API", choreo.BoundaryOutboundACL, choreo.OutcomeRejected, "gateway HTTP status 502")
}

func assertRunExternalCallGuards(t *testing.T, rec *choreo.Recorder) {
	t.Helper()

	if err := trace.RunExternalCall(context.Background(), rec, "payments", "SendGrid", nil); err == nil {
		t.Fatal("RunExternalCall(nil fn) = nil, want error")
	}
	var ran bool
	if err := trace.RunExternalCall(context.Background(), nil, "payments", "SendGrid", func(context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("RunExternalCall(nil rec): ran=%v err=%v, want true/nil", ran, err)
	}
	ran = false
	if err := trace.RunExternalCall(context.Background(), rec, "payments", "   ", func(context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("RunExternalCall(blank name): ran=%v err=%v, want true/nil", ran, err)
	}
	ran = false
	if err := trace.RunExternalCall(context.Background(), rec, "payments", "SendGrid", func(context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("RunExternalCall(untraced ctx): ran=%v err=%v, want true/nil", ran, err)
	}
	var gotCtx context.Context
	//nolint:staticcheck // intentionally verifies nil context fallback
	if err := trace.RunExternalCall(nil, rec, "payments", "SendGrid", func(ctx context.Context) error {
		gotCtx = ctx
		return nil
	}); err != nil || gotCtx == nil {
		t.Fatalf("RunExternalCall(nil ctx): ctx=%v err=%v, want non-nil ctx and nil err", gotCtx, err)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes from guarded RunExternalCall invocations, got %d", got)
	}
}

func TestRunExternalCall_PanicPropagationAndRejection(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	ctx := choreo.WithFlowKey(context.Background(), "outbound-panic-flow")
	const wantPanic = "outbound gateway panic"

	gotPanic := capturePanic(func() {
		if err := trace.RunExternalCall(ctx, rec, "payments", "  Stripe  ", func(context.Context) error {
			panic(wantPanic)
		}); err != nil {
			t.Errorf("unexpected error before panic: %v", err)
		}
	})
	if gotPanic != wantPanic {
		t.Fatalf("panic = %v, want %q", gotPanic, wantPanic)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	assertExternalFlowNodes(t, snap.Nodes, "outbound-panic-flow", "Stripe", "Stripe Outbound ACL",
		"payments -> Stripe", choreo.BoundaryOutboundACL, choreo.OutcomeRejected, wantPanic)
}

func TestRunInboundExternal_GuardsDefaultsOverridesAndNilCtx(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	if err := trace.RunInboundExternal(context.Background(), rec, "payments", "Stripe", nil); err == nil {
		t.Fatal("RunInboundExternal(nil fn) = nil, want error")
	}

	var ran bool
	if err := trace.RunInboundExternal(context.Background(), nil, "payments", "Stripe", func(context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("RunInboundExternal(nil rec): ran=%v err=%v, want true/nil", ran, err)
	}

	ran = false
	if err := trace.RunInboundExternal(context.Background(), rec, "payments", "  ", func(context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("RunInboundExternal(blank name): ran=%v err=%v, want true/nil", ran, err)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes from guarded RunInboundExternal invocations, got %d", got)
	}

	// nil context falls back to context.Background() and records default ACL/mapping with trimmed external name.
	var nilCtxChild context.Context
	//nolint:staticcheck // intentionally verifies nil context fallback
	if err := trace.RunInboundExternal(nil, rec, "payments", "  Stripe  ", func(aclCtx context.Context) error {
		nilCtxChild = aclCtx
		return nil
	}); err != nil || nilCtxChild == nil {
		t.Fatalf("RunInboundExternal(nil ctx): ctx=%v err=%v, want non-nil ctx and nil err", nilCtxChild, err)
	}

	// Default ACL name, default mapping, and whitespace trimming on externalName.
	defaultCtx := choreo.WithFlowKey(context.Background(), "inbound-default-flow")
	if err := trace.RunInboundExternal(defaultCtx, rec, "payments", "  Adyen  ", func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("RunInboundExternal default: %v", err)
	}

	// Custom ACL name, custom mapping, and error propagation.
	boom := errors.New("inbound delivery rejected")
	errCtx := choreo.WithFlowKey(context.Background(), "inbound-override-flow")
	err := trace.RunInboundExternal(errCtx, rec, "payments", "  Stripe  ", func(context.Context) error {
		return boom
	},
		trace.WithInboundACL("Custom Webhook ACL"),
		trace.WithExternalMapping("Stripe webhook -> payments.handleInboundCmd"),
	)
	if !errors.Is(err, boom) {
		t.Fatalf("RunInboundExternal error = %v, want %v", err, boom)
	}

	snap, compileErr := rec.Compile()
	if compileErr != nil {
		t.Fatalf("Compile: %v", compileErr)
	}
	assertExternalFlowNodes(t, snap.Nodes, "", "Stripe", "Stripe Inbound ACL",
		"Stripe -> payments", choreo.BoundaryInboundACL, choreo.OutcomeSucceeded, "")
	assertExternalFlowNodes(t, snap.Nodes, "inbound-default-flow", "Adyen", "Adyen Inbound ACL",
		"Adyen -> payments", choreo.BoundaryInboundACL, choreo.OutcomeSucceeded, "")
	assertExternalFlowNodes(t, snap.Nodes, "inbound-override-flow", "Stripe", "Custom Webhook ACL",
		"Stripe webhook -> payments.handleInboundCmd", choreo.BoundaryInboundACL, choreo.OutcomeRejected, boom.Error())
}

func TestRunInboundExternal_PanicPropagationAndRejection(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	ctx := choreo.WithFlowKey(context.Background(), "inbound-panic-flow")
	const wantPanic = "inbound adapter panic"

	gotPanic := capturePanic(func() {
		if err := trace.RunInboundExternal(ctx, rec, "payments", "  Stripe  ", func(context.Context) error {
			panic(wantPanic)
		}); err != nil {
			t.Errorf("unexpected error before panic: %v", err)
		}
	})
	if gotPanic != wantPanic {
		t.Fatalf("panic = %v, want %q", gotPanic, wantPanic)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	assertExternalFlowNodes(t, snap.Nodes, "inbound-panic-flow", "Stripe", "Stripe Inbound ACL",
		"Stripe -> payments", choreo.BoundaryInboundACL, choreo.OutcomeRejected, wantPanic)
}

func TestRunInboundExternal_DomainCommandRejectionVerifiesSpec(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	rejectErr := errors.New("duplicate payment")
	bus, _ := newPaymentsCommandHarness(t, rec, func(context.Context, handleInboundCmd) error {
		return command.Reject(rejectErr)
	})

	flowCtx := choreo.WithFlowKey(context.Background(), "inbound-rejected-flow")
	inErr := trace.RunInboundExternal(flowCtx, rec, "payments", "Stripe", func(aclCtx context.Context) error {
		return bus.Dispatch(aclCtx, handleInboundCmd{PaymentID: "pay-dup"})
	})
	if !errors.Is(inErr, rejectErr) {
		t.Fatalf("RunInboundExternal error = %v, want %v", inErr, rejectErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Flows) != 1 || snap.Flows[0].Outcome != choreo.OutcomeRejected {
		t.Fatalf("Flows = %+v, want single Flow with OutcomeRejected", snap.Flows)
	}
	assertExternalFlowNodes(t, snap.Nodes, "inbound-rejected-flow", "Stripe", "Stripe Inbound ACL",
		"Stripe -> payments", choreo.BoundaryInboundACL, choreo.OutcomeRejected, rejectErr.Error())

	var sawRejectedCmd bool
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		if n.Kind == choreo.KindCommand && n.Name == "handleInboundCmd" {
			sawRejectedCmd = true
			if n.External != "Stripe" || n.Actor != "" || n.Outcome != choreo.OutcomeRejected || n.Error != rejectErr.Error() {
				t.Fatalf("handleInboundCmd = %+v, want External=Stripe Actor=\"\" Outcome=rejected Error=%q",
					*n, rejectErr.Error())
			}
		}
	}
	if !sawRejectedCmd {
		t.Fatalf("missing rejected handleInboundCmd node: %+v", snap.Nodes)
	}

	specSrc := `context payments {
  external Stripe {
    dispatches handleInboundCmd via "Stripe Inbound ACL"
  }

  event PaymentCaptured v1

  command handleInboundCmd {
    emits PaymentCaptured
  }
}

scenario "inbound-rejected-flow" {
  step payments.handleInboundCmd from Stripe -> rejected
}
`
	f, diags := spec.ParseFile("payments.choreo", []byte(specSrc))
	if len(diags) > 0 {
		t.Fatalf("ParseFile: %+v", diags)
	}
	ws := spec.MergeFiles("", f)
	report, vErr := spec.Verify(ws, snap, spec.VerifyConfig{AllowUnexercised: true})
	if vErr != nil {
		t.Fatalf("spec.Verify: %v", vErr)
	}
	if !report.OK {
		t.Fatalf("spec.Verify mismatches: %+v", report.Mismatches)
	}
}

func TestRunInboundExternal_BoundaryStopsBeforeDispatch(t *testing.T) {
	t.Parallel()

	t.Run("error return stops before dispatch", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		sigErr := errors.New("invalid signature")
		ctx := choreo.WithFlowKey(context.Background(), "inbound-stop-err")
		err := trace.RunInboundExternal(ctx, rec, "payments", "Stripe", func(context.Context) error {
			return sigErr
		})
		if !errors.Is(err, sigErr) {
			t.Fatalf("RunInboundExternal error = %v, want %v", err, sigErr)
		}

		snap, compileErr := rec.Compile()
		if compileErr != nil {
			t.Fatalf("Compile: %v", compileErr)
		}
		assertExternalFlowNodes(t, snap.Nodes, "inbound-stop-err", "Stripe", "Stripe Inbound ACL",
			"Stripe -> payments", choreo.BoundaryInboundACL, choreo.OutcomeRejected, sigErr.Error())
		assertNoChildCommandsUnderInboundACL(t, snap.Nodes)
	})

	t.Run("clean drop returns nil without dispatch", func(t *testing.T) {
		t.Parallel()

		rec, recErr := choreo.NewRecorder()

		if recErr != nil {

			t.Fatalf("NewRecorder: %v", recErr)

		}
		ctx := choreo.WithFlowKey(context.Background(), "inbound-stop-drop")
		if err := trace.RunInboundExternal(ctx, rec, "payments", "Stripe", func(context.Context) error {
			return nil
		}); err != nil {
			t.Fatalf("RunInboundExternal drop error = %v, want nil", err)
		}

		snap, compileErr := rec.Compile()
		if compileErr != nil {
			t.Fatalf("Compile: %v", compileErr)
		}
		assertExternalFlowNodes(t, snap.Nodes, "inbound-stop-drop", "Stripe", "Stripe Inbound ACL",
			"Stripe -> payments", choreo.BoundaryInboundACL, choreo.OutcomeSucceeded, "")
		assertNoChildCommandsUnderInboundACL(t, snap.Nodes)
	})
}

func TestRunInboundExternal_LinksInboundACLCommandAndVerifiesSpec(t *testing.T) {
	t.Parallel()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	bus, rawStore := newPaymentsCommandHarness(t, rec, nil)

	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(gatewaySrv.Close)
	extGateway := &tracedChargeGateway{
		rec:      rec,
		bc:       "payments",
		external: "Stripe",
		opts:     []trace.ExternalOption{trace.WithOutboundACL("Stripe Charge ACL")},
		next: &httpChargeGateway{
			baseURL: gatewaySrv.URL,
			client:  gatewaySrv.Client(),
		},
	}

	// 1. Customer dispatches requestChargeCmd + reactor sends outbound call via decorated gateway port.
	flowCtx := choreo.WithFlowKey(context.Background(), "card-flow")
	if dErr := bus.Dispatch(flowCtx, requestChargeCmd{PaymentID: "pay-42"}); dErr != nil {
		t.Fatalf("Dispatch requestChargeCmd: %v", dErr)
	}
	pe := store.PersistedEvent{
		EventID:      rawStore.appended[0].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-42",
		EventType:    "ChargeRequested",
		EventVersion: 1,
	}
	chargeReactor, err := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "charge_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			return extGateway.Charge(rCtx, "/v1/charges")
		},
	}, trace.WithPolicyName("ChargePolicy"))
	if err != nil {
		t.Fatalf("WrapReactor charge: %v", err)
	}
	if rErr := chargeReactor.React(trace.ForEvent(context.Background(), rec, pe), pe); rErr != nil {
		t.Fatalf("React charge: %v", rErr)
	}

	// 2. Inbound external delivery invokes RunInboundExternal and dispatches handleInboundCmd.
	if inErr := trace.RunInboundExternal(flowCtx, rec, "payments", "Stripe", func(aclCtx context.Context) error {
		return bus.Dispatch(aclCtx, handleInboundCmd{PaymentID: "pay-42"})
	}, trace.WithInboundACL("Stripe Inbound ACL")); inErr != nil {
		t.Fatalf("RunInboundExternal: %v", inErr)
	}

	// 3. Downstream policy reacts to PaymentCaptured and dispatches issueReceiptCmd.
	capturedPE := store.PersistedEvent{
		EventID:      rawStore.appended[1].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-42",
		EventType:    "PaymentCaptured",
		EventVersion: 1,
	}
	receiptReactor, err := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "receipt_reactor",
		fn: func(rCtx context.Context, ev store.PersistedEvent) error {
			causeCtx, cErr := cqrspostgres.ContextWithEventCausation(rCtx, ev)
			if cErr != nil {
				return cErr
			}
			return bus.Dispatch(causeCtx, issueReceiptCmd{PaymentID: ev.StreamID})
		},
	}, trace.WithPolicyName("ReceiptPolicy"))
	if err != nil {
		t.Fatalf("WrapReactor receipt: %v", err)
	}
	if rErr := receiptReactor.React(trace.ForEvent(context.Background(), rec, capturedPE), capturedPE); rErr != nil {
		t.Fatalf("React receipt: %v", rErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	nodesByID := make(map[string]choreo.Node, len(snap.Nodes))
	for i := range snap.Nodes {
		nodesByID[snap.Nodes[i].ID] = snap.Nodes[i]
	}
	var sawInboundCmd, sawReceiptCmd bool
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		if n.Kind == choreo.KindCommand && n.Name == "handleInboundCmd" {
			sawInboundCmd = true
			parent, hasParent := nodesByID[n.ParentID]
			if n.External != "Stripe" || n.Actor != "" || !hasParent || parent.BoundaryRole != choreo.BoundaryInboundACL {
				t.Fatalf("handleInboundCmd = %+v (parent=%+v), want External=Stripe Actor=\"\" under BoundaryInboundACL",
					*n, parent)
			}
			grandParent, hasGP := nodesByID[parent.ParentID]
			if !hasGP || grandParent.Kind != choreo.KindExternal || grandParent.Name != "Stripe" {
				t.Fatalf("inbound ACL parent = %+v, want KindExternal Stripe", grandParent)
			}
		}
		if n.Kind == choreo.KindCommand && n.Name == "issueReceiptCmd" {
			sawReceiptCmd = true
			if n.External != "" || n.Actor != "" {
				t.Fatalf("downstream issueReceiptCmd = %+v, want External=\"\" Actor=\"\"", *n)
			}
		}
	}
	if !sawInboundCmd || !sawReceiptCmd {
		t.Fatalf("missing expected command nodes (inbound=%v receipt=%v): %+v", sawInboundCmd, sawReceiptCmd, snap.Nodes)
	}

	specSrc := `context payments {
  actor Customer {
    dispatches requestChargeCmd
  }

  external Stripe {
    dispatches handleInboundCmd via "Stripe Inbound ACL"
  }

  event ChargeRequested v1
  event PaymentCaptured v1
  event ReceiptIssued v1

  command requestChargeCmd {
    emits ChargeRequested
  }

  command handleInboundCmd {
    emits PaymentCaptured
  }

  command issueReceiptCmd {
    emits ReceiptIssued
  }

  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }

  policy ReceiptPolicy {
    on PaymentCaptured {
      dispatches issueReceiptCmd
    }
  }
}

scenario "card-flow" {
  step payments.requestChargeCmd by Customer
  step payments.handleInboundCmd from Stripe
}
`
	f, diags := spec.ParseFile("payments.choreo", []byte(specSrc))
	if len(diags) > 0 {
		t.Fatalf("ParseFile: %+v", diags)
	}
	ws := spec.MergeFiles("", f)
	report, vErr := spec.Verify(ws, snap, spec.VerifyConfig{})
	if vErr != nil {
		t.Fatalf("spec.Verify: %v", vErr)
	}
	if !report.OK {
		t.Fatalf("spec.Verify mismatches: %+v", report.Mismatches)
	}
}

func newPaymentsCommandHarness(
	t *testing.T,
	rec *choreo.Recorder,
	onInbound func(context.Context, handleInboundCmd) error,
) (*command.Bus, *fakeEventStore) {
	t.Helper()

	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "payments", rawStore)
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	traceMW, err := trace.CommandMiddleware(rec, "payments",
		trace.WithActorExtractor(func(context.Context) string { return "Customer" }),
	)
	if err != nil {
		t.Fatalf("CommandMiddleware: %v", err)
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	appendPaymentEvent := func(ctx context.Context, paymentID, eventType string) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     paymentID,
			EventType:    eventType,
			EventVersion: 1,
			TraceID:      store.NullString{String: obs.TraceID, Valid: obs.TraceID != ""},
			CausationID:  store.NullString{String: obs.CommandID, Valid: obs.CommandID != ""},
		}})
		return aErr
	}
	command.MustRegister(bus, command.Func[requestChargeCmd](func(ctx context.Context, cmd requestChargeCmd) error {
		return appendPaymentEvent(ctx, cmd.PaymentID, "ChargeRequested")
	}))
	command.MustRegister(bus, command.Func[handleInboundCmd](func(ctx context.Context, cmd handleInboundCmd) error {
		if onInbound != nil {
			return onInbound(ctx, cmd)
		}
		return appendPaymentEvent(ctx, cmd.PaymentID, "PaymentCaptured")
	}))
	command.MustRegister(bus, command.Func[issueReceiptCmd](func(ctx context.Context, cmd issueReceiptCmd) error {
		return appendPaymentEvent(ctx, cmd.PaymentID, "ReceiptIssued")
	}))
	return bus, rawStore
}

func assertExternalFlowNodes(
	t *testing.T,
	nodes []choreo.Node,
	flowKey, extName, aclName, mapping string,
	aclRole choreo.BoundaryRole,
	wantOutcome choreo.Outcome,
	wantErrText string,
) {
	t.Helper()

	var sawExternal, sawACL bool
	for i := range nodes {
		n := &nodes[i]
		if n.FlowKey != flowKey {
			continue
		}
		switch {
		case n.Kind == choreo.KindExternal && n.Name == extName:
			sawExternal = true
			if n.BC != "" {
				t.Fatalf("KindExternal %q must have empty BC, got %q", n.Name, n.BC)
			}
			if n.Outcome != wantOutcome || n.Error != wantErrText {
				t.Fatalf("external node %q (flow=%q) = (outcome=%q, err=%q), want (outcome=%q, err=%q)",
					n.Name, flowKey, n.Outcome, n.Error, wantOutcome, wantErrText)
			}
		case n.Kind == choreo.KindBoundary && n.BoundaryRole == aclRole && n.External == extName && n.Name == aclName:
			sawACL = true
			if n.Mapping != mapping {
				t.Fatalf("ACL node %q (flow=%q) mapping = %q, want %q", n.Name, flowKey, n.Mapping, mapping)
			}
			if n.Outcome != wantOutcome || n.Error != wantErrText {
				t.Fatalf("ACL node %q (flow=%q) = (outcome=%q, err=%q), want (outcome=%q, err=%q)",
					n.Name, flowKey, n.Outcome, n.Error, wantOutcome, wantErrText)
			}
		}
	}
	if !sawExternal || !sawACL {
		t.Fatalf("missing expected nodes for flow=%q ext=%q acl=%q (external=%v acl=%v): %+v",
			flowKey, extName, aclName, sawExternal, sawACL, nodes)
	}
}

func assertNoChildCommandsUnderInboundACL(t *testing.T, nodes []choreo.Node) {
	t.Helper()

	aclIDs := make(map[string]struct{})
	for i := range nodes {
		if nodes[i].Kind == choreo.KindBoundary && nodes[i].BoundaryRole == choreo.BoundaryInboundACL {
			aclIDs[nodes[i].ID] = struct{}{}
		}
	}
	for i := range nodes {
		if _, underACL := aclIDs[nodes[i].ParentID]; underACL && nodes[i].Kind == choreo.KindCommand {
			t.Fatalf("unexpected child command under BoundaryInboundACL: %+v", nodes[i])
		}
	}
}
