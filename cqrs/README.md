# eventsalsa/cqrs

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/cqrs.svg)](https://pkg.go.dev/eventsalsa.dev/cqrs)

`eventsalsa.dev/cqrs` provides lightweight, transport- and database-free building blocks for Command and Query Responsibility Segregation (CQRS) in Go 1.27+.

It separates write-side domain commands (`eventsalsa.dev/cqrs/command`) from lightweight UI and reporting queries (`eventsalsa.dev/cqrs/query`) and propagates observability context (`eventsalsa.dev/cqrs`) while relying only on the Go standard library. It works cleanly in standard CRUD applications as well as alongside `eventsalsa/store`, `eventsalsa/consumer`, and [`eventsalsa/spectest`](../spectest/).

## Features

- **Zero database or broker coupling** — no `pgx`, `store`, `consumer`, HTTP router, or message-broker dependencies; works with or without Event Sourcing
- **Clean command/query split** — separate `command` (`error`) and `query` (`(R, error)`) packages with `Bus.Dispatch` and `query.Execute[R]` entrypoints
- **Direct handlers or central buses** — decorate individual `command.Handler[C]` or `query.Handler[Q, R]` values via `Wrap`, or register handlers centrally on `command.Bus` and `query.Bus`
- **Custom and built-in middlewares** — write logging, timeouts, metrics, or transaction boundaries via `command.Middleware` / `query.Middleware`, plus built-in `ObservabilityMiddleware`, `command.ErrorClassifierMiddleware`, `command.RetryMiddleware`, `command.DisallowNestedCommandMiddleware`, and `query.DisallowInCommandMiddleware`
- **Failure boundary control** — distinguish expected domain rejections (`command.Reject`, `command.ErrorClassifierMiddleware`) from infrastructure faults across explicit dispatch policies (passthrough default, `WithStrictOpaqueDispatch`)
- **Observability** — `cqrs.Observability` propagates `TraceID`, `CommandID`, and `CausationID` across nested commands and reads

## Package Overview

| Package | Role |
| :--- | :--- |
| `eventsalsa.dev/cqrs` | Shared types, context helpers, and common sentinel errors |
| `eventsalsa.dev/cqrs/command` | Write-side command handling, routing, middlewares, and failure boundary policies |
| `eventsalsa.dev/cqrs/query` | Read-side query handling, typed execution, routing, and middlewares |
| `eventsalsa.dev/cqrs/messaging` | Canonical transport metadata typology, `Envelope` validation/mapping, and topic-independent `BuildAAD` |

## Quick Start

### 1. Install

```bash
go get eventsalsa.dev/cqrs
```

Requires Go `1.27.4+`.

### 2. Write side (`cqrs/command`)

Handlers accept a strongly typed command `C` and return `error`. Attach bus-wide middlewares (observability, retries, transactions) once, classify domain rejections cleanly, and call `bus.Dispatch`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
)

type PlaceOrder struct {
	OrderID    string
	CustomerID string
}

var (
	errCustomerBlocked   = errors.New("customer is blocked")
	errTransientConflict = errors.New("optimistic concurrency conflict")
)

func runCommands(ctx context.Context) error {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return err
	}
	classifyMW, err := command.ErrorClassifierMiddleware(func(err error) error {
		if errors.Is(err, errCustomerBlocked) {
			return command.Reject(err)
		}
		return err
	})
	if err != nil {
		return err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 10 * time.Millisecond,
		MaxBackoff:  100 * time.Millisecond,
		RetryIf: func(err error) bool {
			return errors.Is(err, errTransientConflict)
		},
	})
	if err != nil {
		return err
	}
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			command.DisallowNestedCommandMiddleware(), // Optional: forbid command -> command dispatch
			classifyMW,
			retryMW,
		),
		command.WithOnRejected(func(ctx context.Context, rejected any, err error) {
			slog.WarnContext(ctx, "command rejected",
				"trace_id", cqrs.TraceIDFromContext(ctx),
				"command", fmt.Sprintf("%T", rejected),
				"err", err,
			)
		}),
	)
	if err != nil {
		return err
	}

	command.MustRegister(bus, command.Func[PlaceOrder](func(ctx context.Context, cmd PlaceOrder) error {
		// Validate rules and persist write-side state using ctx.
		return nil
	}))

	// Returns classified errors by default (inspect with command.IsRejected(err));
	// WithOnRejected observes rejections before they return to the caller.
	return bus.Dispatch(ctx, PlaceOrder{OrderID: "ord-1", CustomerID: "cust-42"})
}
```

### 3. Read side (`cqrs/query`)

Keep queries lightweight and focused on UI, API, and reporting reads without invoking them inside write-side business logic:

```go
package main

import (
	"context"

	"eventsalsa.dev/cqrs/query"
)

type GetOrder struct{ OrderID string }
type OrderView struct{ OrderID, Status string }

func runQueries(ctx context.Context, viewRepo OrderViewReader) (OrderView, error) {
	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		return OrderView{}, err
	}
	qBus, err := query.NewBus(
		query.WithMiddleware(
			obsMW,
			query.DisallowInCommandMiddleware(), // Optional: forbid executing queries inside command handlers
		),
	)
	if err != nil {
		return OrderView{}, err
	}

	query.MustRegister(qBus, query.Func[GetOrder, OrderView](
		func(ctx context.Context, q GetOrder) (OrderView, error) {
			return viewRepo.LoadOrder(ctx, q.OrderID)
		},
	))

	return query.Execute[OrderView](ctx, qBus, GetOrder{OrderID: "ord-1"})
}
```

### 4. Transport Metadata (`eventsalsa.dev/cqrs/messaging`)

When commands or events cross async transports (such as Watermill or transactional outboxes), stamp canonical `eventsalsa_*` headers with `messaging.Envelope` and derive topic-independent AAD with `messaging.BuildAAD` so `forwarder` re-publishes preserve authentication:

| Header | Enum / Format | Purpose |
| :--- | :--- | :--- |
| `eventsalsa_kind` | `command` \| `event` | Message role |
| `eventsalsa_scope` | `internal` \| `contract` | Bounded-context internal vs. public contract |
| `eventsalsa_type` | non-empty string | Logical message type |
| `eventsalsa_bc` | non-empty string | Owning bounded context |
| `eventsalsa_content_type` | `application/json` \| `application/protobuf` | Payload encoding |
| `eventsalsa_trace_id`, `eventsalsa_causation_id`, `eventsalsa_event_id` | optional non-blank string | Distributed trace & causal linkage |
| `eventsalsa_encryption` | `none` \| `entity` \| `bucket` \| `transit` | Required payload encryption mode (`ParseFromMap` returns `ErrInvalidEncryption` when absent or invalid) |
| `eventsalsa_enc_v`, `eventsalsa_enc_scope`, `eventsalsa_enc_scope_id`, `eventsalsa_enc_kv`, `eventsalsa_enc_kek_id`, `eventsalsa_enc_wrapped_dek` | mode-specific | Encryption parameters (`entity`/`bucket` require scope, scope ID, and positive `kv` with no leading zeros; `transit` requires KEK ID and wrapped DEK) |

```go
env := messaging.Envelope{
	Kind:        messaging.KindCommand,
	Scope:       messaging.ScopeInternal,
	Type:        "ordering.place_order",
	BC:          "ordering",
	ContentType: messaging.ContentTypeJSON,
	Encryption:  messaging.EncryptionNone,
}
if err := env.ApplyToMap(msg.Metadata); err != nil {
	return err
}

aad, err := messaging.BuildAAD(msg.UUID, env.Type, env.BC)
```

`BuildAAD` uses length-prefixed framing (`es1:<len>:<uuid>:<len>:<type>:<len>:<bc>`) to prevent delimiter collisions and intentionally omits physical transport topic names.

### 5. Domain Testing (`eventsalsa/spectest`)

Validate pure state evolution and command decision functions in memory using the standalone [`eventsalsa.dev/spectest`](../spectest/) module before wiring persistence:

```go
spec := spectest.For(t, initialOrder, evolveOrder)

spec.Given(OrderPlaced{CustomerID: "cust-42"}).
	When("ord-1", ConfirmOrder{}, decideConfirmOrder).
	Then(OrderConfirmed{})
```

## Examples

Runnable samples live in the standalone [`examples/`](./examples/) sub-module:

- **[`examples/without-event-sourcing/iteration-1`](./examples/without-event-sourcing/iteration-1/)** — CQRS without Event Sourcing: exported Go `commands`/`queries` structs, domain invariants, and `internal/application` write handlers
- **[`examples/without-event-sourcing/iteration-2`](./examples/without-event-sourcing/iteration-2/)** — CQRS without Event Sourcing: Protobuf `commands`/`queries` contracts, `command.Func` ACL adapters in `internal/infra/acl`, internal `internal/application` commands/handlers, and `internal/domain` entity invariants
- **[`examples/without-event-sourcing/iteration-3`](./examples/without-event-sourcing/iteration-3/)** — CQRS without Event Sourcing: Protobuf contracts, ACL adapters, `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC, and a pure `Initial`/`Decide`/`Evolve` Decider tested via `eventsalsa.dev/spectest`
- **[`examples/with-event-sourcing/iteration-1`](./examples/with-event-sourcing/iteration-1/)** — CQRS with Event Sourcing using exported Go `commands`/`queries` structs, `internal/domain` event-sourced `Order` aggregate & `OrderRepository` (`Load`/`Save`), `internal/application` handlers, and `eventmap-gen` + `eventsalsa/store` + inline projection in `internal/infra`
- **[`examples/with-event-sourcing/iteration-2`](./examples/with-event-sourcing/iteration-2/)** — CQRS with Event Sourcing adding compiled Protobuf `commands`/`queries` contracts, `command.Func` ACL translators in `internal/infra/acl`, internal `internal/application` commands, OOP `Order` aggregate & `OrderRepository`, and separated `internal/infra/{persistence,queries}` adapters
- **[`examples/with-event-sourcing/iteration-3`](./examples/with-event-sourcing/iteration-3/)** — CQRS with Event Sourcing replacing OOP aggregate plumbing and `internal/application` handlers with `eventsalsa.dev/cqrs/persistence` (`FromEventRepository` + `NewCommandHandler`), `eventsalsa.dev/cqrs/persistence/postgres` (`NewEventRepository` + `NewEventMapCodec` + narrow-by-default transactions), and a pure `Initial`/`Decide`/`Evolve` Decider tested via `eventsalsa.dev/spectest`
- **[`examples/with-event-sourcing/iteration-4`](./examples/with-event-sourcing/iteration-4/)** — Extends Iteration 3 with `AddOrderItem` commands and compressed PostgreSQL stream snapshots via `eventsalsa.dev/snapshot` + `postgres.NewSnapshotAdapter` (`EveryNEvents(3)` + `Gzip`)

## Package Layout

```text
cqrs/
├── doc.go                  # Module overview and package guide
├── errors.go               # Shared bus/registration sentinels
├── observability.go        # Shared Observability context (TraceID, CommandID, CausationID)
├── command/                # Write-side handlers, bus, middlewares, rejection boundaries
├── query/                  # Read-side handlers, bus, typed Execute, middlewares
├── messaging/              # Canonical transport metadata Envelope, enums, and BuildAAD
├── persistence/            # Submodule: eventsalsa.dev/cqrs/persistence (Decider, Repositories, Adapter, NewCommandHandler)
│   └── postgres/           # Submodule: eventsalsa.dev/cqrs/persistence/postgres (pgx tx scoping, EventRepository over store)
├── internal/cqrsutil/      # Shared reflection guards, middleware chaining, ID helper
├── examples/               # Standalone unpublished runnable examples
└── integration_test/       # In-process end-to-end CQRS pipeline integration tests
```

## Development

```bash
# Run vet, golangci-lint, race-enabled unit tests, integration tests, gosec, and govulncheck
make check

# Run unit tests directly
go test -race -count=1 ./...

# Run integration tests
go test -race -count=1 -tags=integration ./integration_test/...
```
