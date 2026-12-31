# Watermill Relay, Outbox, Transport Boundary & Worker Reference

Idiomatic, broker-agnostic Go adoption of `github.com/ThreeDotsLabs/watermill`, `github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql`, and `github.com/ThreeDotsLabs/watermill/components/forwarder` paired with `eventsalsa.dev/cqrs/messaging` and `eventsalsa.dev/dlq`.

## 1. Publication Patterns, Channel Topology & Platform Boundary

| Workload | Publication Pattern | Durable Cursor / Atomicity |
| :--- | :--- | :--- |
| Event-Sourced outbound contracts & stateless broker-routed policies | Direct `consumer.Reactor` → broker `message.Publisher` in `<ctx>/infra/reactors/` | `consumer_checkpoints` (`WithStartFromHead()`) — no SQL outbox |
| State-Based outbound contracts & async commands | Transactional `watermill-sql` outbox + isolated `forwarder.Forwarder` | Aggregate `pgx.Tx` |
| Event-Sourced `TxReactor` policies committing local SQL state + outbound publish | Transactional `watermill-sql` outbox + isolated `forwarder.Forwarder` | `TxReactor` `pgx.Tx` |

| Channel Archetype | `cqrs/messaging` Identity | Stream / Delivery Semantics | Payload & Topic Ownership |
| :--- | :--- | :--- | :--- |
| Cross-BC integration events | `KindEvent` + `ScopeContract` | Fan-out retained stream (`0..N` independent consumer groups, replayable) | Protobuf (`application/protobuf`); `<ctx>/public/events/vN/topics.go` (or `<ctx>/public/topics.go`) |
| Async commands | `KindCommand` + `ScopeInternal` or `ScopeContract` | Point-to-point work queue (single owning consumer group, competing consumers) | Protobuf for `ScopeContract`; opt-in internal encoding for `ScopeInternal` |
| Private intra-BC subjects | `ScopeInternal` | Isolated namespace matching event or command semantics | Opt-in internal encoding (e.g., `application/json` or Protobuf); `<ctx>/infra/messaging/` |

- **Platform boundary:** Extracting shared broker Pub/Sub wrappers, raw-binary marshalers, header sanitization, and canonical envelope/OTel/DLQ/decrypt middleware into `platform/messaging/` is recommended when multiple bounded contexts share messaging plumbing (per `eventsalsa-boundaries`), keeping `<ctx>/infra/messaging/` thin over Watermill `Publisher`/`Subscriber`/`Router`.
- **IaC-owned broker topology:** Provision streams, topics, exchanges, retention policies, and consumer groups declaratively outside runtime application constructors (disabling library auto-creation just like `InitializeSchema: false` on SQL outboxes).

## 2. Event-Sourced Direct Relay (`consumer.Reactor` → Broker)

Relay settled domain events straight from the event store onto versioned contract topics without duplicating them into a SQL outbox:

```go
package reactors

import (
	"context"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

type OrderRelay struct {
	pub    message.Publisher
	decode func(store.PersistedEvent) (any, error) // generated eventmap-gen decoder
}

func (r *OrderRelay) Name() string { return "ordering.reactor.order_relay" }

func (r *OrderRelay) React(ctx context.Context, pe store.PersistedEvent) error {
	ev, err := r.decode(pe)
	if err != nil {
		return err
	}
	pb, topic, msgType, ok, err := toContract(ev) // translate local event -> *eventsv1.<Event>
	if err != nil || !ok {
		return err
	}
	payload, err := proto.Marshal(pb)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", msgType, err)
	}
	env := messaging.Envelope{
		Kind:        messaging.KindEvent,
		Scope:       messaging.ScopeContract,
		Type:        msgType,
		BC:          "ordering",
		ContentType: messaging.ContentTypeProtobuf,
		CausationID: pe.EventID.String(),
		EventID:     pe.EventID.String(),
		Encryption:  messaging.EncryptionNone, // wrap @encrypt fields in SealedPayload per eventsalsa-encryption
	}
	if pe.TraceID.Valid {
		env.TraceID = pe.TraceID.String
	}
	return PublishEnvelope(ctx, r.pub, topic, pe.EventID.String(), env, payload)
}
```

Register relays with `consumer.WithStartFromHead()` (the `consumer.Reactor` default) so attaching a relay to an established event store does not flood downstream subscribers with historical events. On fresh environments, await `Daemon.WaitReady` before admitting live traffic so the initial head cursor exists. Run intentional historical backfills as deliberate, human-coordinated operations (such as a backfill job or snapshot sync) rather than defaulting live relays to start from the beginning.

## 3. Migration-Owned `BYTEA` SQL Outbox (State-Based & `TxReactor` Policies)

Use this SQL outbox only for State-Based bounded contexts or Event-Sourced `TxReactor` policies that must commit local SQL state and outbound messages in one transaction. Disable library auto-DDL (`InitializeSchema: false` on subscribers, `AutoInitializeSchema: false` on publishers) so migrations own the schema with `BYTEA` payloads:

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

- **Daily range partitioning (opt-in via `specs/**/infra.md` only):** Include `"created_at"` in `PRIMARY KEY ("transaction_id", "offset", "created_at")`. Drop expired partitions only after checking that no consumer group in `outbox_offsets` lags inside them (age-based retention alone does not check cursor lag). Note that `watermill-sql/v4`'s `SelectQuery` filters by `(transaction_id, offset)` rather than `created_at`, so daily partitioning enables cheap `DROP TABLE` retention rather than read-time pruning.
- **Integration fixture reset:** When truncating Watermill PostgreSQL tables between tests against a running subscriber or forwarder, truncate `outbox_offsets` **before** `outbox_messages` and re-seed the `'0'` offset row to avoid lock-order deadlocks.
- **`pgx.QueryExecModeExec` metadata adapter:** When pairing `watermill-sql/v4` `metadata JSON` columns with `pgx.QueryExecModeExec`, wrap `DefaultPostgreSQLSchema.InsertQuery` to convert marshaled `[]byte` metadata args to `string` so `pgx` encodes text instead of `bytea`.

```go
type TextMetadataSchema struct {
	watermillsql.DefaultPostgreSQLSchema
}

func NewOutboxSchema(table string) TextMetadataSchema {
	return TextMetadataSchema{
		DefaultPostgreSQLSchema: watermillsql.DefaultPostgreSQLSchema{
			GenerateMessagesTableName: func(string) string { return table },
			GeneratePayloadType:       func(string) string { return "BYTEA" },
		},
	}
}

func (s TextMetadataSchema) InsertQuery(params watermillsql.InsertQueryParams) (watermillsql.Query, error) {
	q, err := s.DefaultPostgreSQLSchema.InsertQuery(params)
	if err != nil {
		return watermillsql.Query{}, err
	}
	// Each row emits (uuid, payload, metadata).
	for i := 2; i < len(q.Args); i += 3 {
		if b, ok := q.Args[i].([]byte); ok {
			q.Args[i] = string(b)
		}
	}
	return q, nil
}
```

Bind transactional publishers inside `pgx.Tx` with `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher(...)` (`github.com/ThreeDotsLabs/watermill/components/forwarder`).

## 4. Broker Transport Framing, Header Sanitization & `PublishEnvelope`

At the broker adapter marshaler boundary (shared in `platform/messaging/` when used across multiple bounded contexts):

- **Symmetric raw-binary framing:** Write `msg.Payload` verbatim as opaque wire bytes (Protobuf public contracts, opt-in internal payloads, or ciphertext) and map `msg.UUID` and `msg.Metadata` symmetrically to native broker headers instead of wrapping messages in JSON/Gob envelopes.
- **Reserved-header sanitization:** Strip or reject broker-reserved header prefixes/keys (such as `Nats-` or equivalent broker-managed headers) on publish, forward, and redrive so stale transport headers never leak across hops.

```go
func SanitizeHeaders(meta message.Metadata, isReserved func(string) bool) message.Metadata {
	clean := make(message.Metadata, len(meta))
	for k, v := range meta {
		if isReserved != nil && isReserved(k) {
			continue
		}
		clean[k] = v
	}
	return clean
}

func PublishEnvelope(
	ctx context.Context,
	pub message.Publisher,
	topic, msgUUID string,
	env messaging.Envelope,
	payload []byte,
) error {
	msg := message.NewMessage(msgUUID, payload)
	// Detach from short-lived Reactor/SQL batch contexts when a transport preserves msg.Context().
	msg.SetContext(context.WithoutCancel(ctx))
	if err := env.ApplyToMap(msg.Metadata); err != nil {
		return err
	}
	return pub.Publish(topic, msg)
}
```

### Whole-Payload Encryption: `bucket` vs. `erasable`

Never conflate daily `bucket` scopes with subject-scoped `erasable` scopes:

- **Daily `bucket` scope (`outbox_day` / `YYYY-MM-DD`):** Creating the day's bucket key when `GetActiveKey` returns `encryption.ErrKeyNotFound` is valid because bucket keys are operational and rotated/shredded on retention expiry.
- **Subject `erasable` scope:** Call `keyStore.GetActiveKey` only—**never** call `CreateKey` on `ErrKeyNotFound` (which would resurrect a destroyed subject key). Fail closed or skip per `eventsalsa-encryption`.

Encrypt payloads using topic-independent `messaging.BuildAAD(msgUUID, msgType, bc)`.

## 5. Consumer Middleware Order, `orig.Copy()` & Unified `eventsalsa-dlq`

Attach consumer middlewares **per subscriber handler** (`handler.AddMiddleware(...)`) and run any `forwarder.NewForwarder` on its **own separate `*message.Router`** so global router middleware never wraps the outbox forwarder.

Route broker consumer dead-letters into the bounded context's `eventsalsa.dev/dlq` API via `NewWatermillDLQMiddleware` and `NewWatermillRedriver` (see `eventsalsa-dlq/references/dlq.md`) rather than maintaining a separate poison-sink system. Guard against missing or empty metadata so malformed messages capture reliably without retrying forever.

```go
retryMW := middleware.Retry{
	MaxRetries:          3,
	InitialInterval:     100 * time.Millisecond,
	MaxInterval:         1 * time.Second,
	Multiplier:          2,   // watermill v1.5.3 overwrites backoff defaults with 0 if omitted
	RandomizationFactor: 0.5, // enables jitter instead of flat InitialInterval retries
	ShouldRetry: func(p middleware.RetryParams) bool {
		return p.Err != nil &&
			!errors.Is(p.Err, context.Canceled) &&
			!errors.Is(p.Err, context.DeadlineExceeded) &&
			!command.IsRejected(p.Err) &&
			!failure.IsPermanent(p.Err)
	},
}

// Mount outermost-first on each subscriber handler using the BC's eventsalsa.dev/dlq middleware:
handler.AddMiddleware(dlqMW, retryMW.Middleware, middleware.Recoverer, decryptMW)
```

- **Subject scrubbing:** Populate `dlq.NewEntry.SubjectID` from canonical envelope metadata (`messaging.MetaEncScopeID` for entity-encrypted messages, falling back to an explicitly stamped subject header) so `ScrubBySubject` covers broker-originated poison uniformly.
- **Redrive invariants:** Strip broker-reserved headers, ensure the broker assigns a fresh deduplication ID so broker dedup windows do not silently drop replays, and preserve the immutable logical message ID bound into `messaging.BuildAAD` so encrypted payloads remain decryptable after replay.

Inside `decryptMW`, always clone `orig` before replacing `Payload` so the outer DLQ middleware records the original ciphertext on downstream failures:

```go
func NewDecryptMiddleware(envEngine *envelope.Envelope, keyStore *encpostgres.Store, pool *pgxpool.Pool) message.HandlerMiddleware {
	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(orig *message.Message) ([]*message.Message, error) {
			env, err := messaging.ParseFromMap(orig.Metadata)
			if err != nil {
				return nil, failure.Permanent(err)
			}
			if env.Encryption == messaging.EncryptionNone {
				return next(orig)
			}
			if env.Encryption != messaging.EncryptionEntity && env.Encryption != messaging.EncryptionBucket {
				return nil, failure.Permanent(fmt.Errorf("unsupported encryption mode %q", env.Encryption))
			}
			ctx := orig.Context()
			key, err := keyStore.GetKey(ctx, pool, env.Enc.Scope, env.Enc.ScopeID, env.Enc.KeyVersion)
			if errors.Is(err, encryption.ErrKeyNotFound) {
				destroyed, checkErr := keyStore.IsDestroyed(ctx, pool, env.Enc.Scope, env.Enc.ScopeID)
				if checkErr != nil {
					return nil, checkErr
				}
				if destroyed {
					return nil, nil // Ack & skip tombstoned entity scope (expired bucket keys deleted via DeleteKeys return false -> DLQ).
				}
				// Confirm historical KEKs remain mounted before treating non-destroyed ErrKeyNotFound as permanent poison.
				return nil, failure.Permanent(err)
			}
			if err != nil {
				return nil, err
			}
			aad, err := messaging.BuildAAD(orig.UUID, env.Type, env.BC)
			if err != nil {
				return nil, failure.Permanent(err)
			}
			sess, err := envEngine.OpenSession(ctx, key)
			if err != nil {
				return nil, err // keep transient KMS/network unwrap errors retryable
			}
			defer sess.Close()
			plaintext, err := sess.Decrypt(orig.Payload, aad)
			if err != nil {
				return nil, failure.Permanent(err) // AEAD/ciphertext/AAD mismatch
			}
			// Clone so outer DLQ middleware retains ciphertext, never plaintext.
			decrypted := orig.Copy()
			decrypted.Payload = plaintext
			decrypted.SetContext(ctx)
			return next(decrypted)
		}
	}
}
```

## 6. Shared Connection Lifecycle, Isolated Forwarder Router & Fail-Fast Worker Supervision

`bootstrap/` opens the single shared broker connection/client and wires `consumerRouter`, `daemon`, and (when a SQL outbox is used) an isolated `forwarderRouter`. The runnable `cmd/` entrypoint (unified server or dedicated worker) owns `signal.NotifyContext`, supervises all active loops together, waits for drain, and closes the shared broker connection and database pools on exit:

```go
defer brokerConn.Close() // runs after wg.Wait() drains in-flight handlers

runCtx, cancel := context.WithCancel(sigCtx)
defer cancel()

var wg sync.WaitGroup
errCh := make(chan error, 3)

start := func(name string, fn func(context.Context) error) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := fn(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("%s: %w", name, err)
			cancel() // cancel sibling loops immediately on fatal error
		}
	}()
}

start("consumer-router", consumerRouter.Run)
start("event-daemon", daemon.Start)
if forwarderRouter != nil {
	start("forwarder-router", forwarderRouter.Run) // dedicated router free of subscriber middleware
}

wg.Wait()
close(errCh)

var combined error
for err := range errCh {
	combined = errors.Join(combined, err)
}
return combined
```
