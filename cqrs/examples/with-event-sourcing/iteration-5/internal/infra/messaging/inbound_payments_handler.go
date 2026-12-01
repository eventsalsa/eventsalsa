package messaging

import (
	"errors"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/upstream/payments"
)

// ErrPermanentDecode indicates an unrecoverable Protobuf or domain decode failure.
var ErrPermanentDecode = errors.New("messaging: permanent decode error")

// NewPaymentsInboundHandler adapts foreign PaymentCaptured integration events via the Inbound
// ACL into native ConfirmOrder commands dispatched through cmdBus.
func NewPaymentsInboundHandler(cmdBus *command.Bus) message.NoPublishHandlerFunc {
	return func(msg *message.Message) error {
		var ev payments.PaymentCaptured
		if err := proto.Unmarshal(msg.Payload, &ev); err != nil {
			return fmt.Errorf("%w: %w", ErrPermanentDecode, err)
		}

		cmd, err := acl.TranslatePaymentCaptured(&ev)
		if err != nil {
			return err
		}

		execCtx := ContextWithMessageEventCausation(msg.Context(), msg)
		return cmdBus.Dispatch(execCtx, cmd)
	}
}
