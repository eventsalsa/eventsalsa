package gcpkms_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"hash/crc32"
	"testing"

	"cloud.google.com/go/kms/apiv1/kmspb"
	"github.com/googleapis/gax-go/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/gcpkms"
	"eventsalsa.dev/encryption/kek/local"
)

var castagnoliTable = crc32.MakeTable(crc32.Castagnoli)

func crcSum(b []byte) int64 {
	return int64(crc32.Checksum(b, castagnoliTable))
}

type mockGCPClient struct {
	keys                 map[string]kek.Wrapper
	corruptCiphertextCRC bool
	corruptPlaintextCRC  bool
	unverifiedPlaintext  bool
	unverifiedAAD        bool
}

func newMockGCPClient(t *testing.T, keyNames ...string) *mockGCPClient {
	t.Helper()
	m := &mockGCPClient{
		keys: make(map[string]kek.Wrapper, len(keyNames)),
	}
	for _, name := range keyNames {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		w, err := local.NewWrapper(name, raw)
		if err != nil {
			t.Fatal(err)
		}
		m.keys[name] = w
	}
	return m
}

func (m *mockGCPClient) Encrypt(ctx context.Context, req *kmspb.EncryptRequest, _ ...gax.CallOption) (*kmspb.EncryptResponse, error) {
	w, ok := m.keys[req.GetName()]
	if !ok {
		return nil, fmt.Errorf("unknown CryptoKey %q", req.GetName())
	}
	if req.GetPlaintextCrc32C().GetValue() != crcSum(req.GetPlaintext()) {
		return nil, fmt.Errorf("request plaintext CRC32C mismatch")
	}
	if len(req.GetAdditionalAuthenticatedData()) > 0 &&
		req.GetAdditionalAuthenticatedDataCrc32C().GetValue() != crcSum(req.GetAdditionalAuthenticatedData()) {
		return nil, fmt.Errorf("request AAD CRC32C mismatch")
	}

	ct, err := w.Wrap(ctx, req.GetPlaintext(), req.GetAdditionalAuthenticatedData())
	if err != nil {
		return nil, err
	}

	ctCRC := crcSum(ct)
	if m.corruptCiphertextCRC {
		ctCRC ^= 0xFF
	}

	return &kmspb.EncryptResponse{
		Name:                    req.GetName(),
		Ciphertext:              ct,
		CiphertextCrc32C:        wrapperspb.Int64(ctCRC),
		VerifiedPlaintextCrc32C: !m.unverifiedPlaintext,
		VerifiedAdditionalAuthenticatedDataCrc32C: len(req.GetAdditionalAuthenticatedData()) > 0 && !m.unverifiedAAD,
	}, nil
}

func (m *mockGCPClient) Decrypt(ctx context.Context, req *kmspb.DecryptRequest, _ ...gax.CallOption) (*kmspb.DecryptResponse, error) {
	w, ok := m.keys[req.GetName()]
	if !ok {
		return nil, fmt.Errorf("unknown CryptoKey %q", req.GetName())
	}
	if req.GetCiphertextCrc32C().GetValue() != crcSum(req.GetCiphertext()) {
		return nil, fmt.Errorf("request ciphertext CRC32C mismatch")
	}
	if len(req.GetAdditionalAuthenticatedData()) > 0 &&
		req.GetAdditionalAuthenticatedDataCrc32C().GetValue() != crcSum(req.GetAdditionalAuthenticatedData()) {
		return nil, fmt.Errorf("request AAD CRC32C mismatch")
	}

	pt, err := w.Unwrap(ctx, req.GetCiphertext(), req.GetAdditionalAuthenticatedData())
	if err != nil {
		return nil, err
	}

	ptCRC := crcSum(pt)
	if m.corruptPlaintextCRC {
		ptCRC ^= 0xFF
	}

	return &kmspb.DecryptResponse{
		Plaintext:       pt,
		PlaintextCrc32C: wrapperspb.Int64(ptCRC),
	}, nil
}

func TestNewWrapperValidation(t *testing.T) {
	t.Parallel()
	keyName := "projects/p/locations/l/keyRings/r/cryptoKeys/k1"
	client := newMockGCPClient(t, keyName)

	if _, err := gcpkms.NewWrapper(nil, keyName); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil client: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := gcpkms.NewWrapper(client, ""); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("empty keyName: err = %v, want ErrInvalidConfig", err)
	}
}

func TestWrapUnwrapAndAAD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyName1 := "projects/p/locations/l/keyRings/r/cryptoKeys/k1"
	keyName2 := "projects/p/locations/l/keyRings/r/cryptoKeys/k2"
	client := newMockGCPClient(t, keyName1, keyName2)

	w1, err := gcpkms.NewWrapper(client, keyName1)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := gcpkms.NewWrapper(client, keyName2)
	if err != nil {
		t.Fatal(err)
	}

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("4:user|5:u-123|1")

	encDEK, err := w1.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	// Wrong AAD must fail with ErrDecryption
	if _, err := w1.Unwrap(ctx, encDEK, []byte("4:user|5:u-999|1")); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap wrong AAD: err = %v, want ErrDecryption", err)
	}

	// Wrong CryptoKey must fail with ErrDecryption
	if _, err := w2.Unwrap(ctx, encDEK, aad); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap wrong CryptoKey: err = %v, want ErrDecryption", err)
	}

	got, err := w1.Unwrap(ctx, encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("got %x, want %x", got, dek)
	}
}

func TestCRC32CIntegrityVerification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyName := "projects/p/locations/l/keyRings/r/cryptoKeys/k1"
	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	t.Run("unverified plaintext CRC on Encrypt", func(t *testing.T) {
		t.Parallel()
		client := newMockGCPClient(t, keyName)
		client.unverifiedPlaintext = true
		w, err := gcpkms.NewWrapper(client, keyName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Wrap(ctx, dek, aad); !errors.Is(err, encryption.ErrEncryption) {
			t.Fatalf("err = %v, want ErrEncryption", err)
		}
	})

	t.Run("unverified AAD CRC on Encrypt", func(t *testing.T) {
		t.Parallel()
		client := newMockGCPClient(t, keyName)
		client.unverifiedAAD = true
		w, err := gcpkms.NewWrapper(client, keyName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Wrap(ctx, dek, aad); !errors.Is(err, encryption.ErrEncryption) {
			t.Fatalf("err = %v, want ErrEncryption", err)
		}
	})

	t.Run("corrupted ciphertext CRC on Encrypt response", func(t *testing.T) {
		t.Parallel()
		client := newMockGCPClient(t, keyName)
		client.corruptCiphertextCRC = true
		w, err := gcpkms.NewWrapper(client, keyName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Wrap(ctx, dek, aad); !errors.Is(err, encryption.ErrEncryption) {
			t.Fatalf("err = %v, want ErrEncryption", err)
		}
	})

	t.Run("corrupted plaintext CRC on Decrypt response", func(t *testing.T) {
		t.Parallel()
		client := newMockGCPClient(t, keyName)
		w, err := gcpkms.NewWrapper(client, keyName)
		if err != nil {
			t.Fatal(err)
		}
		encDEK, err := w.Wrap(ctx, dek, aad)
		if err != nil {
			t.Fatal(err)
		}
		client.corruptPlaintextCRC = true
		if _, err := w.Unwrap(ctx, encDEK, aad); !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("err = %v, want ErrDecryption", err)
		}
	})
}

type emptyCiphertextClient struct {
	ciphertext []byte
}

func (c emptyCiphertextClient) Encrypt(_ context.Context, req *kmspb.EncryptRequest, _ ...gax.CallOption) (*kmspb.EncryptResponse, error) {
	return &kmspb.EncryptResponse{
		Name:                    req.GetName(),
		Ciphertext:              c.ciphertext,
		CiphertextCrc32C:        wrapperspb.Int64(crcSum(c.ciphertext)),
		VerifiedPlaintextCrc32C: true,
		VerifiedAdditionalAuthenticatedDataCrc32C: len(req.GetAdditionalAuthenticatedData()) > 0,
	}, nil
}

func (c emptyCiphertextClient) Decrypt(context.Context, *kmspb.DecryptRequest, ...gax.CallOption) (*kmspb.DecryptResponse, error) {
	return nil, errors.New("unexpected Decrypt call")
}

func TestWrapRejectsEmptyCiphertext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyName := "projects/p/locations/l/keyRings/r/cryptoKeys/k1"
	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	for _, tc := range []struct {
		name       string
		ciphertext []byte
	}{
		{name: "nil ciphertext", ciphertext: nil},
		{name: "empty slice ciphertext", ciphertext: []byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, err := gcpkms.NewWrapper(emptyCiphertextClient{ciphertext: tc.ciphertext}, keyName)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Wrap(ctx, dek, aad); !errors.Is(err, encryption.ErrEncryption) {
				t.Fatalf("err = %v, want ErrEncryption", err)
			}
		})
	}
}

type timeoutError struct {
	msg string
}

func (e timeoutError) Error() string   { return e.msg }
func (e timeoutError) Timeout() bool   { return true }
func (e timeoutError) Temporary() bool { return true }

type stubErrorClient struct {
	err error
}

func (c stubErrorClient) Encrypt(context.Context, *kmspb.EncryptRequest, ...gax.CallOption) (*kmspb.EncryptResponse, error) {
	return nil, c.err
}

func (c stubErrorClient) Decrypt(context.Context, *kmspb.DecryptRequest, ...gax.CallOption) (*kmspb.DecryptResponse, error) {
	return nil, c.err
}

func TestErrorClassification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyName := "projects/p/locations/l/keyRings/r/cryptoKeys/k1"
	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	assertError := func(t *testing.T, op string, got, source, wantSentinel error) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s: got nil error, want non-nil wrapping %v", op, source)
		}
		if !errors.Is(got, source) {
			t.Fatalf("%s: err = %v, want wrapped source %v", op, got, source)
		}
		if errors.Is(got, encryption.ErrEncryption) != (wantSentinel == encryption.ErrEncryption) {
			t.Fatalf("%s: errors.Is(ErrEncryption) = %v, want %v (err = %v)",
				op, errors.Is(got, encryption.ErrEncryption), wantSentinel == encryption.ErrEncryption, got)
		}
		if errors.Is(got, encryption.ErrDecryption) != (wantSentinel == encryption.ErrDecryption) {
			t.Fatalf("%s: errors.Is(ErrDecryption) = %v, want %v (err = %v)",
				op, errors.Is(got, encryption.ErrDecryption), wantSentinel == encryption.ErrDecryption, got)
		}
	}

	nonCipherErrors := []struct {
		name string
		err  error
	}{
		{name: "context canceled", err: context.Canceled},
		{name: "wrapped context canceled", err: fmt.Errorf("transport: %w", context.Canceled)},
		{name: "context deadline exceeded", err: context.DeadlineExceeded},
		{name: "wrapped context deadline exceeded", err: fmt.Errorf("transport: %w", context.DeadlineExceeded)},
		{
			name: "context deadline exceeded shadows InvalidArgument",
			err:  fmt.Errorf("%w: %w", context.DeadlineExceeded, status.Error(codes.InvalidArgument, "bad ciphertext")),
		},
		{name: "network timeout", err: timeoutError{msg: "i/o timeout"}},
		{name: "gRPC Canceled", err: status.Error(codes.Canceled, "canceled")},
		{name: "gRPC DeadlineExceeded", err: status.Error(codes.DeadlineExceeded, "deadline exceeded")},
		{name: "gRPC Unavailable", err: status.Error(codes.Unavailable, "service unavailable")},
		{name: "gRPC ResourceExhausted", err: status.Error(codes.ResourceExhausted, "quota exceeded")},
		{name: "gRPC Internal", err: status.Error(codes.Internal, "internal error")},
		{name: "gRPC Aborted", err: status.Error(codes.Aborted, "aborted")},
		{name: "gRPC Unknown", err: status.Error(codes.Unknown, "unknown")},
		{name: "gRPC NotFound", err: status.Error(codes.NotFound, "key not found")},
		{name: "gRPC PermissionDenied", err: status.Error(codes.PermissionDenied, "permission denied")},
		{name: "gRPC Unauthenticated", err: status.Error(codes.Unauthenticated, "unauthenticated")},
		{name: "gRPC FailedPrecondition", err: status.Error(codes.FailedPrecondition, "key disabled")},
		{name: "plain error", err: errors.New("unexpected transport error")},
	}

	for _, tc := range nonCipherErrors {
		t.Run("preserve/"+tc.name, func(t *testing.T) {
			t.Parallel()
			w, err := gcpkms.NewWrapper(stubErrorClient{err: tc.err}, keyName)
			if err != nil {
				t.Fatal(err)
			}

			_, wrapErr := w.Wrap(ctx, dek, aad)
			assertError(t, "Wrap", wrapErr, tc.err, nil)

			_, unwrapErr := w.Unwrap(ctx, []byte("ct"), aad)
			assertError(t, "Unwrap", unwrapErr, tc.err, nil)
		})
	}

	invalidArgErrors := []struct {
		name string
		err  error
	}{
		{name: "direct InvalidArgument", err: status.Error(codes.InvalidArgument, "invalid payload")},
		{name: "wrapped InvalidArgument", err: fmt.Errorf("rpc: %w", status.Error(codes.InvalidArgument, "bad AAD"))},
	}

	for _, tc := range invalidArgErrors {
		t.Run("invalid-argument/"+tc.name, func(t *testing.T) {
			t.Parallel()
			w, err := gcpkms.NewWrapper(stubErrorClient{err: tc.err}, keyName)
			if err != nil {
				t.Fatal(err)
			}

			_, wrapErr := w.Wrap(ctx, dek, aad)
			assertError(t, "Wrap", wrapErr, tc.err, encryption.ErrEncryption)

			_, unwrapErr := w.Unwrap(ctx, []byte("ct"), aad)
			assertError(t, "Unwrap", unwrapErr, tc.err, encryption.ErrDecryption)
		})
	}
}
