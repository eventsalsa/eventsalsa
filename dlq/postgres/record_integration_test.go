//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/postgres"
)

// REC-01
func TestRecord_HappyPath_AllFieldTypes(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	parentID := mustUUID(t, "99999999-9999-4999-8999-999999999999")
	binPayload := []byte{0x00, 0xff, 0xfe, 0x80, 0x01, 0x7f}
	meta := json.RawMessage(`{"str":"héllo \"q\"","int":7,"float":1.5,"bool":true,"arr":[1,null,"x"],"nil":null,"obj":{"k":"v"}}`)

	created, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
		Queue:          "payments",
		Source:         "stripe-webhook",
		OriginalID:     "evt_123",
		ParentID:       &parentID,
		IdempotencyKey: "idem-1",
		SubjectID:      "cust-42",
		ErrorClass:     dlq.ErrorClassRetriesExhausted,
		ErrorMessage:   "502 bad gateway",
		Attempts:       4,
		Payload:        binPayload,
		Metadata:       meta,
	})
	if err != nil {
		t.Fatalf("Record error = %v", err)
	}

	got, err := env.dlq.Get(ctx, env.pool, created.ID)
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}

	if got.ID != created.ID || got.Queue != "payments" || got.Source != "stripe-webhook" || got.OriginalID != "evt_123" {
		t.Errorf("core identity mismatch: %+v", got)
	}
	if got.ParentID == nil || *got.ParentID != parentID {
		t.Errorf("ParentID = %v, want %v", got.ParentID, parentID)
	}
	if got.IdempotencyKey != "idem-1" || got.SubjectID != "cust-42" || got.ErrorClass != dlq.ErrorClassRetriesExhausted || got.ErrorMessage != "502 bad gateway" {
		t.Errorf("metadata fields mismatch: %+v", got)
	}
	if got.Status != dlq.StatusPending || got.Attempts != 4 || got.RedriveAttempts != 0 || got.PayloadScrubbedAt != nil || got.LeasedUntil != nil {
		t.Errorf("lifecycle fields mismatch: %+v", got)
	}
	if !got.CreatedAt.Equal(env.clock.Now()) || !created.CreatedAt.Equal(env.clock.Now()) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, env.clock.Now())
	}
	if !bytes.Equal(got.Payload, binPayload) || !bytes.Equal(created.Payload, binPayload) {
		t.Errorf("binary payload mismatch: got %x want %x", got.Payload, binPayload)
	}
	assertJSONEqual(t, got.Metadata, meta)
}

// REC-02
func TestRecord_NilAndEmptyPayloadAndMetadata(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	cases := []struct {
		name      string
		payload   []byte
		meta      json.RawMessage
		wantNil   bool
		wantEmpty bool
		wantMeta  string
	}{
		{"nil payload nil meta", nil, nil, true, false, "{}"},
		{"empty payload empty meta", []byte{}, json.RawMessage(`{}`), false, true, "{}"},
		{"nil payload rich meta", nil, json.RawMessage(`{"a":1}`), true, false, `{"a":1}`},
		{"non-nil payload nil meta", []byte("abc"), nil, false, false, "{}"},
		{"json null meta", []byte("def"), json.RawMessage(`null`), false, false, "null"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
				Queue:    "q",
				Payload:  tc.payload,
				Metadata: tc.meta,
			})
			if err != nil {
				t.Fatalf("Record error = %v", err)
			}
			got, err := env.dlq.Get(ctx, env.pool, rec.ID)
			if err != nil {
				t.Fatalf("Get error = %v", err)
			}
			if tc.wantNil && got.Payload != nil {
				t.Errorf("expected nil Payload, got %v (len=%d)", got.Payload, len(got.Payload))
			}
			if tc.wantEmpty && (got.Payload == nil || len(got.Payload) != 0) {
				t.Errorf("expected non-nil empty Payload, got %#v", got.Payload)
			}
			if !tc.wantNil && !tc.wantEmpty && !bytes.Equal(got.Payload, tc.payload) {
				t.Errorf("Payload = %x, want %x", got.Payload, tc.payload)
			}
			assertJSONEqual(t, got.Metadata, json.RawMessage(tc.wantMeta))
		})
	}
}

// REC-03
func TestRecord_CallerBufferMutationSafety(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	payload := []byte("orig")
	meta := json.RawMessage(`{"k":"v"}`)
	rec, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
		Queue:    "q",
		Payload:  payload,
		Metadata: meta,
	})
	if err != nil {
		t.Fatalf("Record error = %v", err)
	}

	payload[0] = 'X'
	meta[6] = 'E'

	got, err := env.dlq.Get(ctx, env.pool, rec.ID)
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	if string(got.Payload) != "orig" || string(rec.Payload) != "orig" {
		t.Errorf("payload mutated: db=%q returned=%q", got.Payload, rec.Payload)
	}
	assertJSONEqual(t, got.Metadata, json.RawMessage(`{"k":"v"}`))
	assertJSONEqual(t, rec.Metadata, json.RawMessage(`{"k":"v"}`))
}

// REC-04
func TestRecord_IdempotencyKey_ActiveDedupAndCrossQueue(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	e1, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "k1", Payload: []byte("first")})
	if err != nil {
		t.Fatalf("Record(q1,k1) #1: %v", err)
	}
	e1Dup, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "k1", Payload: []byte("second")})
	if err != nil {
		t.Fatalf("Record(q1,k1) #2: %v", err)
	}
	if e1Dup.ID != e1.ID {
		t.Errorf("dedup ID = %s, want %s", e1Dup.ID, e1.ID)
	}

	e2, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q2", IdempotencyKey: "k1"})
	if err != nil {
		t.Fatalf("Record(q2,k1): %v", err)
	}
	if e2.ID == e1.ID {
		t.Error("cross-queue same key should insert distinct row")
	}

	k0a, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1"})
	if err != nil {
		t.Fatalf("Record(q1,empty) #1: %v", err)
	}
	k0b, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1"})
	if err != nil {
		t.Fatalf("Record(q1,empty) #2: %v", err)
	}
	if k0a.ID == k0b.ID {
		t.Error("keyless entries must be distinct")
	}

	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 4 {
		t.Errorf("row count = %d, want 4", got)
	}
	if got := env.obs.counts().enqueued; got != 4 {
		t.Errorf("OnEnqueued = %d, want 4 (dup must not fire)", got)
	}
}

// REC-05
func TestRecord_IdempotencyKey_WhileRedriving(t *testing.T) {
	env := setupIsolatedEnv(t, postgres.WithLeaseDuration(time.Minute))
	ctx := t.Context()

	orig, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "inflight-k", Payload: []byte("p")})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, rErr := env.dlq.Redrive(ctx, env.pool, orig.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
			close(entered)
			<-release
			return errors.New("abort")
		}))
		done <- rErr
	}()

	<-entered

	// Active lease dedup.
	dupActive, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "inflight-k"})
	if err != nil {
		t.Fatalf("Record during active lease: %v", err)
	}
	if dupActive.ID != orig.ID {
		t.Errorf("active lease dedup ID = %s, want %s", dupActive.ID, orig.ID)
	}

	// Expired lease dedup.
	env.clock.Advance(2 * time.Minute)
	dupExpired, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "inflight-k"})
	if err != nil {
		t.Fatalf("Record during expired lease: %v", err)
	}
	if dupExpired.ID != orig.ID {
		t.Errorf("expired lease dedup ID = %s, want %s", dupExpired.ID, orig.ID)
	}

	close(release)
	<-done

	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 1 {
		t.Errorf("active rows = %d, want 1", got)
	}
	if got := env.obs.counts().enqueued; got != 1 {
		t.Errorf("OnEnqueued = %d, want 1", got)
	}
}

// REC-06
func TestRecord_IdempotencyKey_PostArchiveReuse(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	seenIDs := make(map[uuid.UUID]bool)
	record := func(cycle string) dlq.Entry {
		e, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
			Queue:          "q1",
			IdempotencyKey: "reused-k",
			OriginalID:     cycle,
		})
		if err != nil {
			t.Fatalf("Record cycle %s: %v", cycle, err)
		}
		if seenIDs[e.ID] {
			t.Fatalf("cycle %s reused old ID %s", cycle, e.ID)
		}
		seenIDs[e.ID] = true
		return e
	}

	// Cycle 1: Redrive.
	e1 := record("c1")
	if _, err := env.dlq.Redrive(ctx, env.pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil })); err != nil {
		t.Fatalf("Redrive c1: %v", err)
	}

	// Cycle 2: Resolve.
	e2 := record("c2")
	if _, err := env.dlq.Resolve(ctx, env.pool, e2.ID, dlq.ResolveOptions{Actor: "ops"}); err != nil {
		t.Fatalf("Resolve c2: %v", err)
	}

	// Cycle 3: Discard.
	e3 := record("c3")
	if _, err := env.dlq.Discard(ctx, env.pool, e3.ID, dlq.DiscardOptions{Actor: "ops"}); err != nil {
		t.Fatalf("Discard c3: %v", err)
	}

	// Re-record latest active row.
	latest := record("c4")
	if countRows(t, ctx, env.pool, env.archiveTable) != 3 {
		t.Errorf("archive rows = %d, want 3", countRows(t, ctx, env.pool, env.archiveTable))
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 1 {
		t.Errorf("active rows = %d, want 1", countRows(t, ctx, env.pool, env.entriesTable))
	}
	if latest.OriginalID != "c4" {
		t.Errorf("latest.OriginalID = %q, want c4", latest.OriginalID)
	}
}

// REC-07
func TestRecord_IdempotencyKey_ConcurrentRace(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	const workers = 20
	start := make(chan struct{})
	ids := make([]uuid.UUID, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			e, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
				Queue:          "q1",
				IdempotencyKey: "race-k",
				Payload:        []byte(fmt.Sprintf("w-%d", idx)),
			})
			ids[idx] = e.ID
			errs[idx] = err
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d unexpected error: %v", i, err)
		}
		if ids[i] != ids[0] {
			t.Errorf("worker %d got ID %s, want %s", i, ids[i], ids[0])
		}
	}
	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 1 {
		t.Errorf("active rows = %d, want 1", got)
	}
	if got := env.obs.counts().enqueued; got != 1 {
		t.Errorf("OnEnqueued = %d, want 1", got)
	}
}

// REC-08
func TestRecord_ParentID_Lineage(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	a, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "A"})
	if err != nil {
		t.Fatalf("Record A: %v", err)
	}
	b, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "B", ParentID: &a.ID})
	if err != nil {
		t.Fatalf("Record B: %v", err)
	}
	if _, err := env.dlq.Resolve(ctx, env.pool, a.ID, dlq.ResolveOptions{Actor: "ops"}); err != nil {
		t.Fatalf("Resolve A: %v", err)
	}
	c, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q", OriginalID: "C", ParentID: &a.ID})
	if err != nil {
		t.Fatalf("Record C after parent archived: %v", err)
	}

	gotB, err := env.dlq.Get(ctx, env.pool, b.ID)
	if err != nil {
		t.Fatalf("Get B: %v", err)
	}
	gotC, err := env.dlq.Get(ctx, env.pool, c.ID)
	if err != nil {
		t.Fatalf("Get C: %v", err)
	}
	if gotB.ParentID == nil || *gotB.ParentID != a.ID {
		t.Errorf("B.ParentID = %v, want %s", gotB.ParentID, a.ID)
	}
	if gotC.ParentID == nil || *gotC.ParentID != a.ID {
		t.Errorf("C.ParentID = %v, want %s", gotC.ParentID, a.ID)
	}
}

// REC-09
func TestRecord_InvalidEntry(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()
	nilID := uuid.Nil()

	bad := []dlq.NewEntry{
		{Queue: ""},
		{Queue: "   "},
		{Queue: "q", Attempts: -1},
		{Queue: "q", ParentID: &nilID},
		{Queue: "q", Metadata: json.RawMessage(`{not-json}`)},
	}
	for _, entry := range bad {
		if _, err := env.dlq.Record(ctx, env.pool, entry); !errors.Is(err, dlq.ErrInvalidEntry) {
			t.Errorf("Record(%+v) error = %v, want %v", entry, err, dlq.ErrInvalidEntry)
		}
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Error("invalid entries persisted rows")
	}
	if env.obs.counts().enqueued != 0 {
		t.Error("invalid entries fired OnEnqueued")
	}
}

// REC-10
func TestRecordBatch_HappyPathAndLargeBatch(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	// (a) 5 mixed-queue entries.
	five := []dlq.NewEntry{
		{Queue: "q1", OriginalID: "1", Payload: []byte{0x00, 0x01}},
		{Queue: "q2", OriginalID: "2", Metadata: json.RawMessage(`{"x":1}`)},
		{Queue: "q1", OriginalID: "3"},
		{Queue: "q3", OriginalID: "4", SubjectID: "s1", Payload: []byte("p4")},
		{Queue: "q2", OriginalID: "5", IdempotencyKey: "k5"},
	}
	got5, err := env.dlq.RecordBatch(ctx, env.pool, five)
	if err != nil {
		t.Fatalf("RecordBatch(5): %v", err)
	}
	if len(got5) != 5 {
		t.Fatalf("len = %d, want 5", len(got5))
	}
	for i, e := range got5 {
		if e.OriginalID != five[i].OriginalID || e.Queue != five[i].Queue {
			t.Errorf("batch[%d] mismatch: got %+v", i, e)
		}
	}

	// (b) single-entry batch.
	got1, err := env.dlq.RecordBatch(ctx, env.pool, []dlq.NewEntry{{Queue: "single", OriginalID: "only"}})
	if err != nil || len(got1) != 1 {
		t.Fatalf("RecordBatch(1): got=%d err=%v", len(got1), err)
	}

	// (c) 500-entry batch with binary payloads & rich JSONB.
	large := make([]dlq.NewEntry, 500)
	for i := range large {
		large[i] = dlq.NewEntry{
			Queue:      fmt.Sprintf("bulk-%d", i%5),
			OriginalID: fmt.Sprintf("evt-%d", i),
			Payload:    []byte{0x00, byte(i), 0xff, byte(i >> 8)},
			Metadata:   json.RawMessage(fmt.Sprintf(`{"idx":%d,"tag":"v%d"}`, i, i)),
		}
	}
	got500, err := env.dlq.RecordBatch(ctx, env.pool, large)
	if err != nil {
		t.Fatalf("RecordBatch(500): %v", err)
	}
	if len(got500) != 500 {
		t.Fatalf("len = %d, want 500", len(got500))
	}
	if got := env.obs.counts().enqueued; got != 506 {
		t.Errorf("OnEnqueued = %d, want 506", got)
	}
	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 506 {
		t.Errorf("row count = %d, want 506", got)
	}
}

// REC-11
func TestRecordBatch_EmptyAndNil(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	if _, err := env.dlq.RecordBatch(ctx, env.pool, nil); !errors.Is(err, dlq.ErrEmptyBatch) {
		t.Errorf("RecordBatch(nil) error = %v, want %v", err, dlq.ErrEmptyBatch)
	}
	if _, err := env.dlq.RecordBatch(ctx, env.pool, []dlq.NewEntry{}); !errors.Is(err, dlq.ErrEmptyBatch) {
		t.Errorf("RecordBatch(empty) error = %v, want %v", err, dlq.ErrEmptyBatch)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 0 || env.obs.counts().enqueued != 0 {
		t.Error("empty batch had side effects")
	}
}

// REC-12
func TestRecordBatch_Atomicity_InvalidEntry(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	batch := []dlq.NewEntry{
		{Queue: "q", OriginalID: "1"},
		{Queue: "q", OriginalID: "2"},
		{Queue: "q", OriginalID: "3", Metadata: json.RawMessage(`{broken`)},
		{Queue: "q", OriginalID: "4"},
		{Queue: "q", OriginalID: "5"},
	}
	if _, err := env.dlq.RecordBatch(ctx, env.pool, batch); !errors.Is(err, dlq.ErrInvalidEntry) {
		t.Fatalf("RecordBatch(invalid mid) error = %v, want %v", err, dlq.ErrInvalidEntry)
	}
	if countRows(t, ctx, env.pool, env.entriesTable) != 0 {
		t.Error("partial batch persisted rows")
	}
	if env.obs.counts().enqueued != 0 {
		t.Error("invalid batch fired OnEnqueued")
	}
}

// REC-13
func TestRecordBatch_IdempotencyDuplicates(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	existing, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{Queue: "q1", IdempotencyKey: "k-existing", OriginalID: "orig"})
	if err != nil {
		t.Fatalf("seed existing: %v", err)
	}
	env.obs.reset()

	res, err := env.dlq.RecordBatch(ctx, env.pool, []dlq.NewEntry{
		{Queue: "q1", IdempotencyKey: "k-dup", OriginalID: "a1"},
		{Queue: "q1", IdempotencyKey: "k-dup", OriginalID: "a2"},
		{Queue: "q1", IdempotencyKey: "k-existing", OriginalID: "b1"},
		{Queue: "q1", IdempotencyKey: "k-cross", OriginalID: "c1"},
		{Queue: "q2", IdempotencyKey: "k-cross", OriginalID: "c2"},
	})
	if err != nil {
		t.Fatalf("RecordBatch(dups): %v", err)
	}
	if len(res) != 5 {
		t.Fatalf("len = %d, want 5", len(res))
	}
	if res[0].ID != res[1].ID {
		t.Errorf("intra-batch dup should return same ID: %s vs %s", res[0].ID, res[1].ID)
	}
	if res[2].ID != existing.ID {
		t.Errorf("existing key dup ID = %s, want %s", res[2].ID, existing.ID)
	}
	if res[3].ID == res[4].ID {
		t.Error("cross-queue same key must insert distinct rows")
	}
	// Total active rows: existing + k-dup + q1/k-cross + q2/k-cross = 4.
	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 4 {
		t.Errorf("active rows = %d, want 4", got)
	}
	// Newly inserted by batch: k-dup + q1/k-cross + q2/k-cross = 3.
	if got := env.obs.counts().enqueued; got != 3 {
		t.Errorf("OnEnqueued = %d, want 3", got)
	}
}

// REC-14
func TestRecord_And_RecordBatch_CallerTxRollback(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	tx, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	one, err := env.dlq.Record(ctx, tx, dlq.NewEntry{Queue: "txq", OriginalID: "one"})
	if err != nil {
		t.Fatalf("Record in tx: %v", err)
	}
	batch, err := env.dlq.RecordBatch(ctx, tx, []dlq.NewEntry{
		{Queue: "txq", OriginalID: "b1"},
		{Queue: "txq", OriginalID: "b2"},
	})
	if err != nil {
		t.Fatalf("RecordBatch in tx: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("batch len = %d, want 2", len(batch))
	}

	// Visible inside tx.
	if _, err := env.dlq.Get(ctx, tx, one.ID); err != nil {
		t.Fatalf("Get inside tx: %v", err)
	}

	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if got := countRows(t, ctx, env.pool, env.entriesTable); got != 0 {
		t.Errorf("rows leaked after rollback: %d", got)
	}
	if got := env.obs.counts().enqueued; got != 0 {
		t.Errorf("OnEnqueued leaked false committed events on caller tx rollback: got %d, want 0", got)
	}

	// Also verify idempotency concurrency counter under parallel RecordBatch.
	var okCount atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, bErr := env.dlq.RecordBatch(ctx, env.pool, []dlq.NewEntry{{Queue: "ok", IdempotencyKey: "k-ok"}})
			if bErr == nil {
				okCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if okCount.Load() != 4 {
		t.Errorf("concurrent RecordBatch okCount = %d, want 4", okCount.Load())
	}
}

// Concurrent idempotent Record writers racing with Resolve deletes preserve active-only uniqueness and observer counts.
func TestRecord_ConcurrentIdempotencyWithDeletes(t *testing.T) {
	env := setupIsolatedEnv(t)
	ctx := t.Context()

	const workers = 16
	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	var insertedCount atomic.Int64

	start := make(chan struct{})
	for w := range workers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for r := range rounds {
				e, err := env.dlq.Record(ctx, env.pool, dlq.NewEntry{
					Queue:          "race-q",
					IdempotencyKey: "shared-key",
					OriginalID:     fmt.Sprintf("w%d-r%d", worker, r),
				})
				if err != nil {
					errs <- err
					return
				}
				if e.OriginalID == fmt.Sprintf("w%d-r%d", worker, r) {
					insertedCount.Add(1)
				}
				if r%3 == 0 {
					_, rErr := env.dlq.Resolve(ctx, env.pool, e.ID, dlq.ResolveOptions{Actor: "cleaner"})
					if rErr != nil && !errors.Is(rErr, dlq.ErrNotFound) && !errors.Is(rErr, dlq.ErrAlreadyClaimed) {
						errs <- rErr
						return
					}
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent idempotency+delete error: %v", err)
	}

	activeRows := countRows(t, ctx, env.pool, env.entriesTable)
	archiveRows := countRows(t, ctx, env.pool, env.archiveTable)
	if activeRows > 1 {
		t.Fatalf("expected at most 1 active row for shared-key, got %d", activeRows)
	}
	if gotObs := int64(env.obs.counts().enqueued); gotObs != activeRows+archiveRows {
		t.Fatalf("OnEnqueued=%d != active(%d)+archive(%d)", gotObs, activeRows, archiveRows)
	}
}
