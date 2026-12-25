package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
)

func TestInTxAndInReadTx_OptionsGuardsAndPanicRecovery(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	var typedNilDB *spyDB

	if err := postgres.InTx(nil, db, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, persistence.ErrNilContext) { //nolint:staticcheck // SA1012: testing nil ctx guard
		t.Fatalf("InTx(nil ctx) err = %v, want ErrNilContext", err)
	}
	if err := postgres.InTx(context.Background(), db, nil); !errors.Is(err, postgres.ErrNilFunc) {
		t.Fatalf("InTx(nil fn) err = %v, want ErrNilFunc", err)
	}
	if err := postgres.InTx(context.Background(), nil, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, postgres.ErrNilDB) {
		t.Fatalf("InTx(nil db) err = %v, want ErrNilDB", err)
	}
	if err := postgres.InReadTx(context.Background(), typedNilDB, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, postgres.ErrNilDB) {
		t.Fatalf("InReadTx(typed-nil db) err = %v, want ErrNilDB", err)
	}

	// InReadTx forwards IsoLevel/DeferrableMode, enforces pgx.ReadOnly, and passes the opened pgx.Tx explicitly.
	err := postgres.InReadTx(context.Background(), db, func(_ context.Context, tx pgx.Tx) error {
		if tx == nil {
			t.Fatal("expected non-nil tx inside InReadTx callback")
		}
		return nil
	}, postgres.WithTxOptions(pgx.TxOptions{
		IsoLevel:       pgx.RepeatableRead,
		DeferrableMode: pgx.Deferrable,
	}))
	if err != nil {
		t.Fatalf("InReadTx: %v", err)
	}
	tx0 := db.txs[0]
	if tx0.txOpts.AccessMode != pgx.ReadOnly ||
		tx0.txOpts.IsoLevel != pgx.RepeatableRead ||
		tx0.txOpts.DeferrableMode != pgx.Deferrable ||
		!tx0.committed {
		t.Fatalf("unexpected InReadTx opts/state: %+v", tx0)
	}

	// Explicit matching AccessMode values succeed.
	if err := postgres.InReadTx(context.Background(), db, func(context.Context, pgx.Tx) error { return nil },
		postgres.WithTxOptions(pgx.TxOptions{AccessMode: pgx.ReadOnly})); err != nil {
		t.Fatalf("InReadTx(ReadOnly): %v", err)
	}
	if err := postgres.InTx(context.Background(), db, func(context.Context, pgx.Tx) error { return nil },
		postgres.WithTxOptions(pgx.TxOptions{AccessMode: pgx.ReadWrite})); err != nil {
		t.Fatalf("InTx(ReadWrite): %v", err)
	}

	// Strict option validation rejects nil options, non-positive timeouts, and conflicting AccessMode before BeginTx.
	invalidDB := &spyDB{}
	if err := postgres.InTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
		postgres.WithRollbackTimeout(time.Second), nil); !errors.Is(err, postgres.ErrNilTxOption) || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("InTx(nil opt) err = %v, want ErrNilTxOption with index 1", err)
	}
	if err := postgres.InReadTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil }, nil); !errors.Is(err, postgres.ErrNilTxOption) || !strings.Contains(err.Error(), "index 0") {
		t.Fatalf("InReadTx(nil opt) err = %v, want ErrNilTxOption with index 0", err)
	}
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{
			name: "InReadTx rejects ReadWrite",
			err: postgres.InReadTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithTxOptions(pgx.TxOptions{AccessMode: pgx.ReadWrite})),
			want: postgres.ErrConflictingAccessMode,
		},
		{
			name: "InReadTx rejects invalid AccessMode",
			err: postgres.InReadTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithTxOptions(pgx.TxOptions{AccessMode: "invalid"})),
			want: postgres.ErrConflictingAccessMode,
		},
		{
			name: "InTx rejects ReadOnly",
			err: postgres.InTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithTxOptions(pgx.TxOptions{AccessMode: pgx.ReadOnly})),
			want: postgres.ErrConflictingAccessMode,
		},
		{
			name: "InTx rejects invalid AccessMode",
			err: postgres.InTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithTxOptions(pgx.TxOptions{AccessMode: "invalid"})),
			want: postgres.ErrConflictingAccessMode,
		},
		{
			name: "WithRollbackTimeout zero",
			err: postgres.InTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithRollbackTimeout(0)),
			want: postgres.ErrInvalidRollbackTimeout,
		},
		{
			name: "WithRollbackTimeout negative",
			err: postgres.InTx(context.Background(), invalidDB, func(context.Context, pgx.Tx) error { return nil },
				postgres.WithRollbackTimeout(-time.Second)),
			want: postgres.ErrInvalidRollbackTimeout,
		},
	} {
		if !errors.Is(tc.err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, tc.err, tc.want)
		}
	}
	if invalidDB.txCount() != 0 {
		t.Fatalf("expected BeginTx not to be called on invalid options, got %d txs", invalidDB.txCount())
	}

	// Panic recovery rolls back both InTx and InReadTx cleanly and re-panics original value.
	assertPanicsWith(t, "in-tx-panic", func() {
		err := postgres.InTx(context.Background(), db, func(context.Context, pgx.Tx) error {
			panic("in-tx-panic")
		})
		t.Fatalf("expected panic, got %v", err)
	})
	if !db.txs[db.txCount()-1].rolledBack {
		t.Fatal("expected InTx panic rollback")
	}
	assertPanicsWith(t, "in-read-tx-panic", func() {
		err := postgres.InReadTx(context.Background(), db, func(context.Context, pgx.Tx) error {
			panic("in-read-tx-panic")
		})
		t.Fatalf("expected panic, got %v", err)
	})
	if !db.txs[db.txCount()-1].rolledBack {
		t.Fatal("expected InReadTx panic rollback")
	}
}

func TestTxLifecycle_RollbackDeadlinesErrorsAndBeginGuards(t *testing.T) {
	t.Parallel()

	// Custom positive RollbackTimeout sets the detached rollback deadline.
	db := &spyDB{}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	primaryErr := command.Reject(errors.New("domain rejection"))
	start := time.Now()
	err := postgres.InTx(canceledCtx, db, func(context.Context, pgx.Tx) error {
		return primaryErr
	}, postgres.WithRollbackTimeout(2*time.Second), postgres.WithTxOptions(pgx.TxOptions{IsoLevel: pgx.Serializable}))
	if !errors.Is(err, primaryErr) || !command.IsRejected(err) {
		t.Fatalf("custom 2s: expected primary rejection error, got %v", err)
	}
	lastTx := db.txs[db.txCount()-1]
	if lastTx.txOpts.IsoLevel != pgx.Serializable {
		t.Fatalf("custom 2s: IsoLevel = %q, want serializable", lastTx.txOpts.IsoLevel)
	}
	if lastTx.rollbackCtxErr != nil {
		t.Fatalf("custom 2s: rollback ctx unexpectedly canceled: %v", lastTx.rollbackCtxErr)
	}
	if !lastTx.hasRollbackDeadline || lastTx.rollbackDeadline.Sub(start) < time.Second {
		t.Fatalf("custom 2s: rollback deadline=%v has=%v start=%v, want >= 1s", lastTx.rollbackDeadline, lastTx.hasRollbackDeadline, start)
	}

	// Default RollbackTimeout uses 5s when WithRollbackTimeout is omitted.
	defaultCtx, cancelDefault := context.WithCancel(context.Background())
	cancelDefault()
	startDefault := time.Now()
	if err := postgres.InTx(defaultCtx, db, func(context.Context, pgx.Tx) error {
		return primaryErr
	}); !errors.Is(err, primaryErr) {
		t.Fatalf("default timeout: expected primary error, got %v", err)
	}
	defaultTx := db.txs[db.txCount()-1]
	if defaultTx.rollbackCtxErr != nil || !defaultTx.hasRollbackDeadline || defaultTx.rollbackDeadline.Sub(startDefault) < 3*time.Second {
		t.Fatalf("default timeout: deadline=%v has=%v ctxErr=%v, want >= 3s", defaultTx.rollbackDeadline, defaultTx.hasRollbackDeadline, defaultTx.rollbackCtxErr)
	}

	// Commit failure rolls back tx; ErrTxClosed on rollback is suppressed; non-closed rollback err is joined.
	commitFail := errors.New("commit failed")
	db.nextCommit = commitFail
	if err := postgres.InTx(context.Background(), db, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, commitFail) {
		t.Fatalf("Commit err = %v, want %v", err, commitFail)
	}
	if !db.txs[db.txCount()-1].rolledBack {
		t.Fatal("expected Commit failure to trigger Rollback")
	}

	db.nextCommit = commitFail
	db.nextRollback = pgx.ErrTxClosed
	errClosedSuppressed := postgres.InTx(context.Background(), db, func(context.Context, pgx.Tx) error { return nil })
	if !errors.Is(errClosedSuppressed, commitFail) || errors.Is(errClosedSuppressed, pgx.ErrTxClosed) {
		t.Fatalf("ErrTxClosed should be suppressed on rollback, got: %v", errClosedSuppressed)
	}

	rbFail := errors.New("rollback broken")
	db.nextCommit = commitFail
	db.nextRollback = rbFail
	errJoined := postgres.InTx(context.Background(), db, func(context.Context, pgx.Tx) error { return nil })
	if !errors.Is(errJoined, commitFail) || !errors.Is(errJoined, rbFail) {
		t.Fatalf("expected joined Commit+Rollback errors, got: %v", errJoined)
	}

	// BeginTx returning error or (nil, nil) or typed-nil returns clean error without panicking.
	beginFail := errors.New("begin failed")
	if err := postgres.InTx(context.Background(), &spyDB{beginErr: beginFail}, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, beginFail) {
		t.Fatalf("BeginTx err = %v, want %v", err, beginFail)
	}
	if err := postgres.InTx(context.Background(), &spyDB{returnNilTx: true}, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, postgres.ErrNilTx) {
		t.Fatalf("BeginTx(nil, nil) err = %v, want ErrNilTx", err)
	}
	if err := postgres.InTx(context.Background(), &spyDB{typedNilTx: true}, func(context.Context, pgx.Tx) error { return nil }); !errors.Is(err, postgres.ErrNilTx) {
		t.Fatalf("BeginTx(typed-nil, nil) err = %v, want ErrNilTx", err)
	}
}

func assertPanicsWith(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r != want {
			t.Fatalf("panic = %v, want %q", r, want)
		}
	}()
	fn()
}
