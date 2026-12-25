package trace_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs"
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
	command.MustRegister(bus, command.Func[handleWebhookCmd](func(ctx context.Context, cmd handleWebhookCmd) error {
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWrapHTTPTransport_CustomClassifierOnRoundTripError(t *testing.T) {
	t.Parallel()

	rawErr := errors.New("dial tcp: connection reset by peer")
	normErr := errors.New("gateway_connection_reset")

	cases := []struct {
		name        string
		classifyErr error
		wantOutcome choreo.Outcome
		wantErrText string
	}{
		{
			name:        "classifier returns nil preserves transport error rejection",
			classifyErr: nil,
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: rawErr.Error(),
		},
		{
			name:        "classifier returns normalized error",
			classifyErr: normErr,
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: normErr.Error(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := choreo.NewRecorder()
			var sawResp *http.Response
			var sawErr error
			transport := trace.WrapHTTPTransport(
				rec,
				"payments",
				"Stripe",
				roundTripFunc(func(*http.Request) (*http.Response, error) {
					return nil, rawErr
				}),
				trace.WithHTTPOutcomeClassifier(func(resp *http.Response, err error) error {
					sawResp = resp
					sawErr = err
					return tc.classifyErr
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
				t.Fatalf("RoundTrip error = %v, want raw error %v", rtErr, rawErr)
			}
			if sawResp != nil || !errors.Is(sawErr, rawErr) {
				t.Fatalf("classifier saw (resp=%v, err=%v), want (nil, %v)", sawResp, sawErr, rawErr)
			}

			snap, err := rec.Compile()
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryOutboundACL, tc.wantOutcome, tc.wantErrText)
		})
	}
}

func TestWrapHTTPTransport_DefaultRejects4xxAndAllowsCustomOptIn(t *testing.T) {
	t.Parallel()

	t.Run("default rejects 4xx statuses while preserving response", func(t *testing.T) {
		t.Parallel()

		statuses := []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusUnprocessableEntity,
			http.StatusTooManyRequests,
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
				ctx := choreo.WithFlowKey(context.Background(), "rt-4xx-flow")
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

	t.Run("custom classifier may opt in expected 402 as succeeded", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
		transport := trace.WrapHTTPTransport(
			rec,
			"payments",
			"Stripe",
			roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusPaymentRequired,
					Header:     make(http.Header),
					Body:       http.NoBody,
				}, nil
			}),
			trace.WithHTTPOutcomeClassifier(func(resp *http.Response, err error) error {
				if err != nil {
					return err
				}
				if resp != nil && resp.StatusCode == http.StatusPaymentRequired {
					return nil
				}
				if resp != nil && resp.StatusCode >= http.StatusBadRequest {
					return errors.New("unexpected error status")
				}
				return nil
			}),
		)
		ctx := choreo.WithFlowKey(context.Background(), "rt-402-flow")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://stripe.example/charges", http.NoBody)
		if err != nil {
			t.Fatalf("NewRequestWithContext: %v", err)
		}
		resp, rtErr := transport.RoundTrip(req)
		if rtErr != nil {
			t.Fatalf("RoundTrip error = %v, want nil", rtErr)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusPaymentRequired {
			t.Fatalf("status = %d, want 402", resp.StatusCode)
		}

		snap, err := rec.Compile()
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryOutboundACL, choreo.OutcomeSucceeded, "")
	})
}

func TestExternalWebhookMiddleware_HTTPStatusOutcomes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		handler     func(*testing.T, http.ResponseWriter, *http.Request)
		classifier  func(*http.Response, error) error
		wantStatus  int
		wantBody    string
		wantOutcome choreo.Outcome
		wantErrText string
		wantSawCode int
		wantFlushed bool
	}{
		{
			name: "HTTP 500 default classifier records rejection without overwriting response",
			handler: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				writeTestBody(t, w, "boom")
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    "boom",
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: "external HTTP status 500",
		},
		{
			name: "HTTP 422 default classifier records success",
			handler: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeTestBody(t, w, "bad payload")
			},
			wantStatus:  http.StatusUnprocessableEntity,
			wantBody:    "bad payload",
			wantOutcome: choreo.OutcomeSucceeded,
			wantErrText: "",
		},
		{
			name: "HTTP 422 custom classifier rejects 4xx",
			handler: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Webhook-Reason", "invalid_signature")
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeTestBody(t, w, "bad sig")
			},
			classifier: func(resp *http.Response, _ error) error {
				if resp.StatusCode >= http.StatusBadRequest {
					return errors.New(resp.Header.Get("X-Webhook-Reason"))
				}
				return nil
			},
			wantStatus:  http.StatusUnprocessableEntity,
			wantBody:    "bad sig",
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: "invalid_signature",
			wantSawCode: http.StatusUnprocessableEntity,
		},
		{
			name: "HTTP 500 custom classifier suppresses rejection",
			handler: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				writeTestBody(t, w, "retryable")
			},
			classifier: func(*http.Response, error) error {
				return nil
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    "retryable",
			wantOutcome: choreo.OutcomeSucceeded,
			wantErrText: "",
			wantSawCode: http.StatusInternalServerError,
		},
		{
			name: "explicit HTTP 200 records success",
			handler: func(_ *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			wantStatus:  http.StatusOK,
			wantOutcome: choreo.OutcomeSucceeded,
		},
		{
			name: "implicit HTTP 200 via Write records success and preserves Flush via Unwrap",
			handler: func(t *testing.T, w http.ResponseWriter, _ *http.Request) {
				writeTestBody(t, w, "ok")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("ResponseController.Flush: %v", err)
				}
			},
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
			wantOutcome: choreo.OutcomeSucceeded,
			wantFlushed: true,
		},
		{
			name:        "implicit HTTP 200 without writes records success",
			handler:     func(*testing.T, http.ResponseWriter, *http.Request) {},
			wantStatus:  http.StatusOK,
			wantOutcome: choreo.OutcomeSucceeded,
		},
		{
			name: "informational 103 followed by 500 records final rejection status",
			handler: func(_ *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusEarlyHints)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus:  http.StatusEarlyHints,
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: "external HTTP status 500",
		},
		{
			name: "duplicate WriteHeader keeps first final status",
			handler: func(_ *testing.T, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				w.WriteHeader(http.StatusOK)
			},
			wantStatus:  http.StatusInternalServerError,
			wantOutcome: choreo.OutcomeRejected,
			wantErrText: "external HTTP status 500",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := choreo.NewRecorder()
			var sawResp *http.Response
			var opts []trace.ExternalOption
			if tc.classifier != nil {
				opts = append(opts, trace.WithHTTPOutcomeClassifier(func(resp *http.Response, err error) error {
					sawResp = resp
					return tc.classifier(resp, err)
				}))
			}

			mw := trace.ExternalWebhookMiddleware(rec, "payments", "Stripe", opts...)
			req := httptest.NewRequestWithContext(
				choreo.WithFlowKey(context.Background(), "webhook-status-flow"),
				http.MethodPost,
				"/webhooks/stripe",
				http.NoBody,
			)
			rr := httptest.NewRecorder()
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tc.handler(t, w, r)
			})
			mw(next).ServeHTTP(rr, req)

			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rr.Code, tc.wantStatus)
			}
			if rr.Body.String() != tc.wantBody {
				t.Fatalf("body = %q, want %q", rr.Body.String(), tc.wantBody)
			}
			if tc.wantFlushed && !rr.Flushed {
				t.Fatal("expected underlying ResponseRecorder.Flushed to be true")
			}
			if tc.wantSawCode != 0 {
				if sawResp == nil || sawResp.StatusCode != tc.wantSawCode || sawResp.Request == nil {
					t.Fatalf("classifier response = %+v, want status %d with non-nil Request", sawResp, tc.wantSawCode)
				}
			}

			snap, err := rec.Compile()
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			assertExternalAndACLOutcome(t, snap.Nodes, choreo.BoundaryInboundACL, tc.wantOutcome, tc.wantErrText)
		})
	}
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
