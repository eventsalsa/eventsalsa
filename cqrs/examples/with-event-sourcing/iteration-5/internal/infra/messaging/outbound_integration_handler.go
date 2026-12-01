package messaging

import (
	"fmt"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
	infrapersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/persistence"
)

// NewOutboundIntegrationHandler decodes relayed internal domain events and translates public
// lifecycle milestones through the Outbound ACL into Protobuf integration messages.
func NewOutboundIntegrationHandler() message.HandlerFunc {
	return func(msg *message.Message) ([]*message.Message, error) {
		pe, err := PersistedEventFromMessage(msg)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrPermanentDecode, err)
		}
		domainEv, err := infrapersistence.FromESEvent(pe)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrPermanentDecode, err)
		}

		mapped, publish, err := acl.MapDomainEventToIntegration(pe.StreamID, domainEv)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrPermanentDecode, err)
		}
		if !publish {
			return nil, nil
		}

		payload, err := proto.Marshal(mapped.Message)
		if err != nil {
			return nil, fmt.Errorf("%w: marshal integration proto: %w", ErrPermanentDecode, err)
		}

		outMsg := message.NewMessage(uuid.New().String(), payload)
		outMsg.Metadata.Set(HeaderEventType, mapped.EventName)
		outMsg.Metadata.Set(HeaderStreamID, pe.StreamID)
		outMsg.Metadata.Set(HeaderPartitionKey, pe.StreamID)
		if traceID := msg.Metadata.Get(HeaderTraceID); traceID != "" {
			outMsg.Metadata.Set(HeaderTraceID, traceID)
		}
		if eventID := msg.Metadata.Get(HeaderEventID); eventID != "" {
			outMsg.Metadata.Set(HeaderCausationID, eventID)
		}
		return []*message.Message{outMsg}, nil
	}
}
