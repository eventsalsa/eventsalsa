package http_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/delivery/http"
	orderingpublic "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

func newTestAuthority(t *testing.T) (auth *apphttp.TokenAuthority, secret []byte) {
	t.Helper()
	secret = make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	auth, err := apphttp.NewTokenAuthority(secret)
	if err != nil {
		t.Fatalf("NewTokenAuthority: %v", err)
	}
	return auth, secret
}

func signExpiredToken(t *testing.T, secret []byte, subject, role string) string {
	t.Helper()
	claims, err := json.Marshal(apphttp.Principal{
		Subject:   subject,
		Role:      role,
		ExpiresAt: time.Now().Add(-time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("marshal expired claims: %v", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(claims)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func TestHandlerRoutesCommandsAndOpaqueRejections(t *testing.T) {
	t.Parallel()

	auth, secret := newTestAuthority(t)
	custToken, err := auth.Issue("cust-1", apphttp.RoleCustomer)
	if err != nil {
		t.Fatalf("Issue Customer: %v", err)
	}
	agentToken, err := auth.Issue("agent-1", apphttp.RoleSupportAgent)
	if err != nil {
		t.Fatalf("Issue SupportAgent: %v", err)
	}
	viewerToken, err := auth.Issue("viewer-1", apphttp.RoleReadOnlyViewer)
	if err != nil {
		t.Fatalf("Issue ReadOnlyViewer: %v", err)
	}
	expiredAuthorityToken := signExpiredToken(t, secret, "cust-1", apphttp.RoleCustomer)

	var dispatched bool
	cmdBus, err := command.NewBus()
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if regErr := command.Register(cmdBus, command.Func[*orderingcommands.CreateOrder](
		func(ctx context.Context, cmd *orderingcommands.CreateOrder) error {
			dispatched = true
			if got := apphttp.ActorFromContext(ctx); got != apphttp.RoleCustomer {
				t.Errorf("ActorFromContext = %q, want %q", got, apphttp.RoleCustomer)
			}
			if cmd.GetOrderId() == "ord-boom" {
				return errors.New("secret database credentials leaked")
			}
			return nil
		},
	)); regErr != nil {
		t.Fatalf("Register CreateOrder: %v", regErr)
	}
	if regErr := command.Register(cmdBus, command.Func[*orderingcommands.PlaceOrder](
		func(ctx context.Context, _ *orderingcommands.PlaceOrder) error {
			dispatched = true
			if got := apphttp.ActorFromContext(ctx); got != apphttp.RoleCustomer && got != apphttp.RoleSupportAgent {
				t.Errorf("unexpected actor %q on PlaceOrder", got)
			}
			return command.Reject(context.DeadlineExceeded)
		},
	)); regErr != nil {
		t.Fatalf("Register PlaceOrder: %v", regErr)
	}

	qBus, err := query.NewBus()
	if err != nil {
		t.Fatalf("query.NewBus: %v", err)
	}
	if regErr := query.Register(qBus, query.Func[*orderingqueries.GetOrderSummary, *orderingqueries.OrderSummary](
		func(_ context.Context, q *orderingqueries.GetOrderSummary) (*orderingqueries.OrderSummary, error) {
			if q.GetOrderId() == "ord-missing" {
				return nil, orderingpublic.ErrOrderNotFound
			}
			return nil, errors.New("pg internal connection timeout")
		},
	)); regErr != nil {
		t.Fatalf("Register GetOrderSummary: %v", regErr)
	}

	srv := apphttp.NewHandler(cmdBus, qBus, auth)

	// Missing, malformed, tampered, and expired bearer tokens return identical opaque 401 responses.
	authHeaders := []string{
		"",
		"Basic dXNlcjpwYXNz",
		"Bearer tampered.signature",
		"Bearer " + expiredAuthorityToken,
	}
	unauthBodies := make([]string, 0, len(authHeaders))
	for _, header := range authHeaders {
		req := httptest.NewRequestWithContext(
			context.Background(),
			stdhttp.MethodPost,
			"/orders",
			bytes.NewBufferString(`{"orderId":"ord-0","customerId":"cust-1"}`),
		)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != stdhttp.StatusUnauthorized {
			t.Fatalf("header %q status = %d, want 401", header, rec.Code)
		}
		unauthBodies = append(unauthBodies, rec.Body.String())
	}
	for i := 1; i < len(unauthBodies); i++ {
		if unauthBodies[i] != unauthBodies[0] {
			t.Fatalf("auth failure bodies diverged: %q vs %q", unauthBodies[0], unauthBodies[i])
		}
	}
	if dispatched {
		t.Fatal("command.Bus must not execute for unauthenticated requests")
	}

	// SupportAgent cannot invoke CreateOrder (403); ReadOnlyViewer cannot place orders (403).
	forbCreateReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{"orderId":"ord-0","customerId":"cust-1"}`),
	)
	forbCreateReq.Header.Set("Authorization", "Bearer "+agentToken)
	forbCreateRec := httptest.NewRecorder()
	srv.ServeHTTP(forbCreateRec, forbCreateReq)
	if forbCreateRec.Code != stdhttp.StatusForbidden || strings.TrimSpace(forbCreateRec.Body.String()) != "forbidden" {
		t.Fatalf("SupportAgent POST /orders = (%d, %q), want (403, \"forbidden\")", forbCreateRec.Code, forbCreateRec.Body.String())
	}
	forbPlaceReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders/ord-1/place",
		bytes.NewBuffer(nil),
	)
	forbPlaceReq.Header.Set("Authorization", "Bearer "+viewerToken)
	forbPlaceRec := httptest.NewRecorder()
	srv.ServeHTTP(forbPlaceRec, forbPlaceReq)
	if forbPlaceRec.Code != stdhttp.StatusForbidden || strings.TrimSpace(forbPlaceRec.Body.String()) != "forbidden" {
		t.Fatalf("ReadOnlyViewer POST /orders/{id}/place = (%d, %q), want (403, \"forbidden\")", forbPlaceRec.Code, forbPlaceRec.Body.String())
	}
	if dispatched {
		t.Fatal("command.Bus must not execute for unauthorized roles")
	}

	// Invalid JSON body returns opaque 400.
	badJSONReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{not-json`),
	)
	badJSONReq.Header.Set("Authorization", "Bearer "+custToken)
	badJSONRec := httptest.NewRecorder()
	srv.ServeHTTP(badJSONRec, badJSONReq)
	if badJSONRec.Code != stdhttp.StatusBadRequest || strings.TrimSpace(badJSONRec.Body.String()) != "invalid request body" {
		t.Fatalf("invalid JSON = (%d, %q), want (400, \"invalid request body\")", badJSONRec.Code, badJSONRec.Body.String())
	}

	// Happy CreateOrder returns 201.
	createReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{"orderId":"ord-1","customerId":"cust-1"}`),
	)
	createReq.Header.Set("Authorization", "Bearer "+custToken)
	createRec := httptest.NewRecorder()
	srv.ServeHTTP(createRec, createReq)
	if createRec.Code != stdhttp.StatusCreated {
		t.Fatalf("POST /orders status = %d, want 201", createRec.Code)
	}

	// Internal command failure returns opaque 500 without leaking raw error text.
	boomReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{"orderId":"ord-boom","customerId":"cust-1"}`),
	)
	boomReq.Header.Set("Authorization", "Bearer "+custToken)
	boomRec := httptest.NewRecorder()
	srv.ServeHTTP(boomRec, boomReq)
	if boomRec.Code != stdhttp.StatusInternalServerError || strings.Contains(boomRec.Body.String(), "secret") {
		t.Fatalf("internal command error = (%d, %q), want opaque 500", boomRec.Code, boomRec.Body.String())
	}

	// Rejected command returns opaque 422 without leaking wrapped error text.
	placeReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders/ord-1/place",
		bytes.NewBuffer(nil),
	)
	placeReq.Header.Set("Authorization", "Bearer "+agentToken)
	placeRec := httptest.NewRecorder()
	srv.ServeHTTP(placeRec, placeReq)
	if placeRec.Code != stdhttp.StatusUnprocessableEntity || strings.TrimSpace(placeRec.Body.String()) != "command rejected" {
		t.Fatalf("POST /orders/{id}/place = (%d, %q), want (422, \"command rejected\")", placeRec.Code, placeRec.Body.String())
	}

	// Missing order returns opaque 404 via ordering/public sentinel.
	missReq := httptest.NewRequestWithContext(context.Background(), stdhttp.MethodGet, "/orders/ord-missing", nil)
	missReq.Header.Set("Authorization", "Bearer "+viewerToken)
	missRec := httptest.NewRecorder()
	srv.ServeHTTP(missRec, missReq)
	if missRec.Code != stdhttp.StatusNotFound || strings.TrimSpace(missRec.Body.String()) != "order not found" {
		t.Fatalf("GET /orders/ord-missing = (%d, %q), want (404, \"order not found\")", missRec.Code, missRec.Body.String())
	}

	// Internal query error returns opaque 500 without leaking database text.
	qErrReq := httptest.NewRequestWithContext(context.Background(), stdhttp.MethodGet, "/orders/ord-fail", nil)
	qErrReq.Header.Set("Authorization", "Bearer "+viewerToken)
	qErrRec := httptest.NewRecorder()
	srv.ServeHTTP(qErrRec, qErrReq)
	if qErrRec.Code != stdhttp.StatusInternalServerError || strings.Contains(qErrRec.Body.String(), "pg internal") {
		t.Fatalf("internal query error = (%d, %q), want opaque 500", qErrRec.Code, qErrRec.Body.String())
	}
}

func TestTokenAuthorityRejectsExpiredTokens(t *testing.T) {
	t.Parallel()

	auth, secret := newTestAuthority(t)
	tok := signExpiredToken(t, secret, "cust-1", apphttp.RoleCustomer)
	if _, err := auth.Verify(tok); !errors.Is(err, apphttp.ErrInvalidToken) {
		t.Fatalf("Verify(expired) err = %v, want ErrInvalidToken", err)
	}
	if _, err := auth.Verify("not-even-a-token"); !errors.Is(err, apphttp.ErrInvalidToken) {
		t.Fatalf("Verify(malformed) err = %v, want ErrInvalidToken", err)
	}
	if _, err := auth.IssueWithTTL("cust-1", apphttp.RoleCustomer, 0); err == nil {
		t.Fatal("expected error for non-positive token ttl")
	}
}
