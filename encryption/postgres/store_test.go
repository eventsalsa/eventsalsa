package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/testutil"
)

func TestStoreTombstonesFQTN(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())

	defaultStore := NewStore(env, Config{})
	if got := defaultStore.tombstonesFQTN(); got != "infrastructure.encryption_keys_tombstones" {
		t.Fatalf("default tombstonesFQTN = %q, want %q", got, "infrastructure.encryption_keys_tombstones")
	}

	customStore := NewStore(env, Config{Schema: "tenant_a", Table: "deks"})
	if got := customStore.tombstonesFQTN(); got != "tenant_a.deks_tombstones" {
		t.Fatalf("custom tombstonesFQTN = %q, want %q", got, "tenant_a.deks_tombstones")
	}
}

func TestScopeLockKeyUnambiguous(t *testing.T) {
	t.Parallel()

	a := scopeLockKey("infrastructure.encryption_keys", "a|b", "c")
	b := scopeLockKey("infrastructure.encryption_keys", "a", "b|c")
	if a == b {
		t.Fatalf("expected distinct lock keys for ambiguous delimiter inputs, both got %q", a)
	}

	otherTable := scopeLockKey("custom.encryption_keys", "a|b", "c")
	if a == otherTable {
		t.Fatalf("expected distinct lock keys across tables, both got %q", a)
	}
}

func TestDestroyKeysValidatesScope(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())
	store := NewStore(env, Config{})

	tests := []struct {
		name    string
		scope   string
		scopeID string
		wantErr string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1", wantErr: "scope is required"},
		{name: "empty scope ID", scope: "user", scopeID: "", wantErr: "scope ID is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := store.DestroyKeys(context.Background(), nil, tt.scope, tt.scopeID)
			if !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestDeleteKeysValidatesScope(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())
	store := NewStore(env, Config{})

	tests := []struct {
		name    string
		scope   string
		scopeID string
		wantErr string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1", wantErr: "scope is required"},
		{name: "empty scope ID", scope: "user", scopeID: "", wantErr: "scope ID is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := store.DeleteKeys(context.Background(), nil, tt.scope, tt.scopeID)
			if !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestRotateKeyValidatesScope(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())
	store := NewStore(env, Config{})

	tests := []struct {
		name    string
		scope   string
		scopeID string
		wantErr string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1", wantErr: "scope is required"},
		{name: "empty scope ID", scope: "user", scopeID: "", wantErr: "scope ID is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := store.RotateKey(context.Background(), nil, tt.scope, tt.scopeID)
			if !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestIsDestroyedValidatesScope(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())
	store := NewStore(env, Config{})

	tests := []struct {
		name    string
		scope   string
		scopeID string
		wantErr string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1", wantErr: "scope is required"},
		{name: "empty scope ID", scope: "user", scopeID: "", wantErr: "scope ID is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			destroyed, err := store.IsDestroyed(context.Background(), nil, tt.scope, tt.scopeID)
			if destroyed {
				t.Fatalf("destroyed = true, want false on invalid config")
			}
			if !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}
