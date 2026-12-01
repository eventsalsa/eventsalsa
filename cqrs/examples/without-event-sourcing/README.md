# CQRS Without Event Sourcing (`cqrs/examples/without-event-sourcing`)

An iterative evolution showing four idiomatic Go repository layouts for adopting `eventsalsa.dev/cqrs` over standard relational/state persistence without Event Sourcing:

| Iteration | Storage Model | Architecture Highlights |
| --- | --- | --- |
| [`iteration-1`](./iteration-1/) | Single in-memory DB | Direct exported Go `commands`/`queries` structs; `internal/domain` entity invariants; `internal/application` write handlers; `internal/infra` persistence and read handlers. |
| [`iteration-2`](./iteration-2/) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters in `internal/infra/acl` mapping to `internal/application` use-case commands; `internal/domain` entity invariants. |
| [`iteration-3`](./iteration-3/) | Single in-memory DB | Top-level Protobuf `commands`/`queries` contracts; `command.Func` ACL adapters; `eventsalsa.dev/cqrs/persistence` generic `Decider`/`FromStateRepository`/`NewCommandHandler` with state OCC; pure `Initial`/`Decide`/`Evolve` Decider in `internal/domain` tested with `eventsalsa.dev/spectest`. |
| [`iteration-4`](./iteration-4/) | Isolated module DBs + dual-append outbox | Extends `iteration-3` into two bounded-context modules (`internal/ordering`, `internal/payments`) with synchronous `command.Bus` writes, dual-append outbox (`NewOrderAdapter` + `OrderStore`), async `SummaryProjector` read model, per-module `infra/acl/` packages, `OutboxForwarder`, and one shared Watermill `Router`. |

Notice how all four iterations:
- Expose top-level Protobuf contract packages (evolving from single-context `commands/` + `queries/` in `iteration-2`–`iteration-3` to per-module `ordering/{commands,events,queries}` + `payments/{commands,events}` in `iteration-4`) cleanly separated from `internal/` packages (in Go, anything outside `internal/` is already public—no `public/` wrapper package needed).
- Isolate domain invariants and internal write plumbing inside `internal/` so external callers (and sibling modules starting in `iteration-4`) cannot bypass boundaries.
- Keep write handlers decoupled from query models so write paths never import read contracts.
- Place query handlers and read-model projections inside `infra/` because queries serve view DTOs independently of domain write state.
