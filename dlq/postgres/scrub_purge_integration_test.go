//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/migrations"
	"eventsalsa.dev/dlq/postgres"
)

// SCR-01
func TestScrubBySubject_ActiveAndArchive_AllStates(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	const s1Secret = "SECRET-PII-S1"
	const s2Keep = "KEEP-S2"

	pEntry, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", IdempotencyKey: "k-p", Payload: []byte(s1Secret)})
	rEntry, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", IdempotencyKey: "k-r", Payload: []byte(s1Secret)})
	a1, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte(s1Secret)})
	a2, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte(s1Secret)})
	a3, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte(s1Secret)})

	_, _ = env.dlq.Redrive(ctx, env.pool, a1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithActor("bot"), dlq.WithNote("n1"))
	_, _ = env.dlq.Resolve(ctx, env.pool, a2.ID, dlq.ResolveOptions{Actor: "ops", Note: "n2"})
	_, _ = env.dlq.Discard(ctx, env.pool, a3.ID, dlq.DiscardOptions{Actor: "sec", Note: "n3"})

	s2Entry, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S2", Payload: []byte(s2Keep)})
	nullSubjEntry, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", Payload: []byte(s2Keep)})

	entered, release, done := startPausedRedriveUUID(env, rEntry, errors.New("keep-active"))
	<-entered
	env.obs.reset()

	tScrub := env.clock.Advance(time.Minute)
	res, err := env.dlq.ScrubBySubject(ctx, env.pool, "S1")
	if err != nil {
		t.Fatalf("ScrubBySubject: %v", err)
	}
	close(release)
	<-done

	if res.EntriesScrubbed != 2 || res.ArchiveScrubbed != 3 {
		t.Fatalf("ScrubResult = %+v, want entries=2 archive=3", res)
	}

	for _, id := range []dlq.Entry{pEntry, rEntry} {
		got, _ := env.dlq.Get(ctx, env.pool, id.ID)
		if got.Payload != nil || got.PayloadScrubbedAt == nil || !got.PayloadScrubbedAt.Equal(tScrub) || got.SubjectID != "S1" {
			t.Errorf("active S1 row not scrubbed properly: %+v", got)
		}
	}
	for _, id := range []dlq.Entry{a1, a2, a3} {
		got, _ := env.dlq.GetArchive(ctx, env.pool, id.ID)
		if got.Payload != nil || got.PayloadScrubbedAt == nil || !got.PayloadScrubbedAt.Equal(tScrub) || got.Actor == "" || got.Note == "" || got.SubjectID != "S1" {
			t.Errorf("archive S1 row not scrubbed properly: %+v", got)
		}
	}

	gotS2, _ := env.dlq.Get(ctx, env.pool, s2Entry.ID)
	gotNull, _ := env.dlq.Get(ctx, env.pool, nullSubjEntry.ID)
	if string(gotS2.Payload) != s2Keep || string(gotNull.Payload) != s2Keep {
		t.Error("S2 or NULL subject payload was touched")
	}

	if env.obs.counts().scrubbed != 1 {
		t.Errorf("OnScrubbed = %d, want 1", env.obs.counts().scrubbed)
	}
}

// SCR-02
func TestScrubBySubject_IdempotentAndAlreadyNull(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	t1 := env.clock.Now()
	e1, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte("pii")})
	res1, err := env.dlq.ScrubBySubject(ctx, env.pool, "S1")
	if err != nil || res1.EntriesScrubbed != 1 {
		t.Fatalf("first scrub = %+v err=%v", res1, err)
	}

	env.clock.Advance(10 * time.Minute)
	metaOnly, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: nil})

	res2, err := env.dlq.ScrubBySubject(ctx, env.pool, "S1")
	if err != nil {
		t.Fatalf("second scrub: %v", err)
	}
	if res2.EntriesScrubbed != 0 || res2.ArchiveScrubbed != 0 {
		t.Errorf("second scrub counts = %+v, want 0/0", res2)
	}

	got1, _ := env.dlq.Get(ctx, env.pool, e1.ID)
	if got1.PayloadScrubbedAt == nil || !got1.PayloadScrubbedAt.Equal(t1) {
		t.Errorf("scrubbed timestamp overwritten: got %v want %v", got1.PayloadScrubbedAt, t1)
	}
	gotMeta, _ := env.dlq.Get(ctx, env.pool, metaOnly.ID)
	if gotMeta.PayloadScrubbedAt != nil {
		t.Errorf("metadata-only row falsely stamped: %v", gotMeta.PayloadScrubbedAt)
	}
}

// SCR-03
func TestScrubBySubject_CallerTxRollback(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	eActive, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte("keep-a")})
	eArchSeed, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte("keep-b")})
	_, _ = env.dlq.Resolve(ctx, env.pool, eArchSeed.ID, dlq.ResolveOptions{})
	env.obs.reset()

	tx, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	res, err := env.dlq.ScrubBySubject(ctx, tx, "S1")
	if err != nil || res.EntriesScrubbed != 1 || res.ArchiveScrubbed != 1 {
		t.Fatalf("ScrubBySubject in tx: %+v err=%v", res, err)
	}
	gotInTx, _ := env.dlq.Get(ctx, tx, eActive.ID)
	if gotInTx.Payload != nil {
		t.Error("expected scrubbed inside tx")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	gotA, _ := env.dlq.Get(ctx, env.pool, eActive.ID)
	gotB, _ := env.dlq.GetArchive(ctx, env.pool, eArchSeed.ID)
	if string(gotA.Payload) != "keep-a" || gotA.PayloadScrubbedAt != nil {
		t.Errorf("active payload lost on rollback: %+v", gotA)
	}
	if string(gotB.Payload) != "keep-b" || gotB.PayloadScrubbedAt != nil {
		t.Errorf("archive payload lost on rollback: %+v", gotB)
	}
	if env.obs.counts().scrubbed != 0 {
		t.Errorf("OnScrubbed leaked false event on caller tx rollback: %+v", env.obs.counts())
	}
}

// SCR-04
func TestScrubBySubject_ValidationAndLiteralMatch(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "real-user", Payload: []byte("p")})
	_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "", Payload: []byte("null-subj")})

	for _, invalid := range []string{"", "   \t  "} {
		if _, err := env.dlq.ScrubBySubject(ctx, env.pool, invalid); !errors.Is(err, dlq.ErrInvalidFilter) {
			t.Errorf("ScrubBySubject(%q) = %v, want ErrInvalidFilter", invalid, err)
		}
	}
	for _, literal := range []string{"%", "_", "' OR '1'='1", "no-such-user"} {
		res, err := env.dlq.ScrubBySubject(ctx, env.pool, literal)
		if err != nil {
			t.Fatalf("ScrubBySubject(%q) error = %v", literal, err)
		}
		if res.EntriesScrubbed != 0 || res.ArchiveScrubbed != 0 {
			t.Errorf("ScrubBySubject(%q) falsely scrubbed rows: %+v", literal, res)
		}
	}
}

// SCR-05
func TestScrubBySubject_RaceWithInFlightRedrive(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
	ctx := t.Context()
	const canary = "SECRET-PII-S1"

	seed, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "S1", Payload: []byte(canary)})

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	var seenInMemory string
	go func() {
		_, err := env.dlq.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(_ context.Context, e dlq.Entry) error {
			seenInMemory = string(e.Payload)
			close(entered)
			<-release
			return nil
		}))
		done <- err
	}()
	<-entered
	if seenInMemory != canary {
		t.Fatalf("expected worker A to read %q in memory, got %q", canary, seenInMemory)
	}

	tScrub := env.clock.Advance(10 * time.Second)
	res, err := env.dlq.ScrubBySubject(ctx, env.pool, "S1")
	if err != nil || res.EntriesScrubbed != 1 {
		t.Fatalf("ScrubBySubject during redrive: %+v err=%v", res, err)
	}

	env.clock.Advance(10 * time.Second)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Redrive finalize failed: %v", err)
	}

	arch, err := env.dlq.GetArchive(ctx, env.pool, seed.ID)
	if err != nil {
		t.Fatalf("GetArchive: %v", err)
	}
	if arch.Payload != nil {
		t.Fatalf("GDPR resurrection! archived payload = %q, want nil", arch.Payload)
	}
	if arch.PayloadScrubbedAt == nil || !arch.PayloadScrubbedAt.Equal(tScrub) {
		t.Errorf("PayloadScrubbedAt = %v, want %v", arch.PayloadScrubbedAt, tScrub)
	}

	var leaks int
	err = env.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT (SELECT COUNT(*) FROM %s WHERE payload IS NOT NULL AND position(convert_to($1, 'UTF8') IN payload) > 0)
		     + (SELECT COUNT(*) FROM %s WHERE payload IS NOT NULL AND position(convert_to($1, 'UTF8') IN payload) > 0)
	`, env.entriesTable, env.archiveTable), canary).Scan(&leaks)
	if err != nil || leaks != 0 {
		t.Fatalf("canary scan leaks=%d err=%v", leaks, err)
	}
}

// SCR-06
func TestScrubBySubject_PartialIndexPlan(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	_, err := env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, subject_id, payload, metadata, created_at, updated_at)
		SELECT gen_random_uuid(), 'bulk', 'user-' || g, convert_to('payload-' || g, 'UTF8'), '{}'::jsonb, NOW(), NOW()
		FROM generate_series(1, 5000) AS g
	`, env.entriesTable))
	if err != nil {
		t.Fatalf("seed 5000 entries: %v", err)
	}
	_, err = env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, subject_id, payload, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), 'bulk', 'user-' || g, convert_to('payload-' || g, 'UTF8'), '{}'::jsonb, 'resolved', 'seed', '', NOW(), NOW()
		FROM generate_series(1, 5000) AS g
	`, env.archiveTable))
	if err != nil {
		t.Fatalf("seed 5000 archive rows: %v", err)
	}

	for range 3 {
		_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "bulk", SubjectID: "S1", Payload: []byte("target")})
	}
	_, err = env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, subject_id, payload, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), 'bulk', 'S1', convert_to('target', 'UTF8'), '{}'::jsonb, 'resolved', 'seed', '', NOW(), NOW()
		FROM generate_series(1, 3) AS g
	`, env.archiveTable))
	if err != nil {
		t.Fatalf("seed S1 archive rows: %v", err)
	}

	if _, err := env.pool.Exec(ctx, fmt.Sprintf("ANALYZE %s; ANALYZE %s;", env.entriesTable, env.archiveTable)); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	for _, tc := range []struct {
		table string
		query string
	}{
		{env.entriesTable, fmt.Sprintf("EXPLAIN UPDATE %s SET payload = NULL, payload_scrubbed_at = NOW(), updated_at = NOW() WHERE subject_id = 'S1' AND payload IS NOT NULL", env.entriesTable)},
		{env.archiveTable, fmt.Sprintf("EXPLAIN UPDATE %s SET payload = NULL, payload_scrubbed_at = NOW() WHERE subject_id = 'S1' AND payload IS NOT NULL", env.archiveTable)},
	} {
		rows, err := env.pool.Query(ctx, tc.query)
		if err != nil {
			t.Fatalf("EXPLAIN %s: %v", tc.table, err)
		}
		var plan strings.Builder
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatalf("scan EXPLAIN: %v", err)
			}
			plan.WriteString(line)
			plan.WriteByte('\n')
		}
		rows.Close()

		planText := plan.String()
		if !strings.Contains(planText, "Index") || strings.Contains(planText, "Seq Scan") {
			t.Errorf("expected partial index scan on %s, got plan:\n%s", tc.table, planText)
		}
	}
}

// PRG-01
func TestPurgeArchive_CutoffAndNeverTouchesActive(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	t0 := env.clock.Now()
	cutoff := t0.Add(-30 * 24 * time.Hour)

	// Active entries older than cutoff MUST NOT be touched.
	env.clock.Set(t0.Add(-365 * 24 * time.Hour))
	_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "active-pending"})
	activeRedriving, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "active-redriving"})
	entered, release, done := startPausedRedriveUUID(env, activeRedriving, errors.New("keep"))
	<-entered
	defer func() {
		close(release)
		<-done
	}()

	// Archive rows: old (<cutoff), exact (==cutoff), new (>cutoff).
	env.clock.Set(t0.Add(-100 * 24 * time.Hour))
	oldSeed, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "old"})
	_, _ = env.dlq.Resolve(ctx, env.pool, oldSeed.ID, dlq.ResolveOptions{})

	env.clock.Set(cutoff)
	exactSeed, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "exact"})
	_, _ = env.dlq.Resolve(ctx, env.pool, exactSeed.ID, dlq.ResolveOptions{})

	env.clock.Set(t0.Add(-10 * 24 * time.Hour))
	newSeed, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "new"})
	_, _ = env.dlq.Resolve(ctx, env.pool, newSeed.ID, dlq.ResolveOptions{})

	purged, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 100)
	if err != nil {
		t.Fatalf("PurgeArchive: %v", err)
	}
	if purged != 1 {
		t.Errorf("purged = %d, want 1 (strict < cutoff keeps exact and newer)", purged)
	}
	if _, err := env.dlq.GetArchive(ctx, env.pool, oldSeed.ID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("old row still exists: %v", err)
	}
	if _, err := env.dlq.GetArchive(ctx, env.pool, exactSeed.ID); err != nil {
		t.Errorf("exact cutoff row should be preserved under strict <: %v", err)
	}
	if _, err := env.dlq.GetArchive(ctx, env.pool, newSeed.ID); err != nil {
		t.Errorf("new row missing: %v", err)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 2 {
		t.Error("PurgeArchive touched active entries!")
	}
}

// PRG-02
func TestPurgeArchive_BatchLimit_MultipleBatches(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	t0 := env.clock.Now()
	cutoff := t0.Add(-30 * 24 * time.Hour)
	oldTime := t0.Add(-60 * 24 * time.Hour)
	newTime := t0.Add(-5 * 24 * time.Hour)

	_, err := env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), 'q', '{}'::jsonb, 'resolved', 'seed', '', $1, $1
		FROM generate_series(1, 250)
	`, env.archiveTable), oldTime)
	if err != nil {
		t.Fatalf("seed 250 old archive rows: %v", err)
	}
	_, err = env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), 'q', '{}'::jsonb, 'resolved', 'seed', '', $1, $1
		FROM generate_series(1, 10)
	`, env.archiveTable), newTime)
	if err != nil {
		t.Fatalf("seed 10 new archive rows: %v", err)
	}
	env.obs.reset()

	wantBatches := []int64{100, 100, 50, 0}
	for i, want := range wantBatches {
		got, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 100)
		if err != nil {
			t.Fatalf("batch %d error: %v", i, err)
		}
		if got != want {
			t.Fatalf("batch %d purged=%d, want %d", i, got, want)
		}
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 10 {
		t.Errorf("remaining archive rows = %d, want 10", countRows(t, ctx, env.pool, env.archiveTable))
	}
	var totalObs int64
	env.obs.mu.Lock()
	for _, ev := range env.obs.purged {
		totalObs += ev.Purged
	}
	env.obs.mu.Unlock()
	if totalObs != 250 {
		t.Errorf("OnPurged total = %d, want 250", totalObs)
	}
}

// PRG-03
func TestPurgeArchive_NonPositiveLimitAndEmpty(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	cutoff := env.clock.Now()
	for _, bad := range []int{0, -1, -100} {
		if _, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, bad); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("PurgeArchive(limit=%d) = %v, want ErrInvalidOption", bad, err)
		}
	}
	if env.obs.counts().purged != 0 {
		t.Error("invalid PurgeArchive fired OnPurged")
	}

	got, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 100)
	if err != nil || got != 0 {
		t.Errorf("empty PurgeArchive = (%d, %v), want (0, nil)", got, err)
	}
}

// PRG-04
func TestPurgeArchive_CallerTxRollback_AndConcurrency(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	cutoff := env.clock.Now()
	oldTime := cutoff.Add(-48 * time.Hour)
	_, err := env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), 'q', '{}'::jsonb, 'resolved', 'seed', '', $1, $1
		FROM generate_series(1, 200)
	`, env.archiveTable), oldTime)
	if err != nil {
		t.Fatalf("seed 200 rows: %v", err)
	}
	env.obs.reset()

	// (a) Caller tx rollback restores rows and emits no OnPurged.
	tx, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if n, err := env.dlq.PurgeArchive(ctx, tx, cutoff, 50); err != nil || n != 50 {
		t.Fatalf("PurgeArchive in tx = (%d, %v), want (50, nil)", n, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 200 {
		t.Errorf("rows lost after rollback")
	}
	if env.obs.counts().purged != 0 {
		t.Errorf("OnPurged leaked false event on caller tx rollback: %+v", env.obs.counts())
	}

	// (b) 4 goroutines concurrently purge batches of 50 until 0.
	start := make(chan struct{})
	var totalDeleted atomic.Int64
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				n, pErr := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 50)
				if pErr != nil {
					errs <- pErr
					return
				}
				if n == 0 {
					return
				}
				totalDeleted.Add(n)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent PurgeArchive error: %v", err)
	}
	if totalDeleted.Load() != 200 || countRows(t, ctx, env.pool, env.archiveTable) != 0 {
		t.Errorf("totalDeleted=%d remaining=%d, want 200/0", totalDeleted.Load(), countRows(t, ctx, env.pool, env.archiveTable))
	}
}

// Concurrent PurgeArchive skips locked rows instead of blocking or returning 0.
func TestPurgeArchive_SkipLocked_UnpartitionedAndNative(t *testing.T) {
	variants := []struct {
		name string
		part migrations.PartitionConfig
	}{
		{"unpartitioned", defaultNonePartition()},
		{"native_partitioned", nativeMonthPartition()},
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			env := setupCustomEnv(t, nil, "", v.part)
			ctx := t.Context()

			now := time.Now().UTC().Truncate(time.Second)
			cutoff := now.Add(time.Hour)
			baseTime := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, time.UTC)

			// Seed 4 archive rows with deterministic ordering (oldest 2 will be locked).
			ids := make([]uuid.UUID, 4)
			for i := range ids {
				env.clock.Set(baseTime.Add(time.Duration(i) * time.Minute))
				rec, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: fmt.Sprintf("p-%d", i)})
				if err != nil {
					t.Fatalf("Record %d: %v", i, err)
				}
				arch, err := env.dlq.Resolve(ctx, env.pool, rec.ID, dlq.ResolveOptions{})
				if err != nil {
					t.Fatalf("Resolve %d: %v", i, err)
				}
				ids[i] = arch.ID
			}

			// Hold row locks on the oldest 2 rows in an open transaction.
			tx, err := env.pool.Begin(ctx)
			if err != nil {
				t.Fatalf("Begin locker tx: %v", err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()

			lockSQL := fmt.Sprintf("SELECT id FROM %s WHERE id = ANY($1) FOR UPDATE", env.archiveTable)
			rows, err := tx.Query(ctx, lockSQL, []string{ids[0].String(), ids[1].String()})
			if err != nil {
				t.Fatalf("lock oldest rows: %v", err)
			}
			for rows.Next() {
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				t.Fatalf("rows.Err: %v", err)
			}

			purgeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			purged, err := env.dlq.PurgeArchive(purgeCtx, env.pool, cutoff, 2)
			if err != nil {
				t.Fatalf("PurgeArchive blocked or failed with locked rows: %v", err)
			}
			if purged != 2 {
				t.Fatalf("purged = %d, want 2 (expected SKIP LOCKED to delete unlocked rows)", purged)
			}
		})
	}
}

// Concurrent Redrive and ScrubBySubject on a native partitioned archive never deadlocks or leaks erased payloads.
func TestScrubBySubject_ConcurrentStress_NativePartitioned(t *testing.T) {
	env := setupCustomEnv(t, nil, "", nativeMonthPartition(), postgres.WithLeaseDuration(time.Minute))
	ctx := t.Context()
	const canary = "CANARY-GDPR-STRESS-SECRET"

	now := time.Now().UTC()
	env.clock.Set(time.Date(now.Year(), now.Month(), 15, 12, 0, 0, 0, time.UTC))

	const n = 25
	seeds := make([]dlq.Entry, n)
	for i := range n {
		rec, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
			Queue:      "gdpr",
			OriginalID: fmt.Sprintf("g-%d", i),
			SubjectID:  "gdpr-user",
			Payload:    []byte(canary),
		})
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		seeds[i] = rec
	}

	var wg sync.WaitGroup
	errs := make(chan error, n+5)

	// Start concurrent redrivers.
	for i := range n {
		wg.Add(1)
		go func(id uuid.UUID) {
			defer wg.Done()
			_, err := env.dlq.Redrive(ctx, env.pool, id, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
				time.Sleep(time.Millisecond)
				return nil
			}))
			if err != nil {
				errs <- fmt.Errorf("redrive %s: %w", id, err)
			}
		}(seeds[i].ID)
	}

	// Start concurrent scrubbers.
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if _, err := env.dlq.ScrubBySubject(ctx, env.pool, "gdpr-user"); err != nil {
					errs <- fmt.Errorf("scrub: %w", err)
					return
				}
				time.Sleep(2 * time.Millisecond)
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("stress error: %v", err)
	}

	// Final scrub sweep to guarantee any entry archived after last scrub goroutine is scrubbed too.
	if _, err := env.dlq.ScrubBySubject(ctx, env.pool, "gdpr-user"); err != nil {
		t.Fatalf("final scrub: %v", err)
	}

	var leaks int
	err := env.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT (SELECT COUNT(*) FROM %s WHERE payload IS NOT NULL AND position(convert_to($1, 'UTF8') IN payload) > 0)
		     + (SELECT COUNT(*) FROM %s WHERE payload IS NOT NULL AND position(convert_to($1, 'UTF8') IN payload) > 0)
	`, env.entriesTable, env.archiveTable), canary).Scan(&leaks)
	if err != nil {
		t.Fatalf("canary scan: %v", err)
	}
	if leaks != 0 {
		t.Fatalf("GDPR canary leaked in %d rows", leaks)
	}
}
