package messaging

import (
	"errors"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
)

// ErrPermanentDecode indicates an unrecoverable Protobuf payload decoding error.
var ErrPermanentDecode = errors.New("messaging: permanent protobuf decode error")

// NewPaymentsInboundHandler adapts foreign PaymentFailed integration events via the Inbound
// ACL into native CancelOrder commands dispatched through cmdBus.
func NewPaymentsInboundHandler(cmdBus *command.Bus) message.NoPublishHandlerFunc {
	return func(msg *message.Message) error {
		var ev payments.PaymentFailed
		if err := proto.Unmarshal(msg.Payload, &ev); err != nil {
			return fmt.Errorf("%w: %w", ErrPermanentDecode, err)
		}

		cmd, err := acl.TranslatePaymentFailed(&ev)
		if err != nil {
			return err
		}

		execCtx := ContextWithMessageObservability(msg.Context(), msg)
		return cmdBus.Dispatch(execCtx, cmd)
	}
}
