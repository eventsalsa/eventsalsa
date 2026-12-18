package postgres_test

import (
	"context"
	"errors"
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

	// InReadTx forwards IsoLevel/DeferrableMode, forces pgx.ReadOnly even if ReadWrite was supplied,
	// passes the opened pgx.Tx explicitly to the callback, and ignores nil TxOptions cleanly.
	err := postgres.InReadTx(context.Background(), db, func(_ context.Context, tx pgx.Tx) error {
		if tx == nil {
			t.Fatal("expected non-nil tx inside InReadTx callback")
		}
		return nil
	}, nil, postgres.WithTxOptions(pgx.TxOptions{
		IsoLevel:       pgx.RepeatableRead,
		AccessMode:     pgx.ReadWrite,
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

	// Custom positive RollbackTimeout vs zero/negative falling back to 5s.
	db := &spyDB{}
	for _, tc := range []struct {
		name        string
		timeout     time.Duration
		wantMinWait time.Duration
	}{
		{name: "custom 2s", timeout: 2 * time.Second, wantMinWait: time.Second},
		{name: "zero falls back to 5s", timeout: 0, wantMinWait: 3 * time.Second},
		{name: "negative falls back to 5s", timeout: -time.Second, wantMinWait: 3 * time.Second},
	} {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		primaryErr := command.Reject(errors.New("domain rejection"))
		start := time.Now()
		err := postgres.InTx(canceledCtx, db, func(context.Context, pgx.Tx) error {
			return primaryErr
		}, postgres.WithRollbackTimeout(tc.timeout), postgres.WithTxOptions(pgx.TxOptions{IsoLevel: pgx.Serializable}))
		if !errors.Is(err, primaryErr) || !command.IsRejected(err) {
			t.Fatalf("%s: expected primary rejection error, got %v", tc.name, err)
		}
		lastTx := db.txs[db.txCount()-1]
		if lastTx.txOpts.IsoLevel != pgx.Serializable {
			t.Fatalf("%s: IsoLevel = %q, want serializable", tc.name, lastTx.txOpts.IsoLevel)
		}
		if lastTx.rollbackCtxErr != nil {
			t.Fatalf("%s: rollback ctx unexpectedly canceled: %v", tc.name, lastTx.rollbackCtxErr)
		}
		if !lastTx.hasRollbackDeadline || lastTx.rollbackDeadline.Sub(start) < tc.wantMinWait {
			t.Fatalf("%s: rollback deadline=%v has=%v start=%v, want >= %v", tc.name, lastTx.rollbackDeadline, lastTx.hasRollbackDeadline, start, tc.wantMinWait)
		}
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
