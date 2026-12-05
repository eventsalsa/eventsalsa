package bootstrap

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo"
	orderingpersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/persistence"
	orderingreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/reactors"
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
	paymentsreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/reactors"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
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
}

func newRelayConsumerDaemon(spec *relayDaemonSpec) (*consumer.Daemon, error) {
	if spec == nil || spec.pool == nil || spec.eventStore == nil || spec.reactor == nil || spec.poisonHandler == nil {
		return nil, errors.New("bootstrap consumers: relay daemon dependencies cannot be nil")
	}

	registry := consumer.NewRegistry()
	if regErr := registry.Add(
		spec.reactor,
		consumer.OnStreamTypes(spec.streamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(3),
		consumer.WithPoisonHandler(spec.poisonHandler),
	); regErr != nil {
		return nil, regErr
	}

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
	), nil
}

func newOrderingConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
	rec *choreo.Recorder,
) (*consumer.Daemon, error) {
	tracedPub := wrapWatermillPublisher(rec, "ordering", pub)
	relay, err := orderingreactors.NewEventRelay(tracedPub)
	if err != nil {
		return nil, err
	}
	var reactor consumer.Reactor = relay
	if rec != nil {
		reactor = trace.WrapReactor(rec, "ordering", relay, trace.WithReactorAsRelay())
	}
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          reactor,
		poisonHandler:    orderingreactors.NewPoisonHandler(tracedPub, topicPoison),
		streamType:       orderingpersistence.StreamType,
		instancesTable:   orderingpersistence.InstancesTable,
		assignmentsTable: orderingpersistence.AssignmentsTable,
		checkpointsTable: orderingpersistence.CheckpointsTable,
	})
}

func newPaymentsConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	pub message.Publisher,
	rec *choreo.Recorder,
) (*consumer.Daemon, error) {
	tracedPub := wrapWatermillPublisher(rec, "payments", pub)
	relay, err := paymentsreactors.NewEventRelay(tracedPub)
	if err != nil {
		return nil, err
	}
	var reactor consumer.Reactor = relay
	if rec != nil {
		reactor = trace.WrapReactor(rec, "payments", relay, trace.WithReactorAsRelay())
	}
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          reactor,
		poisonHandler:    paymentsreactors.NewPoisonHandler(tracedPub, topicPoison),
		streamType:       paymentspersistence.StreamType,
		instancesTable:   paymentspersistence.InstancesTable,
		assignmentsTable: paymentspersistence.AssignmentsTable,
		checkpointsTable: paymentspersistence.CheckpointsTable,
	})
}
