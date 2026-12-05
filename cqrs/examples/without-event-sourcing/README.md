# CQRS Without Event Sourcing (`cqrs/examples/without-event-sourcing`)

An iterative evolution showing four idiomatic Go repository layouts for adopting `eventsalsa.dev/cqrs` over standard relational/state persistence without Event Sourcing:

| Iteration | Storage Model | Architecture Highlights |
| --- | --- | --- |
| [`iteration-1`](./iteration-1/) | Single in-memory DB | Direct exported Go `commands`/`queries` structs; `internal/domain` entity invariants; `internal/application` write handlers; `internal/infra` persistence and read handlers. |
| [`iteration-2`](./iteration-2/) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters in `internal/infra/acl` mapping to `internal/application` use-case commands; `internal/domain` entity invariants. |
| [`iteration-3`](./iteration-3/) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters; `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC; pure `Initial`/`Decide`/`Evolve` Decider in `internal/domain` tested with `eventsalsa.dev/spectest`. |
| [`iteration-4`](./iteration-4/) | PostgreSQL schemas + `watermill-sql/v4` outbox | Extends `iteration-3` into two bounded-context modules (`internal/ordering`, `internal/payments`) backed by PostgreSQL (`ordering.*`, `payments.*`), `watermill-sql/v4` + `forwarder` outboxes, pure domain policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`), split `infra/cqrs/` adapters + SQL queries, topic-per-event `infra/subscribers/`, and one shared Watermill `Router` (no `internal/application` boilerplate). |

Notice how the four iterations evolve:
- Iterations `1`–`3` establish single-module boundaries with exported Go or top-level Protobuf `commands/` + `queries/` contracts, pure `Decider`s, and `command.Bus` / `query.Bus` wiring.
- Iteration `4` scales into multi-module PostgreSQL choreography: `.proto` sources move into `protos/`, compiled contracts generate inside `internal/{ordering,payments}/public/`, horizontal shared `infra/acl/` disappears in favor of split `infra/cqrs/` handlers + typed single-topic `infra/subscribers/`, and read queries join normalized SQL tables (`ordering.orders` JOIN `ordering.customers`) directly.
- Isolate domain invariants and policies inside `internal/*/domain/` with zero database, Watermill, or Protobuf imports so sibling modules only communicate through generated `public/events` over dedicated Watermill topics.
- Keep write handlers decoupled from query models so write paths never import read contracts.
