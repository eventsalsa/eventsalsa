# PostgreSQL Roles, `SET LOCAL ROLE`, and Multi-BC Worker Reference

## 1. Out-of-Band `LOGIN` Roles & Zero-Credential Schema Bootstrap

Keep cluster-level `LOGIN` role authentication completely out of version-controlled SQL migrations.

### 1a. Out-of-Band `LOGIN` Role Provisioning (Never in SQL Migrations)

Provision `LOGIN` roles (`app_migrator`, `app_rw`, `app_ro`, `<bc>_worker`) outside SQL migrations via your platform's authentication and provisioning layer: IAM/Workload Identity, mTLS client certificates, a Kubernetes database operator (for example CloudNativePG), Terraform/Vault, or a local-dev shell init script. Never add `PASSWORD` clauses or credentials to `.sql` migration files.

```sql
-- Role definitions with zero inline passwords (authentication managed out-of-band).
CREATE ROLE app_migrator    LOGIN;
CREATE ROLE app_rw          LOGIN NOINHERIT;
CREATE ROLE app_ro          LOGIN NOINHERIT;
CREATE ROLE ordering_worker LOGIN INHERIT;
```

For local development only, inject SCRAM passwords from environment variables via a `psql` heredoc (never use `-c`, which does not perform `psql` `:'var'` interpolation, and never write passwords into `.sql` migration files):

```bash
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" -v pw="$APP_RW_PASSWORD" <<'SQL'
ALTER ROLE app_rw PASSWORD :'pw';
SQL
```

Repeat the same out-of-band command for `app_migrator`, `app_ro`, and each `<bc>_worker` role during local container initialization.

### 1b. Zero-Credential Schema, `NOLOGIN` Functional Roles, & Default Privileges

Run migrations exclusively as `app_migrator` in a dedicated migration job or deployment step—keep `app_migrator` credentials out of runtime API/worker containers even when shipping a unified server binary (never auto-migrate on web-server boot). Define each bounded context's schema, `NOLOGIN` roles, and privilege DDL in its first migration under `<bc>/infra/migrations` rather than Docker-init-only scripts so environments outside Docker `initdb` stay portable.

```sql
-- 1. Lock down the default public schema.
REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- 2. Per-BC schema owned by app_migrator (repeat per bounded context, e.g. ordering, payments).
CREATE SCHEMA IF NOT EXISTS ordering AUTHORIZATION app_migrator;
REVOKE ALL ON SCHEMA ordering FROM PUBLIC;

-- 3. Per-BC schema-scoped NOLOGIN roles.
CREATE ROLE ordering_rw NOLOGIN;
CREATE ROLE ordering_ro NOLOGIN;

GRANT USAGE ON SCHEMA ordering TO ordering_rw, ordering_ro;

-- NOINHERIT on app_rw/app_ro blocks implicit privileges while permitting SET LOCAL ROLE.
GRANT ordering_rw TO app_rw;
GRANT ordering_ro TO app_ro;

-- 4. Default privileges for objects subsequently created by app_migrator in ordering.
--    (If tables or sequences already exist, also GRANT ... ON ALL TABLES / SEQUENCES IN SCHEMA ordering.)
ALTER DEFAULT PRIVILEGES FOR ROLE app_migrator IN SCHEMA ordering
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ordering_rw;
ALTER DEFAULT PRIVILEGES FOR ROLE app_migrator IN SCHEMA ordering
    GRANT USAGE, SELECT ON SEQUENCES TO ordering_rw;
ALTER DEFAULT PRIVILEGES FOR ROLE app_migrator IN SCHEMA ordering
    GRANT SELECT ON TABLES TO ordering_ro;

-- 5. Dedicated worker membership: ordering_worker inherits ordering_rw only —
--    safe behind PgBouncer transaction pooling without SET LOCAL ROLE.
GRANT ordering_rw TO ordering_worker;

-- 6. Optional: grant minimal explicit table rights on infrastructure.* ONLY for
--    genuinely cross-BC shared tables (colocate per-BC consumer_*, encryption_keys,
--    dlq_*, and outbox tables inside ordering.* by default).
-- GRANT USAGE ON SCHEMA infrastructure TO ordering_rw;
-- GRANT SELECT ON infrastructure.shared_reference TO ordering_rw;
```

## 2. `RoleScopedPool` `TxBeginner` Wrapper

Wrap the shared `app_rw` or `app_ro` `*pgxpool.Pool` once per bounded context so every transaction executes `SET LOCAL ROLE <bc_rw|bc_ro>` immediately after `BeginTx`. `SET LOCAL ROLE` reverts automatically on commit or rollback, making it safe behind PgBouncer transaction pooling.

```go
package schemaiso

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
)

const defaultRollbackTimeout = 5 * time.Second

var (
	// ErrNilDB indicates NewRoleScopedPool received a nil TxBeginner.
	ErrNilDB = errors.New("schema isolation: db must not be nil")
	// ErrEmptyRole indicates NewRoleScopedPool received an empty role name.
	ErrEmptyRole = errors.New("schema isolation: role must not be empty")
)

// RoleScopedPool wraps a TxBeginner so every transaction begins with SET LOCAL ROLE <role>.
type RoleScopedPool struct {
	db              cqrspostgres.TxBeginner
	role            string
	setRoleSQL      string
	rollbackTimeout time.Duration
}

var _ cqrspostgres.TxBeginner = (*RoleScopedPool)(nil)

// NewRoleScopedPool validates db and role and returns a RoleScopedPool.
func NewRoleScopedPool(db cqrspostgres.TxBeginner, role string) (*RoleScopedPool, error) {
	if isNilValue(db) {
		return nil, ErrNilDB
	}
	trimmed := strings.TrimSpace(role)
	if trimmed == "" {
		return nil, ErrEmptyRole
	}
	return &RoleScopedPool{
		db:              db,
		role:            trimmed,
		setRoleSQL:      "SET LOCAL ROLE " + pgx.Identifier{trimmed}.Sanitize(),
		rollbackTimeout: defaultRollbackTimeout,
	}, nil
}

// BeginTx starts a transaction on the underlying pool and immediately scopes it with SET LOCAL ROLE.
// If SET LOCAL ROLE fails, the transaction is rolled back using a detached short timeout.
//
//nolint:gocritic // hugeParam: matches cqrspostgres.TxBeginner signature
func (p *RoleScopedPool) BeginTx(ctx context.Context, txOpts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := p.db.BeginTx(ctx, txOpts)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, p.setRoleSQL); err != nil {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.rollbackTimeout)
		defer cancel()
		setErr := fmt.Errorf("set local role %q: %w", p.role, err)
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return nil, errors.Join(setErr, fmt.Errorf("rollback after set local role failure: %w", rbErr))
		}
		return nil, setErr
	}
	return tx, nil
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
```

### Wiring with `cqrspostgres`

Use `rwPool` (`app_rw` wrapped with `<bc>_rw`) for commands, `NewEventRepository`, and `NewSnapshotAdapter`, and `roPool` (`app_ro` wrapped with `<bc>_ro`) for query handlers via `InReadTx`. Note that `EventRepository.Load` and `SnapshotAdapter`'s read phase execute `InReadTx` (`pgx.ReadOnly`) against their configured `DB` (`rwPool`), while standalone query handlers isolate reads directly on `roPool`.

```go
package orderingwiring

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/snapshot"
	snappostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"

	"example.com/app/internal/shared/schemaiso"
)

func wireOrdering[S any, E any](
	ctx context.Context,
	appRW *pgxpool.Pool,
	appRO *pgxpool.Pool,
	decider persistence.Decider[S, E],
	codec cqrspostgres.EventCodec[E],
) (persistence.Adapter[S, E], *cqrspostgres.EventRepository[E], error) {
	rwDB, err := schemaiso.NewRoleScopedPool(appRW, "ordering_rw")
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}
	roDB, err := schemaiso.NewRoleScopedPool(appRO, "ordering_ro")
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}

	eventStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable("ordering.events"),
		storepostgres.WithStreamHeadsTable("ordering.stream_heads"),
	))
	snapStore, err := snappostgres.NewStore(snappostgres.NewStoreConfig(
		snappostgres.WithSnapshotsTable("ordering.snapshots"),
	))
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}
	policy, err := snapshot.EveryNEvents(100)
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}

	evCfg := cqrspostgres.EventRepositoryConfig[E]{
		DB:         rwDB,
		EventStore: eventStore,
		StreamType: "Order",
		Codec:      codec,
	}
	repo, err := cqrspostgres.NewEventRepository[E](evCfg)
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}
	adapter, err := cqrspostgres.NewSnapshotAdapter[S, E](cqrspostgres.SnapshotAdapterConfig[S, E]{
		Decider:         decider,
		EventRepository: evCfg,
		Snapshot: cqrspostgres.SnapshotConfig[S]{
			Store:         snapStore,
			Codec:         snapshot.JSON[S](),
			Policy:        policy,
			SchemaVersion: 1,
		},
	})
	if err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}

	// Explicit transaction scoping for write adapters and read-model queries:
	if err := cqrspostgres.InTx(ctx, rwDB, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT 1")
		return err
	}); err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}
	if err := cqrspostgres.InReadTx(ctx, roDB, func(ctx context.Context, tx pgx.Tx) error {
		var ok int
		return tx.QueryRow(ctx, "SELECT 1").Scan(&ok)
	}); err != nil {
		return persistence.Adapter[S, E]{}, nil, err
	}

	return adapter, repo, nil
}
```

## 3. Multi-BC `<bc>_worker` Daemon Supervision

`consumer.New` requires a `consumer.PgxPool` (which includes `Acquire`, `Exec`, `Query`, and `QueryRow`), so give each bounded context's daemon its own `*pgxpool.Pool` authenticated as `<bc>_worker` (inheriting `<bc>_rw` only) instead of sharing `app_rw`. Use `LeaderStrategyLease` and `DispatcherStrategyPoll` (without `LISTEN/NOTIFY` options) so daemons stay safe behind PgBouncer transaction pooling.

Pattern matches `consumer/examples/multidaemon/main.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

type WorkerConfig struct {
	Schema      string
	DSN         string
	HandlerName string
	EventType   string
}

type noopProjection struct {
	name string
}

func (p *noopProjection) Name() string { return p.name }

func (p *noopProjection) Handle(_ context.Context, _ pgx.Tx, _ store.PersistedEvent) error { //nolint:gocritic // hugeParam: matches consumer.TxProjection signature
	return nil
}

func newWorkerDaemon(ctx context.Context, cfg WorkerConfig) (*pgxpool.Pool, *consumer.Daemon, error) {
	pool, err := pgxpool.New(ctx, cfg.DSN)
	if err != nil {
		return nil, nil, fmt.Errorf("connect %s worker pool: %w", cfg.Schema, err)
	}

	eventStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
		storepostgres.WithEventsTable(cfg.Schema+".events"),
		storepostgres.WithStreamHeadsTable(cfg.Schema+".stream_heads"),
	))

	registry := consumer.NewRegistry()
	if err := registry.AddTxProjection(
		&noopProjection{name: cfg.HandlerName},
		consumer.OnEventTypes(cfg.EventType),
		consumer.WithStartFromBeginning(),
	); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("register %s projection: %w", cfg.HandlerName, err)
	}

	daemon, err := consumer.New(
		pool,
		eventStore,
		registry,
		// PgBouncer transaction-pooling safe: avoid advisory locks and LISTEN/NOTIFY.
		consumer.WithDispatcherStrategy(consumer.DispatcherStrategyPoll),
		consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
		consumer.WithInstancesTable(cfg.Schema+".consumer_instances"),
		consumer.WithAssignmentsTable(cfg.Schema+".consumer_assignments"),
		consumer.WithCheckpointsTable(cfg.Schema+".consumer_checkpoints"),
		consumer.WithLeaderLeasesTable(cfg.Schema+".consumer_leader_leases"),
		consumer.WithBatchSize(50),
		consumer.WithPollInterval(2*time.Second),
		consumer.WithMaxPollInterval(5*time.Second),
		consumer.WithHeartbeatInterval(250*time.Millisecond),
		consumer.WithHeartbeatTimeout(5*time.Second),
		consumer.WithRebalanceInterval(100*time.Millisecond),
		consumer.WithShutdownTimeout(5*time.Second),
	)
	if err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("construct %s daemon: %w", cfg.Schema, err)
	}
	return pool, daemon, nil
}

func waitForGroup(stop context.CancelFunc, g *errgroup.Group) {
	stop()
	if waitErr := g.Wait(); waitErr != nil && !errors.Is(waitErr, context.Canceled) {
		slog.Error("daemon shutdown error", "error", waitErr)
	}
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	configs := []WorkerConfig{
		{
			Schema:      "ordering",
			DSN:         os.Getenv("ORDERING_WORKER_DATABASE_URL"),
			HandlerName: "ordering_summary",
			EventType:   "OrderPlaced",
		},
		{
			Schema:      "payments",
			DSN:         os.Getenv("PAYMENTS_WORKER_DATABASE_URL"),
			HandlerName: "payments_summary",
			EventType:   "PaymentCaptured",
		},
	}

	pools := make([]*pgxpool.Pool, 0, len(configs))
	defer func() {
		for _, pool := range pools {
			pool.Close()
		}
	}()

	daemons := make([]*consumer.Daemon, 0, len(configs))
	for _, cfg := range configs {
		// In production, load and validate worker DSNs via eventsalsa-runtime-config.
		if strings.TrimSpace(cfg.DSN) == "" {
			slog.Error("missing worker database DSN", "schema", cfg.Schema)
			return 1
		}
		pool, daemon, err := newWorkerDaemon(ctx, cfg)
		if err != nil {
			slog.Error("init worker failed", "schema", cfg.Schema, "error", err)
			return 1
		}
		pools = append(pools, pool)
		daemons = append(daemons, daemon)
	}

	g, gCtx := errgroup.WithContext(ctx)
	for _, d := range daemons {
		g.Go(func() error {
			return d.Start(gCtx)
		})
	}

	readyCtx, cancelReady := context.WithTimeout(gCtx, 10*time.Second)
	defer cancelReady()
	for _, d := range daemons {
		if err := d.WaitReady(readyCtx); err != nil {
			slog.Error("daemon failed readiness", "error", err)
			waitForGroup(stop, g)
			return 1
		}
	}

	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("multi-daemon worker exited with error", "error", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run())
}
```
