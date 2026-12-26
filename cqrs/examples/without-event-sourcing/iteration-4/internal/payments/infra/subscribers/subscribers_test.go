package subscribers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/subscribers"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

type dispatchedCommand struct {
	cmd any
	obs cqrs.Observability
}

func TestOrderPlacedSubscriberAppliesCollectionPolicyAndPreservesObservability(t *testing.T) {
	t.Parallel()

	var dispatched []dispatchedCommand
	handler, err := subscribers.NewOrderPlacedSubscriber(func(ctx context.Context, cmd any) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		dispatched = append(dispatched, dispatchedCommand{cmd: cmd, obs: obs})
		return nil
	})
	if err != nil {
		t.Fatalf("NewOrderPlacedSubscriber: %v", err)
	}

	raw, err := proto.Marshal(&orderingevents.OrderPlaced{
		OrderId:    "ord-100",
		CustomerId: "cust-42",
		TotalCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal OrderPlaced: %v", err)
	}
	msg := message.NewMessage("evt-1", raw)
	msg.Metadata.Set(cqrsmessaging.MetaEventID, "evt-1")
	msg.Metadata.Set(cqrsmessaging.MetaTraceID, "tr-1")

	if hErr := handler(msg); hErr != nil {
		t.Fatalf("handler(OrderPlaced): %v", hErr)
	}

	zeroRaw, err := proto.Marshal(&orderingevents.OrderPlaced{
		OrderId:    "ord-zero",
		CustomerId: "cust-42",
		TotalCents: 0,
	})
	if err != nil {
		t.Fatalf("marshal zero OrderPlaced: %v", err)
	}
	if hErr := handler(message.NewMessage("evt-2", zeroRaw)); hErr != nil {
		t.Fatalf("handler(zero OrderPlaced): %v", hErr)
	}

	if len(dispatched) != 1 {
		t.Fatalf("dispatched %d commands, want 1: %#v", len(dispatched), dispatched)
	}
	want := domain.CollectPayment{
		OrderID:     "ord-100",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}
	if dispatched[0].cmd != want {
		t.Fatalf("got %#v, want %#v", dispatched[0].cmd, want)
	}
	if dispatched[0].obs.TraceID != "tr-1" || dispatched[0].obs.CausationID != "evt-1" || dispatched[0].obs.CommandID != "" {
		t.Fatalf("unexpected obs: %+v", dispatched[0].obs)
	}

	badProto := handler(message.NewMessage("bad", []byte{0xff}))
	var perm interface{ IsPermanent() bool }
	if !errors.Is(badProto, subscribers.ErrInvalidEvent) || !errors.As(badProto, &perm) || !perm.IsPermanent() {
		t.Fatalf("badProto err = %v, want permanent ErrInvalidEvent", badProto)
	}

	missingOrderRaw, err := proto.Marshal(&orderingevents.OrderPlaced{CustomerId: "cust-42"})
	if err != nil {
		t.Fatalf("marshal empty order: %v", err)
	}
	missingOrder := handler(message.NewMessage("empty-order", missingOrderRaw))
	if !errors.Is(missingOrder, subscribers.ErrInvalidEvent) || !errors.As(missingOrder, &perm) || !perm.IsPermanent() {
		t.Fatalf("missingOrder err = %v, want permanent ErrInvalidEvent", missingOrder)
	}
}
