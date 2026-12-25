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

	tests := []struct {
		name           string
		cfg            Config
		wantFQTN       string
		wantTombstones string
	}{
		{
			name:           "defaults",
			cfg:            Config{},
			wantFQTN:       `"infrastructure"."encryption_keys"`,
			wantTombstones: `"infrastructure"."encryption_keys_tombstones"`,
		},
		{
			name:           "custom",
			cfg:            Config{Schema: "tenant_a", Table: "deks"},
			wantFQTN:       `"tenant_a"."deks"`,
			wantTombstones: `"tenant_a"."deks_tombstones"`,
		},
		{
			name:           "reserved keywords",
			cfg:            Config{Schema: "order", Table: "user"},
			wantFQTN:       `"order"."user"`,
			wantTombstones: `"order"."user_tombstones"`,
		},
		{
			name:           "embedded quotes",
			cfg:            Config{Schema: `a"b`, Table: `c"d`},
			wantFQTN:       `"a""b"."c""d"`,
			wantTombstones: `"a""b"."c""d_tombstones"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := NewStore(env, tt.cfg)
			if got := store.fqtn(); got != tt.wantFQTN {
				t.Fatalf("fqtn = %q, want %q", got, tt.wantFQTN)
			}
			if got := store.tombstonesFQTN(); got != tt.wantTombstones {
				t.Fatalf("tombstonesFQTN = %q, want %q", got, tt.wantTombstones)
			}
		})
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

func TestGetActiveKeyValidatesScope(t *testing.T) {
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
			key, err := store.GetActiveKey(context.Background(), nil, tt.scope, tt.scopeID)
			if key != nil {
				t.Fatalf("key = %v, want nil on invalid config", key)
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

func TestGetKeyValidatesScopeAndVersion(t *testing.T) {
	t.Parallel()

	env := envelope.New(testutil.NewTestKeyring(), aesgcm.New())
	store := NewStore(env, Config{})

	tests := []struct {
		name    string
		scope   string
		scopeID string
		version int
		wantErr string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1", version: 1, wantErr: "scope is required"},
		{name: "empty scope ID", scope: "user", scopeID: "", version: 1, wantErr: "scope ID is required"},
		{name: "zero version", scope: "user", scopeID: "u-1", version: 0, wantErr: "key version must be positive"},
		{name: "negative version", scope: "user", scopeID: "u-1", version: -3, wantErr: "key version must be positive"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key, err := store.GetKey(context.Background(), nil, tt.scope, tt.scopeID, tt.version)
			if key != nil {
				t.Fatalf("key = %v, want nil on invalid config", key)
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

func TestRevokeKeysValidatesScope(t *testing.T) {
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
			err := store.RevokeKeys(context.Background(), nil, tt.scope, tt.scopeID)
			if !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestActiveKeyVersionValidatesScope(t *testing.T) {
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
			version, err := store.ActiveKeyVersion(context.Background(), nil, tt.scope, tt.scopeID)
			if version != 0 {
				t.Fatalf("version = %d, want 0 on invalid config", version)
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
