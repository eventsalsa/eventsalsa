package reactors

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	storepostgres "eventsalsa.dev/store/postgres"
)

// RelayConfig configures Ordering's schema-isolated consumer.Daemon relay.
type RelayConfig struct {
	Observer          consumer.Observer
	PoisonTopic       string
	PollInterval      time.Duration
	RebalanceInterval time.Duration
	HeartbeatInterval time.Duration
}

// NewRelayDaemon builds Ordering's consumer.Daemon tailing ordering.events via Advisory leadership.
func NewRelayDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
	cfg RelayConfig,
) (*consumer.Daemon, error) {
	if pool == nil || eventStore == nil || pub == nil {
		return nil, errors.New("ordering reactors: relay dependencies cannot be nil")
	}
	if cfg.PoisonTopic == "" {
		return nil, errors.New("ordering reactors: poison topic cannot be empty")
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
		// Advisory leadership automatically derives a schema-scoped lock key from
		// ordering.consumer_* tables so Ordering and Payments coordinate independently.
		consumer.WithLeaderStrategy(consumer.LeaderStrategyAdvisory),
		consumer.WithInstancesTable(persistence.InstancesTable),
		consumer.WithAssignmentsTable(persistence.AssignmentsTable),
		consumer.WithCheckpointsTable(persistence.CheckpointsTable),
	}
	if cfg.Observer != nil {
		opts = append(opts, consumer.WithObserver(cfg.Observer))
	}

	return consumer.New(pool, eventStore, registry, opts...), nil
}
