package messaging

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/subscribers"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
	storepostgres "eventsalsa.dev/store/postgres"
)

// RoutesConfig declares fulfillment defaults for Ordering's Watermill consumers.
type RoutesConfig struct {
	DefaultCarrier string
}

// RelayConfig configures Ordering's schema-isolated consumer.Daemon relay.
type RelayConfig struct {
	Observer          consumer.Observer
	PoisonTopic       string
	PollInterval      time.Duration
	RebalanceInterval time.Duration
	HeartbeatInterval time.Duration
}

// RegisterRoutes attaches Ordering's typed Watermill subscribers onto router.
func RegisterRoutes(
	router *message.Router,
	sub message.Subscriber,
	bus *command.Bus,
	cfg RoutesConfig,
) error {
	if router == nil || sub == nil || bus == nil {
		return errors.New("ordering messaging: router dependencies cannot be nil")
	}

	capturedSub, err := subscribers.NewPaymentCapturedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}
	declinedSub, err := subscribers.NewPaymentDeclinedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}
	confirmedSub, err := subscribers.NewOrderConfirmedSubscriber(bus.Dispatch, cfg.DefaultCarrier)
	if err != nil {
		return err
	}

	routes := []struct {
		handler message.NoPublishHandlerFunc
		name    string
		topic   string
	}{
		{name: "ordering_payment_captured", topic: paymentsevents.PaymentCapturedTopic, handler: capturedSub},
		{name: "ordering_payment_declined", topic: paymentsevents.PaymentDeclinedTopic, handler: declinedSub},
		{name: "ordering_order_confirmed", topic: persistence.InternalOrderConfirmedTopic, handler: confirmedSub},
	}
	for _, rt := range routes {
		router.AddConsumerHandler(rt.name, rt.topic, sub, rt.handler)
	}
	return nil
}

// NewRelayDaemon builds Ordering's consumer.Daemon tailing ordering.events via Lease leadership.
func NewRelayDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
	cfg RelayConfig,
) (*consumer.Daemon, error) {
	if pool == nil || eventStore == nil || pub == nil {
		return nil, errors.New("ordering messaging: relay dependencies cannot be nil")
	}
	if cfg.PoisonTopic == "" {
		return nil, errors.New("ordering messaging: poison topic cannot be empty")
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 25 * time.Millisecond
	}
	if cfg.RebalanceInterval <= 0 {
		cfg.RebalanceInterval = 50 * time.Millisecond
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 500 * time.Millisecond
	}

	relay, err := NewEventRelay(pub)
	if err != nil {
		return nil, err
	}

	registry := consumer.NewRegistry()
	if regErr := registry.Add(
		relay,
		consumer.OnStreamTypes(persistence.StreamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(3),
		consumer.WithPoisonHandler(NewPoisonHandler(pub, cfg.PoisonTopic)),
	); regErr != nil {
		return nil, regErr
	}

	opts := []consumer.Option{
		consumer.WithPollInterval(cfg.PollInterval),
		consumer.WithDispatcherInterval(cfg.PollInterval),
		consumer.WithRebalanceInterval(cfg.RebalanceInterval),
		consumer.WithHeartbeatInterval(cfg.HeartbeatInterval),
		// Lease leadership scopes coordination to ordering.consumer_leader_leases instead of
		// sharing the global LeaderLockKey advisory lock with Payments' daemon on the same DB.
		consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
		consumer.WithInstancesTable(persistence.InstancesTable),
		consumer.WithAssignmentsTable(persistence.AssignmentsTable),
		consumer.WithCheckpointsTable(persistence.CheckpointsTable),
		consumer.WithLeaderLeasesTable(persistence.LeaderLeasesTable),
	}
	if cfg.Observer != nil {
		opts = append(opts, consumer.WithObserver(cfg.Observer))
	}

	return consumer.New(pool, eventStore, registry, opts...), nil
}
