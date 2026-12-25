---
title: Understanding event sourcing
description: Learn the core concepts, trade-offs, and architecture of event sourcing with eventsalsa.
---

Event sourcing replaces in-place state updates with an append-only log of immutable domain facts. Instead of overwriting a single database row and losing how it changed, you record every meaningful decision that happened over time and derive current state from that history.

This guide covers the mental model, trade-offs, and architectural building blocks behind event sourcing in `eventsalsa`. If you want to build a service right away, follow [Getting started](../../getting-started/) or walk through [Take a tour](../../../tour/); for SQL migrations and Go API signatures, go straight to the [component reference pages](#how-eventsalsa-components-fit-together).

## Why event sourcing differs from CRUD

In a CRUD model, the database row is the source of truth. An `orders` table stores the latest snapshot of each order:

| id | customer_id | status | total_cents |
| --- | --- | --- | --- |
| `ord_123` | `cust_42` | `confirmed` | `34800` |

Adding a line item, updating an address, or confirming the order overwrites columns in place. The current state is easy to read, but the sequence of business decisions that produced it is gone unless you reconstruct it from separate audit tables or logs.

Event sourcing flips that relationship. Think of a bank statement: it does not store only your current balance—it records the deposits, withdrawals, fees, and transfers that explain how the balance came to be. In the same way, an event-sourced `Order` is stored as an ordered stream of past-tense domain facts:

- `OrderPlaced`
- `OrderLineAdded`
- `OrderLineAdded`
- `OrderConfirmed`

Current state is derived from history rather than history being inferred from overwritten state:

| Dimension | CRUD (State-Based) | Event Sourcing |
| --- | --- | --- |
| **Source of truth** | Latest row values | Append-only stream of domain facts |
| **Write operation** | Validate and overwrite columns | Validate and append new events |
| **Audit & history** | Separate logs or audit tables | Built into the primary record |
| **Read queries** | Direct queries against entity tables | Purpose-built read models (projections) |

## Event Sourcing vs. State-Based persistence

Event sourcing shines when business history matters as much as current state—orders, payments, ledgers, subscriptions, approvals, and inventory movement. It pays off when you need:

- a trustworthy audit trail of who or what caused each state change
- multiple independent read models, analytics views, or downstream integrations fed from the same stream of facts
- temporal debugging or the ability to rebuild derived views from history

For simpler domains—reference catalogs, user preferences, or CRUD-shaped settings where only the latest value matters—plain relational state storage carries far less conceptual and operational overhead.

In `eventsalsa`, **you do not have to pick one model for your entire system**. [`eventsalsa.dev/cqrs/persistence`](../../components/cqrs/persistence/) defines one pure `Decider[S, E]` contract and one `Adapter[S, E]` abstraction backed by both:

- **Event-Sourced storage** via `EventRepository[E]` on top of [`eventsalsa.dev/store`](../../components/store/)
- **State-Based storage** via `StateRepository[S]` on plain PostgreSQL tables

Your domain rules and [`eventsalsa.dev/spectest`](../../components/spectest/) unit tests stay identical either way, so each bounded context or aggregate can adopt event sourcing only where it earns its keep.

## Core concepts

### Streams, ordering, and causal metadata

Every event belongs to a logical stream identified by `(StreamType, StreamID)`—for example, `("Order", "ord_123")`. Events are immutable once appended, and `eventsalsa.dev/store` tracks three distinct coordinates on every `store.PersistedEvent`:

- **`StreamVersion`**: local position inside a single stream, starting at `1` and incrementing by one per event.
- **`GlobalPosition`**: store-wide sequence number across all streams.
- **`TransactionID`**: the PostgreSQL transaction identifier (`xid8`) that committed the event, used for visibility-safe global reads.

Each event also carries optional causal metadata so end-to-end execution flows stay traceable across commands, projections, and contexts:

- **`TraceID`**: correlates every hop triggered by one initiating flow (partially indexed for fast lookups).
- **`CausationID`**: identifies the direct cause of the event, such as the command ID or upstream event ID that emitted it.

### Optimistic concurrency and the Decider model

When handling a command, you load the aggregate's stream, validate invariants against its current state, and append new events only if the stream has not moved in the meantime. `eventsalsa.dev/store` expresses that expectation explicitly via three modes:

| Mode | Guarantee | Typical use |
| --- | --- | --- |
| `store.NoStream()` | Stream must not exist yet | Creating a new aggregate |
| `store.Exact(n)` | Stream must currently be at version `n` | Updating an existing aggregate |
| `store.Any()` | Skip version validation | Imports or specialized internal tooling |

Internally, `store` reserves stream versions atomically on the `stream_heads` table inside the caller's PostgreSQL transaction. When two concurrent commands race on the same stream, one commits and the other fails cleanly with `store.ErrOptimisticConcurrency` instead of silently overwriting a decision.

To keep domain logic isolated from SQL and infrastructure glue, `eventsalsa.dev/cqrs/persistence` separates state rehydration from per-command decision logic:

- **`Decider[S, E]`** holds two pure state functions:
  - **`Initial func(id string) S`**: constructs the empty starting state for a stream.
  - **`Evolve func(state S, event E) S`**: folds a single historical or newly emitted event into state (stream rehydration).
- **`decide func(state S, cmd C) ([]E, error)`** is passed separately per command to **`persistence.NewCommandHandler`** (alongside an `Adapter[S, E]` and `idOf func(cmd C) string`): it checks business rules against `state` and returns newly emitted events, zero events for an idempotent no-op, or a domain error.

Because these functions are pure Go with zero database imports, [`eventsalsa.dev/spectest`](../../components/spectest/) exercises every business invariant in memory in microseconds using `Given / When / Then` assertions.

### Read models and projections

An append-only event log excels at loading one stream by ID and recording facts. It is a poor fit for questions like *"list confirmed orders for this customer from last week."* Replaying every stream on demand would be prohibitively slow.

Instead, event-sourced systems pair naturally with CQRS: commands write to the event stream, while **projections** turn those events into query-friendly **read models** (for example, an `order_overview_v1` SQL table or a search index).

`eventsalsa` supports two projection modes:

| Mode | Execution | Consistency | Best fit |
| --- | --- | --- | --- |
| **Inline projections** (`cqrs/persistence/postgres`) | Run inside the same `pgx.Tx` as `eventStore.Append` | Strong (read-after-write) | 1–2 lightweight local PostgreSQL tables or uniqueness lookups that callers read immediately after writing |
| **Async projections** (`consumer`) | Run in background daemons reading the global log | Eventual | Heavy rollups, many read models, search indexes, caches, or external stores where projection failures must not abort commands |

[`eventsalsa.dev/consumer`](../../components/consumer/) offers single-event and batched handlers in both transaction-attached (`TxProjection`, `TxBatchProjection`) and transaction-detached (`DetachedProjection`, `DetachedBatchProjection`) shapes, scaling handlers across daemon instances with PostgreSQL-native coordination and checkpointing.

#### MVCC visibility-horizon checkpointing

In PostgreSQL, sequence values assigned to `GlobalPosition` guarantee uniqueness—not transaction commit order. A transaction assigned position `100` can commit before a concurrent transaction holding `99`, and rolled-back transactions leave permanent sequence holes. A consumer that tailed `GlobalPosition` alone would silently miss late-committing lower positions or stall on aborted writes.

`eventsalsa.dev/consumer` avoids that trap by combining PostgreSQL's MVCC snapshot horizon with composite cursors:

1. Global reads filter strictly with `transaction_id < pg_snapshot_xmin(pg_current_snapshot())`, ordered ascending by `(transaction_id, global_position)`.
2. Higher-XID commits wait automatically while any older concurrent write transaction is still in flight, then become visible in deterministic commit-horizon order as soon as older transactions finish.
3. Each handler persists its checkpoint monotonically as a composite `(TransactionID, GlobalPosition)` cursor (`store.Cursor`)—atomically inside the same `pgx.Tx` for transactional projections.

:::note[Keep write transactions short]
Because `pg_snapshot_xmin(pg_current_snapshot())` reflects the lowest active XID in the database, avoid holding open or `idle in transaction` write sessions with assigned XIDs. Configure `idle_in_transaction_session_timeout` in PostgreSQL so consumer visibility keeps advancing smoothly.
:::

### Reactive workflows and cross-context choreography

Beyond maintaining read models, domain events drive downstream behavior: policies react to a fact by dispatching another command, calling an external API, or publishing an integration message to another bounded context.

In [`eventsalsa.dev/consumer`](../../components/consumer/), reactive handlers come in two shapes:

- **`Reactor`**: transaction-detached single-event handler (`React(ctx, event)`) with partial-batch prefix progress and single-event failure isolation—suited for side effects (webhooks, emails, broker publishes) and intra-service `cqrs/command` dispatches.
- **`TxReactor`**: transaction-attached single-event handler (`React(ctx, tx, event)`) for fast local PostgreSQL writes—such as command outbox rows or policy state—that commit atomically with the checkpoint under whole-batch rollback.

Both default to starting from the current log head (`WithStartFromHead()`) so deploying a new reactive workflow against an existing database does not replay historical side effects.

Across bounded contexts, services communicate through **versioned integration contracts** translated by Outbound and Inbound **Anti-Corruption Layers (ACLs)** rather than leaking internal domain events directly. [`eventsalsa.dev/choreo`](../../components/choreo/) models these actors, commands, events, policies, projections, and ACL boundaries in `.choreo` specs, and `choreo/trace` verifies live integration-test traces against the spec and renders visual PR choreography diffs.

### Snapshotting long streams

Replaying a stream with dozens of events is trivial. Replaying a stream with tens of thousands of events on every command adds latency and database I/O.

[`eventsalsa.dev/snapshot`](../../components/snapshot/) bounds load times by storing derived, **disposable checkpoints** keyed by `(stream_type, stream_id, schema_version)`. The event store remains the sole source of truth: on load, the repository fetches the latest valid snapshot at version `S`, replays only the delta events (`S + 1 .. head`), and falls back to full replay from version `1` whenever a snapshot is missing or rejected (while failing fast on context cancellations and PostgreSQL errors).

Key building blocks include:

- **Trigger policies**: control write frequency with `snapshot.EveryNEvents(n)` or `snapshot.Never()`.
- **Serialization codecs**: `snapshot.JSON[T]()`, `snapshot.PureCodec[T]`, or transactional `snapshot.FuncCodec[T]`.
- **Payload transformers**: `PayloadTransformer`s (`snapshot.Gzip`, `FuncTransformer`, `PureTransformer`) run strictly outside schema versioning—compressing and encrypting bytes on write and restoring plaintext before upcasting on read.
- **Rolling schema upcasters**: sequential `Upcasters` (`map[int]snapshot.Upcaster`) migrate cached snapshot payloads in memory (`v -> v + 1`) so pods across versions coexist cleanly during deploys without invalidating the cache.

### Schema evolution without rewriting history

Because committed events are immutable, schemas evolve forward rather than by mutating historical rows.

1. **Directory-versioned events**: organize domain event structs under versioned packages (`events/v1/`, `events/v2/`). Never edit a committed `v1` struct in place—introduce `v2` for breaking changes.
2. **Generated codecs and typed upcaster chains**: `eventmap-gen` (in `eventsalsa.dev/store`) reads those directories to generate `MarshalEvent`, `FromESEvent`, and `FromESEventAs[T]` helpers, `-custom` `FieldCodec` hooks for encrypted fields, and `-upcast` typed upcaster chains (`Upcasters`, `NewDecoder`, `DecodeWith`) that normalize older events into the current domain shape at read time.
3. **Static compatibility gates**: `eventsalsa check-events` (in [`eventsalsa.dev/kit`](../../components/kit/)) validates working-tree events against a baseline ref (such as `main`) to block deleted events, removed or renamed JSON keys, incompatible field types, direct edits to committed `vN` structs, `.choreo` spec drift (`EVENT005`), and `@encrypt` codec mismatches (`EVENT006`).

### Privacy and sensitive data

Immutability raises an immediate question: how do you comply with erasure requests (such as GDPR Article 17) when you cannot delete or rewrite historical events?

[`eventsalsa.dev/encryption`](../../components/encryption/) addresses sensitive data using a standalone two-tier **envelope encryption** model:

- **KEKs and DEKs**: long-lived Key Encryption Keys (`kek/awskms`, `kek/gcpkms`, or `kek/local`) wrap random 256-bit Data Encryption Keys generated per `(scope, scopeID)`. Each wrapped DEK is bound to its `(scope, scopeID, keyVersion)` tuple via canonical Additional Authenticated Data (`KeyScope.AAD()`).
- **Per-subject crypto-shredding**: when an erasure event is appended, an inline projection calls `DestroyKeys` inside the same `pgx.Tx` to hard-delete the subject's DEK and record an erasure tombstone in `<schema>.<table>_tombstones` (so later `CreateKey` or `RotateKey` calls fail with `encryption.ErrKeyDestroyed`). Pair this with `snapshot.Store.Delete`, read-model scrubbing, and post-commit `CachingKeyring.Invalidate()`. Encrypted payload bytes stay intact in the log, but erased fields become permanently unreadable and are redacted during replay.
- **Rotatable keys**: secrets that need key rotation without losing historical audit readability use versioned DEKs (retaining older keys for decrypting past events), complemented by batch KEK rewrapping via `postgres.RewrapKeys`.
- **HMAC blind indexes**: because AES-256-GCM uses random nonces, encrypting the same value twice produces distinct ciphertexts. `hash.HMACHasher` computes deterministic HMAC-SHA256 digests so encrypted columns can still back equality lookups and unique constraints without storing plaintext.

:::tip[Decide encryption boundaries early]
Because event streams are immutable, classify which event fields require `erasable` or `rotatable` protection before deploying a schema to production. Retrofitting encryption after cleartext data is committed is far more expensive than designing it up front.
:::

## How eventsalsa components fit together

Each module in `eventsalsa` stays small and focused so you adopt only the pieces your service needs:

| Component | Role in an event-sourced system |
| --- | --- |
| [AI Kit](../../components/kit/) (`eventsalsa.dev/kit`) | DDD rules, coding-agent skills, `specs/` linting (`check-specs`), and event schema gates (`check-events`) |
| [Choreography](../../components/choreo/) (`eventsalsa.dev/choreo`) | `.choreo` Event Storming specs, test-time trace capture (`choreo/trace`), live verification, and visual PR diffs |
| [CQRS Core](../../components/cqrs/) (`eventsalsa.dev/cqrs`) | Transport-free `command.Bus`, `query` execution, observability propagation, retry middleware, and messaging envelopes |
| [CQRS Persistence](../../components/cqrs/persistence/) (`eventsalsa.dev/cqrs/persistence`) | Pure `Decider[S, E]` wiring across both Event-Sourced (`store`) and State-Based PostgreSQL repositories, explicit transactions, and inline projections |
| [Store](../../components/store/) (`eventsalsa.dev/store`) | PostgreSQL append-only event log, `stream_heads` optimistic concurrency, global log reader, migrations, and `eventmap-gen` |
| [Snapshot](../../components/snapshot/) (`eventsalsa.dev/snapshot`) | Disposable PostgreSQL snapshots, trigger policies, payload transformers (compression/encryption), and rolling `Upcasters` |
| [Consumer](../../components/consumer/) (`eventsalsa.dev/consumer`) | Distributed async projections (`Tx`/`Detached`) and reactors (`Reactor`/`TxReactor`) with MVCC visibility-horizon checkpointing |
| [Encryption](../../components/encryption/) (`eventsalsa.dev/encryption`) | Standalone KMS-native envelope encryption, crypto-shredding with tombstones, key rotation, and HMAC blind indexing |
| [Spectest](../../components/spectest/) (`eventsalsa.dev/spectest`) | Zero-dependency in-memory `Given / When / Then` test harness for pure `initial`, `evolve`, and `decide` functions |

In a typical service lifecycle, teams discover and lock flows in `.choreo` specs, implement pure `Decider` rules verified by `spectest`, persist events through `cqrs/persistence` and `store` (with inline projections for immediate reads), scale async read models and reactive policies through `consumer`, bound replay costs with `snapshot`, protect PII with `encryption`, and verify live cross-context execution traces on every pull request with `choreo`.

## Where to go next

- **Spec-first builders:** Walk through [Take a tour](../../../tour/), follow [Getting started](../../getting-started/) to bootstrap a repository with `.choreo` specs and [AI Kit](../../components/kit/), and explore [Choreography](../../components/choreo/) for trace verification and PR diffs.
- **Hands-on implementers:** Read [CQRS Core](../../components/cqrs/) and [CQRS Persistence](../../components/cqrs/persistence/) to wire pure `Decider`s, write fast unit tests with [Spectest](../../components/spectest/), and dive into [Store](../../components/store/) for migrations, `eventmap-gen`, and low-level append/read semantics.
- **Scaling and operations:** Add [Snapshot](../../components/snapshot/) for long streams, move background read models and reactive workflows to [Consumer](../../components/consumer/), and lock down sensitive payloads with [Encryption](../../components/encryption/).
