package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/store"
)

const relayHandlerName = "ordering_event_relay"

// EventRelay tails Ordering's settled event store behind pg_snapshot_xmin via consumer.Reactor
// and publishes messages onto dedicated internal and integration Watermill topics outbox-free.
type EventRelay struct {
	pub message.Publisher
}

// NewEventRelay constructs Ordering's consumer.Reactor publishing onto pub.
func NewEventRelay(pub message.Publisher) (*EventRelay, error) {
	if pub == nil {
		return nil, errors.New("ordering messaging: publisher cannot be nil")
	}
	return &EventRelay{pub: pub}, nil
}

// Name returns the unique handler identifier stored in ordering.consumer_checkpoints.
func (*EventRelay) Name() string {
	return relayHandlerName
}

// React translates a single settled Order event into zero or more Watermill messages.
//
//nolint:gocritic // hugeParam: matches consumer.Reactor contract
func (r *EventRelay) React(ctx context.Context, pe store.PersistedEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	envelopes, err := persistence.EncodePersistedEvent(pe)
	if err != nil {
		return failure.Permanent(err)
	}
	for _, env := range envelopes {
		env.Message.SetContext(ctx)
		if pubErr := r.pub.Publish(env.Topic, env.Message); pubErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return failure.Retryable(pubErr)
		}
	}
	return nil
}

// NewPoisonHandler builds a consumer.PoisonHandler publishing unrecoverable relay failures
// onto poisonTopic before the consumer daemon advances past the poisoned event.
func NewPoisonHandler(pub message.Publisher, poisonTopic string) consumer.PoisonHandler {
	return func(ctx context.Context, handlerName string, evs []store.PersistedEvent, cause error) error {
		if pub == nil {
			return errors.New("ordering poison handler: publisher cannot be nil")
		}
		if poisonTopic == "" {
			return errors.New("ordering poison handler: poison topic cannot be empty")
		}
		for i := range evs {
			payload, err := json.Marshal(evs[i])
			if err != nil {
				return fmt.Errorf("marshal poisoned event %s: %w", evs[i].EventID, err)
			}
			msg := message.NewMessage(evs[i].EventID.String(), payload)
			msg.SetContext(ctx)
			msg.Metadata.Set(middleware.PoisonedHandlerKey, handlerName)
			msg.Metadata.Set(middleware.ReasonForPoisonedKey, cause.Error())
			msg.Metadata.Set("eventsalsa_poison_source", "consumer_reactor")
			msg.Metadata.Set("stream_type", evs[i].StreamType)
			msg.Metadata.Set("stream_id", evs[i].StreamID)
			if pubErr := pub.Publish(poisonTopic, msg); pubErr != nil {
				return pubErr
			}
		}
		return nil
	}
}
