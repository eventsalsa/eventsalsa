package bootstrap

import (
	"context"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/choreo"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	paymentsevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/public/events"
)

const (
	metaChoreoTraceID = "x-choreo-trace-id"
	metaChoreoParent  = "x-choreo-parent-id"
	metaChoreoFlow    = "x-choreo-flow"
)

// Option customizes composition in Open (for example attaching test-time choreography tracing).
type Option func(*openConfig)

type openConfig struct {
	recorder *choreo.Recorder
}

// WithRecorder attaches an optional test-time choreo.Recorder to all application boundaries
// (HTTP routes, CQRS command bus, PostgreSQL event stores, inline projections, consumer relays,
// and Watermill router handlers) without modifying domain or module handler code.
func WithRecorder(rec *choreo.Recorder) Option {
	return func(cfg *openConfig) {
		cfg.recorder = rec
	}
}

type tracePublisher struct {
	rec   *choreo.Recorder
	inner message.Publisher
	bc    string
}

func wrapWatermillPublisher(rec *choreo.Recorder, bc string, pub message.Publisher) message.Publisher {
	if rec == nil || pub == nil {
		return pub
	}
	return &tracePublisher{rec: rec, inner: pub, bc: bc}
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
			ctx, _ = p.rec.BoundedContext(p.bc).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			ctx, _ = p.rec.BoundedContext(p.bc).RecordStepCtx(ctx, &choreo.Step{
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
	bc             string
	policy         string
	inboundName    string
	inboundTopic   string
	inboundMapping string
}

var watermillPolicySpecs = map[string]routerPolicySpec{
	"payments_order_placed": {
		bc:             "payments",
		policy:         "CollectionPolicy",
		inboundName:    "OrderPlaced Inbound ACL",
		inboundTopic:   orderingevents.OrderPlacedTopic,
		inboundMapping: "ordering.integration.order_placed.v1 -> payments.CollectPayment",
	},
	"ordering_payment_captured": {
		bc:             "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentCaptured Inbound ACL",
		inboundTopic:   paymentsevents.PaymentCapturedTopic,
		inboundMapping: "payments.integration.payment_captured.v1 -> ordering.ConfirmOrder",
	},
	"ordering_payment_declined": {
		bc:             "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentDeclined Inbound ACL",
		inboundTopic:   paymentsevents.PaymentDeclinedTopic,
		inboundMapping: "payments.integration.payment_declined.v1 -> ordering.CancelOrder",
	},
	"ordering_order_confirmed": {
		bc:     "ordering",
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
				ctx, _ = rec.BoundedContext(spec.bc).RecordStepCtx(ctx, &choreo.Step{
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryInboundACL,
					Name:         spec.inboundName,
					Contract:     spec.inboundTopic,
					Mapping:      spec.inboundMapping,
				})
			}
			var produced []*message.Message
			err := rec.BoundedContext(spec.bc).RunInStep(ctx, &choreo.Step{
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
