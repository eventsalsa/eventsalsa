package postgres

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/store"
)

// SnapshotConfig configures snapshot loading, upcasting, transformation, and write-side persistence
// backed by eventsalsa.dev/snapshot.
type SnapshotConfig[S any] struct {
	// Store persists and loads raw snapshot payloads (for example *snapshot/postgres.Store). Required.
	Store snapshot.Store

	// Codec serializes state S to and from raw snapshot bytes within tx (for example snapshot.JSON[S]()). Required.
	Codec snapshot.Codec[S]

	// Logger optionally logs snapshot fallback warnings and best-effort save failures.
	Logger store.Logger

	// Upcasters migrates older schema payloads sequentially up to SchemaVersion.
	Upcasters map[int]snapshot.Upcaster

	// Policy controls when an append triggers writing a new snapshot. Required.
	Policy snapshot.Policy

	// Version optionally extracts the internal stream version from state S.
	// When provided, Save verifies that Version(state) matches the target version.
	Version func(state S) int64

	// OnSnapshotRejected is notified when a loaded snapshot is corrupt, incompatible, or missing from
	// the event log and full stream replay is used instead (when FailOnCorruptSnapshot is false).
	OnSnapshotRejected func(ctx context.Context, streamID string, reason string, err error)

	// OnSnapshotSaveError is notified when a snapshot Save fails with a non-fatal error in
	// best-effort mode (when BestEffortSnapshotSave is true).
	OnSnapshotSaveError func(ctx context.Context, streamID string, version int64, err error)

	// IsFatalError optionally classifies additional errors returned by a PayloadTransformer,
	// Upcaster, or Codec as fatal. Fatal errors always propagate immediately without falling back
	// to full replay on Load or isolating inside a savepoint on Save (even when
	// BestEffortSnapshotSave is true). Forwarded to snapshot.RepositoryConfig.IsFatalError.
	IsFatalError func(error) bool

	// Transformers specifies optional outbound/inbound payload transformations (e.g., Gzip, encryption).
	Transformers []snapshot.PayloadTransformer

	// SchemaVersion identifies the active snapshot payload schema version (must be > 0).
	SchemaVersion int

	// FailOnCorruptSnapshot causes snapshot load, transform, or upcast failures to abort loading
	// instead of falling back to full stream replay.
	FailOnCorruptSnapshot bool

	// BestEffortSnapshotSave isolates non-fatal snapshot codec and transformer errors inside a
	// PostgreSQL savepoint so valid domain events commit, notifying Logger and/or
	// OnSnapshotSaveError. Requires at least one of Logger or OnSnapshotSaveError; otherwise
	// construction fails with ErrBestEffortSnapshotRequiresSink.
	//
	// Context errors, snapshot.Store.Put errors, pgx/pgconn transaction and connection errors
	// (pgx.ErrTxClosed, pgx.ErrTxCommitRollback, pgconn.ErrConnClosed, *pgconn.PgError,
	// *pgconn.ConnectError), net.Error values, version mismatches, and errors matched by
	// IsFatalError always propagate loudly regardless of this flag.
	BestEffortSnapshotSave bool
}

// SnapshotAdapterConfig configures a snapshotted persistence.Adapter[S, E].
//
// By default (SingleTx: false), reads run inside InReadTx and release the connection before
// domain decide logic runs, while appends, inline projections, and conditional snapshot writes run
// inside InTx. Setting SingleTx: true runs Load, Decide, Append, and Save inside a single write
// transaction when strict serializable read-then-write isolation is needed.
type SnapshotAdapterConfig[S any, E any] struct {
	Decider         persistence.Decider[S, E]
	EventRepository EventRepositoryConfig[E]
	Snapshot        SnapshotConfig[S]
	SingleTx        bool
}

type validatedSnapshotConfig[S any] struct {
	store                  snapshot.Store
	codec                  snapshot.Codec[S]
	logger                 store.Logger
	upcasters              map[int]snapshot.Upcaster
	policy                 snapshot.Policy
	version                func(state S) int64
	onRejected             func(ctx context.Context, streamID string, reason string, err error)
	onSaveError            func(ctx context.Context, streamID string, version int64, err error)
	isFatalError           func(error) bool
	transformers           []snapshot.PayloadTransformer
	schemaVersion          int
	failOnCorruptSnapshot  bool
	bestEffortSnapshotSave bool
}

type snapshotCore[S any, E any] struct {
	core     *eventRepoCore[E]
	repo     *snapshot.Repository[S]
	decider  persistence.Decider[S, E]
	snap     validatedSnapshotConfig[S]
	singleTx bool
}

// NewSnapshotAdapter validates cfg and returns a snapshotted persistence.Adapter[S, E]
// backed by eventsalsa.dev/store and eventsalsa.dev/snapshot.
func NewSnapshotAdapter[S any, E any](
	cfg SnapshotAdapterConfig[S, E], //nolint:gocritic // hugeParam: value config simplifies caller literals
) (persistence.Adapter[S, E], error) {
	if isNilValue(cfg.EventRepository.DB) {
		return persistence.Adapter[S, E]{}, ErrNilDB
	}
	sc, err := newSnapshotCore(cfg.EventRepository, cfg.Decider, cfg.Snapshot, cfg.SingleTx)
	if err != nil {
		return persistence.Adapter[S, E]{}, err
	}
	db := cfg.EventRepository.DB
	return persistence.NewAdapter(func(ctx context.Context, id string, decide func(state S) ([]E, error)) error {
		return sc.execute(ctx, db, id, decide)
	}), nil
}

//nolint:gocritic // hugeParam: internal builder
func newSnapshotCore[S any, E any](
	evCfg EventRepositoryConfig[E],
	decider persistence.Decider[S, E],
	snapCfg SnapshotConfig[S],
	singleTx bool,
) (*snapshotCore[S, E], error) {
	if decider.Initial == nil {
		return nil, persistence.ErrNilInitial
	}
	if decider.Evolve == nil {
		return nil, persistence.ErrNilEvolve
	}
	core, err := newEventRepoCore(evCfg)
	if err != nil {
		return nil, err
	}
	if isNilValue(snapCfg.Store) {
		return nil, ErrNilSnapshotStore
	}
	if isNilValue(snapCfg.Codec) {
		return nil, ErrNilSnapshotCodec
	}
	if snapCfg.Policy == nil {
		return nil, ErrNilSnapshotPolicy
	}
	if snapCfg.BestEffortSnapshotSave && isNilValue(snapCfg.Logger) && snapCfg.OnSnapshotSaveError == nil {
		return nil, ErrBestEffortSnapshotRequiresSink
	}

	transformers := slices.Clone(snapCfg.Transformers)
	for _, tr := range transformers {
		if isNilValue(tr) {
			return nil, ErrNilPayloadTransformer
		}
	}

	validatedSnap := validatedSnapshotConfig[S]{
		transformers:           transformers,
		store:                  snapCfg.Store,
		codec:                  snapCfg.Codec,
		logger:                 snapCfg.Logger,
		upcasters:              maps.Clone(snapCfg.Upcasters),
		policy:                 snapCfg.Policy,
		version:                snapCfg.Version,
		onRejected:             snapCfg.OnSnapshotRejected,
		onSaveError:            snapCfg.OnSnapshotSaveError,
		isFatalError:           snapCfg.IsFatalError,
		schemaVersion:          snapCfg.SchemaVersion,
		failOnCorruptSnapshot:  snapCfg.FailOnCorruptSnapshot,
		bestEffortSnapshotSave: snapCfg.BestEffortSnapshotSave,
	}

	repo, err := snapshot.NewRepository(core.reader, storePutErrorWrapper{store: validatedSnap.store}, snapshot.RepositoryConfig[S]{
		StreamType:    core.streamType,
		SchemaVersion: validatedSnap.schemaVersion,
		Initializer:   decider.Initial,
		ApplyBatch: func(ctx context.Context, tx pgx.Tx, state S, events []store.PersistedEvent) (S, error) {
			decoded, decErr := core.decodeEvents(ctx, tx, events)
			if decErr != nil {
				var zero S
				return zero, decErr
			}
			for i := range decoded {
				state = decider.Evolve(state, decoded[i])
			}
			return state, nil
		},
		Codec:                  validatedSnap.codec,
		Version:                validatedSnap.version,
		Upcasters:              validatedSnap.upcasters,
		Transformers:           validatedSnap.transformers,
		Logger:                 validatedSnap.logger,
		OnSnapshotRejected:     validatedSnap.onRejected,
		IsFatalError:           validatedSnap.isFatalError,
		FailOnCorruptSnapshot:  validatedSnap.failOnCorruptSnapshot,
		SkipStreamVerification: true,
	})
	if err != nil {
		return nil, err
	}

	return &snapshotCore[S, E]{
		core:     core,
		repo:     repo,
		decider:  decider,
		snap:     validatedSnap,
		singleTx: singleTx,
	}, nil
}

func (s *snapshotCore[S, E]) execute(
	ctx context.Context,
	db TxBeginner,
	id string,
	decide func(state S) ([]E, error),
) error {
	if ctx == nil {
		return persistence.ErrNilContext
	}
	if strings.TrimSpace(id) == "" {
		return persistence.ErrEmptyTargetID
	}
	if decide == nil {
		return persistence.ErrNilDecide
	}

	if s.singleTx {
		return InTx(ctx, db, func(txCtx context.Context, tx pgx.Tx) error {
			loadRes, loadErr := s.repo.Load(txCtx, tx, id)
			if loadErr != nil {
				return loadErr
			}
			if loadRes.StreamVersion < 0 {
				return persistence.ErrInvalidVersion
			}
			events, decErr := decide(loadRes.State)
			if decErr != nil {
				return decErr
			}
			if len(events) == 0 {
				return nil
			}
			return s.commitInTx(txCtx, tx, id, loadRes, events)
		})
	}

	var loadRes snapshot.Result[S]
	if err := InReadTx(ctx, db, func(txCtx context.Context, tx pgx.Tx) error {
		var loadErr error
		loadRes, loadErr = s.repo.Load(txCtx, tx, id)
		return loadErr
	}); err != nil {
		return err
	}
	if loadRes.StreamVersion < 0 {
		return persistence.ErrInvalidVersion
	}

	events, err := decide(loadRes.State)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}

	return InTx(ctx, db, func(txCtx context.Context, tx pgx.Tx) error {
		return s.commitInTx(txCtx, tx, id, loadRes, events)
	})
}

func (s *snapshotCore[S, E]) commitInTx(
	txCtx context.Context,
	tx pgx.Tx,
	id string,
	loadRes snapshot.Result[S],
	events []E,
) error {
	if err := s.core.appendTx(txCtx, tx, id, loadRes.StreamVersion, events); err != nil {
		return err
	}
	shouldSnap, err := loadRes.ShouldSnapshot(s.snap.policy, int64(len(events)))
	if err != nil {
		return err
	}
	if !shouldSnap {
		return nil
	}

	nextState := loadRes.State
	for i := range events {
		nextState = s.decider.Evolve(nextState, events[i])
	}
	nextVersion := loadRes.StreamVersion + int64(len(events))
	return s.saveSnapshot(txCtx, tx, id, nextVersion, nextState)
}

func (s *snapshotCore[S, E]) saveSnapshot(
	txCtx context.Context,
	tx pgx.Tx,
	id string,
	version int64,
	state S,
) error {
	if version <= 0 {
		return fmt.Errorf("invalid stream version: %d", version)
	}
	if s.snap.version != nil {
		if stateVer := s.snap.version(state); stateVer != version {
			return fmt.Errorf("state version %d does not match save version %d", stateVer, version)
		}
	}
	if !s.snap.bestEffortSnapshotSave {
		return s.repo.Save(txCtx, tx, id, version, state)
	}

	subTx, err := tx.Begin(txCtx)
	if err != nil {
		return err
	}
	if saveErr := s.repo.Save(txCtx, subTx, id, version, state); saveErr != nil {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(txCtx), defaultRollbackTimeout)
		rbErr := subTx.Rollback(rbCtx)
		cancel()
		if s.isFatalSnapshotSaveError(txCtx, saveErr) {
			if rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				return errors.Join(saveErr, rbErr)
			}
			return saveErr
		}
		if rbErr != nil {
			return errors.Join(saveErr, rbErr)
		}
		if !isNilValue(s.snap.logger) {
			s.snap.logger.Error(txCtx, "snapshot save failed; continuing without snapshot",
				"stream_type", s.core.streamType,
				"stream_id", id,
				"stream_version", version,
				"error", saveErr,
			)
		}
		if s.snap.onSaveError != nil {
			s.snap.onSaveError(txCtx, id, version, saveErr)
		}
		return nil
	}
	return subTx.Commit(txCtx)
}

func (s *snapshotCore[S, E]) isFatalSnapshotSaveError(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, pgx.ErrTxClosed) ||
		errors.Is(err, pgx.ErrTxCommitRollback) ||
		errors.Is(err, pgconn.ErrConnClosed) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return true
	}
	var connErr *pgconn.ConnectError
	if errors.As(err, &connErr) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var storeErr snapshotStorePutError
	if errors.As(err, &storeErr) {
		return true
	}
	return s.snap.isFatalError != nil && s.snap.isFatalError(err)
}

type snapshotStorePutError struct {
	err error
}

func (e snapshotStorePutError) Error() string { return e.err.Error() }
func (e snapshotStorePutError) Unwrap() error { return e.err }

type storePutErrorWrapper struct {
	store snapshot.Store
}

func (w storePutErrorWrapper) Get(ctx context.Context, tx pgx.Tx, streamType, streamID string, maxSchemaVersion int) (snapshot.Snapshot, error) {
	return w.store.Get(ctx, tx, streamType, streamID, maxSchemaVersion)
}

func (w storePutErrorWrapper) Put(ctx context.Context, tx pgx.Tx, snap *snapshot.Snapshot) error {
	if err := w.store.Put(ctx, tx, snap); err != nil {
		return snapshotStorePutError{err: err}
	}
	return nil
}

func (w storePutErrorWrapper) Delete(ctx context.Context, tx pgx.Tx, streamType, streamID string) error {
	return w.store.Delete(ctx, tx, streamType, streamID)
}
