//go:build integration

package integration_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

type explicitTransferCmd struct {
	streamA     string
	streamB     string
	readYourOwn *int
	amount      int
	fail        bool
	panicAt     bool
}

func TestExplicitInTx_MultiStreamAtomicityRollbackAndPoolStress(t *testing.T) {
	pool := setupPool(t, func(c *pgxpool.Config) {
		c.MaxConns = 2
	})
	ctx := context.Background()

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	codec, err := eventMapAccountCodec()
	if err != nil {
		t.Fatalf("codec: %v", err)
	}

	repoA, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB: pool, EventStore: es, StreamType: "WalletA", Codec: codec,
	})
	if err != nil {
		t.Fatalf("repoA: %v", err)
	}
	repoB, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB: pool, EventStore: es, StreamType: "WalletB", Codec: codec,
	})
	if err != nil {
		t.Fatalf("repoB: %v", err)
	}

	handlerErr := errors.New("intentional multi-stream abort")
	runExplicitTransfer := func(cCtx context.Context, cmd explicitTransferCmd) error {
		return postgres.InTx(cCtx, pool, func(txCtx context.Context, tx pgx.Tx) error {
			if appErr := repoA.AppendTx(txCtx, tx, cmd.streamA, 0, []any{accountCredited{Amount: cmd.amount}}); appErr != nil {
				return appErr
			}
			if cmd.readYourOwn != nil {
				evs, ver, loadErr := repoA.LoadTx(txCtx, tx, cmd.streamA)
				if loadErr != nil {
					return loadErr
				}
				if ver != 1 || len(evs) != 1 {
					return errors.New("expected read-your-writes inside active explicit InTx")
				}
				credited, ok := evs[0].(accountCredited)
				if !ok {
					return errors.New("unexpected event type")
				}
				*cmd.readYourOwn = credited.Amount
			}
			if _, execErr := tx.Exec(txCtx, `INSERT INTO audit_log (message) VALUES ($1)`, "transfer:"+cmd.streamA); execErr != nil {
				return execErr
			}
			if cmd.panicAt {
				panic("handler boom")
			}
			if cmd.fail {
				return handlerErr
			}
			return repoB.AppendTx(txCtx, tx, cmd.streamB, 0, []any{accountCredited{Amount: cmd.amount}})
		})
	}

	// 1. Atomic success: repoA.AppendTx + repoA.LoadTx + SQL audit_log + repoB.AppendTx commit in one txid.
	sA := "wa-" + uuid.New().String()
	sB := "wb-" + uuid.New().String()
	sawAmount := 0
	if runErr := runExplicitTransfer(ctx, explicitTransferCmd{
		streamA:     sA,
		streamB:     sB,
		amount:      42,
		readYourOwn: &sawAmount,
	}); runErr != nil {
		t.Fatalf("explicit commit: %v", runErr)
	}
	if sawAmount != 42 {
		t.Fatalf("read-your-writes amount = %d, want 42", sawAmount)
	}

	var txA, txB uint64
	if scanErr := pool.QueryRow(ctx, `SELECT transaction_id::text::bigint FROM events WHERE stream_id = $1`, sA).Scan(&txA); scanErr != nil {
		t.Fatalf("query txA: %v", scanErr)
	}
	if scanErr := pool.QueryRow(ctx, `SELECT transaction_id::text::bigint FROM events WHERE stream_id = $1`, sB).Scan(&txB); scanErr != nil {
		t.Fatalf("query txB: %v", scanErr)
	}
	if txA == 0 || txA != txB {
		t.Fatalf("explicit multi-stream transaction_id = (%d, %d), want identical non-zero xid", txA, txB)
	}
	loadedA, verA, loadAErr := repoA.Load(ctx, sA)
	loadedB, verB, loadBErr := repoB.Load(ctx, sB)
	if loadAErr != nil || verA != 1 || !slices.Equal(loadedA, []any{accountCredited{Amount: 42}}) ||
		loadBErr != nil || verB != 1 || !slices.Equal(loadedB, []any{accountCredited{Amount: 42}}) {
		t.Fatalf("loaded streams = (%v, %d, %v) / (%v, %d, %v)", loadedA, verA, loadAErr, loadedB, verB, loadBErr)
	}

	var countAudit int
	if qErr := pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_log WHERE message = $1`, "transfer:"+sA).Scan(&countAudit); qErr != nil {
		t.Fatalf("query audit: %v", qErr)
	}
	if countAudit != 1 {
		t.Fatalf("audit count = %d, want 1", countAudit)
	}

	// 2. Handler failure rolls back WalletA, WalletB, and audit_log completely.
	failA := "wa-fail-" + uuid.New().String()
	failB := "wb-fail-" + uuid.New().String()
	if err := runExplicitTransfer(ctx, explicitTransferCmd{streamA: failA, streamB: failB, amount: 10, fail: true}); !errors.Is(err, handlerErr) {
		t.Fatalf("explicit fail err = %v, want %v", err, handlerErr)
	}
	assertExplicitRolledBack(ctx, t, pool, repoA, repoB, failA, failB)

	// 3. Handler panic rolls back WalletA, WalletB, and audit_log and propagates panic without leaking conns.
	panicA := "wa-panic-" + uuid.New().String()
	panicB := "wb-panic-" + uuid.New().String()
	didPanic := false
	func() {
		defer func() {
			if recover() != nil {
				didPanic = true
			}
		}()
		runErr := runExplicitTransfer(ctx, explicitTransferCmd{streamA: panicA, streamB: panicB, amount: 10, panicAt: true})
		t.Fatalf("expected panic, got err=%v", runErr)
	}()
	if !didPanic {
		t.Fatal("expected panic to propagate")
	}
	assertExplicitRolledBack(ctx, t, pool, repoA, repoB, panicA, panicB)

	// 4. Serializable TxOption sets PostgreSQL transaction_isolation = 'serializable'.
	var isoLevel string
	if serErr := postgres.InTx(ctx, pool, func(txCtx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(txCtx, `SHOW transaction_isolation`).Scan(&isoLevel)
	}, postgres.WithTxOptions(pgx.TxOptions{IsoLevel: pgx.Serializable})); serErr != nil || isoLevel != "serializable" {
		t.Fatalf("WithTxOptions Serializable = (%q, %v), want ('serializable', nil)", isoLevel, serErr)
	}

	// 5. Mid-flight cancellation & expired deadlines on MaxConns=2 roll back via WithoutCancel cleanly.
	midStream := "mid-cancel-" + uuid.New().String()
	midCtx, midCancel := context.WithCancel(ctx)
	midErr := postgres.InTx(midCtx, pool, func(txCtx context.Context, tx pgx.Tx) error {
		if appErr := repoA.AppendTx(txCtx, tx, midStream, 0, []any{accountCredited{Amount: 99}}); appErr != nil {
			return appErr
		}
		midCancel()
		return context.Canceled
	})
	if !errors.Is(midErr, context.Canceled) {
		t.Fatalf("mid-flight cancel err = %v, want context.Canceled", midErr)
	}
	if _, verMid, loadErr := repoA.Load(ctx, midStream); loadErr != nil || verMid != 0 {
		t.Fatalf("expected mid-flight cancel rolled back, got ver=%d err=%v", verMid, loadErr)
	}

	cancelBusHandler := persistence.MustNewCommandHandler(
		persistence.FromEventRepository(repoA, accountDecider()),
		func(id string) string { return id },
		func(accountState, string) ([]any, error) { return []any{accountCredited{Amount: 1}}, nil },
	)
	for range 6 {
		dlCtx, cancel := context.WithTimeout(ctx, time.Nanosecond)
		time.Sleep(time.Millisecond)
		if handleErr := cancelBusHandler.Handle(dlCtx, "leak-"+uuid.New().String()); handleErr == nil {
			cancel()
			t.Fatal("expected deadline error on expired ctx")
		}
		cancel()
	}
	if err := cancelBusHandler.Handle(ctx, "healthy-"+uuid.New().String()); err != nil {
		t.Fatalf("pool wedged after canceled cycles: %v", err)
	}
}

func assertExplicitRolledBack(
	ctx context.Context,
	t *testing.T,
	pool *pgxpool.Pool,
	repoA *postgres.EventRepository[any],
	repoB *postgres.EventRepository[any],
	streamA string,
	streamB string,
) {
	t.Helper()

	if _, verA, err := repoA.Load(ctx, streamA); err != nil || verA != 0 {
		t.Fatalf("%s ver = %d, err = %v; expected rolled back", streamA, verA, err)
	}
	if _, verB, err := repoB.Load(ctx, streamB); err != nil || verB != 0 {
		t.Fatalf("%s ver = %d, err = %v; expected rolled back", streamB, verB, err)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_log WHERE message = $1`, "transfer:"+streamA).Scan(&auditCount); err != nil {
		t.Fatalf("query audit_log: %v", err)
	}
	if auditCount != 0 {
		t.Fatalf("audit_log count for %s = %d, want 0", streamA, auditCount)
	}
}
