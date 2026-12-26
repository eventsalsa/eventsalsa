---
name: eventsalsa-watermill
description: Implement cross-context contracts, BYTEA SQL outboxes (outbox_messages / outbox_offsets), TxReactor command outboxes, envelope-encrypted queued messages, router/DLQ middleware ordering, causation propagation, and runnable cmd/ worker entrypoints with Watermill.
---

# Watermill Relays, Outboxes, Encryption & Workers (`eventsalsa-watermill`)

Per `eventsalsa-boundaries`, place inbound broker handlers (cross-BC Inbound ACLs and intra-BC broker-routed events or commands) in `<ctx>/infra/subscribers/`, `Router`/retry/poison/decrypt middleware wiring plus SQL outbox forwarders and query-mode schema adapters in `<ctx>/infra/messaging/` (injecting the outbox writer into `persistence/` or `reactors/` via `bootstrap` so `persistence/` never imports `messaging/`), and `domain/events` -> `*/public/events` relay encoding in `<ctx>/infra/reactors/` (never inside `persistence/`).

## 1. Unified Metadata Typology (`eventsalsa.dev/cqrs/messaging`)

Stamp canonical headers onto `Message.Metadata` using the pure-stdlib `eventsalsa.dev/cqrs/messaging` package (zero Watermill dependency):

- **Core keys:** `MetaKind` (`eventsalsa_kind`: `command` | `event`), `MetaScope` (`eventsalsa_scope`: `internal` | `contract`), `MetaType` (`eventsalsa_type`), `MetaBC` (`eventsalsa_bc`), `MetaContentType` (`eventsalsa_content_type`: `application/json` | `application/protobuf`), plus causation headers (`MetaTraceID` / `eventsalsa_trace_id`, `MetaCausationID` / `eventsalsa_causation_id`, `MetaEventID` / `eventsalsa_event_id`).
- **Encryption keys:** `MetaEncryption` (`eventsalsa_encryption`: `none` | `entity` | `bucket` | `transit`), `MetaEncVersion` (`eventsalsa_enc_v`), `MetaEncScope` (`eventsalsa_enc_scope`), `MetaEncScopeID` (`eventsalsa_enc_scope_id`), `MetaEncKeyVersion` (`eventsalsa_enc_kv`), and (reserved for `transit`) `MetaEncKEKID` / `MetaEncWrappedDEK`.
- **Topic-independent AAD (`BuildAAD`):** Compute authenticated associated data exclusively via `messaging.BuildAAD(msg.UUID, msgType, bc)`. **Never** bind AAD to the physical transport topic name, because `forwarder` re-publishes rows from `outbox_messages` onto destination topics while preserving `msg.UUID` and `Metadata`.
- **Causation propagation:** Forward `MetaEventID` (`eventsalsa_event_id`), `MetaCausationID` (`eventsalsa_causation_id`), and `MetaTraceID` (`eventsalsa_trace_id`) on `Message.Metadata` when publishing. In inbound Watermill subscribers, restore `TraceID` and `CausationID = meta[messaging.MetaEventID]` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID`.

## 2. Outbox Defaults (`watermill-sql/v4`) & Relays

1. **Event-Sourced outbound relay vs. State-Based SQL outbox vs. multi-command ES policy:**
   - **Event-Sourced outbound contracts (`store` + `consumer`):** Publish integration contracts onto versioned `topic-per-event` topics via sequential `consumer.Reactor` relays tailing the event store instead of maintaining a separate SQL outbox table.
   - **Event-Sourced multi-command policies (`consumer.TxReactor`):** When a single event triggers multiple follow-up commands (e.g., `[CmdA, CmdB]`) or needs atomic checkpointing with outbox writes, implement `consumer.TxReactor` and inside `React(ctx, tx, event)` write command messages via `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` so all commands commit atomically with the consumer checkpoint. Each command topic subscribes independently on the router so one failing command retries or DLQs without re-running sibling commands or stalling the upstream cursor.
   - **State-Based (mandatory SQL outbox):** Persist aggregate state alongside `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` inside the exact same `pgx.Tx`, and run `forwarder.NewForwarder` inside your messaging setup to relay pending outbox rows to the broker.
2. **Import path, ack forwarding & context lifetime:**
   - `forwarder.NewPublisher` and `forwarder.NewForwarder` live in **`github.com/ThreeDotsLabs/watermill/components/forwarder`** (in `watermill`, **not** `watermill-sql/v4`).
   - When wrapping publishers/subscribers that enable `BlockPublishUntilSubscriberAck` (e.g., `gochannel`), always forward `msg.Ack()` / `msg.Nack()` across custom middleware and decorator wrappers so publishers never deadlock waiting for acks.
   - Short-lived batch or message contexts passed from `consumer.Reactor` or `watermill-sql/v4` are canceled as soon as the handler returns; if a downstream transport preserves message context (for example `gochannel` with `PreserveContext: true`), detach with `context.WithoutCancel` before publishing so subscribers do not silently Nack on `context.Canceled`.
3. **Single-table `outbox_messages` & `outbox_offsets` schema (`BYTEA` + `QueryExecModeExec`):**
   - Pin `DefaultPostgreSQLSchema` with `GenerateMessagesTableName` returning `"outbox_messages"`, and pin `DefaultPostgreSQLOffsetsAdapter` with `GenerateMessagesOffsetsTableName` returning `"outbox_offsets"` (give each forwarder/consumer group a unique `consumer_group` name, e.g., `<bc>.outbox_forwarder`, since all groups share one `outbox_offsets` table).
   - Set **`InitializeSchema: false`** on subscribers and **`AutoInitializeSchema: false`** on publishers so SQL migrations own the schema.
   - Set **`GeneratePayloadType`** to return **`BYTEA`** so raw ciphertext, Protobuf binary, and JSON payloads share one uniform column format without base64-wrapping.
   - When pairing `watermill-sql/v4` PostgreSQL `metadata JSON` columns with `pgx.QueryExecModeExec`, adapt `[]byte` metadata arguments to `text` via a custom schema adapter because `QueryExecModeExec` encodes `[]byte` as `bytea`, which PostgreSQL rejects on `JSON` columns.
   - Verified unpartitioned default migration matching `watermill-sql/v4`:

     ```sql
     CREATE TABLE IF NOT EXISTS outbox_messages (
         "offset" BIGSERIAL,
         "uuid" VARCHAR(36) NOT NULL,
         "created_at" TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
         "payload" BYTEA DEFAULT NULL,
         "metadata" JSON DEFAULT NULL,
         "transaction_id" xid8 NOT NULL,
         PRIMARY KEY ("transaction_id", "offset")
     );

     CREATE TABLE IF NOT EXISTS outbox_offsets (
         consumer_group VARCHAR(255) NOT NULL,
         offset_acked BIGINT,
         last_processed_transaction_id xid8 NOT NULL,
         PRIMARY KEY (consumer_group)
     );
     ```

4. **Partitioning & retention (ask the user / `specs/**/infra.md`):**
   - Default `outbox_messages` to **unpartitioned** as shown above — do not introduce partitioning or retention jobs automatically.
   - **Remind the user** to decide in `specs/**/infra.md` whether `outbox_messages` needs partitioning or retention for expected volume.
   - If the user opts into daily range partitioning on `created_at`:
     - PostgreSQL requires the partition key in the primary key: use `PRIMARY KEY ("transaction_id", "offset", "created_at")`.
     - Note that `watermill-sql/v4`'s `SelectQuery` filters by `(transaction_id, offset)` and `pg_snapshot_xmin(pg_current_snapshot())`, **not** `created_at`, so partitioning provides cheap `DROP TABLE` retention rather than read-time pruning.
     - Note that `pg_partman`'s built-in age-based retention does **not** check `outbox_offsets` lag; drop expired partitions only after verifying no consumer group lags inside them.
5. **Verified `FOR UPDATE` multi-replica offset safety:**
   - Multiple `forwarder` replicas sharing one consumer group on `outbox_messages` serialize safely via `watermill-sql/v4`'s `NextOffsetQuery` (`FOR UPDATE` lock on the consumer-group row) paired with the zero offset row (`last_processed_transaction_id = '0'`) and `pg_snapshot_xmin(pg_current_snapshot())` visibility fencing.
   - Even when `InitializeSchema: false`, `Subscriber.Subscribe` automatically runs `OffsetsAdapter.BeforeSubscribingQueries` (`INSERT INTO outbox_offsets ... VALUES ($1, 0, '0') ON CONFLICT DO NOTHING`); pre-seeding `'0'` in migrations is harmless and helpful after `resetDB`.
6. **Non-replayable queue opt-in (`PostgreSQLQueueSchema`):**
   - When replayability is not required and rows may be deleted on ack, `specs/**/infra.md` may opt into `watermill-sql/v4`'s `PostgreSQLQueueSchema` (note: it does not support consumer groups).
7. **Broker-routed policies & Inbound ACLs:**
   - **Cross-context contracts (`on contract ... via "<Inbound ACL>"`):** Subscribe via Watermill handlers in `<ctx>/infra/subscribers/` (contexts never tail another context's event store). Decode published contracts into local domain notices, call the pure `domain` policy, and dispatch onto `command.Bus`. Validate inbound broker payloads fail-closed before domain dispatch (never letting zero-value defaults drive state transitions) and store raw poison payloads as `BYTEA` rather than typed `JSONB`.
   - **Intra-context broker option:** Route same-context reactions through an internal Watermill topic when `specs/**/infra.md` requires key-partitioned concurrency or worker backpressure isolation instead of direct `consumer.Reactor` execution, honoring any explicit topic, partition-key, or DLQ settings declared there.
8. **Integration fixture reset (`resetDB`):** When truncating Watermill PostgreSQL tables between tests against a running subscriber or forwarder, truncate `outbox_offsets` **before** `outbox_messages` and re-seed the zero offset (`'0'`) to avoid lock-order deadlocks.

## 3. Whole-Payload Envelope Encryption & Middleware Order

When queued commands or events carry sensitive data, never write plaintext payloads into `outbox_messages`, broker topics, or DLQs:

- **`entity` stateful DEK:** Encrypt the entire payload under the subject's stateful DEK (`eventsalsa.dev/encryption/postgres`) using `messaging.BuildAAD(msg.UUID, msgType, bc)`. Because `GetKey` and `GetActiveKey` return **`encryption.ErrKeyNotFound`** after `DestroyKeys` (only `CreateKey`, `RotateKey`, and explicit `IsDestroyed` checks surface `encryption.ErrKeyDestroyed`), verify `keyStore.IsDestroyed(ctx, conn, scope, scopeID)` when distinguishing erased subjects from unexpected missing keys; **ack and skip erased subjects cleanly** instead of triggering retry exhaustion or a DLQ storm.
- **`bucket` stateful outbox DEK:** For sensitive messages without a single erasable entity subject, encrypt under a daily bucket scope (e.g., `outbox_day` / `YYYY-MM-DD`) and shred expired bucket keys when that day's retention window expires (or its partition is dropped, if partitioned).
- **`transit` stateless wrapped DEK:** `MetaEncryption: transit` (`MetaEncKEKID`, `MetaEncWrappedDEK`) is reserved for **whole-payload** stateless transit messages (using `envelope.Seal` / `envelope.Open` with `messaging.BuildAAD`). Cross-BC Proto contracts that embed a field-level `SealedPayload` sub-message keep the outer Watermill message at `MetaEncryption: none` so keys are not duplicated across headers and payload; see `eventsalsa-encryption` §7.
- **Router middleware order (outermost-first):**
  1. **Dead-letter / poison boundary** (`middleware.PoisonQueueWithFilter`, routing to a durable `eventsalsa.poison` sink with replay capability — rather than an in-memory channel — **before** decryption, guaranteeing the DLQ holds **ciphertext**, never plaintext; where ciphertext cannot be preserved, keep poison/DLQ payloads metadata-only so no decrypted PII payloads are retained). Route **every** failure that escapes bounded retries—domain rejections, malformed or unparseable payloads, contract/encryption errors, and retry exhaustion—to the durable poison sink, exempting **only** cancellation, shutdown, and timeout so the broker can redeliver after restart. Never restrict dead-lettering to domain rejections alone, and guard raw broker messages against missing/empty metadata so malformed payloads cannot crash the poison path into a retry loop. **Forwarder scoping:** global `router.AddMiddleware(...)` wraps the SQL outbox `forwarder.Forwarder` handler too — attaching poison or retry middleware globally can strip payloads and ACK committed `outbox_messages` rows, silently dropping them permanently. Scope poison and retry middleware per subscriber handler (`handler.AddMiddleware(...)`), or isolate `forwarder.Forwarder` on its own `Router`.
  2. Bounded `middleware.Retry` (`ShouldRetry` exempting `context.Canceled` and `context.DeadlineExceeded` alongside `failure.IsPermanent(err)`, `command.IsRejected(err)`, permanent decode/contract/AAD-mismatch errors, and unrecoverable `encryption.ErrKeyNotFound` after historical KEK checks to avoid pointless retries on shutdown, timeouts, or permanent failures)
  3. `middleware.Recoverer`
  4. `SkipDestroyed` / `Decrypt` middleware (passes `EncryptionNone` through untouched, acks & skips erased `entity` subjects when `GetKey`/`GetActiveKey` returns `ErrKeyNotFound` and `IsDestroyed` reports `true`, decrypts `entity`/`bucket` using `BuildAAD(msg.UUID, msgType, bc)`). Clone the message (`msg.Copy()`) before replacing `Payload` with decrypted bytes so outer `PoisonQueueWithFilter` retains the original encrypted payload on downstream failures. When sharing a `Router` with `forwarder.NewForwarder`, attach decrypt/envelope middleware **per consumer handler** (`handler.AddMiddleware(...)`) rather than globally via `router.AddMiddleware(...)`, because the forwarder's internal handler processes outer envelopes that lack application metadata headers.
  5. `Handler` (Note: `watermill v1.5.3` `AddNoPublisherHandler` expects `func(*message.Message) error` / `NoPublishHandlerFunc`)

## 4. Runnable Worker `cmd/` Entrypoints

- Every service that writes to a SQL outbox, configures a Watermill `forwarder` / `Router`, or runs a `consumer.Daemon` **must expose a runnable `cmd/` entrypoint** wired through `bootstrap/`.
- Supervise concurrent worker loops (outbox forwarders, broker consumers, event-store daemons) together so a fatal error in one cancels sibling loops and exits rather than silently hanging.
- Either expose a dedicated `cmd/worker` alongside `cmd/server`, or run a unified `cmd/server` with explicit graceful start/shutdown lifecycle (and mode flags if split at runtime), documenting the chosen deployment topology in `specs/**/infra.md`.
- Library/wiring-only `bootstrap/` code with no `cmd/` entrypoint starting the `forwarder`, `Router`, and `consumer.Daemon` is incomplete and fails Oracle review.
