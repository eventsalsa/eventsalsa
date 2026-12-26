# eventsalsa/encryption examples

Runnable examples demonstrating envelope encryption, GDPR crypto-shredding, blind indexing, DEK rotation, batch KEK migration, and reusable scope cleanup.

> This directory is a separate internal Go module (`eventsalsa.dev/encryption/examples`) with a local `replace eventsalsa.dev/encryption => ../` directive so it runs against the workspace checkout without modifying published modules.

## Examples

| Example | Storage | Demonstrates |
| :--- | :--- | :--- |
| [`basic/`](basic/main.go) | In-memory | `kek/local` (`local.NewKeyringFromMap` + `encryption.ZeroBytes`), `kek.NewCachingKeyring`, single-shot `EncryptString`/`DecryptString`, reusable `envelope.Session`, and stateless `envelope.Seal`/`Open` (`SealedBlob`) |
| [`pii/`](pii/main.go) | PostgreSQL | `postgres.DefaultConfig()`, transactional `store.CreateKey`, `hash.NewHMACHasher` blind indexing, `store.DestroyKeys` (permanent tombstone), `CachingKeyring.Invalidate()`, blind index scrubbing, `store.IsDestroyed`, `encryption.ErrKeyDestroyed`, and redacted zero-decode on `encryption.ErrKeyNotFound` |
| [`secrets/`](secrets/main.go) | PostgreSQL | `postgres.DefaultConfig()`, `store.RotateKey` with historical audit reads, `postgres.RewrapKeys` (`DryRun` + batched KEK migration + retiring the old KEK), and `store.DeleteKeys` (reusable scope without tombstone) |

Shared PostgreSQL connection and migration setup lives in [`internal/pgutil/`](internal/pgutil/pgutil.go).

## Running

Run commands from `encryption/examples/`:

```bash
go run ./basic
go run ./pii
go run ./secrets
```

PostgreSQL examples use `DATABASE_URL` when set; otherwise they start an ephemeral `postgres:16-alpine` container via `testcontainers-go` (Docker required). Each run uses unique generated IDs so repeated runs against a persistent database succeed cleanly.

## Tests

```bash
# Unit tests (no Docker required)
go test -race -count=1 ./...

# Integration tests (uses DATABASE_URL or ephemeral Docker PostgreSQL)
go test -p 1 -v -race -count=1 -tags=integration ./...
```

## Schema Migrations & Production KMS Providers

The examples use `kek/local` for self-contained execution. For production deployments:

- **Generate SQL migrations** with [`cmd/migrate-gen`](../cmd/migrate-gen/main.go):
  ```bash
  go run eventsalsa.dev/encryption/cmd/migrate-gen -output migrations
  # Or specify custom schema/table or print to stdout:
  go run eventsalsa.dev/encryption/cmd/migrate-gen -schema infrastructure -table encryption_keys -stdout
  ```
- **AWS KMS** (`eventsalsa.dev/encryption/kek/awskms`): `awskms.NewWrapper` with native server-side `ReEncrypt` support for `postgres.RewrapKeys`.
- **Google Cloud KMS** (`eventsalsa.dev/encryption/kek/gcpkms`): `gcpkms.NewWrapper` with end-to-end Castagnoli CRC32C verification.
