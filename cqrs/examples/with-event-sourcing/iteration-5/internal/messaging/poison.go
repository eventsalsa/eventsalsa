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
	"eventsalsa.dev/store"
)

// NewWatermillPoisonHandler adapts consumer.PoisonHandler so exhausted consumer relay failures
// land on the exact same Watermill poison topic used by downstream Router handlers.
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
				SetPersistedEventMetadata(msg, ev)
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
