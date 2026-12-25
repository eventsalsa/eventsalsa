package awskms_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/awskms"
	"eventsalsa.dev/encryption/kek/local"
)

type mockKMSClient struct {
	keys          map[string]kek.Wrapper
	encryptCalls  int
	decryptCalls  int
	reEncryptCall int
}

func newMockKMSClient(t *testing.T, keyIDs ...string) *mockKMSClient {
	t.Helper()
	m := &mockKMSClient{
		keys: make(map[string]kek.Wrapper, len(keyIDs)),
	}
	for _, id := range keyIDs {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		w, err := local.NewWrapper(id, raw)
		if err != nil {
			t.Fatal(err)
		}
		m.keys[id] = w
	}
	return m
}

func encodeContext(ec map[string]string) []byte {
	if len(ec) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for k, v := range ec {
		fmt.Fprintf(&buf, "%s=%s;", k, v)
	}
	return buf.Bytes()
}

func (m *mockKMSClient) Encrypt(ctx context.Context, params *kms.EncryptInput, _ ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	m.encryptCalls++
	if params.KeyId == nil {
		return nil, fmt.Errorf("missing KeyId")
	}
	w, ok := m.keys[*params.KeyId]
	if !ok {
		return nil, fmt.Errorf("unknown KMS key %q", *params.KeyId)
	}
	ct, err := w.Wrap(ctx, params.Plaintext, encodeContext(params.EncryptionContext))
	if err != nil {
		return nil, err
	}
	return &kms.EncryptOutput{
		CiphertextBlob: ct,
		KeyId:          params.KeyId,
	}, nil
}

func (m *mockKMSClient) Decrypt(ctx context.Context, params *kms.DecryptInput, _ ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	m.decryptCalls++
	if params.KeyId == nil {
		return nil, fmt.Errorf("missing KeyId")
	}
	w, ok := m.keys[*params.KeyId]
	if !ok {
		return nil, fmt.Errorf("unknown KMS key %q", *params.KeyId)
	}
	pt, err := w.Unwrap(ctx, params.CiphertextBlob, encodeContext(params.EncryptionContext))
	if err != nil {
		return nil, err
	}
	return &kms.DecryptOutput{
		Plaintext: pt,
		KeyId:     params.KeyId,
	}, nil
}

func (m *mockKMSClient) ReEncrypt(ctx context.Context, params *kms.ReEncryptInput, _ ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	m.reEncryptCall++
	decOut, err := m.Decrypt(ctx, &kms.DecryptInput{
		KeyId:             params.SourceKeyId,
		CiphertextBlob:    params.CiphertextBlob,
		EncryptionContext: params.SourceEncryptionContext,
	})
	if err != nil {
		return nil, err
	}
	encOut, err := m.Encrypt(ctx, &kms.EncryptInput{
		KeyId:             params.DestinationKeyId,
		Plaintext:         decOut.Plaintext,
		EncryptionContext: params.DestinationEncryptionContext,
	})
	if err != nil {
		return nil, err
	}
	return &kms.ReEncryptOutput{
		CiphertextBlob: encOut.CiphertextBlob,
		KeyId:          params.DestinationKeyId,
		SourceKeyId:    params.SourceKeyId,
	}, nil
}

func TestNewWrapperValidation(t *testing.T) {
	t.Parallel()
	client := newMockKMSClient(t, "arn:aws:kms:us-east-1:111122223333:key/k1")

	if _, err := awskms.NewWrapper(nil, "k1"); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil client: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := awskms.NewWrapper(client, ""); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("empty keyID: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := awskms.NewWrapper(client, "k1", awskms.WithContextKey("")); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("empty context key: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := awskms.NewWrapper(client, "k1", nil); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil option: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := awskms.NewWrapper(client, "k1", awskms.WithContextKey("acme:aad"), nil); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("valid then nil option: err = %v, want ErrInvalidConfig", err)
	}
	if _, err := awskms.NewWrapper(client, "k1", nil, awskms.WithContextKey("acme:aad")); !errors.Is(err, encryption.ErrInvalidConfig) {
		t.Fatalf("nil then valid option: err = %v, want ErrInvalidConfig", err)
	}
}

func TestWithContextKeyIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	keyARN := "arn:aws:kms:us-east-1:111122223333:key/k1"
	client := newMockKMSClient(t, keyARN)

	wDefault, err := awskms.NewWrapper(client, keyARN)
	if err != nil {
		t.Fatal(err)
	}
	wCustom, err := awskms.NewWrapper(client, keyARN, awskms.WithContextKey("acme:aad"))
	if err != nil {
		t.Fatal(err)
	}

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	encCustom, err := wCustom.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatalf("Wrap custom: %v", err)
	}

	// Unwrapping with a different context key fails because the EncryptionContext map differs
	if _, err := wDefault.Unwrap(ctx, encCustom, aad); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap mismatched context key: err = %v, want ErrDecryption", err)
	}

	got, err := wCustom.Unwrap(ctx, encCustom, aad)
	if err != nil {
		t.Fatalf("Unwrap matching custom context key: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("got %x, want %x", got, dek)
	}
}

func TestWrapUnwrapAndEncryptionContextAAD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"
	client := newMockKMSClient(t, keyARN1, keyARN2)

	w1, err := awskms.NewWrapper(client, keyARN1)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := awskms.NewWrapper(client, keyARN2)
	if err != nil {
		t.Fatal(err)
	}

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("4:user|5:u-123|1")

	encDEK, err := w1.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}

	// Wrong AAD fails with ErrDecryption
	if _, err := w1.Unwrap(ctx, encDEK, []byte("4:user|5:u-999|1")); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap wrong AAD: err = %v, want ErrDecryption", err)
	}

	// Wrong KMS KeyId fails with ErrDecryption
	if _, err := w2.Unwrap(ctx, encDEK, aad); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("Unwrap wrong KeyId: err = %v, want ErrDecryption", err)
	}

	got, err := w1.Unwrap(ctx, encDEK, aad)
	if err != nil {
		t.Fatalf("Unwrap: %v", err)
	}
	if !bytes.Equal(got, dek) {
		t.Fatalf("got %x, want %x", got, dek)
	}
}

func TestNativeReEncryptAndCrossProviderFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"
	client := newMockKMSClient(t, keyARN1, keyARN2)

	w1, err := awskms.NewWrapper(client, keyARN1)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := awskms.NewWrapper(client, keyARN2)
	if err != nil {
		t.Fatal(err)
	}
	localW, err := local.NewWrapper("local-1", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}

	kr, err := kek.NewKeyring(keyARN2, w1, w2, localW)
	if err != nil {
		t.Fatal(err)
	}

	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	encDEK, err := w1.Wrap(ctx, dek, aad)
	if err != nil {
		t.Fatal(err)
	}

	// Rewrapping from AWS KMS w1 -> AWS KMS w2 uses server-side ReEncrypt!
	rewrappedAWS, err := kr.Rewrap(ctx, keyARN1, keyARN2, encDEK, aad, aad)
	if err != nil {
		t.Fatalf("Rewrap AWS->AWS: %v", err)
	}
	if client.reEncryptCall != 1 {
		t.Fatalf("reEncryptCall = %d, want 1", client.reEncryptCall)
	}

	gotAWS, err := w2.Unwrap(ctx, rewrappedAWS, aad)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotAWS, dek) {
		t.Fatal("DEK mismatch after AWS->AWS ReEncrypt")
	}

	// Rewrapping from AWS KMS w2 -> local wrapper returns ErrUnsupported from w2.Rewrap
	// and transparently falls back to Unwrap + Wrap in kek.Keyring!
	rewrappedLocal, err := kr.Rewrap(ctx, keyARN2, "local-1", rewrappedAWS, aad, aad)
	if err != nil {
		t.Fatalf("Rewrap AWS->local fallback: %v", err)
	}
	gotLocal, err := localW.Unwrap(ctx, rewrappedLocal, aad)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotLocal, dek) {
		t.Fatal("DEK mismatch after AWS->local fallback rewrap")
	}
}

type failingReEncryptClient struct {
	err error
}

func (c *failingReEncryptClient) Encrypt(context.Context, *kms.EncryptInput, ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	return nil, errors.New("unexpected Encrypt call")
}

func (c *failingReEncryptClient) Decrypt(context.Context, *kms.DecryptInput, ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	return nil, errors.New("unexpected Decrypt call")
}

func (c *failingReEncryptClient) ReEncrypt(context.Context, *kms.ReEncryptInput, ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	return nil, c.err
}

func TestRewrapErrorWrapsErrDecryption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	msg := "bad ciphertext or encryption context"
	sourceErr := &kmstypes.InvalidCiphertextException{Message: &msg}
	client := &failingReEncryptClient{err: sourceErr}

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"

	w1, err := awskms.NewWrapper(client, keyARN1)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := awskms.NewWrapper(client, keyARN2)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := kek.NewKeyring(keyARN2, w1, w2)
	if err != nil {
		t.Fatal(err)
	}

	_, err = w1.Rewrap(ctx, w2, []byte("ct"), []byte("src"), []byte("dst"))
	if !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("direct Rewrap: err = %v, want ErrDecryption", err)
	}
	if errors.Is(err, encryption.ErrEncryption) {
		t.Fatalf("direct Rewrap: err = %v, must not wrap ErrEncryption", err)
	}
	if !errors.Is(err, sourceErr) {
		t.Fatalf("direct Rewrap: err = %v, want wrapped sourceErr", err)
	}

	_, err = kr.Rewrap(ctx, keyARN1, keyARN2, []byte("ct"), []byte("src"), []byte("dst"))
	if !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("keyring Rewrap: err = %v, want ErrDecryption", err)
	}
	if errors.Is(err, encryption.ErrEncryption) {
		t.Fatalf("keyring Rewrap: err = %v, must not wrap ErrEncryption", err)
	}
	if !errors.Is(err, sourceErr) {
		t.Fatalf("keyring Rewrap: err = %v, want wrapped sourceErr", err)
	}
}

type nonComparableClient struct {
	inner *mockKMSClient
	tags  []string
}

func (c nonComparableClient) Encrypt(ctx context.Context, params *kms.EncryptInput, optFns ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	return c.inner.Encrypt(ctx, params, optFns...)
}

func (c nonComparableClient) Decrypt(ctx context.Context, params *kms.DecryptInput, optFns ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	return c.inner.Decrypt(ctx, params, optFns...)
}

func (c nonComparableClient) ReEncrypt(ctx context.Context, params *kms.ReEncryptInput, optFns ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	return c.inner.ReEncrypt(ctx, params, optFns...)
}

type interfaceFieldClient struct {
	inner *mockKMSClient
	meta  any
}

func (c interfaceFieldClient) Encrypt(ctx context.Context, params *kms.EncryptInput, optFns ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	return c.inner.Encrypt(ctx, params, optFns...)
}

func (c interfaceFieldClient) Decrypt(ctx context.Context, params *kms.DecryptInput, optFns ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	return c.inner.Decrypt(ctx, params, optFns...)
}

func (c interfaceFieldClient) ReEncrypt(ctx context.Context, params *kms.ReEncryptInput, optFns ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	return c.inner.ReEncrypt(ctx, params, optFns...)
}

func TestRewrapNonComparableClientsFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"
	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")

	cases := []struct {
		name  string
		build func(t *testing.T) (*mockKMSClient, awskms.Client)
	}{
		{
			name: "slice field struct value",
			build: func(t *testing.T) (*mockKMSClient, awskms.Client) {
				t.Helper()
				inner := newMockKMSClient(t, keyARN1, keyARN2)
				return inner, nonComparableClient{inner: inner, tags: []string{"prod"}}
			},
		},
		{
			name: "interface field holding slice",
			build: func(t *testing.T) (*mockKMSClient, awskms.Client) {
				t.Helper()
				inner := newMockKMSClient(t, keyARN1, keyARN2)
				return inner, interfaceFieldClient{inner: inner, meta: []string{"prod"}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inner, client := tc.build(t)

			w1, err := awskms.NewWrapper(client, keyARN1)
			if err != nil {
				t.Fatal(err)
			}
			w2, err := awskms.NewWrapper(client, keyARN2)
			if err != nil {
				t.Fatal(err)
			}
			kr, err := kek.NewKeyring(keyARN2, w1, w2)
			if err != nil {
				t.Fatal(err)
			}

			encDEK, err := w1.Wrap(ctx, dek, aad)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := w1.Rewrap(ctx, w2, encDEK, aad, aad); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("direct Rewrap: err = %v, want ErrUnsupported", err)
			}

			rewrapped, err := kr.Rewrap(ctx, keyARN1, keyARN2, encDEK, aad, aad)
			if err != nil {
				t.Fatalf("keyring Rewrap fallback: %v", err)
			}
			if inner.reEncryptCall != 0 {
				t.Fatalf("reEncryptCall = %d, want 0", inner.reEncryptCall)
			}

			got, err := w2.Unwrap(ctx, rewrapped, aad)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, dek) {
				t.Fatalf("got %x, want %x", got, dek)
			}
		})
	}
}

func TestRewrapTypedNilTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	client := newMockKMSClient(t, "arn:aws:kms:us-east-1:111122223333:key/k1")
	w1, err := awskms.NewWrapper(client, "arn:aws:kms:us-east-1:111122223333:key/k1")
	if err != nil {
		t.Fatal(err)
	}

	var nilTarget *awskms.Wrapper
	if _, err := w1.Rewrap(ctx, nilTarget, []byte("ct"), nil, nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("typed nil target Rewrap: err = %v, want ErrUnsupported", err)
	}
}

type fakeAPIError struct {
	code string
	msg  string
}

func (e fakeAPIError) Error() string {
	return e.code + ": " + e.msg
}

func (e fakeAPIError) ErrorCode() string {
	return e.code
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

func (c stubErrorClient) Encrypt(context.Context, *kms.EncryptInput, ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	return nil, c.err
}

func (c stubErrorClient) Decrypt(context.Context, *kms.DecryptInput, ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	return nil, c.err
}

func (c stubErrorClient) ReEncrypt(context.Context, *kms.ReEncryptInput, ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	return nil, c.err
}

func TestErrorClassification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"
	dek := []byte("0123456789abcdef0123456789abcdef")
	aad := []byte("scope-aad")
	msg := "kms error"
	override := "InvalidCiphertextException"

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
			name: "context canceled shadows InvalidCiphertextException",
			err:  fmt.Errorf("%w: %w", context.Canceled, &kmstypes.InvalidCiphertextException{Message: &msg}),
		},
		{
			name: "context deadline exceeded shadows ValidationException",
			err:  fmt.Errorf("%w: %w", context.DeadlineExceeded, fakeAPIError{code: "ValidationException", msg: msg}),
		},
		{name: "network timeout", err: timeoutError{msg: "i/o timeout"}},
		{name: "throttling exception", err: fakeAPIError{code: "ThrottlingException", msg: "rate exceeded"}},
		{name: "internal server exception", err: fakeAPIError{code: "InternalServerException", msg: "5xx"}},
		{name: "service unavailable exception", err: fakeAPIError{code: "ServiceUnavailableException", msg: "503"}},
		{name: "access denied exception", err: fakeAPIError{code: "AccessDeniedException", msg: "denied"}},
		{name: "limit exceeded exception", err: &kmstypes.LimitExceededException{Message: &msg}},
		{name: "dependency timeout exception", err: &kmstypes.DependencyTimeoutException{Message: &msg}},
		{name: "kms internal exception", err: &kmstypes.KMSInternalException{Message: &msg}},
		{name: "key unavailable exception", err: &kmstypes.KeyUnavailableException{Message: &msg}},
		{name: "not found exception", err: &kmstypes.NotFoundException{Message: &msg}},
		{name: "disabled exception", err: &kmstypes.DisabledException{Message: &msg}},
		{name: "invalid state exception", err: &kmstypes.KMSInvalidStateException{Message: &msg}},
		{name: "plain error", err: errors.New("unexpected transport error")},
	}

	for _, tc := range nonCipherErrors {
		t.Run("preserve/"+tc.name, func(t *testing.T) {
			t.Parallel()
			client := stubErrorClient{err: tc.err}
			w1, err := awskms.NewWrapper(client, keyARN1)
			if err != nil {
				t.Fatal(err)
			}
			w2, err := awskms.NewWrapper(client, keyARN2)
			if err != nil {
				t.Fatal(err)
			}
			kr, err := kek.NewKeyring(keyARN2, w1, w2)
			if err != nil {
				t.Fatal(err)
			}

			_, wrapErr := w1.Wrap(ctx, dek, aad)
			assertError(t, "Wrap", wrapErr, tc.err, nil)

			_, unwrapErr := w1.Unwrap(ctx, []byte("ct"), aad)
			assertError(t, "Unwrap", unwrapErr, tc.err, nil)

			_, rewrapErr := w1.Rewrap(ctx, w2, []byte("ct"), aad, aad)
			assertError(t, "Rewrap", rewrapErr, tc.err, nil)

			_, krRewrapErr := kr.Rewrap(ctx, keyARN1, keyARN2, []byte("ct"), aad, aad)
			assertError(t, "Keyring.Rewrap", krRewrapErr, tc.err, nil)
		})
	}

	t.Run("wrap validation error", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			err  error
		}{
			{name: "direct ValidationException", err: fakeAPIError{code: "ValidationException", msg: "plaintext too large"}},
			{name: "wrapped ValidationException", err: fmt.Errorf("sdk: %w", fakeAPIError{code: "ValidationException", msg: "invalid context"})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, err := awskms.NewWrapper(stubErrorClient{err: tc.err}, keyARN1)
				if err != nil {
					t.Fatal(err)
				}
				_, wrapErr := w.Wrap(ctx, dek, aad)
				assertError(t, "Wrap", wrapErr, tc.err, encryption.ErrEncryption)
			})
		}
	})

	t.Run("unwrap and rewrap cipher errors", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			err  error
		}{
			{name: "InvalidCiphertextException", err: &kmstypes.InvalidCiphertextException{Message: &msg}},
			{name: "InvalidCiphertextException with override", err: &kmstypes.InvalidCiphertextException{Message: &msg, ErrorCodeOverride: &override}},
			{name: "wrapped InvalidCiphertextException", err: fmt.Errorf("sdk: %w", &kmstypes.InvalidCiphertextException{Message: &msg})},
			{name: "IncorrectKeyException", err: &kmstypes.IncorrectKeyException{Message: &msg}},
			{name: "generic InvalidCiphertextException", err: fakeAPIError{code: "InvalidCiphertextException", msg: msg}},
			{name: "generic IncorrectKeyException", err: fakeAPIError{code: "IncorrectKeyException", msg: msg}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := stubErrorClient{err: tc.err}
				w1, err := awskms.NewWrapper(client, keyARN1)
				if err != nil {
					t.Fatal(err)
				}
				w2, err := awskms.NewWrapper(client, keyARN2)
				if err != nil {
					t.Fatal(err)
				}
				_, unwrapErr := w1.Unwrap(ctx, []byte("ct"), aad)
				assertError(t, "Unwrap", unwrapErr, tc.err, encryption.ErrDecryption)

				_, rewrapErr := w1.Rewrap(ctx, w2, []byte("ct"), aad, aad)
				assertError(t, "Rewrap", rewrapErr, tc.err, encryption.ErrDecryption)
			})
		}
	})

	t.Run("ValidationException on decrypt and rewrap is not ErrDecryption", func(t *testing.T) {
		t.Parallel()
		valErr := fakeAPIError{code: "ValidationException", msg: "bad parameter"}
		client := stubErrorClient{err: valErr}
		w1, err := awskms.NewWrapper(client, keyARN1)
		if err != nil {
			t.Fatal(err)
		}
		w2, err := awskms.NewWrapper(client, keyARN2)
		if err != nil {
			t.Fatal(err)
		}
		_, unwrapErr := w1.Unwrap(ctx, []byte("ct"), aad)
		assertError(t, "Unwrap", unwrapErr, valErr, nil)
		_, rewrapErr := w1.Rewrap(ctx, w2, []byte("ct"), aad, aad)
		assertError(t, "Rewrap", rewrapErr, valErr, nil)
	})
}

type emptyResponseClient struct{}

func (emptyResponseClient) Encrypt(context.Context, *kms.EncryptInput, ...func(*kms.Options)) (*kms.EncryptOutput, error) {
	return &kms.EncryptOutput{}, nil
}

func (emptyResponseClient) Decrypt(context.Context, *kms.DecryptInput, ...func(*kms.Options)) (*kms.DecryptOutput, error) {
	return &kms.DecryptOutput{}, nil
}

func (emptyResponseClient) ReEncrypt(context.Context, *kms.ReEncryptInput, ...func(*kms.Options)) (*kms.ReEncryptOutput, error) {
	return &kms.ReEncryptOutput{}, nil
}

func TestEmptyResponsesPreserveSentinels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	keyARN1 := "arn:aws:kms:us-east-1:111122223333:key/k1"
	keyARN2 := "arn:aws:kms:us-east-1:111122223333:key/k2"
	w1, err := awskms.NewWrapper(emptyResponseClient{}, keyARN1)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := awskms.NewWrapper(emptyResponseClient{}, keyARN2)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w1.Wrap(ctx, []byte("0123456789abcdef0123456789abcdef"), nil); !errors.Is(err, encryption.ErrEncryption) {
		t.Fatalf("empty Wrap: err = %v, want ErrEncryption", err)
	}
	if _, err := w1.Unwrap(ctx, []byte("ct"), nil); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("empty Unwrap: err = %v, want ErrDecryption", err)
	}
	if _, err := w1.Rewrap(ctx, w2, []byte("ct"), nil, nil); !errors.Is(err, encryption.ErrEncryption) {
		t.Fatalf("empty Rewrap: err = %v, want ErrEncryption", err)
	}
}
