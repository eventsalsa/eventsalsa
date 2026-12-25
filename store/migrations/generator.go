// Package migrations provides SQL migration generation for event sourcing infrastructure.
package migrations

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultPartitionSize     = int64(10000000)
	defaultInitialPartitions = 4
	maxPGIdentifierBytes     = 63
	identHashBytes           = 4
)

// PartitionStrategy defines the partitioning approach for the events table.
type PartitionStrategy string

const (
	// PartitionStrategyNone disables partitioning (default: standard unpartitioned events table).
	PartitionStrategyNone PartitionStrategy = "none"

	// PartitionStrategyNative generates PostgreSQL declarative RANGE partitioning with pre-created partitions.
	PartitionStrategyNative PartitionStrategy = "native"

	// PartitionStrategyPartman generates pg_partman extension setup for dynamic partition management.
	PartitionStrategyPartman PartitionStrategy = "partman"
)

// PartmanMaintenance defines how pg_partman maintenance is automated.
type PartmanMaintenance string

const (
	// PartmanMaintenanceNone generates standard partman setup without cron/bgw (manual or external cron).
	PartmanMaintenanceNone PartmanMaintenance = "none"

	// PartmanMaintenanceBGW generates setup comments and postgresql.conf instructions for pg_partman_bgw.
	PartmanMaintenanceBGW PartmanMaintenance = "bgw"

	// PartmanMaintenancePgCron generates pg_cron extension creation and scheduled maintenance job.
	PartmanMaintenancePgCron PartmanMaintenance = "pg_cron"
)

// PartitionConfig defines partitioning options for the events table.
// Zero values select defaults; unknown non-empty enum values and negative
// sizes or counts return validation errors.
type PartitionConfig struct {
	// Strategy determines how partitioning is handled (none, native, partman).
	// Empty string defaults to PartitionStrategyNone.
	Strategy PartitionStrategy

	// PartmanSchema is the schema where the pg_partman extension is installed. Defaults to "partman".
	PartmanSchema string

	// PartmanMaintenance specifies the automated maintenance mechanism for pg_partman (none, bgw, pg_cron).
	// Empty string defaults to PartmanMaintenanceNone.
	PartmanMaintenance PartmanMaintenance

	// PartitionSize is the number of global_position sequence values per partition (e.g. 10_000_000).
	// Zero defaults to 10,000,000; negative values return a validation error.
	PartitionSize int64

	// InitialPartitions is the number of initial partitions to generate (for native or partman premake).
	// Zero defaults to 4; negative values return a validation error.
	InitialPartitions int
}

// Config configures migration generation.
type Config struct {
	// OutputFolder is the directory where the migration file will be written
	OutputFolder string

	// OutputFilename is the name of the migration file
	OutputFilename string

	// EventsTable is the name of the events table
	EventsTable string

	// StreamHeadsTable is the name of the stream version tracking table
	StreamHeadsTable string

	// Partitioning configures optional table partitioning for the events table
	Partitioning PartitionConfig
}

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	timestamp := time.Now().Format("20060102150405")
	return Config{
		OutputFolder:     "migrations",
		OutputFilename:   fmt.Sprintf("%s_init_event_sourcing.sql", timestamp),
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyNone,
			PartitionSize:      10000000,
			InitialPartitions:  4,
			PartmanSchema:      "partman",
			PartmanMaintenance: PartmanMaintenanceNone,
		},
	}
}

// GeneratePostgres generates a PostgreSQL migration file.
// Zero values in config select DefaultConfig defaults; invalid table
// identifiers, unknown non-empty partitioning enum values, negative partition
// sizes or counts, and native partition ranges that overflow int64 return
// errors before any directory or file is created.
func GeneratePostgres(config *Config) error {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return err
	}

	sql, err := SQL(&normalized)
	if err != nil {
		return err
	}

	// Ensure output folder exists
	if err := os.MkdirAll(normalized.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("failed to create output folder: %w", err)
	}

	outputPath := filepath.Join(normalized.OutputFolder, normalized.OutputFilename)
	if err := os.WriteFile(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("failed to write migration file: %w", err)
	}

	return nil
}

// SQL returns the PostgreSQL migration DDL for the supplied configuration.
// Zero values in config select DefaultConfig defaults; invalid table
// identifiers, unknown non-empty partitioning enum values, negative partition
// sizes or counts, and native partition ranges that overflow int64 return
// errors.
func SQL(config *Config) (string, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return "", err
	}

	eventsIdent, err := parseTableIdentifier(normalized.EventsTable)
	if err != nil {
		return "", err
	}
	streamHeadsIdent, err := parseTableIdentifier(normalized.StreamHeadsTable)
	if err != nil {
		return "", err
	}

	switch normalized.Partitioning.Strategy {
	case PartitionStrategyNone:
		return generateUnpartitionedSQL(eventsIdent, streamHeadsIdent), nil
	case PartitionStrategyNative:
		return generateNativePartitionedSQL(&normalized, eventsIdent, streamHeadsIdent)
	case PartitionStrategyPartman:
		return generatePartmanPartitionedSQL(&normalized, eventsIdent, streamHeadsIdent)
	default:
		return "", invalidPartitionStrategyError(normalized.Partitioning.Strategy)
	}
}

func normalizeConfig(config *Config) (Config, error) {
	normalized := DefaultConfig()
	if config == nil {
		return normalized, nil
	}

	if config.OutputFolder != "" {
		normalized.OutputFolder = config.OutputFolder
	}
	if config.OutputFilename != "" {
		normalized.OutputFilename = config.OutputFilename
	}
	if config.EventsTable != "" {
		normalized.EventsTable = config.EventsTable
	}
	if config.StreamHeadsTable != "" {
		normalized.StreamHeadsTable = config.StreamHeadsTable
	}
	if err := normalizePartitionConfig(&normalized.Partitioning, config.Partitioning); err != nil {
		return Config{}, err
	}

	if strings.TrimSpace(normalized.OutputFolder) == "" {
		return Config{}, fmt.Errorf("output folder cannot be empty")
	}
	if strings.TrimSpace(normalized.OutputFilename) == "" ||
		normalized.OutputFilename == "." ||
		normalized.OutputFilename == ".." ||
		strings.HasSuffix(normalized.OutputFilename, string(os.PathSeparator)) {
		return Config{}, fmt.Errorf("invalid output filename %q", normalized.OutputFilename)
	}

	return normalized, nil
}

func normalizePartitionConfig(dst *PartitionConfig, src PartitionConfig) error {
	if src.Strategy != "" {
		if err := validatePartitionStrategy(src.Strategy); err != nil {
			return err
		}
		dst.Strategy = src.Strategy
	}
	if src.PartitionSize < 0 {
		return fmt.Errorf(
			"invalid partition size %d: must be greater than 0 (or 0 to use default %d)",
			src.PartitionSize,
			defaultPartitionSize,
		)
	}
	if src.PartitionSize > 0 {
		dst.PartitionSize = src.PartitionSize
	}
	if src.InitialPartitions < 0 {
		return fmt.Errorf(
			"invalid initial partitions %d: must be greater than 0 (or 0 to use default %d)",
			src.InitialPartitions,
			defaultInitialPartitions,
		)
	}
	if src.InitialPartitions > 0 {
		dst.InitialPartitions = src.InitialPartitions
	}
	if src.PartmanSchema != "" {
		if strings.TrimSpace(src.PartmanSchema) == "" {
			return fmt.Errorf("invalid partman schema %q: must not be blank", src.PartmanSchema)
		}
		dst.PartmanSchema = src.PartmanSchema
	}
	if src.PartmanMaintenance != "" {
		if err := validatePartmanMaintenance(src.PartmanMaintenance); err != nil {
			return err
		}
		dst.PartmanMaintenance = src.PartmanMaintenance
	}

	return nil
}

func validatePartitionStrategy(strategy PartitionStrategy) error {
	switch strategy {
	case PartitionStrategyNone, PartitionStrategyNative, PartitionStrategyPartman:
		return nil
	default:
		return invalidPartitionStrategyError(strategy)
	}
}

func validatePartmanMaintenance(maintenance PartmanMaintenance) error {
	switch maintenance {
	case PartmanMaintenanceNone, PartmanMaintenanceBGW, PartmanMaintenancePgCron:
		return nil
	default:
		return invalidPartmanMaintenanceError(maintenance)
	}
}

func invalidPartitionStrategyError(strategy PartitionStrategy) error {
	return fmt.Errorf(
		"invalid partition strategy %q: expected %q, %q, or %q",
		strategy,
		PartitionStrategyNone,
		PartitionStrategyNative,
		PartitionStrategyPartman,
	)
}

func invalidPartmanMaintenanceError(maintenance PartmanMaintenance) error {
	return fmt.Errorf(
		"invalid partman maintenance mode %q: expected %q, %q, or %q",
		maintenance,
		PartmanMaintenanceNone,
		PartmanMaintenanceBGW,
		PartmanMaintenancePgCron,
	)
}

func generateUnpartitionedSQL(eventsIdent, streamHeadsIdent tableIdentifier) string {
	eventsTable := eventsIdent.qualified()
	streamHeadsTable := streamHeadsIdent.qualified()

	return fmt.Sprintf(`-- Event Sourcing Infrastructure Migration
-- Generated: %s

%s-- Events table stores all domain events in append-only fashion
CREATE TABLE IF NOT EXISTS %s (
    global_position BIGSERIAL PRIMARY KEY,
    transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    event_id UUID NOT NULL UNIQUE,
    event_type TEXT NOT NULL,
    event_version INT NOT NULL DEFAULT 1,
    payload BYTEA NOT NULL,
    trace_id TEXT,
    causation_id TEXT,
    metadata JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    -- Ensure version uniqueness per stream
    UNIQUE (stream_type, stream_id, stream_version)
);

-- Index for stream reads
CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, stream_id, stream_version);

-- Index for event type queries
CREATE INDEX IF NOT EXISTS %s 
    ON %s (event_type, global_position);

-- Index for distributed trace lookups
CREATE INDEX IF NOT EXISTS %s 
    ON %s (trace_id) WHERE trace_id IS NOT NULL;

-- Index for scoped sequential reads (stream_type + global_position)
CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, global_position);

-- Index for transaction-ordered / snapshot-aware reads
CREATE INDEX IF NOT EXISTS %s 
    ON %s (transaction_id, global_position);

-- Stream heads table tracks the current version of each stream
-- Provides O(1) version lookup for event append operations
-- Primary key (stream_type, stream_id) ensures one row per stream
CREATE TABLE IF NOT EXISTS %s (
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (stream_type, stream_id)
);

-- Index for observability
CREATE INDEX IF NOT EXISTS %s 
    ON %s (updated_at);
`,
		time.Now().Format(time.RFC3339),
		schemaStatements(eventsIdent, streamHeadsIdent),
		eventsTable,
		indexName(eventsIdent, "_stream"), eventsTable,
		indexName(eventsIdent, "_event_type"), eventsTable,
		indexName(eventsIdent, "_trace"), eventsTable,
		indexName(eventsIdent, "_stream_type_position"), eventsTable,
		indexName(eventsIdent, "_transaction_position"), eventsTable,
		streamHeadsTable,
		indexName(streamHeadsIdent, "_updated"), streamHeadsTable,
	)
}

func generateNativePartitionedSQL(config *Config, eventsIdent, streamHeadsIdent tableIdentifier) (string, error) {
	partitionSize := config.Partitioning.PartitionSize
	if partitionSize <= 0 {
		return "", fmt.Errorf("invalid partition size %d: must be greater than 0", partitionSize)
	}

	initialPartitions := config.Partitioning.InitialPartitions
	if initialPartitions <= 0 {
		return "", fmt.Errorf("invalid initial partitions %d: must be greater than 0", initialPartitions)
	}

	if err := validatePartitionRange(partitionSize, initialPartitions); err != nil {
		return "", err
	}

	eventsTable := eventsIdent.qualified()
	streamHeadsTable := streamHeadsIdent.qualified()
	seqName := eventsIdent.formatDerived("_global_position_seq")
	seqLiteral := escapeSQLLiteral(seqName)

	var sb strings.Builder
	fmt.Fprintf(&sb, `-- Event Sourcing Infrastructure Migration (Native RANGE Partitioned)
-- Generated: %s

%s-- Sequence for global_position across partitions
CREATE SEQUENCE IF NOT EXISTS %s;

-- Partitioned events table by global_position RANGE
CREATE TABLE IF NOT EXISTS %s (
    global_position BIGINT NOT NULL DEFAULT nextval('%s'),
    transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    event_id UUID NOT NULL,
    event_type TEXT NOT NULL,
    event_version INT NOT NULL DEFAULT 1,
    payload BYTEA NOT NULL,
    trace_id TEXT,
    causation_id TEXT,
    metadata JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (global_position)
) PARTITION BY RANGE (global_position);
`,
		time.Now().Format(time.RFC3339),
		schemaStatements(eventsIdent, streamHeadsIdent),
		seqName,
		eventsTable,
		seqLiteral,
	)

	sb.WriteString("\n-- Pre-allocated initial partitions\n")
	for p := 0; p < initialPartitions; p++ {
		fromPos := int64(p)*partitionSize + 1
		toPos := int64(p+1)*partitionSize + 1
		partitionName := eventsIdent.formatDerived(fmt.Sprintf("_p%010d_p%010d", fromPos, toPos-1))

		fmt.Fprintf(&sb, "CREATE TABLE IF NOT EXISTS %s PARTITION OF %s\n    FOR VALUES FROM (%d) TO (%d);\n\n",
			partitionName, eventsTable, fromPos, toPos)
	}

	fmt.Fprintf(&sb, `-- Indexes on parent table (automatically applied to child partitions)
CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, stream_id, stream_version);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (event_type, global_position);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (trace_id) WHERE trace_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, global_position);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (transaction_id, global_position);

-- Stream heads table tracks the current version of each stream
CREATE TABLE IF NOT EXISTS %s (
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (stream_type, stream_id)
);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (updated_at);
`,
		indexName(eventsIdent, "_stream"), eventsTable,
		indexName(eventsIdent, "_event_type"), eventsTable,
		indexName(eventsIdent, "_trace"), eventsTable,
		indexName(eventsIdent, "_stream_type_position"), eventsTable,
		indexName(eventsIdent, "_transaction_position"), eventsTable,
		streamHeadsTable,
		indexName(streamHeadsIdent, "_updated"), streamHeadsTable,
	)

	return sb.String(), nil
}

func generatePartmanPartitionedSQL(config *Config, eventsIdent, streamHeadsIdent tableIdentifier) (string, error) {
	partitionSize := config.Partitioning.PartitionSize
	if partitionSize <= 0 {
		return "", fmt.Errorf("invalid partition size %d: must be greater than 0", partitionSize)
	}

	premake := config.Partitioning.InitialPartitions
	if premake <= 0 {
		return "", fmt.Errorf("invalid initial partitions %d: must be greater than 0", premake)
	}

	partmanSchema := config.Partitioning.PartmanSchema
	if strings.TrimSpace(partmanSchema) == "" {
		return "", fmt.Errorf("invalid partman schema %q: must not be blank", partmanSchema)
	}

	eventsTable := eventsIdent.qualified()
	streamHeadsTable := streamHeadsIdent.qualified()
	seqName := eventsIdent.formatDerived("_global_position_seq")
	seqLiteral := escapeSQLLiteral(seqName)

	var sb strings.Builder
	fmt.Fprintf(&sb, `-- Event Sourcing Infrastructure Migration (pg_partman Managed)
-- Generated: %s

-- Ensure pg_partman schema and extension exist
CREATE SCHEMA IF NOT EXISTS %s;
CREATE EXTENSION IF NOT EXISTS pg_partman WITH SCHEMA %s;

%s-- Sequence for global_position across partitions
CREATE SEQUENCE IF NOT EXISTS %s;

-- Partitioned events table by global_position RANGE
CREATE TABLE IF NOT EXISTS %s (
    global_position BIGINT NOT NULL DEFAULT nextval('%s'),
    transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    event_id UUID NOT NULL,
    event_type TEXT NOT NULL,
    event_version INT NOT NULL DEFAULT 1,
    payload BYTEA NOT NULL,
    trace_id TEXT,
    causation_id TEXT,
    metadata JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (global_position)
) PARTITION BY RANGE (global_position);
`,
		time.Now().Format(time.RFC3339),
		partmanSchema,
		partmanSchema,
		schemaStatements(eventsIdent, streamHeadsIdent),
		seqName,
		eventsTable,
		seqLiteral,
	)

	fmt.Fprintf(&sb, `
-- Indexes on parent table (automatically applied to child partitions)
CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, stream_id, stream_version);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (event_type, global_position);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (trace_id) WHERE trace_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS %s 
    ON %s (stream_type, global_position);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (transaction_id, global_position);

-- Stream heads table tracks the current version of each stream
CREATE TABLE IF NOT EXISTS %s (
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (stream_type, stream_id)
);

CREATE INDEX IF NOT EXISTS %s 
    ON %s (updated_at);

`,
		indexName(eventsIdent, "_stream"), eventsTable,
		indexName(eventsIdent, "_event_type"), eventsTable,
		indexName(eventsIdent, "_trace"), eventsTable,
		indexName(eventsIdent, "_stream_type_position"), eventsTable,
		indexName(eventsIdent, "_transaction_position"), eventsTable,
		streamHeadsTable,
		indexName(streamHeadsIdent, "_updated"), streamHeadsTable,
	)

	writePartmanRegistration(&sb, eventsIdent, partmanSchema, partitionSize, premake)

	switch config.Partitioning.PartmanMaintenance {
	case PartmanMaintenancePgCron:
		cronJobNameLiteral := escapeSQLLiteral("partman-maintenance-" + eventsTable)
		fmt.Fprintf(&sb, `
-- Automated maintenance with pg_cron
CREATE EXTENSION IF NOT EXISTS pg_cron;
SELECT cron.schedule('%s', '0 * * * *', $$CALL %s.run_maintenance_proc()$$);
`, cronJobNameLiteral, partmanSchema)

	case PartmanMaintenanceBGW:
		sb.WriteString(`
-- pg_partman Background Worker (BGW) Configuration:
-- To enable automatic maintenance via Postgres Background Worker, configure postgresql.conf:
--   shared_preload_libraries = 'pg_partman_bgw'
--   pg_partman_bgw.interval = 3600
--   pg_partman_bgw.role = 'postgres'
--   pg_partman_bgw.dbname = '<your_database_name>'
`)

	case PartmanMaintenanceNone:
		fmt.Fprintf(&sb, `
-- pg_partman Manual / External Maintenance:
-- Run or schedule the following maintenance procedure periodically:
--   CALL %s.run_maintenance_proc();
`, partmanSchema)

	default:
		return "", invalidPartmanMaintenanceError(config.Partitioning.PartmanMaintenance)
	}

	return sb.String(), nil
}

func writePartmanRegistration(sb *strings.Builder, eventsIdent tableIdentifier, partmanSchema string, partitionSize int64, premake int) {
	if eventsIdent.schema == "" {
		// Resolve the target schema dynamically from search_path via current_schema().
		fmt.Fprintf(sb, `-- Register partitioned table with pg_partman
DO $$
DECLARE
    v_parent_table text := format('%%I.%%I', current_schema(), '%s');
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM %s.part_config
        WHERE parent_table = v_parent_table
    ) THEN
        PERFORM %s.create_parent(
            p_parent_table => v_parent_table,
            p_control => 'global_position',
            p_type => 'range',
            p_interval => '%d',
            p_premake => %d
        );
    END IF;
END
$$;
`,
			escapeSQLLiteral(eventsIdent.tableName),
			partmanSchema,
			partmanSchema,
			partitionSize,
			premake,
		)
		return
	}

	parentTableLiteral := escapeSQLLiteral(eventsIdent.qualified())
	fmt.Fprintf(sb, `-- Register partitioned table with pg_partman
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM %s.part_config
        WHERE parent_table = '%s'
    ) THEN
        PERFORM %s.create_parent(
            p_parent_table => '%s',
            p_control => 'global_position',
            p_type => 'range',
            p_interval => '%d',
            p_premake => %d
        );
    END IF;
END
$$;
`,
		partmanSchema,
		parentTableLiteral,
		partmanSchema,
		parentTableLiteral,
		partitionSize,
		premake,
	)
}

func validatePartitionRange(partitionSize int64, initialPartitions int) error {
	// Native partitions cover [1, 1 + initialPartitions*partitionSize), so the
	// final exclusive bound must fit in int64 (PostgreSQL BIGINT).
	maxSpan := int64(math.MaxInt64 - 1)
	if int64(initialPartitions) > maxSpan/partitionSize {
		return fmt.Errorf(
			"partition range overflows int64: partition_size=%d, initial_partitions=%d",
			partitionSize,
			initialPartitions,
		)
	}
	return nil
}

type tableIdentifier struct {
	schema    string
	table     string
	tableName string
	quoted    bool
}

func (t tableIdentifier) qualified() string {
	if t.schema == "" {
		return t.table
	}
	return t.schema + "." + t.table
}

func (t tableIdentifier) formatDerived(suffix string) string {
	name := fitPGIdentifier("", t.tableName, suffix)
	if t.quoted {
		name = quotePGIdentifier(name)
	}
	if t.schema == "" {
		return name
	}
	return t.schema + "." + name
}

func parseTableIdentifier(raw string) (tableIdentifier, error) {
	parts, err := splitQualifiedIdentifier(raw)
	if err != nil {
		return tableIdentifier{}, err
	}
	if len(parts) > 2 {
		return tableIdentifier{}, fmt.Errorf("invalid table identifier %q: expected [schema.]table", raw)
	}

	if len(parts) == 1 {
		tableName, quoted, uErr := unquotePGIdentifier(parts[0])
		if uErr != nil {
			return tableIdentifier{}, fmt.Errorf("invalid table identifier %q: %w", raw, uErr)
		}
		return tableIdentifier{
			table:     parts[0],
			tableName: tableName,
			quoted:    quoted,
		}, nil
	}

	if _, _, sErr := unquotePGIdentifier(parts[0]); sErr != nil {
		return tableIdentifier{}, fmt.Errorf("invalid schema identifier in %q: %w", raw, sErr)
	}
	tableName, quoted, tErr := unquotePGIdentifier(parts[1])
	if tErr != nil {
		return tableIdentifier{}, fmt.Errorf("invalid table identifier in %q: %w", raw, tErr)
	}

	return tableIdentifier{
		schema:    parts[0],
		table:     parts[1],
		tableName: tableName,
		quoted:    quoted,
	}, nil
}

func splitQualifiedIdentifier(raw string) ([]string, error) {
	var parts []string
	var cur strings.Builder
	inQuotes := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inQuotes {
			cur.WriteByte(ch)
			if ch == '"' {
				if i+1 < len(raw) && raw[i+1] == '"' {
					cur.WriteByte(raw[i+1])
					i++
				} else {
					inQuotes = false
				}
			}
			continue
		}

		switch ch {
		case '"':
			inQuotes = true
			cur.WriteByte(ch)
		case '.':
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}

	if inQuotes {
		return nil, fmt.Errorf("invalid table identifier %q: unterminated double quote", raw)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts, nil
}

func unquotePGIdentifier(ident string) (name string, quoted bool, err error) {
	if ident == "" {
		return "", false, fmt.Errorf("empty identifier")
	}
	if ident[0] != '"' {
		if strings.ContainsRune(ident, '"') {
			return "", false, fmt.Errorf("unexpected quote in unquoted identifier %q", ident)
		}
		return foldASCII(ident), false, nil
	}
	if len(ident) < 2 || ident[len(ident)-1] != '"' {
		return "", false, fmt.Errorf("unterminated quoted identifier %q", ident)
	}

	var sb strings.Builder
	for i := 1; i < len(ident)-1; i++ {
		if ident[i] == '"' {
			if i+1 >= len(ident)-1 || ident[i+1] != '"' {
				return "", false, fmt.Errorf("unescaped quote in identifier %q", ident)
			}
			sb.WriteByte('"')
			i++
			continue
		}
		sb.WriteByte(ident[i])
	}
	if sb.Len() == 0 {
		return "", false, fmt.Errorf("empty quoted identifier")
	}
	return sb.String(), true, nil
}

func foldASCII(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		sb.WriteByte(b)
	}
	return sb.String()
}

func quotePGIdentifier(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func fitPGIdentifier(prefix, base, suffix string) string {
	full := prefix + base + suffix
	if len(full) <= maxPGIdentifierBytes {
		return full
	}

	sum := sha256.Sum256([]byte(full))
	hash := hex.EncodeToString(sum[:identHashBytes])
	maxBase := maxPGIdentifierBytes - len(prefix) - 1 - len(hash) - len(suffix)
	if maxBase < 0 {
		return truncateUTF8(hash, maxPGIdentifierBytes)
	}
	return prefix + truncateUTF8(base, maxBase) + "_" + hash + suffix
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return s[:n]
}

func schemaStatements(tables ...tableIdentifier) string {
	seen := make(map[string]struct{})
	var statements []string

	for _, tbl := range tables {
		if tbl.schema == "" {
			continue
		}
		if _, ok := seen[tbl.schema]; ok {
			continue
		}

		seen[tbl.schema] = struct{}{}
		statements = append(statements, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;\n", tbl.schema))
	}

	if len(statements) == 0 {
		return ""
	}

	return strings.Join(statements, "") + "\n"
}

func escapeSQLLiteral(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

func indexName(table tableIdentifier, suffix string) string {
	return fitPGIdentifier("idx_", sanitizeIndexBase(table.tableName), suffix)
}

func sanitizeIndexBase(tableName string) string {
	var sb strings.Builder
	sb.Grow(len(tableName))
	for _, r := range tableName {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	return sb.String()
}
