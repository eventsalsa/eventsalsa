package messaging

import (
	"context"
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
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain/events/v1"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

const boundedContext = "payments"

// ErrUnsupportedEvent indicates an emitted Payment domain event has no registered outbox encoder.
var ErrUnsupportedEvent = errors.New("payments messaging: unsupported domain event")

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// NewOutboxWriter returns a persistence.OutboxWriter that encodes emitted events and publishes
// them into payments.outbox_messages inside the caller's pgx.Tx.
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

// EncodeEvent serializes ev as a Watermill Protobuf integration message onto its dedicated topic,
// stamping canonical eventsalsa.dev/cqrs/messaging metadata headers.
func EncodeEvent(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	eventType, topic, integrationProto, err := routeEvent(ev)
	if err != nil {
		return nil, err
	}

	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	raw, err := proto.Marshal(integrationProto)
	if err != nil {
		return nil, fmt.Errorf("marshal public proto %T: %w", ev, err)
	}

	eventID := uuid.New().String()
	msg := message.NewMessage(eventID, raw)
	env := cqrsmessaging.Envelope{
		Kind:        cqrsmessaging.KindEvent,
		Scope:       cqrsmessaging.ScopeContract,
		Type:        eventType,
		BC:          boundedContext,
		ContentType: cqrsmessaging.ContentTypeProtobuf,
		TraceID:     obs.TraceID,
		CausationID: causationID,
		EventID:     eventID,
		Encryption:  cqrsmessaging.EncryptionNone,
	}
	if envErr := env.ApplyToMap(msg.Metadata); envErr != nil {
		return nil, envErr
	}
	msg.Metadata.Set("aggregate_id", orderID)
	msg.Metadata.Set("partition_key", orderID)

	return []OutboxEnvelope{
		{Topic: topic, Message: msg},
	}, nil
}

func routeEvent(ev any) (eventType, topic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case eventsv1.PaymentCaptured:
		return "PaymentCaptured", paymentsevents.PaymentCapturedTopic, &paymentsevents.PaymentCaptured{
			PaymentId:   d.PaymentID,
			OrderId:     d.OrderID,
			AmountCents: d.AmountCents,
		}, nil
	case eventsv1.PaymentDeclined:
		return "PaymentDeclined", paymentsevents.PaymentDeclinedTopic, &paymentsevents.PaymentDeclined{
			PaymentId: d.PaymentID,
			OrderId:   d.OrderID,
			Reason:    d.Reason,
		}, nil
	default:
		return "", "", nil, fmt.Errorf("%w: %T", ErrUnsupportedEvent, ev)
	}
}
