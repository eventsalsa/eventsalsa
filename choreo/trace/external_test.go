package trace_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/store"
)

type requestChargeCmd struct{ PaymentID string }
type handleWebhookCmd struct{ PaymentID string }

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
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "ChargeRequested",
			EventVersion: 1,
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

	// 2. HTTP 502 status preserves caller (resp, nil) while marking KindExternal outcome rejected.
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
		EventID:      rawStore.appended[1].EventID,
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

	var sawStripeOK, sawSendGridOK, sawStripe502Rejected bool
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindExternal && n.BC != "" {
			t.Fatalf("KindExternal %q must have empty BC, got %q", n.Name, n.BC)
		}
		if n.FlowKey == "charge-flow" && n.Kind == choreo.KindExternal && n.Name == "Stripe" && n.Outcome == choreo.OutcomeSucceeded {
			sawStripeOK = true
		}
		if n.FlowKey == "charge-flow" && n.Kind == choreo.KindExternal && n.Name == "SendGrid" && n.Outcome == choreo.OutcomeSucceeded {
			sawSendGridOK = true
		}
		if n.FlowKey == "charge-failed" && n.Kind == choreo.KindExternal && n.Name == "Stripe" && n.Outcome == choreo.OutcomeRejected {
			sawStripe502Rejected = true
		}
	}
	if !sawStripeOK || !sawSendGridOK || !sawStripe502Rejected {
		t.Fatalf("missing expected external nodes (stripeOK=%v sendgridOK=%v stripe502=%v): %+v",
			sawStripeOK, sawSendGridOK, sawStripe502Rejected, snap.Nodes)
	}
}

func TestExternalWebhookMiddleware_LinksInboundACLCommandAndVerifiesSpec(t *testing.T) {
	t.Parallel()

	type extCtxKey struct{}

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "payments", rawStore)

	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			trace.CommandMiddleware(rec, "payments",
				trace.WithActorExtractor(func(ctx context.Context) string {
					if v, ok := ctx.Value(extCtxKey{}).(string); ok && v != "" {
						return ""
					}
					return "Customer"
				}),
				trace.WithExternalExtractor(func(ctx context.Context) string {
					if v, ok := ctx.Value(extCtxKey{}).(string); ok {
						return v
					}
					return ""
				}),
			),
		),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	command.MustRegister(bus, command.Func[requestChargeCmd](func(ctx context.Context, cmd requestChargeCmd) error {
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "ChargeRequested",
			EventVersion: 1,
		}})
		return aErr
	}))
	command.MustRegister(bus, command.Func[handleWebhookCmd](func(ctx context.Context, cmd handleWebhookCmd) error {
		_, aErr := wrappedStore.Append(ctx, nil, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Payment",
			StreamID:     cmd.PaymentID,
			EventType:    "PaymentCaptured",
			EventVersion: 1,
		}})
		return aErr
	}))

	mux := http.NewServeMux()
	mux.HandleFunc("POST /charges", func(w http.ResponseWriter, r *http.Request) {
		if dErr := bus.Dispatch(r.Context(), requestChargeCmd{PaymentID: "pay-42"}); dErr != nil {
			http.Error(w, dErr.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("POST /webhooks/stripe", func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), extCtxKey{}, "Stripe")
		if dErr := bus.Dispatch(ctx, handleWebhookCmd{PaymentID: "pay-42"}); dErr != nil {
			http.Error(w, dErr.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	wrappedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fk := strings.TrimSpace(r.Header.Get("X-Flow")); fk != "" {
			r = r.WithContext(choreo.WithFlowKey(r.Context(), fk))
		}
		trace.ExternalWebhookMiddleware(rec, "payments", "",
			trace.WithWebhookMatcher(func(req *http.Request) bool {
				return strings.HasPrefix(req.URL.Path, "/webhooks/")
			}),
			trace.WithWebhookResolver(func(req *http.Request) (string, string) {
				if req.URL.Path == "/webhooks/stripe" {
					return "Stripe", "Stripe Webhook ACL"
				}
				return "", ""
			}),
		)(mux).ServeHTTP(w, r)
	})

	appSrv := httptest.NewServer(wrappedHandler)
	t.Cleanup(appSrv.Close)

	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(gatewaySrv.Close)
	extHTTP := trace.WrapHTTPClient(rec, "payments", "Stripe", nil, trace.WithOutboundACL("Stripe Charge ACL"))

	// 1. Customer POST /charges + reactor outbound call to Stripe.
	chargeReq, reqErr := http.NewRequestWithContext(context.Background(), http.MethodPost, appSrv.URL+"/charges", http.NoBody)
	if reqErr != nil {
		t.Fatalf("NewRequestWithContext /charges: %v", reqErr)
	}
	chargeReq.Header.Set("X-Flow", "card-flow")
	resp1, err := http.DefaultClient.Do(chargeReq)
	if err != nil {
		t.Fatalf("POST /charges: %v", err)
	}
	_ = resp1.Body.Close()

	pe := store.PersistedEvent{
		EventID:      rawStore.appended[0].EventID,
		StreamType:   "Payment",
		StreamID:     "pay-42",
		EventType:    "ChargeRequested",
		EventVersion: 1,
	}
	reactor := trace.WrapReactor(rec, "payments", &namedStubReactor{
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
	if rErr := reactor.React(trace.ForEvent(context.Background(), rec, pe), pe); rErr != nil {
		t.Fatalf("React: %v", rErr)
	}

	// 2. Stripe sends async webhook POST /webhooks/stripe.
	whReq, whReqErr := http.NewRequestWithContext(context.Background(), http.MethodPost, appSrv.URL+"/webhooks/stripe", http.NoBody)
	if whReqErr != nil {
		t.Fatalf("NewRequestWithContext /webhooks/stripe: %v", whReqErr)
	}
	whReq.Header.Set("X-Flow", "card-flow")
	resp2, err := http.DefaultClient.Do(whReq)
	if err != nil {
		t.Fatalf("POST /webhooks/stripe: %v", err)
	}
	_ = resp2.Body.Close()

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	nodesByID := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodesByID[n.ID] = n
	}
	var sawWebhookCmd bool
	for _, n := range snap.Nodes {
		if n.Kind == choreo.KindCommand && n.Name == "handleWebhookCmd" {
			sawWebhookCmd = true
			parent, hasParent := nodesByID[n.ParentID]
			if n.External != "Stripe" || n.Actor != "" || !hasParent || parent.BoundaryRole != choreo.BoundaryInboundACL {
				t.Fatalf("handleWebhookCmd = %+v (parent=%+v), want External=Stripe Actor=\"\" under BoundaryInboundACL",
					n, parent)
			}
		}
	}
	if !sawWebhookCmd {
		t.Fatalf("missing handleWebhookCmd node in snapshot: %+v", snap.Nodes)
	}

	specSrc := `context payments {
  actor Customer {
    dispatches requestChargeCmd
  }

  external Stripe {
    dispatches handleWebhookCmd via "Stripe Webhook ACL"
  }

  event ChargeRequested v1
  event PaymentCaptured v1

  command requestChargeCmd {
    emits ChargeRequested
  }

  command handleWebhookCmd {
    emits PaymentCaptured
  }

  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "card-flow" {
  flow payments.requestChargeCmd by Customer -> succeeded {
    reaches payments.ChargeRequested
    calls Stripe
  }
  flow payments.handleWebhookCmd from Stripe -> succeeded {
    reaches payments.PaymentCaptured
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
