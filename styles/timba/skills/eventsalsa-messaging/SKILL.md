---
name: eventsalsa-messaging
description: Interpret cross-context contracts, event-store relays, transactional outboxes, broker transport boundaries, channel topology, unified dead-lettering, causal metadata, and supervised async workers cleanly.
---

# Async Messaging & Outbox Interpretation (`eventsalsa-messaging`)

Interprets cross-context `contract` delivery, transactional outboxes, and broker-routed `policy` reactions into resilient asynchronous Go pipelines while keeping bounded contexts decoupled from transport mechanics.

## 1. Publication Patterns, Outbox Atomicity & Channel Topology

- **Match delivery mechanics to persistence style:**
  - *Event-Sourced outbound contracts & stateless broker-routed policies:* Relay settled domain events directly from the event store onto broker topics via a detached `consumer.Reactor` rather than maintaining a duplicate SQL outbox (`consumer_checkpoints` is the durable cursor). Recommend `consumer.WithStartFromHead()` (the `Reactor` default) so deploying a relay against an established event store does not flood downstream subscribers with historical traffic. Trade-off: await `Daemon.WaitReady` before admitting writes on fresh environments so the initial head cursor exists, and treat intentional historical backfills as deliberate, human-coordinated operations (such as a backfill job or snapshot sync) rather than defaulting live relays to replay from the beginning.
  - *State-Based outbound contracts & Event-Sourced `TxReactor` policies combining local SQL state with outbound publication:* Commit outbound messages to a transactional SQL outbox inside the exact same database transaction as the aggregate state or local policy state and consumer checkpoint so state changes and publications never diverge.
- **Separate broker channel archetypes (`eventsalsa.dev/cqrs/messaging` `Kind` × `Scope`):**
  - *Cross-BC integration events (`KindEvent`, `ScopeContract`, default for cross-BC choreography):* Fan-out retained stream (`0..N` independent durable consumer groups with independent offsets and replay), Protobuf payload (`application/protobuf`), topics declared in `<ctx>/public/events/vN/topics.go` (or `<ctx>/public/topics.go`).
  - *Async commands (`KindCommand`, `ScopeInternal` or explicit `ScopeContract`):* Point-to-point work-queue stream (single owning consumer group with competing consumers rather than broadcast fan-out).
  - *Private intra-BC subjects (`ScopeInternal`):* Isolated subject namespace owned by `<ctx>/infra/messaging/` (never exported in `<ctx>/public/`), permitting opt-in internal encodings (such as `application/json`) alongside Protobuf.
- **Isolate independent fan-out:** Give each independent downstream consumer or follow-up reaction—whether processing events or commands—its own subscription so one failing path retries or dead-letters without re-executing unrelated siblings or stalling upstream progress.
- **Binary-safe, replica-safe SQL outboxes:** Whenever a SQL outbox is used, store payloads as raw binary (`BYTEA`) so Protobuf, JSON, and ciphertext share one uniform format without re-encoding. Give each forwarder a unique consumer group and serialize offset advancement safely across replicas. Default outbox tables to unpartitioned; confirm volume-driven retention or partitioning explicitly in `specs/**/infra.md`, and never drop historical data ahead of lagging consumer offsets.

## 2. Transport Boundary, Canonical Envelope & Wire Confidentiality

- **Platform transport layer:** Extracting shared broker Pub/Sub wrappers, symmetric raw-binary marshalers, reserved-header sanitization, and canonical envelope/OTel/DLQ/decrypt middleware into `platform/messaging/` is recommended when multiple bounded contexts share messaging plumbing (per `eventsalsa-boundaries`), keeping `<ctx>/infra/messaging/` thin over Watermill `Publisher`/`Subscriber`/`Router`.
- **Symmetric raw-binary wire framing & header sanitization:** Transmit `msg.Payload` verbatim as opaque bytes (Protobuf public contracts, opt-in internal payloads, or ciphertext) and map `msg.UUID` and `msg.Metadata` symmetrically to native transport headers rather than wrapping messages in JSON/Gob transport envelopes. Strip or reject broker-reserved header prefixes/keys at the transport marshaler boundary across publish, forward, and redrive so stale broker-managed headers never leak across hops.
- **IaC-owned broker topology:** Provision streams, topics, exchanges, retention policies, and consumer-group topology declaratively via IaC or environment provisioning scripts rather than auto-provisioning resources inside runtime publisher/subscriber constructors (matching `InitializeSchema: false` on SQL outboxes).
- **Canonical metadata (`eventsalsa.dev/cqrs/messaging`):** Stamp every queued and published message with canonical kind, scope, type, bounded context, content type, causation, and encryption headers rather than ad-hoc transport keys.
- **Transport-independent integrity binding:** Compute authenticated associated data (`messaging.BuildAAD`) strictly from logical message identity (message ID, type, originating context)—never from physical topic, queue, or table names—so forwarding, rerouting, and DLQ replay remain verifiable and decryptable.
- **Causation propagation:** Forward trace, causation, and originating event identifiers across outbound hops. On inbound handling, restore trace and causation from the incoming event while leaving command identity unset so the command bus mints a fresh command ID.
- **Confidentiality & erased-subject resilience:** Prefer omitting sensitive PII from cross-context contracts; whenever queued or published payloads carry sensitive data, apply envelope encryption per `eventsalsa-encryption` so plaintext never lands in outboxes, broker topics, or dead-letter storage. On inbound decoding, distinguish intentionally erased subjects from unexpected key failures so post-erasure replays acknowledge and skip cleanly instead of triggering retry or DLQ storms.

## 3. Consumer Boundaries, Pipeline Order & Unified Durable Dead-Lettering

- **Bounded-context isolation & fail-closed ingress:** Consume peer contracts solely through broker subscriptions (never another context's database or event store). Decode and validate inbound messages fail-closed before command dispatch.
- **Consumer pipeline order (outermost-first):** `Durable DLQ -> Bounded Retry -> Panic Recovery -> Decryption -> Handler`. Preserve the raw incoming payload via `orig.Copy()` before decryption so dead-lettered entries retain ciphertext (or metadata-only when ciphertext cannot be preserved)—never decrypted plaintext.
- **Isolate outbox forwarders from consumer middleware:** Outbox forwarders relay opaque envelopes; never wrap them in consumer retry, decryption, or DLQ middleware that could strip envelopes or acknowledge and silently drop committed rows.
- **Bounded retries & failure classification:** Retry transient infrastructure errors with bounded backoff; never retry cancellations, timeouts, permanent decode/contract/crypto errors, or classified business refusals.
- **Unified durable dead-lettering & redrive invariants (`eventsalsa-dlq`):** Exempt only cancellation, shutdown, and timeout from dead-lettering (so the broker redelivers after restart); capture every other unrecoverable failure—including malformed or headerless messages—through the bounded context's `eventsalsa.dev/dlq` API rather than introducing a second poison-sink system. Populate `SubjectID` from canonical envelope metadata (such as `messaging.MetaEncScopeID` for entity-encrypted messages) so `ScrubBySubject` covers broker-originated poison uniformly. On redrive, satisfy these invariants together: sanitize broker-reserved headers, ensure the broker assigns a fresh deduplication ID so broker dedup windows do not silently drop replays, and preserve the immutable logical message ID bound into `messaging.BuildAAD` so encrypted payloads remain decryptable after replay.
- **Decorator & context-lifetime hygiene:** Preserve acknowledgement semantics (`Ack`/`Nack`) across any wrapper or middleware, and decouple async publications from short-lived transaction or batch handler contexts so return-time cancellation cannot abort downstream delivery.
- At-least-once broker delivery can arrive duplicated or out of order; keep consumers idempotent and order replicated cross-context state monotonically (for example, by per-aggregate version or sequence).

## 4. Shared Connection Lifecycle & Supervised Worker Entrypoints

- `bootstrap/` opens and wires the single shared broker connection/client per process (passing Watermill `message.Publisher`/`message.Subscriber` interfaces to bounded contexts rather than letting each context dial its own connection) and wires consumer routers, optional outbox forwarder routers, and event-store daemons with graceful close hooks.
- Runnable `cmd/` entrypoints (unified server or dedicated worker binary) own signal handling (`signal.NotifyContext`), supervise all concurrent worker loops together so a fatal error cancels siblings immediately, wait for in-flight handlers to drain, and close the shared broker connection and database pools cleanly on exit.

## 5. Recommended Go Adoption & Reference Example

- **Watermill** (`watermill` + `watermill-sql` + `forwarder`) paired with `eventsalsa.dev/cqrs/messaging` and `eventsalsa.dev/dlq` is the recommended Go implementation.
- Read [`references/watermill.md`](references/watermill.md) before wiring event-store relays, outbox schemas, transport framing, envelope decryption middleware, unified DLQ pipelines, or supervised workers.
