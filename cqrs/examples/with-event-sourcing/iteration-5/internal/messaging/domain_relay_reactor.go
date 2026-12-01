package messaging

import (
	"context"
	"errors"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

// DomainRelayReactor relays committed store events sequentially onto a Watermill domain topic
// without requiring a separate SQL transactional outbox table.
type DomainRelayReactor struct {
	pub   message.Publisher
	name  string
	topic string
}

// NewDomainRelayReactor constructs a consumer.Reactor forwarding committed events onto topic.
func NewDomainRelayReactor(name string, pub message.Publisher, topic string) (*DomainRelayReactor, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("messaging: relay name cannot be blank")
	}
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	if strings.TrimSpace(topic) == "" {
		return nil, errors.New("messaging: topic cannot be blank")
	}
	return &DomainRelayReactor{
		name:  name,
		pub:   pub,
		topic: topic,
	}, nil
}

// Name returns the stable checkpoint identifier registered with eventsalsa/consumer.
func (r *DomainRelayReactor) Name() string {
	return r.name
}

// React wraps ev in a Watermill message carrying stream partitioning and causal headers and
// publishes it onto Watermill for downstream consumers.
//
//nolint:gocritic // hugeParam: implements consumer.Reactor
func (r *DomainRelayReactor) React(ctx context.Context, ev store.PersistedEvent) error {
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
