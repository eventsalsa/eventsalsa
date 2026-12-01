package messaging

import (
	"context"
	"errors"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

const defaultRelayName = "order_domain_relay"

// OrderDomainRelayReactor relays committed store events sequentially onto Watermill's in-BC topic
// without needing a separate SQL transactional outbox table.
type OrderDomainRelayReactor struct {
	pub   message.Publisher
	name  string
	topic string
}

// NewOrderDomainRelayReactor constructs a consumer.Reactor forwarding store events onto topic.
func NewOrderDomainRelayReactor(pub message.Publisher, topic string) (*OrderDomainRelayReactor, error) {
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	if strings.TrimSpace(topic) == "" {
		return nil, errors.New("messaging: topic cannot be blank")
	}
	return &OrderDomainRelayReactor{
		pub:   pub,
		name:  defaultRelayName,
		topic: topic,
	}, nil
}

// Name returns the stable checkpoint identifier registered with eventsalsa/consumer.
func (r *OrderDomainRelayReactor) Name() string {
	return r.name
}

// React converts ev into a Watermill message carrying stream partitioning & causal headers
// and publishes it to Watermill for non-blocking downstream handlers.
//
//nolint:gocritic // hugeParam: implements consumer.Reactor
func (r *OrderDomainRelayReactor) React(ctx context.Context, ev store.PersistedEvent) error {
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
