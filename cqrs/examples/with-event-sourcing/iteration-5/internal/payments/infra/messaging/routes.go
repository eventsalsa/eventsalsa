package messaging

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/subscribers"
	storepostgres "eventsalsa.dev/store/postgres"
)

// RelayConfig configures Payments' schema-isolated consumer.Daemon relay.
type RelayConfig struct {
	Observer          consumer.Observer
	PoisonTopic       string
	PollInterval      time.Duration
	RebalanceInterval time.Duration
	HeartbeatInterval time.Duration
}

// RegisterRoutes attaches Payments' typed Watermill subscriber onto router.
func RegisterRoutes(router *message.Router, sub message.Subscriber, bus *command.Bus) error {
	if router == nil || sub == nil || bus == nil {
		return errors.New("payments messaging: router dependencies cannot be nil")
	}

	orderSub, err := subscribers.NewOrderPlacedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}

	router.AddConsumerHandler(
		"payments_order_placed",
		orderingevents.OrderPlacedTopic,
		sub,
		orderSub,
	)
	return nil
}

// NewRelayDaemon builds Payments' consumer.Daemon tailing payments.events via Lease leadership.
func NewRelayDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
	cfg RelayConfig,
) (*consumer.Daemon, error) {
	if pool == nil || eventStore == nil || pub == nil {
		return nil, errors.New("payments messaging: relay dependencies cannot be nil")
	}
	if cfg.PoisonTopic == "" {
		return nil, errors.New("payments messaging: poison topic cannot be empty")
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
		// Lease leadership scopes coordination to payments.consumer_leader_leases instead of
		// sharing the global LeaderLockKey advisory lock with Ordering's daemon on the same DB.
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
