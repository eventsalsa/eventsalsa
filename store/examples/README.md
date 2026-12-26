# eventsalsa/store Examples

Runnable examples live in this standalone submodule (`eventsalsa.dev/store/examples`) and are linked locally to `eventsalsa.dev/store` via `go.mod`.

## Examples

### [`basic/`](./basic/)

Demonstrates core PostgreSQL event store workflows:

- Bootstrapping schema directly with `migrations.SQL`
- Configuring `postgres.NewStoreConfig` options (`WithEventsTable`, `WithStreamHeadsTable`, `WithNotifyChannel`, `WithLogger`)
- Setting `TraceID` and `CausationID` on appended events
- Handling `store.ErrOptimisticConcurrency` and `store.ErrDuplicateEventID`
- Reading full, bounded, and open-ended `ReadStream` version ranges
- Polling with `GetHead` and paginating with composite `store.Cursor` values
- Safely formatting short stream IDs

Run against a local PostgreSQL instance (override DSN with `DATABASE_URL`):

```bash
cd store/examples
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable" \
  go run ./basic
```

### [`eventmap-codegen/`](./eventmap-codegen/)

Demonstrates `eventmap-gen` code generation across two generated packages:

- [`infra/persistence/`](./eventmap-codegen/infra/persistence/) — generated with `-upcast UserRegistered.v1->v2`, showcasing `Upcasters`, `NewDecoder`, `DecodeWith`, `FromESEventAs[T]`, `MarshalEvent`, fail-closed legacy decoding for upcasted events, and blank causal ID validation (`store.ErrEmptyTraceID` / `store.ErrEmptyCausationID`)
- [`infra/codec/`](./eventmap-codegen/infra/codec/) — generated with `-custom UserRegistered.Email`, showcasing `FieldCodec`, `CustomCodecs`, `NewCodec[D]`, `(*Codec[D]).Encode`, and `DecodeAs[T, D]`

Regenerate mapping code and run:

```bash
cd store/examples
go generate ./...
go run ./eventmap-codegen
```

## Testing

Unit tests (no Docker required):

```bash
cd store/examples
GOWORK=off go test -race -count=1 ./...
```

Integration tests (uses `testcontainers-go/modules/postgres`; requires Docker):

```bash
cd store/examples
GOWORK=off go test -p 1 -v -race -count=1 -tags=integration ./...
```

From `store/`, `make test-unit` and `make test-integration` run both the main module and `examples/`.
