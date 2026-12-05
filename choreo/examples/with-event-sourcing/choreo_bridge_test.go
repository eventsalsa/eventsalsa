package witheventsourcing_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	paymentsevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/public/events"
)

const (
	metaChoreoTraceID = "x-choreo-trace-id"
	metaChoreoParent  = "x-choreo-parent-id"
	metaChoreoFlow    = "x-choreo-flow"
)

type tracePublisher struct {
	rec    *choreo.Recorder
	inner  message.Publisher
	module string
}

func wrapWatermillPublisher(rec *choreo.Recorder, module string, pub message.Publisher) message.Publisher {
	if rec == nil || pub == nil {
		return pub
	}
	return &tracePublisher{rec: rec, inner: pub, module: module}
}

type boundarySpec struct {
	outboundACLName string
	aclMapping      string
	eventName       string
	eventMapping    string
}

func (p *tracePublisher) Publish(topic string, messages ...*message.Message) error {
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		ctx := msg.Context()
		if _, ok := choreo.TraceStateFromContext(ctx); !ok {
			continue
		}
		if spec, isContract := outboundBoundarySpec(topic); isContract {
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Name:         spec.eventName,
				Contract:     topic,
				Mapping:      spec.eventMapping,
			})
		}
		injectTraceMetadata(ctx, msg)
	}
	return p.inner.Publish(topic, messages...)
}

func (p *tracePublisher) Close() error {
	return p.inner.Close()
}

func outboundBoundarySpec(topic string) (boundarySpec, bool) {
	switch topic {
	case orderingevents.OrderPlacedTopic:
		return boundarySpec{
			outboundACLName: "OrderPlaced Outbound ACL",
			aclMapping:      "domain.OrderPlaced -> ordering.integration.order_placed.v1 (Protobuf)",
			eventName:       "OrderPlaced v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.OrderConfirmedTopic:
		return boundarySpec{
			outboundACLName: "OrderConfirmed Outbound ACL",
			aclMapping:      "domain.OrderConfirmed -> ordering.integration.order_confirmed.v1 (Protobuf)",
			eventName:       "OrderConfirmed v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.OrderCanceledTopic:
		return boundarySpec{
			outboundACLName: "OrderCanceled Outbound ACL",
			aclMapping:      "domain.OrderCanceled -> ordering.integration.order_canceled.v1 (Protobuf)",
			eventName:       "OrderCanceled v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.FulfillmentRequestedTopic:
		return boundarySpec{
			outboundACLName: "FulfillmentRequested Outbound ACL",
			aclMapping:      "domain.FulfillmentRequested -> ordering.integration.fulfillment_requested.v1 (Protobuf)",
			eventName:       "FulfillmentRequested v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case paymentsevents.PaymentCapturedTopic:
		return boundarySpec{
			outboundACLName: "PaymentCaptured Outbound ACL",
			aclMapping:      "domain.PaymentCaptured -> payments.integration.payment_captured.v1 (Protobuf)",
			eventName:       "PaymentCaptured v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case paymentsevents.PaymentDeclinedTopic:
		return boundarySpec{
			outboundACLName: "PaymentDeclined Outbound ACL",
			aclMapping:      "domain.PaymentDeclined -> payments.integration.payment_declined.v1 (Protobuf)",
			eventName:       "PaymentDeclined v1",
			eventMapping:    "Published integration contract v1",
		}, true
	default:
		return boundarySpec{}, false
	}
}

func injectTraceMetadata(ctx context.Context, msg *message.Message) {
	state, ok := choreo.TraceStateFromContext(ctx)
	if !ok {
		return
	}
	if state.TraceID != "" {
		msg.Metadata.Set(metaChoreoTraceID, state.TraceID)
	}
	if state.CurrentStepID != "" {
		msg.Metadata.Set(metaChoreoParent, state.CurrentStepID)
	}
	if state.FlowKey != "" {
		msg.Metadata.Set(metaChoreoFlow, state.FlowKey)
	}
}

type routerPolicySpec struct {
	module         string
	policy         string
	inboundName    string
	inboundTopic   string
	inboundMapping string
}

var watermillPolicySpecs = map[string]routerPolicySpec{
	"payments_order_placed": {
		module:         "payments",
		policy:         "CollectionPolicy",
		inboundName:    "OrderPlaced Inbound ACL",
		inboundTopic:   orderingevents.OrderPlacedTopic,
		inboundMapping: "ordering.integration.order_placed.v1 -> payments.CollectPayment",
	},
	"ordering_payment_captured": {
		module:         "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentCaptured Inbound ACL",
		inboundTopic:   paymentsevents.PaymentCapturedTopic,
		inboundMapping: "payments.integration.payment_captured.v1 -> ordering.ConfirmOrder",
	},
	"ordering_payment_declined": {
		module:         "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentDeclined Inbound ACL",
		inboundTopic:   paymentsevents.PaymentDeclinedTopic,
		inboundMapping: "payments.integration.payment_declined.v1 -> ordering.CancelOrder",
	},
	"ordering_order_confirmed": {
		module: "ordering",
		policy: "FulfillmentPolicy",
	},
}

func traceRouterMiddleware(rec *choreo.Recorder) message.HandlerMiddleware {
	if rec == nil {
		return func(next message.HandlerFunc) message.HandlerFunc { return next }
	}
	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(msg *message.Message) ([]*message.Message, error) {
			handlerName := message.HandlerNameFromCtx(msg.Context())
			spec, ok := watermillPolicySpecs[handlerName]
			if !ok {
				return next(msg)
			}
			ctx := restoreTraceState(msg)
			if spec.inboundTopic != "" {
				ctx, _ = rec.BoundedContext(spec.module).RecordStepCtx(ctx, &choreo.Step{
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryInboundACL,
					Name:         spec.inboundName,
					Contract:     spec.inboundTopic,
					Mapping:      spec.inboundMapping,
				})
			}
			var produced []*message.Message
			err := rec.BoundedContext(spec.module).RunInStep(ctx, &choreo.Step{
				Kind: choreo.KindPolicy,
				Name: spec.policy,
			}, func(stepCtx context.Context) error {
				msg.SetContext(stepCtx)
				var callErr error
				produced, callErr = next(msg)
				return callErr
			})
			return produced, err
		}
	}
}

func restoreTraceState(msg *message.Message) context.Context {
	ctx := msg.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	traceID := strings.TrimSpace(msg.Metadata.Get(metaChoreoTraceID))
	parentID := strings.TrimSpace(msg.Metadata.Get(metaChoreoParent))
	flowKey := strings.TrimSpace(msg.Metadata.Get(metaChoreoFlow))
	if traceID == "" && parentID == "" && flowKey == "" {
		return ctx
	}
	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	if hasExisting {
		if traceID == "" {
			traceID = existing.TraceID
		}
		if parentID == "" {
			parentID = existing.CurrentStepID
		}
		if flowKey == "" {
			flowKey = existing.FlowKey
		}
	}
	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: parentID,
		FlowKey:       flowKey,
	})
}

func TestWatermillChoreoBridgePropagatesTraceMetadataAndPolicy(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 4,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	router, err := bootstrap.NewRouter(ps, watermill.NopLogger{})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	router.AddMiddleware(traceRouterMiddleware(rec))

	done := make(chan choreo.TraceState, 1)
	router.AddConsumerHandler(
		"payments_order_placed",
		orderingevents.OrderPlacedTopic,
		ps,
		func(msg *message.Message) error {
			if st, ok := choreo.TraceStateFromContext(msg.Context()); ok {
				done <- st
			}
			return nil
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if runErr := router.Run(ctx); runErr != nil && ctx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}

	pub := wrapWatermillPublisher(rec, "ordering", ps)
	evCtx, _ := rec.BoundedContext("ordering").RecordStepCtx(
		choreo.WithFlowKey(ctx, "bridge-unit"),
		&choreo.Step{Kind: choreo.KindEvent, Name: "OrderPlaced"},
	)
	msg := message.NewMessage("msg-1", []byte(`{}`))
	msg.SetContext(evCtx)
	if pubErr := pub.Publish(orderingevents.OrderPlacedTopic, msg); pubErr != nil {
		t.Fatalf("Publish: %v", pubErr)
	}

	select {
	case st := <-done:
		if st.FlowKey != "bridge-unit" || st.TraceID == "" || st.CurrentStepID == "" {
			t.Fatalf("incomplete propagated TraceState: %+v", st)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bridged message")
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(snap.Nodes) != 5 {
		t.Fatalf("expected 5 nodes (event -> outbound-acl -> integration-event -> inbound-acl -> policy), got %+v", snap.Nodes)
	}
	var sawOutbound, sawIntegration, sawInbound bool
	for _, n := range snap.Nodes {
		switch n.BoundaryRole {
		case choreo.BoundaryOutboundACL:
			sawOutbound = true
		case choreo.BoundaryIntegrationEvent:
			sawIntegration = true
		case choreo.BoundaryInboundACL:
			sawInbound = true
		default:
		}
	}
	if !sawOutbound || !sawIntegration || !sawInbound {
		t.Fatalf("expected outbound-acl, integration-event, and inbound-acl nodes, got %+v", snap.Nodes)
	}
}
