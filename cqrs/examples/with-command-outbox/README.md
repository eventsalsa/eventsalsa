# With Command Outbox & Envelope Encryption (`with-command-outbox`)

Reference helpers and live PostgreSQL integration test suite verifying the canonical `eventsalsa` Watermill messaging stack:

- Single-table `BYTEA` `outbox_messages` + `outbox_offsets` (`InitializeSchema: false`, `AutoInitializeSchema: false`, `pgx.QueryExecModeExec` `[]byte -> text` JSON metadata adapter)
- Daily range-partitioned `outbox_messages_partitioned` (`PRIMARY KEY ("transaction_id", "offset", "created_at")`) with lag-checked partition retention (`DropExpiredPartitions`)
- Atomic `consumer.TxReactor` command outboxing via `watermillsql.TxFromPgx(tx)` + `forwarder.NewPublisher`
- Whole-payload envelope encryption (`entity` and `bucket` stateful DEKs) using `eventsalsa.dev/cqrs/messaging` (`Envelope` + topic-independent `BuildAAD`)
- Non-mutating decrypt middleware mounted inside `PoisonQueueWithFilter -> Retry -> Recoverer` so `eventsalsa.poison` retains ciphertext and crypto-shredded scopes (`ErrKeyDestroyed` tombstone) ack and skip cleanly
- Runnable `Worker` lifecycle coordinating `forwarder`, `message.Router`, and `consumer.Daemon`

## Running

```bash
# Unit tests (no Docker required)
go -C cqrs/examples test -race -count=1 ./with-command-outbox/...

# Live PostgreSQL integration matrix (#25–#40, requires Docker)
go -C cqrs/examples test -p 1 -v -race -count=1 -tags=integration ./with-command-outbox/...
```
