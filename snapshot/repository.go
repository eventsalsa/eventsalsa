package snapshot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

// RepositoryConfig contains configuration for the generic Repository.
type RepositoryConfig[T any] struct {
	// Logger provides structured logging for repository events, warnings, and fallbacks.
	Logger store.Logger

	// Codec converts state T to and from raw payload bytes within tx.
	// For standard JSON serialization, use snapshot.JSON[T]().
	Codec Codec[T]

	// Initializer creates a blank state for a new stream with the given id.
	Initializer func(id string) T

	// ApplyBatch folds a non-empty batch of events from the event store into state T within tx.
	// Load invokes ApplyBatch once whenever at least one delta or replay event is read.
	// Tip: To keep domain aggregates decoupled from store.PersistedEvent and auto-generate
	// type-safe batch mapping code, use eventsalsa.dev/store/cmd/eventmap-gen (FromESEvents).
	ApplyBatch func(ctx context.Context, tx pgx.Tx, state T, events []store.PersistedEvent) (T, error)

	// Version optionally extracts the internal stream version from state T.
	// When provided, Save verifies that Version(state) matches the target version.
	Version func(state T) int64

	// OnSnapshotRejected is an optional hook called when a snapshot cannot be used
	// (e.g., corrupt payload, missing upcaster, schema mismatch, or version absent in log).
	OnSnapshotRejected func(ctx context.Context, streamID string, reason string, err error)

	// IsFatalError optionally classifies additional errors returned by a PayloadTransformer,
	// Upcaster, or Codec as fatal during Repository.Load. When it returns true, Load aborts
	// immediately with the error without invoking OnSnapshotRejected, falling back to
	// ReadStream, or wrapping ErrCorruptSnapshot (regardless of FailOnCorruptSnapshot).
	//
	// Context errors, pgx/pgconn transaction and connection errors (pgx.ErrTxClosed,
	// pgx.ErrTxCommitRollback, pgconn.ErrConnClosed, *pgconn.PgError, *pgconn.ConnectError),
	// and net.Error values are always treated as fatal regardless of this hook.
	//
	// Example for callers using eventsalsa.dev/encryption while keeping snapshot decoupled:
	//
	//	IsFatalError: func(err error) bool {
	//		return errors.Is(err, encryption.ErrKeyNotFound) ||
	//			errors.Is(err, encryption.ErrKeyDestroyed)
	//	},
	IsFatalError func(err error) bool

	// Upcasters provides sequential payload transformations across schema versions (e.g. 1 -> 2).
	Upcasters map[int]Upcaster

	// StreamType identifies the partition/category of the stream in the event store.
	// Note: If StreamType does not match the type used when events were written,
	// Load will find no events or snapshots and will return the initialized state at version 0
	// without returning an error (empty stream semantics).
	StreamType string

	// Transformers specifies an ordered chain of payload transformers (e.g. Gzip, envelope encryption)
	// applied outside the schema versioning boundary.
	// On Save (outbound), transformers execute in forward order (0 .. N-1) with SchemaVersion = RepositoryConfig.SchemaVersion.
	// On Load (inbound), transformers restore in reverse order (N-1 .. 0) with SchemaVersion = persisted Snapshot.SchemaVersion.
	// Upcasters always operate on restored plaintext bytes.
	Transformers []PayloadTransformer

	// SchemaVersion is the current snapshot schema version (must be > 0).
	SchemaVersion int

	// FailOnCorruptSnapshot determines whether non-fatal snapshot metadata, restore, upcast,
	// or decode errors fail fast wrapped with ErrCorruptSnapshot (if true) or gracefully fall
	// back to replaying all events from version 1 (if false, default).
	//
	// Context errors (ctx.Err(), context.Canceled, context.DeadlineExceeded), pgx/pgconn
	// transaction and connection errors (pgx.ErrTxClosed, pgx.ErrTxCommitRollback,
	// pgconn.ErrConnClosed, *pgconn.PgError, *pgconn.ConnectError), net.Error values, and
	// errors matched by IsFatalError never fall back regardless of this setting and are
	// always returned immediately to prevent transaction poisoning (25P02) or masking
	// retryable, connection, or key-lookup errors (such as 40001).
	FailOnCorruptSnapshot bool

	// SkipStreamVerification disables the ReadStream(from=version, to=version) existence query in Save.
	// Set to true when Save runs in the same transaction immediately after appending the target version.
	SkipStreamVerification bool
}

// Repository orchestrates the loading and saving of stream states
// using snapshots and events.
type Repository[T any] struct {
	reader        store.StreamReader
	snapshotStore Store
	config        RepositoryConfig[T]
}

// NewRepository creates a new generic Repository for a stream type.
func NewRepository[T any](
	reader store.StreamReader,
	snapshotStore Store,
	config RepositoryConfig[T],
) (*Repository[T], error) {
	if reader == nil {
		return nil, fmt.Errorf("event store reader cannot be nil")
	}
	if snapshotStore == nil {
		return nil, fmt.Errorf("snapshot store cannot be nil")
	}
	if config.StreamType == "" {
		return nil, fmt.Errorf("stream type cannot be empty")
	}
	if config.Initializer == nil {
		return nil, fmt.Errorf("initializer cannot be nil")
	}
	if config.ApplyBatch == nil {
		return nil, fmt.Errorf("apply batch cannot be nil")
	}
	if config.Codec == nil {
		return nil, fmt.Errorf("codec cannot be nil")
	}
	if config.SchemaVersion <= 0 {
		return nil, fmt.Errorf("schema version must be >= 1 (got %d); version 0 is reserved for uninitialized configuration", config.SchemaVersion)
	}
	config.Upcasters = maps.Clone(config.Upcasters)
	for v, u := range config.Upcasters {
		if v <= 0 {
			return nil, fmt.Errorf("upcaster source schema version must be >= 1 (got %d)", v)
		}
		if v >= config.SchemaVersion {
			return nil, fmt.Errorf("upcaster source schema version %d cannot be >= repository schema version %d", v, config.SchemaVersion)
		}
		if u == nil {
			return nil, fmt.Errorf("nil upcaster configured for schema version %d", v)
		}
	}
	config.Transformers = slices.Clone(config.Transformers)
	for i, t := range config.Transformers {
		if t == nil {
			return nil, fmt.Errorf("nil transformer configured at index %d", i)
		}
	}
	return &Repository[T]{
		reader:        reader,
		snapshotStore: snapshotStore,
		config:        config,
	}, nil
}

// Load rehydrates the stream state up to its current version.
// First, it attempts to load the latest snapshot <= current SchemaVersion. If a valid
// snapshot is found matching or upcastable to the configured SchemaVersion, it
// restores and deserializes the state and reads newer delta events starting from version S + 1.
// Otherwise, it initializes a new state and reads all events from the beginning.
//
// Fallback semantics:
// When FailOnCorruptSnapshot is false, non-fatal snapshot corruption (invalid metadata,
// restore errors, upcast errors, missing upcasters, decode errors, wrong-stream payloads,
// or snapshots absent from the event log) falls back to full stream replay. Store and stream
// read errors, context errors, pgx/pgconn transaction and connection errors (pgx.ErrTxClosed,
// pgx.ErrTxCommitRollback, pgconn.ErrConnClosed, *pgconn.PgError, *pgconn.ConnectError),
// net.Error values, and errors matched by IsFatalError always propagate immediately without
// falling back.
// When FailOnCorruptSnapshot is true, non-fatal metadata, restore, upcast, and decode errors
// fail fast and wrap ErrCorruptSnapshot.
//
// Empty stream semantics:
// If the stream does not exist in the event store, or if the configured StreamType
// does not match what events were written under, Load returns Initializer(id) at
// StreamVersion 0 with err == nil. Callers should ensure StreamType matches between
// writers and the repository.
func (r *Repository[T]) Load(ctx context.Context, tx pgx.Tx, id string) (res Result[T], err error) {
	snap, err := r.snapshotStore.Get(ctx, tx, r.config.StreamType, id, r.config.SchemaVersion)
	if err != nil {
		return res, fmt.Errorf("failed to load snapshot: %w", err)
	}

	var fromVersion *int64
	var initialized bool
	var version int64

	if snap.StreamVersion != 0 || snap.SchemaVersion != 0 || len(snap.Payload) > 0 {
		state, ok, upcasted, snapErr := r.resolveSnapshot(ctx, tx, id, &snap)
		if snapErr != nil {
			return res, snapErr
		}
		if ok {
			res.State = state
			res.SnapshotHit = true
			res.SnapshotVersion = snap.StreamVersion
			res.SnapshotSchemaVersion = snap.SchemaVersion
			res.Upcasted = upcasted
			version = snap.StreamVersion
			nextVersion := snap.StreamVersion + 1
			fromVersion = &nextVersion
			initialized = true
		}
	}

	if !initialized {
		res.State = r.config.Initializer(id)
		res.SnapshotSchemaVersion = 0
		res.Upcasted = false
		version = 0
		fromVersion = nil
	}

	// Read newer events
	stream, err := r.reader.ReadStream(ctx, tx, r.config.StreamType, id, fromVersion, nil)
	if err != nil {
		return res, fmt.Errorf("failed to read stream: %w", err)
	}

	if initialized && len(stream.Events) == 0 {
		fullStream, valid, verifyErr := r.verifySnapshotInStream(ctx, tx, id, &snap)
		if verifyErr != nil {
			return res, verifyErr
		}
		if !valid {
			res.State = r.config.Initializer(id)
			res.SnapshotHit = false
			res.SnapshotVersion = 0
			res.SnapshotSchemaVersion = 0
			res.Upcasted = false
			version = 0
			stream = fullStream
		}
	}

	if len(stream.Events) > 0 {
		res.State, err = r.config.ApplyBatch(ctx, tx, res.State, stream.Events)
		if err != nil {
			return res, fmt.Errorf("failed to apply events (v%d..v%d): %w",
				stream.Events[0].StreamVersion,
				stream.Events[len(stream.Events)-1].StreamVersion,
				err,
			)
		}
		version = stream.Events[len(stream.Events)-1].StreamVersion
	}

	res.StreamVersion = version
	res.EventsReplayed = len(stream.Events)

	return res, nil
}

func (r *Repository[T]) resolveSnapshot(ctx context.Context, tx pgx.Tx, id string, snap *Snapshot) (state T, ok, upcasted bool, err error) {
	var zero T

	// 1. Metadata and upcaster chain: validate versions and upcaster completeness before restoring payload bytes.
	valid, err := r.validateSnapshotMetadata(ctx, id, snap)
	if err != nil || !valid {
		return zero, false, false, err
	}

	// 2. Inbound transport: restore raw bytes in reverse order (N-1 .. 0) to obtain plaintext at snap.SchemaVersion.
	rawPayload, restored, err := r.restorePayload(ctx, tx, id, snap)
	if err != nil || !restored {
		return zero, false, false, err
	}

	// 3. Upcasters: sequentially transform plaintext bytes from snap.SchemaVersion to current SchemaVersion.
	payload := rawPayload
	if snap.SchemaVersion < r.config.SchemaVersion {
		var chainOK bool
		payload, chainOK, err = r.upcastPayload(ctx, id, snap, rawPayload)
		if err != nil || !chainOK {
			return zero, false, false, err
		}
		upcasted = true
	}

	// 4. Codec: decode plaintext bytes at current SchemaVersion into domain state.
	decodeMeta := PayloadMeta{
		StreamType:    r.config.StreamType,
		StreamID:      id,
		StreamVersion: snap.StreamVersion,
		SchemaVersion: r.config.SchemaVersion,
	}
	state, err = r.config.Codec.Decode(ctx, tx, decodeMeta, payload)
	if err != nil {
		return zero, false, false, r.handleSnapshotPayloadError(ctx, id, snap, "failed to decode snapshot payload", err)
	}

	return state, true, upcasted, nil
}

// validateSnapshotMetadata checks snapshot stream/schema version bounds and upcaster chain
// completeness before payload restoration runs. Returning (true, nil) guarantees
// 1 <= snap.StreamVersion < math.MaxInt64 and 1 <= snap.SchemaVersion <= r.config.SchemaVersion.
// When FailOnCorruptSnapshot is true, metadata violations return an ErrCorruptSnapshot-wrapped error.
func (r *Repository[T]) validateSnapshotMetadata(ctx context.Context, id string, snap *Snapshot) (bool, error) {
	if snap.StreamVersion <= 0 || snap.StreamVersion == math.MaxInt64 {
		reason := fmt.Sprintf("invalid snapshot stream version %d", snap.StreamVersion)
		if snap.StreamVersion == math.MaxInt64 {
			reason = fmt.Sprintf("snapshot stream version %d exceeds maximum supported version", snap.StreamVersion)
		}
		if err := r.rejectSnapshotMetadata(ctx, id, snap, reason); err != nil {
			return false, err
		}
		return false, nil
	}

	switch {
	case snap.SchemaVersion <= 0:
		reason := fmt.Sprintf("invalid snapshot schema version %d", snap.SchemaVersion)
		if err := r.rejectSnapshotMetadata(ctx, id, snap, reason); err != nil {
			return false, err
		}
		return false, nil
	case snap.SchemaVersion > r.config.SchemaVersion:
		reason := "snapshot schema version is newer than configured repository schema version"
		if err := r.rejectSnapshotMetadata(ctx, id, snap, reason); err != nil {
			return false, err
		}
		return false, nil
	default:
		return r.validateUpcasterChain(ctx, id, snap)
	}
}

func (r *Repository[T]) rejectSnapshotMetadata(ctx context.Context, id string, snap *Snapshot, reason string) error {
	if r.config.FailOnCorruptSnapshot {
		return wrapCorruptSnapshot(reason, nil)
	}
	r.logAndRejectSnapshot(ctx, id, snap, reason)
	return nil
}

func (r *Repository[T]) logAndRejectSnapshot(ctx context.Context, id string, snap *Snapshot, reason string) {
	if r.config.Logger != nil {
		r.config.Logger.Error(ctx, reason+"; falling back to full stream replay",
			"stream_type", r.config.StreamType,
			"stream_id", id,
			"stream_version", snap.StreamVersion,
			"schema_version", snap.SchemaVersion,
		)
	}
	if r.config.OnSnapshotRejected != nil {
		r.config.OnSnapshotRejected(ctx, id, reason, nil)
	}
}

func (r *Repository[T]) validateUpcasterChain(ctx context.Context, id string, snap *Snapshot) (bool, error) {
	for ver := snap.SchemaVersion; ver < r.config.SchemaVersion; ver++ {
		if _, ok := r.config.Upcasters[ver]; ok {
			continue
		}
		if err := r.handleMissingUpcaster(ctx, id, ver); err != nil {
			return false, err
		}
		return false, nil
	}
	return true, nil
}

func (r *Repository[T]) handleMissingUpcaster(ctx context.Context, id string, currentVer int) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if r.config.Logger != nil {
		r.config.Logger.Debug(ctx, "no upcaster found in chain; falling back to full stream replay",
			"stream_type", r.config.StreamType,
			"stream_id", id,
			"current_schema_version", currentVer,
			"target_schema_version", r.config.SchemaVersion,
		)
	}
	if r.config.OnSnapshotRejected != nil {
		r.config.OnSnapshotRejected(ctx, id, fmt.Sprintf("no upcaster found for schema version %d in chain", currentVer), nil)
	}
	return nil
}

func (r *Repository[T]) restorePayload(ctx context.Context, tx pgx.Tx, id string, snap *Snapshot) (payload []byte, ok bool, err error) {
	rawPayload := snap.Payload
	restoreMeta := PayloadMeta{
		StreamType:    r.config.StreamType,
		StreamID:      id,
		StreamVersion: snap.StreamVersion,
		SchemaVersion: snap.SchemaVersion,
	}

	for i := len(r.config.Transformers) - 1; i >= 0; i-- {
		var restoreErr error
		rawPayload, restoreErr = r.config.Transformers[i].Restore(ctx, tx, restoreMeta, rawPayload)
		if restoreErr != nil {
			reason := fmt.Sprintf("transformer %d failed to restore snapshot payload", i)
			if handledErr := r.handleSnapshotPayloadError(ctx, id, snap, reason, restoreErr, "transformer_index", i); handledErr != nil {
				return nil, false, handledErr
			}
			return nil, false, nil
		}
	}

	return rawPayload, true, nil
}

func (r *Repository[T]) upcastPayload(ctx context.Context, id string, snap *Snapshot, initialPayload []byte) (payload []byte, complete bool, err error) {
	currentPayload := initialPayload
	currentVer := snap.SchemaVersion

	for currentVer < r.config.SchemaVersion {
		upcaster, ok := r.config.Upcasters[currentVer]
		if !ok {
			if err := r.handleMissingUpcaster(ctx, id, currentVer); err != nil {
				return nil, false, err
			}
			return nil, false, nil
		}

		var upcastErr error
		currentPayload, upcastErr = upcaster(currentVer, currentPayload)
		if upcastErr != nil {
			reason := fmt.Sprintf("failed to upcast snapshot from schema version %d", currentVer)
			if handledErr := r.handleSnapshotPayloadError(
				ctx, id, snap, reason, upcastErr,
				"from_schema_version", currentVer,
				"to_schema_version", currentVer+1,
			); handledErr != nil {
				return nil, false, handledErr
			}
			return nil, false, nil
		}
		currentVer++
	}

	return currentPayload, true, nil
}

// handleSnapshotPayloadError distinguishes fatal context, transaction, connection, network,
// and IsFatalError-classified failures from recoverable snapshot corruption. Fatal errors
// always return non-nil so callers abort immediately without touching tx; otherwise
// FailOnCorruptSnapshot returns an ErrCorruptSnapshot-wrapped error, and resilient mode logs,
// notifies OnSnapshotRejected, and returns nil.
func (r *Repository[T]) handleSnapshotPayloadError(
	ctx context.Context,
	id string,
	snap *Snapshot,
	reason string,
	err error,
	logFields ...any,
) error {
	if r.isFatalSnapshotError(ctx, err) {
		return fmt.Errorf("%s: %w", reason, err)
	}
	if r.config.FailOnCorruptSnapshot {
		return wrapCorruptSnapshot(reason, err)
	}
	if r.config.Logger != nil {
		fields := make([]any, 0, 10+len(logFields))
		fields = append(fields,
			"stream_type", r.config.StreamType,
			"stream_id", id,
			"stream_version", snap.StreamVersion,
			"schema_version", snap.SchemaVersion,
			"error", err,
		)
		fields = append(fields, logFields...)
		r.config.Logger.Error(ctx, reason+"; falling back to full stream replay", fields...)
	}
	if r.config.OnSnapshotRejected != nil {
		r.config.OnSnapshotRejected(ctx, id, reason, err)
	}
	return nil
}

// isFatalSnapshotError classifies errors from the payload restore, upcast, and decode path.
// Store and stream reads propagate all errors directly, so io.EOF and io.ErrUnexpectedEOF on
// this path represent truncated payloads and remain recoverable as corruption.
func (r *Repository[T]) isFatalSnapshotError(ctx context.Context, err error) bool {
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
	return r.config.IsFatalError != nil && r.config.IsFatalError(err)
}

func wrapCorruptSnapshot(msg string, err error) error {
	if err == nil {
		return fmt.Errorf("%w: %s", ErrCorruptSnapshot, msg)
	}
	if errors.Is(err, ErrCorruptSnapshot) {
		return fmt.Errorf("%s: %w", msg, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrCorruptSnapshot, msg, err)
}

// verifySnapshotInStream validates that the snapshot's StreamVersion actually exists in the event log.
//
// In an append-only, contiguous event log, if delta events exist (len(stream.Events) > 0),
// the existence of version S is guaranteed without needing an extra read.
//
// When the snapshot is at head (len(stream.Events) == 0), the delta query (from=S+1, to=nil) returns 0 events.
// An empty delta cannot distinguish between a valid snapshot at the stream head versus an orphan or
// phantom snapshot written beyond the head of the log.
//
// Therefore, verifySnapshotInStream performs a single-event read (from=S, to=S) to confirm that
// version S genuinely exists in the event store. While this costs one extra event-log read in the
// snapshot-at-head idle case, it prevents trusting snapshots beyond the head of the log.
//
// Note on physical log truncation: This check assumes the event log is contiguous from the oldest
// snapshot onwards. If event streams are physically truncated or pruned, snapshots older than the
// retention horizon should be pruned concurrently to prevent verification failure.
func (r *Repository[T]) verifySnapshotInStream(ctx context.Context, tx pgx.Tx, id string, snap *Snapshot) (store.Stream, bool, error) {
	headCheck, err := r.reader.ReadStream(ctx, tx, r.config.StreamType, id, &snap.StreamVersion, &snap.StreamVersion)
	if err != nil {
		return store.Stream{}, false, fmt.Errorf("failed to verify snapshot version in stream: %w", err)
	}
	if !headCheck.IsEmpty() {
		return store.Stream{}, true, nil
	}

	if r.config.Logger != nil {
		r.config.Logger.Error(ctx, "snapshot version not found in event log; falling back to full stream replay",
			"stream_type", r.config.StreamType,
			"stream_id", id,
			"snapshot_version", snap.StreamVersion,
			"schema_version", snap.SchemaVersion,
		)
	}
	if r.config.OnSnapshotRejected != nil {
		r.config.OnSnapshotRejected(ctx, id, fmt.Sprintf("snapshot version %d not found in event log", snap.StreamVersion), nil)
	}

	fullStream, err := r.reader.ReadStream(ctx, tx, r.config.StreamType, id, nil, nil)
	if err != nil {
		return store.Stream{}, false, fmt.Errorf("failed to replay full stream: %w", err)
	}
	return fullStream, false, nil
}

// Save persists a snapshot of the current stream state at the specified version.
func (r *Repository[T]) Save(ctx context.Context, tx pgx.Tx, id string, version int64, state T) error {
	if version <= 0 {
		return fmt.Errorf("invalid stream version: %d", version)
	}

	if r.config.Version != nil {
		if stateVer := r.config.Version(state); stateVer != version {
			return fmt.Errorf("state version %d does not match save version %d", stateVer, version)
		}
	}

	if !r.config.SkipStreamVerification {
		check, err := r.reader.ReadStream(ctx, tx, r.config.StreamType, id, &version, &version)
		if err != nil {
			return fmt.Errorf("failed to verify stream version: %w", err)
		}
		if check.IsEmpty() {
			return fmt.Errorf("cannot save snapshot at version %d: stream version does not exist in event log", version)
		}
	}

	meta := PayloadMeta{
		StreamType:    r.config.StreamType,
		StreamID:      id,
		StreamVersion: version,
		SchemaVersion: r.config.SchemaVersion,
	}

	payload, err := r.config.Codec.Encode(ctx, tx, meta, state)
	if err != nil {
		return fmt.Errorf("failed to encode snapshot: %w", err)
	}

	for i, t := range r.config.Transformers {
		payload, err = t.Transform(ctx, tx, meta, payload)
		if err != nil {
			return fmt.Errorf("transformer %d failed to transform snapshot payload: %w", i, err)
		}
	}

	snap := Snapshot{
		Payload:       payload,
		StreamType:    r.config.StreamType,
		StreamID:      id,
		StreamVersion: version,
		SchemaVersion: r.config.SchemaVersion,
	}

	err = r.snapshotStore.Put(ctx, tx, &snap)
	if err != nil {
		return fmt.Errorf("failed to put snapshot: %w", err)
	}

	return nil
}
