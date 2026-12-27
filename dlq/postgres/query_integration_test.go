//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"eventsalsa.dev/dlq"
)

// QRY-01
func TestGet_And_GetArchive_StatesAndNotFound(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	pending, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "pending", Payload: []byte("p")})
	if err != nil {
		t.Fatalf("Record pending: %v", err)
	}
	redriving, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "redriving", Payload: []byte("r")})
	if err != nil {
		t.Fatalf("Record redriving: %v", err)
	}
	archRedrivenSeed, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "rdv", Payload: []byte("x")})
	if err != nil {
		t.Fatalf("Record rdv: %v", err)
	}
	archResolvedSeed, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "res", Payload: []byte("y")})
	if err != nil {
		t.Fatalf("Record res: %v", err)
	}
	archDiscardedSeed, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "dis", Payload: []byte("z")})
	if err != nil {
		t.Fatalf("Record dis: %v", err)
	}

	archRedriven, err := env.dlq.Redrive(ctx, env.pool, archRedrivenSeed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }))
	if err != nil {
		t.Fatalf("Redrive: %v", err)
	}
	archResolved, err := env.dlq.Resolve(ctx, env.pool, archResolvedSeed.ID, dlq.ResolveOptions{Actor: "ops", Note: "ok"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	archDiscarded, err := env.dlq.Discard(ctx, env.pool, archDiscardedSeed.ID, dlq.DiscardOptions{Actor: "sec", Note: "scrubbed", ScrubPayload: true})
	if err != nil {
		t.Fatalf("Discard: %v", err)
	}

	// Hold redriving row actively while querying Get.
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, rErr := env.dlq.Redrive(ctx, env.pool, redriving.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			close(entered)
			<-release
			return errors.New("keep active")
		}))
		done <- rErr
	}()
	<-entered

	gotP, err := env.dlq.Get(ctx, env.pool, pending.ID)
	if err != nil || gotP.Status != dlq.StatusPending {
		t.Fatalf("Get(pending): %+v err=%v", gotP, err)
	}
	gotR, err := env.dlq.Get(ctx, env.pool, redriving.ID)
	if err != nil || gotR.Status != dlq.StatusRedriving {
		t.Fatalf("Get(redriving): %+v err=%v", gotR, err)
	}
	close(release)
	<-done

	missing := mustUUID(t, "ffffffff-ffff-4fff-8fff-ffffffffffff")
	if _, err := env.dlq.Get(ctx, env.pool, archRedriven.ID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Get(archived) = %v, want ErrNotFound", err)
	}
	if _, err := env.dlq.Get(ctx, env.pool, missing); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Get(missing) = %v, want ErrNotFound", err)
	}

	gotA1, err := env.dlq.GetArchive(ctx, env.pool, archRedriven.ID)
	if err != nil || gotA1.Outcome != dlq.OutcomeRedriven {
		t.Fatalf("GetArchive(redriven): %+v err=%v", gotA1, err)
	}
	gotA2, err := env.dlq.GetArchive(ctx, env.pool, archResolved.ID)
	if err != nil || gotA2.Outcome != dlq.OutcomeResolved || gotA2.Actor != "ops" {
		t.Fatalf("GetArchive(resolved): %+v err=%v", gotA2, err)
	}
	gotA3, err := env.dlq.GetArchive(ctx, env.pool, archDiscarded.ID)
	if err != nil || gotA3.Outcome != dlq.OutcomeDiscarded || gotA3.Payload != nil || gotA3.PayloadScrubbedAt == nil {
		t.Fatalf("GetArchive(discarded scrubbed): %+v err=%v", gotA3, err)
	}

	if _, err := env.dlq.GetArchive(ctx, env.pool, pending.ID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("GetArchive(pending) = %v, want ErrNotFound", err)
	}
	if _, err := env.dlq.GetArchive(ctx, env.pool, redriving.ID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("GetArchive(redriving) = %v, want ErrNotFound", err)
	}
	if _, err := env.dlq.GetArchive(ctx, env.pool, missing); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("GetArchive(missing) = %v, want ErrNotFound", err)
	}
}

// QRY-02
func TestList_AllFilters_AndCombined(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	t1 := env.clock.Now()
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	const customErrClass dlq.ErrorClass = "schema_mismatch"

	env.clock.Set(t1)
	_, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", ErrorClass: dlq.ErrorClassRetriesExhausted, OriginalID: "o1", SubjectID: "s1"})
	if err != nil {
		t.Fatalf("seed 1: %v", err)
	}
	env.clock.Set(t2)
	e2, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", ErrorClass: customErrClass, OriginalID: "o2", SubjectID: "s2"})
	if err != nil {
		t.Fatalf("seed 2: %v", err)
	}
	env.clock.Set(t3)
	_, err = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q2", ErrorClass: dlq.ErrorClassRetriesExhausted, OriginalID: "o3", SubjectID: "s1"})
	if err != nil {
		t.Fatalf("seed 3: %v", err)
	}

	// Put e2 into redriving state temporarily.
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, rErr := env.dlq.Redrive(ctx, env.pool, e2.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			close(entered)
			<-release
			return errors.New("stop")
		}))
		done <- rErr
	}()
	<-entered
	defer func() {
		close(release)
		<-done
	}()

	checks := []struct {
		name   string
		filter dlq.ListFilter
		want   int
	}{
		{"all", dlq.ListFilter{}, 3},
		{"queue q1", dlq.ListFilter{Queue: "q1"}, 2},
		{"status pending", dlq.ListFilter{Status: dlq.StatusPending}, 2},
		{"status redriving", dlq.ListFilter{Status: dlq.StatusRedriving}, 1},
		{"error class retries_exhausted", dlq.ListFilter{ErrorClass: dlq.ErrorClassRetriesExhausted}, 2},
		{"error class custom schema_mismatch", dlq.ListFilter{ErrorClass: customErrClass}, 1},
		{"original id o2", dlq.ListFilter{OriginalID: "o2"}, 1},
		{"subject s1", dlq.ListFilter{SubjectID: "s1"}, 2},
		{"after t2", dlq.ListFilter{CreatedAfter: &t2}, 2},
		{"before t2", dlq.ListFilter{CreatedBefore: &t2}, 2},
		{"combined AND", dlq.ListFilter{Queue: "q1", Status: dlq.StatusPending, ErrorClass: dlq.ErrorClassRetriesExhausted, SubjectID: "s1", CreatedAfter: &t1, CreatedBefore: &t2}, 1},
		{"no match", dlq.ListFilter{Queue: "q1", SubjectID: "nope"}, 0},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			got, err := env.dlq.List(ctx, env.pool, tc.filter)
			if err != nil {
				t.Fatalf("List(%s) error = %v", tc.name, err)
			}
			if got == nil {
				t.Fatalf("List(%s) returned nil slice, want empty non-nil slice", tc.name)
			}
			if len(got) != tc.want {
				t.Errorf("List(%s) len = %d, want %d", tc.name, len(got), tc.want)
			}
		})
	}

	if _, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Status: "bad"}); !errors.Is(err, dlq.ErrInvalidFilter) {
		t.Errorf("invalid status error = %v, want ErrInvalidFilter", err)
	}
	if _, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{CreatedAfter: &t3, CreatedBefore: &t1}); !errors.Is(err, dlq.ErrInvalidFilter) {
		t.Errorf("reversed time range error = %v, want ErrInvalidFilter", err)
	}
}

// QRY-03
func TestListArchive_AllFilters_AndCombined(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	t1 := env.clock.Now()
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	const customErrClass dlq.ErrorClass = "schema_mismatch"

	env.clock.Set(t1)
	s1, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", ErrorClass: dlq.ErrorClassRetriesExhausted, OriginalID: "o1", SubjectID: "sub1"})
	if _, err := env.dlq.Redrive(ctx, env.pool, s1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithActor("bot")); err != nil {
		t.Fatalf("redrive s1: %v", err)
	}
	env.clock.Set(t2)
	s2, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", ErrorClass: customErrClass, OriginalID: "o2", SubjectID: "sub2"})
	if _, err := env.dlq.Resolve(ctx, env.pool, s2.ID, dlq.ResolveOptions{Actor: "ops"}); err != nil {
		t.Fatalf("resolve s2: %v", err)
	}
	env.clock.Set(t3)
	s3, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q2", ErrorClass: dlq.ErrorClassRetriesExhausted, OriginalID: "o3", SubjectID: "sub1"})
	if _, err := env.dlq.Discard(ctx, env.pool, s3.ID, dlq.DiscardOptions{Actor: "sec", ScrubPayload: true}); err != nil {
		t.Fatalf("discard s3: %v", err)
	}

	checks := []struct {
		name   string
		filter dlq.ArchiveFilter
		want   int
	}{
		{"all", dlq.ArchiveFilter{}, 3},
		{"queue q1", dlq.ArchiveFilter{Queue: "q1"}, 2},
		{"outcome redriven", dlq.ArchiveFilter{Outcome: dlq.OutcomeRedriven}, 1},
		{"outcome resolved", dlq.ArchiveFilter{Outcome: dlq.OutcomeResolved}, 1},
		{"outcome discarded", dlq.ArchiveFilter{Outcome: dlq.OutcomeDiscarded}, 1},
		{"error class retries_exhausted", dlq.ArchiveFilter{ErrorClass: dlq.ErrorClassRetriesExhausted}, 2},
		{"error class custom schema_mismatch", dlq.ArchiveFilter{ErrorClass: customErrClass}, 1},
		{"original id o2", dlq.ArchiveFilter{OriginalID: "o2"}, 1},
		{"subject sub1", dlq.ArchiveFilter{SubjectID: "sub1"}, 2},
		{"after t2", dlq.ArchiveFilter{ArchivedAfter: &t2}, 2},
		{"before t2", dlq.ArchiveFilter{ArchivedBefore: &t2}, 2},
		{"combined", dlq.ArchiveFilter{Queue: "q1", Outcome: dlq.OutcomeRedriven, ErrorClass: dlq.ErrorClassRetriesExhausted, SubjectID: "sub1", ArchivedAfter: &t1, ArchivedBefore: &t2}, 1},
		{"no match", dlq.ArchiveFilter{Queue: "missing"}, 0},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			got, err := env.dlq.ListArchive(ctx, env.pool, tc.filter)
			if err != nil {
				t.Fatalf("ListArchive(%s): %v", tc.name, err)
			}
			if len(got) != tc.want {
				t.Errorf("ListArchive(%s) len = %d, want %d", tc.name, len(got), tc.want)
			}
		})
	}

	if _, err := env.dlq.ListArchive(ctx, env.pool, dlq.ArchiveFilter{Outcome: "bogus"}); !errors.Is(err, dlq.ErrInvalidOutcome) || !errors.Is(err, dlq.ErrInvalidFilter) {
		t.Errorf("invalid outcome error = %v, want ErrInvalidFilter + ErrInvalidOutcome", err)
	}
}

// QRY-04
func TestList_And_ListArchive_PaginationLimits(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	entries := make([]dlq.NewEntry, 505)
	for i := range entries {
		entries[i] = dlq.NewEntry{Queue: "pg", OriginalID: fmt.Sprintf("e-%d", i)}
	}
	if _, err := env.dlq.RecordBatch(ctx, env.pool, entries); err != nil {
		t.Fatalf("seed 505 entries: %v", err)
	}

	// Copy directly into archive to seed 505 archive rows quickly.
	_, err := env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, source, original_id, parent_id, idempotency_key, subject_id, error_class, error_message, attempts, redrive_attempts, last_redrive_error, payload, payload_scrubbed_at, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT gen_random_uuid(), queue, source, original_id, parent_id, idempotency_key, subject_id, error_class, error_message, attempts, redrive_attempts, last_redrive_error, payload, payload_scrubbed_at, metadata, 'resolved', 'seed', '', created_at, created_at
		FROM %s
	`, env.archiveTable, env.entriesTable))
	if err != nil {
		t.Fatalf("seed 505 archive rows: %v", err)
	}

	for _, tc := range []struct {
		limit  int
		offset int
		want   int
	}{
		{0, 0, 50},
		{1, 0, 1},
		{50, 0, 50},
		{500, 0, 500},
		{50, 500, 5},
		{50, 600, 0},
	} {
		got, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Limit: tc.limit, Offset: tc.offset})
		if err != nil || len(got) != tc.want {
			t.Errorf("List(limit=%d,offset=%d) len=%d err=%v, want %d", tc.limit, tc.offset, len(got), err, tc.want)
		}
		gotA, err := env.dlq.ListArchive(ctx, env.pool, dlq.ArchiveFilter{Limit: tc.limit, Offset: tc.offset})
		if err != nil || len(gotA) != tc.want {
			t.Errorf("ListArchive(limit=%d,offset=%d) len=%d err=%v, want %d", tc.limit, tc.offset, len(gotA), err, tc.want)
		}
	}

	for _, bad := range []dlq.ListFilter{{Limit: -1}, {Limit: 501}, {Offset: -1}} {
		if _, err := env.dlq.List(ctx, env.pool, bad); !errors.Is(err, dlq.ErrInvalidFilter) {
			t.Errorf("List(%+v) = %v, want ErrInvalidFilter", bad, err)
		}
	}
	for _, bad := range []dlq.ArchiveFilter{{Limit: -1}, {Limit: 501}, {Offset: -1}} {
		if _, err := env.dlq.ListArchive(ctx, env.pool, bad); !errors.Is(err, dlq.ErrInvalidFilter) {
			t.Errorf("ListArchive(%+v) = %v, want ErrInvalidFilter", bad, err)
		}
	}
}

// QRY-05
func TestList_And_ListArchive_DeterministicTieBreaker(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	entries := make([]dlq.NewEntry, 100)
	for i := range entries {
		entries[i] = dlq.NewEntry{Queue: "tie", OriginalID: fmt.Sprintf("t-%d", i)}
	}
	if _, err := env.dlq.RecordBatch(ctx, env.pool, entries); err != nil {
		t.Fatalf("seed 100 entries: %v", err)
	}
	_, err := env.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (id, queue, source, original_id, error_class, error_message, attempts, redrive_attempts, metadata, outcome, actor, note, archived_at, original_created_at)
		SELECT id, queue, source, original_id, error_class, error_message, attempts, redrive_attempts, metadata, 'resolved', 'seed', '', created_at, created_at
		FROM %s
	`, env.archiveTable, env.entriesTable))
	if err != nil {
		t.Fatalf("seed 100 archive rows: %v", err)
	}

	seenActive := make(map[string]bool)
	seenArch := make(map[string]bool)
	var page3Active, page3Arch []string

	for page := range 10 {
		offset := page * 10
		act, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Limit: 10, Offset: offset})
		if err != nil || len(act) != 10 {
			t.Fatalf("List page %d: len=%d err=%v", page, len(act), err)
		}
		for _, e := range act {
			k := e.ID.String()
			if seenActive[k] {
				t.Fatalf("duplicate active ID %s on page %d", k, page)
			}
			seenActive[k] = true
			if page == 3 {
				page3Active = append(page3Active, k)
			}
		}

		arch, err := env.dlq.ListArchive(ctx, env.pool, dlq.ArchiveFilter{Limit: 10, Offset: offset})
		if err != nil || len(arch) != 10 {
			t.Fatalf("ListArchive page %d: len=%d err=%v", page, len(arch), err)
		}
		for _, e := range arch {
			k := e.ID.String()
			if seenArch[k] {
				t.Fatalf("duplicate archive ID %s on page %d", k, page)
			}
			seenArch[k] = true
			if page == 3 {
				page3Arch = append(page3Arch, k)
			}
		}
	}
	if len(seenActive) != 100 || len(seenArch) != 100 {
		t.Fatalf("seen counts active=%d arch=%d, want 100 each", len(seenActive), len(seenArch))
	}

	// Re-run page 3 and assert exact order.
	actRepeat, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Limit: 10, Offset: 30})
	if err != nil {
		t.Fatalf("repeat List page 3: %v", err)
	}
	for i, e := range actRepeat {
		if e.ID.String() != page3Active[i] {
			t.Errorf("active page 3 non-deterministic at %d", i)
		}
	}
	archRepeat, err := env.dlq.ListArchive(ctx, env.pool, dlq.ArchiveFilter{Limit: 10, Offset: 30})
	if err != nil {
		t.Fatalf("repeat ListArchive page 3: %v", err)
	}
	for i, e := range archRepeat {
		if e.ID.String() != page3Arch[i] {
			t.Errorf("archive page 3 non-deterministic at %d", i)
		}
	}
}

// QRY-06
func TestList_FilterLiteralEscaping(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	_, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "normal"})
	if err != nil {
		t.Fatalf("seed normal: %v", err)
	}
	_, err = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "a%b_c'd"})
	if err != nil {
		t.Fatalf("seed literal: %v", err)
	}

	for _, bad := range []string{"' OR '1'='1", "%", "_", "a; DROP TABLE dlq_entries;--"} {
		got, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{SubjectID: bad})
		if err != nil {
			t.Fatalf("List(%q) error = %v", bad, err)
		}
		if len(got) != 0 {
			t.Errorf("List(%q) matched %d rows, want 0", bad, len(got))
		}
	}

	exact, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{SubjectID: "a%b_c'd"})
	if err != nil || len(exact) != 1 {
		t.Fatalf("List(exact literal) len=%d err=%v, want 1", len(exact), err)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 2 {
		t.Error("table damaged by injection filter")
	}
}

// QRY-07
func TestStats_EmptyAndMixedQueues(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	empty, err := env.dlq.Stats(ctx, env.pool)
	if err != nil {
		t.Fatalf("Stats(empty): %v", err)
	}
	if empty.TotalPending != 0 || empty.TotalRedriving != 0 || len(empty.Queues) != 0 {
		t.Fatalf("Stats(empty) = %+v", empty)
	}

	t0 := env.clock.Now()
	t1 := t0.Add(time.Minute)
	t2 := t0.Add(2 * time.Minute)
	t3 := t0.Add(3 * time.Minute)

	env.clock.Set(t0)
	aRedriving, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "A"})
	bRedriving1, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "B"})
	bRedriving2, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "B"})
	env.clock.Set(t1)
	aPending1, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "A"})
	env.clock.Set(t2)
	_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "A"})
	env.clock.Set(t3)
	_, _ = env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "C"})

	// Seed archived rows that must be excluded from Stats.
	for i := range 10 {
		arch, _ := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "A", OriginalID: fmt.Sprintf("arch-%d", i)})
		if _, err := env.dlq.Discard(ctx, env.pool, arch.ID, dlq.DiscardOptions{}); err != nil {
			t.Fatalf("discard seed: %v", err)
		}
	}

	// Mark redriving rows directly under active lease.
	leasedUntil := t3.Add(time.Hour)
	_, err = env.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET status = 'redriving', leased_until = $1 WHERE id = ANY($2::uuid[])`, env.entriesTable),
		leasedUntil, []string{aRedriving.ID.String(), bRedriving1.ID.String(), bRedriving2.ID.String()})
	if err != nil {
		t.Fatalf("mark redriving: %v", err)
	}

	stats, err := env.dlq.Stats(ctx, env.pool)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.TotalPending != 3 || stats.TotalRedriving != 3 || len(stats.Queues) != 3 {
		t.Fatalf("totals mismatch: %+v", stats)
	}

	byQ := make(map[string]dlq.QueueStats)
	for _, qs := range stats.Queues {
		byQ[qs.Queue] = qs
	}
	qa := byQ["A"]
	if qa.Pending != 2 || qa.Redriving != 1 || qa.OldestPendingAt == nil || !qa.OldestPendingAt.Equal(t1) {
		t.Errorf("Queue A stats = %+v, want pending=2 redriving=1 oldest=%v", qa, t1)
	}
	qb := byQ["B"]
	if qb.Pending != 0 || qb.Redriving != 2 || qb.OldestPendingAt != nil {
		t.Errorf("Queue B stats = %+v, want pending=0 redriving=2 oldest=nil", qb)
	}
	qc := byQ["C"]
	if qc.Pending != 1 || qc.Redriving != 0 || qc.OldestPendingAt == nil || !qc.OldestPendingAt.Equal(t3) {
		t.Errorf("Queue C stats = %+v, want pending=1 redriving=0 oldest=%v", qc, t3)
	}

	// Archive t1 from Queue A and confirm oldestPending advances to t2.
	if _, err := env.dlq.Resolve(ctx, env.pool, aPending1.ID, dlq.ResolveOptions{}); err != nil {
		t.Fatalf("resolve aPending1: %v", err)
	}
	stats2, err := env.dlq.Stats(ctx, env.pool)
	if err != nil {
		t.Fatalf("Stats after resolve: %v", err)
	}
	for _, qs := range stats2.Queues {
		if qs.Queue == "A" {
			if qs.OldestPendingAt == nil || !qs.OldestPendingAt.Equal(t2) {
				t.Errorf("Queue A oldestPending = %v, want %v", qs.OldestPendingAt, t2)
			}
		}
	}
}
