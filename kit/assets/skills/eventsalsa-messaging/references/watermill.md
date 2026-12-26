# Watermill Outbox, Envelope Middleware & Worker Reference

Idiomatic Go adoption of `github.com/ThreeDotsLabs/watermill`, `github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql`, and `github.com/ThreeDotsLabs/watermill/components/forwarder` paired with `eventsalsa.dev/cqrs/messaging`.

## 1. Migration-Owned `BYTEA` Outbox Schema

Disable library auto-DDL (`InitializeSchema: false` on subscribers, `AutoInitializeSchema: false` on publishers) so migrations own the schema with `BYTEA` payloads:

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

## 2. Canonical Envelope Publishing & Context Detachment

```go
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

Bind transactional publishers inside `pgx.Tx` with `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher(...)` (`github.com/ThreeDotsLabs/watermill/components/forwarder`).

## 3. Whole-Payload Encryption: `bucket` vs. `erasable`

Never conflate daily `bucket` scopes with subject-scoped `erasable` scopes:

- **Daily `bucket` scope (`outbox_day` / `YYYY-MM-DD`):** Creating the day's bucket key when `GetActiveKey` returns `encryption.ErrKeyNotFound` is valid because bucket keys are operational and rotated/shredded on retention expiry.
- **Subject `erasable` scope:** Call `keyStore.GetActiveKey` only—**never** call `CreateKey` on `ErrKeyNotFound` (which would resurrect a destroyed subject key). Fail closed or skip per `eventsalsa-encryption`.

Encrypt payloads using topic-independent `messaging.BuildAAD(msgUUID, msgType, bc)`.

## 4. Consumer Middleware Order, `orig.Copy()` & Durable DLQ

Attach consumer middlewares **per subscriber handler** (`handler.AddMiddleware(...)`) or run `forwarder.NewForwarder` on its **own separate `*message.Router`** so global router middleware never wraps the outbox forwarder.

Keep the durable poison sink isolated from source-stream deduplication (for example, a dedicated SQL `poison_messages` table with `BYTEA` payload or a separate DLQ stream that does not reuse deduplicated source message IDs), and guard against missing or empty metadata so malformed messages land reliably without retrying forever.

```go
poisonMW, err := middleware.PoisonQueueWithFilter(poisonSink, poisonTopic, func(err error) bool {
	return err != nil &&
		!errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded)
})
if err != nil {
	return err
}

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

// Mount outermost-first on each subscriber handler:
handler.AddMiddleware(poisonMW, retryMW.Middleware, middleware.Recoverer, decryptMW)
```

Inside `decryptMW`, always clone `orig` before replacing `Payload` so outer `PoisonQueueWithFilter` preserves the original ciphertext on downstream failures:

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
			// Clone so outer poison middleware retains ciphertext, never plaintext.
			decrypted := orig.Copy()
			decrypted.Payload = plaintext
			decrypted.SetContext(ctx)
			return next(decrypted)
		}
	}
}
```

## 5. Isolated Forwarder Router & Fail-Fast Worker Supervision

```go
runCtx, cancel := context.WithCancel(ctx)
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
start("forwarder-router", forwarderRouter.Run) // dedicated router free of subscriber middleware
start("event-daemon", daemon.Start)

wg.Wait()
close(errCh)

var combined error
for err := range errCh {
	combined = errors.Join(combined, err)
}
return combined
```
