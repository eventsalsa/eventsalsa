# With Command Outbox & Envelope Encryption (`with-command-outbox`)

Reference helpers, runnable `cmd/worker` entrypoint, and live PostgreSQL integration test suite verifying the canonical `eventsalsa` Watermill messaging stack:

- Single-table `BYTEA` `outbox_messages` + `outbox_offsets` (`InitializeSchema: false`, `AutoInitializeSchema: false`, `pgx.QueryExecModeExec` `[]byte -> text` JSON metadata adapter)
- Daily range-partitioned `outbox_messages_partitioned` (`PRIMARY KEY ("transaction_id", "offset", "created_at")`) with lag-checked partition retention (`DropExpiredPartitions`)
- Atomic `consumer.TxReactor` command outboxing via `watermillsql.TxFromPgx(tx)` + `forwarder.NewPublisher`
- Whole-payload envelope encryption (`entity` and `bucket` stateful DEKs) using `eventsalsa.dev/cqrs/messaging` (`Envelope` + topic-independent `BuildAAD`)
- Non-mutating decrypt middleware mounted per subscriber handler inside `PoisonQueueWithFilter -> Retry -> Recoverer` so `eventsalsa.poison` retains ciphertext, crypto-shredded scopes ack and skip cleanly, and `forwarder.Forwarder` runs on an isolated router free of global poison/retry middleware
- `eventsalsa.dev/consumer/failure` (`failure.Permanent` / `failure.IsPermanent`) reused directly alongside `ShouldRetrySubscriberError` (exempting `context.Canceled`, `context.DeadlineExceeded`, and `command.IsRejected`)
- Runnable [`cmd/worker`](./cmd/worker/) entrypoint showcasing `command.DisallowNestedCommandMiddleware()`, `command.WithStrictOpaqueDispatch`, and `Worker` lifecycle management

## Running

```bash
# Unit tests (no Docker required)
go test -C cqrs/examples -race -count=1 ./with-command-outbox/...

# Live PostgreSQL integration matrix (#25–#40, requires Docker)
go test -C cqrs/examples -p 1 -v -race -count=1 -tags=integration ./with-command-outbox/...

# Run standalone worker entrypoint
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run -C cqrs/examples ./with-command-outbox/cmd/worker
```
