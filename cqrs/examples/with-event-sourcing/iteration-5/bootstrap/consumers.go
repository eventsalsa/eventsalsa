package bootstrap

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	orderingpersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	orderingreactors "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/reactors"
	paymentspersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	paymentsreactors "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/reactors"
	storepostgres "eventsalsa.dev/store/postgres"
)

type relayDaemonSpec struct {
	pool             *pgxpool.Pool
	eventStore       *storepostgres.Store
	reactor          consumer.Reactor
	poisonHandler    consumer.PoisonHandler
	streamType       string
	instancesTable   string
	assignmentsTable string
	checkpointsTable string
	eventTypes       []string
}

func newRelayConsumerDaemon(spec *relayDaemonSpec) (*consumer.Daemon, error) {
	if spec == nil || spec.pool == nil || spec.eventStore == nil || spec.reactor == nil || spec.poisonHandler == nil {
		return nil, errors.New("bootstrap consumers: relay daemon dependencies cannot be nil")
	}

	registry := consumer.NewRegistry()
	opts := []consumer.RegistrationOption{
		consumer.OnStreamTypes(spec.streamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(3),
		consumer.WithPoisonHandler(spec.poisonHandler),
	}
	if len(spec.eventTypes) > 0 {
		opts = append(opts, consumer.OnEventTypes(spec.eventTypes...))
	}
	if regErr := registry.Add(spec.reactor, opts...); regErr != nil {
		return nil, regErr
	}

	// Advisory leadership automatically derives a schema-scoped lock key from
	// each bounded context's consumer_* tables so modules coordinate independently.
	return consumer.New(
		spec.pool,
		spec.eventStore,
		registry,
		consumer.WithPollInterval(25*time.Millisecond),
		consumer.WithDispatcherInterval(25*time.Millisecond),
		consumer.WithRebalanceInterval(50*time.Millisecond),
		consumer.WithHeartbeatInterval(500*time.Millisecond),
		consumer.WithLeaderStrategy(consumer.LeaderStrategyAdvisory),
		consumer.WithInstancesTable(spec.instancesTable),
		consumer.WithAssignmentsTable(spec.assignmentsTable),
		consumer.WithCheckpointsTable(spec.checkpointsTable),
	)
}

func newOrderingConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
) (*consumer.Daemon, error) {
	relay, err := orderingreactors.NewEventRelay(pub)
	if err != nil {
		return nil, err
	}
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          relay,
		poisonHandler:    orderingreactors.NewPoisonHandler(pub, topicPoison),
		streamType:       orderingpersistence.StreamType,
		eventTypes:       []string{"OrderPlaced", "OrderConfirmed", "OrderCanceled", "FulfillmentRequested"},
		instancesTable:   orderingpersistence.InstancesTable,
		assignmentsTable: orderingpersistence.AssignmentsTable,
		checkpointsTable: orderingpersistence.CheckpointsTable,
	})
}

func newPaymentsConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
) (*consumer.Daemon, error) {
	relay, err := paymentsreactors.NewEventRelay(pub)
	if err != nil {
		return nil, err
	}
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          relay,
		poisonHandler:    paymentsreactors.NewPoisonHandler(pub, topicPoison),
		streamType:       paymentspersistence.StreamType,
		eventTypes:       []string{"PaymentCaptured", "PaymentDeclined"},
		instancesTable:   paymentspersistence.InstancesTable,
		assignmentsTable: paymentspersistence.AssignmentsTable,
		checkpointsTable: paymentspersistence.CheckpointsTable,
	})
}
