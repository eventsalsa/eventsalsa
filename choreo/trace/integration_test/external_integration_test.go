//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
	consumermigrations "eventsalsa.dev/consumer/migrations"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
	storemigrations "eventsalsa.dev/store/migrations"
	storepostgres "eventsalsa.dev/store/postgres"
)

type (
	extPaymentState  struct{ Requested, Captured bool }
	extChargeReqEvt  struct{ PaymentID string }
	extCapturedEvt   struct{ PaymentID string }
	requestExtCharge struct{ PaymentID string }
	handleExtWebhook struct{ PaymentID string }
)

func TestPostgresEndToEnd_ExternalHTTPGatewayAndSignedWebhookVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("choreo_ext_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	defer func() {
		if termErr := pgContainer.Terminate(context.Background()); termErr != nil {
			t.Logf("terminate postgres container: %v", termErr)
		}
	}()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres dsn: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	storeDDL, err := storemigrations.SQL(&storemigrations.Config{})
	if err != nil {
		t.Fatalf("storemigrations.SQL: %v", err)
	}
	if _, execErr := pool.Exec(ctx, storeDDL); execErr != nil {
		t.Fatalf("apply store DDL: %v", execErr)
	}

	migDir := t.TempDir()
	consCfg := consumermigrations.DefaultConfig()
	consCfg.OutputFolder = migDir
	consCfg.OutputFilename = "001_consumer.sql"
	if genErr := consumermigrations.GeneratePostgres(&consCfg); genErr != nil {
		t.Fatalf("GeneratePostgres consumer: %v", genErr)
	}
	consDDL, err := os.ReadFile(filepath.Join(migDir, consCfg.OutputFilename))
	if err != nil {
		t.Fatalf("read consumer DDL: %v", err)
	}
	if _, execErr := pool.Exec(ctx, string(consDDL)); execErr != nil {
		t.Fatalf("apply consumer DDL: %v", execErr)
	}

	// Simulated third-party PSP API receiving real HTTP requests from the policy reactor.
	pspCalled := make(chan string, 1)
	pspServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		pspCalled <- string(body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer pspServer.Close()

	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	rawStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	tracedStore := trace.WrapEventStore(rec, "payments", rawStore)

	codec, err := cqrspostgres.NewEventMapCodec(
		func(ev any) (string, int, []byte, error) {
			switch e := ev.(type) {
			case extChargeReqEvt:
				return "ChargeRequested", 1, []byte(fmt.Sprintf(`{"paymentId":%q}`, e.PaymentID)), nil
			case extCapturedEvt:
				return "PaymentCaptured", 1, []byte(fmt.Sprintf(`{"paymentId":%q}`, e.PaymentID)), nil
			default:
				return "", 0, nil, fmt.Errorf("unknown event %T", ev)
			}
		},
		func(pe store.PersistedEvent) (any, error) {
			switch pe.EventType {
			case "ChargeRequested":
				return extChargeReqEvt{PaymentID: pe.StreamID}, nil
			case "PaymentCaptured":
				return extCapturedEvt{PaymentID: pe.StreamID}, nil
			default:
				return nil, fmt.Errorf("unknown persisted %s", pe.EventType)
			}
		},
	)
	if err != nil {
		t.Fatalf("NewEventMapCodec: %v", err)
	}

	repo, err := cqrspostgres.NewEventRepository(cqrspostgres.EventRepositoryConfig[any]{
		DB:         pool,
		EventStore: tracedStore,
		Codec:      codec,
		StreamType: "Payment",
	})
	if err != nil {
		t.Fatalf("NewEventRepository: %v", err)
	}

	adapter := persistence.FromEventRepository(repo, persistence.Decider[extPaymentState, any]{
		Initial: func(string) extPaymentState { return extPaymentState{} },
		Evolve: func(st extPaymentState, ev any) extPaymentState {
			switch ev.(type) {
			case extChargeReqEvt:
				st.Requested = true
			case extCapturedEvt:
				st.Captured = true
			}
			return st
		},
	})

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
			command.DisallowNestedCommandMiddleware(),
			traceMW,
		),
	)
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(bus, persistence.MustNewCommandHandler(adapter, func(c requestExtCharge) string { return c.PaymentID },
		func(st extPaymentState, c requestExtCharge) ([]any, error) {
			if st.Requested {
				return nil, command.Reject(errors.New("charge already requested"))
			}
			return []any{extChargeReqEvt(c)}, nil
		},
	))
	command.MustRegister(bus, persistence.MustNewCommandHandler(adapter, func(c handleExtWebhook) string { return c.PaymentID },
		func(st extPaymentState, c handleExtWebhook) ([]any, error) {
			if !st.Requested {
				return nil, command.Reject(errors.New("charge not requested"))
			}
			return []any{extCapturedEvt(c)}, nil
		},
	))

	// Decorate the outbound gateway port strictly in test wiring while reactor stays choreo-free.
	prodGateway := &httpChargeGateway{
		gatewayURL: pspServer.URL + "/v1/charges",
		client:     &http.Client{Timeout: 5 * time.Second},
	}
	tracedGateway := &tracedChargeGateway{
		rec:      rec,
		bc:       "payments",
		external: "Stripe",
		opts:     []trace.ExternalOption{trace.WithOutboundACL("Stripe Charge ACL")},
		next:     prodGateway,
	}
	reg := consumer.NewRegistry()
	chargePolicy, err := trace.WrapReactor(rec, "payments", &extChargeReactor{
		gateway: tracedGateway,
	}, trace.WithPolicyName("ChargePolicy"))
	if err != nil {
		t.Fatalf("WrapReactor: %v", err)
	}
	if addErr := reg.Add(chargePolicy, consumer.OnEventTypes("ChargeRequested"), consumer.WithMaxRetries(2)); addErr != nil {
		t.Fatalf("Registry.Add policy reactor: %v", addErr)
	}

	daemon, err := consumer.New(
		pool,
		rawStore,
		reg,
		consumer.WithPollInterval(25*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithRebalanceInterval(50*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("consumer.New: %v", err)
	}
	daemonCtx, stopDaemon := context.WithCancel(ctx)
	defer stopDaemon()
	go func() {
		if dErr := daemon.Start(daemonCtx); dErr != nil && !errors.Is(dErr, context.Canceled) {
			t.Logf("daemon.Start: %v", dErr)
		}
	}()
	if readyErr := daemon.WaitReady(ctx); readyErr != nil {
		t.Fatalf("daemon.WaitReady: %v", readyErr)
	}

	// Production webhook handler enforces HMAC verification at delivery edge without choreo coupling.
	webhookSecret := []byte("whsec-integration-secret")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/stripe", func(w http.ResponseWriter, r *http.Request) {
		payload, readErr := io.ReadAll(r.Body)
		if readErr != nil || !verifyHMAC(webhookSecret, payload, r.Header.Get("X-Stripe-Signature")) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		if dErr := bus.Dispatch(r.Context(), handleExtWebhook{PaymentID: strings.TrimSpace(string(payload))}); dErr != nil {
			http.Error(w, dErr.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	wrappedServerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fk := strings.TrimSpace(r.Header.Get("X-Flow"))
		if fk == "" {
			mux.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(choreo.WithFlowKey(r.Context(), fk))
		if err := trace.RunInboundExternal(r.Context(), rec, "payments", "Stripe", func(aclCtx context.Context) error {
			mux.ServeHTTP(w, r.WithContext(aclCtx))
			return nil
		}, trace.WithInboundACL("Stripe Webhook ACL")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	webhookSrv := httptest.NewServer(wrappedServerHandler)
	defer webhookSrv.Close()

	payID := "pay-" + uuid.New().String()[:8]
	flowCtx := choreo.WithFlowKey(ctx, "card-flow")
	if dErr := bus.Dispatch(flowCtx, requestExtCharge{PaymentID: payID}); dErr != nil {
		t.Fatalf("dispatch requestExtCharge: %v", dErr)
	}

	select {
	case gotID := <-pspCalled:
		if gotID != payID {
			t.Fatalf("PSP body = %q, want %q", gotID, payID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for outbound HTTP call to Stripe stub")
	}

	// Untraced bad HMAC probe returns 401 before command dispatch.
	badReq, badReqErr := http.NewRequestWithContext(ctx, http.MethodPost, webhookSrv.URL+"/webhooks/stripe", bytes.NewBufferString(payID))
	if badReqErr != nil {
		t.Fatalf("NewRequestWithContext invalid webhook: %v", badReqErr)
	}
	badReq.Header.Set("X-Stripe-Signature", "deadbeef")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("POST invalid webhook: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid webhook status = %d, want 401", badResp.StatusCode)
	}

	sig := signHMAC(webhookSecret, []byte(payID))
	whReq, whReqErr := http.NewRequestWithContext(ctx, http.MethodPost, webhookSrv.URL+"/webhooks/stripe", bytes.NewBufferString(payID))
	if whReqErr != nil {
		t.Fatalf("NewRequestWithContext signed webhook: %v", whReqErr)
	}
	whReq.Header.Set("X-Flow", "card-flow")
	whReq.Header.Set("X-Stripe-Signature", sig)
	whResp, err := http.DefaultClient.Do(whReq)
	if err != nil {
		t.Fatalf("POST signed webhook: %v", err)
	}
	_ = whResp.Body.Close()
	if whResp.StatusCode != http.StatusOK {
		t.Fatalf("signed webhook status = %d, want 200", whResp.StatusCode)
	}

	stopDaemon()

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("rec.Compile: %v", err)
	}

	specSrc := `context payments {
  actor Customer {
    dispatches requestExtCharge
  }

  external Stripe {
    dispatches handleExtWebhook via "Stripe Webhook ACL"
  }

  event ChargeRequested v1
  event PaymentCaptured v1

  command requestExtCharge {
    emits ChargeRequested
  }

  command handleExtWebhook {
    emits PaymentCaptured
  }

  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "card-flow" {
  step payments.requestExtCharge by Customer
  step payments.handleExtWebhook from Stripe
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
		t.Fatalf("spec.Verify failed: %+v", report.Mismatches)
	}
}

type chargeGateway interface {
	Charge(ctx context.Context, paymentID string) error
}

type httpChargeGateway struct {
	gatewayURL string
	client     *http.Client
}

func (g *httpChargeGateway) Charge(ctx context.Context, paymentID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.gatewayURL, bytes.NewBufferString(paymentID))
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

func (g *tracedChargeGateway) Charge(ctx context.Context, paymentID string) error {
	return trace.RunExternalCall(ctx, g.rec, g.bc, g.external, func(extCtx context.Context) error {
		return g.next.Charge(extCtx, paymentID)
	}, g.opts...)
}

type extChargeReactor struct {
	gateway chargeGateway
}

func (*extChargeReactor) Name() string { return "ChargeReactor" }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (r *extChargeReactor) React(ctx context.Context, pe store.PersistedEvent) error {
	return r.gateway.Charge(ctx, pe.StreamID)
}

func signHMAC(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyHMAC(secret, body []byte, gotHex string) bool {
	want, err := hex.DecodeString(strings.TrimSpace(gotHex))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), want)
}
