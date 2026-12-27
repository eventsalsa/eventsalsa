---
title: Encryption
description: Secure event payloads with KMS-native envelope encryption, stateless PostgreSQL key management, GDPR crypto-shredding, and key rotation.
---

`eventsalsa.dev/encryption` provides KMS-native envelope encryption and key management for event-sourced systems in Go.

In event-sourced architectures, event stores are append-only and immutable. Once sensitive data (such as personally identifiable information (PII) or operational credentials) is written to an event log in cleartext, removing or altering it later requires rewriting history. `eventsalsa.dev/encryption` addresses this challenge with a decoupled two-tier encryption model that supports Cloud KMS and local Key Encryption Keys (KEKs), GDPR crypto-shredding, secret key rotation, batch KEK rewrapping, and deterministic blind indexing.

`eventsalsa.dev/encryption` is completely standalone. It does not depend on `eventsalsa.dev/store` or `eventsalsa.dev/consumer`, so it integrates directly into existing database workflows, event sourcing frameworks, or custom storage layers.

:::caution
Decide how sensitive fields will be protected before an event schema is deployed to production. Because event streams are immutable, changing encryption strategies after cleartext data has been persisted is expensive and complex.
:::

## How envelope encryption works

Envelope encryption protects application data using a two-tier key hierarchy:

1. **Key Encryption Keys (KEKs)**: Long-lived master keys managed via `kek.Wrapper` and `kek.Keyring`. KEKs can reside inside Cloud KMS providers (**AWS KMS** or **Google Cloud KMS**) where raw key material never leaves the hardware security boundary, or in local process memory (`kek/local`) loaded from secret mounts. KEKs wrap and unwrap Data Encryption Keys.
2. **Data Encryption Keys (DEKs — Scope Keys)**: Symmetric 256-bit keys generated per `(scope, scopeID)` namespace (e.g., `("user_pii", "user-123")` or `("api_token", "stripe")`). Each wrapped DEK is cryptographically bound to its `(scope, scopeID, keyVersion)` tuple via canonical Additional Authenticated Data (`KeyScope.AAD()`) and stored in PostgreSQL (`postgres.Store`).

The runtime flow separates key persistence, KEK wrapping, and local symmetric AEAD encryption:

- **Key creation (`postgres.Store.CreateKey`)**:
  1. Generates a random 256-bit DEK in memory.
  2. Wraps the DEK using the active KEK in `kek.Keyring`, binding `KeyScope{Scope, ScopeID, KeyVersion: 1}.AAD()` into the authentication tag so the wrapped DEK cannot be transplanted across database rows.
  3. Zeroes the plaintext DEK in RAM and persists the wrapped `encryption.EncryptedKey` in PostgreSQL.
- **Encrypting and decrypting payloads (`envelope.Envelope` & `envelope.Session`)**:
  1. Fetch or create the `*encryption.EncryptedKey` from `postgres.Store` using your `pgx` pool, connection, or transaction.
  2. For single-value operations, call `env.Encrypt` / `env.Decrypt` (for `[]byte`) or `env.EncryptString` / `env.DecryptString` (for base64-encoded UTF-8 strings).
  3. For multi-field or multi-event operations, open a reusable session with `env.OpenSession(ctx, key)` to unwrap the DEK once, perform multiple local AES-256-GCM operations in memory with zero additional KMS calls, and scrub the DEK with `defer session.Close()`.

| Layer | What it protects | Where it lives |
| --- | --- | --- |
| **Key Encryption Key (KEK)** | Data Encryption Keys (DEKs) | `kek.Keyring` (`kek/awskms`, `kek/gcpkms`, or `kek/local`) |
| **Data Encryption Key (DEK)** | Application payloads | PostgreSQL keystore (`postgres.Store`), wrapped by a KEK |
| **Ciphertext** | Sensitive business fields | Event payloads, database tables, or messages |

### Package overview

| Package | Role |
| :--- | :--- |
| `eventsalsa.dev/encryption` | Root sentinel errors, `EncryptedKey`, `KeyScope` (with canonical `AAD()`), and `ZeroBytes` memory scrubbing |
| `eventsalsa.dev/encryption/cipher` | `Cipher` AEAD interface with `aad []byte` support |
| `eventsalsa.dev/encryption/cipher/aesgcm` | Default AES-256-GCM authenticated cipher implementation |
| `eventsalsa.dev/encryption/kek` | `Wrapper`, `Rewrapper`, `Keyring`, and bounded TTL + LRU `CachingKeyring` decorator |
| `eventsalsa.dev/encryption/kek/local` | In-process AES-256-GCM `Wrapper` and in-memory / file-based `Keyring` loaders |
| `eventsalsa.dev/encryption/kek/awskms` | AWS KMS `Wrapper` and server-side `kms:ReEncrypt` `Rewrapper` (separate Go sub-module) |
| `eventsalsa.dev/encryption/kek/gcpkms` | Google Cloud KMS `Wrapper` with end-to-end CRC32C integrity verification (separate Go sub-module) |
| `eventsalsa.dev/encryption/envelope` | `Envelope` engine and reusable in-memory `Session` handles |
| `eventsalsa.dev/encryption/postgres` | Stateless PostgreSQL `Store` and batch `RewrapKeys` administrative utility |
| `eventsalsa.dev/encryption/postgres/migrations` | Migration SQL generator and embedded schema definitions |
| `eventsalsa.dev/encryption/hash` | `Hasher` interface and HMAC-SHA256 blind indexing implementation |

## Installation

Install the core module and `pgx/v5`:

```bash
go get eventsalsa.dev/encryption
go get github.com/jackc/pgx/v5
```

The root module keeps its dependency footprint minimal and free of cloud SDKs. If you use AWS KMS or Google Cloud KMS as your KEK provider, install the corresponding Go sub-module:

```bash
# Optional: AWS KMS KEK provider
go get eventsalsa.dev/encryption/kek/awskms

# Optional: Google Cloud KMS KEK provider
go get eventsalsa.dev/encryption/kek/gcpkms
```

## Database migration

The PostgreSQL keystore requires a dedicated table to persist wrapped DEKs. Generate the migration SQL using the `migrate-gen` CLI:

```bash
go run eventsalsa.dev/encryption/cmd/migrate-gen -output ./migrations
```

This writes a timestamped migration file (for example, `migrations/20261015120000_init_encryption_keys.sql`).

You can also specify a custom filename, print the SQL to standard output, or override the target schema and table names:

```bash
# Output with a specific filename
go run eventsalsa.dev/encryption/cmd/migrate-gen -output ./migrations -filename 003_encryption_keys.sql

# Print SQL directly to stdout
go run eventsalsa.dev/encryption/cmd/migrate-gen -stdout

# Apply custom schema and table names
go run eventsalsa.dev/encryption/cmd/migrate-gen -schema custom_infra -table custom_keys -stdout
```

The default schema is `infrastructure` and the default table name is `encryption_keys`.

To render the migration SQL programmatically in Go, use `postgres/migrations`:

```go
package main

import (
	"fmt"
	"log"

	"eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/encryption/postgres/migrations"
)

func main() {
	sql, err := migrations.SQL(postgres.DefaultConfig())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sql)
}
```

`migrations.SQL` validates the schema and table names and returns the combined DDL for the `encryption_keys` table (along with its active-key partial unique index and composite KEK rewrap index) and the `<schema>.<table>_tombstones` erasure tombstone table (`002_encryption_keys_tombstones.sql`).

## Key Encryption Keys (KEKs) and keyrings

All KEK providers implement `kek.Wrapper` and are organized into a `kek.Keyring`. A keyring holds one active KEK (used to wrap newly created or rotated DEKs) and any number of historical KEKs (used to unwrap existing DEKs).

### Local KEKs (`kek/local`)

For local development or deployments using Kubernetes/Vault file mounts, `kek/local` wraps DEKs in-process using AES-256-GCM with 32-byte (256-bit) keys.

Generate a base64-encoded 32-byte key file:

```bash
mkdir -p .secrets
openssl rand -base64 32 > .secrets/kek-2026-01
```

Load local KEKs from files using `local.NewKeyringFromFiles`:

```go
package main

import (
	"log"

	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
)

func initLocalKeyring() kek.Keyring {
	keyring, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths: map[string]string{
			"kek-2026-01": ".secrets/kek-2026-01",
		},
		ActiveKeyID: "kek-2026-01",
	})
	if err != nil {
		log.Fatalf("failed to load local KEKs: %v", err)
	}
	return keyring
}
```

You can also construct a local keyring directly from raw 32-byte slices in memory using `local.NewKeyringFromMap`:

```go
keyring, err := local.NewKeyringFromMap(
	map[string][]byte{
		"kek-2026-01": raw32ByteKey,
	},
	"kek-2026-01",
)
```

:::note
Never commit key files or hardcoded raw keys to version control. When shutting down an application using `kek/local`, call `Close()` on your `local.Wrapper` instances (or scrub raw input slices with `encryption.ZeroBytes`) so key bytes do not remain in memory.
:::

### AWS KMS (`kek/awskms`)

The `kek/awskms` sub-module wraps and unwraps DEKs using AWS KMS (`github.com/aws/aws-sdk-go-v2/service/kms`). The KEK never leaves AWS KMS, and the canonical `KeyScope.AAD()` is bound via the AWS KMS `EncryptionContext` map.

```go
package main

import (
	"context"
	"log"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/awskms"
)

func initAWSKeyring(ctx context.Context) kek.Keyring {
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("load aws config: %v", err)
	}

	kmsClient := kms.NewFromConfig(awsCfg)
	keyARN := "arn:aws:kms:eu-central-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"

	wrapper, err := awskms.NewWrapper(kmsClient, keyARN)
	if err != nil {
		log.Fatalf("create aws kms wrapper: %v", err)
	}

	keyring, err := kek.NewKeyring(keyARN, wrapper)
	if err != nil {
		log.Fatalf("create keyring: %v", err)
	}
	return keyring
}
```

By default, `awskms.Wrapper` stores base64-encoded AAD in `EncryptionContext` under `awskms.DefaultContextKey` (`"eventsalsa:aad"`). If your IAM policy conditions or CloudTrail conventions require a custom context key name, pass `awskms.WithContextKey`:

```go
wrapper, err := awskms.NewWrapper(
	kmsClient,
	keyARN,
	awskms.WithContextKey("acme:encryption_context"),
)
```

`awskms.Wrapper` also implements `kek.Rewrapper` using AWS KMS's server-side `ReEncrypt` API. When rotating from one AWS KMS key to another on the same client, DEKs are re-encrypted entirely inside AWS KMS without exposing plaintext DEKs to application memory.

### Google Cloud KMS (`kek/gcpkms`)

The `kek/gcpkms` sub-module wraps and unwraps DEKs using Google Cloud KMS (`cloud.google.com/go/kms/apiv1`). It binds `KeyScope.AAD()` via `AdditionalAuthenticatedData` and enforces end-to-end Castagnoli CRC32C checksum verification on both requests and responses.

```go
package main

import (
	"context"
	"log"

	kms "cloud.google.com/go/kms/apiv1"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/gcpkms"
)

func initGCPKeyring(ctx context.Context) (kek.Keyring, func() error) {
	kmsClient, err := kms.NewKeyManagementClient(ctx)
	if err != nil {
		log.Fatalf("create gcp kms client: %v", err)
	}

	keyName := "projects/my-project/locations/europe-west1/keyRings/eventsalsa/cryptoKeys/master-kek"

	wrapper, err := gcpkms.NewWrapper(kmsClient, keyName)
	if err != nil {
		log.Fatalf("create gcp kms wrapper: %v", err)
	}

	keyring, err := kek.NewKeyring(keyName, wrapper)
	if err != nil {
		log.Fatalf("create keyring: %v", err)
	}
	return keyring, kmsClient.Close
}
```

Every `Wrap` and `Unwrap` call computes CRC32C checksums over the plaintext, ciphertext, and AAD before calling Cloud KMS, verifies that the server checked the request checksums (`VerifiedPlaintextCrc32C`, `VerifiedAdditionalAuthenticatedDataCrc32C`), and validates the response checksum before returning.

### Caching unwrapped DEKs (`kek.CachingKeyring`)

When using a remote Cloud KMS provider, unwrapping the same DEK across repeated requests incurs network latency and KMS API costs. `kek.CachingKeyring` decorates any `kek.Keyring` with a concurrency-safe, bounded TTL + LRU in-memory cache of unwrapped DEKs:

```go
package main

import (
	"time"

	"eventsalsa.dev/encryption/kek"
)

func withDEKCache(base kek.Keyring) (*kek.CachingKeyring, error) {
	return kek.NewCachingKeyring(base, kek.CacheConfig{
		TTL:        5 * time.Minute,
		MaxEntries: 1000,
	})
}
```

`CachingKeyring` keys entries by a SHA-256 digest of `(kekID, encryptedDEK, aad)`, returns defensive copies on every `Wrap` and `Unwrap` call so callers can safely scrub their own buffers, and automatically zeroes cached DEK bytes upon TTL expiration, LRU eviction, `Invalidate()`, or `Close()`. Always call `defer cachedKeyring.Close()` during application shutdown.

## Basic setup and usage

Compose the components by creating a `kek.Keyring` and a `cipher.Cipher`, wiring them into `envelope.Envelope`, and passing the envelope engine to `postgres.NewStore`:

```go
package main

import (
	"context"
	"log"

	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	// 1. Initialize Keyring & Cipher
	keyring, err := local.NewKeyringFromMap(
		map[string][]byte{
			"kek-2026-01": []byte("01234567890123456789012345678901"), // 32 bytes
		},
		"kek-2026-01",
	)
	if err != nil {
		log.Fatal(err)
	}
	c := aesgcm.New()

	// 2. Initialize Envelope & stateless PostgreSQL Store
	env := envelope.New(keyring, c)
	store := postgres.NewStore(env, postgres.DefaultConfig())

	scope, scopeID := "user_pii", "user-123"

	// 3. Create a DEK for this scope (inserts and returns version 1)
	key, err := store.CreateKey(ctx, pool, scope, scopeID)
	if err != nil {
		log.Fatalf("failed to create key: %v", err)
	}
	log.Printf("created DEK version %d under KEK %s", key.KeyVersion, key.KEKID)

	// 4. Encrypt and decrypt a single string value with optional payload AAD
	payloadAAD := []byte("field:email")
	ciphertext, err := env.EncryptString(ctx, key, "alice@example.com", payloadAAD)
	if err != nil {
		log.Fatalf("encryption failed: %v", err)
	}

	plaintext, err := env.DecryptString(ctx, key, ciphertext, payloadAAD)
	if err != nil {
		log.Fatalf("decryption failed: %v", err)
	}
	log.Printf("decrypted: %s", plaintext)
}
```

### Reusable sessions (`envelope.Session`)

When encrypting or decrypting multiple fields or events belonging to the same `(scope, scopeID)`, open an `envelope.Session` with `env.OpenSession(ctx, key)`. A session unwraps the DEK from the keyring once, holds the plaintext DEK in memory for fast local AES-256-GCM calls, and zeroes the DEK when `Close()` is called:

```go
sess, err := env.OpenSession(ctx, key)
if err != nil {
	return err
}
defer sess.Close()

emailCiphertext, err := sess.EncryptString("alice@example.com", nil)
if err != nil {
	return err
}

phoneCiphertext, err := sess.EncryptString("+1-555-0100", nil)
if err != nil {
	return err
}
```

Sessions also expose bytes-first `sess.Encrypt(plaintext, aad []byte)` and `sess.Decrypt(ciphertext, aad []byte)` methods when working with raw binary or JSON payloads directly.

## Transaction participation

In event-sourced applications, creating a DEK and appending the resulting event should happen inside the same database transaction.

`postgres.Store` is stateless and does not hold an internal connection pool. All store methods accept any executor satisfying the standard `pgx` query interface (`*pgxpool.Pool`, `pgx.Tx`, or `*pgx.Conn`) so you can pass an active transaction directly:

```go
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/envelope"
	encpostgres "eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/store"
)

type UserRegisteredPayload struct {
	EmailCiphertext string `json:"email_ciphertext"`
}

func RegisterUser(
	ctx context.Context,
	pool *pgxpool.Pool,
	env *envelope.Envelope,
	keyStore *encpostgres.Store,
	eventStore store.EventStore,
	userID, email string,
) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	scope := "user_pii"

	// 1. Resolve or create the user's DEK inside the transaction
	key, err := keyStore.GetActiveKey(ctx, tx, scope, userID)
	if errors.Is(err, encryption.ErrKeyNotFound) {
		key, err = keyStore.CreateKey(ctx, tx, scope, userID)
	}
	if err != nil {
		return fmt.Errorf("resolve active key: %w", err)
	}

	// 2. Encrypt payload using the scoped DEK
	emailCiphertext, err := env.EncryptString(ctx, key, email, nil)
	if err != nil {
		return fmt.Errorf("encrypt email: %w", err)
	}

	payload, err := json.Marshal(UserRegisteredPayload{EmailCiphertext: emailCiphertext})
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	// 3. Append the event to eventsalsa.dev/store in the same transaction
	event := store.Event{
		StreamType:   "User",
		StreamID:     userID,
		EventID:      uuid.New(),
		EventType:    "UserRegistered",
		EventVersion: 1,
		Payload:      payload,
		Metadata:     []byte(`{}`),
		CreatedAt:    time.Now().UTC(),
	}

	if _, err := eventStore.Append(ctx, tx, store.NoStream(), []store.Event{event}); err != nil {
		return fmt.Errorf("append event to store: %w", err)
	}

	return tx.Commit(ctx)
}
```

If the transaction rolls back at any point, both the DEK row and the appended event are discarded together.

## Domain modeling and Event-Sourced persistence

To preserve clean architectural boundaries, keep `<ctx>/domain` 100% free of encryption packages, database drivers, and ciphertext wrapper types. Domain events and `Decider` functions operate strictly on plaintext Go values, while [`eventmap-gen -custom`](../store/#custom-field-codecs--custom) and [`cqrs/persistence/postgres`](../cqrs/persistence/) handle field-level encryption at the infrastructure boundary.

### Pure plaintext events and functional `Decider`

Define versioned domain events under `events/v1` (and `events/v2` when evolving schemas) using standard Go types, and pair them with a pure functional `persistence.Decider[User, any]`:

```go
// internal/user/domain/events/v1/user_events.go
package v1

type UserRegistered struct {
	UserID   string `json:"user_id"`
	Email    string `json:"email"`
	FullName string `json:"full_name"`
}

type UserEmailChanged struct {
	Email string `json:"email"`
}

type UserDeleted struct {
	UserID string `json:"user_id"`
}
```

```go
// internal/user/domain/events/v2/user_registered.go
package v2

type UserRegistered struct {
	UserID   string `json:"user_id"`
	Email    string `json:"email"`
	FullName string `json:"full_name"`
	Locale   string `json:"locale"`
}
```

Your `InitialUser`, `EvolveUser`, and `Decide*` functions stay pure and testable with `eventsalsa.dev/spectest`:

```go
// internal/user/domain/user.go
package domain

import (
	"errors"

	v1 "github.com/acme/shop/internal/user/domain/events/v1"
	v2 "github.com/acme/shop/internal/user/domain/events/v2"
)

var (
	ErrAlreadyRegistered = errors.New("user already registered")
	ErrUserDeleted       = errors.New("user deleted")
)

type User struct {
	ID         string
	Email      string
	FullName   string
	Locale     string
	Registered bool
	Deleted    bool
}

func InitialUser(id string) User { return User{ID: id} }

func EvolveUser(state User, ev any) User {
	switch e := ev.(type) {
	case v2.UserRegistered:
		state.Email = e.Email
		state.FullName = e.FullName
		state.Locale = e.Locale
		state.Registered = true
	case v1.UserEmailChanged:
		state.Email = e.Email
	case v1.UserDeleted:
		state.Email = ""
		state.FullName = ""
		state.Deleted = true
	}
	return state
}

type RegisterUser struct {
	UserID, Email, FullName, Locale string
}

func DecideRegisterUser(state User, cmd RegisterUser) ([]any, error) {
	if state.Registered {
		return nil, ErrAlreadyRegistered
	}
	return []any{v2.UserRegistered{
		UserID:   cmd.UserID,
		Email:    cmd.Email,
		FullName: cmd.FullName,
		Locale:   cmd.Locale,
	}}, nil
}
```

If you model flows in `.choreo`, annotate the sensitive event fields with `@encrypt(erasable)` (subject-scoped GDPR crypto-shredding) or `@encrypt(rotatable)` (versioned operational secret rotation), adding `, by: <field>` when the DEK subject is another field in the same `fields {}` block. `eventsalsa check-events` (`EVENT006`) verifies deterministically that every `@encrypt` field has a matching `eventmap-gen -custom` entry and generated `CustomCodecs` field for contexts using `eventmap-gen` (verify confidentiality across all persistence styles via runtime canary checks).

### Generate custom field codecs (`eventmap-gen -custom`)

Anchor `eventmap-gen` in your infrastructure persistence package, passing one comma-separated `-custom` flag listing every encrypted event field (`Event.Field` matches all versions declaring that field; `Event.vN.Field` pins a single version):

```go
// internal/user/infra/persistence/generate.go
package persistence

//go:generate go tool eventmap-gen -input ../../domain/events -output . -package persistence -custom UserRegistered.Email,UserRegistered.FullName,UserEmailChanged.Email
```

`eventmap-gen` copies uncustomized fields verbatim onto internal wire DTOs while swapping only `-custom` fields to `json.RawMessage`, generating `FieldCodec[D, E, V]`, `CustomCodecs[D]`, `NewCodec[D]`, `(*Codec[D]).Encode`, `(*Codec[D]).Decode`, and `DecodeAs[T, D]`. Plain helpers (`MarshalEvent`, `ToESEvents`, `FromESEvent`, `FromESEvents`, `FromESEventAs`) fail closed on customized events so plaintext leaks cannot occur accidentally.

### Explicit `DBTX` and stack-scoped `SessionCache`

Never pass `pgx.Tx` or unwrapped DEK sessions through `context.Context`. Instead, instantiate an infrastructure dependency struct `D` carrying an explicit `cqrspostgres.DBTX` (`pgx.Tx` inside `InTx`/`InReadTx` or `*pgxpool.Pool` on standalone reads) and a **stack-scoped** `SessionCache` created per batch `EventCodec` call and scrubbed via `defer sessions.Close()`:

```go
package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/envelope"
	encpostgres "eventsalsa.dev/encryption/postgres"
)

type SessionCache struct {
	env      *envelope.Envelope
	keyStore *encpostgres.Store
	active   map[string]*encryption.EncryptedKey
	byVer    map[encryption.KeyScope]*encryption.EncryptedKey
	sessions map[encryption.KeyScope]*envelope.Session
}

func NewSessionCache(env *envelope.Envelope, keyStore *encpostgres.Store) *SessionCache {
	return &SessionCache{
		env:      env,
		keyStore: keyStore,
		active:   make(map[string]*encryption.EncryptedKey),
		byVer:    make(map[encryption.KeyScope]*encryption.EncryptedKey),
		sessions: make(map[encryption.KeyScope]*envelope.Session),
	}
}

func (c *SessionCache) Close() {
	for _, sess := range c.sessions {
		sess.Close()
	}
	clear(c.sessions)
}

func (c *SessionCache) sessionForKey(ctx context.Context, key *encryption.EncryptedKey) (*envelope.Session, error) {
	ks := key.KeyScope()
	if sess, ok := c.sessions[ks]; ok {
		return sess, nil
	}
	sess, err := c.env.OpenSession(ctx, key)
	if err != nil {
		return nil, err
	}
	c.sessions[ks] = sess
	return sess, nil
}

// CreatePrimarySession creates the subject's v1 DEK once per primary creation
// event and memoizes it across all fields of that event in the current batch.
func (c *SessionCache) CreatePrimarySession(ctx context.Context, db cqrspostgres.DBTX, scope, subjectID string) (*envelope.Session, int, error) {
	cacheKey := scope + "\x00" + subjectID
	key, ok := c.active[cacheKey]
	if !ok {
		var err error
		key, err = c.keyStore.CreateKey(ctx, db, scope, subjectID)
		if err != nil {
			return nil, 0, err
		}
		c.active[cacheKey] = key
		c.byVer[key.KeyScope()] = key
	}
	sess, err := c.sessionForKey(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	return sess, key.KeyVersion, nil
}

// ActiveSession fetches the existing active DEK without creating a new key.
func (c *SessionCache) ActiveSession(ctx context.Context, db cqrspostgres.DBTX, scope, subjectID string) (*envelope.Session, int, error) {
	cacheKey := scope + "\x00" + subjectID
	key, ok := c.active[cacheKey]
	if !ok {
		var err error
		key, err = c.keyStore.GetActiveKey(ctx, db, scope, subjectID)
		if err != nil {
			return nil, 0, err
		}
		c.active[cacheKey] = key
		c.byVer[key.KeyScope()] = key
	}
	sess, err := c.sessionForKey(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	return sess, key.KeyVersion, nil
}

// SessionForVersion loads and caches a specific key version within the batch.
func (c *SessionCache) SessionForVersion(ctx context.Context, db cqrspostgres.DBTX, scope, subjectID string, version int) (*envelope.Session, error) {
	ks := encryption.KeyScope{Scope: scope, ScopeID: subjectID, KeyVersion: version}
	key, ok := c.byVer[ks]
	if !ok {
		var err error
		key, err = c.keyStore.GetKey(ctx, db, scope, subjectID, version)
		if err != nil {
			return nil, err
		}
		c.byVer[ks] = key
	}
	return c.sessionForKey(ctx, key)
}

type CodecDeps struct {
	DB       cqrspostgres.DBTX
	Sessions *SessionCache
}

type encryptedField struct {
	Ciphertext string `json:"ciphertext"`
	KeyVersion int    `json:"key_version"`
}

func FieldAAD(subjectID, field string) []byte {
	return fmt.Appendf(nil, "%s:%s", subjectID, field)
}
```

### Wire `FieldCodec`s with key-version tracking and decrypt-before-upcast

Each `FieldCodec[CodecDeps, E, string]` stores both `ciphertext` and `key_version` on the wire:

- **Key creation vs. updates:** Call `CreatePrimarySession` (`Store.CreateKey`) **only** inside the primary subject creation event (`UserRegistered`). On subsequent updates (`UserEmailChanged`) or `by: <field>` secondary aggregates, call `ActiveSession` (`Store.GetActiveKey`) and fail if missing—never lazy-call `CreateKey` on `ErrKeyNotFound`, or erased subjects could be resurrected.
- **Erasable vs. rotatable decode errors:** For `@encrypt(erasable)` fields, map `encryption.ErrKeyNotFound` to the redacted zero value (`""`) so crypto-shredded streams stay replayable. For `@encrypt(rotatable)` fields, return `ErrKeyNotFound` immediately instead of silently redacting.
- **Decrypt before upcast:** When a stream contains historical `v1` events, `emCodec.Decode` decrypts the `v1` fields **first**, and your batch codec then upcasts the plaintext `v1` struct to `v2` before returning to `Decider.Evolve`.

```go
func newEncryptedStringCodec[E any](scope, field string, createOnEncode bool) FieldCodec[CodecDeps, E, string] {
	return FieldCodec[CodecDeps, E, string]{
		Encode: func(ctx context.Context, dep CodecDeps, _, streamID string, _ E, plaintext string) (json.RawMessage, error) {
			if plaintext == "" {
				return json.Marshal(encryptedField{})
			}
			var (
				sess *envelope.Session
				ver  int
				err  error
			)
			if createOnEncode {
				sess, ver, err = dep.Sessions.CreatePrimarySession(ctx, dep.DB, scope, streamID)
			} else {
				sess, ver, err = dep.Sessions.ActiveSession(ctx, dep.DB, scope, streamID)
			}
			if err != nil {
				return nil, err
			}
			ct, err := sess.EncryptString(plaintext, FieldAAD(streamID, field))
			if err != nil {
				return nil, err
			}
			return json.Marshal(encryptedField{Ciphertext: ct, KeyVersion: ver})
		},
		Decode: func(ctx context.Context, dep CodecDeps, pe store.PersistedEvent, raw json.RawMessage) (string, error) {
			var wire encryptedField
			if err := json.Unmarshal(raw, &wire); err != nil {
				return "", err
			}
			if wire.Ciphertext == "" {
				return "", nil
			}
			sess, err := dep.Sessions.SessionForVersion(ctx, dep.DB, scope, pe.StreamID, wire.KeyVersion)
			if errors.Is(err, encryption.ErrKeyNotFound) {
				return "", nil // Erasable field shredded: return redacted zero value
			}
			if err != nil {
				return "", err
			}
			return sess.DecryptString(wire.Ciphertext, FieldAAD(pe.StreamID, field))
		},
	}
}
```

Combine the generated `*Codec[CodecDeps]` with `cqrspostgres.FuncEventCodec[any]` and `cqrspostgres.NewEventRepository` so `Encode` executes inside `InTx` (sharing `tx` with `CreateKey` and `eventStore.Append`) and `Decode` executes inside `InReadTx` with a single stack-scoped `SessionCache`:

```go
func upcastUserEvent(ev any) any {
	if old, ok := ev.(v1.UserRegistered); ok {
		return v2.UserRegistered{
			UserID:   old.UserID,
			Email:    old.Email,
			FullName: old.FullName,
			Locale:   "en-US", // Default for historical v1 events after decryption
		}
	}
	return ev
}

func NewUserEventCodec(env *envelope.Envelope, keyStore *encpostgres.Store) (cqrspostgres.EventCodec[any], error) {
	emCodec, err := NewCodec(CustomCodecs[CodecDeps]{
		UserEmailChangedV1Email:   newEncryptedStringCodec[v1.UserEmailChanged]("user_pii", "email", false),
		UserRegisteredV1Email:     newEncryptedStringCodec[v1.UserRegistered]("user_pii", "email", true),
		UserRegisteredV1FullName:  newEncryptedStringCodec[v1.UserRegistered]("user_pii", "full_name", true),
		UserRegisteredV2Email:     newEncryptedStringCodec[v2.UserRegistered]("user_pii", "email", true),
		UserRegisteredV2FullName:  newEncryptedStringCodec[v2.UserRegistered]("user_pii", "full_name", true),
	})
	if err != nil {
		return nil, err
	}

	return cqrspostgres.FuncEventCodec[any]{
		EncodeFunc: func(ctx context.Context, db cqrspostgres.DBTX, streamType, streamID string, events []any) ([]store.Event, error) {
			sessions := NewSessionCache(env, keyStore)
			defer sessions.Close()
			dep := CodecDeps{DB: db, Sessions: sessions}

			out := make([]store.Event, len(events))
			for i, ev := range events {
				se, encErr := emCodec.Encode(ctx, dep, streamType, streamID, ev)
				if encErr != nil {
					return nil, encErr
				}
				out[i] = se
			}
			return out, nil
		},
		DecodeFunc: func(ctx context.Context, db cqrspostgres.DBTX, events []store.PersistedEvent) ([]any, error) {
			sessions := NewSessionCache(env, keyStore)
			defer sessions.Close()
			dep := CodecDeps{DB: db, Sessions: sessions}

			out := make([]any, len(events))
			for i, pe := range events {
				// Decrypt first, then upcast plaintext v1 -> v2.
				decoded, decErr := emCodec.Decode(ctx, dep, pe)
				if decErr != nil {
					return nil, decErr
				}
				out[i] = upcastUserEvent(decoded)
			}
			return out, nil
		},
	}, nil
}
```

Wire that `EventCodec[any]` into `cqrspostgres.NewEventRepository` (or `cqrspostgres.NewSnapshotAdapter`) and `persistence.MustNewCommandHandler` with no application service wrapper or `pgx.Tx` in `context.Context`.

:::tip[Snapshots with encrypted aggregates]
`eventsalsa.dev/snapshot` passes `(ctx, tx, meta)` to both `Codec[T]` and `PayloadTransformer`:
- **Single-subject streams:** Chain `[gzipTransformer, EnvelopeEncrypt]` (with `gzipTransformer, err := snapshot.Gzip()` and `snapshot.FuncTransformer`; always compress plaintext *before* encrypting, binding `PayloadMeta` as AAD).
- **Mixed or multi-subject streams (`by: <field>` or both `erasable` and `rotatable` fields):** Leave `Transformers` unencrypted and serialize via a `snapshot.Codec[T]` using wire DTOs with per-field ciphertexts and key scopes/versions so each field decrypts or zero-redacts independently.
:::

## Projections and read models

Encrypted payloads in the event store are not directly queryable. In event sourcing, you build read models (projections) optimized for specific query patterns.

:::caution
Avoid projecting decrypted plaintext into read model tables unless strictly necessary. Persisting cleartext PII or secrets in read models bypasses encryption at rest in database snapshots, replicas, and ad-hoc queries, and means deleting a DEK (`DestroyKeys`) no longer erases the data on its own.

Instead, follow three rules when designing read models for sensitive data:
1. **For retrieval**: Store the **ciphertext** and **`key_version`** (and field-specific version when fields use independent rotatable keys) in the read model table during projection, and decrypt in memory on the read path after querying rows.
2. **For filtering and lookups**: Store a **keyed HMAC blind index** (`hash.HMACHasher`, canonicalized before hashing) in a **nullable `UNIQUE` `*_bidx` column** (`NULL` on empty or redacted values, never `HMAC("")`) and **always prefer exact-match lookups** (`WHERE email_bidx = $1`) over substring, prefix, or full-text search.
3. **Skip decoding non-PII events**: Filter early by `pe.EventType` (or `consumer.OnEventTypes`) so projections that do not touch encrypted fields never query `encryption_keys` or invoke KMS unwraps.
:::

### Nullable blind indexes and idempotent projections

Define ciphertext, `key_version`, and `email_bidx` as nullable columns (with `email_bidx TEXT UNIQUE` permitting multiple `NULL` rows when empty or erased):

```sql
CREATE TABLE read_model.user_directory_v1 (
    user_id              TEXT PRIMARY KEY,
    email_ciphertext     TEXT,
    full_name_ciphertext TEXT,
    key_version          INT,
    email_bidx           TEXT UNIQUE,
    last_transaction_id  xid8 NOT NULL DEFAULT '0',
    last_global_position BIGINT NOT NULL DEFAULT 0
);
```

During inline or consumer projection, return early on events that do not affect the read model, store ciphertext + `key_version` from the wire payload, compute `email_bidx` only when canonicalized email is non-empty (writing SQL `NULL` otherwise, including during post-erasure replays), and scrub all sensitive + blind-index columns on erasure:

```go
package projections

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/hash"
	encpostgres "eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/store"
	v1 "github.com/acme/shop/internal/user/domain/events/v1"
	v2 "github.com/acme/shop/internal/user/domain/events/v2"
	"github.com/acme/shop/internal/user/infra/persistence"
	"github.com/jackc/pgx/v5"
)

type encryptedWireField struct {
	Ciphertext string `json:"ciphertext"`
	KeyVersion int    `json:"key_version"`
}

type userRegisteredWire struct {
	Email    encryptedWireField `json:"email"`
	FullName encryptedWireField `json:"full_name"`
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func nullableEmailBidx(hasher hash.Hasher, email string) *string {
	norm := normalizeEmail(email)
	if norm == "" {
		return nil // Writes SQL NULL instead of HMAC("")
	}
	digest := hasher.Hash(norm)
	return &digest
}

type UserDirectoryProjection struct {
	emCodec  *persistence.Codec[persistence.CodecDeps]
	env      *envelope.Envelope
	keyStore *encpostgres.Store
	hasher   hash.Hasher
}

func (p *UserDirectoryProjection) Name() string { return "user_directory_v1" }

func (p *UserDirectoryProjection) Handle(ctx context.Context, tx pgx.Tx, pe store.PersistedEvent) error {
	switch pe.EventType {
	case "UserRegistered":
		var wire userRegisteredWire
		if err := json.Unmarshal(pe.Payload, &wire); err != nil {
			return fmt.Errorf("unmarshal wire fields: %w", err)
		}

		sessions := persistence.NewSessionCache(p.env, p.keyStore)
		defer sessions.Close()
		ev, err := p.emCodec.Decode(ctx, persistence.CodecDeps{DB: tx, Sessions: sessions}, pe)
		if err != nil {
			return err
		}

		var emailPlain string
		switch e := ev.(type) {
		case v1.UserRegistered:
			emailPlain = e.Email
		case v2.UserRegistered:
			emailPlain = e.Email
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO read_model.user_directory_v1 (
				user_id, email_ciphertext, full_name_ciphertext, key_version, email_bidx, last_transaction_id, last_global_position
			)
			VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, 0), $5, $6::text::xid8, $7)
			ON CONFLICT (user_id) DO UPDATE
			SET email_ciphertext     = EXCLUDED.email_ciphertext,
			    full_name_ciphertext = EXCLUDED.full_name_ciphertext,
			    key_version          = EXCLUDED.key_version,
			    email_bidx           = EXCLUDED.email_bidx,
			    last_transaction_id  = EXCLUDED.last_transaction_id,
			    last_global_position = EXCLUDED.last_global_position
			WHERE (read_model.user_directory_v1.last_transaction_id, read_model.user_directory_v1.last_global_position)
			    < (EXCLUDED.last_transaction_id, EXCLUDED.last_global_position)
		`, pe.StreamID, wire.Email.Ciphertext, wire.FullName.Ciphertext, wire.Email.KeyVersion,
			nullableEmailBidx(p.hasher, emailPlain), strconv.FormatUint(pe.TransactionID, 10), pe.GlobalPosition)
		return err

	case "UserDeleted":
		_, err := tx.Exec(ctx, `
			UPDATE read_model.user_directory_v1
			SET email_ciphertext = NULL,
			    full_name_ciphertext = NULL,
			    key_version = NULL,
			    email_bidx = NULL,
			    last_transaction_id = $2::text::xid8,
			    last_global_position = $3
			WHERE user_id = $1
			  AND (last_transaction_id, last_global_position) < ($2::text::xid8, $3)
		`, pe.StreamID, strconv.FormatUint(pe.TransactionID, 10), pe.GlobalPosition)
		return err

	default:
		// Skip decoding events that do not carry PII for this projection.
		return nil
	}
}
```

### Batch read-side decryption (`InReadTx` + `SessionCache`)

On `query.Bus` read paths, wrap multi-row queries in `cqrspostgres.InReadTx` (`pgx.ReadOnly`) and reuse a stack-scoped `SessionCache` (`defer sessions.Close()`) across the result slice so repeated lookups for the same `(scope, scopeID, keyVersion)` avoid N+1 `GetKey` queries and KMS calls. Map `encryption.ErrKeyNotFound` to redacted zero values for `erasable` fields, and fail fast for `rotatable` fields:

```go
type UserView struct {
	UserID   string
	Email    string
	FullName string
}

type userRow struct {
	userID     string
	emailCT    *string
	fullNameCT *string
	keyVersion *int
}

func ListUsers(
	ctx context.Context,
	pool *pgxpool.Pool,
	keyStore *encpostgres.Store,
	env *envelope.Envelope,
	limit int,
) ([]UserView, error) {
	var rowsData []userRow
	var views []UserView

	err := cqrspostgres.InReadTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT user_id, email_ciphertext, full_name_ciphertext, key_version
			FROM read_model.user_directory_v1
			ORDER BY user_id
			LIMIT $1
		`, limit)
		if err != nil {
			return fmt.Errorf("query users: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var r userRow
			if err := rows.Scan(&r.userID, &r.emailCT, &r.fullNameCT, &r.keyVersion); err != nil {
				return err
			}
			rowsData = append(rowsData, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		sessions := persistence.NewSessionCache(env, keyStore)
		defer sessions.Close()

		views = make([]UserView, len(rowsData))
		for i, r := range rowsData {
			view := UserView{UserID: r.userID}
			if r.keyVersion == nil {
				views[i] = view // Already redacted
				continue
			}
			sess, err := sessions.SessionForVersion(ctx, tx, "user_pii", r.userID, *r.keyVersion)
			if errors.Is(err, encryption.ErrKeyNotFound) {
				views[i] = view // Erasable DEK shredded: return redacted view
				continue
			}
			if err != nil {
				return fmt.Errorf("resolve session for %s v%d: %w", r.userID, *r.keyVersion, err)
			}
			if r.emailCT != nil {
				view.Email, err = sess.DecryptString(*r.emailCT, persistence.FieldAAD(r.userID, "email"))
				if err != nil {
					return err
				}
			}
			if r.fullNameCT != nil {
				view.FullName, err = sess.DecryptString(*r.fullNameCT, persistence.FieldAAD(r.userID, "full_name"))
				if err != nil {
					return err
				}
			}
			views[i] = view
		}
		return nil
	})
	return views, err
}
```

For exact-match lookups (`FindUserByEmail`), canonicalize the input with `normalizeEmail(email)` before hashing with `hasher.Hash(...)`, query `WHERE email_bidx = $1` (returning early if empty input), and decrypt through the same `SessionForVersion` helper.

## GDPR crypto-shredding (Right to Erasure)

Under privacy regulations such as GDPR (Article 17: Right to Erasure), users have the right to request deletion of their personal data. In an append-only event store, deleting or updating past events violates immutability and invalidates stream integrity.

Crypto-shredding solves this problem:

1. Each subject is assigned a dedicated DEK (for example, `scope="user_pii", scopeID=userID`).
2. When an erasure command (`DeleteUser`) emits `UserDeleted`, an **inline `cqrspostgres.Projection`** executes inside the **exact same `pgx.Tx`** as the append, permanently deleting the DEK via `keyStore.DestroyKeys` and purging all cached snapshots for the stream via `snapshotStore.Delete`.
3. Any `kek.CachingKeyring` is invalidated **strictly post-commit** so cached DEKs cannot survive on the process heap while failed transactions never purge cache state.

```go
package projections

import (
	"context"
	"fmt"

	encpostgres "eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/store"
	"github.com/jackc/pgx/v5"
)

type UserErasureProjection struct {
	keyStore      *encpostgres.Store
	snapshotStore snapshot.Store
}

func (p *UserErasureProjection) Handle(ctx context.Context, tx pgx.Tx, pe store.PersistedEvent) error {
	if pe.EventType != "UserDeleted" {
		return nil
	}

	// 1. Permanently delete the subject's DEK inside the write transaction.
	if err := p.keyStore.DestroyKeys(ctx, tx, "user_pii", pe.StreamID); err != nil {
		return fmt.Errorf("destroy pii keys: %w", err)
	}

	// 2. Evict all cached snapshots across schema versions for this stream.
	if err := p.snapshotStore.Delete(ctx, tx, pe.StreamType, pe.StreamID); err != nil {
		return fmt.Errorf("delete user snapshots: %w", err)
	}

	return nil
}
```

Attach `UserErasureProjection` (and `UserDirectoryProjection`, which scrubs `email_ciphertext`, `full_name_ciphertext`, `key_version`, and `email_bidx = NULL`) to `cqrspostgres.EventRepositoryConfig.Projections` (or `SnapshotAdapterConfig.EventRepository.Projections`), then invalidate the DEK cache **strictly after** the command commits:

```go
if err := cmdBus.Dispatch(ctx, DeleteUser{UserID: userID}); err != nil {
	return err
}
// Post-commit only: never invalidate solely before commit while tx could roll back.
cachingKeyring.Invalidate()
```

After `DestroyKeys`, `snapshotStore.Delete`, and post-commit `cachingKeyring.Invalidate()` run:
- The DEK row is hard-deleted from PostgreSQL (`DELETE`, not a soft revocation), and an erasure tombstone is recorded in `<schema>.<table>_tombstones` (idempotently, even on an empty scope) so subsequent `CreateKey` or `RotateKey` calls fail with `encryption.ErrKeyDestroyed` (map `errors.Is(err, encryption.ErrKeyDestroyed)` to `409 Conflict` / `410 Gone` rather than retrying). Always use opaque IDs rather than raw PII in `scope_id`. For reusable operational scopes that may be recreated later, call `store.DeleteKeys` instead (deletes key rows without writing a tombstone and never clears an existing tombstone).
- Every cached snapshot row for the stream is gone across all `schema_version` values, and no DEK remains in `CachingKeyring` (configure `kek.CacheConfig.TTL` within your erasure SLA so sibling replicas also evict promptly).
- Any subsequent attempt to call `store.GetActiveKey` or `store.GetKey` returns `encryption.ErrKeyNotFound`, and `@encrypt(erasable)` codecs redact the missing fields cleanly during stream replay.

:::caution
Revocation (`store.RevokeKeys`) is insufficient for GDPR compliance because revoked keys remain stored in the database for historical audit decryption. Complete erasure requires `store.DestroyKeys`, `snapshot.Store.Delete`, read-model `*_bidx = NULL` scrubbing, and post-commit `CachingKeyring.Invalidate()`.
:::

## Secret rotation and historical retention

Unlike user PII (which is pinned to one DEK and crypto-shredded upon deletion), operational secrets (such as API keys, OAuth tokens, and webhook secrets) require periodic rotation (e.g., every 90 days) while retaining the ability to decrypt historical audit trails.

### The rotation workflow

1. Create version 1 of the secret's DEK: `store.CreateKey(ctx, pool, "api_token", "stripe")`.
2. Encrypt payloads under version 1.
3. When rotating credentials, call `store.RotateKey(ctx, pool, "api_token", "stripe")`:
   - Generates a new random DEK bound to `KeyVersion: 2`.
   - Atomically soft-revokes version 1 (`revoked_at = NOW()`) and inserts version 2 in a single SQL statement.
   - Returns the newly created `*encryption.EncryptedKey` for version 2.
4. New writes automatically use version 2.
5. Historical records encrypted under version 1 remain decryptable by fetching version 1 explicitly with `store.GetKey(ctx, pool, "api_token", "stripe", 1)`.

```go
package app

import (
	"context"
	"log"

	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func RotateSecretExample(ctx context.Context, pool *pgxpool.Pool, env *envelope.Envelope, store *postgres.Store) error {
	scope, secretID := "api_token", "stripe_production"

	// 1. Initial creation (Version 1)
	keyV1, err := store.CreateKey(ctx, pool, scope, secretID)
	if err != nil {
		return err
	}
	cipherV1, err := env.EncryptString(ctx, keyV1, "sk_live_v1_initial_secret", nil)
	if err != nil {
		return err
	}
	log.Printf("created version %d, encrypted payload: %s", keyV1.KeyVersion, cipherV1)

	// 2. Rotate to Version 2 (atomically revokes v1 and inserts v2)
	keyV2, err := store.RotateKey(ctx, pool, scope, secretID)
	if err != nil {
		return err
	}
	cipherV2, err := env.EncryptString(ctx, keyV2, "sk_live_v2_rotated_secret", nil)
	if err != nil {
		return err
	}
	log.Printf("rotated to version %d, encrypted payload: %s", keyV2.KeyVersion, cipherV2)

	// 3. Historical audit read: decrypt v1 using explicit version lookup
	histKeyV1, err := store.GetKey(ctx, pool, scope, secretID, 1)
	if err != nil {
		return err
	}
	decryptedV1, err := env.DecryptString(ctx, histKeyV1, cipherV1, nil)
	if err != nil {
		return err
	}
	log.Printf("historical v1 decrypted: %s (revoked at: %v)", decryptedV1, histKeyV1.RevokedAt)

	// 4. Active read: decrypt v2 using active key
	decryptedV2, err := env.DecryptString(ctx, keyV2, cipherV2, nil)
	if err != nil {
		return err
	}
	log.Printf("active v2 decrypted: %s", decryptedV2)

	return nil
}
```

## KEK rotation and rewrapping (`postgres.RewrapKeys`)

When rotating master KEKs (or migrating from local KEKs to AWS KMS or Google Cloud KMS), new DEKs are wrapped with the keyring's active KEK, while existing DEKs stored under the old KEK ID are re-encrypted in batches using `postgres.RewrapKeys`.

`postgres.RewrapKeys` re-wraps stored DEKs in place without rotating DEKs or re-encrypting application payloads.

### Recommended rewrap sequence

1. **Configure the keyring with both KEKs**: Register both the old KEK wrapper and the new KEK wrapper in `kek.Keyring`, setting the new KEK ID as active:
   ```go
   keyring, err := kek.NewKeyring(newKeyARN, oldWrapper, newAWSWrapper)
   if err != nil {
   	log.Fatalf("create keyring: %v", err)
   }
   env := envelope.New(keyring, aesgcm.New())
   ```
2. **Execute a dry run**: Preview how many stored DEK rows match the old KEK ID:
   ```go
   preview, err := postgres.RewrapKeys(ctx, pool, postgres.DefaultConfig(), env, postgres.RewrapKeysOptions{
   	FromKEKID: "kek-2025-01",
   	ToKEKID:   newKeyARN,
   	BatchSize: 500,
   	DryRun:    true,
   })
   if err != nil {
   	log.Fatalf("dry run failed: %v", err)
   }
   log.Printf("matched rows to rewrap: %d", preview.MatchedRows)
   ```
3. **Execute the batch rewrap**: Run `postgres.RewrapKeys` to migrate all matching rows:
   ```go
   result, err := postgres.RewrapKeys(ctx, pool, postgres.DefaultConfig(), env, postgres.RewrapKeysOptions{
   	FromKEKID: "kek-2025-01",
   	ToKEKID:   newKeyARN,
   	BatchSize: 500,
   })
   if err != nil {
   	log.Fatalf("rewrap failed: %v", err)
   }
   log.Printf("rewrapped=%d skipped=%d remaining=%d batches=%d",
   	result.RewrappedRows, result.SkippedRows, result.RemainingRows, result.Batches)
   ```
4. **Decommission the old KEK**: Once `RemainingRows` is `0`, remove the old KEK wrapper from your keyring configuration.

### How rewrap operates

- Runs in short, PostgreSQL-managed batch transactions using `FOR UPDATE SKIP LOCKED` so concurrent rewrap workers run safely.
- Verifies and preserves each row's canonical `KeyScope.AAD()` (`scope`, `scope_id`, `key_version`) during unwrap and wrap; if a row's ciphertext was tampered with or transplanted, the batch fails with `encryption.ErrDecryption` and rolls back.
- Uses native server-side re-encryption (`kms:ReEncrypt`) automatically when both source and target wrappers are `*awskms.Wrapper` instances sharing a client, and falls back to `Unwrap` + `Wrap` (with immediate memory scrubbing) when migrating across different providers.
- Covers both active and soft-revoked DEK rows without modifying `key_version` or touching application ciphertexts.

## Deterministic blind indexing (HMAC hashing)

Because AES-256-GCM uses random nonces for every encryption call, encrypting the same plaintext twice produces different ciphertexts. This prevents direct SQL equality queries (`WHERE email = $1`) and unique constraints on encrypted columns.

`hash.HMACHasher` provides deterministic blind indexing using HMAC-SHA256:

```go
package main

import (
	"fmt"
	"log"

	"eventsalsa.dev/encryption/hash"
)

func main() {
	// Secret key dedicated to HMAC blind indexing (separate from KEKs)
	hmacKey := []byte("secret-hmac-key-min-32-bytes-long")
	hasher, err := hash.NewHMACHasher(hmacKey)
	if err != nil {
		log.Fatalf("create HMAC hasher: %v", err)
	}

	// Hash plaintext to a deterministic hex digest
	digest1 := hasher.Hash("alice@example.com")
	digest2 := hasher.Hash("alice@example.com")

	fmt.Println("Digest 1:", digest1)
	fmt.Println("Digest 2:", digest2)
	fmt.Println("Equal:", digest1 == digest2) // true
}
```

Use deterministic blind indexes for:
- Enforcing uniqueness constraints in database tables using nullable `UNIQUE` columns (for example, `email_bidx TEXT UNIQUE` or a partial index `WHERE email_bidx IS NOT NULL`), canonicalizing inputs (such as `strings.TrimSpace` + `strings.ToLower`) before hashing and writing SQL `NULL` (never `HMAC("")`) on empty or redacted values.
- Locating records by sensitive identifiers without storing plaintext.
- Generating deterministic stream IDs from sensitive keys.

:::note
Keep the HMAC secret key separate from KEKs. The HMAC key must remain stable for queries to resolve accurately across restarts.
:::

## Encryption in transit (cross-BC contracts and relays)

Application-layer envelope encryption protects sensitive payloads while they sit in message brokers, durable SQL outboxes, and dead-letter queues. It complements (and does not replace) transport-layer security such as TLS/mTLS and PostgreSQL `sslmode`.

### Choosing a KEK strategy

| Strategy | Blast radius & least privilege | 1:N event pub/sub | Operational complexity | When to use |
| :--- | :--- | :--- | :--- | :--- |
| **Single shared system KEK** | Wide (every BC can unwrap every contract) | Simple | Lowest | Prototypes or single-trust-boundary apps only |
| **Scoped rotatable KEK pool** (default) | Narrow (KMS IAM grants producers `Wrap`, authorized consumers `Unwrap`) | Clean (one wrapped DEK; publishers stay decoupled from subscribers) | Moderate (rotate via `kek.Keyring`) | Default for cross-BC contracts and relays |
| **Per-BC asymmetric keypairs** | Strongest for 1:1 | Awkward (publisher must wrap the DEK once per subscriber BC) | Highest (key distribution & rotation across services) | Cross-org or zero-trust boundaries without a shared KMS |

Note that asymmetric public-key encryption alone does not authenticate who sent a message; sender authenticity still requires broker/mTLS ACLs or a separate signature.

### Two wire patterns

- **Intra-BC queued messages (`outbox_messages`, internal topics):** Use whole-payload stateful encryption (`entity` or `bucket` scope) with `eventsalsa.dev/cqrs/messaging` headers and `messaging.BuildAAD`. Internal messages are often JSON or Go structs inside one trust boundary.
- **Cross-BC Proto integration contracts:** Embed a stateless `SealedPayload` sub-message inside the Proto contract (terminated at Producer and Inbound ACLs) so routing IDs, event IDs, and non-PII fields remain readable without calling KMS. Grouping sensitive fields into one `SealedPayload` pays a single KMS wrap/unwrap per message instead of one per field. Keep the outer Watermill message at `MetaEncryption: none`; reserve `MetaEncryption: transit` for whole-payload stateless relays.

```protobuf
message SealedPayload {
  string algorithm = 1;  // e.g. "aes-256-gcm"; validated against receiver allowlist
  string kek_id = 2;     // KEK identifier used to wrap wrapped_dek
  bytes wrapped_dek = 3; // stateless DEK wrapped by kek_id (bound to recomputed AAD)
  bytes ciphertext = 4;  // AEAD output: [nonce][ciphertext][tag]
}
```

- **`nonce` is omitted** because `cipher.Cipher` (such as `cipher/aesgcm`) already packs `[nonce][ciphertext][tag]` inside `ciphertext`.
- **`aad` is omitted** because the receiver must independently recompute expected AAD from stable outer contract metadata (for example, `messaging.BuildAAD(eventID, contractType, producerBC)`, never the physical transport topic name). Reading `aad` from inside the sealed message would allow a transplanted blob to pass verification.

### Stateless `envelope.Seal` and `envelope.Open`

Use `envelope.Seal` and `envelope.Open` when no `KeyScope` or PostgreSQL `encryption_keys` row is needed. Both methods bind `aad` to the KEK wrap/unwrap and the payload AEAD, validate non-empty blob fields before calling KMS, and scrub the ephemeral plaintext DEK before returning:

```go
package app

import (
	"context"
	"fmt"

	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/encryption/envelope"
)

const sealedAlgorithmAESGCM = "aes-256-gcm"

func SealContractPayload(ctx context.Context, env *envelope.Envelope, eventID, contractType, producerBC string, plaintext []byte) (string, envelope.SealedBlob, error) {
	aad, err := messaging.BuildAAD(eventID, contractType, producerBC)
	if err != nil {
		return "", envelope.SealedBlob{}, err
	}
	blob, err := env.Seal(ctx, plaintext, aad)
	if err != nil {
		return "", envelope.SealedBlob{}, err
	}
	return sealedAlgorithmAESGCM, blob, nil
}

func OpenContractPayload(ctx context.Context, env *envelope.Envelope, algorithm string, blob envelope.SealedBlob, eventID, contractType, producerBC string) ([]byte, error) {
	if algorithm != sealedAlgorithmAESGCM {
		return nil, fmt.Errorf("unsupported sealed payload algorithm: %q", algorithm)
	}
	aad, err := messaging.BuildAAD(eventID, contractType, producerBC)
	if err != nil {
		return nil, err
	}
	return env.Open(ctx, blob, aad)
}
```

### Remediating `CHOREO105` on `@encrypt(erasable)` contracts

Stateless transit DEKs cannot be crypto-shredded once a message leaves the producer. When `choreo lint` emits `CHOREO105` on a contract field marked `@encrypt(erasable)`, pick one of:

1. **Minimize:** Omit the sensitive field from the integration contract altogether.
2. **Claim-check:** Publish only an opaque reference ID and let authorized consumers fetch current state via API/query.
3. **Cross-BC erasure fan-out:** Keep the contract field only when downstream contexts genuinely need it, and propagate erasure events so each downstream context destroys its own at-rest subject key.

## Pluggable ciphers, AAD binding, and memory hygiene

### Pluggable symmetric AEAD cipher

`eventsalsa.dev/encryption` defaults to AES-256-GCM (`cipher/aesgcm`), but you can supply any authenticated symmetric algorithm by implementing `cipher.Cipher`:

```go
package cipher

type Cipher interface {
	Encrypt(key, plaintext, aad []byte) ([]byte, error)
	Decrypt(key, ciphertext, aad []byte) ([]byte, error)
	KeySize() int
}
```

Pass your custom cipher into `envelope.New(keyring, customCipher)`.

### Scope AAD and payload AAD

`eventsalsa.dev/encryption` uses Additional Authenticated Data (AAD) at two levels:

1. **Automatic DEK Scope AAD**: Every DEK wrapped by `envelope.Envelope` is automatically bound to `encryption.KeyScope{Scope, ScopeID, KeyVersion}.AAD()`, serialized in a collision-free length-prefixed binary format.
2. **Optional Payload AAD**: Every `Encrypt`, `Decrypt`, `EncryptString`, and `DecryptString` method on `envelope.Envelope` and `envelope.Session` accepts an `aad []byte` parameter. You can pass contextual metadata (such as an event ID, stream ID, or field name) to bind a ciphertext to its exact location in your domain model, or pass `nil` when payload AAD is not needed.

### Memory hygiene

Plaintext DEKs should never linger in the Go heap longer than necessary:

- Single-shot calls (`env.Encrypt`, `env.Decrypt`, `env.EncryptString`, `env.DecryptString`) automatically scrub the unwrapped DEK via `encryption.ZeroBytes` before returning.
- When using `env.OpenSession(ctx, key)`, always `defer session.Close()` immediately to zero the session's DEK buffer.
- When working with raw DEKs via `env.UnwrapDEK` or `env.GenerateDEK`, always `defer encryption.ZeroBytes(dek)`.

### Sentinel errors

All packages return shared sentinel errors defined in root `eventsalsa.dev/encryption`:

| Sentinel Error | Description |
| :--- | :--- |
| `encryption.ErrKeyNotFound` | The requested DEK or KEK was not found in the store or keyring. |
| `encryption.ErrKeyExists` | A key for the specified `(scope, scopeID)` already exists during `CreateKey`. |
| `encryption.ErrEncryption` | Symmetric encryption or KEK wrapping failed. |
| `encryption.ErrDecryption` | Decryption or AEAD authentication tag / AAD verification failed. |
| `encryption.ErrInvalidKeySize` | Provided key size does not match the cipher's requirement. |
| `encryption.ErrKeyRevoked` | The requested key version has been soft-revoked. |
| `encryption.ErrKeyDestroyed` | The key has been permanently destroyed. |
| `encryption.ErrSessionClosed` | An operation was attempted on a closed `envelope.Session`, `local.Wrapper`, or `kek.CachingKeyring`. |
| `encryption.ErrInvalidConfig` | Required configuration, scope identifiers, or arguments are invalid or empty. |
