package subscribers_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/subscribers"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

type dispatchedCommand struct {
	cmd any
	obs cqrs.Observability
}

func TestOrderingSubscribersApplyPoliciesAndPreserveObservability(t *testing.T) {
	t.Parallel()

	var dispatched []dispatchedCommand
	record := func(ctx context.Context, cmd any) error {
		obs, _ := cqrs.ObservabilityFromContext(ctx)
		dispatched = append(dispatched, dispatchedCommand{cmd: cmd, obs: obs})
		return nil
	}

	capHandler, err := subscribers.NewPaymentCapturedSubscriber(record)
	if err != nil {
		t.Fatalf("NewPaymentCapturedSubscriber: %v", err)
	}
	decHandler, err := subscribers.NewPaymentDeclinedSubscriber(record)
	if err != nil {
		t.Fatalf("NewPaymentDeclinedSubscriber: %v", err)
	}
	confHandler, err := subscribers.NewOrderConfirmedSubscriber(record)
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
	msg1.Metadata.Set(cqrsmessaging.MetaEventID, "evt-p1")
	msg1.Metadata.Set(cqrsmessaging.MetaTraceID, "tr-100")
	if hErr := capHandler(msg1); hErr != nil {
		t.Fatalf("capHandler: %v", hErr)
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
	msg2.Metadata.Set(cqrsmessaging.MetaEventID, "evt-p2")
	msg2.Metadata.Set(cqrsmessaging.MetaTraceID, "tr-101")
	if hErr := decHandler(msg2); hErr != nil {
		t.Fatalf("decHandler: %v", hErr)
	}

	rawConfirmed, err := json.Marshal(events.OrderConfirmed{PaidAmountCents: 14900})
	if err != nil {
		t.Fatalf("marshal OrderConfirmed: %v", err)
	}
	msg3 := message.NewMessage("evt-o1", rawConfirmed)
	msg3.Metadata.Set(cqrsmessaging.MetaEventID, "evt-o1")
	msg3.Metadata.Set("aggregate_id", "ord-100")
	msg3.Metadata.Set(cqrsmessaging.MetaTraceID, "tr-100")
	if hErr := confHandler(msg3); hErr != nil {
		t.Fatalf("confHandler: %v", hErr)
	}

	want := []dispatchedCommand{
		{
			cmd: domain.ConfirmOrder{OrderID: "ord-100", PaidAmountCents: 14900},
			obs: cqrs.Observability{TraceID: "tr-100", CausationID: "evt-p1"},
		},
		{
			cmd: domain.CancelOrder{OrderID: "ord-101", Reason: "card declined"},
			obs: cqrs.Observability{TraceID: "tr-101", CausationID: "evt-p2"},
		},
		{
			cmd: domain.RequestFulfillment{OrderID: "ord-100", Carrier: domain.DefaultCarrier},
			obs: cqrs.Observability{TraceID: "tr-100", CausationID: "evt-o1"},
		},
	}
	if len(dispatched) != len(want) {
		t.Fatalf("dispatched %d commands, want %d: %#v", len(dispatched), len(want), dispatched)
	}
	for i := range want {
		if dispatched[i] != want[i] {
			t.Fatalf("dispatched[%d] = %#v, want %#v", i, dispatched[i], want[i])
		}
	}

	badProto := decHandler(message.NewMessage("bad-proto", []byte{0xff}))
	var perm interface{ IsPermanent() bool }
	if !errors.Is(badProto, subscribers.ErrInvalidEvent) || !errors.As(badProto, &perm) || !perm.IsPermanent() {
		t.Fatalf("badProto err = %v, want permanent ErrInvalidEvent", badProto)
	}

	missingOrder := confHandler(message.NewMessage("no-agg", []byte(`{"paid_amount_cents":14900}`)))
	if !errors.Is(missingOrder, subscribers.ErrInvalidEvent) || !errors.As(missingOrder, &perm) || !perm.IsPermanent() {
		t.Fatalf("missingOrder err = %v, want permanent ErrInvalidEvent", missingOrder)
	}
}
