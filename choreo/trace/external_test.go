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

func TestWrapHTTPClientAndRunExternalCall(t *testing.T) {
	t.Parallel()

	var attempts int
	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(gatewaySrv.Close)

	rec := choreo.NewRecorder()
	baseClient := &http.Client{}
	tracedClient := trace.WrapHTTPClient(rec, "payments", "Stripe", baseClient,
		trace.WithOutboundACL("Stripe Charge ACL"),
		trace.WithExternalMapping("payments.ChargePolicy -> Stripe Charges API"),
	)
	if tracedClient == baseClient || baseClient.Transport != nil {
		t.Fatal("WrapHTTPClient mutated caller client instead of cloning")
	}

	// Untraced background call outside any active flow must not emit orphan spans.
	bgReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, gatewaySrv.URL+"/health", http.NoBody)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	bgResp, bgErr := tracedClient.Do(bgReq)
	if bgErr != nil {
		t.Fatalf("untraced Do: %v", bgErr)
	}
	_ = bgResp.Body.Close()
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes for untraced background HTTP call, got %d", got)
	}

	// Guards on RunExternalCall: nil callback errors; nil recorder, blank name, or untraced context bypass tracing.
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
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes from guarded RunExternalCall invocations, got %d", got)
	}

	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "payments"),
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "payments", rawStore)
	command.MustRegister(bus, command.Func[requestChargeCmd](func(ctx context.Context, cmd requestChargeCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "ChargeRequested",
			EventVersion: 1,
			TraceID:      store.NullString{String: obs.TraceID, Valid: obs.TraceID != ""},
			CausationID:  store.NullString{String: obs.CommandID, Valid: obs.CommandID != ""},
		}})
		return aErr
	}))

	// 1. Happy HTTP outbound call inside wrapped policy reactor + non-HTTP RunExternalCall.
	ctx := choreo.WithFlowKey(context.Background(), "charge-flow")
	if dErr := bus.Dispatch(ctx, requestChargeCmd{PaymentID: "pay-1"}); dErr != nil {
		t.Fatalf("Dispatch: %v", dErr)
	}
	pe := store.PersistedEvent{
		EventID:      rawStore.appended[0].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-1",
		EventType:    "ChargeRequested",
		EventVersion: 1,
	}
	reactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "charge_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			req, rErr := http.NewRequestWithContext(rCtx, http.MethodPost, gatewaySrv.URL+"/charges", http.NoBody)
			if rErr != nil {
				return rErr
			}
			resp, doErr := tracedClient.Do(req)
			if doErr != nil {
				return doErr
			}
			_ = resp.Body.Close()
			return trace.RunExternalCall(rCtx, rec, "payments", "SendGrid", func(context.Context) error {
				return nil
			}, trace.WithOutboundACL("SendGrid Email ACL"))
		},
	}, trace.WithPolicyName("ChargePolicy"))
	if rErr := reactor.React(trace.ForEvent(context.Background(), rec, pe), pe); rErr != nil {
		t.Fatalf("React ok: %v", rErr)
	}

	// 2. Non-HTTP RunExternalCall error propagates and records rejection.
	extErr := errors.New("smtp unavailable")
	errReactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "err_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			return trace.RunExternalCall(rCtx, rec, "payments", "Mailgun", func(context.Context) error {
				return extErr
			})
		},
	}, trace.WithPolicyName("MailgunPolicy"))
	errCtx := choreo.WithFlowKey(context.Background(), "mailgun-failed")
	if dErr := bus.Dispatch(errCtx, requestChargeCmd{PaymentID: "pay-err"}); dErr != nil {
		t.Fatalf("Dispatch mailgun flow: %v", dErr)
	}
	errPE := store.PersistedEvent{
		EventID:      rawStore.appended[1].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-err",
		EventType:    "ChargeRequested",
		EventVersion: 1,
	}
	if rErr := errReactor.React(trace.ForEvent(context.Background(), rec, errPE), errPE); !errors.Is(rErr, extErr) {
		t.Fatalf("React mailgun error = %v, want %v", rErr, extErr)
	}

	// 3. HTTP 502 status preserves caller (resp, nil) while marking KindExternal outcome rejected.
	failReactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "fail_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			req, rErr := http.NewRequestWithContext(rCtx, http.MethodPost, gatewaySrv.URL+"/fail", http.NoBody)
			if rErr != nil {
				return rErr
			}
			resp, doErr := tracedClient.Do(req)
			if doErr != nil {
				return doErr
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502 preserved", resp.StatusCode)
			}
			return nil
		},
	}, trace.WithPolicyName("ChargePolicy"))
	failCtx := choreo.WithFlowKey(context.Background(), "charge-failed")
	if dErr := bus.Dispatch(failCtx, requestChargeCmd{PaymentID: "pay-2"}); dErr != nil {
		t.Fatalf("Dispatch fail flow: %v", dErr)
	}
	failPE := store.PersistedEvent{
		EventID:      rawStore.appended[2].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-2",
		EventType:    "ChargeRequested",
		EventVersion: 1,
	}
	if rErr := failReactor.React(trace.ForEvent(context.Background(), rec, failPE), failPE); rErr != nil {
		t.Fatalf("React 502: %v", rErr)
	}
	if attempts != 3 {
		t.Fatalf("gateway attempts = %d, want 3", attempts)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	var sawStripeOK, sawSendGridOK, sawMailgunRejected, sawStripe502Rejected bool
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindExternal && n.BC != "" {
			t.Fatalf("KindExternal %q must have empty BC, got %q", n.Name, n.BC)
		}
		if n.FlowKey == "charge-flow" && n.Kind == choreo.KindExternal && n.Name == "Stripe" &&
			n.Outcome == choreo.OutcomeSucceeded {
			sawStripeOK = true
		}
		if n.FlowKey == "charge-flow" && n.Kind == choreo.KindExternal && n.Name == "SendGrid" &&
			n.Outcome == choreo.OutcomeSucceeded {
			sawSendGridOK = true
		}
		if n.FlowKey == "mailgun-failed" && n.Kind == choreo.KindExternal && n.Name == "Mailgun" &&
			n.Outcome == choreo.OutcomeRejected && n.Error == extErr.Error() {
			sawMailgunRejected = true
		}
		if n.FlowKey == "charge-failed" && n.Kind == choreo.KindExternal && n.Name == "Stripe" &&
			n.Outcome == choreo.OutcomeRejected {
			sawStripe502Rejected = true
		}
	}
	if !sawStripeOK || !sawSendGridOK || !sawMailgunRejected || !sawStripe502Rejected {
		t.Fatalf("missing expected external nodes (stripeOK=%v sendgridOK=%v mailgunErr=%v stripe502=%v): %+v",
			sawStripeOK, sawSendGridOK, sawMailgunRejected, sawStripe502Rejected, snap.Nodes)
	}
}

func TestRunInboundExternal_GuardsAndErrorPropagation(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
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

	boom := errors.New("inbound delivery rejected")
	errCtx := choreo.WithFlowKey(context.Background(), "inbound-err-flow")
	err := trace.RunInboundExternal(errCtx, rec, "payments", "Stripe", func(context.Context) error {
		return boom
	}, trace.WithInboundACL("Stripe Inbound ACL"))
	if !errors.Is(err, boom) {
		t.Fatalf("RunInboundExternal error = %v, want %v", err, boom)
	}
	snap, compileErr := rec.Compile()
	if compileErr != nil {
		t.Fatalf("Compile: %v", compileErr)
	}
	assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryInboundACL, choreo.OutcomeRejected, boom.Error())
}

func TestRunInboundExternal_LinksInboundACLCommandAndVerifiesSpec(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "payments", rawStore)

	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "payments",
				trace.WithActorExtractor(func(context.Context) string {
					return "Customer"
				}),
			),
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	command.MustRegister(bus, command.Func[requestChargeCmd](func(ctx context.Context, cmd requestChargeCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "ChargeRequested",
			EventVersion: 1,
			TraceID:      store.NullString{String: obs.TraceID, Valid: obs.TraceID != ""},
			CausationID:  store.NullString{String: obs.CommandID, Valid: obs.CommandID != ""},
		}})
		return aErr
	}))
	command.MustRegister(bus, command.Func[handleInboundCmd](func(ctx context.Context, cmd handleInboundCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "PaymentCaptured",
			EventVersion: 1,
			TraceID:      store.NullString{String: obs.TraceID, Valid: obs.TraceID != ""},
			CausationID:  store.NullString{String: obs.CommandID, Valid: obs.CommandID != ""},
		}})
		return aErr
	}))
	command.MustRegister(bus, command.Func[issueReceiptCmd](func(ctx context.Context, cmd issueReceiptCmd) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "ReceiptIssued",
			EventVersion: 1,
			TraceID:      store.NullString{String: obs.TraceID, Valid: obs.TraceID != ""},
			CausationID:  store.NullString{String: obs.CommandID, Valid: obs.CommandID != ""},
		}})
		return aErr
	}))

	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(gatewaySrv.Close)
	extHTTP := trace.WrapHTTPClient(rec, "payments", "Stripe", nil, trace.WithOutboundACL("Stripe Charge ACL"))

	// 1. Customer dispatches requestChargeCmd + reactor sends outbound call to Stripe.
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
	chargeReactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "charge_reactor",
		fn: func(rCtx context.Context, _ store.PersistedEvent) error {
			req, rErr := http.NewRequestWithContext(rCtx, http.MethodPost, gatewaySrv.URL+"/v1/charges", http.NoBody)
			if rErr != nil {
				return rErr
			}
			res, doErr := extHTTP.Do(req)
			if doErr != nil {
				return doErr
			}
			_ = res.Body.Close()
			return nil
		},
	}, trace.WithPolicyName("ChargePolicy"))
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
	receiptReactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
		name: "receipt_reactor",
		fn: func(rCtx context.Context, ev store.PersistedEvent) error {
			return bus.Dispatch(cqrspostgres.ContextWithEventCausation(rCtx, ev), issueReceiptCmd{PaymentID: ev.StreamID})
		},
	}, trace.WithPolicyName("ReceiptPolicy"))
	if rErr := receiptReactor.React(trace.ForEvent(context.Background(), rec, capturedPE), capturedPE); rErr != nil {
		t.Fatalf("React receipt: %v", rErr)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	nodesByID := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodesByID[n.ID] = n
	}
	var sawInboundCmd, sawReceiptCmd bool
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindCommand && n.Name == "handleInboundCmd" {
			sawInboundCmd = true
			parent, hasParent := nodesByID[n.ParentID]
			if n.External != "Stripe" || n.Actor != "" || !hasParent || parent.BoundaryRole != choreo.BoundaryInboundACL {
				t.Fatalf("handleInboundCmd = %+v (parent=%+v), want External=Stripe Actor=\"\" under BoundaryInboundACL",
					n, parent)
			}
			grandParent, hasGP := nodesByID[parent.ParentID]
			if !hasGP || grandParent.Kind != choreo.KindExternal || grandParent.Name != "Stripe" {
				t.Fatalf("inbound ACL parent = %+v, want KindExternal Stripe", grandParent)
			}
		}
		if n.Kind == choreo.KindCommand && n.Name == "issueReceiptCmd" {
			sawReceiptCmd = true
			if n.External != "" || n.Actor != "" {
				t.Fatalf("downstream issueReceiptCmd = %+v, want External=\"\" Actor=\"\"", n)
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
  flow payments.requestChargeCmd by Customer -> succeeded {
    reaches payments.ChargeRequested
    calls Stripe
  }
  flow payments.handleInboundCmd from Stripe -> succeeded {
    reaches payments.PaymentCaptured
    reaches payments.ReceiptIssued
  }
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWrapHTTPTransport_RoundTripErrorAndStatusOutcomes(t *testing.T) {
	t.Parallel()

	t.Run("transport error preserves error and records rejection", func(t *testing.T) {
		t.Parallel()

		rawErr := errors.New("dial tcp: connection reset by peer")
		rec := choreo.NewRecorder()
		transport := trace.WrapHTTPTransport(
			rec,
			"payments",
			"Stripe",
			roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, rawErr
			}),
		)

		ctx := choreo.WithFlowKey(context.Background(), "rt-err-flow")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://stripe.example/charges", http.NoBody)
		if err != nil {
			t.Fatalf("NewRequestWithContext: %v", err)
		}

		resp, rtErr := transport.RoundTrip(req)
		if resp != nil {
			_ = resp.Body.Close()
			t.Fatalf("resp = %+v, want nil", resp)
		}
		if !errors.Is(rtErr, rawErr) {
			t.Fatalf("RoundTrip error = %v, want %v", rtErr, rawErr)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryOutboundACL, choreo.OutcomeRejected, rawErr.Error())
	})

	t.Run("2xx records success while preserving response", func(t *testing.T) {
		t.Parallel()

		statuses := []int{http.StatusOK, http.StatusAccepted}
		for _, status := range statuses {
			t.Run(http.StatusText(status), func(t *testing.T) {
				t.Parallel()

				rec := choreo.NewRecorder()
				transport := trace.WrapHTTPTransport(
					rec,
					"payments",
					"Stripe",
					roundTripFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: status,
							Header:     make(http.Header),
							Body:       http.NoBody,
						}, nil
					}),
				)
				ctx := choreo.WithFlowKey(context.Background(), "rt-2xx-flow")
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://stripe.example/charges", http.NoBody)
				if err != nil {
					t.Fatalf("NewRequestWithContext: %v", err)
				}
				resp, rtErr := transport.RoundTrip(req)
				if rtErr != nil {
					t.Fatalf("RoundTrip error = %v, want nil", rtErr)
				}
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != status {
					t.Fatalf("status = %d, want %d", resp.StatusCode, status)
				}

				snap, err := rec.Compile()
				if err != nil {
					t.Fatalf("Compile: %v", err)
				}
				assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryOutboundACL, choreo.OutcomeSucceeded, "")
			})
		}
	})

	t.Run("4xx and 5xx record rejection while preserving response and nil error", func(t *testing.T) {
		t.Parallel()

		statuses := []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusUnprocessableEntity,
			http.StatusTooManyRequests,
			http.StatusInternalServerError,
			http.StatusBadGateway,
		}
		for _, status := range statuses {
			t.Run(http.StatusText(status), func(t *testing.T) {
				t.Parallel()

				rec := choreo.NewRecorder()
				transport := trace.WrapHTTPTransport(
					rec,
					"payments",
					"Stripe",
					roundTripFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: status,
							Header:     make(http.Header),
							Body:       http.NoBody,
						}, nil
					}),
				)
				ctx := choreo.WithFlowKey(context.Background(), "rt-err-status-flow")
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://stripe.example/charges", http.NoBody)
				if err != nil {
					t.Fatalf("NewRequestWithContext: %v", err)
				}
				resp, rtErr := transport.RoundTrip(req)
				if rtErr != nil {
					t.Fatalf("RoundTrip error = %v, want nil", rtErr)
				}
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != status {
					t.Fatalf("status = %d, want %d", resp.StatusCode, status)
				}

				snap, err := rec.Compile()
				if err != nil {
					t.Fatalf("Compile: %v", err)
				}
				assertExternalAndACLOutcome(
					t,
					snap.Nodes,
					choreo.BoundaryOutboundACL,
					choreo.OutcomeRejected,
					fmt.Sprintf("external HTTP status %d", status),
				)
			})
		}
	})
}

func writeTestBody(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("w.Write(%q): %v", body, err)
	}
}

func assertExternalAndACLOutcome(
	t *testing.T,
	nodes []choreo.Node,
	aclRole choreo.BoundaryRole,
	wantOutcome choreo.Outcome,
	wantErrText string,
) {
	t.Helper()

	var sawExternal, sawACL bool
	for i := range nodes {
		n := &nodes[i]
		switch {
		case n.Kind == choreo.KindExternal && n.Name == "Stripe":
			sawExternal = true
		case n.Kind == choreo.KindBoundary && n.BoundaryRole == aclRole:
			sawACL = true
		default:
			continue
		}
		if n.Outcome != wantOutcome || n.Error != wantErrText {
			t.Fatalf("node %s (%s) = (outcome=%q, err=%q), want (outcome=%q, err=%q)",
				n.Kind, n.Name, n.Outcome, n.Error, wantOutcome, wantErrText)
		}
	}
	if !sawExternal || !sawACL {
		t.Fatalf("missing expected nodes (external=%v acl=%v): %+v", sawExternal, sawACL, nodes)
	}
}
