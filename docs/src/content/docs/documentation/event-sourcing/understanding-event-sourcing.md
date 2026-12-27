---
title: Understanding event sourcing
description: Compare state-based CRUD with event sourcing through a single order lifecycle, covering replay, optimistic concurrency, projections, reactions, snapshots, schema evolution, and crypto-shredding.
---

## What state-based CRUD leaves out

In a standard relational application, each entity maps to a row in a table. Every state change runs an `UPDATE` that overwrites the previous column values with the latest state.

After customer `cust_42` places an order, edits the cart, hits a declined card, pays, and receives a refund, the `orders` table holds one row:

| id | customer | status | total | updated_at |
| --- | --- | --- | --- | --- |
| `ord_123` | `cust_42` | `refunded` | `€129.00` | `2026-10-14 14:22` |

The structural flaw is simple: **time is not modeled as a dimension**. Each `UPDATE` collapses the entity's lifecycle into a single snapshot, discarding *what* changed, *in what order*, and *why*.

That row cannot answer basic operational questions:

- Why was the order refunded?
- Were items added and removed before checkout?
- Did an earlier payment attempt fail?
- What state did the order hold yesterday?

Teams often bolt on audit tables or application logs to patch this gap, but secondary records written outside the primary state transition tend to drift out of sync: missing writes on partial failures, recording different values than what committed, or omitting business intent altogether.

**Event sourcing** solves this by storing each state transition as an ordered, immutable event belonging to a stream (here, the stream for `ord_123`). Nothing is overwritten; each event carries a sequential stream version (`v1` through `v8`):

| Version | Event | Details |
| --- | --- | --- |
| `v1` | `OrderPlaced` | customer `cust_42`, currency `EUR` |
| `v2` | `ItemAdded` | coffee grinder, `1 × €129.00` |
| `v3` | `ItemAdded` | espresso cups, `2 × €34.00` |
| `v4` | `ItemRemoved` | espresso cups |
| `v5` | `OrderConfirmed` | total `€129.00` |
| `v6` | `PaymentDeclined` | insufficient funds |
| `v7` | `PaymentCaptured` | `€129.00` |
| `v8` | `OrderRefunded` | `€129.00`, damaged in transit |

Every transition in the order's lifecycle stays intact as the source of truth.

<div class="diagram-light">

![State-based CRUD overwriting time compared to event sourcing preserving every transition](../../../../assets/diagrams/es-state-vs-time.jpg)

</div>

<div class="diagram-dark">

![State-based CRUD overwriting time compared to event sourcing preserving every transition](../../../../assets/diagrams/es-state-vs-time-dark.jpg)

</div>

## How writes work: replay, decide, append

Suppose `ord_123` currently sits at `v7` (`paid`) and a `RefundOrder` command arrives. Handling the command follows three steps:

1. **Load and replay:** Read `v1` through `v7` in order and apply each event to derive the current state in memory (`paid`, coffee grinder, `€129.00`, version `7`).
2. **Decide:** Evaluate business rules against that derived state. Because the order is paid and has not yet been refunded, emit `OrderRefunded`. If a duplicate `RefundOrder` arrives later, replaying `v1` through `v8` yields `refunded` and rejects the command cleanly.
3. **Append with expected version (optimistic concurrency):** Write `OrderRefunded` as `v8` only if `ord_123` is still at version `7`. When two concurrent requests (for example, `RefundOrder` and `ShipOrder`, or a double-clicked refund) both read `v7` and race to append `v8`, the first commits and the second is rejected with a concurrency conflict instead of silently overwriting the earlier decision.

<div class="diagram-light">

![Event-sourced write flow showing load and replay, rule decision, optimistic concurrency check, and append or conflict](../../../../assets/diagrams/es-command-and-replay.jpg)

</div>

<div class="diagram-dark">

![Event-sourced write flow showing load and replay, rule decision, optimistic concurrency check, and append or conflict](../../../../assets/diagrams/es-command-and-replay-dark.jpg)

</div>

Because replay and decision logic are pure functions from events and a command to new events or a rejection, domain rules are fast and deterministic to test in memory without a database.

## Reading data: projections and read models

Event streams are optimized for loading one entity's history and appending safely, not for list screens, filters, sorting, or search across thousands of orders.

To serve queries, **projections** consume events and maintain query-friendly **read models**. For example, an `order_summaries` table keeps one indexed row per order:

| order_id | customer | status | total |
| --- | --- | --- | --- |
| `ord_123` | `cust_42` | `refunded` | `€129.00` |

Read models are derived views, not the source of truth. Preserving time yields two direct benefits:

- **Multiple independent views:** The same stream can feed a customer-facing order list, a refund report, and an operational dashboard without coupling their schemas.
- **Retroactive views:** If you later need to measure how often shoppers remove items before checkout, the `ItemRemoved` events are already recorded. You write a new projection, replay from `v1`, and populate the analytics view after the fact.

Projections run in one of two modes:

- **Inline projections** update inside the same database transaction as the event append. They provide immediate read-after-write consistency and suit lightweight lookup tables.
- **Asynchronous projections** run in background consumers that track durable checkpoints. They keep write latency decoupled from read-model work and isolate projection failures from the write path, with brief eventual-consistency lag.

<div class="diagram-light">

![Event stream feeding inline projections, asynchronous projections, retroactive replay views, and downstream reactions](../../../../assets/diagrams/es-projections-and-reactions.jpg)

</div>

<div class="diagram-dark">

![Event stream feeding inline projections, asynchronous projections, retroactive replay views, and downstream reactions](../../../../assets/diagrams/es-projections-and-reactions-dark.jpg)

</div>

## Driving workflows with reactions and policies

Committed events also coordinate multi-step workflows without packing unrelated network calls and side effects into a single transaction:

- `OrderConfirmed` → request payment capture
- `PaymentCaptured` → schedule fulfillment
- `OrderRefunded` → notify customer

Each **reaction** (or **policy**) listens for a committed event and triggers the next command or integration step independently. Failures are retried and observed per step rather than rolling back an already-valid state transition.

## Practical realities at scale

Three operational concerns come up in every production event-sourced system.

### Snapshots

Most entity streams stay short; an order rarely exceeds a dozen events. For long-lived streams such as high-frequency inventory records or multi-year subscriptions, **snapshots** store periodic folded-state checkpoints. Writes load the latest snapshot and replay only newer events. Because the event stream remains the source of truth, snapshots are completely disposable and can be deleted or rebuilt at any time without losing data.

### Schema evolution

Historical events are never edited in place. When an event's shape changes (for example, adding a structured reason code to `OrderRefunded`), keep `v1` untouched, write new events as `v2`, and translate older shapes to the latest structure on read (upcasting). Domain logic handles one current representation while historical streams remain valid.

### Personal data and erasure (crypto-shredding)

When you cannot delete historical events, satisfy erasure requests with **crypto-shredding**: encrypt personal fields (such as email or shipping address) using a per-customer key stored outside the event stream. On erasure, destroy that customer's key. Historical order records and totals stay intact, while the encrypted personal fields become permanently unreadable.

:::tip[Classify personal fields early]
Identify which event fields carry personal data before your first production release. Encrypting personal fields from day one is far simpler than retrofitting an immutable event stream later.
:::

## When to use event sourcing (and when not to)

Event sourcing adds conceptual and operational structure, so apply it where history delivers concrete value:

- **Strong fit:** orders, fulfillment, inventory movements, reservations, approvals, and subscriptions: domains where transitions, causality, auditability, or multiple derived views matter.
- **Plain state-based CRUD:** application settings, user preferences, and simple reference tables where only the latest value is relevant.

Both models coexist cleanly in the same application. Use event sourcing for high-value lifecycles and standard relational tables for everything else.

## How eventsalsa maps to these concepts

Each module in `eventsalsa` owns one part of the architecture:

| Concept | Module | Role |
| --- | --- | --- |
| Event streams & optimistic concurrency | [Store](../../components/store/) | Appends and reads ordered event streams with expected-version checks |
| Command handling, repositories & inline projections | [CQRS](../../components/cqrs/) & [Persistence](../../components/cqrs/persistence/) | Runs commands, wires event-sourced and state-based repositories, and updates inline read models transactionally |
| In-memory rule tests | [Spectest](../../components/spectest/) | Tests pure replay and decision functions with given events, a command, and expected outcomes |
| Async projections & reactions | [Consumer](../../components/consumer/) | Runs background read models and workflow policies with durable checkpoints |
| Disposable checkpoints | [Snapshot](../../components/snapshot/) | Accelerates long-lived stream loads without turning checkpoints into the source of truth |
| Crypto-shredding & field protection | [Encryption](../../components/encryption/) | Encrypts sensitive event payloads with per-subject keys that can be destroyed on erasure |
| Flow modeling & trace verification | [Choreography](../../components/choreo/) | Sketches commands, events, policies, and read models and verifies runtime traces against specs |
| Schema & architecture guardrails | [AI Kit](../../components/kit/) | Verifies event schemas and distributes architecture rules to coding agents |

## Where to go next

- [Take a tour](../../../tour/) — walk through the full spec-to-verified-service workflow.
- [Getting started](../../getting-started/) — install the CLIs and build your first `eventsalsa` slice.
- [Store](../../components/store/) — configure streams, optimistic concurrency, and event reading.
- [CQRS Persistence](../../components/cqrs/persistence/) — connect command handlers to event-sourced and state-based repositories.
