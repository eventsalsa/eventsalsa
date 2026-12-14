package http_test

import (
	"bytes"
	"context"
	"crypto/rand"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"

	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/http"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

func TestHandlerRoutesCommandsAndRejections(t *testing.T) {
	t.Parallel()

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	auth, err := apphttp.NewTokenAuthority(secret)
	if err != nil {
		t.Fatalf("NewTokenAuthority: %v", err)
	}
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

	var dispatched bool
	cmdBus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if regErr := command.Register(cmdBus, command.Func[*orderingcommands.CreateOrder](
		func(ctx context.Context, _ *orderingcommands.CreateOrder) error {
			dispatched = true
			if got := apphttp.ActorFromContext(ctx); got != apphttp.RoleCustomer {
				t.Errorf("ActorFromContext = %q, want %q", got, apphttp.RoleCustomer)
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

	srv := apphttp.NewHandler(cmdBus, qBus, auth)

	// Unauthenticated request returns 401 before touching command.Bus.
	unauthReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{"orderId":"ord-0","customerId":"cust-1"}`),
	)
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != stdhttp.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /orders status = %d, want 401", unauthRec.Code)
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
	if forbCreateRec.Code != stdhttp.StatusForbidden {
		t.Fatalf("SupportAgent POST /orders status = %d, want 403", forbCreateRec.Code)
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
	if forbPlaceRec.Code != stdhttp.StatusForbidden {
		t.Fatalf("ReadOnlyViewer POST /orders/{id}/place status = %d, want 403", forbPlaceRec.Code)
	}
	if dispatched {
		t.Fatal("command.Bus must not execute for unauthorized roles")
	}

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

	placeReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders/ord-1/place",
		bytes.NewBuffer(nil),
	)
	placeReq.Header.Set("Authorization", "Bearer "+agentToken)
	placeRec := httptest.NewRecorder()
	srv.ServeHTTP(placeRec, placeReq)
	if placeRec.Code != stdhttp.StatusUnprocessableEntity {
		t.Fatalf("POST /orders/{id}/place status = %d, want 422", placeRec.Code)
	}
}
