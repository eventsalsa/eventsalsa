// Package main demonstrates Non-Event-Sourced Iteration 4: transactional outbox dual-append
// (domain event + outbound integration proto), shared Watermill Router, and inbound integration ACL.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	"eventsalsa.dev/cqrs/query"
)

func startBackgroundWorkers(
	ctx context.Context,
	app *wiredApp,
) (routerErrCh, fwdErrCh <-chan error, err error) {
	rCh := make(chan error, 1)
	go func() {
		rCh <- app.router.Run(ctx)
	}()

	select {
	case <-app.router.Running():
	case rErr := <-rCh:
		return nil, nil, fmt.Errorf("router exited early: %w", rErr)
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}

	fCh := make(chan error, 1)
	go func() {
		fCh <- app.forwarder.Run(ctx)
	}()
	return rCh, fCh, nil
}

func waitUntilCanceled(ctx context.Context, qBus *query.Bus, orderID string) (*queries.OrderSummary, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		view, err := query.Execute[*queries.OrderSummary](
			ctx,
			qBus,
			&queries.GetOrderSummary{OrderId: orderID},
		)
		if err == nil && view.GetStatus() == domain.StatusCanceled {
			return view, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out waiting for canceled order %s: %w", orderID, ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitAuditCount(ctx context.Context, audit *messaging.DomainAuditStore, minEntries int) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if len(audit.Entries()) >= minEntries {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for %d domain audit entries: %w", minEntries, ctx.Err())
		case <-ticker.C:
		}
	}
}

func readIntegrationMessage(ctx context.Context, ch <-chan *message.Message) (*message.Message, error) {
	select {
	case msg := <-ch:
		msg.Ack()
		return msg, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("timed out waiting for integration event: %w", ctx.Err())
	}
}

func readIntegrationProto[M proto.Message](
	ctx context.Context,
	ch <-chan *message.Message,
	target M,
) (*message.Message, error) {
	msg, err := readIntegrationMessage(ctx, ch)
	if err != nil {
		return nil, err
	}
	if uErr := proto.Unmarshal(msg.Payload, target); uErr != nil {
		return nil, uErr
	}
	return msg, nil
}

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	app, err := newApp(watermill.NopLogger{})
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	integrationCh, err := app.pubsub.Subscribe(runCtx, messaging.TopicIntegrationEvents)
	if err != nil {
		return err
	}

	routerErrCh, fwdErrCh, err := startBackgroundWorkers(runCtx, app)
	if err != nil {
		return err
	}

	reqCtx := cqrs.WithTraceID(runCtx, "req-iteration4-1")

	// 1. Synchronous BC command commits Order state AND appends domain + integration outbox rows.
	if dErr := app.commands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    "ord-100",
		CustomerId: "cust-42",
		TotalCents: 14900,
	}); dErr != nil {
		return dErr
	}

	var placedProto events.OrderPlaced
	placedMsg, err := readIntegrationProto(runCtx, integrationCh, &placedProto)
	if err != nil {
		return err
	}
	fmt.Printf("Outbound integration event: %s order_id=%s total_cents=%d trace=%s\n",
		placedMsg.Metadata.Get(messaging.HeaderEventName),
		placedProto.GetOrderId(),
		placedProto.GetTotalCents(),
		placedMsg.Metadata.Get(messaging.HeaderTraceID),
	)

	// 2. Simulate external Payments BC emitting PaymentFailed onto payments.integration.events.v1.
	if pErr := publishPaymentFailed(app.pubsub, "ord-100", "card declined", "req-iteration4-1"); pErr != nil {
		return pErr
	}

	summary, err := waitUntilCanceled(runCtx, app.queries, "ord-100")
	if err != nil {
		return err
	}
	if aErr := waitAuditCount(runCtx, app.auditStore, 2); aErr != nil {
		return aErr
	}
	var canceledProto events.OrderCanceled
	if _, err = readIntegrationProto(runCtx, integrationCh, &canceledProto); err != nil {
		return err
	}
	fmt.Printf("Inbound ACL -> CancelOrder -> Outbound integration event: status=%s reason=%q audit_entries=%d\n",
		summary.GetStatus(), canceledProto.GetReason(), len(app.auditStore.Entries()))

	cancel()
	return errors.Join(waitErr(routerErrCh), waitErr(fwdErrCh))
}

func publishPaymentFailed(pub message.Publisher, orderID, reason, traceID string) error {
	payPayload, err := proto.Marshal(&payments.PaymentFailed{
		PaymentId: "pay-7",
		OrderId:   orderID,
		Reason:    reason,
	})
	if err != nil {
		return err
	}
	payMsg := message.NewMessage("pay-evt-7", payPayload)
	payMsg.Metadata.Set(messaging.HeaderEventID, "pay-evt-7")
	messaging.InjectObservability(payMsg, traceID, "")
	return pub.Publish(messaging.TopicPaymentsInbound, payMsg)
}

func waitErr(ch <-chan error) error {
	err := <-ch
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
