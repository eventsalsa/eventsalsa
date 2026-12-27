package postgres

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/internal/pgident"
)

const (
	// DefaultEntriesTable is the default active dead-letter entries table name.
	DefaultEntriesTable = "dlq_entries"

	// DefaultArchiveTable is the default terminal archive table name.
	DefaultArchiveTable = "dlq_archive"

	// DefaultLeaseDuration is the default redrive claim lease duration.
	DefaultLeaseDuration = 5 * time.Minute

	// DefaultFinalizeTimeout is the default timeout for detached post-redrive
	// finalization, failure release, and rollback operations.
	DefaultFinalizeTimeout = 5 * time.Second
)

// DBTX abstracts query execution across *pgxpool.Pool, *pgx.Conn, and pgx.Tx.
type DBTX interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TxBeginner abstracts starting PostgreSQL transactions across *pgxpool.Pool and *pgx.Conn.
type TxBeginner interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

// TxRedriver replays a dead-letter entry inside the caller's PostgreSQL transaction
// managed by RedriveTx.
type TxRedriver func(ctx context.Context, tx pgx.Tx, entry dlq.Entry) error

// Config configures a PostgreSQL dead-letter Store.
// Zero-value fields default in NewStore unless explicitly overridden with an
// Option function, in which case invalid values fail validation.
type Config struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	EntriesTable       string
	ArchiveTable       string
	LeaseDuration      time.Duration
	FinalizeTimeout    time.Duration
	Observer           dlq.Observer
	Clock              func() time.Time
	IDGen              func() uuid.UUID
	entriesTableSet    bool
	archiveTableSet    bool
	leaseDurationSet   bool
	finalizeTimeoutSet bool
	observerSet        bool
	clockSet           bool
	idGenSet           bool
}

// Option configures a Store Config.
type Option func(*Config)

// WithEntriesTable sets the active dead-letter entries table name ([schema.]table).
func WithEntriesTable(table string) Option {
	return func(c *Config) {
		c.EntriesTable = table
		c.entriesTableSet = true
	}
}

// WithArchiveTable sets the terminal archive table name ([schema.]table).
func WithArchiveTable(table string) Option {
	return func(c *Config) {
		c.ArchiveTable = table
		c.archiveTableSet = true
	}
}

// WithLeaseDuration sets the default lease duration for redrive claims.
func WithLeaseDuration(d time.Duration) Option {
	return func(c *Config) {
		c.LeaseDuration = d
		c.leaseDurationSet = true
	}
}

// WithFinalizeTimeout sets the timeout for detached post-redrive finish,
// failure release, and rollback operations.
func WithFinalizeTimeout(d time.Duration) Option {
	return func(c *Config) {
		c.FinalizeTimeout = d
		c.finalizeTimeoutSet = true
	}
}

// WithObserver sets the passive lifecycle telemetry observer.
func WithObserver(observer dlq.Observer) Option {
	return func(c *Config) {
		c.Observer = observer
		c.observerSet = true
	}
}

// WithClock sets the clock function used to generate timestamps.
func WithClock(clock func() time.Time) Option {
	return func(c *Config) {
		c.Clock = clock
		c.clockSet = true
	}
}

// WithIDGen sets the UUID generator function used for new entries.
func WithIDGen(idGen func() uuid.UUID) Option {
	return func(c *Config) {
		c.IDGen = idGen
		c.idGenSet = true
	}
}

// DefaultConfig returns a Config populated with production defaults.
func DefaultConfig() Config {
	return Config{
		EntriesTable:    DefaultEntriesTable,
		ArchiveTable:    DefaultArchiveTable,
		LeaseDuration:   DefaultLeaseDuration,
		FinalizeTimeout: DefaultFinalizeTimeout,
		Observer:        dlq.NoopObserver{},
		Clock:           func() time.Time { return time.Now().UTC() },
		IDGen:           uuid.New,
	}
}

// NewConfig constructs a Config starting from DefaultConfig and applying opts.
// Validation occurs in NewStore.
func NewConfig(opts ...Option) Config {
	cfg := DefaultConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// Store persists and manages dead-letter entries in PostgreSQL.
type Store struct { //nolint:govet // fieldalignment: readability over marginal memory savings
	entriesTable    string
	archiveTable    string
	leaseDuration   time.Duration
	finalizeTimeout time.Duration
	observer        dlq.Observer
	clock           func() time.Time
	idGen           func() uuid.UUID
}

// NewStore validates cfg and returns an immutable Store.
func NewStore(cfg Config) (*Store, error) { //nolint:gocritic // hugeParam: Config is passed by value per API contract
	entriesTable, archiveTable, err := resolveTables(&cfg)
	if err != nil {
		return nil, err
	}
	leaseDuration, finalizeTimeout, err := resolveDurations(&cfg)
	if err != nil {
		return nil, err
	}
	observer, clock, idGen, err := resolveCallbacks(&cfg)
	if err != nil {
		return nil, err
	}

	return &Store{
		entriesTable:    entriesTable,
		archiveTable:    archiveTable,
		leaseDuration:   leaseDuration,
		finalizeTimeout: finalizeTimeout,
		observer:        observer,
		clock:           clock,
		idGen:           idGen,
	}, nil
}

func resolveTables(cfg *Config) (entriesTable, archiveTable string, err error) {
	entriesRaw := cfg.EntriesTable
	if !cfg.entriesTableSet && entriesRaw == "" {
		entriesRaw = DefaultEntriesTable
	}
	entriesIdent, err := pgident.ParseTable(entriesRaw)
	if err != nil {
		return "", "", fmt.Errorf("entries table: %w", err)
	}

	archiveRaw := cfg.ArchiveTable
	if !cfg.archiveTableSet && archiveRaw == "" {
		archiveRaw = DefaultArchiveTable
	}
	archiveIdent, err := pgident.ParseTable(archiveRaw)
	if err != nil {
		return "", "", fmt.Errorf("archive table: %w", err)
	}

	if entriesIdent.Qualified() == archiveIdent.Qualified() {
		return "", "", fmt.Errorf("%w: entries table and archive table must differ (%q)", dlq.ErrInvalidTableName, entriesIdent.Qualified())
	}

	return entriesIdent.Qualified(), archiveIdent.Qualified(), nil
}

func resolveDurations(cfg *Config) (leaseDuration, finalizeTimeout time.Duration, err error) {
	leaseDuration = cfg.LeaseDuration
	if !cfg.leaseDurationSet && leaseDuration == 0 {
		leaseDuration = DefaultLeaseDuration
	}
	if leaseDuration <= 0 {
		return 0, 0, fmt.Errorf("%w: lease duration must be > 0 (got %s)", dlq.ErrInvalidOption, leaseDuration)
	}

	finalizeTimeout = cfg.FinalizeTimeout
	if !cfg.finalizeTimeoutSet && finalizeTimeout == 0 {
		finalizeTimeout = DefaultFinalizeTimeout
	}
	if finalizeTimeout <= 0 {
		return 0, 0, fmt.Errorf("%w: finalize timeout must be > 0 (got %s)", dlq.ErrInvalidOption, finalizeTimeout)
	}

	return leaseDuration, finalizeTimeout, nil
}

func resolveCallbacks(cfg *Config) (observer dlq.Observer, clock func() time.Time, idGen func() uuid.UUID, err error) {
	observer = cfg.Observer
	if cfg.observerSet && isNilValue(observer) {
		return nil, nil, nil, dlq.ErrNilObserver
	}
	if !cfg.observerSet && observer != nil && isNilValue(observer) {
		return nil, nil, nil, dlq.ErrNilObserver
	}
	if observer == nil {
		observer = dlq.NoopObserver{}
	}

	clock = cfg.Clock
	if cfg.clockSet && clock == nil {
		return nil, nil, nil, fmt.Errorf("%w: clock cannot be nil", dlq.ErrInvalidOption)
	}
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}

	idGen = cfg.IDGen
	if cfg.idGenSet && idGen == nil {
		return nil, nil, nil, fmt.Errorf("%w: id generator cannot be nil", dlq.ErrInvalidOption)
	}
	if idGen == nil {
		idGen = uuid.New
	}

	return observer, clock, idGen, nil
}
