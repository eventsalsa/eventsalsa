package snapshot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
)

type stubNetError struct {
	msg       string
	timeout   bool
	temporary bool
}

func (e stubNetError) Error() string   { return e.msg }
func (e stubNetError) Timeout() bool   { return e.timeout }
func (e stubNetError) Temporary() bool { return e.temporary }

var _ net.Error = stubNetError{}

func TestRepository_FatalErrorClassification(t *testing.T) {
	makeSnapStore := func(schemaVer int, payload []byte) *mockSnapshotStore {
		return &mockSnapshotStore{
			getFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, _ int) (snapshot.Snapshot, error) {
				return snapshot.Snapshot{
					StreamType:    streamType,
					StreamID:      streamID,
					StreamVersion: 10,
					SchemaVersion: schemaVer,
					Payload:       payload,
				}, nil
			},
		}
	}

	assertFatalNoFallback := func(t *testing.T, err error, readCalls int, rejectedCalls int) {
		t.Helper()
		if err == nil {
			t.Fatal("expected fatal error, got nil")
		}
		if readCalls != 0 {
			t.Errorf("expected 0 ReadStream calls, got %d", readCalls)
		}
		if rejectedCalls != 0 {
			t.Errorf("expected 0 OnSnapshotRejected calls, got %d", rejectedCalls)
		}
		if errors.Is(err, snapshot.ErrCorruptSnapshot) {
			t.Errorf("expected fatal error not to wrap ErrCorruptSnapshot, got: %v", err)
		}
	}

	t.Run("built-in fatal errors abort without fallback across resilient and strict modes", func(t *testing.T) {
		cases := []struct {
			name   string
			err    error
			verify func(t *testing.T, err error)
		}{
			{
				name: "pgx.ErrTxClosed",
				err:  pgx.ErrTxClosed,
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, pgx.ErrTxClosed) {
						t.Fatalf("expected pgx.ErrTxClosed, got: %v", err)
					}
				},
			},
			{
				name: "wrapped pgx.ErrTxClosed",
				err:  fmt.Errorf("load DEK: %w", pgx.ErrTxClosed),
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, pgx.ErrTxClosed) {
						t.Fatalf("expected wrapped pgx.ErrTxClosed, got: %v", err)
					}
				},
			},
			{
				name: "pgx.ErrTxCommitRollback",
				err:  pgx.ErrTxCommitRollback,
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, pgx.ErrTxCommitRollback) {
						t.Fatalf("expected pgx.ErrTxCommitRollback, got: %v", err)
					}
				},
			},
			{
				name: "pgconn.ErrConnClosed",
				err:  pgconn.ErrConnClosed,
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, pgconn.ErrConnClosed) {
						t.Fatalf("expected pgconn.ErrConnClosed, got: %v", err)
					}
				},
			},
			{
				name: "pgconn.ConnectError",
				err:  &pgconn.ConnectError{Config: &pgconn.Config{}},
				verify: func(t *testing.T, err error) {
					t.Helper()
					var connErr *pgconn.ConnectError
					if !errors.As(err, &connErr) {
						t.Fatalf("expected *pgconn.ConnectError, got: %v", err)
					}
				},
			},
			{
				name: "pgconn.PgError",
				err:  &pgconn.PgError{Code: "40001", Message: "serialization failure"},
				verify: func(t *testing.T, err error) {
					t.Helper()
					var pgErr *pgconn.PgError
					if !errors.As(err, &pgErr) || pgErr.Code != "40001" {
						t.Fatalf("expected *pgconn.PgError 40001, got: %v", err)
					}
				},
			},
			{
				name: "net.Error",
				err:  stubNetError{msg: "dial tcp: i/o timeout", timeout: true, temporary: true},
				verify: func(t *testing.T, err error) {
					t.Helper()
					var netErr net.Error
					if !errors.As(err, &netErr) || !netErr.Timeout() {
						t.Fatalf("expected timeout net.Error, got: %v", err)
					}
				},
			},
			{
				name: "wrapped net.OpError",
				err:  fmt.Errorf("kms request: %w", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}),
				verify: func(t *testing.T, err error) {
					t.Helper()
					var netErr net.Error
					if !errors.As(err, &netErr) {
						t.Fatalf("expected net.Error, got: %v", err)
					}
				},
			},
			{
				name: "context.Canceled",
				err:  context.Canceled,
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("expected context.Canceled, got: %v", err)
					}
				},
			},
			{
				name: "context.DeadlineExceeded",
				err:  context.DeadlineExceeded,
				verify: func(t *testing.T, err error) {
					t.Helper()
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
					}
				},
			},
		}

		for _, failOnCorrupt := range []bool{false, true} {
			for _, tc := range cases {
				name := fmt.Sprintf("%s/failOnCorrupt=%t", tc.name, failOnCorrupt)
				t.Run(name, func(t *testing.T) {
					readCalls := 0
					rejectedCalls := 0
					reader := &mockStreamReader{
						readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
							readCalls++
							return store.Stream{}, nil
						},
					}

					cfg := defaultTestConfig()
					cfg.FailOnCorruptSnapshot = failOnCorrupt
					cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }
					cfg.Transformers = []snapshot.PayloadTransformer{
						snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
							return nil, tc.err
						}),
					}

					repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("payload")), cfg)
					if err != nil {
						t.Fatalf("NewRepository: %v", err)
					}

					_, err = repo.Load(context.Background(), nil, "u-1")
					assertFatalNoFallback(t, err, readCalls, rejectedCalls)
					tc.verify(t, err)
				})
			}
		}
	})

	t.Run("pgx.ErrTxClosed from Codec.Decode and Upcaster fails fast", func(t *testing.T) {
		for _, stage := range []string{"decode", "upcast"} {
			t.Run(stage, func(t *testing.T) {
				readCalls := 0
				rejectedCalls := 0
				reader := &mockStreamReader{
					readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
						readCalls++
						return store.Stream{}, nil
					},
				}

				cfg := defaultTestConfig()
				cfg.FailOnCorruptSnapshot = false
				cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }

				schemaVer := 1
				if stage == "decode" {
					cfg.Codec = snapshot.FuncCodec[*userState](
						nil,
						func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) (*userState, error) {
							return nil, pgx.ErrTxClosed
						},
					)
				} else {
					cfg.SchemaVersion = 2
					cfg.Upcasters = map[int]snapshot.Upcaster{
						1: func(_ int, _ []byte) ([]byte, error) {
							return nil, pgx.ErrTxClosed
						},
					}
				}

				repo, err := snapshot.NewRepository(reader, makeSnapStore(schemaVer, []byte(`{}`)), cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				_, err = repo.Load(context.Background(), nil, "u-1")
				assertFatalNoFallback(t, err, readCalls, rejectedCalls)
				if !errors.Is(err, pgx.ErrTxClosed) {
					t.Fatalf("expected pgx.ErrTxClosed, got: %v", err)
				}
			})
		}
	})

	t.Run("IsFatalError hook fails loudly without fallback for key-lookup and transient KMS errors", func(t *testing.T) {
		errKeyNotFound := errors.New("encryption key not found")
		errKeyDestroyed := errors.New("encryption key has been destroyed")
		errKMSTransient := errors.New("kms service unavailable")

		classifier := func(err error) bool {
			return errors.Is(err, errKeyNotFound) ||
				errors.Is(err, errKeyDestroyed) ||
				errors.Is(err, errKMSTransient)
		}

		for _, tc := range []struct {
			name   string
			err    error
			target error
		}{
			{name: "key not found", err: fmt.Errorf("unwrap dek: %w", errKeyNotFound), target: errKeyNotFound},
			{name: "key destroyed", err: fmt.Errorf("load dek: %w", errKeyDestroyed), target: errKeyDestroyed},
			{name: "transient kms error", err: fmt.Errorf("kms decrypt: %w", errKMSTransient), target: errKMSTransient},
		} {
			for _, failOnCorrupt := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/failOnCorrupt=%t", tc.name, failOnCorrupt), func(t *testing.T) {
					readCalls := 0
					rejectedCalls := 0
					reader := &mockStreamReader{
						readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
							readCalls++
							return store.Stream{}, nil
						},
					}

					cfg := defaultTestConfig()
					cfg.FailOnCorruptSnapshot = failOnCorrupt
					cfg.IsFatalError = classifier
					cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }
					cfg.Transformers = []snapshot.PayloadTransformer{
						snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
							return nil, tc.err
						}),
					}

					repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("ciphertext")), cfg)
					if err != nil {
						t.Fatalf("NewRepository: %v", err)
					}

					_, err = repo.Load(context.Background(), nil, "u-1")
					assertFatalNoFallback(t, err, readCalls, rejectedCalls)
					if !errors.Is(err, tc.target) {
						t.Fatalf("expected error matching %v, got: %v", tc.target, err)
					}
				})
			}
		}
	})

	t.Run("IsFatalError returning false preserves resilient fallback and strict wrapping", func(t *testing.T) {
		errDecrypt := errors.New("decryption failed")
		evPayload, err := json.Marshal(userEvent{Name: "Replayed"})
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}

		rejectedCalls := 0
		reader := &mockStreamReader{
			readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
				if fromVersion != nil {
					t.Fatalf("expected full replay fromVersion=nil, got %v", *fromVersion)
				}
				return store.Stream{
					StreamType: streamType,
					StreamID:   streamID,
					Events:     []store.PersistedEvent{{StreamVersion: 1, Payload: evPayload}},
				}, nil
			},
		}

		cfg := defaultTestConfig()
		cfg.FailOnCorruptSnapshot = false
		cfg.IsFatalError = func(error) bool { return false }
		cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }
		cfg.Transformers = []snapshot.PayloadTransformer{
			snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
				return nil, errDecrypt
			}),
		}

		repo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("corrupt")), cfg)
		if err != nil {
			t.Fatalf("NewRepository: %v", err)
		}

		res, err := repo.Load(context.Background(), nil, "u-1")
		if err != nil {
			t.Fatalf("expected resilient fallback, got: %v", err)
		}
		if res.SnapshotHit || res.State.Name != "Replayed" || rejectedCalls != 1 {
			t.Errorf("unexpected fallback outcome: res=%+v rejectedCalls=%d", res, rejectedCalls)
		}

		cfg.FailOnCorruptSnapshot = true
		strictRepo, err := snapshot.NewRepository(reader, makeSnapStore(1, []byte("corrupt")), cfg)
		if err != nil {
			t.Fatalf("NewRepository strict: %v", err)
		}
		_, err = strictRepo.Load(context.Background(), nil, "u-1")
		if !errors.Is(err, snapshot.ErrCorruptSnapshot) || !errors.Is(err, errDecrypt) {
			t.Fatalf("expected ErrCorruptSnapshot wrapping errDecrypt, got: %v", err)
		}
	})

	t.Run("genuine payload corruption including io.ErrUnexpectedEOF still falls back in resilient mode", func(t *testing.T) {
		validGzip, err := snapshot.Gzip().Transform(
			context.Background(),
			nil,
			snapshot.PayloadMeta{StreamType: "User", StreamID: "u-1", StreamVersion: 10, SchemaVersion: 1},
			[]byte(`{"id":"u-1","name":"Alice"}`),
		)
		if err != nil {
			t.Fatalf("gzip transform: %v", err)
		}
		truncatedGzip := validGzip[:len(validGzip)/2]

		evPayload, err := json.Marshal(userEvent{Name: "Recovered"})
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}

		cases := []struct {
			name         string
			payload      []byte
			transformers []snapshot.PayloadTransformer
			codec        snapshot.Codec[*userState]
		}{
			{
				name:         "invalid gzip header",
				payload:      []byte("not-a-gzip-stream"),
				transformers: []snapshot.PayloadTransformer{snapshot.Gzip()},
			},
			{
				name:         "truncated gzip payload",
				payload:      truncatedGzip,
				transformers: []snapshot.PayloadTransformer{snapshot.Gzip()},
			},
			{
				name:    "transformer io.ErrUnexpectedEOF",
				payload: []byte("truncated-frame"),
				transformers: []snapshot.PayloadTransformer{
					snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
						return nil, io.ErrUnexpectedEOF
					}),
				},
			},
			{
				name:    "transformer io.EOF",
				payload: nil,
				transformers: []snapshot.PayloadTransformer{
					snapshot.FuncTransformer(nil, func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
						return nil, io.EOF
					}),
				},
			},
			{
				name:    "codec io.ErrUnexpectedEOF",
				payload: []byte("truncated-json"),
				codec: snapshot.FuncCodec[*userState](
					nil,
					func(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) (*userState, error) {
						return nil, io.ErrUnexpectedEOF
					},
				),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rejectedCalls := 0
				readCalls := 0
				reader := &mockStreamReader{
					readStreamFunc: func(_ context.Context, _ pgx.Tx, streamType, streamID string, fromVersion, _ *int64) (store.Stream, error) {
						readCalls++
						if fromVersion != nil {
							t.Fatalf("expected full replay fromVersion=nil, got %v", *fromVersion)
						}
						return store.Stream{
							StreamType: streamType,
							StreamID:   streamID,
							Events:     []store.PersistedEvent{{StreamVersion: 1, Payload: evPayload}},
						}, nil
					},
				}

				cfg := defaultTestConfig()
				cfg.FailOnCorruptSnapshot = false
				cfg.Transformers = tc.transformers
				if tc.codec != nil {
					cfg.Codec = tc.codec
				}
				cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }

				repo, err := snapshot.NewRepository(reader, makeSnapStore(1, tc.payload), cfg)
				if err != nil {
					t.Fatalf("NewRepository: %v", err)
				}

				res, err := repo.Load(context.Background(), nil, "u-1")
				if err != nil {
					t.Fatalf("expected resilient fallback, got: %v", err)
				}
				if res.SnapshotHit || res.State.Name != "Recovered" || res.StreamVersion != 1 {
					t.Errorf("unexpected fallback result: %+v", res)
				}
				if rejectedCalls != 1 {
					t.Errorf("expected 1 OnSnapshotRejected call, got %d", rejectedCalls)
				}
				if readCalls != 1 {
					t.Errorf("expected 1 ReadStream call, got %d", readCalls)
				}
			})
		}
	})

	t.Run("store and stream read io.ErrUnexpectedEOF always fail fast", func(t *testing.T) {
		t.Run("snapshotStore.Get", func(t *testing.T) {
			readCalls := 0
			rejectedCalls := 0
			snapStore := &mockSnapshotStore{
				getFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _ int) (snapshot.Snapshot, error) {
					return snapshot.Snapshot{}, io.ErrUnexpectedEOF
				},
			}
			reader := &mockStreamReader{
				readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
					readCalls++
					return store.Stream{}, nil
				},
			}
			cfg := defaultTestConfig()
			cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }

			repo, err := snapshot.NewRepository(reader, snapStore, cfg)
			if err != nil {
				t.Fatalf("NewRepository: %v", err)
			}

			_, err = repo.Load(context.Background(), nil, "u-1")
			assertFatalNoFallback(t, err, readCalls, rejectedCalls)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected io.ErrUnexpectedEOF, got: %v", err)
			}
		})

		t.Run("reader.ReadStream", func(t *testing.T) {
			rejectedCalls := 0
			reader := &mockStreamReader{
				readStreamFunc: func(_ context.Context, _ pgx.Tx, _, _ string, _, _ *int64) (store.Stream, error) {
					return store.Stream{}, io.ErrUnexpectedEOF
				},
			}
			cfg := defaultTestConfig()
			cfg.OnSnapshotRejected = func(_ context.Context, _, _ string, _ error) { rejectedCalls++ }

			repo, err := snapshot.NewRepository(reader, &mockSnapshotStore{}, cfg)
			if err != nil {
				t.Fatalf("NewRepository: %v", err)
			}

			_, err = repo.Load(context.Background(), nil, "u-1")
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected io.ErrUnexpectedEOF, got: %v", err)
			}
			if rejectedCalls != 0 {
				t.Errorf("expected 0 OnSnapshotRejected calls, got %d", rejectedCalls)
			}
		})
	})
}
