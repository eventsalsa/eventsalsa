//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/postgres"
)

// RDV-01
func TestRedrive_HappyPath_WithOptions(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	bin := []byte{0x00, 0x01, 0xff, 0xfe}
	meta := json.RawMessage(`{"k":"v"}`)
	seed, err := env.store.Record(ctx, env.pool, dlq.NewEntry{
		Queue:    "orders",
		Payload:  bin,
		Metadata: meta,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	env.obs.reset()
	tArchive := env.clock.Advance(time.Minute)

	var seen dlq.Entry
	archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(_ context.Context, e dlq.Entry) error {
		seen = e
		return nil
	}), dlq.WithActor("ops"), dlq.WithNote("replay-1"), dlq.WithLeaseDuration(2*time.Minute), dlq.WithScrubPayload(false))
	if err != nil {
		t.Fatalf("Redrive: %v", err)
	}

	if !bytes.Equal(seen.Payload, bin) || seen.RedriveAttempts != 1 || seen.Status != dlq.StatusRedriving {
		t.Errorf("redriver saw unexpected entry: %+v", seen)
	}
	if _, err := env.store.Get(ctx, env.pool, seed.ID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("entry still active after redrive: err=%v", err)
	}
	if archived.Outcome != dlq.OutcomeRedriven || archived.Actor != "ops" || archived.Note != "replay-1" ||
		archived.RedriveAttempts != 1 || !archived.ArchivedAt.Equal(tArchive) || !bytes.Equal(archived.Payload, bin) {
		t.Errorf("archived entry mismatch: %+v", archived)
	}
	assertJSONEqual(t, archived.Metadata, meta)
	if env.obs.counts().redriven != 1 || env.obs.counts().redriveFailed != 0 {
		t.Errorf("observer counts = %+v, want redriven=1 failed=0", env.obs.counts())
	}
}

// RDV-02
func TestRedrive_ScrubPayload_SuccessVsFailure(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("pii-data"), Metadata: json.RawMessage(`{"keep":true}`)})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	// Failure MUST leave payload intact for retries.
	failErr := errors.New("downstream 503")
	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return failErr
	}), dlq.WithScrubPayload(true)); !errors.Is(err, failErr) {
		t.Fatalf("expected %v, got %v", failErr, err)
	}
	active, err := env.store.Get(ctx, env.pool, seed.ID)
	if err != nil {
		t.Fatalf("Get after failed scrub redrive: %v", err)
	}
	if string(active.Payload) != "pii-data" || active.PayloadScrubbedAt != nil {
		t.Errorf("failed redrive prematurely scrubbed payload: %+v", active)
	}

	// Success scrubs payload and stamps payload_scrubbed_at.
	tScrub := env.clock.Advance(time.Minute)
	archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return nil
	}), dlq.WithScrubPayload(true))
	if err != nil {
		t.Fatalf("Redrive success with scrub: %v", err)
	}
	if archived.Payload != nil || archived.PayloadScrubbedAt == nil || !archived.PayloadScrubbedAt.Equal(tScrub) {
		t.Errorf("archived entry not scrubbed properly: %+v", archived)
	}
	assertJSONEqual(t, archived.Metadata, json.RawMessage(`{"keep":true}`))
}

// RDV-03
func TestRedrive_FailedRedriver_ResetsAndRetries(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("retry-me")})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	env.obs.reset()

	err1 := errors.New("attempt-1-err")
	err2 := errors.New("attempt-2-err")

	for i, wantErr := range []error{err1, err2} {
		if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			return wantErr
		})); !errors.Is(err, wantErr) {
			t.Fatalf("attempt %d error = %v, want %v", i+1, err, wantErr)
		}
		got, err := env.store.Get(ctx, env.pool, seed.ID)
		if err != nil {
			t.Fatalf("Get after fail %d: %v", i+1, err)
		}
		if got.Status != dlq.StatusPending || got.LeasedUntil != nil || got.RedriveAttempts != i+1 || got.LastRedriveError != wantErr.Error() {
			t.Errorf("state after fail %d = %+v", i+1, got)
		}
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Error("archive should be empty after failures")
	}

	archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return nil
	}))
	if err != nil {
		t.Fatalf("attempt 3 redrive: %v", err)
	}
	if archived.RedriveAttempts != 3 {
		t.Errorf("RedriveAttempts = %d, want 3", archived.RedriveAttempts)
	}
	c := env.obs.counts()
	if c.redriveFailed != 2 || c.redriven != 1 {
		t.Errorf("observer counts = %+v, want failed=2 redriven=1", c)
	}
}

// RDV-04
func TestRedrive_CanceledCallerCtx_DetachedFinalize(t *testing.T) {
	t.Run("failure path releases lease", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithFinalizeTimeout(5*time.Second))
		seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})
		env.obs.reset()

		ctx, cancel := context.WithCancel(t.Context())
		wantErr := errors.New("ctx-canceled-fail")
		_, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			cancel()
			return wantErr
		}))
		if !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}

		got, gErr := env.store.Get(t.Context(), env.pool, seed.ID)
		if gErr != nil {
			t.Fatalf("Get: %v", gErr)
		}
		if got.Status != dlq.StatusPending || got.RedriveAttempts != 1 || got.LastRedriveError != wantErr.Error() {
			t.Errorf("entry stranded after canceled ctx failure: %+v", got)
		}
		if env.obs.counts().redriveFailed != 1 {
			t.Errorf("OnRedriveFailed = %d, want 1", env.obs.counts().redriveFailed)
		}
	})

	t.Run("success path archives entry", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithFinalizeTimeout(5*time.Second))
		seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})
		env.obs.reset()

		ctx, cancel := context.WithCancel(t.Context())
		archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			cancel()
			return nil
		}))
		if err != nil {
			t.Fatalf("Redrive success with canceled ctx failed: %v", err)
		}
		if archived.Outcome != dlq.OutcomeRedriven {
			t.Errorf("outcome = %q, want redriven", archived.Outcome)
		}
		if countRows(t, t.Context(), env.pool, env.entriesTable) != 0 {
			t.Error("entry remained in active table")
		}
		if env.obs.counts().redriven != 1 {
			t.Errorf("OnRedriven = %d, want 1", env.obs.counts().redriven)
		}
	})
}

// RDV-05
func TestRedrive_FinalizeTimeout_Bounded(t *testing.T) {
	for _, failRedriver := range []bool{false, true} {
		name := "success_finalize"
		if failRedriver {
			name = "failure_finalize"
		}
		t.Run(name, func(t *testing.T) {
			env := setupIsolatedEnv(t, postgres.WithFinalizeTimeout(200*time.Millisecond), postgres.WithLeaseDuration(time.Minute))
			ctx := t.Context()
			seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
			env.obs.reset()

			locked := make(chan struct{})
			releaseLock := make(chan struct{})
			lockerDone := make(chan error, 1)

			start := time.Now()
			_, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
				go func() {
					tx, bErr := env.pool.Begin(context.Background())
					if bErr != nil {
						lockerDone <- bErr
						return
					}
					defer func() { _ = tx.Rollback(context.Background()) }()
					if _, eErr := tx.Exec(context.Background(), fmt.Sprintf("SELECT id FROM %s WHERE id = $1 FOR UPDATE", env.entriesTable), seed.ID.String()); eErr != nil {
						lockerDone <- eErr
						return
					}
					close(locked)
					<-releaseLock
					lockerDone <- nil
				}()
				<-locked
				if failRedriver {
					return errors.New("redriver-err")
				}
				return nil
			}))
			elapsed := time.Since(start)
			close(releaseLock)
			if lErr := <-lockerDone; lErr != nil {
				t.Fatalf("locker failed: %v", lErr)
			}

			if err == nil {
				t.Fatal("expected finalize timeout error, got nil")
			}
			if elapsed > 2*time.Second {
				t.Errorf("finalize hung too long: %v", elapsed)
			}
			if env.obs.counts().redriven != 0 || env.obs.counts().redriveFailed != 0 {
				t.Errorf("unexpected observer events on finalize timeout: %+v", env.obs.counts())
			}

			// Row remains recoverable once lease expires.
			env.clock.Advance(2 * time.Minute)
			if _, rErr := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); rErr != nil {
				t.Fatalf("recovery redrive after lock release failed: %v", rErr)
			}
		})
	}
}

// RDV-06
func TestRedrive_NoDBLockHeldDuringRedriver(t *testing.T) {
	env := setupCustomEnv(t, func(cfg *pgxpool.Config) {
		cfg.MaxConns = 1
	}, "", defaultNonePartition())
	ctx := t.Context()

	seed, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("p")})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	// Separate pool to inspect row locks and pg_stat_activity while MaxConns=1 pool runs Redriver.
	observerPool := newTestPool(t, nil)

	_, err = env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(rCtx context.Context, _ dlq.Entry) error {
		// (1) Same MaxConns=1 pool must still serve queries without deadlock.
		got, gErr := env.store.Get(rCtx, env.pool, seed.ID)
		if gErr != nil {
			return fmt.Errorf("same-pool Get deadlocked or failed: %w", gErr)
		}
		if got.Status != dlq.StatusRedriving {
			return fmt.Errorf("expected status redriving, got %s", got.Status)
		}

		// (2) Separate connection sees no idle-in-transaction session and acquires FOR UPDATE NOWAIT cleanly.
		var idleInTx int
		if qErr := observerPool.QueryRow(rCtx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND state = 'idle in transaction'`).Scan(&idleInTx); qErr != nil {
			return fmt.Errorf("query pg_stat_activity: %w", qErr)
		}
		if idleInTx != 0 {
			return fmt.Errorf("found %d idle in transaction sessions during Redriver", idleInTx)
		}

		tx, bErr := observerPool.Begin(rCtx)
		if bErr != nil {
			return bErr
		}
		defer func() { _ = tx.Rollback(rCtx) }()
		var lockedID string
		if sErr := tx.QueryRow(rCtx, fmt.Sprintf("SELECT id FROM %s WHERE id = $1 FOR UPDATE NOWAIT", env.entriesTable), seed.ID.String()).Scan(&lockedID); sErr != nil {
			return fmt.Errorf("FOR UPDATE NOWAIT failed (lock still held!): %w", sErr)
		}
		return nil
	}))
	if err != nil {
		t.Fatalf("Redrive lock-freedom check failed: %v", err)
	}
}

// RDV-07
func TestRedrive_ConcurrentRace_SingleWinner(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("race")})
	env.obs.reset()

	const workers = 20
	start := make(chan struct{})
	var winners, claimed atomic.Int64
	var handlerCalls atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
				handlerCalls.Add(1)
				time.Sleep(15 * time.Millisecond)
				return nil
			}))
			errs[idx] = err
			if err == nil {
				winners.Add(1)
			} else if errors.Is(err, dlq.ErrAlreadyClaimed) || errors.Is(err, dlq.ErrNotFound) {
				claimed.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 || handlerCalls.Load() != 1 {
		t.Fatalf("winners=%d handlerCalls=%d, want 1 each (errs=%v)", winners.Load(), handlerCalls.Load(), errs)
	}
	if claimed.Load() != workers-1 {
		t.Errorf("losers=%d, want %d", claimed.Load(), workers-1)
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 1 || countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Errorf("bad row counts: active=%d archive=%d", countRows(t, ctx, env.pool, env.entriesTable), countRows(t, ctx, env.pool, env.archiveTable))
	}
	c := env.obs.counts()
	if c.redriven != 1 || c.redriveFailed != 0 {
		t.Errorf("observer counts = %+v, want redriven=1 failed=0", c)
	}
}

// RDV-08
func TestRedrive_ParallelDistinctEntries(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	const count = 20
	ids := make([]dlq.Entry, count)
	for i := range count {
		e, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: fmt.Sprintf("p-%d", i)})
		if err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
		ids[i] = e
	}
	env.obs.reset()

	start := make(chan struct{})
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, errs[idx] = env.store.Redrive(ctx, env.pool, ids[idx].ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
				return nil
			}))
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("worker %d failed: %v", i, err)
		}
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != count || countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Errorf("row counts mismatch")
	}
	if env.obs.counts().redriven != count {
		t.Errorf("OnRedriven = %d, want %d", env.obs.counts().redriven, count)
	}
}

// RDV-09
func TestRedrive_ActiveLeaseBoundary(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(5*time.Minute))
	ctx := t.Context()

	t0 := env.clock.Now()
	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	doneA := make(chan error, 1)
	go func() {
		_, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			close(enteredA)
			<-releaseA
			return nil
		}))
		doneA <- err
	}()
	<-enteredA

	// At T0 + 5m - 1ms: still active.
	env.clock.Set(t0.Add(5*time.Minute - time.Millisecond))
	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		t.Error("Worker B should not claim before lease expiry")
		return nil
	})); !errors.Is(err, dlq.ErrAlreadyClaimed) {
		t.Errorf("at T0+5m-1ms error = %v, want ErrAlreadyClaimed", err)
	}

	// Contract: leased_until <= now counts as expired (inclusive boundary).
	env.clock.Set(t0.Add(5 * time.Minute))
	archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return nil
	}))
	if err != nil {
		t.Fatalf("at exact boundary T0+5m expected takeover (leased_until <= now), got %v", err)
	}
	if archived.RedriveAttempts != 2 {
		t.Errorf("RedriveAttempts = %d, want 2", archived.RedriveAttempts)
	}

	close(releaseA)
	if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
		t.Errorf("stale worker A error = %v, want ErrAlreadyClaimed", errA)
	}
}

// RDV-10
func TestRedrive_StaleWorkerFencing_AllVariants(t *testing.T) {
	t.Run("variant A: B archives, stale A returns nil", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
		seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})
		env.obs.reset()

		enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, nil)
		<-enteredA
		env.clock.Advance(2 * time.Minute)

		if _, err := env.store.Redrive(t.Context(), env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithActor("B")); err != nil {
			t.Fatalf("worker B failed: %v", err)
		}
		env.obs.reset()

		close(releaseA)
		if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
			t.Errorf("stale A error = %v, want ErrAlreadyClaimed", errA)
		}
		if countRows(t, t.Context(), env.pool, env.archiveTable) != 1 {
			t.Error("stale A double-archived!")
		}
		if env.obs.counts() != (obsCounts{}) {
			t.Errorf("stale A emitted observer events: %+v", env.obs.counts())
		}
	})

	t.Run("variant B: B holds lease, stale A returns error", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
		seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})

		enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, errors.New("stale-err"))
		<-enteredA
		env.clock.Advance(2 * time.Minute)

		enteredB, releaseB, doneB := startPausedRedriveUUID(env, seed, nil)
		<-enteredB
		env.obs.reset()

		close(releaseA)
		if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
			t.Errorf("stale A error = %v, want ErrAlreadyClaimed", errA)
		}
		active, err := env.store.Get(t.Context(), env.pool, seed.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if active.Status != dlq.StatusRedriving || active.RedriveAttempts != 2 || active.LastRedriveError != "" {
			t.Errorf("stale A clobbered B's lease: %+v", active)
		}
		if env.obs.counts() != (obsCounts{}) {
			t.Errorf("stale A emitted observer events: %+v", env.obs.counts())
		}

		close(releaseB)
		if errB := <-doneB; errB != nil {
			t.Fatalf("worker B failed: %v", errB)
		}
	})

	t.Run("variant C: B failed and reset to pending, stale A returns nil and err", func(t *testing.T) {
		for _, aErr := range []error{nil, errors.New("stale-a-err")} {
			env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
			seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})

			enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, aErr)
			<-enteredA
			env.clock.Advance(2 * time.Minute)

			bErr := errors.New("worker-b-err")
			if _, err := env.store.Redrive(t.Context(), env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return bErr })); !errors.Is(err, bErr) {
				t.Fatalf("worker B error = %v, want %v", err, bErr)
			}
			env.obs.reset()

			close(releaseA)
			if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
				t.Errorf("stale A (aErr=%v) error = %v, want ErrAlreadyClaimed", aErr, errA)
			}
			active, err := env.store.Get(t.Context(), env.pool, seed.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if active.Status != dlq.StatusPending || active.RedriveAttempts != 2 || active.LastRedriveError != bErr.Error() {
				t.Errorf("stale A corrupted pending row: %+v", active)
			}
			if env.obs.counts() != (obsCounts{}) {
				t.Errorf("stale A emitted observer events: %+v", env.obs.counts())
			}
		}
	})

	t.Run("variant D: operator Resolved after expiry, stale A returns nil", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
		seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})

		enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, nil)
		<-enteredA
		env.clock.Advance(2 * time.Minute)

		if _, err := env.store.Resolve(t.Context(), env.pool, seed.ID, dlq.ResolveOptions{Actor: "ops"}); err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		env.obs.reset()

		close(releaseA)
		if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
			t.Errorf("stale A error = %v, want ErrAlreadyClaimed", errA)
		}
		arch, err := env.store.GetArchive(t.Context(), env.pool, seed.ID)
		if err != nil || arch.Outcome != dlq.OutcomeResolved || countRows(t, t.Context(), env.pool, env.archiveTable) != 1 {
			t.Errorf("archive corrupted: %+v err=%v", arch, err)
		}
		if env.obs.counts() != (obsCounts{}) {
			t.Errorf("stale A emitted observer events: %+v", env.obs.counts())
		}
	})
}

func startPausedRedriveUUID(env *testEnv, id dlq.Entry, retErr error) (entered, release chan struct{}, done chan error) {
	entered = make(chan struct{})
	release = make(chan struct{})
	done = make(chan error, 1)
	go func() {
		_, err := env.store.Redrive(context.Background(), env.pool, id.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			close(entered)
			<-release
			return retErr
		}))
		done <- err
	}()
	return entered, release, done
}

// RDV-11
func TestRedrive_ErrorSanitization_NullByteAndHuge(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	nastyErr := errors.New("prefix\x00middle" + string([]byte{0xff, 0xfe}) + strings.Repeat("Z", 100*1024))
	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return nastyErr
	})); !errors.Is(err, nastyErr) {
		t.Fatalf("Redrive error = %v, want wrapped nastyErr", err)
	}

	got, err := env.store.Get(ctx, env.pool, seed.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 1 {
		t.Fatalf("row stuck or attempts lost: %+v", got)
	}
	if strings.ContainsRune(got.LastRedriveError, '\x00') {
		t.Error("LastRedriveError still contains null byte")
	}
	if env.obs.counts().redriveFailed != 1 {
		t.Errorf("OnRedriveFailed = %d, want 1", env.obs.counts().redriveFailed)
	}
}

// RDV-12
func TestRedrive_PanicBehavior(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	var panicked any
	func() {
		defer func() { panicked = recover() }()
		_, _ = env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			panic("boom")
		}))
	}()
	if panicked != "boom" {
		t.Fatalf("expected panic %q to propagate, got %v", "boom", panicked)
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Error("panicking redriver must NOT archive entry")
	}
	if env.obs.counts().redriven != 0 {
		t.Error("panicking redriver must NOT emit OnRedriven")
	}

	// Contract: panic propagates; row remains leased until expiry and is recoverable afterwards.
	env.clock.Advance(2 * time.Minute)
	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); err != nil {
		t.Fatalf("recovery redrive after panic failed: %v", err)
	}
}

// RDV-13
func TestRedrive_AlreadyScrubbed_PreservesTimestamp(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s-scrub", Payload: []byte("secret")})
	tScrub := env.clock.Advance(time.Minute)
	if _, err := env.store.ScrubBySubject(ctx, env.pool, "s-scrub"); err != nil {
		t.Fatalf("ScrubBySubject: %v", err)
	}
	env.clock.Advance(5 * time.Minute)

	var seen dlq.Entry
	archived, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(_ context.Context, e dlq.Entry) error {
		seen = e
		return nil
	}), dlq.WithScrubPayload(true))
	if err != nil {
		t.Fatalf("Redrive: %v", err)
	}
	if seen.Payload != nil || seen.PayloadScrubbedAt == nil || !seen.PayloadScrubbedAt.Equal(tScrub) {
		t.Errorf("redriver saw wrong scrubbed state: %+v", seen)
	}
	if archived.Payload != nil || archived.PayloadScrubbedAt == nil || !archived.PayloadScrubbedAt.Equal(tScrub) {
		t.Errorf("archived entry lost scrub timestamp: %+v want %v", archived.PayloadScrubbedAt, tScrub)
	}
}

// RDV-14
func TestRedrive_MissingOrArchived(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	if _, err := env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	env.obs.reset()

	missing := mustUUID(t, "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee")
	for _, id := range []dlq.Entry{{ID: missing}, seed} {
		called := false
		if _, err := env.store.Redrive(ctx, env.pool, id.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			called = true
			return nil
		})); !errors.Is(err, dlq.ErrNotFound) {
			t.Errorf("Redrive(%s) = %v, want ErrNotFound", id.ID, err)
		}
		if called {
			t.Errorf("Redriver invoked for missing/archived entry %s", id.ID)
		}
	}
	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("unexpected observer events: %+v", env.obs.counts())
	}
}

// RTX-01
func TestRedriveTx_HappyPath_AtomicSideEffect(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("tx-payload")})
	env.obs.reset()
	observerPool := newTestPool(t, nil)

	archived, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		if _, execErr := tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload); execErr != nil {
			return execErr
		}
		// Uncommitted side effect & archive must not be visible on another connection.
		if countRows(t, txCtx, observerPool, sideTbl) != 0 || countRows(t, txCtx, observerPool, env.archiveTable) != 0 {
			return errors.New("uncommitted rows visible externally")
		}
		return nil
	}, dlq.WithActor("rtx"), dlq.WithNote("atomic"))
	if err != nil {
		t.Fatalf("RedriveTx: %v", err)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 1 || countRows(t, ctx, env.pool, env.archiveTable) != 1 || countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Error("unexpected final row counts")
	}
	if archived.Outcome != dlq.OutcomeRedriven || archived.RedriveAttempts != 1 || archived.Actor != "rtx" || archived.Note != "atomic" {
		t.Errorf("archived mismatch: %+v", archived)
	}
	if env.obs.counts().redriven != 1 {
		t.Errorf("OnRedriven = %d, want 1", env.obs.counts().redriven)
	}
}

// RTX-02
func TestRedriveTx_ScrubPayload_SuccessVsFailure(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("pii")})

	// Failure rolls back side effect and preserves payload.
	failErr := errors.New("rollback-me")
	_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, _ = tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return failErr
	}, dlq.WithScrubPayload(true))
	if !errors.Is(err, failErr) {
		t.Fatalf("error = %v, want %v", err, failErr)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 0 {
		t.Error("side effect not rolled back")
	}
	active, _ := env.store.Get(ctx, env.pool, seed.ID)
	if string(active.Payload) != "pii" || active.PayloadScrubbedAt != nil {
		t.Errorf("payload corrupted on failed RedriveTx: %+v", active)
	}

	// Success commits side effect and scrubs archived payload.
	archived, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, execErr := tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return execErr
	}, dlq.WithScrubPayload(true))
	if err != nil {
		t.Fatalf("RedriveTx success: %v", err)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 1 || archived.Payload != nil || archived.PayloadScrubbedAt == nil {
		t.Errorf("unexpected success scrub result: %+v", archived)
	}
}

// RTX-03
func TestRedriveTx_Failure_RollsBackSideEffect_PersistsAttempt(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("p")})
	env.obs.reset()

	sentinel := errors.New("tx-biz-error")
	_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		if _, execErr := tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload); execErr != nil {
			return execErr
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want %v", err, sentinel)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 0 || countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Error("side effect or archive leaked on failure")
	}
	got, _ := env.store.Get(ctx, env.pool, seed.ID)
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 1 || got.LastRedriveError != sentinel.Error() {
		t.Errorf("attempt not persisted: %+v", got)
	}
	c := env.obs.counts()
	if c.redriven != 0 || c.redriveFailed != 1 {
		t.Errorf("observer counts = %+v, want redriven=0 failed=1", c)
	}
}

// RTX-04
func TestRedriveTx_Failure_CanceledCallerCtx(t *testing.T) {
	env := setupIsolatedEnv(t)
	sideTbl := createSideEffectsTable(t, t.Context(), env)

	seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	ctx, cancel := context.WithCancel(t.Context())
	wantErr := errors.New("canceled-rtx")
	_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, _ = tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		cancel()
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if countRows(t, t.Context(), env.pool, sideTbl) != 0 {
		t.Error("side effect not rolled back")
	}
	got, _ := env.store.Get(t.Context(), env.pool, seed.ID)
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 1 || got.LastRedriveError != wantErr.Error() {
		t.Errorf("attempt not persisted after canceled ctx: %+v", got)
	}
	if env.obs.counts().redriveFailed != 1 {
		t.Errorf("OnRedriveFailed = %d, want 1", env.obs.counts().redriveFailed)
	}
}

// RTX-05
func TestRedriveTx_AbortedPGTx_HandledCleanly(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	t.Run("returns 25P02/division error", func(t *testing.T) {
		seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
		env.obs.reset()

		_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, _ dlq.Entry) error {
			var n int
			return tx.QueryRow(txCtx, "SELECT 1/0").Scan(&n)
		})
		if err == nil {
			t.Fatal("expected error from SELECT 1/0")
		}
		got, _ := env.store.Get(ctx, env.pool, seed.ID)
		if got.Status != dlq.StatusPending || got.RedriveAttempts != 1 || got.LastRedriveError == "" {
			t.Errorf("failed attempt not persisted after aborted tx: %+v", got)
		}
		if env.obs.counts().redriveFailed != 1 || env.obs.counts().redriven != 0 {
			t.Errorf("observer counts = %+v", env.obs.counts())
		}
	})

	t.Run("swallows SELECT 1/0 error and returns nil", func(t *testing.T) {
		seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
		env.obs.reset()

		_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
			_, _ = tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
			var n int
			_ = tx.QueryRow(txCtx, "SELECT 1/0").Scan(&n) // intentionally ignored
			return nil
		})
		if err == nil {
			t.Fatal("expected archive/commit error on aborted tx")
		}
		if countRows(t, ctx, env.pool, sideTbl) != 0 || countRows(t, ctx, env.pool, env.archiveTable) != 0 {
			t.Error("aborted tx leaked rows")
		}
		if env.obs.counts().redriven != 0 {
			t.Error("OnRedriven must NOT fire on aborted tx")
		}
	})
}

// RTX-06
func TestRedriveTx_ConcurrentRace_SingleWinner(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("once")})
	env.obs.reset()

	const workers = 20
	start := make(chan struct{})
	var winners, calls atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
				calls.Add(1)
				_, execErr := tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
				return execErr
			})
			if err == nil {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 || calls.Load() != 1 || countRows(t, ctx, env.pool, sideTbl) != 1 || countRows(t, ctx, env.pool, env.archiveTable) != 1 {
		t.Fatalf("race broken: winners=%d calls=%d side=%d arch=%d", winners.Load(), calls.Load(), countRows(t, ctx, env.pool, sideTbl), countRows(t, ctx, env.pool, env.archiveTable))
	}
	if env.obs.counts().redriven != 1 {
		t.Errorf("OnRedriven = %d, want 1", env.obs.counts().redriven)
	}
}

// RTX-07
func TestRedriveTx_MixedRaces(t *testing.T) {
	ctx := t.Context()
	races := []string{"redrive_vs_redrivetx", "redrivetx_vs_resolve", "redrivetx_vs_discard"}

	for _, name := range races {
		t.Run(name, func(t *testing.T) {
			env := setupIsolatedEnv(t)
			seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
			start := make(chan struct{})
			var wins atomic.Int64
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				<-start
				_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
					return nil
				})
				if err == nil {
					wins.Add(1)
				}
			}()
			go func() {
				defer wg.Done()
				<-start
				var err error
				switch name {
				case "redrive_vs_redrivetx":
					_, err = env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }))
				case "redrivetx_vs_resolve":
					_, err = env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{Actor: "ops"})
				case "redrivetx_vs_discard":
					_, err = env.store.Discard(ctx, env.pool, seed.ID, dlq.DiscardOptions{Actor: "ops"})
				}
				if err == nil {
					wins.Add(1)
				}
			}()
			close(start)
			wg.Wait()

			if wins.Load() != 1 || countRows(t, ctx, env.pool, env.archiveTable) != 1 {
				t.Errorf("%s: wins=%d archive=%d, want 1 each", name, wins.Load(), countRows(t, ctx, env.pool, env.archiveTable))
			}
		})
	}
}

// RTX-08
func TestRedriveTx_ActiveAndExpiredLease(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("lease")})
	enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, nil)
	<-enteredA

	// (a) Before expiry: ErrAlreadyClaimed.
	called := false
	if _, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
		called = true
		return nil
	}); !errors.Is(err, dlq.ErrAlreadyClaimed) || called {
		t.Errorf("active lease error=%v called=%v, want ErrAlreadyClaimed/false", err, called)
	}

	// (b) After expiry: RedriveTx takes over and archives; also test failure on expired lease first!
	env.clock.Advance(2 * time.Minute)
	txFailErr := errors.New("expired-takeover-fail")
	if _, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
		return txFailErr
	}); !errors.Is(err, txFailErr) {
		t.Fatalf("expired takeover fail error = %v, want %v", err, txFailErr)
	}
	afterFail, _ := env.store.Get(ctx, env.pool, seed.ID)
	if afterFail.Status != dlq.StatusPending || afterFail.RedriveAttempts != 2 || afterFail.LastRedriveError != txFailErr.Error() {
		t.Errorf("expired lease RedriveTx failure did not persist attempt/release lease: %+v", afterFail)
	}

	archived, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, execErr := tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return execErr
	})
	if err != nil {
		t.Fatalf("RedriveTx retry after expired takeover: %v", err)
	}
	if archived.RedriveAttempts != 3 || countRows(t, ctx, env.pool, sideTbl) != 1 {
		t.Errorf("unexpected archived=%+v sideRows=%d", archived, countRows(t, ctx, env.pool, sideTbl))
	}

	close(releaseA)
	if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
		t.Errorf("stale worker A error = %v, want ErrAlreadyClaimed", errA)
	}
}

// RTX-09
func TestRedriveTx_NullByteError_AndMissingID(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	nastyErr := errors.New("bad\x00utf8" + string([]byte{0xff, 0xfe}))
	_, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, _ = tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return nastyErr
	})
	if !errors.Is(err, nastyErr) {
		t.Fatalf("error = %v, want wrapped nastyErr", err)
	}
	got, _ := env.store.Get(ctx, env.pool, seed.ID)
	if got.RedriveAttempts != 1 || strings.ContainsRune(got.LastRedriveError, '\x00') || countRows(t, ctx, env.pool, sideTbl) != 0 {
		t.Errorf("unexpected state after null-byte error: %+v", got)
	}
	if env.obs.counts().redriveFailed != 1 {
		t.Errorf("OnRedriveFailed = %d, want 1", env.obs.counts().redriveFailed)
	}

	missing := mustUUID(t, "dddddddd-dddd-4ddd-8ddd-dddddddddddd")
	called := false
	if _, err := env.store.RedriveTx(ctx, env.pool, missing, func(context.Context, pgx.Tx, dlq.Entry) error {
		called = true
		return nil
	}); !errors.Is(err, dlq.ErrNotFound) || called {
		t.Errorf("missing RedriveTx err=%v called=%v", err, called)
	}
}

// RTX-10
func TestRedriveTx_Panic_RollsBackSideEffect(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	sideTbl := createSideEffectsTable(t, ctx, env)

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	var panicked any
	func() {
		defer func() { panicked = recover() }()
		_, _ = env.store.RedriveTx(ctx, env.pool, seed.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
			_, _ = tx.Exec(txCtx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
			panic("rtx-boom")
		})
	}()
	if panicked != "rtx-boom" {
		t.Fatalf("expected panic to propagate, got %v", panicked)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 0 || countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Error("panic committed side effect or archive row")
	}
	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("unexpected observer events on panic: %+v", env.obs.counts())
	}
}

// RTX-11
func TestRedriveTx_TxBeginnerError(t *testing.T) {
	env := setupIsolatedEnv(t)
	seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	closedPool := newTestPool(t, nil)
	closedPool.Close()

	called := false
	if _, err := env.store.RedriveTx(t.Context(), closedPool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
		called = true
		return nil
	}); err == nil || called {
		t.Errorf("closed pool RedriveTx err=%v called=%v", err, called)
	}
	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("unexpected observer events: %+v", env.obs.counts())
	}
}

// RSD-01
func TestResolve_And_Discard_HappyPath(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	bin1 := []byte{0x00, 0xaa}
	bin2 := []byte{0xbb, 0xff}
	e1, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: bin1, Metadata: json.RawMessage(`{"a":1}`)})
	e2, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: bin2, Metadata: json.RawMessage(`{"b":2}`)})
	env.obs.reset()
	tNow := env.clock.Advance(time.Minute)

	r, err := env.store.Resolve(ctx, env.pool, e1.ID, dlq.ResolveOptions{Actor: "op1", Note: "resolved-note"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	d, err := env.store.Discard(ctx, env.pool, e2.ID, dlq.DiscardOptions{Actor: "op2", Note: "discard-note"})
	if err != nil {
		t.Fatalf("Discard: %v", err)
	}

	if r.Outcome != dlq.OutcomeResolved || r.Actor != "op1" || r.Note != "resolved-note" || !r.ArchivedAt.Equal(tNow) || !bytes.Equal(r.Payload, bin1) {
		t.Errorf("resolved mismatch: %+v", r)
	}
	if d.Outcome != dlq.OutcomeDiscarded || d.Actor != "op2" || d.Note != "discard-note" || !d.ArchivedAt.Equal(tNow) || !bytes.Equal(d.Payload, bin2) {
		t.Errorf("discarded mismatch: %+v", d)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Error("entries not removed")
	}
	c := env.obs.counts()
	if c.resolved != 1 || c.discarded != 1 {
		t.Errorf("observer counts = %+v, want resolved=1 discarded=1", c)
	}
}

// RSD-02
func TestResolve_And_Discard_ScrubPayload(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	e1, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("s1")})
	e2, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte("s2")})
	e3, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "pre-scrub", Payload: []byte("s3")})

	tPre := env.clock.Advance(time.Minute)
	if _, err := env.store.ScrubBySubject(ctx, env.pool, "pre-scrub"); err != nil {
		t.Fatalf("ScrubBySubject: %v", err)
	}

	tArch := env.clock.Advance(5 * time.Minute)
	r1, err := env.store.Resolve(ctx, env.pool, e1.ID, dlq.ResolveOptions{ScrubPayload: true})
	if err != nil {
		t.Fatalf("Resolve e1: %v", err)
	}
	d2, err := env.store.Discard(ctx, env.pool, e2.ID, dlq.DiscardOptions{ScrubPayload: true})
	if err != nil {
		t.Fatalf("Discard e2: %v", err)
	}
	r3, err := env.store.Resolve(ctx, env.pool, e3.ID, dlq.ResolveOptions{ScrubPayload: true})
	if err != nil {
		t.Fatalf("Resolve e3: %v", err)
	}

	if r1.Payload != nil || r1.PayloadScrubbedAt == nil || !r1.PayloadScrubbedAt.Equal(tArch) {
		t.Errorf("r1 scrub mismatch: %+v", r1)
	}
	if d2.Payload != nil || d2.PayloadScrubbedAt == nil || !d2.PayloadScrubbedAt.Equal(tArch) {
		t.Errorf("d2 scrub mismatch: %+v", d2)
	}
	if r3.Payload != nil || r3.PayloadScrubbedAt == nil || !r3.PayloadScrubbedAt.Equal(tPre) {
		t.Errorf("r3 overwrote earlier scrub timestamp: got %v want %v", r3.PayloadScrubbedAt, tPre)
	}
}

// RSD-03
func TestResolve_And_Discard_ActiveVsExpiredLease(t *testing.T) {
	ctx := t.Context()

	t.Run("resolve", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithLeaseDuration(5*time.Minute))
		seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
		enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, nil)
		<-enteredA
		env.obs.reset()

		env.clock.Advance(time.Minute)
		if _, err := env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{}); !errors.Is(err, dlq.ErrAlreadyClaimed) {
			t.Errorf("Resolve during active lease = %v, want ErrAlreadyClaimed", err)
		}
		if env.obs.counts() != (obsCounts{}) {
			t.Error("false observer event")
		}

		env.clock.Advance(4*time.Minute + time.Second)
		r, err := env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{Actor: "ops"})
		if err != nil || r.RedriveAttempts != 1 || r.Outcome != dlq.OutcomeResolved {
			t.Fatalf("Resolve after lease expiry: %+v err=%v", r, err)
		}
		close(releaseA)
		if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
			t.Errorf("stale A error = %v, want ErrAlreadyClaimed", errA)
		}
	})

	t.Run("discard", func(t *testing.T) {
		env := setupIsolatedEnv(t, postgres.WithLeaseDuration(5*time.Minute))
		seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
		enteredA, releaseA, doneA := startPausedRedriveUUID(env, seed, nil)
		<-enteredA
		env.obs.reset()

		env.clock.Advance(time.Minute)
		if _, err := env.store.Discard(ctx, env.pool, seed.ID, dlq.DiscardOptions{}); !errors.Is(err, dlq.ErrAlreadyClaimed) {
			t.Errorf("Discard during active lease = %v, want ErrAlreadyClaimed", err)
		}

		env.clock.Advance(4*time.Minute + time.Second)
		d, err := env.store.Discard(ctx, env.pool, seed.ID, dlq.DiscardOptions{Actor: "ops"})
		if err != nil || d.RedriveAttempts != 1 || d.Outcome != dlq.OutcomeDiscarded {
			t.Fatalf("Discard after lease expiry: %+v err=%v", d, err)
		}
		close(releaseA)
		if errA := <-doneA; !errors.Is(errA, dlq.ErrAlreadyClaimed) {
			t.Errorf("stale A error = %v, want ErrAlreadyClaimed", errA)
		}
	})
}

// RSD-04
func TestResolve_And_Discard_NotFoundAndConcurrentRace(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	missing := mustUUID(t, "cccccccc-cccc-4ccc-8ccc-cccccccccccc")
	if _, err := env.store.Resolve(ctx, env.pool, missing, dlq.ResolveOptions{}); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Resolve(missing) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.Discard(ctx, env.pool, missing, dlq.DiscardOptions{}); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Discard(missing) = %v, want ErrNotFound", err)
	}

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	start := make(chan struct{})
	var wins, notFound atomic.Int64
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			var err error
			if idx < 10 {
				_, err = env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{Actor: "r"})
			} else {
				_, err = env.store.Discard(ctx, env.pool, seed.ID, dlq.DiscardOptions{Actor: "d"})
			}
			if err == nil {
				wins.Add(1)
			} else if errors.Is(err, dlq.ErrNotFound) {
				notFound.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if wins.Load() != 1 || notFound.Load() != 19 || countRows(t, ctx, env.pool, env.archiveTable) != 1 {
		t.Errorf("race mismatch: wins=%d notFound=%d archive=%d", wins.Load(), notFound.Load(), countRows(t, ctx, env.pool, env.archiveTable))
	}
	c := env.obs.counts()
	if c.resolved+c.discarded != 1 {
		t.Errorf("expected strictly 1 observer callback, got %+v", c)
	}
}

type failCommitTx struct {
	pgx.Tx
	commitErr error
}

func (f failCommitTx) Commit(ctx context.Context) error {
	_ = f.Tx.Rollback(ctx)
	return f.commitErr
}

type failCommitBeginner struct {
	inner     *pgxpool.Pool
	commitErr error
}

func (b failCommitBeginner) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := b.inner.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return failCommitTx{Tx: tx, commitErr: b.commitErr}, nil
}

// RSD-05 (Resolve & Discard accept TxBeginner, not pgx.Tx; verify rollback on commit failure leaves DB & observer clean.)
func TestResolve_And_Discard_CallerTxRollback(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	e1, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "1"})
	e2, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "2"})
	env.obs.reset()

	commitFail := errors.New("simulated commit rollback")
	beginner := failCommitBeginner{inner: env.pool, commitErr: commitFail}

	if _, err := env.store.Resolve(ctx, beginner, e1.ID, dlq.ResolveOptions{Actor: "ops"}); !errors.Is(err, commitFail) {
		t.Fatalf("Resolve commit fail = %v, want %v", err, commitFail)
	}
	if _, err := env.store.Discard(ctx, beginner, e2.ID, dlq.DiscardOptions{Actor: "ops"}); !errors.Is(err, commitFail) {
		t.Fatalf("Discard commit fail = %v, want %v", err, commitFail)
	}

	if countRows(t, ctx, env.pool, env.entriesTable) != 2 || countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Error("entries or archive mutated despite rollback")
	}
	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("false observer events emitted on rolled-back Resolve/Discard: %+v", env.obs.counts())
	}
}
