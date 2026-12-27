//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/migrations"
	"eventsalsa.dev/dlq/postgres"
)

func defaultNonePartition() migrations.PartitionConfig {
	return migrations.PartitionConfig{
		Strategy: migrations.PartitionStrategyNone,
	}
}

func nativeMonthPartition() migrations.PartitionConfig {
	return migrations.PartitionConfig{
		Strategy:          migrations.PartitionStrategyNative,
		Interval:          migrations.PartitionIntervalMonth,
		InitialPartitions: 3,
	}
}

func execModePgBouncer(cfg *pgxpool.Config) {
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
}

// VAR-01
func TestVariant_DefaultUnpartitioned(t *testing.T) {
	env := setupCustomEnv(t, nil, "public", defaultNonePartition())
	runCoreLifecycle(t, env)
}

// VAR-02
func TestVariant_SchemaQualifiedBoundedContext(t *testing.T) {
	env := setupCustomEnv(t, nil, "billing", defaultNonePartition())
	ctx := t.Context()

	var pubEntries, pubArchive bool
	_ = env.pool.QueryRow(ctx, `SELECT to_regclass('public.dlq_entries') IS NOT NULL`).Scan(&pubEntries)
	_ = env.pool.QueryRow(ctx, `SELECT to_regclass('public.dlq_archive') IS NOT NULL`).Scan(&pubArchive)
	if pubEntries || pubArchive {
		t.Fatalf("expected public tables not to exist (entries=%v archive=%v)", pubEntries, pubArchive)
	}

	runCoreLifecycle(t, env)
}

func runNativePartitionedChecks(t *testing.T, env *testEnv) {
	t.Helper()
	ctx := t.Context()

	now := time.Now().UTC()
	m1 := time.Date(now.Year(), now.Month(), 10, 12, 0, 0, 0, time.UTC)
	m2 := m1.AddDate(0, 1, 0)
	farFuture := m1.AddDate(3, 0, 0) // lands in DEFAULT partition
	farPast := m1.AddDate(-3, 0, 0)  // also lands in DEFAULT partition

	times := []time.Time{m1, m2, farFuture, farPast}
	archivedIDs := make([]uuid.UUID, len(times))
	for i, ts := range times {
		env.clock.Set(ts)
		rec, err := env.store.Record(ctx, env.pool, dlq.NewEntry{
			Queue:      "part-q",
			OriginalID: fmt.Sprintf("part-%d", i),
			SubjectID:  "part-subj",
			Payload:    []byte(fmt.Sprintf("secret-%d", i)),
		})
		if err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
		arch, err := env.store.Resolve(ctx, env.pool, rec.ID, dlq.ResolveOptions{Actor: "ops"})
		if err != nil {
			t.Fatalf("Resolve %d: %v", i, err)
		}
		archivedIDs[i] = arch.ID
	}

	// Verify rows landed in at least 3 distinct child partitions including DEFAULT.
	parts := make(map[string]int)
	for _, id := range archivedIDs {
		var rel string
		if err := env.pool.QueryRow(ctx, fmt.Sprintf("SELECT tableoid::regclass::text FROM %s WHERE id = $1", env.archiveTable), id.String()).Scan(&rel); err != nil {
			t.Fatalf("query tableoid for %s: %v", id, err)
		}
		parts[rel]++
	}
	if len(parts) < 3 {
		t.Fatalf("expected rows across >=3 partitions (2 dated + DEFAULT), got %v", parts)
	}
	hasDefault := false
	for rel := range parts {
		if len(rel) >= 8 && rel[len(rel)-8:] == "_default" {
			hasDefault = true
		}
	}
	if !hasDefault {
		t.Errorf("expected far-future/past rows in DEFAULT partition, got %v", parts)
	}

	// Cross-partition GetArchive & ListArchive.
	for _, id := range archivedIDs {
		if _, err := env.store.GetArchive(ctx, env.pool, id); err != nil {
			t.Errorf("GetArchive(%s): %v", id, err)
		}
	}
	listed, err := env.store.ListArchive(ctx, env.pool, dlq.ArchiveFilter{Queue: "part-q"})
	if err != nil || len(listed) != 4 {
		t.Fatalf("ListArchive across partitions: len=%d err=%v", len(listed), err)
	}

	// ScrubBySubject across ALL dated partitions + DEFAULT.
	scrubRes, err := env.store.ScrubBySubject(ctx, env.pool, "part-subj")
	if err != nil || scrubRes.ArchiveScrubbed != 4 {
		t.Fatalf("ScrubBySubject across partitions: %+v err=%v", scrubRes, err)
	}

	// PurgeArchive deletes farPast (DEFAULT) + m1, leaves m2 + farFuture (DEFAULT).
	cutoff := m1.AddDate(0, 0, 15)
	purged, err := env.store.PurgeArchive(ctx, env.pool, cutoff, 10)
	if err != nil || purged != 2 {
		t.Fatalf("PurgeArchive across partitions: purged=%d err=%v, want 2", purged, err)
	}
	if countRows(t, ctx, env.pool, env.archiveTable) != 2 {
		t.Errorf("remaining rows = %d, want 2", countRows(t, ctx, env.pool, env.archiveTable))
	}
}

// VAR-03
func TestVariant_NativePartitionedArchive(t *testing.T) {
	env := setupCustomEnv(t, nil, "native_var", nativeMonthPartition())
	runNativePartitionedChecks(t, env)
}

// VAR-04
func TestVariant_PgBouncer_QueryExecModeExec(t *testing.T) {
	env := setupCustomEnv(t, execModePgBouncer, "pgb_var", defaultNonePartition())
	runCoreLifecycle(t, env)

	// Extra 500-entry batch + microsecond TIMESTAMPTZ + binary payload + empty {} JSONB under QueryExecModeExec.
	ctx := t.Context()
	microTS := time.Date(2026, 12, 27, 12, 34, 56, 123456000, time.UTC)
	env.clock.Set(microTS)

	batch := make([]dlq.NewEntry, 500)
	for i := range batch {
		batch[i] = dlq.NewEntry{
			Queue:      "pgb-bulk",
			OriginalID: fmt.Sprintf("p-%d", i),
			Payload:    []byte{0x00, 0xff, byte(i)},
			Metadata:   json.RawMessage(fmt.Sprintf(`{"i":%d,"u":"é€🔑"}`, i)),
		}
	}
	res, err := env.store.RecordBatch(ctx, env.pool, batch)
	if err != nil || len(res) != 500 {
		t.Fatalf("QueryExecModeExec RecordBatch(500): len=%d err=%v", len(res), err)
	}
	got, err := env.store.Get(ctx, env.pool, res[42].ID)
	if err != nil {
		t.Fatalf("Get under QueryExecModeExec: %v", err)
	}
	if !got.CreatedAt.Equal(microTS) {
		t.Errorf("microsecond timestamp lost: got %v want %v", got.CreatedAt, microTS)
	}
	if !bytes.Equal(got.Payload, []byte{0x00, 0xff, 42}) {
		t.Errorf("binary payload mismatch under QueryExecModeExec: %x", got.Payload)
	}
}

// VAR-05
func TestVariant_Combined_SchemaNativePgBouncer(t *testing.T) {
	env := setupCustomEnv(t, execModePgBouncer, "billing_v2", nativeMonthPartition())
	runCoreLifecycle(t, env)
	// Clean archive before partition distribution checks.
	if _, err := env.pool.Exec(t.Context(), "TRUNCATE "+env.entriesTable+", "+env.archiveTable); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	runNativePartitionedChecks(t, env)
}

// OBS-01
func TestObserver_AllSevenCallbacks_FieldsAndCounts(t *testing.T) {
	env := setupIsolatedEnv(t)
	s1 := &spyObserver{}
	s2 := &spyObserver{}
	multi, err := dlq.MultiObserver(s1, s2)
	if err != nil {
		t.Fatalf("MultiObserver: %v", err)
	}
	store, err := postgres.NewStore(postgres.NewConfig(
		postgres.WithEntriesTable(env.entriesTable),
		postgres.WithArchiveTable(env.archiveTable),
		postgres.WithClock(env.clock.Now),
		postgres.WithIDGen(env.idGen.Next),
		postgres.WithObserver(multi),
	))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	ctx := t.Context()

	e1, _ := store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "subj", Payload: []byte("1")})
	batch, _ := store.RecordBatch(ctx, env.pool, []dlq.NewEntry{
		{Queue: "q", SubjectID: "subj", Payload: []byte("2")},
		{Queue: "q", SubjectID: "subj", Payload: []byte("3")},
		{Queue: "q", SubjectID: "subj", Payload: []byte("4")},
	})

	_, _ = store.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return errors.New("f1") }), dlq.WithActor("a1"))
	_, _ = store.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithActor("a2"))

	_, _ = store.RedriveTx(ctx, env.pool, batch[0].ID, func(context.Context, pgx.Tx, dlq.Entry) error { return errors.New("f2") }, dlq.WithActor("a3"))
	_, _ = store.RedriveTx(ctx, env.pool, batch[0].ID, func(context.Context, pgx.Tx, dlq.Entry) error { return nil }, dlq.WithActor("a4"))

	_, _ = store.Resolve(ctx, env.pool, batch[1].ID, dlq.ResolveOptions{Actor: "op-res"})
	_, _ = store.Discard(ctx, env.pool, batch[2].ID, dlq.DiscardOptions{Actor: "op-dis"})
	_, _ = store.ScrubBySubject(ctx, env.pool, "subj")
	_, _ = store.PurgeArchive(ctx, env.pool, env.clock.Now().Add(time.Hour), 10)

	want := obsCounts{enqueued: 4, redriven: 2, redriveFailed: 2, resolved: 1, discarded: 1, scrubbed: 1, purged: 1}
	for name, spy := range map[string]*spyObserver{"s1": s1, "s2": s2} {
		if got := spy.counts(); got != want {
			t.Errorf("%s counts = %+v, want %+v", name, got, want)
		}
	}
	if s1.redriven[0].Actor != "a2" || s1.resolved[0].Outcome != dlq.OutcomeResolved || s1.discarded[0].Outcome != dlq.OutcomeDiscarded || s1.purged[0].Purged != 4 {
		t.Errorf("observer event fields mismatch: redriven=%+v resolved=%+v discarded=%+v purged=%+v", s1.redriven, s1.resolved, s1.discarded, s1.purged)
	}
}

// OBS-02
func TestObserver_PostCommitOnly_NoFalseEvents(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute), postgres.WithFinalizeTimeout(200*time.Millisecond))
	ctx := t.Context()

	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", IdempotencyKey: "dup-k", SubjectID: "s"})
	env.obs.reset()

	// (a) Duplicate Record.
	_, _ = env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", IdempotencyKey: "dup-k"})
	// (b) Failing RecordBatch.
	_, _ = env.store.RecordBatch(ctx, env.pool, []dlq.NewEntry{{Queue: "q"}, {Queue: ""}})
	// (c) Redrive losing claim race + (d) stale fencing.
	entered, release, done := startPausedRedriveUUID(env, seed, nil)
	<-entered
	_, _ = env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }))
	// (g) Resolve/Discard during active lease & missing ID.
	_, _ = env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{})
	_, _ = env.store.Discard(ctx, env.pool, mustUUID(t, "11111111-1111-4111-8111-111111111111"), dlq.DiscardOptions{})
	// (h) PurgeArchive invalid limit.
	_, _ = env.store.PurgeArchive(ctx, env.pool, env.clock.Now(), 0)
	// (i) Rolled-back caller tx ops.
	tx, _ := env.pool.Begin(ctx)
	_, _ = env.store.Record(ctx, tx, dlq.NewEntry{Queue: "txq"})
	_, _ = env.store.RecordBatch(ctx, tx, []dlq.NewEntry{{Queue: "txq"}})
	_, _ = env.store.ScrubBySubject(ctx, tx, "s")
	_, _ = env.store.PurgeArchive(ctx, tx, env.clock.Now(), 10)
	_ = tx.Rollback(ctx)

	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("false observer events before stale worker unblock: %+v", env.obs.counts())
	}

	// Expire lease and Resolve so stale worker hits fencing miss (d).
	env.clock.Advance(2 * time.Minute)
	_, _ = env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{})
	env.obs.reset()
	close(release)
	<-done

	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("stale worker emitted false observer event: %+v", env.obs.counts())
	}

	// (f) RedriveTx rollback emits OnRedriveFailed=1 and OnRedriven=0.
	s2, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()
	_, _ = env.store.RedriveTx(ctx, env.pool, s2.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
		return errors.New("tx-fail")
	})
	if c := env.obs.counts(); c.redriven != 0 || c.redriveFailed != 1 {
		t.Errorf("RedriveTx rollback observer counts = %+v, want redriven=0 failed=1", c)
	}
}

// OBS-03
func TestObserver_CanaryZeroPayloadLeak(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	const canary = "CANARY-SSN-9f8a7b6c-DO-NOT-LEAK"

	var errs []error
	e1, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s", Payload: []byte(canary)})
	errs = append(errs, err)
	e2, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s", Payload: []byte(canary)})
	errs = append(errs, err)
	e3, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s", Payload: []byte(canary)})
	errs = append(errs, err)

	_, err = env.store.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return errors.New("generic failure") }))
	errs = append(errs, err)
	_, err = env.store.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }))
	errs = append(errs, err)
	_, err = env.store.RedriveTx(ctx, env.pool, e2.ID, func(context.Context, pgx.Tx, dlq.Entry) error { return nil })
	errs = append(errs, err)
	_, err = env.store.Resolve(ctx, env.pool, e3.ID, dlq.ResolveOptions{Actor: "ops"})
	errs = append(errs, err)
	_, err = env.store.ScrubBySubject(ctx, env.pool, "s")
	errs = append(errs, err)
	_, err = env.store.PurgeArchive(ctx, env.pool, env.clock.Now().Add(time.Hour), 10)
	errs = append(errs, err)

	for _, ev := range env.obs.allEvents() {
		assertNoCanary(t, canary, ev)
	}
	for _, e := range errs {
		assertNoCanary(t, canary, e)
	}
}

// OBS-04
func TestObserver_CalledOutsideDBTransaction(t *testing.T) {
	env := setupCustomEnv(t, func(cfg *pgxpool.Config) {
		cfg.MaxConns = 1
	}, "", defaultNonePartition())
	ctx := t.Context()

	var hookErr error
	env.obs.onAny = func(kind string) {
		if _, err := env.store.Stats(ctx, env.pool); err != nil {
			hookErr = fmt.Errorf("Stats inside %s deadlocked/failed: %w", kind, err)
		}
	}

	e, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s", Payload: []byte("p")})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if _, err := env.store.Redrive(ctx, env.pool, e.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); err != nil {
		t.Fatalf("Redrive: %v", err)
	}
	e2, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s", Payload: []byte("p2")})
	if _, err := env.store.Resolve(ctx, env.pool, e2.ID, dlq.ResolveOptions{}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if _, err := env.store.ScrubBySubject(ctx, env.pool, "s"); err != nil {
		t.Fatalf("ScrubBySubject: %v", err)
	}
	if _, err := env.store.PurgeArchive(ctx, env.pool, env.clock.Now().Add(time.Hour), 10); err != nil {
		t.Fatalf("PurgeArchive: %v", err)
	}
	if hookErr != nil {
		t.Fatal(hookErr)
	}
}

// GRD-01
func TestGuards_NilAndTypedNil_AllMethods(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	env.obs.reset()

	var nilPool *pgxpool.Pool
	var nilTx pgx.Tx
	var nilRedriver dlq.RedriverFunc
	noopRedriver := dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })
	noopTxRedriver := func(context.Context, pgx.Tx, dlq.Entry) error { return nil }

	var nilCtx context.Context
	// (a) nil ctx -> ErrNilContext
	assertErr := func(name string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s error = %v, want %v", name, err, want)
		}
	}

	_, err := env.store.Record(nilCtx, env.pool, dlq.NewEntry{Queue: "q"})
	assertErr("Record nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.RecordBatch(nilCtx, env.pool, []dlq.NewEntry{{Queue: "q"}})
	assertErr("RecordBatch nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.Get(nilCtx, env.pool, seed.ID)
	assertErr("Get nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.GetArchive(nilCtx, env.pool, seed.ID)
	assertErr("GetArchive nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.List(nilCtx, env.pool, dlq.ListFilter{})
	assertErr("List nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.ListArchive(nilCtx, env.pool, dlq.ArchiveFilter{})
	assertErr("ListArchive nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.Stats(nilCtx, env.pool)
	assertErr("Stats nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.Redrive(nilCtx, env.pool, seed.ID, noopRedriver)
	assertErr("Redrive nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.RedriveTx(nilCtx, env.pool, seed.ID, noopTxRedriver)
	assertErr("RedriveTx nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.Resolve(nilCtx, env.pool, seed.ID, dlq.ResolveOptions{})
	assertErr("Resolve nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.Discard(nilCtx, env.pool, seed.ID, dlq.DiscardOptions{})
	assertErr("Discard nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.ScrubBySubject(nilCtx, env.pool, "s")
	assertErr("ScrubBySubject nil ctx", err, dlq.ErrNilContext)
	_, err = env.store.PurgeArchive(nilCtx, env.pool, env.clock.Now(), 10)
	assertErr("PurgeArchive nil ctx", err, dlq.ErrNilContext)

	// (b) & (c) nil and typed-nil DB handles -> ErrNilDB
	for _, tc := range []struct {
		name string
		db   postgres.DBTX
	}{
		{"nil", nil},
		{"typed nil pool", nilPool},
		{"typed nil tx", nilTx},
	} {
		_, err = env.store.Record(ctx, tc.db, dlq.NewEntry{Queue: "q"})
		assertErr("Record "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.RecordBatch(ctx, tc.db, []dlq.NewEntry{{Queue: "q"}})
		assertErr("RecordBatch "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.Get(ctx, tc.db, seed.ID)
		assertErr("Get "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.GetArchive(ctx, tc.db, seed.ID)
		assertErr("GetArchive "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.List(ctx, tc.db, dlq.ListFilter{})
		assertErr("List "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.ListArchive(ctx, tc.db, dlq.ArchiveFilter{})
		assertErr("ListArchive "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.Stats(ctx, tc.db)
		assertErr("Stats "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.ScrubBySubject(ctx, tc.db, "s")
		assertErr("ScrubBySubject "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.PurgeArchive(ctx, tc.db, env.clock.Now(), 10)
		assertErr("PurgeArchive "+tc.name, err, dlq.ErrNilDB)
	}
	for _, tc := range []struct {
		name string
		db   postgres.TxBeginner
	}{
		{"nil", nil},
		{"typed nil pool", nilPool},
	} {
		_, err = env.store.Redrive(ctx, tc.db, seed.ID, noopRedriver)
		assertErr("Redrive "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.RedriveTx(ctx, tc.db, seed.ID, noopTxRedriver)
		assertErr("RedriveTx "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.Resolve(ctx, tc.db, seed.ID, dlq.ResolveOptions{})
		assertErr("Resolve "+tc.name, err, dlq.ErrNilDB)
		_, err = env.store.Discard(ctx, tc.db, seed.ID, dlq.DiscardOptions{})
		assertErr("Discard "+tc.name, err, dlq.ErrNilDB)
	}

	// (d) nil and typed-nil redrivers -> ErrNilRedriver without claiming entry!
	_, err = env.store.Redrive(ctx, env.pool, seed.ID, nil)
	assertErr("Redrive nil redriver", err, dlq.ErrNilRedriver)
	_, err = env.store.Redrive(ctx, env.pool, seed.ID, nilRedriver)
	assertErr("Redrive typed nil redriver", err, dlq.ErrNilRedriver)
	_, err = env.store.RedriveTx(ctx, env.pool, seed.ID, nil)
	assertErr("RedriveTx nil redriver", err, dlq.ErrNilRedriver)

	got, _ := env.store.Get(ctx, env.pool, seed.ID)
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 0 {
		t.Errorf("guard failure claimed entry: %+v", got)
	}
}

// GRD-02
func TestGuards_InvalidOptionsAndZeroUUIDs(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	seed, _ := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})

	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithLeaseDuration(-time.Second)); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("Redrive negative lease = %v, want ErrInvalidOption", err)
	}
	if _, err := env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), nil); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("Redrive nil option = %v, want ErrInvalidOption", err)
	}
	if _, err := env.store.RedriveTx(ctx, env.pool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error { return nil }, dlq.WithLeaseDuration(0)); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("RedriveTx zero lease = %v, want ErrInvalidOption", err)
	}

	got, _ := env.store.Get(ctx, env.pool, seed.ID)
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 0 {
		t.Errorf("invalid option claimed entry: %+v", got)
	}

	// Contract: uuid.Nil() maps cleanly to ErrNotFound (no panic).
	nilID := uuid.Nil()
	if _, err := env.store.Get(ctx, env.pool, nilID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Get(uuid.Nil) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.GetArchive(ctx, env.pool, nilID); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("GetArchive(uuid.Nil) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.Redrive(ctx, env.pool, nilID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Redrive(uuid.Nil) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.RedriveTx(ctx, env.pool, nilID, func(context.Context, pgx.Tx, dlq.Entry) error { return nil }); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("RedriveTx(uuid.Nil) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.Resolve(ctx, env.pool, nilID, dlq.ResolveOptions{}); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Resolve(uuid.Nil) = %v, want ErrNotFound", err)
	}
	if _, err := env.store.Discard(ctx, env.pool, nilID, dlq.DiscardOptions{}); !errors.Is(err, dlq.ErrNotFound) {
		t.Errorf("Discard(uuid.Nil) = %v, want ErrNotFound", err)
	}
}

// GRD-03
func TestGuards_PreCanceledContext(t *testing.T) {
	env := setupIsolatedEnv(t)
	seed, _ := env.store.Record(t.Context(), env.pool, dlq.NewEntry{Queue: "q", SubjectID: "s"})
	env.obs.reset()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	called := false
	assertCanceled := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s error = %v, want context.Canceled", name, err)
		}
	}

	_, err := env.store.Record(ctx, env.pool, dlq.NewEntry{Queue: "q"})
	assertCanceled("Record", err)
	_, err = env.store.RecordBatch(ctx, env.pool, []dlq.NewEntry{{Queue: "q"}})
	assertCanceled("RecordBatch", err)
	_, err = env.store.Get(ctx, env.pool, seed.ID)
	assertCanceled("Get", err)
	_, err = env.store.GetArchive(ctx, env.pool, seed.ID)
	assertCanceled("GetArchive", err)
	_, err = env.store.List(ctx, env.pool, dlq.ListFilter{})
	assertCanceled("List", err)
	_, err = env.store.ListArchive(ctx, env.pool, dlq.ArchiveFilter{})
	assertCanceled("ListArchive", err)
	_, err = env.store.Stats(ctx, env.pool)
	assertCanceled("Stats", err)
	_, err = env.store.Redrive(ctx, env.pool, seed.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		called = true
		return nil
	}))
	assertCanceled("Redrive", err)
	_, err = env.store.RedriveTx(ctx, env.pool, seed.ID, func(context.Context, pgx.Tx, dlq.Entry) error {
		called = true
		return nil
	})
	assertCanceled("RedriveTx", err)
	_, err = env.store.Resolve(ctx, env.pool, seed.ID, dlq.ResolveOptions{})
	assertCanceled("Resolve", err)
	_, err = env.store.Discard(ctx, env.pool, seed.ID, dlq.DiscardOptions{})
	assertCanceled("Discard", err)
	_, err = env.store.ScrubBySubject(ctx, env.pool, "s")
	assertCanceled("ScrubBySubject", err)
	_, err = env.store.PurgeArchive(ctx, env.pool, env.clock.Now(), 10)
	assertCanceled("PurgeArchive", err)

	if called {
		t.Error("Redriver/TxRedriver called under pre-canceled ctx")
	}
	got, _ := env.store.Get(t.Context(), env.pool, seed.ID)
	if got.Status != dlq.StatusPending || got.RedriveAttempts != 0 {
		t.Errorf("pre-canceled ctx mutated entry: %+v", got)
	}
	if env.obs.counts() != (obsCounts{}) {
		t.Errorf("pre-canceled ctx emitted observer events: %+v", env.obs.counts())
	}
}
