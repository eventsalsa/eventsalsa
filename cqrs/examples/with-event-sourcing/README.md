# CQRS With Event Sourcing (`cqrs/examples/with-event-sourcing`)

An iterative series showing how `eventsalsa.dev/cqrs` combines with Event Sourcing (`eventsalsa.dev/store` on PostgreSQL) and evolves alongside `eventsalsa`.

| Iteration | Storage Model | Architecture Highlights |
| --- | --- | --- |
| [`iteration-1`](./iteration-1/) | PostgreSQL event log (`eventsalsa/store`) + `order_overview_v1` | Exported Go `commands`/`queries` structs; OOP event-sourced `Order` aggregate & `OrderRepository` (`Load`/`Save`) port in `internal/domain`; `internal/application` handlers; `internal/infra` `pgx` tx middleware, `eventmap-gen` mappings, `OrderOverviewProjection`, and SQL read handler. |
| [`iteration-2`](./iteration-2/) | PostgreSQL event log (`eventsalsa/store`) + `order_overview_v1` | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters (`internal/infra/acl`); internal `internal/application` use-case commands/handlers; OOP `Order` aggregate & `OrderRepository`; `internal/infra/{persistence,queries}` with `eventmap-gen` and Protobuf read views. |
| [`iteration-3`](./iteration-3/) | PostgreSQL event log (`eventsalsa/store`) + `order_overview_v1` | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters; `eventsalsa.dev/cqrs/persistence` (`FromEventRepository`, `NewCommandHandler`) wired via `eventsalsa.dev/cqrs/persistence/postgres` (`NewEventRepository`, `NewEventMapCodec`, narrow-by-default txs); pure `Initial`/`Decide`/`Evolve` Decider in `internal/domain` tested with `eventsalsa.dev/spectest` (no `internal/application` boilerplate). |
| [`iteration-4`](./iteration-4/) | PostgreSQL event log + `snapshots` (`eventsalsa/snapshot`) + `order_overview_v1` | Extends `iteration-3` with repeating `AddOrderItem` commands, top-level [`config/`](./iteration-4/config/) env/validation, [`bootstrap/`](./iteration-4/bootstrap/) composition root, `NewOrderSnapshotAdapter` options, and ACL boundary translators. |
| [`iteration-5`](./iteration-5/) | Schema-isolated event logs + `snapshots` + `consumer` + Watermill | Extends `iteration-4` into two modules (`internal/ordering`, `internal/payments`) with `ordering.*` / `payments.*` schemas, inline `infra/projections/` (`OrderSummaryProjection`), outbox-free `infra/reactors/` (`consumer.Reactor` + `LeaderStrategyAdvisory` scoped per schema), compacted snapshots (`CreateOrder` -> `AddOrderItem` -> `PlaceOrder`), pure domain policies, topic-per-event `infra/subscribers/`, and `eventsalsa.poison` DLQ. |

Notice how each iteration echoes [`../without-event-sourcing/`](../without-event-sourcing/):
- `iteration-1` exposes plain Go `commands/` and `queries/` contracts directly with minimal layers.
- `iteration-2` introduces compiled Protobuf boundary contracts, `internal/infra/acl` `command.Func` translators, and separated `internal/application` use-case commands.
- `iteration-3` adopts `eventsalsa.dev/cqrs/persistence` (`FromEventRepository`, `NewCommandHandler`) + `eventsalsa.dev/cqrs/persistence/postgres` (`NewEventRepository`, `NewEventMapCodec`) and pure `Initial`/`Decide`/`Evolve` Decider specs tested via `eventsalsa.dev/spectest`.
- `iteration-4` layers `eventsalsa.dev/snapshot` (`NewSnapshotAdapter` + `snapshot.EveryNEvents(3)` + `Gzip`) onto the same `Decider`, ACLs, and `NewCommandHandler` pattern.
- `iteration-5` scales into two modular bounded contexts (`internal/ordering` and `internal/payments`) communicating over outbox-free `consumer.Reactor` relays (`LeaderStrategyAdvisory` scoped per schema), immutable topic constants (`public/events/topics.go`), pure domain policies, and one shared Watermill `Router`.
- `domain/` packages always keep zero `store`, `snapshot`, `consumer`, Watermill, `pgx`, Protobuf, or `cqrs/command` imports.
