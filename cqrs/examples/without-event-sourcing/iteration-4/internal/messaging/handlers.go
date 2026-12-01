package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
)

// EventToCommand translates a foreign integration event into a native command (or nil, nil to ignore).
type EventToCommand func(eventType string, payload []byte) (cmd any, err error)

// NewCommandDispatchHandler builds a transport handler that restores observability headers,
// delegates event decoding/translation to translate, and dispatches any resulting command on cmdBus.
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
		execCtx := ContextWithMessageObservability(msg.Context(), msg)
		return cmdBus.Dispatch(execCtx, cmd)
	}, nil
}
