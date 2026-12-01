# eventsalsa/cqrs Examples

Runnable examples illustrating how `eventsalsa.dev/cqrs` adapts to different architectural choices while staying decoupled from persistence and transport concerns.

| Example | Pattern | Contracts | Description |
| --- | --- | --- | --- |
| [`without-event-sourcing/iteration-1`](./without-event-sourcing/iteration-1/) | Without Event Sourcing | Exported Go structs (`commands/`, `queries/`) | Direct `internal/application` write handlers, `internal/domain` entity invariants, and thin `internal/infra` read handlers. Zero external dependencies. |
| [`without-event-sourcing/iteration-2`](./without-event-sourcing/iteration-2/) | Without Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters in `internal/infra/acl`, internal `internal/application` commands & handlers, `internal/domain` entity invariants, and Protobuf read views. |
| [`without-event-sourcing/iteration-3`](./without-event-sourcing/iteration-3/) | Without Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters, `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC, pure `Initial`/`Decide`/`Evolve` Decider in `internal/domain` tested with `eventsalsa.dev/spectest`, and Protobuf read views. |
| [`without-event-sourcing/iteration-4`](./without-event-sourcing/iteration-4/) | Without Event Sourcing + Dual-Append Outbox + Watermill ACLs | Compiled Protobuf (`commands/`, `events/`, `queries/`) | Extends `iteration-3` with synchronous `command.Bus` writes, a dual-append transactional outbox (`NewOutboxOrderAdapter` + `MemoryDB.SaveWithOutbox`) emitting internal domain events (`orders.domain.events`) and Outbound-ACL integration Protobufs (`orders.integration.events.v1`), `OutboxForwarder`, Inbound Payments ACL (`TranslatePaymentFailed` -> `CancelOrder`), and one shared Watermill `Router`. |
| [`with-event-sourcing/iteration-1`](./with-event-sourcing/iteration-1/) | With `eventsalsa/store` Event Sourcing | Exported Go structs (`commands/`, `queries/`) | `Order` aggregate & `OrderRepository` (`Load`/`Save`) in `internal/domain`, write handlers in `internal/application`, and `internal/infra` PostgreSQL tx + `eventmap-gen` mappings + `eventsalsa/store` + inline projection. |
| [`with-event-sourcing/iteration-2`](./with-event-sourcing/iteration-2/) | With `eventsalsa/store` Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters (`internal/infra/acl`), internal `internal/application` use-case commands, OOP `Order` aggregate & `OrderRepository`, `eventmap-gen` + `eventsalsa/store` persistence, and Protobuf read views. |
| [`with-event-sourcing/iteration-3`](./with-event-sourcing/iteration-3/) | With `eventsalsa/store` Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters, `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromEventRepository`/`NewCommandHandler`, `eventsalsa.dev/cqrs/persistence/postgres` (`NewEventRepository` + `NewEventMapCodec` + narrow-by-default transactions), pure `Initial`/`Decide`/`Evolve` Decider tested with `eventsalsa.dev/spectest`, and Protobuf read views. |
| [`with-event-sourcing/iteration-4`](./with-event-sourcing/iteration-4/) | With `eventsalsa/store` + `eventsalsa/snapshot` | Compiled Protobuf (`commands/`, `queries/`) | Extends `iteration-3` with `AddOrderItem` commands and `postgres.NewSnapshotAdapter` (`snapshotpostgres.NewStore`, `EveryNEvents(3)`, `Gzip`, state version parity check) behind `persistence.Adapter`. |
| [`with-event-sourcing/iteration-5`](./with-event-sourcing/iteration-5/) | Event Sourcing + `consumer` + Watermill ACLs | Compiled Protobuf (`commands/`, `events/`, `queries/`) | Extends `iteration-4` with outbox-free `OrderDomainRelayReactor` (`eventsalsa/consumer.Reactor` + `WithStartFromHead` + `NewWatermillPoisonHandler`), one shared Watermill `Router` hosting in-BC `OrderConfirmed` -> `RequestOrderFulfillment` reactions, Outbound ACL (`events/` Protobufs on `orders.integration.events.v1`), and Inbound Payments ACL (`PaymentCaptured` -> `ConfirmOrder`). |

## Running the Examples

```bash
# CQRS without Event Sourcing (Iterations 1-4)
go run ./without-event-sourcing/iteration-1
go run ./without-event-sourcing/iteration-2
go run ./without-event-sourcing/iteration-3
go run ./without-event-sourcing/iteration-4
go test -race -count=1 ./without-event-sourcing/...

# Pure domain, outbox, Watermill ACL/router, and event-mapping tests without PostgreSQL
go test -race -count=1 ./with-event-sourcing/...

# Full PostgreSQL Event Sourcing examples (create schema tables if missing)
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-1
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-2
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-3
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-4
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-5
```
