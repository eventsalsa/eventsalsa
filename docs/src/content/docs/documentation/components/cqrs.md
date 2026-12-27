---
title: CQRS Core
description: Separate write commands from read queries in Go with eventsalsa.dev/cqrs.
---

`eventsalsa.dev/cqrs` provides lightweight, transport- and database-free building blocks for Command and Query Responsibility Segregation (CQRS) in Go.

It gives your application explicit contracts for write commands and read queries without coupling your code to any SQL driver, ORM, event store, projection daemon, or HTTP framework. Only the Go standard library is required, so `eventsalsa.dev/cqrs` fits naturally in relational CRUD applications as well as event-sourced systems.

## What is CQRS?

CQRS is an architectural pattern that splits **domain logic that moves the system forward** (commands) from **UI and reporting read operations** (queries).

In a traditional CRUD model, one set of entities and repositories handles both jobs: enforcing invariants safely during state transitions while assembling joined, filtered views for screens and APIs. As an application grows, read optimizations leak into domain entities and write constraints complicate queries.

Splitting commands from queries improves modifiability and performance, among other quality attributes:

- **Modifiability:** Write handlers stay focused on business rules and state transitions, while read handlers adapt to screen layouts, filters, pagination, and response DTOs without risking regressions in domain invariants.
- **Performance:** Read paths skip domain entity hydration, ORMs, and write locks. Queries can issue tailored SQL joins or read precomputed views independently of how write state is validated and stored.

:::note
**CQRS vs. Event Sourcing**

Although CQRS and Event Sourcing are frequently bundled together, neither requires the other; both can be implemented independently.

However, Event Sourcing paves a natural path toward CQRS. An append-only event store is designed for recording facts and reloading single streams during writes, not for serving general queries such as filtering, search, or multi-record UI views. Because event-sourced systems maintain dedicated read models (projections) for queries, write and read paths separate naturally.
:::

### Flavors of CQRS

#### 1. CQRS without Event Sourcing

Write handlers validate business rules and update application tables inside database transactions; read handlers execute tailored SQL queries or view lookups directly against the database without introducing event streams or eventual consistency.

<div class="diagram-light">

![CQRS without Event Sourcing schematic showing separate command and query paths sharing the application database](../../../../assets/diagrams/cqrs-simple.jpg)

</div>

<div class="diagram-dark">

![CQRS without Event Sourcing schematic showing separate command and query paths sharing the application database](../../../../assets/diagrams/cqrs-simple-dark.jpg)

</div>

#### 2. CQRS with Event Sourcing

When an application stores domain history as immutable facts instead of updating rows in place, commands append events to an event store while projections populate query-friendly read tables. See [CQRS with Event Sourcing in eventsalsa](#cqrs-with-event-sourcing-in-eventsalsa) for how the components connect.

<div class="diagram-light">

![CQRS with Event Sourcing architecture schematic combining cqrs/command, eventsalsa.dev/store, projections, and cqrs/query](../../../../assets/diagrams/cqrs-event-sourcing.jpg)

</div>

<div class="diagram-dark">

![CQRS with Event Sourcing architecture schematic combining cqrs/command, eventsalsa.dev/store, projections, and cqrs/query](../../../../assets/diagrams/cqrs-event-sourcing-dark.jpg)

</div>

:::note
**Common misconception: invoking queries inside write workflows**

Developers often start by invoking read-side queries inside command handlers or application business flows. In CQRS, queries are best kept lightweight, dumb, side-effect-free, and focused on servicing UIs, API responses, and reports.

Calling read queries from write flows re-couples UI presentation assumptions (formatting, filtering, caching, pagination) back to business rules. When read models update asynchronously, commands decide invariants against stale data rather than authoritative transactional state. Inside a command handler, load the authoritative state directly from your write-side repository or event stream.
:::

## Package layout

| Package | Responsibility |
| --- | --- |
| `eventsalsa.dev/cqrs` | Shared types, context helpers, and common sentinel errors |
| `eventsalsa.dev/cqrs/command` | Write-side command handling, routing, middlewares, and failure policies |
| `eventsalsa.dev/cqrs/query` | Read-side query handling, typed execution, routing, and middlewares |
| `eventsalsa.dev/cqrs/messaging` | Canonical transport metadata typology, `Envelope` mapping/validation, and topic-independent `BuildAAD` |

## Installation

Add `eventsalsa.dev/cqrs` to your Go module (`Go 1.27.4+` required):

```bash
go get eventsalsa.dev/cqrs
```

No database migrations or background workers are needed for this module. For complete runnable programs with and without Event Sourcing, browse [`cqrs/examples`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples).

## The write side

Consider an order checkout service. When a customer submits an order, the service needs to verify the order total is valid, enforce domain rules, and save the new order in your database. In CQRS, that intent to change application state is modeled as a **command** (`eventsalsa.dev/cqrs/command`). Because commands mutate state rather than render screens, write handlers return only `error`.

Start by defining the customer's intent as a plain Go struct carrying only the inputs needed to validate rules and make the change:

```go
type PlaceOrder struct {
	OrderID    string
	CustomerID string
	TotalCents int64
}
```

Rather than placing business rules inside an HTTP controller or queue consumer, put validation and persistence inside a command handler so every caller goes through the exact same domain boundary. Define a struct holding your dependencies with a `Handle` method implementing `command.Handler[PlaceOrder]` (or pass `command.Func[PlaceOrder]` for standalone functions):

```go
var errInvalidTotal = errors.New("order total must be positive")

type PlaceOrderHandler struct {
	orders OrderRepository
}

func (h *PlaceOrderHandler) Handle(ctx context.Context, cmd PlaceOrder) error {
	if cmd.TotalCents <= 0 {
		return errInvalidTotal
	}
	return h.orders.SaveNew(ctx, cmd.OrderID, cmd.CustomerID, cmd.TotalCents)
}
```

At application startup, create a `command.Bus` and register each command handler once. One bus acts as the central entry point where cross-cutting concerns (database transactions, logging, retries, and rejection rules) apply uniformly across all commands:

```go
bus, err := command.NewBus()
if err != nil {
	return err
}

if regErr := command.Register(bus, &PlaceOrderHandler{orders: orders}); regErr != nil {
	return regErr
}
```

Inside your HTTP handler, CLI command, or worker, decode the request into `PlaceOrder` and call `bus.Dispatch`. The bus finds the matching handler, runs any configured middlewares around it, executes `Handle`, and applies the configured dispatch policy to any returned error:

```go
mux.HandleFunc("POST /orders", func(w http.ResponseWriter, r *http.Request) {
	err := bus.Dispatch(r.Context(), PlaceOrder{
		OrderID:    "ord-100",
		CustomerID: "cust-42",
		TotalCents: 14900,
	})
	if err != nil {
		http.Error(w, "command dispatch failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
})
```

If an endpoint prefers receiving an explicit typed dependency instead of routing through a shared bus, decorate a single handler directly at startup with `placeOrder, err := command.Wrap(&PlaceOrderHandler{orders: orders}, mw...)` and invoke `placeOrder.Handle(r.Context(), cmd)` directly.

### Command bus middlewares

Middlewares wrap command execution to add cross-cutting behavior such as database transactions, logging, tracing, or retries. You can attach middlewares:

- Globally across a bus via `command.WithMiddleware(mw1, mw2)`
- Per command route via `command.Register(bus, handler, routeMW...)`
- Around a standalone handler via `command.Wrap(handler, mw...)`
- Combined into a reusable middleware via `command.Chain(mw1, mw2)` (returning `(command.Middleware, error)`)

Middlewares execute **outermost-first** in the order listed (`nil` entries fail with `cqrs.ErrNilMiddleware`): the first middleware listed runs first before the handler and inspects returned errors last.

Custom middlewares implement `command.Middleware` (`func(next command.UntypedFunc) command.UntypedFunc`). For example, here is a middleware wrapping every command inside a SQL transaction:

```go
func withTransaction(db *sql.DB) command.Middleware {
	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()

			if err := next(contextWithTx(ctx, tx), cmd); err != nil {
				return err
			}
			return tx.Commit()
		}
	}
}
```

Four write middlewares are included in `cqrs/command`:

- **`command.ObservabilityMiddleware(opts...)`**: Returns `(command.Middleware, error)`, rejecting `nil` options (`cqrs.ErrNilOption`) and `nil` ID generators (`cqrs.ErrNilIDGenerator`). Generates a `CommandID` per dispatch and propagates `TraceID` and `CausationID` on `ctx`, returning `cqrs.ErrEmptyID` if the generator yields an empty or whitespace-only ID (see [Observability](#observability)).
- **`command.DisallowNestedCommandMiddleware()`**: Optional guard enforcing single-command write boundaries at runtime. If a command handler dispatches another command onto a guarded bus or wrapped handler using its `ctx`, execution fails fast with `command.ErrNestedCommand`.
- **`command.ErrorClassifierMiddleware(fn)`**: Returns `(command.Middleware, error)`, rejecting a `nil` callback with `command.ErrNilErrorClassifier`. Runs `fn(err)` on non-nil errors returned by inner middlewares and handlers (returning `err` unchanged if `fn` returns `nil`), leaving `nil` outcomes untouched.
- **`command.RetryMiddleware(cfg)`**: Validates `cfg` (via `cfg.Validate()`) and returns `(command.Middleware, error)`, rejecting invalid configs with `command.ErrInvalidRetryConfig` (`RetryIf == nil`, `MaxAttempts <= 1`, negative backoff bounds, or effective `BaseBackoff > MaxBackoff` after defaults). Retries transient errors matching `RetryConfig.RetryIf` using full-jitter exponential backoff up to `MaxAttempts`. Sleep delays are sampled uniformly from `[0, min(BaseBackoff * 2^(attempt-1), MaxBackoff)]`, defaulting `MaxBackoff` to `250ms` and `BaseBackoff` to `min(10ms, MaxBackoff)` when zero. Context cancellation aborts before each attempt and during backoff sleeps.

```go
obsMW, err := command.ObservabilityMiddleware()
if err != nil {
	return err
}
classifyMW, err := command.ErrorClassifierMiddleware(classify)
if err != nil {
	return err
}
retryMW, err := command.RetryMiddleware(command.RetryConfig{
	MaxAttempts: 3,
	BaseBackoff: 10 * time.Millisecond,
	MaxBackoff:  250 * time.Millisecond,
	RetryIf: func(err error) bool {
		return errors.Is(err, errOptimisticConcurrency)
	},
})
if err != nil {
	return err
}
bus, err := command.NewBus(
	command.WithMiddleware(
		obsMW,
		command.DisallowNestedCommandMiddleware(),
		classifyMW,
		retryMW,
		withTransaction(db),
	),
)
```

Use the standard middleware order `ObservabilityMiddleware -> DisallowNestedCommandMiddleware -> [trace.CommandMiddleware] -> ErrorClassifierMiddleware(classify) -> RetryMiddleware(retryIf)` (with transaction middlewares inside `RetryMiddleware`): retry attempts share one `CommandID`, blocked nested calls retain trace identifiers without opening transactions or triggering retries, transient errors matched by `RetryIf` retry before final classification, and outer observers (including `trace.CommandMiddleware`), `WithOnRejected`, and `WithStrictOpaqueDispatch` receive classified rejections.

### Failure boundaries

`command.Bus` separates errors by caller and operational responsibility:

- **Pre-dispatch errors** (`cqrs.ErrNilBus`, `command.ErrNilCommand`, `cqrs.ErrNoHandler`, or an already-canceled `ctx.Err()`) always return immediately before lookup or middlewares run.
- **Domain rejections** are expected business-rule refusals (such as `"insufficient balance"` or `"order already canceled"`). Mark them inline with `command.Reject(err)` or centrally using `command.ErrorClassifierMiddleware(fn)` (inside `ObservabilityMiddleware` and `DisallowNestedCommandMiddleware`, outside `RetryMiddleware`). Inspect marked errors using `command.IsRejected(err)`.
- **Infrastructure faults** (database outages, timeouts, network errors) remain unmarked so retries, alerts, and HTTP `500` handling trigger as expected.

```go
obsMW, err := command.ObservabilityMiddleware()
if err != nil {
	return err
}
classifyMW, err := command.ErrorClassifierMiddleware(func(err error) error {
	if errors.Is(err, errInvalidTotal) {
		return command.Reject(err)
	}
	return err
})
if err != nil {
	return err
}
bus, err := command.NewBus(
	command.WithMiddleware(obsMW, classifyMW),
	command.WithOnRejected(func(ctx context.Context, rejected any, err error) {
		slog.WarnContext(ctx, "command rejected",
			"trace_id", cqrs.TraceIDFromContext(ctx),
			"command", fmt.Sprintf("%T", rejected),
			"err", err,
		)
	}),
)
```

Configure post-lookup failure behavior via `command.NewBus` options:

| Option | Behavior on post-lookup errors | Typical fit |
| --- | --- | --- |
| *(default)* Passthrough | Invokes `WithOnRejected` when `IsRejected(err)` and returns the error | HTTP controllers mapping `command.IsRejected(err)`, Watermill DLQ filters, and tests |
| `command.WithStrictOpaqueDispatch(onError)` | Forwards every post-lookup failure to `onError` and always returns `nil` (`command.ErrNilErrorSink` if nil) | Strict boundary callers that must never branch on downstream errors |

:::tip
**Why passthrough is the default**

Returning classified errors by default keeps callers safe from silent error loss when an endpoint forgets to wire `WithOnRejected` or expects failures to propagate, such as HTTP controllers mapping `command.IsRejected(err)` to `4xx` responses, Watermill consumers routing permanent rejections to a poison queue, and integration tests.

When a boundary caller must never branch on downstream error values, opt into `command.WithStrictOpaqueDispatch(onError)` with a required error sink.
:::

### Async transport boundaries (Watermill)

Because `eventsalsa.dev/cqrs` intentionally stays transport-free, connecting it to **ThreeDotsLabs Watermill** (NATS, Kafka, RabbitMQ, SQL, or `gochannel`) requires only thin boundary adapters rather than an opaque wrapper module:

1. **Keep intra-module commands synchronous and organize boundaries cleanly per module:**
   Avoid wrapping local write commands (`PlaceOrder`) in an artificial per-method `CommandPublisher` wrapper or tunneling intra-module writes through a broker unless you explicitly need command buffering. Instead, keep commands inside a bounded context synchronous on `command.Bus`, and organize each module vertically under `internal/<module>/` (`public/`, `domain/`, `infra/{cqrs,persistence,projections,reactors,subscribers,messaging}`):
   - **External event translation:** Subscribe to a dedicated topic carrying a sibling context's public Protobuf integration event (for example `payments/public/events.PaymentCaptured` on `payments.integration.payment_captured.v1`), decode it inside `internal/<module>/infra/subscribers/` (`payment_captured.go`), invoke the pure domain policy (`domain.PaymentPolicy`), and dispatch the resulting native command synchronously on `command.Bus` (let the target aggregate validate payment amounts inside its own `FOR UPDATE` / optimistic transaction rather than pre-loading state outside the write boundary).
   - **Internal vs. integration topics:** Route internal reaction events via `infra/persistence/event_encoder.go` onto a dedicated internal topic (e.g., `ordering.internal.order_confirmed`) and public contracts onto versioned integration topics (`ordering.integration.order_placed.v1`) while keeping internal-only domain events private. Topic-per-event routing lets each subscriber unmarshal one concrete contract without unsafe `event_type` header switching.
   - **Without vs. With Event Sourcing:**
     - *Without Event Sourcing (`without-event-sourcing/iteration-4`):* Write aggregate state updates into PostgreSQL (`ordering.*`, `payments.*`) alongside `watermill-sql/v4` `TxFromPgx` + `forwarder.NewPublisher` inside the exact same `pgx.Tx`, and relay outbox rows via `forwarder.NewForwarder` into one shared Watermill `Router`. Serve read queries (`GetOrderSummaryHandler`) via direct SQL joins against normalized tables (`ordering.orders` JOIN `ordering.customers`).
     - *With Event Sourcing (`with-event-sourcing/iteration-5`):* Persist domain events once in schema-isolated `eventsalsa.dev/store` tables (`ordering.events`, `payments.events`), maintain read tables in `infra/projections/` (`OrderSummaryProjection`), relay settled lifecycle events outbox-free via `infra/reactors/` (`consumer.Reactor` with `LeaderStrategyAdvisory` scoped per schema and `WaitReady`), and mount typed single-event `infra/subscribers/` via `infra/messaging/` onto **one shared Watermill `Router`**.

2. **Preserve `Observability` across the wire without duplicating `CommandID`:**
   On the producer side (`OutboxForwarder` or `DomainRelayReactor`), copy `TraceID` and the causal event/command ID into `msg.Metadata`. On the Watermill handler side, restore `TraceID` and `CausationID` (`eventsalsa_event_id`, falling back to `eventsalsa_causation_id`) onto `ctx` via `cqrs.WithObservability` while **leaving `CommandID` empty**:

```go
// Integration/policy handler: leave CommandID empty so command.ObservabilityMiddleware
// mints a fresh worker CommandID without overwriting the incoming CausationID.
causationID := msg.Metadata.Get("eventsalsa_event_id")
if causationID == "" {
	causationID = msg.Metadata.Get("eventsalsa_causation_id")
}
execCtx := cqrs.WithObservability(msg.Context(), cqrs.Observability{
	TraceID:     msg.Metadata.Get("eventsalsa_trace_id"),
	CausationID: causationID,
})
return cmdBus.Dispatch(execCtx, cmd)
```

If you restore a non-empty `CommandID` on `ctx` before `cmdBus.Dispatch`, `command.ObservabilityMiddleware` assumes that ID belonged to a parent command and overwrites `CausationID` with it.

3. **Connect `command.IsRejected` and permanent ACL errors to Watermill retries and DLQs cleanly:**
   - `command.NewBus` uses passthrough by default. Mount `command.ErrorClassifierMiddleware` inside `ObservabilityMiddleware` and `DisallowNestedCommandMiddleware` and outside `RetryMiddleware` to wrap permanent domain rejections (like `ErrAlreadyCanceled` or `ErrEmptyCommand`) with `command.Reject(err)` so `bus.Dispatch` returns an error matching `command.IsRejected(err)` straight to the Watermill subscriber instead of silently acking.
   - Pair Watermill's `middleware.PoisonQueueWithFilter` with `middleware.Retry.ShouldRetry` on your shared `Router` so transient infrastructure faults retry while deterministic rejections and permanent ACL decode errors go straight to the poison topic:

```go
poisonMW, err := middleware.PoisonQueueWithFilter(
	poisonPub,
	"eventsalsa.poison",
	func(err error) bool { return err != nil },
)
if err != nil {
	return err
}

retryMW := middleware.Retry{
	MaxRetries:      2,
	InitialInterval: 5 * time.Millisecond,
	MaxInterval:     25 * time.Millisecond,
	Multiplier:      2.0,
	ShouldRetry: func(params middleware.RetryParams) bool {
		// Deterministic domain rejections and permanent decode/contract errors skip retries.
		return !command.IsRejected(params.Err) && !messaging.IsPermanent(params.Err)
	},
}

router.AddMiddleware(poisonMW, retryMW.Middleware, middleware.Recoverer)
```

Transient infrastructure faults retry up to `MaxRetries` before entering `PoisonQueue`, while permanent decode errors (`messaging.Permanent(...)`) and deterministic business rejections (`ErrAlreadyCanceled`) skip retries and enter `"eventsalsa.poison"` on attempt 1 with `middleware.ReasonForPoisonedKey` attached.

See [`without-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-4) for a two-module (`Ordering` + `Payments`) PostgreSQL example using schema-isolated `watermill-sql/v4` outboxes, and [`with-event-sourcing/iteration-5`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) for schema-isolated event logs, compacted snapshots, outbox-free `consumer.Reactor` relays, and shared-Router choreography.

### Canonical transport metadata (`eventsalsa.dev/cqrs/messaging`)

For messages crossing Watermill routers or transactional outboxes, `eventsalsa.dev/cqrs/messaging` provides a pure-stdlib `Envelope` typology (`ApplyToMap`, `ParseFromMap`, `Validate`) and canonical AAD builder (`BuildAAD`):

| Metadata key | Allowed values / format | Notes |
| --- | --- | --- |
| `eventsalsa_kind` | `command`, `event` | Required message kind |
| `eventsalsa_scope` | `internal`, `contract` | Required visibility scope |
| `eventsalsa_type` | non-empty string | Logical message type |
| `eventsalsa_bc` | non-empty string | Owning bounded context |
| `eventsalsa_content_type` | `application/json`, `application/protobuf` | Payload encoding |
| `eventsalsa_trace_id`, `eventsalsa_causation_id`, `eventsalsa_event_id` | optional non-blank string | Omitted/deleted when empty |
| `eventsalsa_encryption` | `none`, `entity`, `bucket`, `transit` | Required; `ParseFromMap` returns `ErrInvalidEncryption` when absent or invalid |
| `eventsalsa_enc_v` | optional non-blank string | Encryption header version |
| `eventsalsa_enc_scope`, `eventsalsa_enc_scope_id`, `eventsalsa_enc_kv` | non-blank strings; positive integer `kv` without leading zeros | Required for `entity` and `bucket`; rejected for `none` and `transit` |
| `eventsalsa_enc_kek_id`, `eventsalsa_enc_wrapped_dek` | non-blank strings | Required for `transit`; rejected for `none`, `entity`, and `bucket` |

`ApplyToMap` validates before mutating `dst`, preserves unrelated keys, and deletes stale `eventsalsa_enc_*` keys when switching modes (including clearing all of them for `none`). `BuildAAD(msgUUID, msgType, bc)` encodes `es1:<len>:<uuid>:<len>:<type>:<len>:<bc>` so delimiters inside values never collide and excludes physical transport topic names so `forwarder` re-publishes preserve AAD.

```go
env := messaging.Envelope{
	Kind:        messaging.KindCommand,
	Scope:       messaging.ScopeInternal,
	Type:        "ordering.place_order",
	BC:          "ordering",
	ContentType: messaging.ContentTypeProtobuf,
	TraceID:     cqrs.TraceIDFromContext(ctx),
	Encryption:  messaging.EncryptionEntity,
	Enc: messaging.EncryptionHeader{
		Scope:      "order",
		ScopeID:    orderID,
		KeyVersion: 1,
	},
}
if err := env.ApplyToMap(msg.Metadata); err != nil {
	return err
}
aad, err := messaging.BuildAAD(msg.UUID, env.Type, env.BC)
```

### Registration rules

- **Exact dynamic type lookup**: Registering value type `PlaceOrder` matches `PlaceOrder{...}` and not `&PlaceOrder{...}`. Pick either value or pointer consistently per command type.
- **`command.MustRegister`**: Panics on invalid setup (`cqrs.ErrNilBus`, `cqrs.ErrNilHandler`, `cqrs.ErrInvalidMessageType` for interfaces, or `cqrs.ErrDuplicateHandler` when registering a command type twice), convenient during process startup.
- **Nil messages**: Dispatching an untyped `nil` or typed-nil pointer command fails before execution with `command.ErrNilCommand`.

## The read side

Once orders exist, screens and APIs need to display an order's current status without loading write-side domain logic or triggering business rules. In CQRS, that read path returns presentation-shaped data (`(R, error)`) via `eventsalsa.dev/cqrs/query`, propagating errors directly back to callers with no rejection masking.

Start by defining a small struct carrying the lookup inputs alongside the exact response shape needed by the screen or endpoint:

```go
type GetOrder struct {
	OrderID string
}

type OrderView struct {
	OrderID    string `json:"order_id"`
	Status     string `json:"status"`
	TotalCents int64  `json:"total_cents"`
}
```

Unlike write handlers, queries do not enforce business invariants or rehydrate domain models. Implement `query.Handler[GetOrder, OrderView]` directly on a thin reader struct with a plain SQL query using `pgx` (or pass `query.Func[GetOrder, OrderView]` for simple functions):

```go
type GetOrderHandler struct {
	db *pgxpool.Pool
}

func (h *GetOrderHandler) Handle(ctx context.Context, q GetOrder) (OrderView, error) {
	var view OrderView
	err := h.db.QueryRow(ctx, `
		SELECT order_id, status, total_cents
		FROM orders
		WHERE order_id = $1
	`, q.OrderID).Scan(&view.OrderID, &view.Status, &view.TotalCents)
	return view, err
}
```

At application startup, create a `query.Bus` and register each query type once so shared read concerns (timeouts, metrics, read-only database transactions, and tracing) apply uniformly across queries:

```go
qBus, err := query.NewBus()
if err != nil {
	return err
}

if regErr := query.Register(qBus, &GetOrderHandler{db: db}); regErr != nil {
	return regErr
}
```

Inside your HTTP handler or API endpoint, construct `GetOrder` and call `query.Execute[OrderView]`. You provide the expected response type `OrderView` once in brackets while Go infers `GetOrder` from the argument:

```go
mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
	view, err := query.Execute[OrderView](r.Context(), qBus, GetOrder{
		OrderID: r.PathValue("id"),
	})
	if err != nil {
		http.Error(w, "order could not be loaded", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(view)
})
```

If an endpoint prefers receiving an explicit typed handler rather than routing through a shared bus, decorate a single handler at startup with `getOrder, err := query.Wrap(&GetOrderHandler{db: db}, mw...)` and invoke `getOrder.Handle(r.Context(), GetOrder{OrderID: id})` directly.

:::tip
**Keep query handlers lightweight and disposable**

Query handlers do not guard domain invariants; they exist purely to fetch the data a screen or endpoint needs. Avoid wrapping read operations in shared ORM abstractions or domain models.

Keeping each read handler thin, focused, and easy to rewrite or discard lets you index, reshape, cache, or tune individual read paths independently whenever UI or performance requirements change, without risking write-side logic.
:::

### Query bus middlewares

Query middlewares wrap query execution to enforce read timeouts, collect metrics, or manage read-only database transactions. Attach them globally via `query.WithMiddleware(...)`, per query type in `query.Register(qBus, handler, routeMW...)`, around a standalone handler via `query.Wrap(handler, mw...)`, or combined via `query.Chain(mw1, mw2)` (returning `(query.Middleware, error)`). Middlewares execute **outermost-first** (`nil` entries fail with `cqrs.ErrNilMiddleware`).

Custom query middlewares implement `query.Middleware` (`func(next query.UntypedFunc) query.UntypedFunc`). For example, here is a middleware applying a default timeout when a caller context has no deadline:

```go
func withDefaultTimeout(d time.Duration) query.Middleware {
	return func(next query.UntypedFunc) query.UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			if _, ok := ctx.Deadline(); ok {
				return next(ctx, q)
			}
			timeoutCtx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return next(timeoutCtx, q)
		}
	}
}
```

Two read middlewares ship in `cqrs/query`:

- **`query.ObservabilityMiddleware(opts...)`**: Returns `(query.Middleware, error)`, rejecting `nil` options (`cqrs.ErrNilOption`) and `nil` ID generators (`cqrs.ErrNilIDGenerator`). Ensures an active `TraceID` exists during query execution without allocating synthetic `CommandID` values or clearing existing causal context, returning `cqrs.ErrEmptyID` if the generator yields an empty or whitespace-only ID.
- **`query.DisallowInCommandMiddleware()`**: Optional guard rejecting queries executed inside an active command `ctx` with `query.ErrQueryInCommand`. Mount outside custom query middlewares (such as read timeouts or read-transaction wrappers) so misplaced reads inside commands or inline projections fail cleanly before opening transactions while keeping post-dispatch read-after-write queries unaffected.

### Execution rules

- **Exact dynamic type lookup**: Registering value type `GetOrder` matches `GetOrder{...}` and not `&GetOrder{...}`. Pick either value or pointer consistently per query type.
- **Result type verification**: At runtime `query.Execute` verifies that the returned value matches `R`, failing with `query.ErrInvalidResultType` if a buggy middleware yields an incompatible type. Returning a typed `nil` pointer maps cleanly to the zero value of `R`.
- **Registration and pre-execution checks**: Passing a `nil` bus (`cqrs.ErrNilBus`), `nil` handler (`cqrs.ErrNilHandler`), interface query type (`cqrs.ErrInvalidMessageType`), duplicate query type (`cqrs.ErrDuplicateHandler`), unregistered query (`cqrs.ErrNoHandler`), or `nil` / typed-nil query (`query.ErrNilQuery`) fails deterministically (`query.MustRegister` panics on invalid registration).

## Observability

When workflows dispatch nested commands (or record facts in [`eventsalsa.dev/store`](../store/) consumed asynchronously by [`eventsalsa.dev/consumer`](../consumer/)), tracking which request started a flow (`TraceID`) and which command caused each step (`CommandID` -> `CausationID`) links distributed execution into an exact causal tree.

Root package `cqrs` stores these three identifiers in `cqrs.Observability` on `context.Context`:

- **`TraceID`**: Remains constant across the entire workflow. Seed it at the ingress boundary with `cqrs.WithTraceID(ctx, id)` (for example from an HTTP trace header), or let `ObservabilityMiddleware` generate one automatically.
- **`CommandID`**: Freshly generated on every command dispatch so retries and follow-up commands remain distinct.
- **`CausationID`**: Captures the incoming context's `CommandID` whenever one command dispatches another.

```go
seedCtx := cqrs.WithTraceID(ctx, "http-req-9a1f")

// Inside PlaceOrder command handler:
// obs, _ := cqrs.ObservabilityFromContext(ctx)
// -> obs.TraceID == "http-req-9a1f", obs.CommandID == "<cmd-1>", obs.CausationID == ""
//
// If PlaceOrder dispatches ConfirmOrder using ctx:
// -> obs.TraceID == "http-req-9a1f", obs.CommandID == "<cmd-2>", obs.CausationID == "<cmd-1>"
```

Use `cqrs.ObservabilityFromContext`, `cqrs.TraceIDFromContext`, `cqrs.CommandIDFromContext`, or `cqrs.CausationIDFromContext` inside handlers, loggers, and persistence adapters (for example copying `obs.TraceID` to `store.Event.TraceID` and `obs.CommandID` to `store.Event.CausationID`).

By default, IDs are generated via the Go standard library `uuid` package (`uuid.New().String()`). Pass `command.WithIDGenerator(fn)` or `query.WithIDGenerator(fn)` to the respective `ObservabilityMiddleware` to use UUIDv7 (`uuid.NewV7().String()`) or deterministic IDs in tests.

## CQRS with Event Sourcing in eventsalsa

In an event-sourced service, `eventsalsa.dev/cqrs` sits at the application boundary alongside [`eventsalsa.dev/store`](../store/), [`eventsalsa.dev/snapshot`](../snapshot/), and [`eventsalsa.dev/consumer`](../consumer/):

1. **Write pipeline (`cqrs/command`)**: A command enters `command.Bus` (`ObservabilityMiddleware` -> `DisallowNestedCommandMiddleware` -> `[trace.CommandMiddleware]` -> `ErrorClassifierMiddleware` -> `RetryMiddleware` for concurrency conflicts -> optional transaction middleware).
2. **Reconstitution and decision**: Using [`eventsalsa.dev/cqrs/persistence`](./persistence/), pure domain functions (`Initial`, `Evolve`, `Decide`) load state from `eventsalsa.dev/store` (and optionally `eventsalsa.dev/snapshot`), emit new facts, and append atomically while copying `TraceID` and `CausationID` (`CommandID`) onto `store.Event`.
3. **Projection into read models**: Committed events update query-friendly tables either **inline inside the write transaction** (for immediate read-after-write consistency) or **asynchronously** via [`eventsalsa.dev/consumer`](../consumer/) (for independent scaling and isolation).
4. **Query execution (`cqrs/query`)**: Read endpoints run lightweight queries via `query.Execute` directly against those projected tables without replaying event streams or invoking write logic.

Continue to **[CQRS and Persistence](./persistence/)** for database-agnostic `Decider` wiring (`FromStateRepository`, `FromEventRepository`, `NewCommandHandler`) and PostgreSQL adapters (`eventsalsa.dev/cqrs/persistence/postgres`), or browse the complete runnable programs in [`cqrs/examples`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples):

| Example | Storage Model | Architecture Highlights |
| --- | --- | --- |
| [`without-event-sourcing/iteration-1`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-1) | Single in-memory DB | Direct exported Go `commands`/`queries` structs; `internal/domain` invariants; `internal/application` write handlers; `internal/infra` persistence and read handlers. |
| [`without-event-sourcing/iteration-2`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-2) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters in `internal/infra/acl` mapping to `internal/application` use-case commands; `internal/domain` entity invariants. |
| [`without-event-sourcing/iteration-3`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-3) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters; [`eventsalsa.dev/cqrs/persistence`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/persistence) generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC; pure `Initial`/`Decide`/`Evolve` Decider tested via `eventsalsa.dev/spectest`. |
| [`without-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-4) | PostgreSQL schemas + `watermill-sql/v4` outbox | Extends `iteration-3` into two isolated modules (`internal/ordering`, `internal/payments`) backed by PostgreSQL (`ordering.*`, `payments.*`), transactional `TxFromPgx` + `forwarder` outboxes, pure domain policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`), split `infra/cqrs/` adapters + SQL queries, topic-per-event `infra/subscribers/`, and one shared Watermill `Router`. |
| [`with-event-sourcing/iteration-1`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-1) | Event log + projection | Exported Go `commands`/`queries` structs; `internal/domain` event-sourced `Order` aggregate & `OrderRepository` (`Load`/`Save`); `internal/application` handlers; `internal/infra` PostgreSQL `eventmap-gen` mappings, `eventsalsa.dev/store`, and inline projection. |
| [`with-event-sourcing/iteration-2`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-2) | Event log + projection | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL translators (`internal/infra/acl`); internal `internal/application` use-case commands; `Order` aggregate & `OrderRepository`; separated `internal/infra/{persistence,queries}` with `eventmap-gen` and Protobuf read views. |
| [`with-event-sourcing/iteration-3`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-3) | Event log + projection | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL translators; [`eventsalsa.dev/cqrs/persistence`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/persistence) (`FromEventRepository` + `NewCommandHandler`) over `EventRepository`; `eventsalsa.dev/cqrs/persistence/postgres` narrow transactions; pure `Decider` tested via `eventsalsa.dev/spectest`. |
| [`with-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-4) | Event log + snapshots + projection | Extends `iteration-3` with `AddOrderItem`, top-level `config/` + `bootstrap/`, and `postgres.NewSnapshotAdapter` (`eventsalsa.dev/snapshot`, `EveryNEvents(3)`, `Gzip`). |
| [`with-event-sourcing/iteration-5`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) | Schema-isolated event logs + snapshots + `consumer` + Watermill | Extends `iteration-4` into two PostgreSQL modules (`internal/ordering`, `internal/payments`) with `ordering.*` / `payments.*` schemas, compacted snapshots, inline `infra/projections/`, outbox-free `infra/reactors/` (`consumer.Reactor` + `LeaderStrategyAdvisory`), pure domain policies, split `infra/cqrs/`, topic-per-event `infra/subscribers/`, and `eventsalsa.poison` DLQ. |

## Testing

Plain `command.Func` and `query.Func` handlers test directly with Go's standard `testing` package by passing fake repositories or in-memory readers.

If you express write-side domain rules as pure `Initial`, `Evolve`, and `Decide` functions (as shown in **[CQRS and Persistence](./persistence/)**), [`eventsalsa.dev/spectest`](../spectest/) provides a zero-dependency `Given / When / Then` test harness that verifies invariants in memory with no database setup.

When running end-to-end integration tests across multiple handlers or bounded contexts, [`eventsalsa.dev/choreo`](../choreo/) wraps `cqrs`, `store`, and `consumer` without modifying domain code to render live Event Storming maps and PR choreography diffs.
