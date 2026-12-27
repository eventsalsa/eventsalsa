package dlq_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/dlq"
)

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", s, err)
	}
	return id
}

// UNIT-01
func TestRootPackage_ZeroPgxImport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "eventsalsa.dev/dlq")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps eventsalsa.dev/dlq failed: %v\noutput:\n%s", err, out)
	}

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg := strings.TrimSpace(line)
		if strings.Contains(pkg, "pgx") || strings.Contains(pkg, "pgconn") {
			t.Errorf("root package eventsalsa.dev/dlq unexpectedly depends on %q", pkg)
		}
	}
}

// UNIT-02
func TestConstants_StatusAndOutcome(t *testing.T) {
	statuses := []struct {
		val  dlq.Status
		want string
	}{
		{dlq.StatusPending, "pending"},
		{dlq.StatusRedriving, "redriving"},
	}
	seenStatus := make(map[dlq.Status]bool, len(statuses))
	for _, tc := range statuses {
		if string(tc.val) != tc.want {
			t.Errorf("Status = %q, want %q", tc.val, tc.want)
		}
		if seenStatus[tc.val] {
			t.Errorf("duplicate Status value %q", tc.val)
		}
		seenStatus[tc.val] = true
		if !tc.val.Valid() {
			t.Errorf("Status(%q).Valid() = false, want true", tc.val)
		}
	}
	for _, invalid := range []dlq.Status{"", "PENDING", "archived", "unknown"} {
		if invalid.Valid() {
			t.Errorf("Status(%q).Valid() = true, want false", invalid)
		}
	}

	outcomes := []struct {
		val  dlq.Outcome
		want string
	}{
		{dlq.OutcomeRedriven, "redriven"},
		{dlq.OutcomeResolved, "resolved"},
		{dlq.OutcomeDiscarded, "discarded"},
	}
	seenOutcome := make(map[dlq.Outcome]bool, len(outcomes))
	for _, tc := range outcomes {
		if string(tc.val) != tc.want {
			t.Errorf("Outcome = %q, want %q", tc.val, tc.want)
		}
		if seenOutcome[tc.val] {
			t.Errorf("duplicate Outcome value %q", tc.val)
		}
		seenOutcome[tc.val] = true
		if !tc.val.Valid() {
			t.Errorf("Outcome(%q).Valid() = false, want true", tc.val)
		}
	}
	for _, invalid := range []dlq.Outcome{"", "REDRIVEN", "pending", "unknown"} {
		if invalid.Valid() {
			t.Errorf("Outcome(%q).Valid() = true, want false", invalid)
		}
	}
}

func TestConstants_ErrorClass(t *testing.T) {
	classes := []struct {
		val  dlq.ErrorClass
		want string
	}{
		{dlq.ErrorClassRetriesExhausted, "retries_exhausted"},
		{dlq.ErrorClassPermanent, "permanent"},
		{dlq.ErrorClassDecode, "decode_error"},
		{dlq.ErrorClassPanic, "panic"},
	}

	seen := make(map[dlq.ErrorClass]bool, len(classes))
	for _, tc := range classes {
		if string(tc.val) != tc.want {
			t.Errorf("ErrorClass = %q, want %q", tc.val, tc.want)
		}
		if seen[tc.val] {
			t.Errorf("duplicate ErrorClass value %q", tc.val)
		}
		seen[tc.val] = true
	}

	const customClass dlq.ErrorClass = "provider_rejected"
	allowed := []dlq.ErrorClass{
		"",
		dlq.ErrorClassRetriesExhausted,
		dlq.ErrorClassPermanent,
		dlq.ErrorClassDecode,
		dlq.ErrorClassPanic,
		customClass,
	}
	for _, cls := range allowed {
		if err := (dlq.NewEntry{Queue: "orders", ErrorClass: cls}).Validate(); err != nil {
			t.Errorf("NewEntry.Validate() rejected ErrorClass %q: %v", cls, err)
		}
		if err := (dlq.ListFilter{ErrorClass: cls}).Validate(); err != nil {
			t.Errorf("ListFilter.Validate() rejected ErrorClass %q: %v", cls, err)
		}
		if err := (dlq.ArchiveFilter{ErrorClass: cls}).Validate(); err != nil {
			t.Errorf("ArchiveFilter.Validate() rejected ErrorClass %q: %v", cls, err)
		}
	}
}

// UNIT-03
func TestSentinels_DistinctAndDescriptive(t *testing.T) {
	sentinels := []struct {
		name string
		err  error
	}{
		{"ErrNotFound", dlq.ErrNotFound},
		{"ErrAlreadyClaimed", dlq.ErrAlreadyClaimed},
		{"ErrInvalidEntry", dlq.ErrInvalidEntry},
		{"ErrInvalidFilter", dlq.ErrInvalidFilter},
		{"ErrInvalidOutcome", dlq.ErrInvalidOutcome},
		{"ErrInvalidOption", dlq.ErrInvalidOption},
		{"ErrNilObserver", dlq.ErrNilObserver},
		{"ErrEmptyObservers", dlq.ErrEmptyObservers},
		{"ErrNilRedriver", dlq.ErrNilRedriver},
		{"ErrNilDB", dlq.ErrNilDB},
		{"ErrNilTx", dlq.ErrNilTx},
		{"ErrNilContext", dlq.ErrNilContext},
		{"ErrInvalidTableName", dlq.ErrInvalidTableName},
		{"ErrEmptyBatch", dlq.ErrEmptyBatch},
	}

	for i, a := range sentinels {
		if a.err == nil {
			t.Fatalf("%s is nil", a.name)
		}
		if strings.TrimSpace(a.err.Error()) == "" {
			t.Errorf("%s has empty error message", a.name)
		}
		for j := i + 1; j < len(sentinels); j++ {
			b := sentinels[j]
			if errors.Is(a.err, b.err) || errors.Is(b.err, a.err) {
				t.Errorf("sentinels %s and %s alias each other", a.name, b.name)
			}
		}
	}
}

// UNIT-04
func TestRedriverFunc_Adapter(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(t.Context(), ctxKey{}, "marker-value")
	wantEntry := dlq.Entry{
		ID:      mustUUID(t, "11111111-1111-4111-8111-111111111111"),
		Queue:   "orders",
		Payload: []byte{0x00, 0xff, 0x42},
	}

	var gotCtxVal any
	var gotEntry dlq.Entry
	fn := dlq.RedriverFunc(func(c context.Context, e dlq.Entry) error {
		gotCtxVal = c.Value(ctxKey{})
		gotEntry = e
		return nil
	})
	if err := fn.Redrive(ctx, wantEntry); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCtxVal != "marker-value" {
		t.Errorf("context value = %v, want %q", gotCtxVal, "marker-value")
	}
	if gotEntry.ID != wantEntry.ID || gotEntry.Queue != wantEntry.Queue || !bytes.Equal(gotEntry.Payload, wantEntry.Payload) {
		t.Errorf("entry mismatch: got %+v, want %+v", gotEntry, wantEntry)
	}

	sentinel := errors.New("boom-sentinel")
	errFn := dlq.RedriverFunc(func(context.Context, dlq.Entry) error {
		return sentinel
	})
	if err := errFn.Redrive(ctx, wantEntry); !errors.Is(err, sentinel) {
		t.Errorf("error = %v, want %v", err, sentinel)
	}

	var nilFn dlq.RedriverFunc
	if err := nilFn.Redrive(ctx, wantEntry); !errors.Is(err, dlq.ErrNilRedriver) {
		t.Errorf("nil RedriverFunc error = %v, want %v", err, dlq.ErrNilRedriver)
	}
}

// UNIT-05
func TestOptions_RedriveResolveDiscard(t *testing.T) {
	empty, err := dlq.ApplyRedriveOptions()
	if err != nil {
		t.Fatalf("ApplyRedriveOptions() error = %v", err)
	}
	if empty.Actor != "" || empty.Note != "" || empty.ScrubPayload || empty.LeaseDuration != 0 {
		t.Errorf("unexpected defaults: %+v", empty)
	}

	opts, err := dlq.ApplyRedriveOptions(
		dlq.WithActor("first"),
		dlq.WithActor("second"),
		dlq.WithNote("n1"),
		dlq.WithNote("n2"),
		dlq.WithScrubPayload(false),
		dlq.WithScrubPayload(true),
		dlq.WithLeaseDuration(30*time.Second),
		dlq.WithLeaseDuration(2*time.Minute),
	)
	if err != nil {
		t.Fatalf("ApplyRedriveOptions(valid) error = %v", err)
	}
	if opts.Actor != "second" || opts.Note != "n2" || !opts.ScrubPayload || opts.LeaseDuration != 2*time.Minute {
		t.Errorf("unexpected resolved options: %+v", opts)
	}

	for _, tc := range []struct {
		name string
		opts []dlq.RedriveOption
	}{
		{"zero lease", []dlq.RedriveOption{dlq.WithLeaseDuration(0)}},
		{"negative lease", []dlq.RedriveOption{dlq.WithLeaseDuration(-time.Second)}},
		{"valid then zero lease", []dlq.RedriveOption{dlq.WithLeaseDuration(time.Minute), dlq.WithLeaseDuration(0)}},
		{"nil option", []dlq.RedriveOption{nil}},
		{"valid then nil option", []dlq.RedriveOption{dlq.WithActor("ops"), nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := dlq.ApplyRedriveOptions(tc.opts...); !errors.Is(err, dlq.ErrInvalidOption) {
				t.Errorf("ApplyRedriveOptions(%s) error = %v, want %v", tc.name, err, dlq.ErrInvalidOption)
			}
		})
	}

	res := dlq.ResolveOptions{Actor: "ops", Note: "fixed", ScrubPayload: true}
	if res.Actor != "ops" || res.Note != "fixed" || !res.ScrubPayload {
		t.Errorf("unexpected ResolveOptions: %+v", res)
	}
	dis := dlq.DiscardOptions{Actor: "sec", Note: "spam", ScrubPayload: false}
	if dis.Actor != "sec" || dis.Note != "spam" || dis.ScrubPayload {
		t.Errorf("unexpected DiscardOptions: %+v", dis)
	}
}

// UNIT-06
func TestOptions_StringBoundaries(t *testing.T) {
	values := []string{
		"",
		"   \t\n  ",
		"operateur-日本語-🔑",
		`quoted "actor" and 'single'`,
		"admin'; DROP TABLE dlq_entries;--",
	}

	for _, v := range values {
		opts, err := dlq.ApplyRedriveOptions(dlq.WithActor(v), dlq.WithNote(v))
		if err != nil {
			t.Fatalf("ApplyRedriveOptions(%q) error = %v", v, err)
		}
		if opts.Actor != v {
			t.Errorf("Actor = %q, want %q", opts.Actor, v)
		}
		if opts.Note != v {
			t.Errorf("Note = %q, want %q", opts.Note, v)
		}
	}
}

// UNIT-07
func TestNoopObserver_AllCallbacksSafe(t *testing.T) {
	var obs dlq.NoopObserver
	ctx := t.Context()

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fireAllCallbacks(ctx, obs, "noop")
		}()
	}
	wg.Wait()
}

type spyEvent struct {
	kind string
	obs  string
	data any
}

type recorderLog struct {
	mu     sync.Mutex
	events []spyEvent
}

func (l *recorderLog) add(kind, obs string, data any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, spyEvent{kind: kind, obs: obs, data: data})
}

func (l *recorderLog) snapshot() []spyEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]spyEvent, len(l.events))
	copy(out, l.events)
	return out
}

type spyObserver struct {
	name string
	log  *recorderLog
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (s *spyObserver) OnEnqueued(_ context.Context, stats dlq.EntryStats) {
	s.log.add("OnEnqueued", s.name, stats)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (s *spyObserver) OnRedriven(_ context.Context, stats dlq.ArchiveStats) {
	s.log.add("OnRedriven", s.name, stats)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (s *spyObserver) OnRedriveFailed(_ context.Context, stats dlq.RedriveFailureStats) {
	s.log.add("OnRedriveFailed", s.name, stats)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (s *spyObserver) OnResolved(_ context.Context, stats dlq.ArchiveStats) {
	s.log.add("OnResolved", s.name, stats)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (s *spyObserver) OnDiscarded(_ context.Context, stats dlq.ArchiveStats) {
	s.log.add("OnDiscarded", s.name, stats)
}

func (s *spyObserver) OnScrubbed(_ context.Context, stats dlq.ScrubStats) {
	s.log.add("OnScrubbed", s.name, stats)
}

func (s *spyObserver) OnPurged(_ context.Context, stats dlq.PurgeStats) {
	s.log.add("OnPurged", s.name, stats)
}

func fireAllCallbacks(ctx context.Context, obs dlq.Observer, queue string) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	obs.OnEnqueued(ctx, dlq.EntryStats{Queue: queue, CreatedAt: now})
	obs.OnRedriven(ctx, dlq.ArchiveStats{Queue: queue, Outcome: dlq.OutcomeRedriven, ArchivedAt: now})
	obs.OnRedriveFailed(ctx, dlq.RedriveFailureStats{Queue: queue, RedriveAttempts: 1, FailedAt: now})
	obs.OnResolved(ctx, dlq.ArchiveStats{Queue: queue, Outcome: dlq.OutcomeResolved, ArchivedAt: now})
	obs.OnDiscarded(ctx, dlq.ArchiveStats{Queue: queue, Outcome: dlq.OutcomeDiscarded, ArchivedAt: now})
	obs.OnScrubbed(ctx, dlq.ScrubStats{SubjectID: queue, EntriesScrubbed: 1, ArchiveScrubbed: 2, ScrubbedAt: now})
	obs.OnPurged(ctx, dlq.PurgeStats{OlderThan: now, PurgedAt: now, Purged: 3})
}

// UNIT-08
func TestMultiObserver_FanOutOrderAndCounts(t *testing.T) {
	log := &recorderLog{}
	a := &spyObserver{name: "A", log: log}
	b := &spyObserver{name: "B", log: log}
	c := &spyObserver{name: "C", log: log}

	multi, err := dlq.MultiObserver(a, b, c)
	if err != nil {
		t.Fatalf("MultiObserver error = %v", err)
	}
	fireAllCallbacks(t.Context(), multi, "billing")

	got := log.snapshot()
	wantKinds := []string{
		"OnEnqueued",
		"OnRedriven",
		"OnRedriveFailed",
		"OnResolved",
		"OnDiscarded",
		"OnScrubbed",
		"OnPurged",
	}
	wantNames := []string{"A", "B", "C"}
	if len(got) != len(wantKinds)*len(wantNames) {
		t.Fatalf("got %d events, want %d", len(got), len(wantKinds)*len(wantNames))
	}

	idx := 0
	for _, kind := range wantKinds {
		firstData := got[idx].data
		for _, name := range wantNames {
			ev := got[idx]
			if ev.kind != kind || ev.obs != name {
				t.Errorf("event[%d] = (%s, %s), want (%s, %s)", idx, ev.kind, ev.obs, kind, name)
			}
			if !reflect.DeepEqual(ev.data, firstData) {
				t.Errorf("event[%d] data mismatch: got %+v, want %+v", idx, ev.data, firstData)
			}
			idx++
		}
	}
}

// UNIT-09
func TestMultiObserver_FlattensNested(t *testing.T) {
	log := &recorderLog{}
	a := &spyObserver{name: "a", log: log}
	b := &spyObserver{name: "b", log: log}
	c := &spyObserver{name: "c", log: log}
	d := &spyObserver{name: "d", log: log}

	inner, err := dlq.MultiObserver(a, b)
	if err != nil {
		t.Fatalf("inner MultiObserver error = %v", err)
	}
	mid, err := dlq.MultiObserver(inner, c)
	if err != nil {
		t.Fatalf("mid MultiObserver error = %v", err)
	}
	outer, err := dlq.MultiObserver(mid, d)
	if err != nil {
		t.Fatalf("outer MultiObserver error = %v", err)
	}

	// Verify flattening via reflect on the underlying slice length.
	rv := reflect.ValueOf(outer)
	if rv.Kind() != reflect.Slice || rv.Len() != 4 {
		t.Fatalf("outer MultiObserver kind=%s len=%d, want flattened slice of len 4", rv.Kind(), rv.Len())
	}
	for i := range rv.Len() {
		elem := rv.Index(i).Interface()
		if reflect.ValueOf(elem).Kind() == reflect.Slice {
			t.Errorf("element %d is still nested multiObserver", i)
		}
	}

	outer.OnEnqueued(t.Context(), dlq.EntryStats{Queue: "flat"})
	got := log.snapshot()
	wantOrder := []string{"a", "b", "c", "d"}
	if len(got) != len(wantOrder) {
		t.Fatalf("got %d events, want %d", len(got), len(wantOrder))
	}
	for i, name := range wantOrder {
		if got[i].obs != name {
			t.Errorf("order[%d] = %q, want %q", i, got[i].obs, name)
		}
	}

	var typedNil *spyObserver
	if _, err := dlq.MultiObserver(a, typedNil); !errors.Is(err, dlq.ErrNilObserver) {
		t.Errorf("nested invalid observer error = %v, want %v", err, dlq.ErrNilObserver)
	}
}

// UNIT-10
func TestMultiObserver_RejectsInvalid(t *testing.T) {
	valid := &spyObserver{name: "valid", log: &recorderLog{}}
	var typedNil *spyObserver
	var nilSlice []dlq.Observer

	tests := []struct {
		name    string
		build   func() (dlq.Observer, error)
		wantErr error
	}{
		{"empty", func() (dlq.Observer, error) { return dlq.MultiObserver() }, dlq.ErrEmptyObservers},
		{"nil slice", func() (dlq.Observer, error) { return dlq.MultiObserver(nilSlice...) }, dlq.ErrEmptyObservers},
		{"single nil", func() (dlq.Observer, error) { return dlq.MultiObserver(nil) }, dlq.ErrNilObserver},
		{"typed nil", func() (dlq.Observer, error) { return dlq.MultiObserver(typedNil) }, dlq.ErrNilObserver},
		{"valid then nil", func() (dlq.Observer, error) { return dlq.MultiObserver(valid, nil) }, dlq.ErrNilObserver},
		{"valid then typed nil", func() (dlq.Observer, error) { return dlq.MultiObserver(valid, typedNil) }, dlq.ErrNilObserver},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.build(); !errors.Is(err, tc.wantErr) {
				t.Errorf("MultiObserver(%s) error = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

// UNIT-11
func TestMultiObserver_DefensiveCopy(t *testing.T) {
	log := &recorderLog{}
	a := &spyObserver{name: "a", log: log}
	b := &spyObserver{name: "b", log: log}
	other := &spyObserver{name: "other", log: log}

	slice := []dlq.Observer{a, b}
	multi, err := dlq.MultiObserver(slice...)
	if err != nil {
		t.Fatalf("MultiObserver error = %v", err)
	}

	slice[0] = nil
	slice[1] = other

	multi.OnEnqueued(t.Context(), dlq.EntryStats{Queue: "safe"})
	got := log.snapshot()
	if len(got) != 2 || got[0].obs != "a" || got[1].obs != "b" {
		t.Fatalf("got events %+v, want [a, b]", got)
	}
}

// UNIT-12
func TestMultiObserver_ConcurrentDispatch(t *testing.T) {
	log := &recorderLog{}
	multi, err := dlq.MultiObserver(
		&spyObserver{name: "obs1", log: log},
		&spyObserver{name: "obs2", log: log},
	)
	if err != nil {
		t.Fatalf("MultiObserver error = %v", err)
	}

	const goroutines = 32
	var wg sync.WaitGroup
	ctx := t.Context()
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fireAllCallbacks(ctx, multi, "concurrent")
		}()
	}
	wg.Wait()

	got := log.snapshot()
	wantTotal := goroutines * 7 * 2
	if len(got) != wantTotal {
		t.Fatalf("got %d total events, want %d", len(got), wantTotal)
	}
	counts := make(map[string]int)
	for _, ev := range got {
		counts[ev.obs]++
	}
	for _, name := range []string{"obs1", "obs2"} {
		if counts[name] != goroutines*7 {
			t.Errorf("%s received %d callbacks, want %d", name, counts[name], goroutines*7)
		}
	}
}

// UNIT-13
func TestObserver_ZeroPayloadLeak_TypeAudit(t *testing.T) {
	obsType := reflect.TypeFor[dlq.Observer]()
	entryType := reflect.TypeFor[dlq.Entry]()
	archiveType := reflect.TypeFor[dlq.ArchiveEntry]()
	byteSliceType := reflect.TypeFor[[]byte]()

	var inspect func(path string, rt reflect.Type, seen map[reflect.Type]bool)
	inspect = func(path string, rt reflect.Type, seen map[reflect.Type]bool) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt == entryType || rt == archiveType {
			t.Errorf("%s exposes forbidden domain type %s", path, rt)
			return
		}
		if rt.Kind() != reflect.Struct || rt == reflect.TypeFor[time.Time]() || seen[rt] {
			return
		}
		seen[rt] = true
		for i := range rt.NumField() {
			f := rt.Field(i)
			nameLower := strings.ToLower(f.Name)
			if nameLower == "payload" || nameLower == "rawpayload" {
				t.Errorf("%s field %s exposes raw payload field", path, f.Name)
			}
			if f.Type == byteSliceType {
				t.Errorf("%s field %s has forbidden []byte type", path, f.Name)
			}
			inspect(path+"."+f.Name, f.Type, seen)
		}
	}

	if obsType.NumMethod() != 7 {
		t.Fatalf("Observer has %d methods, want 7", obsType.NumMethod())
	}
	for i := range obsType.NumMethod() {
		m := obsType.Method(i)
		for j := range m.Type.NumIn() {
			in := m.Type.In(j)
			if in == reflect.TypeFor[context.Context]() {
				continue
			}
			inspect(m.Name, in, make(map[reflect.Type]bool))
		}
	}
}

// UNIT-14
func TestEntry_ValueTypesAndZeroSafety(t *testing.T) {
	values := []any{
		dlq.NewEntry{},
		dlq.Entry{},
		dlq.ArchiveEntry{},
		dlq.ListFilter{},
		dlq.ArchiveFilter{},
		dlq.QueueStats{},
		dlq.Stats{},
		dlq.ScrubResult{},
	}
	for _, v := range values {
		_ = fmt.Sprintf("%+v", v)
	}

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	arch := dlq.ArchiveEntry{
		Outcome:           dlq.OutcomeResolved,
		ArchivedAt:        now,
		Actor:             "ops",
		Note:              "manual fix",
		PayloadScrubbedAt: &now,
	}
	if arch.Outcome != dlq.OutcomeResolved || arch.ArchivedAt != now || arch.Actor != "ops" || arch.Note != "manual fix" || arch.PayloadScrubbedAt == nil || !arch.PayloadScrubbedAt.Equal(now) {
		t.Errorf("ArchiveEntry fields not preserved: %+v", arch)
	}

	nilPayload := dlq.Entry{Payload: nil}
	binPayload := dlq.Entry{Payload: []byte{0x00, 0xff, 0xfe, 0x80}}
	if nilPayload.Payload != nil {
		t.Error("expected nil Payload to remain nil")
	}
	if !bytes.Equal(binPayload.Payload, []byte{0x00, 0xff, 0xfe, 0x80}) {
		t.Errorf("binary payload corrupted: %x", binPayload.Payload)
	}

	// Validate NewEntry and Filter helpers on edge inputs.
	nilUUID := uuid.Nil()
	validEntry := dlq.NewEntry{Queue: "q", Metadata: json.RawMessage(`{"ok":true}`)}
	if err := validEntry.Validate(); err != nil {
		t.Errorf("valid NewEntry.Validate() = %v", err)
	}
	for _, bad := range []dlq.NewEntry{
		{Queue: ""},
		{Queue: "   "},
		{Queue: "q", Attempts: -1},
		{Queue: "q", ParentID: &nilUUID},
		{Queue: "q", Metadata: json.RawMessage(`{invalid`)},
	} {
		if err := bad.Validate(); !errors.Is(err, dlq.ErrInvalidEntry) {
			t.Errorf("bad NewEntry %+v error = %v, want %v", bad, err, dlq.ErrInvalidEntry)
		}
	}

	t1 := now
	t2 := now.Add(time.Minute)
	if err := (dlq.ListFilter{CreatedAfter: &t2, CreatedBefore: &t1}).Validate(); !errors.Is(err, dlq.ErrInvalidFilter) {
		t.Errorf("reversed ListFilter time range error = %v, want %v", err, dlq.ErrInvalidFilter)
	}
	if err := (dlq.ArchiveFilter{Outcome: "bogus"}).Validate(); !errors.Is(err, dlq.ErrInvalidOutcome) || !errors.Is(err, dlq.ErrInvalidFilter) {
		t.Errorf("invalid ArchiveFilter outcome error = %v, want ErrInvalidFilter & ErrInvalidOutcome", err)
	}
}

func TestMultiObserver_ParentIDIsolation(t *testing.T) {
	orig := mustUUID(t, "11111111-1111-4111-8111-111111111111")
	tampered := mustUUID(t, "99999999-9999-4999-8999-999999999999")
	parent := orig

	first := &parentIDSpy{mutateTo: &tampered}
	second := &parentIDSpy{}
	multi, err := dlq.MultiObserver(first, second)
	if err != nil {
		t.Fatalf("MultiObserver: %v", err)
	}

	multi.OnEnqueued(t.Context(), dlq.EntryStats{Queue: "q", ParentID: &parent})
	if second.sawParent != orig {
		t.Fatalf("second observer saw mutated ParentID %s, want %s", second.sawParent, orig)
	}
	if parent != orig {
		t.Fatalf("caller ParentID was mutated to %s, want %s", parent, orig)
	}

	parent2 := orig
	first2 := &parentIDSpy{mutateTo: &tampered}
	second2 := &parentIDSpy{}
	multi2, err := dlq.MultiObserver(first2, second2)
	if err != nil {
		t.Fatalf("MultiObserver: %v", err)
	}
	multi2.OnRedriven(t.Context(), dlq.ArchiveStats{Queue: "q", ParentID: &parent2})
	if second2.sawParent != orig {
		t.Fatalf("OnRedriven: second observer saw mutated ParentID %s, want %s", second2.sawParent, orig)
	}
	multi2.OnResolved(t.Context(), dlq.ArchiveStats{Queue: "q", ParentID: &parent2})
	if second2.sawParent != orig {
		t.Fatalf("OnResolved: second observer saw mutated ParentID %s, want %s", second2.sawParent, orig)
	}
	multi2.OnDiscarded(t.Context(), dlq.ArchiveStats{Queue: "q", ParentID: &parent2})
	if second2.sawParent != orig {
		t.Fatalf("OnDiscarded: second observer saw mutated ParentID %s, want %s", second2.sawParent, orig)
	}
}

type parentIDSpy struct {
	dlq.NoopObserver
	mutateTo  *uuid.UUID
	sawParent uuid.UUID
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (p *parentIDSpy) OnEnqueued(_ context.Context, stats dlq.EntryStats) {
	p.capture(stats.ParentID)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (p *parentIDSpy) OnRedriven(_ context.Context, stats dlq.ArchiveStats) {
	p.capture(stats.ParentID)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (p *parentIDSpy) OnResolved(_ context.Context, stats dlq.ArchiveStats) {
	p.capture(stats.ParentID)
}

//nolint:gocritic // hugeParam: implements dlq.Observer value snapshot signature
func (p *parentIDSpy) OnDiscarded(_ context.Context, stats dlq.ArchiveStats) {
	p.capture(stats.ParentID)
}

func (p *parentIDSpy) capture(id *uuid.UUID) {
	if id != nil {
		p.sawParent = *id
		if p.mutateTo != nil {
			*id = *p.mutateTo
		}
	}
}
