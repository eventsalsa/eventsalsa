package http_test

import (
	"bytes"
	"context"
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

	cmdBus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if regErr := command.Register(cmdBus, command.Func[*orderingcommands.CreateOrder](
		func(_ context.Context, _ *orderingcommands.CreateOrder) error {
			return nil
		},
	)); regErr != nil {
		t.Fatalf("Register CreateOrder: %v", regErr)
	}
	if regErr := command.Register(cmdBus, command.Func[*orderingcommands.PlaceOrder](
		func(_ context.Context, _ *orderingcommands.PlaceOrder) error {
			return command.Reject(context.DeadlineExceeded)
		},
	)); regErr != nil {
		t.Fatalf("Register PlaceOrder: %v", regErr)
	}

	qBus, err := query.NewBus()
	if err != nil {
		t.Fatalf("query.NewBus: %v", err)
	}

	srv := apphttp.NewHandler(cmdBus, qBus)

	createReq := httptest.NewRequestWithContext(
		context.Background(),
		stdhttp.MethodPost,
		"/orders",
		bytes.NewBufferString(`{"orderId":"ord-1","customerId":"cust-1"}`),
	)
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
	placeRec := httptest.NewRecorder()
	srv.ServeHTTP(placeRec, placeReq)
	if placeRec.Code != stdhttp.StatusUnprocessableEntity {
		t.Fatalf("POST /orders/{id}/place status = %d, want 422", placeRec.Code)
	}
}
