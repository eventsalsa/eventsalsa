---
name: eventsalsa-messaging
description: Interpret cross-context contracts, transactional outboxes, broker-routed policies, durable dead-lettering, causal metadata, and supervised async workers cleanly.
---

# Async Messaging & Outbox Interpretation (`eventsalsa-messaging`)

Interprets cross-context `contract` delivery, transactional outboxes, and broker-routed `policy` reactions into resilient asynchronous Go pipelines while keeping bounded contexts decoupled from transport mechanics.

## 1. Publication, Outbox Atomicity & Fan-Out

- **Match delivery mechanics to persistence style:**
  - *Event-Sourced outbound contracts:* Relay settled domain events directly from the event store onto versioned integration topics rather than maintaining a duplicate SQL outbox.
  - *State-Based contracts & Event-Sourced transactional outbox policies:* Commit outbound messages to a transactional SQL outbox inside the exact same database transaction as the aggregate state or consumer checkpoint so state changes and publications never diverge.
- **Isolate independent fan-out:** Give each independent downstream consumer or follow-up reaction—whether processing events or commands—its own subscription so one failing path retries or dead-letters without re-executing unrelated siblings or stalling upstream progress.
- **Binary-safe, replica-safe outboxes:** Store outbox payloads as raw binary (`BYTEA`) so Protobuf, JSON, and ciphertext share one uniform format without re-encoding. Give each forwarder a unique consumer group and serialize offset advancement safely across replicas. Default outbox tables to unpartitioned; confirm volume-driven retention or partitioning explicitly in `specs/**/infra.md`, and never drop historical data ahead of lagging consumer offsets.

## 2. Canonical Envelope, Causation & Wire Confidentiality

- **Canonical metadata (`eventsalsa.dev/cqrs/messaging`):** Stamp every queued and published message with canonical kind, scope, type, bounded context, content type, causation, and encryption headers rather than ad-hoc transport keys.
- **Transport-independent integrity binding:** Compute authenticated associated data (`messaging.BuildAAD`) strictly from logical message identity (message ID, type, originating context)—never from physical topic, queue, or table names—so forwarding, rerouting, and DLQ replay remain verifiable and decryptable.
- **Causation propagation:** Forward trace, causation, and originating event identifiers across outbound hops. On inbound handling, restore trace and causation from the incoming event while leaving command identity unset so the command bus mints a fresh command ID.
- **Confidentiality & erased-subject resilience:** Prefer omitting sensitive PII from cross-context contracts; whenever queued or published payloads carry sensitive data, apply envelope encryption per `eventsalsa-encryption` so plaintext never lands in outboxes, broker topics, or poison sinks. On inbound decoding, distinguish intentionally erased subjects from unexpected key failures so post-erasure replays acknowledge and skip cleanly instead of triggering retry or DLQ storms.

## 3. Consumer Boundaries, Pipeline Order & Durable Dead-Lettering

- **Bounded-context isolation & fail-closed ingress:** Consume peer contracts solely through broker subscriptions (never another context's database or event store). Decode and validate inbound messages fail-closed before command dispatch.
- **Consumer pipeline order (outermost-first):** `Durable Poison Sink -> Bounded Retry -> Panic Recovery -> Decryption -> Handler`. Preserve the raw incoming payload before decryption so dead-lettered messages retain ciphertext (or metadata-only when ciphertext cannot be preserved)—never decrypted plaintext.
- **Isolate outbox forwarders from consumer middleware:** Outbox forwarders relay opaque envelopes; never wrap them in consumer retry, decryption, or poison middleware that could strip envelopes or acknowledge and silently drop committed rows.
- **Bounded retries & complete, durable dead-lettering:** Retry transient infrastructure errors with bounded backoff; never retry cancellations, timeouts, permanent decode/contract/crypto errors, or classified business refusals. Exempt only cancellation, shutdown, and timeout from dead-lettering (so the broker redelivers after restart); route every other unrecoverable failure—including malformed or headerless messages—as raw bytes into a durable, replayable poison sink where messages reliably persist rather than being silently discarded or deduplicated away.
- **Decorator & context-lifetime hygiene:** Preserve acknowledgement semantics (`Ack`/`Nack`) across any wrapper or middleware, and decouple async publications from short-lived transaction or batch handler contexts so return-time cancellation cannot abort downstream delivery.
- At-least-once broker delivery can arrive duplicated or out of order; keep consumers idempotent and order replicated cross-context state monotonically (for example, by per-aggregate version or sequence).

## 4. Supervised Worker Entrypoints

- Every outbox forwarder, broker router, or async daemon must run from a real `cmd/` entrypoint (dedicated worker or unified server with graceful shutdown) rather than living unwired in `bootstrap/`.
- Supervise concurrent worker loops together so a fatal error in one loop cancels siblings and exits cleanly.

## 5. Recommended Go Adoption & Reference Example

- **Watermill** (`watermill` + `watermill-sql` + `forwarder`) is the recommended Go implementation.
- Read [`references/watermill.md`](references/watermill.md) before wiring outbox schemas, envelope decryption middleware, durable DLQ pipelines, or supervised workers.
