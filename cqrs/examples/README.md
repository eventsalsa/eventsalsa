# eventsalsa/cqrs Examples

Runnable examples illustrating how `eventsalsa.dev/cqrs` adapts to different architectural choices while staying decoupled from persistence and transport concerns.

| Example | Pattern | Contracts | Description |
| --- | --- | --- | --- |
| [`without-event-sourcing/iteration-1`](./without-event-sourcing/iteration-1/) | Without Event Sourcing | Exported Go structs (`commands/`, `queries/`) | Direct `internal/application` write handlers, `internal/domain` entity invariants, and thin `internal/infra` read handlers. Zero external dependencies. |
| [`without-event-sourcing/iteration-2`](./without-event-sourcing/iteration-2/) | Without Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters in `internal/infra/acl`, internal `internal/application` commands & handlers, `internal/domain` entity invariants, and Protobuf read views. |
| [`without-event-sourcing/iteration-3`](./without-event-sourcing/iteration-3/) | Without Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters, `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC, pure `Initial`/`Decide`/`Evolve` Decider in `internal/domain` tested with `eventsalsa.dev/spectest`, and Protobuf read views. |
| [`without-event-sourcing/iteration-4`](./without-event-sourcing/iteration-4/) | Modular Monolith (Ordering + Payments) + SQL Outbox | Protobuf (`protos/` -> `internal/*/public/`) | Extends `iteration-3` into two PostgreSQL-backed modules (`internal/ordering`, `internal/payments`) with `watermill-sql/v4` + `forwarder` schema-isolated outboxes, pure domain policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`), split `infra/cqrs/` adapters + SQL join queries, topic-per-event `infra/subscribers/`, and one shared Watermill `Router`. |
| [`with-event-sourcing/iteration-1`](./with-event-sourcing/iteration-1/) | With `eventsalsa/store` Event Sourcing | Exported Go structs (`commands/`, `queries/`) | `Order` aggregate & `OrderRepository` (`Load`/`Save`) in `internal/domain`, write handlers in `internal/application`, and `internal/infra` PostgreSQL tx + `eventmap-gen` mappings + `eventsalsa/store` + inline projection. |
| [`with-event-sourcing/iteration-2`](./with-event-sourcing/iteration-2/) | With `eventsalsa/store` Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters (`internal/infra/acl`), internal `internal/application` use-case commands, OOP `Order` aggregate & `OrderRepository`, `eventmap-gen` + `eventsalsa/store` persistence, and Protobuf read views. |
| [`with-event-sourcing/iteration-3`](./with-event-sourcing/iteration-3/) | With `eventsalsa/store` Event Sourcing | Compiled Protobuf (`commands/`, `queries/`) | `command.Func` ACL adapters, `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromEventRepository`/`NewCommandHandler`, `eventsalsa.dev/cqrs/persistence/postgres` (`NewEventRepository` + `NewEventMapCodec` + narrow-by-default transactions), pure `Initial`/`Decide`/`Evolve` Decider tested with `eventsalsa.dev/spectest`, and Protobuf read views. |
| [`with-event-sourcing/iteration-4`](./with-event-sourcing/iteration-4/) | With `eventsalsa/store` + `eventsalsa/snapshot` | Compiled Protobuf (`commands/`, `queries/`) | Extends `iteration-3` with `AddOrderItem` commands and `postgres.NewSnapshotAdapter` (`snapshotpostgres.NewStore`, `EveryNEvents(3)`, `Gzip`, state version parity check) behind `persistence.Adapter`. |
| [`with-event-sourcing/iteration-5`](./with-event-sourcing/iteration-5/) | Modular Event Sourcing + `consumer` + Watermill | Protobuf (`protos/` -> `internal/*/public/`) | Extends `iteration-4` into two schema-isolated PostgreSQL modules (`internal/ordering`, `internal/payments`) with compacted snapshots, inline `OrderSummaryProjection`, outbox-free `consumer.Reactor` relays (`LeaderStrategyAdvisory` scoped per schema, `OnEventTypes`), pure domain policies, split `infra/cqrs/`, and topic-per-event `infra/subscribers/`. |
| [`with-command-outbox`](./with-command-outbox/) | `consumer.TxReactor` Command Outbox + Envelope Encryption | `eventsalsa.dev/cqrs/messaging` `Envelope` | Reference SQL `BYTEA` outbox helpers (unpartitioned + daily-partitioned), isolated forwarder router, per-handler `PoisonQueueWithFilter -> Retry -> Recoverer -> Decrypt`, `failure.Permanent` classification, runnable `cmd/worker` showcasing `DisallowNestedCommandMiddleware` + `WithStrictOpaqueDispatch`, and live PostgreSQL integration tests. |

## Running the Examples

```bash
# CQRS without Event Sourcing (Iterations 1-3 in-memory, Iteration 4 PostgreSQL)
go run ./without-event-sourcing/iteration-1
go run ./without-event-sourcing/iteration-2
go run ./without-event-sourcing/iteration-3
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./without-event-sourcing/iteration-4/cmd/app
go test -race -count=1 ./without-event-sourcing/...

# Pure domain, outbox, Watermill subscriber/router, and event-mapping tests without PostgreSQL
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
  go run ./with-event-sourcing/iteration-5/cmd/app
```
