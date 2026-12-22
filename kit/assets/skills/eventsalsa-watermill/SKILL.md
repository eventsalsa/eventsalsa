---
name: eventsalsa-watermill
description: Implement cross-context contracts, daily-partitioned BYTEA SQL outboxes, TxReactor command outboxes, envelope-encrypted queued messages, router/DLQ middleware ordering, causation propagation, and runnable cmd/ worker entrypoints with Watermill.
---

# Watermill Relays, Outboxes, Encryption & Workers (`eventsalsa-watermill`)

Per `eventsalsa-boundaries`, place inbound broker handlers (cross-BC Inbound ACLs and intra-BC broker-routed events or commands) in `<ctx>/infra/subscribers/`, `Router`/retry/poison/decrypt middleware wiring plus SQL outbox forwarders and query-mode schema adapters in `<ctx>/infra/messaging/` (injecting the outbox writer into `persistence/` or `reactors/` via `bootstrap` so `persistence/` never imports `messaging/`), and `domain/events` -> `*/public/events` relay encoding in `<ctx>/infra/reactors/` (never inside `persistence/`).

## 1. Unified Metadata Typology (`eventsalsa.dev/cqrs/messaging`)

Stamp canonical headers onto `Message.Metadata` using the pure-stdlib `eventsalsa.dev/cqrs/messaging` package (zero Watermill dependency):

- **Core keys:** `MetaKind` (`eventsalsa_kind`: `command` | `event`), `MetaScope` (`eventsalsa_scope`: `internal` | `contract`), `MetaType` (`eventsalsa_type`), `MetaBC` (`eventsalsa_bc`), `MetaContentType` (`eventsalsa_content_type`: `application/json` | `application/protobuf`), plus causation headers (`MetaTraceID`, `MetaCausationID`, `MetaEventID`).
- **Encryption keys:** `MetaEncryption` (`eventsalsa_encryption`: `none` | `entity` | `bucket` | `transit`), `MetaEncVersion` (`eventsalsa_enc_v`), `MetaEncScope` (`eventsalsa_enc_scope`), `MetaEncScopeID` (`eventsalsa_enc_scope_id`), `MetaEncKeyVersion` (`eventsalsa_enc_kv`), and (reserved for `transit`) `MetaEncKEKID` / `MetaEncWrappedDEK`.
- **Topic-independent AAD (`BuildAAD`):** Compute authenticated associated data exclusively via `messaging.BuildAAD(msg.UUID, msgType, bc)`. **Never** bind AAD to the physical transport topic name, because `forwarder` re-publishes rows from `watermill_outbox` onto destination topics while preserving `msg.UUID` and `Metadata`.
- **Causation propagation:** Forward `event_id` / `MetaEventID` and `trace_id` / `MetaTraceID` on `Message.Metadata` when publishing. In inbound Watermill subscribers, restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID`.

## 2. Outbox Defaults (`watermill-sql/v4`) & Relays

1. **Event-Sourced outbound relay vs. State-Based SQL outbox vs. multi-command ES policy:**
   - **Event-Sourced outbound contracts (`store` + `consumer`):** Publish integration contracts onto versioned `topic-per-event` topics via sequential `consumer.Reactor` relays tailing the event store instead of maintaining a separate SQL outbox table.
   - **Event-Sourced multi-command policies (`consumer.TxReactor`):** When a single event triggers multiple follow-up commands (e.g., `[CmdA, CmdB]`) or needs atomic checkpointing with outbox writes, implement `consumer.TxReactor` and inside `React(ctx, tx, event)` write command messages via `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` so all commands commit atomically with the consumer checkpoint. Each command topic subscribes independently on the router so one failing command retries or DLQs without re-running sibling commands or stalling the upstream cursor.
   - **State-Based (mandatory SQL outbox):** Persist aggregate state alongside `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` inside the exact same `pgx.Tx`, and run `forwarder.NewForwarder` inside your messaging setup to relay pending outbox rows to the broker.
2. **Import path & wrapper ack forwarding:**
   - `forwarder.NewPublisher` and `forwarder.NewForwarder` live in **`github.com/ThreeDotsLabs/watermill/components/forwarder`** (in `watermill`, **not** `watermill-sql/v4`).
   - When wrapping publishers/subscribers that enable `BlockPublishUntilSubscriberAck` (e.g., `gochannel`), always forward `msg.Ack()` / `msg.Nack()` across custom middleware and decorator wrappers so publishers never deadlock waiting for acks.
3. **Single-table `watermill_outbox` schema (`BYTEA` + `QueryExecModeExec`):**
   - Use `DefaultPostgreSQLSchema` with `GenerateMessagesTableName` pinned to one shared `watermill_outbox` table (instead of per-topic `watermill_<topic>` tables), **`InitializeSchema: false`** (and `AutoInitializeSchema: false` on publishers — SQL migrations own the schema).
   - Set **`GeneratePayloadType`** to return **`BYTEA`** so raw ciphertext, Protobuf binary, and JSON payloads share one uniform column format without base64-wrapping.
   - When pairing `watermill-sql/v4` PostgreSQL `metadata JSON` columns with `pgx.QueryExecModeExec`, adapt `[]byte` metadata arguments to `text` via a custom schema adapter because `QueryExecModeExec` encodes `[]byte` as `bytea`, which PostgreSQL rejects on `JSON` columns.
4. **Daily partitioning & 1-month default retention:**
   - Default `watermill_outbox` to **daily range partitioning on `created_at`** with **1-month retention** (overridable via `specs/**/infra.md`).
   - PostgreSQL requires every partition key column in the primary key: define **`PRIMARY KEY ("transaction_id", "offset", "created_at")`** on the partitioned table (matching `watermill-sql/v4`'s `(transaction_id, offset)` ordering plus `created_at`).
   - Drop expired daily partitions **only** after verifying every `watermill_offsets_*` consumer-group cursor has advanced past that partition's `created_at` upper bound.
5. **Verified `FOR UPDATE` multi-replica offset safety:**
   - Multiple `forwarder` replicas sharing one consumer group on `watermill_outbox` serialize safely via `watermill-sql/v4`'s `NextOffsetQuery` (`FOR UPDATE` lock on the consumer-group row) paired with the **pre-seeded zero offset row (`'0'`)** (`last_processed_transaction_id = '0'`) and `pg_snapshot_xmin(pg_current_snapshot())` visibility fencing. Always pre-seed the `'0'` row in migrations when `InitializeSchema: false`.
6. **Non-replayable queue opt-in (`PostgreSQLQueueSchema`):**
   - When replayability is not required and rows may be deleted on ack, `specs/**/infra.md` may opt into `watermill-sql/v4`'s `PostgreSQLQueueSchema` (note: it does not support consumer groups).
7. **Broker-routed policies & Inbound ACLs:**
   - **Cross-context contracts (`on contract ... via "<Inbound ACL>"`):** Subscribe via Watermill handlers in `<ctx>/infra/subscribers/` (contexts never tail another context's event store). Decode published contracts into local domain notices, call the pure `domain` policy, and dispatch onto `command.Bus`.
   - **Intra-context broker option:** Route same-context reactions through an internal Watermill topic when `specs/**/infra.md` requires key-partitioned concurrency or worker backpressure isolation instead of direct `consumer.Reactor` execution, honoring any explicit topic, partition-key, or DLQ settings declared there.
8. **Integration fixture reset (`resetDB`):** When truncating Watermill PostgreSQL tables between tests against a running subscriber or forwarder, truncate `watermill_offsets_*` **before** the outbox table and re-seed the zero offset (`'0'`) to avoid lock-order deadlocks.

## 3. Whole-Payload Envelope Encryption & Middleware Order

When queued commands or events carry sensitive data, never write plaintext payloads into `watermill_outbox`, broker topics, or DLQs:

- **`entity` stateful DEK:** Encrypt the entire payload under the subject's stateful DEK (`eventsalsa.dev/encryption/postgres`) using `messaging.BuildAAD(msg.UUID, msgType, bc)`. If decryption returns **`encryption.ErrKeyDestroyed`** (or missing destroyed subject key after erasure), **ack and skip cleanly** — never trigger retry exhaustion or a DLQ storm.
- **`bucket` stateful outbox DEK:** For sensitive messages without a single erasable entity subject, encrypt under a daily bucket scope (e.g., `outbox_day` / `YYYY-MM-DD`) and shred expired bucket keys when the corresponding daily partition is dropped.
- **`transit` stateless wrapped DEK:** Per-message wrapped DEKs (`MetaEncKEKID`, `MetaEncWrappedDEK`) are reserved for future cross-boundary stateless transport (tracked in `#206`).
- **Router middleware order (outermost-first):**
  1. `middleware.PoisonQueueWithFilter` (routes exhausted/permanent failures to `eventsalsa.poison` **before** decryption — guaranteeing the DLQ holds **ciphertext**, never plaintext)
  2. Bounded `middleware.Retry` (`ShouldRetry` skipping `command.IsRejected(err)` and permanent decode/contract/AAD-mismatch errors)
  3. `middleware.Recoverer`
  4. `SkipDestroyed` / `Decrypt` middleware (passes `EncryptionNone` through untouched, acks & skips `ErrKeyDestroyed`, decrypts `entity`/`bucket` using `BuildAAD(msg.UUID, msgType, bc)`)
  5. `Handler` (Note: `watermill v1.5.3` `AddNoPublisherHandler` expects `func(*message.Message) error` / `NoPublishHandlerFunc`)

## 4. Runnable Worker `cmd/` Entrypoints

- Every service that writes to a SQL outbox, configures a Watermill `forwarder` / `Router`, or runs a `consumer.Daemon` **must expose a runnable `cmd/` entrypoint** wired through `bootstrap/`.
- Either expose a dedicated `cmd/worker` alongside `cmd/server`, or run a unified `cmd/server` with explicit graceful start/shutdown lifecycle (and mode flags if split at runtime), documenting the chosen deployment topology in `specs/**/infra.md`.
- Library/wiring-only `bootstrap/` code with no `cmd/` entrypoint starting the `forwarder`, `Router`, and `consumer.Daemon` is incomplete and fails Oracle review.
