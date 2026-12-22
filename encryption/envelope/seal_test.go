package envelope_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"sync/atomic"
	"testing"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
)

type spyKeyring struct {
	inner        kek.Keyring
	wrapErr      error
	unwrapDEK    []byte
	lastWrapDEK  []byte
	lastUnwrap   []byte
	unwrapCalled atomic.Int64
}

func (s *spyKeyring) ActiveKeyID() string {
	return s.inner.ActiveKeyID()
}

func (s *spyKeyring) Wrap(ctx context.Context, dek, aad []byte) (kekID string, encryptedDEK []byte, err error) {
	s.lastWrapDEK = dek
	if s.wrapErr != nil {
		return "", nil, s.wrapErr
	}
	return s.inner.Wrap(ctx, dek, aad)
}

func (s *spyKeyring) Unwrap(ctx context.Context, kekID string, encryptedDEK, aad []byte) ([]byte, error) {
	s.unwrapCalled.Add(1)
	if s.unwrapDEK != nil {
		s.lastUnwrap = s.unwrapDEK
		return s.unwrapDEK, nil
	}
	dek, err := s.inner.Unwrap(ctx, kekID, encryptedDEK, aad)
	s.lastUnwrap = dek
	return dek, err
}

func (s *spyKeyring) Rewrap(ctx context.Context, fromKEKID, toKEKID string, encryptedDEK, sourceAAD, targetAAD []byte) ([]byte, error) {
	return s.inner.Rewrap(ctx, fromKEKID, toKEKID, encryptedDEK, sourceAAD, targetAAD)
}

type failingCipher struct {
	inner      cipher.Cipher
	encryptErr error
	lastKey    []byte
}

func (f *failingCipher) KeySize() int {
	return f.inner.KeySize()
}

func (f *failingCipher) Encrypt(key, plaintext, aad []byte) ([]byte, error) {
	f.lastKey = key
	if f.encryptErr != nil {
		return nil, f.encryptErr
	}
	return f.inner.Encrypt(key, plaintext, aad)
}

func (f *failingCipher) Decrypt(key, ciphertext, aad []byte) ([]byte, error) {
	f.lastKey = key
	return f.inner.Decrypt(key, ciphertext, aad)
}

func assertAllZero(t *testing.T, label string, b []byte) {
	t.Helper()
	if len(b) == 0 {
		t.Fatalf("%s: expected non-empty slice to verify zeroing", label)
	}
	for i, v := range b {
		if v != 0 {
			t.Fatalf("%s: byte[%d] = %d, want 0", label, i, v)
		}
	}
}

func mustRandomKey(t *testing.T, size int) []byte {
	t.Helper()
	k := make([]byte, size)
	if _, err := rand.Read(k); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return k
}

func TestSealOpen_RoundtripAndEmptyAndNilAAD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, kekID := setupTestEnvelope(t)

	cases := []struct {
		name      string
		plaintext []byte
		aad       []byte
	}{
		{
			name:      "non-empty plaintext and AAD",
			plaintext: []byte(`{"email":"alice@example.com"}`),
			aad:       []byte("es1:5:evt-1:12:UserRegistered:8:identity"),
		},
		{
			name:      "nil plaintext",
			plaintext: nil,
			aad:       []byte("es1:5:evt-2:12:UserRegistered:8:identity"),
		},
		{
			name:      "empty plaintext",
			plaintext: []byte{},
			aad:       []byte("es1:5:evt-3:12:UserRegistered:8:identity"),
		},
		{
			name:      "nil AAD",
			plaintext: []byte("stateless-secret"),
			aad:       nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			blob, err := env.Seal(ctx, tc.plaintext, tc.aad)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			if blob.KEKID != kekID {
				t.Fatalf("KEKID = %q, want %q", blob.KEKID, kekID)
			}
			if len(blob.WrappedDEK) == 0 {
				t.Fatal("expected non-empty WrappedDEK")
			}
			if len(blob.Ciphertext) == 0 {
				t.Fatal("expected non-empty Ciphertext")
			}

			got, err := env.Open(ctx, blob, tc.aad)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if !bytes.Equal(got, tc.plaintext) {
				t.Fatalf("got %q, want %q", got, tc.plaintext)
			}
		})
	}
}

func TestSealOpen_KEKRotation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := aesgcm.New()
	k1 := mustRandomKey(t, c.KeySize())
	k2 := mustRandomKey(t, c.KeySize())

	kr1, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": k1}, "kek-1")
	if err != nil {
		t.Fatal(err)
	}
	env1 := envelope.New(kr1, c)

	aad := []byte("es1:5:evt-1:8:Contract:4:core")
	blob1, err := env1.Seal(ctx, []byte("before-rotation"), aad)
	if err != nil {
		t.Fatalf("Seal with kek-1: %v", err)
	}
	if blob1.KEKID != "kek-1" {
		t.Fatalf("blob1.KEKID = %q, want kek-1", blob1.KEKID)
	}

	// Rotate active KEK to kek-2 while keeping kek-1 mounted for in-flight messages.
	kr2, err := local.NewKeyringFromMap(map[string][]byte{
		"kek-1": k1,
		"kek-2": k2,
	}, "kek-2")
	if err != nil {
		t.Fatal(err)
	}
	env2 := envelope.New(kr2, c)

	pt1, err := env2.Open(ctx, blob1, aad)
	if err != nil {
		t.Fatalf("Open historical kek-1 blob after rotation: %v", err)
	}
	if string(pt1) != "before-rotation" {
		t.Fatalf("got %q, want before-rotation", pt1)
	}

	blob2, err := env2.Seal(ctx, []byte("after-rotation"), aad)
	if err != nil {
		t.Fatalf("Seal with kek-2: %v", err)
	}
	if blob2.KEKID != "kek-2" {
		t.Fatalf("blob2.KEKID = %q, want kek-2", blob2.KEKID)
	}
	pt2, err := env2.Open(ctx, blob2, aad)
	if err != nil {
		t.Fatalf("Open kek-2 blob: %v", err)
	}
	if string(pt2) != "after-rotation" {
		t.Fatalf("got %q, want after-rotation", pt2)
	}
}

func TestSeal_ProducesDistinctDEKsAndCiphertexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, _ := setupTestEnvelope(t)

	pt := []byte("identical-payload")
	aad := []byte("identical-aad")

	b1, err := env.Seal(ctx, pt, aad)
	if err != nil {
		t.Fatalf("Seal 1: %v", err)
	}
	b2, err := env.Seal(ctx, pt, aad)
	if err != nil {
		t.Fatalf("Seal 2: %v", err)
	}

	if bytes.Equal(b1.WrappedDEK, b2.WrappedDEK) {
		t.Fatal("expected distinct WrappedDEK across Seal calls")
	}
	if bytes.Equal(b1.Ciphertext, b2.Ciphertext) {
		t.Fatal("expected distinct Ciphertext across Seal calls")
	}
}

func TestSealOpen_FailuresAndTampering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, _ := setupTestEnvelope(t)

	aadA := []byte("es1:5:evt-a:8:Contract:4:core")
	aadB := []byte("es1:5:evt-b:8:Contract:4:core")

	blobA, err := env.Seal(ctx, []byte("payload-a"), aadA)
	if err != nil {
		t.Fatalf("Seal A: %v", err)
	}
	blobB, err := env.Seal(ctx, []byte("payload-b"), aadA)
	if err != nil {
		t.Fatalf("Seal B: %v", err)
	}

	t.Run("mismatched AAD", func(t *testing.T) {
		t.Parallel()
		if _, err := env.Open(ctx, blobA, aadB); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
	})

	t.Run("transplanted ciphertext across messages", func(t *testing.T) {
		t.Parallel()
		mixed := envelope.SealedBlob{
			KEKID:      blobA.KEKID,
			WrappedDEK: blobA.WrappedDEK,
			Ciphertext: blobB.Ciphertext,
		}
		if _, err := env.Open(ctx, mixed, aadA); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
	})

	t.Run("tampered WrappedDEK", func(t *testing.T) {
		t.Parallel()
		tampered := append([]byte(nil), blobA.WrappedDEK...)
		tampered[len(tampered)-1] ^= 0xff
		b := blobA
		b.WrappedDEK = tampered
		if _, err := env.Open(ctx, b, aadA); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
	})

	t.Run("tampered Ciphertext", func(t *testing.T) {
		t.Parallel()
		tampered := append([]byte(nil), blobA.Ciphertext...)
		tampered[len(tampered)-1] ^= 0xff
		b := blobA
		b.Ciphertext = tampered
		if _, err := env.Open(ctx, b, aadA); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
	})

	t.Run("unknown KEK ID", func(t *testing.T) {
		t.Parallel()
		b := blobA
		b.KEKID = "missing-kek"
		if _, err := env.Open(ctx, b, aadA); !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("err = %v, want ErrKeyNotFound", err)
		}
	})
}

func TestOpen_RejectsEmptyFieldsBeforeUnwrap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	c := aesgcm.New()
	inner, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": mustRandomKey(t, c.KeySize())}, "kek-1")
	if err != nil {
		t.Fatal(err)
	}
	spy := &spyKeyring{inner: inner}
	env := envelope.New(spy, c)

	cases := []struct {
		name string
		blob envelope.SealedBlob
	}{
		{
			name: "empty KEKID",
			blob: envelope.SealedBlob{KEKID: "", WrappedDEK: []byte{1}, Ciphertext: []byte{2}},
		},
		{
			name: "empty WrappedDEK",
			blob: envelope.SealedBlob{KEKID: "kek-1", WrappedDEK: nil, Ciphertext: []byte{2}},
		},
		{
			name: "empty Ciphertext",
			blob: envelope.SealedBlob{KEKID: "kek-1", WrappedDEK: []byte{1}, Ciphertext: nil},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := env.Open(ctx, tc.blob, nil); !errors.Is(err, encryption.ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
		})
	}
	if got := spy.unwrapCalled.Load(); got != 0 {
		t.Fatalf("expected 0 Keyring.Unwrap calls, got %d", got)
	}
}

func TestSealOpen_ErrorPathsAndDEKScrubbing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	newBase := func(t *testing.T) (*aesgcm.Cipher, kek.Keyring) {
		t.Helper()
		c := aesgcm.New()
		kr, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": mustRandomKey(t, c.KeySize())}, "kek-1")
		if err != nil {
			t.Fatal(err)
		}
		return c, kr
	}

	t.Run("Seal Wrap error scrubs DEK", func(t *testing.T) {
		t.Parallel()
		c, kr := newBase(t)
		wantErr := errors.New("kms wrap boom")
		spy := &spyKeyring{inner: kr, wrapErr: wantErr}
		env := envelope.New(spy, c)

		if _, err := env.Seal(ctx, []byte("secret"), []byte("aad")); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		assertAllZero(t, "wrap DEK", spy.lastWrapDEK)
	})

	t.Run("Seal Cipher Encrypt error scrubs DEK", func(t *testing.T) {
		t.Parallel()
		c, kr := newBase(t)
		wantErr := errors.New("cipher boom")
		fc := &failingCipher{inner: c, encryptErr: wantErr}
		env := envelope.New(kr, fc)

		if _, err := env.Seal(ctx, []byte("secret"), []byte("aad")); !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		assertAllZero(t, "cipher DEK", fc.lastKey)
	})

	t.Run("Open wrong-size DEK returns ErrInvalidKeySize and scrubs DEK", func(t *testing.T) {
		t.Parallel()
		c, kr := newBase(t)
		shortDEK := mustRandomKey(t, 16)
		spy := &spyKeyring{inner: kr, unwrapDEK: shortDEK}
		env := envelope.New(spy, c)

		blob := envelope.SealedBlob{KEKID: "kek-1", WrappedDEK: []byte{1}, Ciphertext: []byte{2}}
		if _, err := env.Open(ctx, blob, []byte("aad")); !errors.Is(err, encryption.ErrInvalidKeySize) {
			t.Fatalf("err = %v, want ErrInvalidKeySize", err)
		}
		assertAllZero(t, "short unwrapped DEK", shortDEK)
	})

	t.Run("Open Decrypt failure scrubs DEK", func(t *testing.T) {
		t.Parallel()
		c, kr := newBase(t)
		spy := &spyKeyring{inner: kr}
		env := envelope.New(spy, c)

		blob, err := env.Seal(ctx, []byte("secret"), []byte("aad-ok"))
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		// Corrupt only the ciphertext so Unwrap succeeds and Cipher.Decrypt fails.
		blob.Ciphertext = append([]byte(nil), blob.Ciphertext...)
		blob.Ciphertext[len(blob.Ciphertext)-1] ^= 0xff

		if _, err := env.Open(ctx, blob, []byte("aad-ok")); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
		assertAllZero(t, "unwrapped DEK after Decrypt failure", spy.lastUnwrap)
	})
}
