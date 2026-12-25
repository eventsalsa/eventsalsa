package local_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/kek/local"
)

type recordingCipher struct {
	keySize     int
	encryptHits int
	decryptHits int
}

func (c *recordingCipher) Encrypt(key, plaintext, aad []byte) ([]byte, error) {
	c.encryptHits++
	out := make([]byte, len(plaintext), len(plaintext)+len(aad))
	for i := range plaintext {
		out[i] = plaintext[i] ^ 0x5a
	}
	out = append(out, aad...)
	return out, nil
}

func (c *recordingCipher) Decrypt(key, ciphertext, aad []byte) ([]byte, error) {
	c.decryptHits++
	if !bytes.HasSuffix(ciphertext, aad) {
		return nil, encryption.ErrDecryption
	}
	body := ciphertext[:len(ciphertext)-len(aad)]
	out := make([]byte, len(body))
	for i := range body {
		out[i] = body[i] ^ 0x5a
	}
	return out, nil
}

func (c *recordingCipher) KeySize() int {
	return c.keySize
}

func writeKeyFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWrapperRoundtripAndClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatal(err)
	}

	w, err := local.NewWrapper("k1", rawKey)
	if err != nil {
		t.Fatalf("NewWrapper: %v", err)
	}

	// Mutating caller's rawKey slice must not affect Wrapper (defensive copy).
	encryption.ZeroBytes(rawKey)

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope:user:1")

	encDEK, err := w.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	// Wrong AAD must fail
	if _, err := w.Unwrap(ctx, encDEK, []byte("wrong-aad")); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap with wrong AAD: err = %v, want ErrDecryption", err)
	}

	got, err := w.Unwrap(ctx, encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("Unwrap = %x, want %x", got, dek)
	}

	w.Close()
	if _, err := w.Wrap(ctx, dek, aad); !errors.Is(err, encryption.ErrSessionClosed) {
		t.Fatalf("Wrap after Close: err = %v, want ErrSessionClosed", err)
	}
	if _, err := w.Unwrap(ctx, encDEK, aad); !errors.Is(err, encryption.ErrSessionClosed) {
		t.Fatalf("Unwrap after Close: err = %v, want ErrSessionClosed", err)
	}
}

func TestNewKeyringFromFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(rawKey) + "\n"
	keyPath := writeKeyFile(t, dir, "key1.b64", []byte(encoded))

	kr, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"key-1": keyPath},
		ActiveKeyID: "key-1",
	})
	if err != nil {
		t.Fatalf("NewKeyringFromFiles: %v", err)
	}

	dek := []byte("0123456789abcdef0123456789abcdef")
	kekID, encDEK, err := kr.Wrap(ctx, dek, []byte("aad"))
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if kekID != "key-1" {
		t.Fatalf("kekID = %q, want key-1", kekID)
	}

	got, err := kr.Unwrap(ctx, "key-1", encDEK, []byte("aad"))
	if err != nil {
		t.Fatalf("Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("got %x, want %x", got, dek)
	}
}

func TestNewKeyringFromFiles_Errors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Empty config
	if _, err := local.NewKeyringFromFiles(local.FileConfig{}); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("empty FileConfig: err = %v, want ErrInvalidConfig", err)
	}

	// Missing file
	if _, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": filepath.Join(dir, "nope.key")},
		ActiveKeyID: "k1",
	}); err == nil {
		t.Fatal("expected error for missing file")
	}

	// Invalid base64
	badB64 := writeKeyFile(t, dir, "bad.b64", []byte("not-valid-base64!!!"))
	if _, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": badB64},
		ActiveKeyID: "k1",
	}); err == nil {
		t.Fatal("expected error for invalid base64")
	}

	// Wrong key size (16 bytes instead of 32)
	shortPath := writeKeyFile(t, dir, "short.b64", []byte(base64.StdEncoding.EncodeToString(make([]byte, 16))))
	if _, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": shortPath},
		ActiveKeyID: "k1",
	}); !errors.Is(err, encryption.ErrInvalidKeySize) {
		t.Fatalf("wrong key size: err = %v, want ErrInvalidKeySize", err)
	}
}

func TestNewWrapper_Options(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("custom cipher", func(t *testing.T) {
		t.Parallel()
		c := &recordingCipher{keySize: 16}
		w, err := local.NewWrapper("custom", make([]byte, 16), local.WithCipher(c))
		if err != nil {
			t.Fatalf("NewWrapper: %v", err)
		}
		defer w.Close()

		dek := []byte("secret-dek-bytes")
		aad := []byte("scope:u:1")
		ct, err := w.Wrap(ctx, dek, aad)
		if err != nil {
			t.Fatalf("Wrap: %v", err)
		}
		pt, err := w.Unwrap(ctx, ct, aad)
		if err != nil {
			t.Fatalf("Unwrap: %v", err)
		}
		if !bytes.Equal(pt, dek) {
			t.Fatalf("Unwrap = %q, want %q", pt, dek)
		}
		if c.encryptHits != 1 || c.decryptHits != 1 {
			t.Fatalf("cipher hits = (enc:%d, dec:%d), want (1, 1)", c.encryptHits, c.decryptHits)
		}
	})

	t.Run("nil cipher", func(t *testing.T) {
		t.Parallel()
		_, err := local.NewWrapper("k1", make([]byte, 32), local.WithCipher(nil))
		if !errors.Is(err, encryption.ErrInvalidConfig) {
			t.Fatalf("error = %v, want ErrInvalidConfig", err)
		}
		if !strings.Contains(err.Error(), "cipher must not be nil") {
			t.Fatalf("error = %q, want substring %q", err.Error(), "cipher must not be nil")
		}
	})

	t.Run("typed-nil cipher", func(t *testing.T) {
		t.Parallel()
		var typedNil *aesgcm.Cipher
		_, err := local.NewWrapper("k1", make([]byte, 32), local.WithCipher(typedNil))
		if !errors.Is(err, encryption.ErrInvalidConfig) {
			t.Fatalf("error = %v, want ErrInvalidConfig", err)
		}
		if !strings.Contains(err.Error(), "cipher must not be nil") {
			t.Fatalf("error = %q, want substring %q", err.Error(), "cipher must not be nil")
		}
	})

	t.Run("nil option", func(t *testing.T) {
		t.Parallel()
		_, err := local.NewWrapper("k1", make([]byte, 32), nil)
		if !errors.Is(err, encryption.ErrInvalidConfig) {
			t.Fatalf("error = %v, want ErrInvalidConfig", err)
		}
		if !strings.Contains(err.Error(), "option must not be nil") {
			t.Fatalf("error = %q, want substring %q", err.Error(), "option must not be nil")
		}
	})

	t.Run("option error propagated", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("boom")
		opt := func(*local.Wrapper) error { return wantErr }
		_, err := local.NewWrapper("k1", make([]byte, 32), opt)
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
	})
}

func TestNewKeyringFromMap_ClosesWrappersOnFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	assertClosed := func(t *testing.T, wrappers []*local.Wrapper) {
		t.Helper()
		for i, w := range wrappers {
			if _, err := w.Wrap(ctx, []byte("dek"), []byte("aad")); !errors.Is(err, encryption.ErrSessionClosed) {
				t.Fatalf("wrapper %d Wrap after failure: err = %v, want ErrSessionClosed", i, err)
			}
			if _, err := w.Unwrap(ctx, []byte("ct"), []byte("aad")); !errors.Is(err, encryption.ErrSessionClosed) {
				t.Fatalf("wrapper %d Unwrap after failure: err = %v, want ErrSessionClosed", i, err)
			}
		}
	}

	t.Run("option failure on second wrapper", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("second option failed")
		var created []*local.Wrapper
		captureAndFail := func(w *local.Wrapper) error {
			if len(created) == 1 {
				return wantErr
			}
			created = append(created, w)
			return nil
		}

		_, err := local.NewKeyringFromMap(map[string][]byte{
			"k1": make([]byte, 32),
			"k2": make([]byte, 32),
		}, "k1", captureAndFail)
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
		if len(created) != 1 {
			t.Fatalf("captured %d wrappers, want 1", len(created))
		}
		assertClosed(t, created)
	})

	t.Run("invalid key size closes prior wrapper", func(t *testing.T) {
		t.Parallel()
		var created []*local.Wrapper
		capture := func(w *local.Wrapper) error {
			if w.ID() == "a-good" {
				created = append(created, w)
			}
			return nil
		}

		_, err := local.NewKeyringFromMap(map[string][]byte{
			"a-good": make([]byte, 32),
			"z-bad":  make([]byte, 16),
		}, "a-good", capture)
		if !errors.Is(err, encryption.ErrInvalidKeySize) {
			t.Fatalf("error = %v, want ErrInvalidKeySize", err)
		}
		if len(created) != 1 {
			t.Fatalf("captured %d wrappers, want 1", len(created))
		}
		assertClosed(t, created)
	})

	t.Run("keyring validation failure closes all wrappers", func(t *testing.T) {
		t.Parallel()
		var created []*local.Wrapper
		capture := func(w *local.Wrapper) error {
			created = append(created, w)
			return nil
		}

		_, err := local.NewKeyringFromMap(map[string][]byte{
			"k1": make([]byte, 32),
			"k2": make([]byte, 32),
		}, "missing", capture)
		if !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("error = %v, want ErrKeyNotFound", err)
		}
		if len(created) != 2 {
			t.Fatalf("captured %d wrappers, want 2", len(created))
		}
		assertClosed(t, created)
	})
}

func TestNewKeyringFromFiles_ForwardsOptions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	rawKey := make([]byte, 16)
	encoded := base64.StdEncoding.EncodeToString(rawKey)
	keyPath := writeKeyFile(t, dir, "custom.b64", []byte(encoded))

	c := &recordingCipher{keySize: 16}
	kr, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": keyPath},
		ActiveKeyID: "k1",
	}, local.WithCipher(c))
	if err != nil {
		t.Fatalf("NewKeyringFromFiles with custom cipher: %v", err)
	}
	if _, _, err := kr.Wrap(ctx, []byte("dek"), []byte("aad")); err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if c.encryptHits != 1 {
		t.Fatalf("encryptHits = %d, want 1", c.encryptHits)
	}

	if _, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": keyPath},
		ActiveKeyID: "k1",
	}, local.WithCipher(nil)); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("WithCipher(nil): err = %v, want ErrInvalidConfig", err)
	}

	if _, err := local.NewKeyringFromFiles(local.FileConfig{
		KeyPaths:    map[string]string{"k1": keyPath},
		ActiveKeyID: "k1",
	}, nil); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil option: err = %v, want ErrInvalidConfig", err)
	}
}

func TestNewKeyringDeterministicErrorOrdering(t *testing.T) {
	t.Parallel()

	t.Run("NewKeyringFromMap reports lowest key ID first", func(t *testing.T) {
		t.Parallel()
		_, err := local.NewKeyringFromMap(map[string][]byte{
			"z-bad": make([]byte, 16),
			"m-bad": make([]byte, 16),
			"a-bad": make([]byte, 16),
		}, "a-bad")
		if !errors.Is(err, encryption.ErrInvalidKeySize) {
			t.Fatalf("err = %v, want ErrInvalidKeySize", err)
		}
		if !strings.Contains(err.Error(), `"a-bad"`) {
			t.Fatalf("err = %q, want key ID %q first", err.Error(), "a-bad")
		}
	})

	t.Run("NewKeyringFromFiles reports lowest key ID first on read error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		_, err := local.NewKeyringFromFiles(local.FileConfig{
			KeyPaths: map[string]string{
				"z-missing": filepath.Join(dir, "z.key"),
				"m-missing": filepath.Join(dir, "m.key"),
				"a-missing": filepath.Join(dir, "a.key"),
			},
			ActiveKeyID: "a-missing",
		})
		if err == nil {
			t.Fatal("expected read error")
		}
		if !strings.Contains(err.Error(), `"a-missing"`) {
			t.Fatalf("err = %q, want key ID %q first", err.Error(), "a-missing")
		}
	})

	t.Run("NewKeyringFromFiles reports lowest key ID first on decode error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		badZ := writeKeyFile(t, dir, "z.b64", []byte("!!!"))
		badM := writeKeyFile(t, dir, "m.b64", []byte("!!!"))
		badA := writeKeyFile(t, dir, "a.b64", []byte("!!!"))
		_, err := local.NewKeyringFromFiles(local.FileConfig{
			KeyPaths: map[string]string{
				"z-bad": badZ,
				"m-bad": badM,
				"a-bad": badA,
			},
			ActiveKeyID: "a-bad",
		})
		if err == nil {
			t.Fatal("expected decode error")
		}
		if !strings.Contains(err.Error(), `"a-bad"`) {
			t.Fatalf("err = %q, want key ID %q first", err.Error(), "a-bad")
		}
	})

	t.Run("NewKeyringFromFiles reports lowest key ID first on key size error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		short := []byte(base64.StdEncoding.EncodeToString(make([]byte, 16)))
		shortZ := writeKeyFile(t, dir, "z.b64", short)
		shortA := writeKeyFile(t, dir, "a.b64", short)
		_, err := local.NewKeyringFromFiles(local.FileConfig{
			KeyPaths: map[string]string{
				"z-short": shortZ,
				"a-short": shortA,
			},
			ActiveKeyID: "a-short",
		})
		if !errors.Is(err, encryption.ErrInvalidKeySize) {
			t.Fatalf("err = %v, want ErrInvalidKeySize", err)
		}
		if !strings.Contains(err.Error(), `"a-short"`) {
			t.Fatalf("err = %q, want key ID %q first", err.Error(), "a-short")
		}
	})
}
