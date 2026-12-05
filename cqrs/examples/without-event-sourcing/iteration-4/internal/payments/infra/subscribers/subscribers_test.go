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
)

func TestOrderPlacedSubscriberDecodesTypedEventAndPreservesObservability(t *testing.T) {
	t.Parallel()

	var (
		notices []domain.PlacedOrderNotice
		obs     cqrs.Observability
	)
	handler, err := subscribers.NewOrderPlacedSubscriber(func(ctx context.Context, notice domain.PlacedOrderNotice) error {
		notices = append(notices, notice)
		obs, _ = cqrs.ObservabilityFromContext(ctx)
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
	msg.Metadata.Set("event_id", "evt-1")
	msg.Metadata.Set("trace_id", "tr-1")

	if hErr := handler(msg); hErr != nil {
		t.Fatalf("handler(OrderPlaced): %v", hErr)
	}
	if len(notices) != 1 || notices[0].OrderID != "ord-100" {
		t.Fatalf("notices = %+v", notices)
	}
	if obs.TraceID != "tr-1" || obs.CausationID != "evt-1" || obs.CommandID != "" {
		t.Fatalf("unexpected obs: %+v", obs)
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
