package messaging

import (
	"context"
	"errors"
	"slices"
	"strings"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

const defaultRelayName = "order_event_relay"

// HeaderPoisonSource identifies whether an event entered the poison topic via consumer or Watermill.
const HeaderPoisonSource = "eventsalsa_poison_source"

// OrderEventRelayReactor relays settled eventsalsa/store events sequentially into Watermill
// without needing a separate SQL outbox table.
type OrderEventRelayReactor struct {
	pub   message.Publisher
	name  string
	topic string
}

// NewOrderEventRelayReactor creates a consumer.Reactor that forwards store events onto topic.
func NewOrderEventRelayReactor(pub message.Publisher, topic string) (*OrderEventRelayReactor, error) {
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	if strings.TrimSpace(topic) == "" {
		return nil, errors.New("messaging: topic cannot be blank")
	}
	return &OrderEventRelayReactor{
		name:  defaultRelayName,
		topic: topic,
		pub:   pub,
	}, nil
}

// Name returns the stable checkpoint identifier registered with eventsalsa/consumer.
func (r *OrderEventRelayReactor) Name() string {
	return r.name
}

// React converts ev into a Watermill message carrying stream partitioning & causal headers
// and publishes it to Watermill for downstream non-blocking or partitioned consumption.
//
//nolint:gocritic // hugeParam: implements consumer.Reactor
func (r *OrderEventRelayReactor) React(ctx context.Context, ev store.PersistedEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg, err := MessageFromPersistedEvent(ev)
	if err != nil {
		return failure.Permanent(err)
	}
	if pubErr := r.pub.Publish(r.topic, msg); pubErr != nil {
		if failure.IsPermanent(pubErr) {
			return pubErr
		}
		return failure.Retryable(pubErr)
	}
	return nil
}

// NewWatermillPoisonHandler returns a consumer.PoisonHandler publishing isolated poisoned events
// to the same Watermill poison topic used by downstream Router middlewares.
func NewWatermillPoisonHandler(pub message.Publisher, poisonTopic string) (consumer.PoisonHandler, error) {
	if pub == nil {
		return nil, errors.New("messaging: poison publisher cannot be nil")
	}
	if strings.TrimSpace(poisonTopic) == "" {
		return nil, errors.New("messaging: poison topic cannot be blank")
	}

	return func(
		ctx context.Context,
		handlerName string,
		events []store.PersistedEvent,
		cause error,
	) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range events {
			ev := events[i]
			msg, err := MessageFromPersistedEvent(ev)
			if err != nil {
				fallbackID := ev.EventID.String()
				if ev.EventID == uuid.Nil() {
					fallbackID = uuid.New().String()
				}
				msg = message.NewMessage(fallbackID, slices.Clone(ev.Payload))
				setEventMetadata(msg, ev)
			}
			if cause != nil {
				msg.Metadata.Set(middleware.ReasonForPoisonedKey, cause.Error())
			}
			msg.Metadata.Set(middleware.PoisonedHandlerKey, handlerName)
			msg.Metadata.Set(HeaderPoisonSource, "consumer_reactor")
			if pubErr := pub.Publish(poisonTopic, msg); pubErr != nil {
				return pubErr
			}
		}
		return nil
	}, nil
}
