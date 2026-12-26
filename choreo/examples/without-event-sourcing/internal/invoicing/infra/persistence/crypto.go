package persistence

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/store"
)

const (
	// ScopeInvoiceEmail identifies erasable per-invoice DEKs encrypting customer_email.
	ScopeInvoiceEmail = "invoice_email"
	// ScopeCustomerTaxID identifies rotatable per-customer DEKs encrypting tax_id.
	ScopeCustomerTaxID = "customer_tax_id"

	localKEKID   = "local-invoicing-v1"
	localKEKSize = 32
	// RedactedValue replaces encrypted fields after crypto-shredding.
	RedactedValue = "[REDACTED]"
)

// KeyStore is a minimal in-memory DEK store keyed by (scope, scopeID) for the example.
// Production services use eventsalsa.dev/encryption/postgres.Store backed by PostgreSQL.
type KeyStore struct {
	env       *envelope.Envelope
	closeKEK  func()
	keys      map[keyScope]*encryption.EncryptedKey
	destroyed map[keyScope]bool
	mu        sync.RWMutex
}

type keyScope struct {
	scope   string
	scopeID string
}

// NewLocalCryptoStore initializes an envelope encryptor backed by a real in-process AES-256-GCM
// local KEK wrapper (eventsalsa.dev/encryption/kek/local).
func NewLocalCryptoStore(rawKEK []byte) (*KeyStore, error) {
	if len(rawKEK) == 0 {
		rawKEK = make([]byte, localKEKSize)
		if _, err := rand.Read(rawKEK); err != nil {
			return nil, fmt.Errorf("invoicing crypto: generate local KEK: %w", err)
		}
		defer encryption.ZeroBytes(rawKEK)
	}
	w, err := local.NewWrapper(localKEKID, rawKEK)
	if err != nil {
		return nil, fmt.Errorf("invoicing crypto: new local wrapper: %w", err)
	}
	kr, err := local.NewKeyringFromMap(map[string][]byte{localKEKID: rawKEK}, localKEKID)
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("invoicing crypto: new keyring: %w", err)
	}
	return &KeyStore{
		env:       envelope.New(kr, aesgcm.New()),
		closeKEK:  w.Close,
		keys:      make(map[keyScope]*encryption.EncryptedKey),
		destroyed: make(map[keyScope]bool),
	}, nil
}

// Close scrubs the local KEK wrapper material.
func (s *KeyStore) Close() {
	if s != nil && s.closeKEK != nil {
		s.closeKEK()
	}
}

func (s *KeyStore) generateEncryptedKey(ctx context.Context, scope, scopeID string, version int) (*encryption.EncryptedKey, error) {
	dek, err := s.env.GenerateDEK()
	if err != nil {
		return nil, err
	}
	defer encryption.ZeroBytes(dek)

	ks := encryption.KeyScope{
		Scope:      scope,
		ScopeID:    scopeID,
		KeyVersion: version,
	}
	kekID, wrappedDEK, err := s.env.WrapDEK(ctx, ks, dek)
	if err != nil {
		return nil, err
	}
	return &encryption.EncryptedKey{
		Scope:        scope,
		ScopeID:      scopeID,
		KeyVersion:   version,
		KEKID:        kekID,
		EncryptedDEK: wrappedDEK,
		CreatedAt:    time.Now().UTC(),
	}, nil
}

// GetOrCreateKey returns the active DEK for (scope, scopeID), creating version 1 when absent.
func (s *KeyStore) GetOrCreateKey(ctx context.Context, scope, scopeID string) (*encryption.EncryptedKey, error) {
	ks := keyScope{scope: scope, scopeID: scopeID}
	s.mu.RLock()
	if s.destroyed[ks] {
		s.mu.RUnlock()
		return nil, encryption.ErrKeyDestroyed
	}
	if existing, ok := s.keys[ks]; ok {
		s.mu.RUnlock()
		return existing, nil
	}
	s.mu.RUnlock()

	created, err := s.generateEncryptedKey(ctx, scope, scopeID, 1)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed[ks] {
		return nil, encryption.ErrKeyDestroyed
	}
	if existing, ok := s.keys[ks]; ok {
		return existing, nil
	}
	s.keys[ks] = created
	return created, nil
}

// GetActiveKey returns the active DEK for (scope, scopeID) or encryption.ErrKeyNotFound.
func (s *KeyStore) GetActiveKey(scope, scopeID string) (*encryption.EncryptedKey, error) {
	ks := keyScope{scope: scope, scopeID: scopeID}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if key, ok := s.keys[ks]; ok {
		return key, nil
	}
	return nil, encryption.ErrKeyNotFound
}

// RotateKey replaces the active DEK for (scope, scopeID) with a freshly generated next version.
func (s *KeyStore) RotateKey(ctx context.Context, scope, scopeID string) (*encryption.EncryptedKey, error) {
	ks := keyScope{scope: scope, scopeID: scopeID}
	s.mu.RLock()
	if s.destroyed[ks] {
		s.mu.RUnlock()
		return nil, encryption.ErrKeyDestroyed
	}
	nextVersion := 1
	if existing, ok := s.keys[ks]; ok {
		nextVersion = existing.KeyVersion + 1
	}
	s.mu.RUnlock()

	rotated, err := s.generateEncryptedKey(ctx, scope, scopeID, nextVersion)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed[ks] {
		return nil, encryption.ErrKeyDestroyed
	}
	s.keys[ks] = rotated
	return rotated, nil
}

// DestroyKeys permanently tombstones and deletes the DEK for (scope, scopeID) (crypto-shredding).
func (s *KeyStore) DestroyKeys(scope, scopeID string) {
	ks := keyScope{scope: scope, scopeID: scopeID}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, ks)
	s.destroyed[ks] = true
}

// NewEventCodec constructs the generated eventmap-gen Codec wired with real envelope encryption
// for InvoiceIssued.v1.CustomerEmail (@encrypt(erasable)) and InvoiceIssued.v1.TaxID
// (@encrypt(rotatable, by: customer_id)).
func NewEventCodec(crypto *KeyStore) (*Codec[*KeyStore], error) {
	if crypto == nil {
		return nil, errors.New("invoicing persistence: crypto store cannot be nil")
	}
	return NewCodec(CustomCodecs[*KeyStore]{
		InvoiceIssuedV1CustomerEmail: FieldCodec[*KeyStore, v1.InvoiceIssued, string]{
			Encode: func(ctx context.Context, dep *KeyStore, _, streamID string, _ v1.InvoiceIssued, val string) (json.RawMessage, error) {
				key, err := dep.GetOrCreateKey(ctx, ScopeInvoiceEmail, streamID)
				if err != nil {
					return nil, err
				}
				ct, err := dep.env.EncryptString(ctx, key, val, []byte("field:customer_email"))
				if err != nil {
					return nil, err
				}
				return json.Marshal(ct)
			},
			Decode: func(ctx context.Context, dep *KeyStore, pe store.PersistedEvent, raw json.RawMessage) (string, error) {
				var ct string
				if err := json.Unmarshal(raw, &ct); err != nil {
					return "", fmt.Errorf("decode customer_email: %w", err)
				}
				key, err := dep.GetActiveKey(ScopeInvoiceEmail, pe.StreamID)
				if errors.Is(err, encryption.ErrKeyNotFound) {
					return RedactedValue, nil
				}
				if err != nil {
					return "", err
				}
				return dep.env.DecryptString(ctx, key, ct, []byte("field:customer_email"))
			},
		},
		InvoiceIssuedV1TaxID: FieldCodec[*KeyStore, v1.InvoiceIssued, string]{
			Encode: func(ctx context.Context, dep *KeyStore, _, _ string, ev v1.InvoiceIssued, val string) (json.RawMessage, error) {
				key, err := dep.GetOrCreateKey(ctx, ScopeCustomerTaxID, ev.CustomerID)
				if err != nil {
					return nil, err
				}
				ct, err := dep.env.EncryptString(ctx, key, val, []byte("field:tax_id"))
				if err != nil {
					return nil, err
				}
				return json.Marshal(ct)
			},
			Decode: func(ctx context.Context, dep *KeyStore, pe store.PersistedEvent, raw json.RawMessage) (string, error) {
				var ct string
				if err := json.Unmarshal(raw, &ct); err != nil {
					return "", fmt.Errorf("decode tax_id: %w", err)
				}
				var header struct {
					CustomerID string `json:"customer_id"`
				}
				if err := json.Unmarshal(pe.Payload, &header); err != nil {
					return "", fmt.Errorf("decode tax_id customer_id: %w", err)
				}
				if header.CustomerID == "" {
					return "", errors.New("decode tax_id: missing customer_id in payload")
				}
				key, err := dep.GetActiveKey(ScopeCustomerTaxID, header.CustomerID)
				if err != nil {
					return "", err
				}
				return dep.env.DecryptString(ctx, key, ct, []byte("field:tax_id"))
			},
		},
	})
}
