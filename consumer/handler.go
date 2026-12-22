package consumer

import (
	"context"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
)

// TxProjection defines the interface for transactional per-event handlers
// whose state lives in the same PostgreSQL database as the consumer
// infrastructure tables.
type TxProjection interface {
	// Name returns the unique name of this handler.
	// This name is used for checkpoint tracking and distributed assignment.
	Name() string

	// Handle processes a single event inside the daemon's checkpoint transaction.
	// Return an error to roll back the batch transaction and trigger retry/backoff.
	//
	// The tx parameter is the daemon's transaction used for checkpoint management.
	// SQL handlers use this transaction to ensure atomic updates of both their
	// state and the checkpoint, eliminating inconsistencies where state updates
	// succeed but the checkpoint update fails (or vice versa).
	// The daemon feeds settled committed events behind PostgreSQL's active
	// transaction visibility horizon (pg_snapshot_xmin) and persists composite
	// (last_transaction_id, last_position) checkpoints atomically.
	//
	// The transaction is committed by the daemon after Handle returns
	// successfully. Implementations MUST NEVER call Commit() or Rollback() on tx.
	//
	// For external or non-transactional destinations (Elasticsearch, Redis, HTTP
	// APIs, message brokers, or handlers opening their own database transactions),
	// implement DetachedProjection or DetachedBatchProjection instead so network
	// I/O does not hold a pooled connection or transaction lock open.
	//
	// Event is passed by value to enforce immutability (events are value objects).
	// Large data (Payload, Metadata byte slices) share references to their backing
	// arrays, so the actual payload/metadata data is not deep-copied.
	//
	//nolint:gocritic // hugeParam: Intentionally pass by value to enforce immutability
	Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error
}

// DetachedProjection is a handler whose destination lives outside the daemon's
// PostgreSQL transaction. The daemon applies it with no transaction held and
// persists the checkpoint afterwards in a short transaction, so slow or failing
// network I/O never holds a pooled connection or a row lock.
//
// Detached application is at-least-once: events can be applied again after a
// crash between the apply and the checkpoint write, after a serialization
// failure on the checkpoint transaction, or after an ownership change. Handlers
// must therefore be idempotent, for example by upserting a document keyed by the
// stream id with the event's StreamVersion or GlobalPosition as a monotonic
// version guard.
//
// The daemon bounds the apply with WithDetachedApplyTimeout and cancels ctx when
// the budget runs out, so handlers must return promptly once ctx is done. The
// checkpoint write afterwards has its own budget (WithCheckpointTimeout) and does
// not inherit the apply deadline.
type DetachedProjection interface {
	// Name returns the unique name of this handler.
	Name() string

	// Handle applies a single event to the external destination.
	//
	//nolint:gocritic // hugeParam: Intentionally pass by value to enforce immutability
	Handle(ctx context.Context, event store.PersistedEvent) error
}

// TxBatchProjection is a transactional handler that applies a whole batch of
// events inside the daemon's PostgreSQL transaction in one call, enabling bulk
// SQL writes (such as multi-row upserts or COPY) paired atomically with the
// checkpoint update.
type TxBatchProjection interface {
	// Name returns the unique name of this handler.
	Name() string

	// Handle applies every event in the batch. The batch contains only settled
	// events behind PostgreSQL's active transaction visibility horizon. Returning
	// an error rolls back the whole batch and the checkpoint is not advanced.
	// Implementations MUST NEVER call Commit() or Rollback() on tx.
	Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error
}

// DetachedBatchProjection is a detached handler that applies a whole batch in
// one call (for example Elasticsearch or Typesense bulk imports). The same
// at-least-once, idempotency, and context-cancellation requirements apply.
type DetachedBatchProjection interface {
	// Name returns the unique name of this handler.
	Name() string

	// Handle applies every event in the batch to the external destination. The
	// batch contains only settled events behind PostgreSQL's active transaction
	// visibility horizon. It must honor ctx and return when ctx is done.
	Handle(ctx context.Context, events []store.PersistedEvent) error
}

// Reactor is a transaction-free handler that reacts asynchronously to settled
// events to trigger side effects (webhooks, notifications, external dispatches)
// or internal follow-up commands.
//
// By default, a Reactor starts at the event store's settled head
// (WithStartFromHead) when no checkpoint row exists yet, so deploying a new
// side-effecting Reactor against an existing production database skips prior
// settled history instead of replaying historical emails, webhooks, or commands.
// On an empty store, initialization still seeds (0, 0). Once a checkpoint row
// exists, restarts and rebalances resume from that saved checkpoint.
//
// WARNING: If historical replay is intentionally required (for example,
// idempotent workflow catch-up or rolling deployments where producers may emit
// events before new consumer pods finish WaitReady), pass
// WithStartFromBeginning or WithStartFromCursor explicitly, and always await
// Daemon.WaitReady before seeding live traffic in tests or greenfield startups.
//
// Unlike read-model projections, reactors are not safe to truncate and replay
// indiscriminately from position 0 unless downstream actions are idempotent. When a
// mid-batch failure occurs on a Reactor, previously succeeded events in that batch
// commit their checkpoint prefix before the failing event is retried or handed to
// a poison handler in isolation.
//
// Delivery across crashes between React returning nil and checkpoint persistence
// remains at-least-once; downstream handlers should still enforce idempotency.
type Reactor interface {
	// Name returns the unique name of this reactor for checkpointing and assignment.
	Name() string

	// React processes a single settled event outside any daemon transaction.
	//
	// The daemon bounds React with WithDetachedApplyTimeout and cancels ctx when
	// the budget runs out, so implementations must return promptly once ctx is
	// done. Implementations opening their own PostgreSQL transactions (for example
	// via a downstream command bus) run safely without holding daemon locks.
	//
	//nolint:gocritic // hugeParam: intentionally pass by value to enforce immutability
	React(ctx context.Context, event store.PersistedEvent) error
}

// TxReactor is a transactional reactive handler whose local PostgreSQL writes
// (such as command outbox rows or policy state) commit atomically with the
// daemon's checkpoint update.
//
// Like Reactor, TxReactor defaults to WithStartFromHead when no checkpoint row
// exists yet so deploying a new policy against an existing database skips prior
// settled history (empty stores still seed (0, 0)). Pass WithStartFromBeginning
// or WithStartFromCursor explicitly when historical replay is desired.
//
// Unlike Reactor, React runs inside the daemon's transaction: implementations
// MUST NEVER call Commit/Rollback on tx, perform network/HTTP I/O, or dispatch
// directly to a command bus inside React. Returning an error rolls back the
// entire batch and leaves the checkpoint unchanged.
type TxReactor interface {
	// Name returns the unique name of this reactor for checkpointing and assignment.
	Name() string

	// React processes a single settled event inside the daemon's checkpoint transaction.
	//
	//nolint:gocritic // hugeParam: intentionally pass by value to enforce immutability
	React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error
}
