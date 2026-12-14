package bootstrap

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	orderingpersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/persistence"
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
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
	eventTypes       []string
}

func newRelayConsumerDaemon(spec *relayDaemonSpec) (*consumer.Daemon, error) {
	if spec == nil || spec.pool == nil || spec.eventStore == nil || spec.reactor == nil || spec.poisonHandler == nil {
		return nil, errors.New("bootstrap consumers: relay daemon dependencies cannot be nil")
	}

	opts := []consumer.RegistrationOption{
		consumer.OnStreamTypes(spec.streamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(3),
		consumer.WithPoisonHandler(spec.poisonHandler),
	}
	if len(spec.eventTypes) > 0 {
		opts = append(opts, consumer.OnEventTypes(spec.eventTypes...))
	}

	registry := consumer.NewRegistry()
	if regErr := registry.Add(spec.reactor, opts...); regErr != nil {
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

// NewOrderingConsumerDaemon constructs the ordering stream relay daemon for reactor and poisonHandler.
func NewOrderingConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	reactor consumer.Reactor,
	poisonHandler consumer.PoisonHandler,
) (*consumer.Daemon, error) {
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          reactor,
		poisonHandler:    poisonHandler,
		streamType:       orderingpersistence.StreamType,
		eventTypes:       []string{"OrderPlaced", "OrderConfirmed", "OrderCanceled", "FulfillmentRequested"},
		instancesTable:   orderingpersistence.InstancesTable,
		assignmentsTable: orderingpersistence.AssignmentsTable,
		checkpointsTable: orderingpersistence.CheckpointsTable,
	})
}

// NewPaymentsConsumerDaemon constructs the payments stream relay daemon for reactor and poisonHandler.
func NewPaymentsConsumerDaemon(
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	reactor consumer.Reactor,
	poisonHandler consumer.PoisonHandler,
) (*consumer.Daemon, error) {
	return newRelayConsumerDaemon(&relayDaemonSpec{
		pool:             pool,
		eventStore:       eventStore,
		reactor:          reactor,
		poisonHandler:    poisonHandler,
		streamType:       paymentspersistence.StreamType,
		eventTypes:       []string{"PaymentCaptured", "PaymentDeclined"},
		instancesTable:   paymentspersistence.InstancesTable,
		assignmentsTable: paymentspersistence.AssignmentsTable,
		checkpointsTable: paymentspersistence.CheckpointsTable,
	})
}
