---
name: eventsalsa-postgres
description: Wire store, eventmap-gen versioned codecs & upcasters, snapshot, consumer projections/relays, and cqrs/persistence/postgres in infra/.
---

# PostgreSQL Storage, Projections & CQRS Infrastructure

Place all persistence, checkpointing, and CQRS wiring inside `internal/<module>/infra/...` and `bootstrap/`, never inside `domain/`.

## 1. Event Serialization & Upcasting (`eventsalsa/store`)

- Use `store/eventmap` + `eventmap-gen` (via `//go:generate`) inside `internal/<module>/infra/persistence/` so domain event versions map explicitly to wire names and schema upcasters upgrade historical `v1` payloads to `v2`.
- Keep PostgreSQL migrations generated with `store/cmd/migrate-gen`, `snapshot/cmd/migrate-gen`, and `consumer/cmd/migrate-gen` in `infra/persistence/migrations/`.

## 2. Aggregate Command Handlers (`cqrs/persistence/postgres`)

- Implement `persistence.Adapter` in `internal/<module>/infra/persistence/` connecting `domain.Initial*`, `domain.Evolve*`, `store`, and optional `snapshot.Store`.
- Wrap aggregate writes in PostgreSQL transactions via `cqrspostgres` and attach `command.RetryMiddleware` configured with `RetryIf: cqrspostgres.IsConcurrencyConflict` in `bootstrap/` so optimistic concurrency retries happen transparently.

## 3. Inline vs. Async Projections (`consumer`)

- **Inline projections** update read-model tables inside the same PostgreSQL transaction as `Append` (strong consistency for immediate read-after-write APIs).
- **Async consumers & relays** use `eventsalsa.dev/consumer` (`Registry`, PostgreSQL MVCC visibility-horizon checkpointing, leader election, and poison/DLQ failure policies) so outbound contract publishing and cross-module reactions remain resilient without 3rd-party queue lock-in.
- Keep `internal/<module>/infra/persistence` isolated from `projections`, `reactors`, `messaging`, and `subscribers` (`FORGE006`).
