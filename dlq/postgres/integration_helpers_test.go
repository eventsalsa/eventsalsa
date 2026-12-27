//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/migrations"
	"eventsalsa.dev/dlq/postgres"
)

var (
	testDBConnStr string
	schemaSeq     atomic.Uint64
)

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("eventsalsa_dlq_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		log.Fatalf("start postgres container: %v", err)
	}

	testDBConnStr, err = pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = pgContainer.Terminate(context.Background())
		log.Fatalf("get connection string: %v", err)
	}

	code := m.Run()

	termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer termCancel()
	if err := pgContainer.Terminate(termCtx); err != nil {
		log.Printf("terminate postgres container: %v", err)
	}
	os.Exit(code)
}

func newTestPool(t *testing.T, mutate func(*pgxpool.Config)) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(testDBConnStr)
	if err != nil {
		t.Fatalf("parse pool config: %v", err)
	}
	if mutate != nil {
		mutate(cfg)
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("pgxpool.NewWithConfig: %v", err)
	}
	if err := pool.Ping(t.Context()); err != nil {
		pool.Close()
		t.Fatalf("ping postgres: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type testEnv struct {
	pool         *pgxpool.Pool
	dlq          *postgres.DLQ
	clock        *fakeClock
	idGen        *seqIDGen
	obs          *spyObserver
	schema       string
	entriesTable string
	archiveTable string
}

func setupIsolatedEnv(t *testing.T, opts ...postgres.Option) *testEnv {
	t.Helper()
	return setupCustomEnv(t, nil, "", migrations.PartitionConfig{
		Strategy: migrations.PartitionStrategyNone,
	}, opts...)
}

func setupCustomEnv(
	t *testing.T,
	poolMutate func(*pgxpool.Config),
	schema string,
	partCfg migrations.PartitionConfig,
	dlqOpts ...postgres.Option,
) *testEnv {
	t.Helper()
	pool := newTestPool(t, poolMutate)
	ctx := t.Context()

	if schema == "" {
		schema = fmt.Sprintf("dlq_t_%d", schemaSeq.Add(1))
	}
	entriesTable := schema + ".dlq_entries"
	archiveTable := schema + ".dlq_archive"
	if schema == "public" {
		entriesTable = "dlq_entries"
		archiveTable = "dlq_archive"
		_, err := pool.Exec(ctx, "DROP TABLE IF EXISTS public.dlq_entries, public.dlq_archive CASCADE")
		if err != nil {
			t.Fatalf("drop public tables: %v", err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS public.dlq_entries, public.dlq_archive CASCADE")
		})
	} else {
		_, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		if err != nil {
			t.Fatalf("drop schema %s: %v", schema, err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		})
	}

	migCfg := migrations.DefaultConfig()
	migCfg.EntriesTable = entriesTable
	migCfg.ArchiveTable = archiveTable
	migCfg.Partitioning = partCfg
	ddl, err := migrations.SQL(&migCfg)
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply migration DDL: %v\n%s", err, ddl)
	}

	clk := newFakeClock(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	ids := newSeqIDGen()
	obs := &spyObserver{}

	baseOpts := []postgres.Option{
		postgres.WithEntriesTable(entriesTable),
		postgres.WithArchiveTable(archiveTable),
		postgres.WithClock(clk.Now),
		postgres.WithIDGen(ids.Next),
		postgres.WithObserver(obs),
	}
	baseOpts = append(baseOpts, dlqOpts...)

	q, err := postgres.New(baseOpts...)
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}

	return &testEnv{
		pool:         pool,
		dlq:          q,
		clock:        clk,
		idGen:        ids,
		obs:          obs,
		schema:       schema,
		entriesTable: entriesTable,
		archiveTable: archiveTable,
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t.UTC()
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

type seqIDGen struct {
	seq atomic.Uint64
}

func newSeqIDGen() *seqIDGen {
	return &seqIDGen{}
}

func (g *seqIDGen) Next() uuid.UUID {
	n := g.seq.Add(1)
	id, err := uuid.Parse(fmt.Sprintf("00000000-0000-4000-8000-%012x", n))
	if err != nil {
		panic(err)
	}
	return id
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", s, err)
	}
	return id
}

type spyObserver struct {
	mu            sync.Mutex
	enqueued      []dlq.EntryStats
	redriven      []dlq.ArchiveStats
	redriveFailed []dlq.RedriveFailureStats
	resolved      []dlq.ArchiveStats
	discarded     []dlq.ArchiveStats
	scrubbed      []dlq.ScrubStats
	purged        []dlq.PurgeStats
	onAny         func(kind string)
}

func (s *spyObserver) OnEnqueued(_ context.Context, stats dlq.EntryStats) {
	s.mu.Lock()
	s.enqueued = append(s.enqueued, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnEnqueued")
	}
}

func (s *spyObserver) OnRedriven(_ context.Context, stats dlq.ArchiveStats) {
	s.mu.Lock()
	s.redriven = append(s.redriven, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnRedriven")
	}
}

func (s *spyObserver) OnRedriveFailed(_ context.Context, stats dlq.RedriveFailureStats) {
	s.mu.Lock()
	s.redriveFailed = append(s.redriveFailed, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnRedriveFailed")
	}
}

func (s *spyObserver) OnResolved(_ context.Context, stats dlq.ArchiveStats) {
	s.mu.Lock()
	s.resolved = append(s.resolved, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnResolved")
	}
}

func (s *spyObserver) OnDiscarded(_ context.Context, stats dlq.ArchiveStats) {
	s.mu.Lock()
	s.discarded = append(s.discarded, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnDiscarded")
	}
}

func (s *spyObserver) OnScrubbed(_ context.Context, stats dlq.ScrubStats) {
	s.mu.Lock()
	s.scrubbed = append(s.scrubbed, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnScrubbed")
	}
}

func (s *spyObserver) OnPurged(_ context.Context, stats dlq.PurgeStats) {
	s.mu.Lock()
	s.purged = append(s.purged, stats)
	hook := s.onAny
	s.mu.Unlock()
	if hook != nil {
		hook("OnPurged")
	}
}

type obsCounts struct {
	enqueued      int
	redriven      int
	redriveFailed int
	resolved      int
	discarded     int
	scrubbed      int
	purged        int
}

func (s *spyObserver) counts() obsCounts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return obsCounts{
		enqueued:      len(s.enqueued),
		redriven:      len(s.redriven),
		redriveFailed: len(s.redriveFailed),
		resolved:      len(s.resolved),
		discarded:     len(s.discarded),
		scrubbed:      len(s.scrubbed),
		purged:        len(s.purged),
	}
}

func (s *spyObserver) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enqueued = nil
	s.redriven = nil
	s.redriveFailed = nil
	s.resolved = nil
	s.discarded = nil
	s.scrubbed = nil
	s.purged = nil
}

func (s *spyObserver) allEvents() []any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]any, 0, len(s.enqueued)+len(s.redriven)+len(s.redriveFailed)+len(s.resolved)+len(s.discarded)+len(s.scrubbed)+len(s.purged))
	for _, e := range s.enqueued {
		out = append(out, e)
	}
	for _, e := range s.redriven {
		out = append(out, e)
	}
	for _, e := range s.redriveFailed {
		out = append(out, e)
	}
	for _, e := range s.resolved {
		out = append(out, e)
	}
	for _, e := range s.discarded {
		out = append(out, e)
	}
	for _, e := range s.scrubbed {
		out = append(out, e)
	}
	for _, e := range s.purged {
		out = append(out, e)
	}
	return out
}

func countRows(t *testing.T, ctx context.Context, pool *pgxpool.Pool, table string) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count rows in %s: %v", table, err)
	}
	return n
}

func createSideEffectsTable(t *testing.T, ctx context.Context, env *testEnv) string {
	t.Helper()
	tbl := env.schema + ".side_effects"
	if env.schema == "public" {
		tbl = "public.side_effects"
	}
	_, err := env.pool.Exec(ctx, "DROP TABLE IF EXISTS "+tbl+" CASCADE; CREATE TABLE "+tbl+" (id UUID PRIMARY KEY, payload BYTEA)")
	if err != nil {
		t.Fatalf("create side_effects table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), "DROP TABLE IF EXISTS "+tbl+" CASCADE")
	})
	return tbl
}

func assertNoCanary(t *testing.T, canary string, val any) {
	t.Helper()
	if val == nil {
		return
	}
	if strings.Contains(fmt.Sprintf("%+v", val), canary) {
		t.Errorf("canary leaked in formatted output: %+v", val)
	}
	walkNoCanary(t, canary, []byte(canary), reflect.ValueOf(val), make(map[uintptr]bool))
}

func walkNoCanary(t *testing.T, canary string, canaryBytes []byte, rv reflect.Value, seen map[uintptr]bool) {
	t.Helper()
	if !rv.IsValid() {
		return
	}
	switch rv.Kind() {
	case reflect.String:
		if strings.Contains(rv.String(), canary) {
			t.Errorf("canary leaked in string field: %q", rv.String())
		}
	case reflect.Slice:
		if rv.Type() == reflect.TypeFor[[]byte]() && bytes.Contains(rv.Bytes(), canaryBytes) {
			t.Errorf("canary leaked in []byte field")
		}
		for i := range rv.Len() {
			walkNoCanary(t, canary, canaryBytes, rv.Index(i), seen)
		}
	case reflect.Array:
		for i := range rv.Len() {
			walkNoCanary(t, canary, canaryBytes, rv.Index(i), seen)
		}
	case reflect.Pointer:
		if rv.IsNil() {
			return
		}
		ptr := rv.Pointer()
		if seen[ptr] {
			return
		}
		seen[ptr] = true
		walkNoCanary(t, canary, canaryBytes, rv.Elem(), seen)
	case reflect.Interface:
		if rv.IsNil() {
			return
		}
		walkNoCanary(t, canary, canaryBytes, rv.Elem(), seen)
	case reflect.Struct:
		for i := range rv.NumField() {
			f := rv.Field(i)
			if f.CanInterface() {
				walkNoCanary(t, canary, canaryBytes, f, seen)
			}
		}
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			walkNoCanary(t, canary, canaryBytes, iter.Key(), seen)
			walkNoCanary(t, canary, canaryBytes, iter.Value(), seen)
		}
	default:
	}
}

func assertJSONEqual(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("unmarshal got json %q: %v", got, err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("unmarshal want json %q: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("JSON mismatch:\n got: %s\nwant: %s", got, want)
	}
}

// runCoreLifecycle exercises all core DLQ operations for the live schema/driver variant tests (VAR-01..VAR-05).
func runCoreLifecycle(t *testing.T, env *testEnv) {
	t.Helper()
	ctx := t.Context()

	richMeta := json.RawMessage(`{"nested":{"str":"héllo \"world\" {braces}","num":42,"flt":3.14,"ok":true,"arr":[1,"two",null],"nilVal":null}}`)
	binPayload := []byte{0x00, 0xff, 0xfe, 0x80, 0x01, 0x7f, 'o', 'k'}

	// Record + idempotency dedup.
	e1, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
		Queue:          "orders",
		Source:         "order-svc",
		OriginalID:     "orig-1",
		IdempotencyKey: "k-1",
		SubjectID:      "subj-1",
		ErrorClass:     dlq.ErrorClassRetriesExhausted,
		ErrorMessage:   "timed out",
		Attempts:       2,
		Payload:        binPayload,
		Metadata:       richMeta,
	})
	if err != nil {
		t.Fatalf("Record e1: %v", err)
	}
	dup, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
		Queue:          "orders",
		IdempotencyKey: "k-1",
		Payload:        []byte("ignored"),
	})
	if err != nil {
		t.Fatalf("Record dup: %v", err)
	}
	if dup.ID != e1.ID {
		t.Fatalf("dup ID = %s, want %s", dup.ID, e1.ID)
	}

	gotE1, err := env.dlq.Get(ctx, env.pool, e1.ID)
	if err != nil {
		t.Fatalf("Get e1: %v", err)
	}
	if !bytes.Equal(gotE1.Payload, binPayload) {
		t.Errorf("e1 payload mismatch: got %x want %x", gotE1.Payload, binPayload)
	}
	if gotE1.ErrorClass != dlq.ErrorClassRetriesExhausted {
		t.Errorf("e1 ErrorClass = %q, want %q", gotE1.ErrorClass, dlq.ErrorClassRetriesExhausted)
	}
	assertJSONEqual(t, gotE1.Metadata, richMeta)

	// RecordBatch (3 entries, including nil payload and empty {} metadata).
	batch, err := env.dlq.RecordBatch(ctx, env.pool, []dlq.NewEntry{
		{Queue: "orders", OriginalID: "b-1", SubjectID: "subj-1", Payload: []byte("batch-1"), Metadata: json.RawMessage(`{}`)},
		{Queue: "orders", OriginalID: "b-2", SubjectID: "subj-1", Payload: nil, Metadata: nil},
		{Queue: "billing", OriginalID: "b-3", SubjectID: "subj-2", Payload: []byte("keep-s2"), Metadata: json.RawMessage(`{"k":"v"}`)},
	})
	if err != nil {
		t.Fatalf("RecordBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("RecordBatch len = %d, want 3", len(batch))
	}

	// List & Stats.
	listed, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Queue: "orders"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("List len = %d, want 3", len(listed))
	}
	byClass, err := env.dlq.List(ctx, env.pool, dlq.ListFilter{Queue: "orders", ErrorClass: dlq.ErrorClassRetriesExhausted})
	if err != nil {
		t.Fatalf("List by ErrorClass: %v", err)
	}
	if len(byClass) != 1 || byClass[0].ID != e1.ID {
		t.Fatalf("List by ErrorClass = %+v, want [%s]", byClass, e1.ID)
	}
	stats, err := env.dlq.Stats(ctx, env.pool)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.TotalPending != 4 || stats.TotalRedriving != 0 {
		t.Fatalf("Stats = %+v, want pending=4 redriving=0", stats)
	}

	// Redrive e1.
	env.clock.Advance(time.Minute)
	redriven, err := env.dlq.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return nil
	}), dlq.WithActor("ops"), dlq.WithNote("replay-1"))
	if err != nil {
		t.Fatalf("Redrive e1: %v", err)
	}
	if redriven.Outcome != dlq.OutcomeRedriven || redriven.RedriveAttempts != 1 || redriven.ErrorClass != dlq.ErrorClassRetriesExhausted {
		t.Fatalf("redriven = %+v", redriven)
	}

	// Post-archive idempotency reuse.
	e1Reused, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
		Queue:          "orders",
		IdempotencyKey: "k-1",
		SubjectID:      "subj-1",
		Payload:        []byte("reused-payload"),
	})
	if err != nil {
		t.Fatalf("re-record k-1 after archive: %v", err)
	}
	if e1Reused.ID == e1.ID {
		t.Fatalf("reused ID should differ from archived ID %s", e1.ID)
	}

	// RedriveTx with side effect.
	sideTbl := createSideEffectsTable(t, ctx, env)
	rtx, err := env.dlq.RedriveTx(ctx, env.pool, batch[0].ID, func(ctx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, execErr := tx.Exec(ctx, "INSERT INTO "+sideTbl+" (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return execErr
	}, dlq.WithActor("rtx"))
	if err != nil {
		t.Fatalf("RedriveTx: %v", err)
	}
	if rtx.Outcome != dlq.OutcomeRedriven {
		t.Fatalf("rtx outcome = %q", rtx.Outcome)
	}
	if countRows(t, ctx, env.pool, sideTbl) != 1 {
		t.Fatalf("expected 1 row in %s", sideTbl)
	}

	// Resolve & Discard.
	if _, err := env.dlq.Resolve(ctx, env.pool, batch[1].ID, dlq.ResolveOptions{Actor: "op", Note: "res"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if _, err := env.dlq.Discard(ctx, env.pool, batch[2].ID, dlq.DiscardOptions{Actor: "op", Note: "dis"}); err != nil {
		t.Fatalf("Discard: %v", err)
	}

	// GetArchive & ListArchive.
	gotArch, err := env.dlq.GetArchive(ctx, env.pool, e1.ID)
	if err != nil {
		t.Fatalf("GetArchive: %v", err)
	}
	if !bytes.Equal(gotArch.Payload, binPayload) {
		t.Errorf("archive payload mismatch")
	}
	archList, err := env.dlq.ListArchive(ctx, env.pool, dlq.ArchiveFilter{})
	if err != nil {
		t.Fatalf("ListArchive: %v", err)
	}
	if len(archList) != 4 {
		t.Fatalf("ListArchive len = %d, want 4", len(archList))
	}

	// ScrubBySubject.
	env.clock.Advance(time.Minute)
	scrubRes, err := env.dlq.ScrubBySubject(ctx, env.pool, "subj-1")
	if err != nil {
		t.Fatalf("ScrubBySubject: %v", err)
	}
	if scrubRes.EntriesScrubbed != 1 || scrubRes.ArchiveScrubbed != 2 {
		t.Fatalf("ScrubResult = %+v, want entries=1 archive=2", scrubRes)
	}

	// PurgeArchive.
	cutoff := env.clock.Now().Add(time.Hour)
	purged, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 2)
	if err != nil {
		t.Fatalf("PurgeArchive batch 1: %v", err)
	}
	if purged != 2 {
		t.Fatalf("purged batch 1 = %d, want 2", purged)
	}
	purged2, err := env.dlq.PurgeArchive(ctx, env.pool, cutoff, 10)
	if err != nil {
		t.Fatalf("PurgeArchive batch 2: %v", err)
	}
	if purged2 != 2 {
		t.Fatalf("purged batch 2 = %d, want 2", purged2)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 1 {
		t.Errorf("PurgeArchive unexpectedly modified active entries")
	}
}
