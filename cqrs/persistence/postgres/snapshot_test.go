package postgres_test

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/store"
)

type fakeNetError struct {
	msg string
}

func (e fakeNetError) Error() string   { return e.msg }
func (e fakeNetError) Timeout() bool   { return true }
func (e fakeNetError) Temporary() bool { return true }

type failingSnapshotCodec struct {
	base      snapshot.Codec[accountState]
	encodeErr error
}

func (c failingSnapshotCodec) Encode(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, state accountState) ([]byte, error) {
	if c.encodeErr != nil {
		return nil, c.encodeErr
	}
	return c.base.Encode(ctx, tx, meta, state)
}

func (c failingSnapshotCodec) Decode(ctx context.Context, tx pgx.Tx, meta snapshot.PayloadMeta, data []byte) (accountState, error) {
	return c.base.Decode(ctx, tx, meta, data)
}

type depositCmd struct {
	id     string
	amount int
}

func depositID(c depositCmd) string { return c.id }

func decideDeposit(_ accountState, c depositCmd) ([]any, error) {
	if c.amount < 0 {
		return nil, errors.New("negative deposit")
	}
	if c.amount == 0 {
		return nil, nil
	}
	return []any{orderAdded{Delta: c.amount}}, nil
}

type typedNilSnapshotStore struct{ snapshot.Store }
type typedNilSnapshotCodec struct{ snapshot.Codec[accountState] }
type typedNilTransformer struct{ snapshot.PayloadTransformer }

func mustEveryNEvents(t *testing.T, n int64) snapshot.Policy {
	t.Helper()
	policy, err := snapshot.EveryNEvents(n)
	if err != nil {
		t.Fatalf("EveryNEvents(%d): %v", n, err)
	}
	return policy
}

func baseSnapAdapterCfg(
	t *testing.T,
	db *spyDB,
	s *spyStore,
	snapStore snapshot.Store,
) postgres.SnapshotAdapterConfig[accountState, any] {
	t.Helper()
	return postgres.SnapshotAdapterConfig[accountState, any]{
		Decider: accountDecider(),
		EventRepository: postgres.EventRepositoryConfig[any]{
			DB:         db,
			EventStore: s,
			StreamType: "Account",
			Codec:      jsonAccountCodec(),
		},
		Snapshot: postgres.SnapshotConfig[accountState]{
			Store:         snapStore,
			Codec:         snapshot.JSON[accountState](),
			SchemaVersion: 1,
			Policy:        mustEveryNEvents(t, 3),
		},
	}
}

func TestNewSnapshotAdapter_ValidationAndDefensiveCopies(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	var (
		nilDB          *spyDB
		nilSnapStore   *typedNilSnapshotStore
		nilSnapCodec   *typedNilSnapshotCodec
		nilTransformer *typedNilTransformer
	)

	cases := []struct {
		name      string
		mutate    func(*postgres.SnapshotAdapterConfig[accountState, any])
		wantErr   error
		errSubstr string
	}{
		{
			name:    "nil db",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.EventRepository.DB = nil },
			wantErr: postgres.ErrNilDB,
		},
		{
			name:    "typed-nil db",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.EventRepository.DB = nilDB },
			wantErr: postgres.ErrNilDB,
		},
		{
			name:    "nil event store",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.EventRepository.EventStore = nil },
			wantErr: postgres.ErrNilEventStore,
		},
		{
			name: "nil stream reader",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.EventRepository.EventStore = splitEventStore{es: s}
			},
			wantErr: postgres.ErrNilStreamReader,
		},
		{
			name:    "blank stream type",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.EventRepository.StreamType = " " },
			wantErr: postgres.ErrEmptyStreamType,
		},
		{
			name:    "nil event codec",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.EventRepository.Codec = nil },
			wantErr: postgres.ErrNilCodec,
		},
		{
			name:    "nil decider initial",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Decider.Initial = nil },
			wantErr: persistence.ErrNilInitial,
		},
		{
			name:    "nil decider evolve",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Decider.Evolve = nil },
			wantErr: persistence.ErrNilEvolve,
		},
		{
			name:    "nil snapshot store",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Snapshot.Store = nil },
			wantErr: postgres.ErrNilSnapshotStore,
		},
		{
			name:    "typed-nil snapshot store",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Snapshot.Store = nilSnapStore },
			wantErr: postgres.ErrNilSnapshotStore,
		},
		{
			name:    "nil snapshot codec",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Snapshot.Codec = nil },
			wantErr: postgres.ErrNilSnapshotCodec,
		},
		{
			name:    "typed-nil snapshot codec",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Snapshot.Codec = nilSnapCodec },
			wantErr: postgres.ErrNilSnapshotCodec,
		},
		{
			name:    "nil snapshot policy",
			mutate:  func(c *postgres.SnapshotAdapterConfig[accountState, any]) { c.Snapshot.Policy = nil },
			wantErr: postgres.ErrNilSnapshotPolicy,
		},
		{
			name: "nil transformer",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.Snapshot.Transformers = []snapshot.PayloadTransformer{nil}
			},
			wantErr: postgres.ErrNilPayloadTransformer,
		},
		{
			name: "typed-nil transformer",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.Snapshot.Transformers = []snapshot.PayloadTransformer{nilTransformer}
			},
			wantErr: postgres.ErrNilPayloadTransformer,
		},
		{
			name: "invalid schema version",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.Snapshot.SchemaVersion = 0
			},
			errSubstr: "schema version must be >= 1",
		},
		{
			name: "invalid upcaster version",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.Snapshot.SchemaVersion = 1
				c.Snapshot.Upcasters = map[int]snapshot.Upcaster{1: func(_ int, b []byte) ([]byte, error) { return b, nil }}
			},
			errSubstr: "upcaster source schema version",
		},
		{
			name: "best-effort without logger or callback",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				c.Snapshot.BestEffortSnapshotSave = true
			},
			wantErr: postgres.ErrBestEffortSnapshotRequiresSink,
		},
		{
			name: "best-effort with typed-nil logger and nil callback",
			mutate: func(c *postgres.SnapshotAdapterConfig[accountState, any]) {
				var nilLog *spyLogger
				c.Snapshot.BestEffortSnapshotSave = true
				c.Snapshot.Logger = nilLog
			},
			wantErr: postgres.ErrBestEffortSnapshotRequiresSink,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := baseSnapAdapterCfg(t, db, s, snapStore)
			tc.mutate(&cfg)
			_, err := postgres.NewSnapshotAdapter(cfg)
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.errSubstr != "" && (err == nil || !strings.Contains(err.Error(), tc.errSubstr)) {
				t.Fatalf("err = %v, want substr %q", err, tc.errSubstr)
			}
		})
	}

	// Defensive copy of Upcasters and Transformers against caller mutation after construction.
	upcasters := map[int]snapshot.Upcaster{
		1: func(_ int, b []byte) ([]byte, error) { return b, nil },
	}
	gzipTransformer, err := snapshot.Gzip()
	if err != nil {
		t.Fatalf("snapshot.Gzip: %v", err)
	}
	transformers := []snapshot.PayloadTransformer{gzipTransformer}
	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.SchemaVersion = 2
	cfg.Snapshot.Upcasters = upcasters
	cfg.Snapshot.Transformers = transformers
	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatalf("NewSnapshotAdapter: %v", err)
	}
	upcasters[1] = nil
	transformers[0] = nil

	h := persistence.MustNewCommandHandler(adapter, depositID, decideDeposit)
	if err := h.Handle(context.Background(), depositCmd{id: "acc-copy", amount: 5}); err != nil {
		t.Fatalf("Handle after caller slice/map mutation: %v", err)
	}
}

func TestSnapshotAdapter_NarrowLifecycleBatchDecodeAndDeltaReplay(t *testing.T) {
	t.Parallel()

	type ctxKey struct{}
	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)

	baseCodec := jsonAccountCodec()
	var seenDecodeCtxVals []string
	var decodeBatchSizes []int
	var decodeDBs []postgres.DBTX
	var evolveCalls int
	decider := persistence.Decider[accountState, any]{
		Initial: accountDecider().Initial,
		Evolve: func(st accountState, ev any) accountState {
			evolveCalls++
			return accountDecider().Evolve(st, ev)
		},
	}

	var projSeen []store.PersistedEvent
	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Decider = decider
	cfg.EventRepository.Codec = postgres.FuncEventCodec[any]{
		EncodeFunc: baseCodec.Encode,
		DecodeFunc: func(ctx context.Context, exec postgres.DBTX, pes []store.PersistedEvent) ([]any, error) {
			if v, ok := ctx.Value(ctxKey{}).(string); ok {
				seenDecodeCtxVals = append(seenDecodeCtxVals, v)
			}
			decodeBatchSizes = append(decodeBatchSizes, len(pes))
			decodeDBs = append(decodeDBs, exec)
			return baseCodec.Decode(ctx, exec, pes)
		},
	}
	cfg.EventRepository.Projections = []postgres.Projection{
		postgres.ProjectionFunc(func(_ context.Context, _ pgx.Tx, ev store.PersistedEvent) error {
			projSeen = append(projSeen, ev)
			return nil
		}),
	}
	cfg.Snapshot.Version = func(st accountState) int64 { return st.Version }

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatalf("NewSnapshotAdapter: %v", err)
	}

	h := persistence.MustNewCommandHandler(adapter, depositID, func(st accountState, c depositCmd) ([]any, error) {
		db.recordTimeline("decide")
		return decideDeposit(st, c)
	})

	ctx := context.WithValue(context.Background(), ctxKey{}, "req-ctx")
	// 1: below snapshot threshold (3) -> zero snapshot Put and zero wasted nextState fold.
	if err := h.Handle(ctx, depositCmd{id: "acc-1", amount: 10}); err != nil {
		t.Fatalf("cmd 1: %v", err)
	}
	if snapStore.putCalls != 0 || evolveCalls != 0 {
		t.Fatalf("after cmd 1: putCalls=%d evolveCalls=%d, want 0/0", snapStore.putCalls, evolveCalls)
	}
	wantTimeline := []string{
		"read_tx:begin", "snapshot:get", "store:read", "read_tx:commit",
		"decide",
		"write_tx:begin", "store:append", "write_tx:commit",
	}
	if !slices.Equal(db.snapshotTimeline(), wantTimeline) {
		t.Fatalf("timeline = %v, want %v", db.snapshotTimeline(), wantTimeline)
	}

	// Zero-event decision triggers only read_tx, zero write_tx.
	if err := h.Handle(ctx, depositCmd{id: "acc-1", amount: 0}); err != nil {
		t.Fatalf("cmd noop: %v", err)
	}
	if db.txCount() != 3 { // 2 from cmd 1 + 1 read_tx from noop
		t.Fatalf("txCount after noop = %d, want 3", db.txCount())
	}

	// 2nd write -> version 2, still no snapshot.
	if err := h.Handle(ctx, depositCmd{id: "acc-1", amount: 20}); err != nil {
		t.Fatalf("cmd 2: %v", err)
	}
	if snapStore.putCalls != 0 {
		t.Fatalf("after cmd 2: putCalls=%d, want 0", snapStore.putCalls)
	}

	// 3rd write -> crosses EveryNEvents(3) -> saves snapshot at v3 without redundant store:read (SkipStreamVerification: true).
	if err := h.Handle(ctx, depositCmd{id: "acc-1", amount: 30}); err != nil {
		t.Fatalf("cmd 3: %v", err)
	}
	if snapStore.putCalls != 1 {
		t.Fatalf("after cmd 3: putCalls=%d, want 1", snapStore.putCalls)
	}
	snapRow, ok := snapStore.latest("Account", "acc-1", 1)
	if !ok || snapRow.StreamVersion != 3 {
		t.Fatalf("saved snap = (%+v, %v), want StreamVersion=3", snapRow, ok)
	}

	// 4th write loads snapshot v3 (zero events replayed) + appends v4, leaving snapshot at v3.
	if err := h.Handle(ctx, depositCmd{id: "acc-1", amount: 40}); err != nil {
		t.Fatalf("cmd 4: %v", err)
	}
	// 5th write reloads snapshot v3 + replays delta v4 (verifying batch EventCodec.Decode received ctx & live read_tx!).
	seenDecodeCtxVals = nil
	decodeBatchSizes = nil
	decodeDBs = nil
	var sawBalanceBefore int
	hCheck := persistence.MustNewCommandHandler(adapter, depositID, func(st accountState, c depositCmd) ([]any, error) {
		sawBalanceBefore = st.Balance
		return decideDeposit(st, c)
	})
	if err := hCheck.Handle(ctx, depositCmd{id: "acc-1", amount: 50}); err != nil {
		t.Fatalf("cmd 5: %v", err)
	}
	if sawBalanceBefore != 100 {
		t.Fatalf("loaded balance from snap v3 + delta v4 = %d, want 100", sawBalanceBefore)
	}
	if !slices.Equal(seenDecodeCtxVals, []string{"req-ctx"}) || !slices.Equal(decodeBatchSizes, []int{1}) || decodeDBs[0] == nil {
		t.Fatalf("EventCodec.Decode calls = (ctx=%v sizes=%v dbs=%v)", seenDecodeCtxVals, decodeBatchSizes, decodeDBs)
	}
	if len(projSeen) != 5 {
		t.Fatalf("projSeen=%d, want 5", len(projSeen))
	}

	// Explicit snapshot.Never() loads existing snapshots without writing new ones.
	neverCfg := cfg
	neverCfg.Snapshot.Policy = snapshot.Never()
	neverAdapter, err := postgres.NewSnapshotAdapter(neverCfg)
	if err != nil {
		t.Fatalf("neverAdapter: %v", err)
	}
	putsBefore := snapStore.putCalls
	if err := persistence.MustNewCommandHandler(neverAdapter, depositID, decideDeposit).
		Handle(ctx, depositCmd{id: "acc-1", amount: 1}); err != nil {
		t.Fatalf("never handle: %v", err)
	}
	if snapStore.putCalls != putsBefore {
		t.Fatalf("Never policy should not save snapshots")
	}
}

func TestSnapshotAdapter_UpcasterAndFallbackTransformers(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	ctx := context.Background()

	// Seed v1..v3 events + compressed schema v1 snapshot with legacy field name.
	narrowEV, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB: db, EventStore: s, StreamType: "Account", Codec: jsonAccountCodec(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := narrowEV.Append(ctx, "acc-up", 0, []any{
		orderAdded{Delta: 10},
		orderAdded{Delta: 15},
		orderAdded{Delta: 25},
	}); err != nil {
		t.Fatalf("seed events: %v", err)
	}

	gzip, err := snapshot.Gzip()
	if err != nil {
		t.Fatalf("snapshot.Gzip: %v", err)
	}
	v1Compressed, err := gzip.Transform(ctx, nil, snapshot.PayloadMeta{
		StreamType:    "Account",
		StreamID:      "acc-up",
		StreamVersion: 3,
		SchemaVersion: 1,
	}, []byte(`{"id":"acc-up","legacy_balance":50,"version":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := snapStore.Put(ctx, nil, &snapshot.Snapshot{
		StreamType:    "Account",
		StreamID:      "acc-up",
		StreamVersion: 3,
		SchemaVersion: 1,
		Payload:       v1Compressed,
	}); err != nil {
		t.Fatal(err)
	}

	var rejectedReasons []string
	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.SchemaVersion = 2
	cfg.Snapshot.Policy = mustEveryNEvents(t, 4)
	cfg.Snapshot.Transformers = []snapshot.PayloadTransformer{gzip}
	cfg.Snapshot.Upcasters = map[int]snapshot.Upcaster{
		1: func(_ int, raw []byte) ([]byte, error) {
			return []byte(strings.ReplaceAll(string(raw), `"legacy_balance"`, `"balance"`)), nil
		},
	}
	cfg.Snapshot.OnSnapshotRejected = func(_ context.Context, _ string, reason string, _ error) {
		rejectedReasons = append(rejectedReasons, reason)
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatalf("NewSnapshotAdapter v2: %v", err)
	}

	var seenBal int
	h := persistence.MustNewCommandHandler(adapter, depositID, func(st accountState, c depositCmd) ([]any, error) {
		seenBal = st.Balance
		return decideDeposit(st, c)
	})
	if err := h.Handle(ctx, depositCmd{id: "acc-up", amount: 5}); err != nil {
		t.Fatalf("Handle upcasted: %v", err)
	}
	if seenBal != 50 {
		t.Fatalf("upcasted snapshot balance = %d, want 50", seenBal)
	}

	// Corrupt v1 snapshot: FailOnCorruptSnapshot=true aborts loudly before decide;
	// FailOnCorruptSnapshot=false falls back to full replay, triggers callback, and heals v2 snapshot.
	snapStore.snaps[streamKey("Account", "acc-up")][1] = snapshot.Snapshot{
		StreamType:    "Account",
		StreamID:      "acc-up",
		StreamVersion: 3,
		SchemaVersion: 1,
		Payload:       []byte("not-gzip"),
	}
	strictCfg := cfg
	strictCfg.Snapshot.FailOnCorruptSnapshot = true
	strictAdapter, err := postgres.NewSnapshotAdapter(strictCfg)
	if err != nil {
		t.Fatal(err)
	}
	strictH := persistence.MustNewCommandHandler(strictAdapter, depositID, decideDeposit)
	if err := strictH.Handle(ctx, depositCmd{id: "acc-up", amount: 5}); err == nil {
		t.Fatal("expected error with FailOnCorruptSnapshot=true on corrupt snapshot")
	}

	if err := h.Handle(ctx, depositCmd{id: "acc-up", amount: 5}); err != nil {
		t.Fatalf("Handle corrupt fallback: %v", err)
	}
	if seenBal != 55 || len(rejectedReasons) == 0 {
		t.Fatalf("fallback balance=%d reasons=%v, want 55 and non-empty", seenBal, rejectedReasons)
	}
	if healed, ok := snapStore.latest("Account", "acc-up", 2); !ok || healed.StreamVersion != 5 {
		t.Fatalf("expected healed schema v2 snapshot at StreamVersion 5, got (%+v, %v)", healed, ok)
	}
	if err := strictH.Handle(ctx, depositCmd{id: "acc-up", amount: 5}); err != nil {
		t.Fatalf("strict mode should succeed once v2 snapshot healed: %v", err)
	}
}

func TestSnapshotAdapter_SavepointIsolationErrorsAndOCCRetry(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	codecErr := errors.New("snapshot codec transient failure")
	customFatalErr := errors.New("encryption key destroyed")
	logger := &spyLogger{}
	ctx := context.Background()

	// Default zero-value config fails loudly and rolls back outer write tx cleanly.
	defaultCfg := baseSnapAdapterCfg(t, db, s, snapStore)
	defaultCfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	defaultCfg.Snapshot.Codec = failingSnapshotCodec{base: snapshot.JSON[accountState](), encodeErr: codecErr}
	defaultAdapter, err := postgres.NewSnapshotAdapter(defaultCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := persistence.MustNewCommandHandler(defaultAdapter, depositID, decideDeposit).
		Handle(ctx, depositCmd{id: "acc-default-fail", amount: 10}); !errors.Is(err, codecErr) {
		t.Fatalf("default config error = %v, want %v", err, codecErr)
	}
	if defaultTx := db.txs[len(db.txs)-1]; defaultTx.committed || !defaultTx.rolledBack {
		t.Fatalf("default fail-loud tx state: committed=%v rolledBack=%v, want false/true",
			defaultTx.committed, defaultTx.rolledBack)
	}

	var (
		saveErrCount int
		saveErrVer   int64
	)
	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	cfg.Snapshot.BestEffortSnapshotSave = true
	cfg.Snapshot.Logger = logger
	cfg.Snapshot.OnSnapshotSaveError = func(_ context.Context, _ string, ver int64, err error) {
		if err != nil {
			saveErrCount++
			saveErrVer = ver
		}
	}
	cfg.Snapshot.IsFatalError = func(err error) bool {
		return errors.Is(err, customFatalErr)
	}
	cfg.Snapshot.Codec = failingSnapshotCodec{base: snapshot.JSON[accountState](), encodeErr: codecErr}

	bestEffortAdapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hBestEffort := persistence.MustNewCommandHandler(bestEffortAdapter, depositID, decideDeposit)
	if err := hBestEffort.Handle(ctx, depositCmd{id: "acc-sp", amount: 10}); err != nil {
		t.Fatalf("best-effort non-fatal codec failure should commit events, got err=%v", err)
	}
	if saveErrCount != 1 || saveErrVer != 1 || len(logger.errors) != 1 {
		t.Fatalf("saveErrCount=%d ver=%d logs=%d, want 1/1/1", saveErrCount, saveErrVer, len(logger.errors))
	}
	if got := len(s.streams[streamKey("Account", "acc-sp")]); got != 1 {
		t.Fatalf("events persisted = %d, want 1", got)
	}
	// Outer write tx committed while savepoint rolled back cleanly.
	writeTx := db.txs[len(db.txs)-1]
	if !writeTx.committed || writeTx.rolledBack || !writeTx.subTxs[0].rolledBack {
		t.Fatalf("unexpected tx/subTx states: committed=%v rolledBack=%v subRolledBack=%v",
			writeTx.committed, writeTx.rolledBack, writeTx.subTxs[0].rolledBack)
	}

	// Best-effort with valid codec and typed-nil logger skips logging without panicking.
	var nilLog *spyLogger
	typedNilLogCfg := cfg
	typedNilLogCfg.Snapshot.Logger = nilLog
	typedNilLogAdapter, err := postgres.NewSnapshotAdapter(typedNilLogCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := persistence.MustNewCommandHandler(typedNilLogAdapter, depositID, decideDeposit).
		Handle(ctx, depositCmd{id: "acc-sp-nillog", amount: 10}); err != nil {
		t.Fatalf("best-effort with typed-nil logger and callback failed: %v", err)
	}
	if saveErrCount != 2 {
		t.Fatalf("saveErrCount=%d, want 2", saveErrCount)
	}

	// Best-effort STILL propagates fatal context, pgx/pgconn, PgError, ConnectError, net.Error, and IsFatalError.
	fatalCfg := cfg
	fatalCfg.Snapshot.Codec = snapshot.JSON[accountState]()
	fatalAdapter, err := postgres.NewSnapshotAdapter(fatalCfg)
	if err != nil {
		t.Fatal(err)
	}
	hFatal := persistence.MustNewCommandHandler(fatalAdapter, depositID, decideDeposit)

	fatalCases := []struct {
		name string
		err  error
	}{
		{name: "context canceled", err: context.Canceled},
		{name: "context deadline exceeded", err: context.DeadlineExceeded},
		{name: "pgx ErrTxClosed", err: pgx.ErrTxClosed},
		{name: "pgx ErrTxCommitRollback", err: pgx.ErrTxCommitRollback},
		{name: "pgconn ErrConnClosed", err: pgconn.ErrConnClosed},
		{name: "PgError 40001", err: &pgconn.PgError{Code: "40001", Message: "serialization_failure"}},
		{name: "PgError 40P01", err: &pgconn.PgError{Code: "40P01", Message: "deadlock_detected"}},
		{name: "ConnectError", err: &pgconn.ConnectError{}},
		{name: "net.Error", err: fakeNetError{msg: "i/o timeout"}},
		{name: "custom IsFatalError", err: customFatalErr},
	}
	saveErrBefore := saveErrCount
	logsBefore := len(logger.errors)
	for _, tc := range fatalCases {
		snapStore.putErr = tc.err
		gotErr := hFatal.Handle(ctx, depositCmd{id: "acc-fatal-" + tc.name, amount: 5})
		if gotErr == nil {
			t.Fatalf("%s: expected fatal error to propagate, got nil", tc.name)
		}
		var netTarget net.Error
		switch tc.err.(type) {
		case *pgconn.PgError:
			var pgErr *pgconn.PgError
			if !errors.As(gotErr, &pgErr) {
				t.Fatalf("%s: gotErr=%v, want *pgconn.PgError", tc.name, gotErr)
			}
		case *pgconn.ConnectError:
			var connErr *pgconn.ConnectError
			if !errors.As(gotErr, &connErr) {
				t.Fatalf("%s: gotErr=%v, want *pgconn.ConnectError", tc.name, gotErr)
			}
		default:
			if errors.As(tc.err, &netTarget) {
				var gotNet net.Error
				if !errors.As(gotErr, &gotNet) {
					t.Fatalf("%s: gotErr=%v, want net.Error", tc.name, gotErr)
				}
			} else if !errors.Is(gotErr, tc.err) {
				t.Fatalf("%s: gotErr=%v, want errors.Is(%v)", tc.name, gotErr, tc.err)
			}
		}
		tx := db.txs[len(db.txs)-1]
		if tx.committed || !tx.rolledBack {
			t.Fatalf("%s: outer tx should roll back (committed=%v rolledBack=%v)", tc.name, tx.committed, tx.rolledBack)
		}
	}
	if saveErrCount != saveErrBefore || len(logger.errors) != logsBefore {
		t.Fatalf("fatal errors must not invoke best-effort sink/logger: saveErr=%d->%d logs=%d->%d",
			saveErrBefore, saveErrCount, logsBefore, len(logger.errors))
	}

	// Fatal error also joins non-ErrTxClosed rollback error.
	snapStore.putErr = customFatalErr
	rbErr := errors.New("sp fatal rollback failed")
	db.nextSubRollbackEr = rbErr
	if gotErr := hFatal.Handle(ctx, depositCmd{id: "acc-fatal-rb", amount: 5}); !errors.Is(gotErr, customFatalErr) || !errors.Is(gotErr, rbErr) {
		t.Fatalf("expected joined fatal + rollback error, got %v", gotErr)
	}

	// State version mismatch fails loudly even in best-effort mode without opening a savepoint.
	verMismatchCfg := fatalCfg
	verMismatchCfg.Snapshot.Version = func(accountState) int64 { return 999 }
	verMismatchAdapter, err := postgres.NewSnapshotAdapter(verMismatchCfg)
	if err != nil {
		t.Fatal(err)
	}
	snapStore.putErr = nil
	if gotErr := persistence.MustNewCommandHandler(verMismatchAdapter, depositID, decideDeposit).
		Handle(ctx, depositCmd{id: "acc-ver-mismatch", amount: 5}); gotErr == nil || !strings.Contains(gotErr.Error(), "does not match save version") {
		t.Fatalf("expected version mismatch error in best-effort mode, got %v", gotErr)
	}
	if lastTx := db.txs[len(db.txs)-1]; len(lastTx.subTxs) != 0 || lastTx.committed || !lastTx.rolledBack {
		t.Fatalf("version mismatch should fail before opening savepoint: subTxs=%d committed=%v rolledBack=%v",
			len(lastTx.subTxs), lastTx.committed, lastTx.rolledBack)
	}

	// Savepoint begin/rollback failures always propagate.
	snapStore.putErr = errors.New("put boom")
	db.nextSubBeginErr = errors.New("sp begin failed")
	if err := hBestEffort.Handle(ctx, depositCmd{id: "acc-sp", amount: 5}); err == nil {
		t.Fatal("expected subBeginErr to fail tx")
	}

	db.nextSubRollbackEr = errors.New("sp rollback failed")
	if err := hBestEffort.Handle(ctx, depositCmd{id: "acc-sp", amount: 5}); err == nil {
		t.Fatal("expected subRollbackErr to fail tx")
	}

	// IsFatalError is forwarded to snapshot.Repository.Load (aborts without corrupt fallback).
	snapStore.putErr = nil
	snapStore.snaps[streamKey("Account", "acc-load-fatal")] = map[int]snapshot.Snapshot{
		1: {StreamType: "Account", StreamID: "acc-load-fatal", StreamVersion: 1, SchemaVersion: 1, Payload: []byte("{}")},
	}
	loadFatalCfg := fatalCfg
	loadFatalCfg.Snapshot.Codec = failingSnapshotCodec{base: snapshot.JSON[accountState]()}
	loadFatalCfg.Snapshot.Transformers = []snapshot.PayloadTransformer{errTransformer{err: customFatalErr}}
	loadFatalAdapter, err := postgres.NewSnapshotAdapter(loadFatalCfg)
	if err != nil {
		t.Fatal(err)
	}
	if gotErr := persistence.MustNewCommandHandler(loadFatalAdapter, depositID, decideDeposit).
		Handle(ctx, depositCmd{id: "acc-load-fatal", amount: 5}); !errors.Is(gotErr, customFatalErr) {
		t.Fatalf("expected IsFatalError to propagate on Load, got %v", gotErr)
	}

	// OCC conflict wraps persistence.ErrConcurrencyConflict & store.ErrOptimisticConcurrency,
	// skips snapshot save on the conflicted attempt, and retries cleanly via RetryMiddleware.
	atomicCfg := baseSnapAdapterCfg(t, db, s, snapStore)
	atomicCfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	atomicAdapter, err := postgres.NewSnapshotAdapter(atomicCfg)
	if err != nil {
		t.Fatal(err)
	}
	snapStore.putErr = nil
	s.failOnceOCC = 1
	beforePuts := snapStore.putCalls
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 2,
		RetryIf:     postgres.IsConcurrencyConflict,
	})
	if err != nil {
		t.Fatal(err)
	}
	bus, err := command.NewBus(command.WithMiddleware(retryMW))
	if err != nil {
		t.Fatal(err)
	}
	command.MustRegister(bus, persistence.MustNewCommandHandler(atomicAdapter, depositID, decideDeposit))
	if err := bus.Dispatch(ctx, depositCmd{id: "acc-occ", amount: 7}); err != nil {
		t.Fatalf("OCC retry dispatch failed: %v", err)
	}
	if snapStore.putCalls != beforePuts+1 {
		t.Fatalf("expected exactly 1 snapshot Put after OCC retry, got delta=%d", snapStore.putCalls-beforePuts)
	}
}

type errTransformer struct {
	transformErr error
	err          error
}

func (t errTransformer) Transform(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, data []byte) ([]byte, error) {
	if t.transformErr != nil {
		return nil, t.transformErr
	}
	return data, nil
}

func (t errTransformer) Restore(_ context.Context, _ pgx.Tx, _ snapshot.PayloadMeta, _ []byte) ([]byte, error) {
	return nil, t.err
}

func TestSnapshotAdapter_BestEffortPropagatesPlainStorePutError(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	plainStoreErr := errors.New("store failure")
	snapStore.putErr = plainStoreErr
	logger := &spyLogger{}
	var saveErrCount int

	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	cfg.Snapshot.BestEffortSnapshotSave = true
	cfg.Snapshot.Logger = logger
	cfg.Snapshot.OnSnapshotSaveError = func(_ context.Context, _ string, _ int64, _ error) {
		saveErrCount++
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	gotErr := persistence.MustNewCommandHandler(adapter, depositID, decideDeposit).
		Handle(context.Background(), depositCmd{id: "acc-put-err", amount: 5})
	if !errors.Is(gotErr, plainStoreErr) {
		t.Fatalf("gotErr = %v, want errors.Is(%v)", gotErr, plainStoreErr)
	}
	if !strings.Contains(gotErr.Error(), "failed to put snapshot: store failure") {
		t.Fatalf("gotErr = %q, want context %q", gotErr.Error(), "failed to put snapshot: store failure")
	}
	if saveErrCount != 0 || len(logger.errors) != 0 {
		t.Fatalf("store.Put error must not invoke best-effort sink/logger: saveErr=%d logs=%d",
			saveErrCount, len(logger.errors))
	}
	tx := db.txs[len(db.txs)-1]
	if tx.committed || !tx.rolledBack || len(tx.subTxs) != 1 || !tx.subTxs[0].rolledBack {
		t.Fatalf("expected outer tx and savepoint rolled back: committed=%v rolledBack=%v subTxs=%d",
			tx.committed, tx.rolledBack, len(tx.subTxs))
	}
}

func TestSnapshotAdapter_BestEffortIsolatesNonFatalTransformError(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	transformErr := errors.New("transform transient failure")
	logger := &spyLogger{}
	var (
		saveErrCount int
		saveErrVer   int64
		capturedErr  error
	)

	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	cfg.Snapshot.BestEffortSnapshotSave = true
	cfg.Snapshot.Logger = logger
	cfg.Snapshot.Transformers = []snapshot.PayloadTransformer{errTransformer{transformErr: transformErr}}
	cfg.Snapshot.OnSnapshotSaveError = func(_ context.Context, _ string, ver int64, err error) {
		saveErrCount++
		saveErrVer = ver
		capturedErr = err
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := persistence.MustNewCommandHandler(adapter, depositID, decideDeposit).
		Handle(context.Background(), depositCmd{id: "acc-tr-err", amount: 10}); err != nil {
		t.Fatalf("best-effort non-fatal transform error should commit events, got err=%v", err)
	}
	if saveErrCount != 1 || saveErrVer != 1 || !errors.Is(capturedErr, transformErr) || len(logger.errors) != 1 {
		t.Fatalf("saveErrCount=%d ver=%d capturedErr=%v logs=%d, want 1/1/%v/1",
			saveErrCount, saveErrVer, capturedErr, len(logger.errors), transformErr)
	}
	if got := len(s.streams[streamKey("Account", "acc-tr-err")]); got != 1 {
		t.Fatalf("events persisted = %d, want 1", got)
	}
	tx := db.txs[len(db.txs)-1]
	if !tx.committed || tx.rolledBack || len(tx.subTxs) != 1 || !tx.subTxs[0].rolledBack {
		t.Fatalf("unexpected tx/subTx states: committed=%v rolledBack=%v subTxs=%d",
			tx.committed, tx.rolledBack, len(tx.subTxs))
	}
}

func TestSnapshotAdapter_FatalSaveErrorOmitsErrTxClosedRollback(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	customFatalErr := errors.New("fatal save failure")
	snapStore.putErr = customFatalErr
	db.nextSubRollbackEr = pgx.ErrTxClosed
	logger := &spyLogger{}
	var saveErrCount int

	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	cfg.Snapshot.BestEffortSnapshotSave = true
	cfg.Snapshot.Logger = logger
	cfg.Snapshot.OnSnapshotSaveError = func(_ context.Context, _ string, _ int64, _ error) {
		saveErrCount++
	}
	cfg.Snapshot.IsFatalError = func(err error) bool {
		return errors.Is(err, customFatalErr)
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	gotErr := persistence.MustNewCommandHandler(adapter, depositID, decideDeposit).
		Handle(context.Background(), depositCmd{id: "acc-fatal-txclosed-rb", amount: 5})
	if !errors.Is(gotErr, customFatalErr) {
		t.Fatalf("gotErr = %v, want errors.Is(%v)", gotErr, customFatalErr)
	}
	if errors.Is(gotErr, pgx.ErrTxClosed) {
		t.Fatalf("gotErr = %v, must not join pgx.ErrTxClosed", gotErr)
	}
	if saveErrCount != 0 || len(logger.errors) != 0 {
		t.Fatalf("fatal error must not invoke best-effort sink/logger: saveErr=%d logs=%d",
			saveErrCount, len(logger.errors))
	}
	tx := db.txs[len(db.txs)-1]
	if tx.committed || !tx.rolledBack || len(tx.subTxs) != 1 || tx.subTxs[0].committed || !tx.subTxs[0].hasRollbackDeadline {
		t.Fatalf("expected outer tx rolled back after savepoint rollback attempt: committed=%v rolledBack=%v subTxs=%d",
			tx.committed, tx.rolledBack, len(tx.subTxs))
	}
}

func TestSnapshotAdapter_SingleTxModeAndBatchDecode(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	ctx := context.Background()

	// Seed 2 events outside adapter so delta batch decode sees 2 events in one call.
	seedRepo, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB: db, EventStore: s, StreamType: "Account", Codec: jsonAccountCodec(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := seedRepo.Append(ctx, "acc-single", 0, []any{orderAdded{Delta: 10}, orderAdded{Delta: 20}}); err != nil {
		t.Fatal(err)
	}

	baseCodec := jsonAccountCodec()
	decodeCalls := 0
	var lastDecodeLen int
	var encodeDB, decodeDB postgres.DBTX

	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	cfg.SingleTx = true
	cfg.Snapshot.Policy = mustEveryNEvents(t, 1)
	cfg.EventRepository.Codec = postgres.FuncEventCodec[any]{
		EncodeFunc: func(c context.Context, exec postgres.DBTX, st, id string, evs []any) ([]store.Event, error) {
			encodeDB = exec
			return baseCodec.Encode(c, exec, st, id, evs)
		},
		DecodeFunc: func(c context.Context, exec postgres.DBTX, pes []store.PersistedEvent) ([]any, error) {
			decodeCalls++
			lastDecodeLen = len(pes)
			decodeDB = exec
			return baseCodec.Decode(c, exec, pes)
		},
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatalf("NewSnapshotAdapter SingleTx: %v", err)
	}

	h := persistence.MustNewCommandHandler(adapter, depositID, func(st accountState, c depositCmd) ([]any, error) {
		db.recordTimeline("decide")
		return decideDeposit(st, c)
	})

	db.mu.Lock()
	db.timeline = nil
	db.mu.Unlock()
	txBefore := db.txCount()

	if err := h.Handle(ctx, depositCmd{id: "acc-single", amount: 15}); err != nil {
		t.Fatalf("SingleTx handle: %v", err)
	}
	// Single write_tx performs snapshot:get + store:read -> decide -> store:append -> snapshot:put -> write_tx:commit.
	// Crucially, SkipStreamVerification=true means only ONE store:read occurs (during Load), NOT a second one before Save!
	wantTimeline := []string{
		"write_tx:begin",
		"snapshot:get",
		"store:read",
		"decide",
		"store:append",
		"snapshot:put",
		"write_tx:commit",
	}
	if !slices.Equal(db.snapshotTimeline(), wantTimeline) {
		t.Fatalf("SingleTx timeline = %v, want %v", db.snapshotTimeline(), wantTimeline)
	}
	if db.txCount() != txBefore+1 || decodeCalls != 1 || lastDecodeLen != 2 {
		t.Fatalf("txDelta=%d decodeCalls=%d lastDecodeLen=%d, want 1/1/2", db.txCount()-txBefore, decodeCalls, lastDecodeLen)
	}
	activeTx := pgx.Tx(db.txs[db.txCount()-1])
	if encodeDB != activeTx || decodeDB != activeTx {
		t.Fatalf("expected Encode and Decode to receive single write_tx as DBTX")
	}
	if snap, ok := snapStore.latest("Account", "acc-single", 1); !ok || snap.StreamVersion != 3 {
		t.Fatalf("saved SingleTx snapshot = (%+v, %v), want StreamVersion=3", snap, ok)
	}

	// Zero-event decision inside SingleTx commits read/write tx without appending or snapshotting.
	putsBefore := snapStore.putCalls
	if err := h.Handle(ctx, depositCmd{id: "acc-single", amount: 0}); err != nil {
		t.Fatalf("SingleTx noop: %v", err)
	}
	if snapStore.putCalls != putsBefore {
		t.Fatalf("SingleTx noop putCalls = %d, want %d", snapStore.putCalls, putsBefore)
	}
}

func TestSnapshotAdapter_LoadDecodeEncodeAndDecideErrors(t *testing.T) {
	t.Parallel()

	db := &spyDB{}
	s := newSpyStore(db)
	snapStore := newSpySnapshotStore(db)
	ctx := context.Background()

	// Seed 1 valid event so Decode error runs on replay.
	seedRepo, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB: db, EventStore: s, StreamType: "Account", Codec: jsonAccountCodec(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := seedRepo.Append(ctx, "acc-err", 0, []any{orderAdded{Delta: 5}}); err != nil {
		t.Fatal(err)
	}

	decodeErr := errors.New("decode failure")
	encodeErr := errors.New("encode failure")
	var failDecode, failEncode bool

	cfg := baseSnapAdapterCfg(t, db, s, snapStore)
	baseCodec := jsonAccountCodec()
	cfg.EventRepository.Codec = postgres.FuncEventCodec[any]{
		EncodeFunc: func(c context.Context, exec postgres.DBTX, st, id string, evs []any) ([]store.Event, error) {
			if failEncode {
				return nil, encodeErr
			}
			return baseCodec.Encode(c, exec, st, id, evs)
		},
		DecodeFunc: func(c context.Context, exec postgres.DBTX, pes []store.PersistedEvent) ([]any, error) {
			if failDecode {
				return nil, decodeErr
			}
			return baseCodec.Decode(c, exec, pes)
		},
	}

	adapter, err := postgres.NewSnapshotAdapter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := persistence.MustNewCommandHandler(adapter, depositID, decideDeposit)

	// 1. Load error from snapshot store.
	snapStore.getErr = errors.New("snapshot get failed")
	if err := h.Handle(ctx, depositCmd{id: "acc-err", amount: 10}); err == nil {
		t.Fatal("expected load error when snapStore.Get fails")
	}
	snapStore.getErr = nil

	// 2. EventCodec.Decode error during delta replay.
	failDecode = true
	if err := h.Handle(ctx, depositCmd{id: "acc-err", amount: 10}); !errors.Is(err, decodeErr) {
		t.Fatalf("decode err = %v, want %v", err, decodeErr)
	}
	failDecode = false

	// 3. Domain decide returning error skips write tx.
	txBeforeDecideErr := db.txCount()
	if err := h.Handle(ctx, depositCmd{id: "acc-err", amount: -5}); err == nil {
		t.Fatal("expected negative deposit error")
	}
	if db.txCount() != txBeforeDecideErr+1 {
		t.Fatalf("expected only read_tx before decide err, got delta=%d", db.txCount()-txBeforeDecideErr)
	}

	// 4. EventCodec.Encode error runs inside InTx and rolls back write tx cleanly without appending.
	failEncode = true
	txBeforeEncodeErr := db.txCount()
	appendsBeforeEncodeErr := s.appendCalls
	if err := h.Handle(ctx, depositCmd{id: "acc-err", amount: 5}); !errors.Is(err, encodeErr) {
		t.Fatalf("encode err = %v, want %v", err, encodeErr)
	}
	if db.txCount() != txBeforeEncodeErr+2 || !db.txs[db.txCount()-1].rolledBack || s.appendCalls != appendsBeforeEncodeErr {
		t.Fatalf("expected write_tx rolled back before EventStore.Append (txDelta=%d, rolledBack=%v, appendDelta=%d)",
			db.txCount()-txBeforeEncodeErr, db.txs[db.txCount()-1].rolledBack, s.appendCalls-appendsBeforeEncodeErr)
	}
}
