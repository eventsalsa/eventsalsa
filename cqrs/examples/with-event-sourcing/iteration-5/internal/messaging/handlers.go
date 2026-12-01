package messaging

import (
	"errors"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/store"
)

// EventDecoder unmarshals one persisted store envelope into its domain event struct.
type EventDecoder func(store.PersistedEvent) (any, error)

// IntegrationEventEncoder translates a domain event into a serialized Protobuf contract.
type IntegrationEventEncoder func(
	aggregateID string,
	domainEv any,
) (eventType string, payload []byte, publish bool, err error)

// EventToCommand decodes an external integration event into a native command (or nil, nil to ignore).
type EventToCommand func(eventType string, payload []byte) (cmd any, err error)

// NewIntegrationEventHandler builds a Watermill handler mapping relayed domain events through a
// module's integration ACL and emitting public Protobuf messages while preserving causal headers.
func NewIntegrationEventHandler(
	decode EventDecoder,
	encode IntegrationEventEncoder,
) (message.HandlerFunc, error) {
	if decode == nil {
		return nil, errors.New("messaging: event decoder cannot be nil")
	}
	if encode == nil {
		return nil, errors.New("messaging: integration encoder cannot be nil")
	}
	return func(msg *message.Message) ([]*message.Message, error) {
		pe, err := PersistedEventFromMessage(msg)
		if err != nil {
			return nil, Permanent(err)
		}
		domainEv, err := decode(pe)
		if err != nil {
			return nil, Permanent(err)
		}

		eventType, payload, publish, err := encode(pe.StreamID, domainEv)
		if err != nil {
			return nil, Permanent(err)
		}
		if !publish {
			return nil, nil
		}

		outMsg := message.NewMessage(uuid.New().String(), payload)
		outMsg.Metadata.Set(HeaderEventType, eventType)
		outMsg.Metadata.Set(HeaderStreamID, pe.StreamID)
		outMsg.Metadata.Set(HeaderPartitionKey, pe.StreamID)
		if traceID := msg.Metadata.Get(HeaderTraceID); traceID != "" {
			outMsg.Metadata.Set(HeaderTraceID, traceID)
		}
		if eventID := msg.Metadata.Get(HeaderEventID); eventID != "" {
			outMsg.Metadata.Set(HeaderEventID, eventID)
			outMsg.Metadata.Set(HeaderCausationID, eventID)
		}
		return []*message.Message{outMsg}, nil
	}, nil
}

// NewCommandDispatchHandler builds a handler that delegates foreign event decoding/translation to
// translate, restores causal observability onto context, and dispatches on cmdBus.
func NewCommandDispatchHandler(cmdBus *command.Bus, translate EventToCommand) (message.NoPublishHandlerFunc, error) {
	if cmdBus == nil {
		return nil, errors.New("messaging: command bus cannot be nil")
	}
	if translate == nil {
		return nil, errors.New("messaging: event translator cannot be nil")
	}
	return func(msg *message.Message) error {
		cmd, err := translate(msg.Metadata.Get(HeaderEventType), msg.Payload)
		if err != nil {
			return err
		}
		if cmd == nil {
			return nil
		}
		execCtx := ContextWithMessageEventCausation(msg.Context(), msg)
		return cmdBus.Dispatch(execCtx, cmd)
	}, nil
}
