package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

const boundedContext = "ordering"

// InternalOrderConfirmedTopic carries private OrderConfirmed notifications for Ordering subscribers.
const InternalOrderConfirmedTopic = "ordering.internal.order_confirmed"

// ErrUnsupportedEvent indicates an emitted Order domain event has no registered outbox encoder.
var ErrUnsupportedEvent = errors.New("ordering messaging: unsupported domain event")

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// NewOutboxWriter returns a persistence.OutboxWriter that encodes emitted events and publishes
// them into ordering.outbox_messages inside the caller's pgx.Tx.
func NewOutboxWriter(logger watermill.LoggerAdapter) persistence.OutboxWriter {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	return func(ctx context.Context, tx pgx.Tx, orderID string, emitted []any) error {
		sqlTxPub, err := watermillsql.NewPublisher(
			watermillsql.TxFromPgx(tx),
			watermillsql.PublisherConfig{
				SchemaAdapter:        persistence.OutboxSchemaAdapter(),
				AutoInitializeSchema: false,
			},
			logger,
		)
		if err != nil {
			return err
		}
		outboxPub := forwarder.NewPublisher(sqlTxPub, forwarder.PublisherConfig{
			ForwarderTopic: persistence.OutboxTopic,
		})

		obs, _ := cqrs.ObservabilityFromContext(ctx)
		for i := range emitted {
			envelopes, encErr := EncodeEvent(orderID, emitted[i], obs)
			if encErr != nil {
				return encErr
			}
			for _, env := range envelopes {
				env.Message.SetContext(ctx)
				if pubErr := outboxPub.Publish(env.Topic, env.Message); pubErr != nil {
					return pubErr
				}
			}
		}
		return nil
	}
}

// EncodeEvent serializes ev onto its target internal and/or public integration topics,
// stamping canonical eventsalsa.dev/cqrs/messaging metadata headers.
func EncodeEvent(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	eventType, internalTopic, integrationTopic, integrationProto, err := routeEvent(orderID, ev)
	if err != nil {
		return nil, err
	}

	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	var envelopes []OutboxEnvelope
	if internalTopic != "" {
		raw, mErr := json.Marshal(ev)
		if mErr != nil {
			return nil, fmt.Errorf("marshal internal event %T: %w", ev, mErr)
		}
		msg, envErr := newOutboxMessage(raw, orderID, eventType, cqrsmessaging.ScopeInternal, cqrsmessaging.ContentTypeJSON, obs.TraceID, causationID)
		if envErr != nil {
			return nil, envErr
		}
		envelopes = append(envelopes, OutboxEnvelope{Topic: internalTopic, Message: msg})
	}
	if integrationTopic != "" {
		raw, mErr := proto.Marshal(integrationProto)
		if mErr != nil {
			return nil, fmt.Errorf("marshal integration proto %T: %w", ev, mErr)
		}
		msg, envErr := newOutboxMessage(raw, orderID, eventType, cqrsmessaging.ScopeContract, cqrsmessaging.ContentTypeProtobuf, obs.TraceID, causationID)
		if envErr != nil {
			return nil, envErr
		}
		envelopes = append(envelopes, OutboxEnvelope{Topic: integrationTopic, Message: msg})
	}
	return envelopes, nil
}

func newOutboxMessage(
	payload []byte,
	orderID string,
	eventType string,
	scope cqrsmessaging.Scope,
	contentType cqrsmessaging.ContentType,
	traceID string,
	causationID string,
) (*message.Message, error) {
	eventID := uuid.New().String()
	msg := message.NewMessage(eventID, payload)
	env := cqrsmessaging.Envelope{
		Kind:        cqrsmessaging.KindEvent,
		Scope:       scope,
		Type:        eventType,
		BC:          boundedContext,
		ContentType: contentType,
		TraceID:     traceID,
		CausationID: causationID,
		EventID:     eventID,
		Encryption:  cqrsmessaging.EncryptionNone,
	}
	if err := env.ApplyToMap(msg.Metadata); err != nil {
		return nil, err
	}
	msg.Metadata.Set("aggregate_id", orderID)
	msg.Metadata.Set("partition_key", orderID)
	return msg, nil
}

func routeEvent(
	orderID string,
	ev any,
) (eventType, internalTopic, integrationTopic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case eventsv1.OrderPlaced:
		return "OrderPlaced", "", orderingevents.OrderPlacedTopic, &orderingevents.OrderPlaced{
			OrderId:    d.OrderID,
			CustomerId: d.CustomerID,
			TotalCents: d.TotalCents,
		}, nil
	case eventsv1.OrderConfirmed:
		return "OrderConfirmed", InternalOrderConfirmedTopic, orderingevents.OrderConfirmedTopic, &orderingevents.OrderConfirmed{
			OrderId:         d.OrderID,
			PaidAmountCents: d.PaidAmountCents,
		}, nil
	case eventsv1.OrderCanceled:
		return "OrderCanceled", "", orderingevents.OrderCanceledTopic, &orderingevents.OrderCanceled{
			OrderId: d.OrderID,
			Reason:  d.Reason,
		}, nil
	case eventsv1.FulfillmentRequested:
		return "FulfillmentRequested",
			"",
			orderingevents.FulfillmentRequestedTopic,
			&orderingevents.FulfillmentRequested{
				OrderId: d.OrderID,
				Carrier: d.Carrier,
			},
			nil
	default:
		return "", "", "", nil, fmt.Errorf("%w: %T (order=%s)", ErrUnsupportedEvent, ev, orderID)
	}
}
