package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/cqrs/persistence"
)

const defaultRollbackTimeout = 5 * time.Second

// DBTX is the minimal pgx query/exec contract satisfied by both pgx.Tx and *pgxpool.Pool.
type DBTX interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TxBeginner starts PostgreSQL transactions (satisfied by *pgxpool.Pool and *pgx.Conn).
type TxBeginner interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

type txConfig struct {
	txOptions       pgx.TxOptions
	rollbackTimeout time.Duration
	readOnly        bool
}

// TxOption configures PostgreSQL transaction acquisition and rollback behavior.
type TxOption func(*txConfig) error

// WithTxOptions sets the pgx.TxOptions used when opening a transaction.
// A non-empty AccessMode conflicting with InTx (pgx.ReadWrite) or InReadTx (pgx.ReadOnly)
// returns ErrConflictingAccessMode.
//
//nolint:gocritic // hugeParam: matches pgx.TxOptions value API
func WithTxOptions(opts pgx.TxOptions) TxOption {
	return func(c *txConfig) error {
		if c.readOnly && opts.AccessMode != "" && opts.AccessMode != pgx.ReadOnly {
			return fmt.Errorf("%w: got %q, want %q for InReadTx", ErrConflictingAccessMode, opts.AccessMode, pgx.ReadOnly)
		}
		if !c.readOnly && opts.AccessMode != "" && opts.AccessMode != pgx.ReadWrite {
			return fmt.Errorf("%w: got %q, want %q for InTx", ErrConflictingAccessMode, opts.AccessMode, pgx.ReadWrite)
		}
		c.txOptions = opts
		return nil
	}
}

// WithRollbackTimeout sets the deadline used when rolling back failed or panicked
// transactions over a detached context. Non-positive values return ErrInvalidRollbackTimeout.
func WithRollbackTimeout(d time.Duration) TxOption {
	return func(c *txConfig) error {
		if d <= 0 {
			return fmt.Errorf("%w: %v", ErrInvalidRollbackTimeout, d)
		}
		c.rollbackTimeout = d
		return nil
	}
}

func buildTxConfig(readOnly bool, opts []TxOption) (txConfig, error) {
	cfg := txConfig{
		rollbackTimeout: defaultRollbackTimeout,
		readOnly:        readOnly,
	}
	for i, opt := range opts {
		if opt == nil {
			return txConfig{}, fmt.Errorf("%w: index %d", ErrNilTxOption, i)
		}
		if err := opt(&cfg); err != nil {
			return txConfig{}, err
		}
	}
	if readOnly {
		cfg.txOptions.AccessMode = pgx.ReadOnly
	}
	return cfg, nil
}

// InTx starts and manages a new read-write transaction on db for the duration of fn.
func InTx(
	ctx context.Context,
	db TxBeginner,
	fn func(ctx context.Context, tx pgx.Tx) error,
	opts ...TxOption,
) error {
	return runScopedTx(ctx, db, false, fn, opts...)
}

// InReadTx starts and manages a short pgx.ReadOnly transaction on db for the duration of fn.
func InReadTx(
	ctx context.Context,
	db TxBeginner,
	fn func(ctx context.Context, tx pgx.Tx) error,
	opts ...TxOption,
) error {
	return runScopedTx(ctx, db, true, fn, opts...)
}

func runScopedTx(
	ctx context.Context,
	db TxBeginner,
	readOnly bool,
	fn func(ctx context.Context, tx pgx.Tx) error,
	opts ...TxOption,
) error {
	if ctx == nil {
		return persistence.ErrNilContext
	}
	if fn == nil {
		return ErrNilFunc
	}
	if isNilValue(db) {
		return ErrNilDB
	}
	cfg, err := buildTxConfig(readOnly, opts)
	if err != nil {
		return err
	}
	return beginAndRunTx(ctx, db, cfg.txOptions, cfg.rollbackTimeout, fn)
}

func beginAndRunTx(
	ctx context.Context,
	db TxBeginner,
	txOpts pgx.TxOptions, //nolint:gocritic // hugeParam: matches pgx.TxBeginner value contract
	rollbackTimeout time.Duration,
	fn func(ctx context.Context, tx pgx.Tx) error,
) error {
	tx, err := db.BeginTx(ctx, txOpts)
	if err != nil {
		return err
	}
	if isNilValue(tx) {
		return ErrNilTx
	}
	return executeWithTx(ctx, tx, rollbackTimeout, fn)
}

func executeWithTx(
	ctx context.Context,
	tx pgx.Tx,
	rollbackTimeout time.Duration,
	fn func(ctx context.Context, tx pgx.Tx) error,
) (retErr error) {
	committed := false
	defer func() {
		if r := recover(); r != nil {
			committed = true
			_ = rollbackTx(ctx, tx, rollbackTimeout) //nolint:errcheck,gosec // best-effort rollback before preserving panic value
			panic(r)
		}
		if !committed {
			if rbErr := rollbackTx(ctx, tx, rollbackTimeout); rbErr != nil {
				retErr = errors.Join(retErr, rbErr)
			}
		}
	}()

	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	committed = true
	return nil
}

func rollbackTx(ctx context.Context, tx pgx.Tx, timeout time.Duration) error {
	if isNilValue(tx) {
		return nil
	}
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := tx.Rollback(rbCtx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return err
	}
	return nil
}
