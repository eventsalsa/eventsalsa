package subscribers_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/subscribers"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

func TestOrderingSubscribersDecodeTypedEventsAndPreserveObservability(t *testing.T) {
	t.Parallel()

	var (
		captured    []domain.CapturedPayment
		declined    []domain.DeclinedPayment
		confirmed   []domain.OrderConfirmed
		capturedObs cqrs.Observability
		declinedObs cqrs.Observability
		confirmObs  cqrs.Observability
	)

	capHandler, err := subscribers.NewPaymentCapturedSubscriber(func(ctx context.Context, p domain.CapturedPayment) error {
		captured = append(captured, p)
		capturedObs, _ = cqrs.ObservabilityFromContext(ctx)
		return nil
	})
	if err != nil {
		t.Fatalf("NewPaymentCapturedSubscriber: %v", err)
	}

	decHandler, err := subscribers.NewPaymentDeclinedSubscriber(func(ctx context.Context, p domain.DeclinedPayment) error {
		declined = append(declined, p)
		declinedObs, _ = cqrs.ObservabilityFromContext(ctx)
		return nil
	})
	if err != nil {
		t.Fatalf("NewPaymentDeclinedSubscriber: %v", err)
	}

	confHandler, err := subscribers.NewOrderConfirmedSubscriber(func(ctx context.Context, ev domain.OrderConfirmed) error {
		confirmed = append(confirmed, ev)
		confirmObs, _ = cqrs.ObservabilityFromContext(ctx)
		return nil
	})
	if err != nil {
		t.Fatalf("NewOrderConfirmedSubscriber: %v", err)
	}

	rawCaptured, err := proto.Marshal(&paymentsevents.PaymentCaptured{
		PaymentId:   "pay-1",
		OrderId:     "ord-100",
		AmountCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal PaymentCaptured: %v", err)
	}
	msg1 := message.NewMessage("evt-p1", rawCaptured)
	msg1.Metadata.Set("event_id", "evt-p1")
	msg1.Metadata.Set("trace_id", "tr-100")
	if hErr := capHandler(msg1); hErr != nil {
		t.Fatalf("capHandler: %v", hErr)
	}
	if len(captured) != 1 || captured[0].OrderID != "ord-100" {
		t.Fatalf("captured = %+v", captured)
	}
	if capturedObs.TraceID != "tr-100" || capturedObs.CausationID != "evt-p1" || capturedObs.CommandID != "" {
		t.Fatalf("unexpected captured obs: %+v", capturedObs)
	}

	rawDeclined, err := proto.Marshal(&paymentsevents.PaymentDeclined{
		PaymentId: "pay-2",
		OrderId:   "ord-101",
		Reason:    "card declined",
	})
	if err != nil {
		t.Fatalf("marshal PaymentDeclined: %v", err)
	}
	msg2 := message.NewMessage("evt-p2", rawDeclined)
	msg2.Metadata.Set("event_id", "evt-p2")
	msg2.Metadata.Set("trace_id", "tr-101")
	if hErr := decHandler(msg2); hErr != nil {
		t.Fatalf("decHandler: %v", hErr)
	}
	if len(declined) != 1 || declined[0].Reason != "card declined" {
		t.Fatalf("declined = %+v", declined)
	}
	if declinedObs.TraceID != "tr-101" || declinedObs.CausationID != "evt-p2" || declinedObs.CommandID != "" {
		t.Fatalf("unexpected declined obs: %+v", declinedObs)
	}

	rawConfirmed, err := json.Marshal(domain.OrderConfirmed{OrderID: "ord-100"})
	if err != nil {
		t.Fatalf("marshal OrderConfirmed: %v", err)
	}
	msg3 := message.NewMessage("evt-o1", rawConfirmed)
	msg3.Metadata.Set("event_id", "evt-o1")
	msg3.Metadata.Set("trace_id", "tr-100")
	if hErr := confHandler(msg3); hErr != nil {
		t.Fatalf("confHandler: %v", hErr)
	}
	if len(confirmed) != 1 || confirmed[0].OrderID != "ord-100" {
		t.Fatalf("confirmed = %+v", confirmed)
	}
	if confirmObs.CausationID != "evt-o1" || confirmObs.CommandID != "" {
		t.Fatalf("unexpected confirmed obs: %+v", confirmObs)
	}

	badProto := decHandler(message.NewMessage("bad-proto", []byte{0xff}))
	var perm interface{ IsPermanent() bool }
	if !errors.Is(badProto, subscribers.ErrInvalidEvent) || !errors.As(badProto, &perm) || !perm.IsPermanent() {
		t.Fatalf("badProto err = %v, want permanent ErrInvalidEvent", badProto)
	}

	emptyOrder := confHandler(message.NewMessage("bad-json", []byte(`{"order_id":""}`)))
	if !errors.Is(emptyOrder, subscribers.ErrInvalidEvent) || !errors.As(emptyOrder, &perm) || !perm.IsPermanent() {
		t.Fatalf("emptyOrder err = %v, want permanent ErrInvalidEvent", emptyOrder)
	}
}
