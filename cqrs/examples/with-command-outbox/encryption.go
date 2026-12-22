package commandoutbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/envelope"
	encpostgres "eventsalsa.dev/encryption/postgres"
)

type pgxExecutor interface {
	Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
	Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
}

// PermanentError marks failures that should bypass middleware.Retry and route
// straight to the poison queue.
type PermanentError struct {
	Err error
}

// Error implements error.
func (e *PermanentError) Error() string {
	return e.Err.Error()
}

// Unwrap exposes the underlying error.
func (e *PermanentError) Unwrap() error {
	return e.Err
}

// IsPermanent satisfies the retry filter contract.
func (*PermanentError) IsPermanent() bool {
	return true
}

// Permanent wraps err as non-retryable.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsPermanent reports whether err (or any wrapped error) is marked permanent.
func IsPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}

// EncryptPayload ensures an active DEK exists for (scope, scopeID), encrypts
// plaintext with topic-independent messaging.BuildAAD(msgUUID, msgType, bc),
// and returns the ciphertext alongside the canonical EncryptionHeader.
func EncryptPayload(
	ctx context.Context,
	envEngine *envelope.Envelope,
	keyStore *encpostgres.Store,
	conn pgxExecutor,
	scope string,
	scopeID string,
	msgUUID string,
	msgType string,
	bc string,
	plaintext []byte,
) ([]byte, messaging.EncryptionHeader, error) {
	key, err := keyStore.GetActiveKey(ctx, conn, scope, scopeID)
	if errors.Is(err, encryption.ErrKeyNotFound) {
		key, err = keyStore.CreateKey(ctx, conn, scope, scopeID)
	}
	if err != nil {
		return nil, messaging.EncryptionHeader{}, fmt.Errorf("load/create key %s/%s: %w", scope, scopeID, err)
	}

	aad, err := messaging.BuildAAD(msgUUID, msgType, bc)
	if err != nil {
		return nil, messaging.EncryptionHeader{}, fmt.Errorf("build AAD: %w", err)
	}

	ciphertext, err := envEngine.Encrypt(ctx, key, plaintext, aad)
	if err != nil {
		return nil, messaging.EncryptionHeader{}, fmt.Errorf("encrypt payload: %w", err)
	}

	return ciphertext, messaging.EncryptionHeader{
		Version:    "1",
		Scope:      key.Scope,
		ScopeID:    key.ScopeID,
		KeyVersion: key.KeyVersion,
	}, nil
}

// DecryptOption configures NewDecryptMiddleware.
type DecryptOption func(*decryptConfig)

type decryptConfig struct {
	onDestroyed func(*message.Message)
}

// OnDestroyedSkipped registers an observer invoked when a message's DEK has
// been crypto-shredded (tombstoned) and the message is acked and skipped.
func OnDestroyedSkipped(fn func(*message.Message)) DecryptOption {
	return func(cfg *decryptConfig) {
		cfg.onDestroyed = fn
	}
}

// NewDecryptMiddleware builds the Watermill middleware mounted inside
// PoisonQueueWithFilter -> Retry -> Recoverer.
//
// When sharing a single *message.Router with forwarder.NewForwarder, attach
// this middleware per consumer handler via handler.AddMiddleware(decryptMW)
// (not router.AddMiddleware) so forwarder's outer envelope messages bypass
// inner eventsalsa_* parsing while consumer handlers keep the exact
// PoisonQueueWithFilter -> Retry -> Recoverer -> Decrypt -> Handler order.
//
// Crucially, it clones msg before replacing Payload with decrypted plaintext so
// that any downstream handler failure leaves the original ciphertext message
// untouched for PoisonQueueWithFilter (guaranteeing eventsalsa.poison never
// leaks plaintext).
func NewDecryptMiddleware(
	envEngine *envelope.Envelope,
	keyStore *encpostgres.Store,
	pool *pgxpool.Pool,
	opts ...DecryptOption,
) message.HandlerMiddleware {
	var cfg decryptConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(orig *message.Message) ([]*message.Message, error) {
			env, err := messaging.ParseFromMap(orig.Metadata)
			if err != nil {
				return nil, Permanent(fmt.Errorf("parse messaging envelope: %w", err))
			}

			if env.Encryption == messaging.EncryptionNone {
				return next(orig)
			}
			if env.Encryption != messaging.EncryptionEntity && env.Encryption != messaging.EncryptionBucket {
				return nil, Permanent(fmt.Errorf("unsupported encryption mode %q", env.Encryption))
			}

			ctx := orig.Context()
			key, err := keyStore.GetKey(ctx, pool, env.Enc.Scope, env.Enc.ScopeID, env.Enc.KeyVersion)
			if errors.Is(err, encryption.ErrKeyNotFound) {
				destroyed, checkErr := keyStore.IsDestroyed(ctx, pool, env.Enc.Scope, env.Enc.ScopeID)
				if checkErr != nil {
					return nil, fmt.Errorf("check tombstone %s/%s: %w", env.Enc.Scope, env.Enc.ScopeID, checkErr)
				}
				if destroyed {
					if cfg.onDestroyed != nil {
						cfg.onDestroyed(orig)
					}
					return nil, nil
				}
				return nil, Permanent(fmt.Errorf("%w: %s/%s v%d", encryption.ErrKeyNotFound, env.Enc.Scope, env.Enc.ScopeID, env.Enc.KeyVersion))
			}
			if err != nil {
				return nil, fmt.Errorf("get key %s/%s v%d: %w", env.Enc.Scope, env.Enc.ScopeID, env.Enc.KeyVersion, err)
			}

			aad, err := messaging.BuildAAD(orig.UUID, env.Type, env.BC)
			if err != nil {
				return nil, Permanent(fmt.Errorf("build AAD: %w", err))
			}

			plaintext, err := envEngine.Decrypt(ctx, key, orig.Payload, aad)
			if err != nil {
				return nil, Permanent(fmt.Errorf("decrypt payload: %w", err))
			}

			// Clone so PoisonQueueWithFilter always retains the original ciphertext payload.
			decrypted := orig.Copy()
			decrypted.Payload = plaintext
			decrypted.SetContext(ctx)
			return next(decrypted)
		}
	}
}
