package messaging

import (
	"errors"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
)

// ErrMissingStreamID indicates a domain event lacked stream identity required for reactions.
var ErrMissingStreamID = errors.New("messaging: domain event message missing stream_id")

// NewFulfillmentReactionHandler creates an in-BC handler reacting to OrderConfirmed by dispatching
// RequestOrderFulfillment with preserved causal identity (TraceID + CausationID = EventID).
func NewFulfillmentReactionHandler(cmdBus *command.Bus, defaultCarrier string) message.NoPublishHandlerFunc {
	return func(msg *message.Message) error {
		if msg.Metadata.Get(HeaderEventType) != "OrderConfirmed" {
			return nil
		}
		orderID := strings.TrimSpace(msg.Metadata.Get(HeaderStreamID))
		if orderID == "" {
			return ErrMissingStreamID
		}
		execCtx := ContextWithMessageEventCausation(msg.Context(), msg)
		return cmdBus.Dispatch(execCtx, &commands.RequestOrderFulfillment{
			OrderId: orderID,
			Carrier: defaultCarrier,
		})
	}
}
