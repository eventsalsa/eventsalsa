package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/store"
)

// EventRepositoryConfig configures a PostgreSQL EventRepository backed by eventsalsa.dev/store.
// Each Load and Append call starts and closes its own narrow transaction via DB, while LoadTx
// and AppendTx let callers compose explicit InTx transactions across multiple operations.
type EventRepositoryConfig[E any] struct {
	// DB starts narrow pgx.ReadOnly and write transactions for Load and Append. Required.
	DB TxBeginner

	// EventStore appends domain events atomically (for example *store/postgres.Store).
	EventStore store.EventStore

	// Reader loads event streams. When omitted (nil), EventStore must also implement store.StreamReader.
	Reader store.StreamReader

	// Codec translates batches between domain events E and store.Event / store.PersistedEvent.
	Codec EventCodec[E]

	// Clock overrides time.Now when filling zero store.Event.CreatedAt timestamps.
	Clock func() time.Time

	// IDGen overrides uuid.New when filling nil store.Event.EventID identifiers.
	IDGen func() uuid.UUID

	// StreamType identifies the aggregate stream partition stored in events.stream_type.
	StreamType string

	// Projections execute synchronously inside the append write transaction for each persisted event.
	Projections []Projection

	// BatchProjections execute synchronously inside the append write transaction for each appended batch.
	BatchProjections []BatchProjection
}

type eventRepoCore[E any] struct {
	eventStore       store.EventStore
	reader           store.StreamReader
	codec            EventCodec[E]
	clock            func() time.Time
	idGen            func() uuid.UUID
	streamType       string
	projections      []Projection
	batchProjections []BatchProjection
}

func newEventRepoCore[E any](cfg EventRepositoryConfig[E]) (*eventRepoCore[E], error) { //nolint:gocritic // hugeParam: internal builder
	if isNilValue(cfg.EventStore) {
		return nil, ErrNilEventStore
	}
	reader, err := resolveStreamReader(cfg.EventStore, cfg.Reader)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.StreamType) == "" {
		return nil, ErrEmptyStreamType
	}
	if err := validateCodec(cfg.Codec); err != nil {
		return nil, err
	}
	if err := validateProjections(cfg.Projections, cfg.BatchProjections); err != nil {
		return nil, err
	}

	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	idGen := cfg.IDGen
	if idGen == nil {
		idGen = uuid.New
	}

	return &eventRepoCore[E]{
		eventStore:       cfg.EventStore,
		reader:           reader,
		codec:            cfg.Codec,
		clock:            clock,
		idGen:            idGen,
		streamType:       cfg.StreamType,
		projections:      slices.Clone(cfg.Projections),
		batchProjections: slices.Clone(cfg.BatchProjections),
	}, nil
}

func resolveStreamReader(es store.EventStore, reader store.StreamReader) (store.StreamReader, error) {
	if isSetTypedNil(reader) {
		return nil, ErrNilStreamReader
	}
	if !isNilValue(reader) {
		return reader, nil
	}
	inferred, ok := es.(store.StreamReader)
	if !ok || isNilValue(inferred) {
		return nil, ErrNilStreamReader
	}
	return inferred, nil
}

func validateCodec[E any](codec EventCodec[E]) error {
	if isNilValue(codec) {
		return ErrNilCodec
	}
	if v, ok := codec.(interface{ validate() error }); ok {
		return v.validate()
	}
	return nil
}

// EventRepository implements eventsalsa.dev/cqrs/persistence.EventRepository[E] using
// dedicated narrow PostgreSQL transactions for Load (pgx.ReadOnly) and Append (read-write),
// and exposes LoadTx / AppendTx for explicit caller-managed transactions via InTx / InReadTx.
type EventRepository[E any] struct {
	db   TxBeginner
	core *eventRepoCore[E]
}

// NewEventRepository validates cfg and returns an EventRepository[E].
func NewEventRepository[E any](cfg EventRepositoryConfig[E]) (*EventRepository[E], error) { //nolint:gocritic // hugeParam: value config simplifies caller literals
	if isNilValue(cfg.DB) {
		return nil, ErrNilDB
	}
	core, err := newEventRepoCore(cfg)
	if err != nil {
		return nil, err
	}
	return &EventRepository[E]{
		db:   cfg.DB,
		core: core,
	}, nil
}

// Load reads and batch-decodes the persisted event stream for id inside a short pgx.ReadOnly
// transaction that commits and releases the connection before returning.
func (r *EventRepository[E]) Load(
	ctx context.Context,
	id string,
) (events []E, version int64, err error) {
	if ctx == nil {
		return nil, 0, persistence.ErrNilContext
	}
	if strings.TrimSpace(id) == "" {
		return nil, 0, persistence.ErrEmptyTargetID
	}

	err = InReadTx(ctx, r.db, func(txCtx context.Context, tx pgx.Tx) error {
		var readErr error
		events, version, readErr = r.core.loadTx(txCtx, tx, id)
		return readErr
	})
	if err != nil {
		return nil, 0, err
	}
	return events, version, nil
}

// Append batch-encodes domain events inside InTx (passing the active pgx.Tx as DBTX), stamps
// missing stream metadata and cqrs observability fields, and appends optimistically at
// expectedVersion alongside inline projections.
func (r *EventRepository[E]) Append(ctx context.Context, id string, expectedVersion int64, events []E) error {
	if ctx == nil {
		return persistence.ErrNilContext
	}
	if strings.TrimSpace(id) == "" {
		return persistence.ErrEmptyTargetID
	}
	if expectedVersion < 0 {
		return persistence.ErrInvalidVersion
	}
	if len(events) == 0 {
		return nil
	}

	return InTx(ctx, r.db, func(txCtx context.Context, tx pgx.Tx) error {
		return r.core.appendTx(txCtx, tx, id, expectedVersion, events)
	})
}

// LoadTx reads and batch-decodes the persisted event stream for id using caller-managed tx.
func (r *EventRepository[E]) LoadTx(
	ctx context.Context,
	tx pgx.Tx,
	id string,
) (events []E, version int64, err error) {
	return r.core.loadTx(ctx, tx, id)
}

// AppendTx batch-encodes domain events and appends them with inline projections using caller-managed tx.
func (r *EventRepository[E]) AppendTx(
	ctx context.Context,
	tx pgx.Tx,
	id string,
	expectedVersion int64,
	events []E,
) error {
	return r.core.appendTx(ctx, tx, id, expectedVersion, events)
}

func (c *eventRepoCore[E]) loadTx(
	ctx context.Context,
	tx pgx.Tx,
	id string,
) (events []E, version int64, err error) {
	if ctx == nil {
		return nil, 0, persistence.ErrNilContext
	}
	if isNilValue(tx) {
		return nil, 0, ErrNilTx
	}
	if strings.TrimSpace(id) == "" {
		return nil, 0, persistence.ErrEmptyTargetID
	}

	stream, err := c.reader.ReadStream(ctx, tx, c.streamType, id, nil, nil)
	if err != nil {
		return nil, 0, err
	}
	if stream.IsEmpty() {
		return nil, 0, nil
	}
	decoded, err := c.decodeEvents(ctx, tx, stream.Events)
	if err != nil {
		return nil, 0, err
	}
	return decoded, stream.Version(), nil
}

func (c *eventRepoCore[E]) decodeEvents(
	ctx context.Context,
	db DBTX,
	events []store.PersistedEvent,
) ([]E, error) {
	if len(events) == 0 {
		return nil, nil
	}
	decoded, err := c.codec.Decode(ctx, db, events)
	if err != nil {
		return nil, err
	}
	if len(decoded) != len(events) {
		return nil, ErrCodecCountMismatch
	}
	return decoded, nil
}

func (c *eventRepoCore[E]) appendTx(
	ctx context.Context,
	tx pgx.Tx,
	id string,
	expectedVersion int64,
	events []E,
) error {
	if ctx == nil {
		return persistence.ErrNilContext
	}
	if isNilValue(tx) {
		return ErrNilTx
	}
	if strings.TrimSpace(id) == "" {
		return persistence.ErrEmptyTargetID
	}
	if expectedVersion < 0 {
		return persistence.ErrInvalidVersion
	}
	if len(events) == 0 {
		return nil
	}

	storeEvents, err := c.encodeEvents(ctx, tx, id, events)
	if err != nil {
		return err
	}
	return c.appendEncodedInTx(ctx, tx, expectedVersion, storeEvents)
}

func (c *eventRepoCore[E]) encodeEvents(
	ctx context.Context,
	db DBTX,
	id string,
	events []E,
) ([]store.Event, error) {
	obs, _ := cqrs.ObservabilityFromContext(ctx)
	causationID := firstNonEmpty(obs.CommandID, obs.CausationID)

	encoded, err := c.codec.Encode(ctx, db, c.streamType, id, events)
	if err != nil {
		return nil, err
	}
	if len(encoded) != len(events) {
		return nil, ErrCodecCountMismatch
	}

	normalized := slices.Clone(encoded)
	for i := range normalized {
		if normErr := c.normalizeEvent(&normalized[i], id, obs.TraceID, causationID); normErr != nil {
			return nil, normErr
		}
	}
	return normalized, nil
}

func (c *eventRepoCore[E]) normalizeEvent(
	se *store.Event,
	id string,
	traceID string,
	causationID string,
) error {
	if se.StreamType == "" {
		se.StreamType = c.streamType
	} else if se.StreamType != c.streamType {
		return ErrStreamMismatch
	}
	if se.StreamID == "" {
		se.StreamID = id
	} else if se.StreamID != id {
		return ErrStreamMismatch
	}
	if strings.TrimSpace(se.EventType) == "" {
		return ErrEmptyEventType
	}
	if se.EventID == uuid.Nil() {
		se.EventID = c.idGen()
	}
	if se.EventVersion <= 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidEventVersion, se.EventVersion)
	}
	if se.CreatedAt.IsZero() {
		se.CreatedAt = c.clock()
	}
	if !se.TraceID.Valid && traceID != "" {
		se.TraceID = store.NullString{String: traceID, Valid: true}
	}
	if !se.CausationID.Valid && causationID != "" {
		se.CausationID = store.NullString{String: causationID, Valid: true}
	}
	return nil
}

func (c *eventRepoCore[E]) appendEncodedInTx(
	ctx context.Context,
	tx pgx.Tx,
	expectedVersion int64,
	storeEvents []store.Event,
) error {
	res, err := c.eventStore.Append(ctx, tx, store.Exact(expectedVersion), storeEvents)
	if err != nil {
		if errors.Is(err, store.ErrOptimisticConcurrency) {
			return wrapConcurrencyConflict(err)
		}
		return err
	}

	return c.runProjections(ctx, tx, res.Events)
}

func (c *eventRepoCore[E]) runProjections(ctx context.Context, tx pgx.Tx, persisted []store.PersistedEvent) error {
	if len(persisted) == 0 {
		return nil
	}
	for _, bp := range c.batchProjections {
		if err := bp.Handle(ctx, tx, persisted); err != nil {
			return err
		}
	}
	for _, p := range c.projections {
		for i := range persisted {
			if err := p.Handle(ctx, tx, persisted[i]); err != nil {
				return err
			}
		}
	}
	return nil
}
