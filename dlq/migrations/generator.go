package migrations

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/internal/pgident"
)

const (
	defaultInitialPartitions = 4
	maxInitialPartitions     = 1000
	defaultPartmanSchema     = "partman"
)

var retentionPattern = regexp.MustCompile(`^[1-9]\d* (day|days|week|weeks|month|months|year|years)$`)

// PartitionStrategy defines the partitioning approach for the archive table.
type PartitionStrategy string

const (
	// PartitionStrategyNone disables partitioning (standard unpartitioned archive table).
	PartitionStrategyNone PartitionStrategy = "none"

	// PartitionStrategyNative generates declarative RANGE (archived_at) partitioning
	// with pre-created time-range partitions and a DEFAULT partition.
	PartitionStrategyNative PartitionStrategy = "native"

	// PartitionStrategyPartman generates pg_partman extension setup for dynamic
	// time-range partition management of the archive table.
	PartitionStrategyPartman PartitionStrategy = "partman"
)

// PartitionInterval defines the supported time-range partition sizes for dlq_archive.
type PartitionInterval string

const (
	// PartitionIntervalDay creates daily archive partitions ("1 day").
	PartitionIntervalDay PartitionInterval = "1 day"

	// PartitionIntervalWeek creates weekly archive partitions ("1 week").
	PartitionIntervalWeek PartitionInterval = "1 week"

	// PartitionIntervalMonth creates monthly archive partitions ("1 month").
	PartitionIntervalMonth PartitionInterval = "1 month"
)

// PartmanMaintenance defines how pg_partman maintenance is automated.
type PartmanMaintenance string

const (
	// PartmanMaintenanceNone emits manual maintenance instructions only.
	PartmanMaintenanceNone PartmanMaintenance = "none"

	// PartmanMaintenanceBGW emits postgresql.conf instructions for pg_partman_bgw.
	PartmanMaintenanceBGW PartmanMaintenance = "bgw"

	// PartmanMaintenancePgCron emits pg_cron extension setup and scheduled job DDL.
	PartmanMaintenancePgCron PartmanMaintenance = "pg_cron"
)

// PartitionConfig configures optional RANGE partitioning on the archive table.
// Zero values select defaults; unknown non-empty enum values, negative counts,
// invalid pg_partman schema names, and malformed retention intervals fail
// validation before any file is written.
type PartitionConfig struct {
	Strategy           PartitionStrategy
	Interval           PartitionInterval
	PartmanSchema      string
	PartmanMaintenance PartmanMaintenance
	Retention          string
	InitialPartitions  int
}

// Config configures DLQ PostgreSQL migration generation.
type Config struct {
	OutputFolder   string
	OutputFilename string
	EntriesTable   string
	ArchiveTable   string
	Partitioning   PartitionConfig
}

// DefaultConfig returns the default migration configuration.
func DefaultConfig() Config {
	timestamp := time.Now().UTC().Format("20060102150405")
	return Config{
		OutputFolder:   "migrations",
		OutputFilename: fmt.Sprintf("%s_init_dlq.sql", timestamp),
		EntriesTable:   "dlq_entries",
		ArchiveTable:   "dlq_archive",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyNone,
			Interval:           PartitionIntervalMonth,
			PartmanSchema:      defaultPartmanSchema,
			PartmanMaintenance: PartmanMaintenanceNone,
			InitialPartitions:  defaultInitialPartitions,
		},
	}
}

// GeneratePostgres validates config, renders the migration DDL, and writes the
// migration file. No directory or file is created when validation fails.
func GeneratePostgres(config *Config) error {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return err
	}

	sql, err := renderSQL(&normalized)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(normalized.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("create output folder: %w", err)
	}

	outputPath := filepath.Join(normalized.OutputFolder, normalized.OutputFilename)
	if err := writeFileAtomic(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("write migration file: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath) //nolint:errcheck // best-effort temp cleanup
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() //nolint:errcheck // primary write error takes precedence
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close() //nolint:errcheck // primary chmod error takes precedence
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() //nolint:errcheck // primary sync error takes precedence
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// SQL validates config and returns the PostgreSQL migration DDL without
// writing to disk.
func SQL(config *Config) (string, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return "", err
	}
	return renderSQL(&normalized)
}

func renderSQL(normalized *Config) (string, error) {
	entriesIdent, err := pgident.ParseTable(normalized.EntriesTable)
	if err != nil {
		return "", fmt.Errorf("entries table: %w", err)
	}
	archiveIdent, err := pgident.ParseTable(normalized.ArchiveTable)
	if err != nil {
		return "", fmt.Errorf("archive table: %w", err)
	}
	if entriesIdent.Canonical() == archiveIdent.Canonical() {
		return "", fmt.Errorf("%w: entries table and archive table must differ (%q)", dlq.ErrInvalidTableName, entriesIdent.Canonical())
	}

	switch normalized.Partitioning.Strategy {
	case PartitionStrategyNone:
		return generateUnpartitionedSQL(entriesIdent, archiveIdent)
	case PartitionStrategyNative:
		return generateNativePartitionedSQL(normalized, entriesIdent, archiveIdent)
	case PartitionStrategyPartman:
		return generatePartmanPartitionedSQL(normalized, entriesIdent, archiveIdent)
	default:
		return "", invalidStrategyError(normalized.Partitioning.Strategy)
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
	if config.EntriesTable != "" {
		normalized.EntriesTable = config.EntriesTable
	}
	if config.ArchiveTable != "" {
		normalized.ArchiveTable = config.ArchiveTable
	}

	if err := normalizePartitionConfig(&normalized.Partitioning, &config.Partitioning); err != nil {
		return Config{}, err
	}

	if strings.TrimSpace(normalized.OutputFolder) == "" {
		return Config{}, fmt.Errorf("%w: output folder cannot be empty", dlq.ErrInvalidOption)
	}
	if err := validateOutputFilename(normalized.OutputFilename); err != nil {
		return Config{}, err
	}
	return normalized, nil
}

func normalizePartitionConfig(dst, src *PartitionConfig) error {
	if src.Strategy != "" {
		if err := validateStrategy(src.Strategy); err != nil {
			return err
		}
		dst.Strategy = src.Strategy
	}
	if src.Interval != "" {
		if err := validateInterval(src.Interval); err != nil {
			return err
		}
		dst.Interval = src.Interval
	}
	if src.InitialPartitions < 0 {
		return fmt.Errorf(
			"%w: invalid initial partitions %d: must be greater than 0 (or 0 for default %d)",
			dlq.ErrInvalidOption,
			src.InitialPartitions,
			defaultInitialPartitions,
		)
	}
	if src.InitialPartitions > maxInitialPartitions {
		return fmt.Errorf(
			"%w: invalid initial partitions %d: must be <= %d",
			dlq.ErrInvalidOption,
			src.InitialPartitions,
			maxInitialPartitions,
		)
	}
	if src.InitialPartitions > 0 {
		dst.InitialPartitions = src.InitialPartitions
	}
	if src.PartmanSchema != "" {
		if err := pgident.ValidatePart(src.PartmanSchema); err != nil {
			return fmt.Errorf("%w: invalid partman schema %q: %w", dlq.ErrInvalidOption, src.PartmanSchema, err)
		}
		dst.PartmanSchema = src.PartmanSchema
	}
	if src.PartmanMaintenance != "" {
		if err := validateMaintenance(src.PartmanMaintenance); err != nil {
			return err
		}
		dst.PartmanMaintenance = src.PartmanMaintenance
	}
	if src.Retention != "" {
		if !retentionPattern.MatchString(src.Retention) {
			return fmt.Errorf(
				"%w: invalid retention interval %q: expected '<N> day(s)|week(s)|month(s)|year(s)'",
				dlq.ErrInvalidOption,
				src.Retention,
			)
		}
		dst.Retention = src.Retention
	}
	return validateStrategyCompatibility(dst)
}

func validateStrategyCompatibility(cfg *PartitionConfig) error {
	if cfg.Strategy == PartitionStrategyPartman {
		return nil
	}
	if cfg.Retention != "" {
		return fmt.Errorf("%w: retention is only supported with partition strategy %q (got %q)", dlq.ErrInvalidOption, PartitionStrategyPartman, cfg.Strategy)
	}
	if cfg.PartmanMaintenance != PartmanMaintenanceNone {
		return fmt.Errorf("%w: partman maintenance mode %q is only supported with partition strategy %q (got %q)", dlq.ErrInvalidOption, cfg.PartmanMaintenance, PartitionStrategyPartman, cfg.Strategy)
	}
	return nil
}

func validateOutputFilename(filename string) error {
	if strings.TrimSpace(filename) == "" || strings.TrimSpace(filename) != filename {
		return fmt.Errorf("%w: invalid output filename %q", dlq.ErrInvalidOption, filename)
	}
	if filename == "." || filename == ".." ||
		filepath.IsAbs(filename) ||
		strings.ContainsRune(filename, '\x00') ||
		strings.ContainsAny(filename, `/\`) ||
		filepath.Base(filename) != filename {
		return fmt.Errorf("%w: invalid output filename %q", dlq.ErrInvalidOption, filename)
	}
	return nil
}

func validateStrategy(strategy PartitionStrategy) error {
	switch strategy {
	case PartitionStrategyNone, PartitionStrategyNative, PartitionStrategyPartman:
		return nil
	default:
		return invalidStrategyError(strategy)
	}
}

func validateInterval(interval PartitionInterval) error {
	switch interval {
	case PartitionIntervalDay, PartitionIntervalWeek, PartitionIntervalMonth:
		return nil
	default:
		return fmt.Errorf(
			"%w: invalid partition interval %q: expected %q, %q, or %q",
			dlq.ErrInvalidOption,
			interval,
			PartitionIntervalDay,
			PartitionIntervalWeek,
			PartitionIntervalMonth,
		)
	}
}

func validateMaintenance(maintenance PartmanMaintenance) error {
	switch maintenance {
	case PartmanMaintenanceNone, PartmanMaintenanceBGW, PartmanMaintenancePgCron:
		return nil
	default:
		return invalidMaintenanceError(maintenance)
	}
}

func invalidStrategyError(strategy PartitionStrategy) error {
	return fmt.Errorf(
		"%w: invalid partition strategy %q: expected %q, %q, or %q",
		dlq.ErrInvalidOption,
		strategy,
		PartitionStrategyNone,
		PartitionStrategyNative,
		PartitionStrategyPartman,
	)
}

func invalidMaintenanceError(maintenance PartmanMaintenance) error {
	return fmt.Errorf(
		"%w: invalid partman maintenance mode %q: expected %q, %q, or %q",
		dlq.ErrInvalidOption,
		maintenance,
		PartmanMaintenanceNone,
		PartmanMaintenanceBGW,
		PartmanMaintenancePgCron,
	)
}

func generateUnpartitionedSQL(entriesIdent, archiveIdent pgident.Table) (string, error) {
	entriesDDL, err := formatEntriesSection(entriesIdent)
	if err != nil {
		return "", err
	}
	archiveDDL, err := formatArchiveTable(archiveIdent, false)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "-- Dead-Letter Queue Infrastructure Migration\n-- Generated: %s\n\n%s%s\n%s",
		time.Now().UTC().Format(time.RFC3339),
		schemaStatements(entriesIdent, archiveIdent),
		entriesDDL,
		archiveDDL,
	)
	return sb.String(), nil
}

func generateNativePartitionedSQL(config *Config, entriesIdent, archiveIdent pgident.Table) (string, error) {
	entriesDDL, err := formatEntriesSection(entriesIdent)
	if err != nil {
		return "", err
	}
	archiveDDL, err := formatArchiveTable(archiveIdent, true)
	if err != nil {
		return "", err
	}

	partitionsDDL, err := formatNativePartitions(archiveIdent, config.Partitioning.Interval, config.Partitioning.InitialPartitions, time.Now().UTC())
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "-- Dead-Letter Queue Infrastructure Migration (Native RANGE Partitioned Archive)\n-- Generated: %s\n\n%s%s\n%s\n%s",
		time.Now().UTC().Format(time.RFC3339),
		schemaStatements(entriesIdent, archiveIdent),
		entriesDDL,
		archiveDDL,
		partitionsDDL,
	)
	return sb.String(), nil
}

func generatePartmanPartitionedSQL(config *Config, entriesIdent, archiveIdent pgident.Table) (string, error) {
	entriesDDL, err := formatEntriesSection(entriesIdent)
	if err != nil {
		return "", err
	}
	archiveDDL, err := formatArchiveTable(archiveIdent, true)
	if err != nil {
		return "", err
	}

	partmanSchema := config.Partitioning.PartmanSchema

	var sb strings.Builder
	fmt.Fprintf(&sb, `-- Dead-Letter Queue Infrastructure Migration (pg_partman Managed Archive)
-- Generated: %s

CREATE SCHEMA IF NOT EXISTS %s;
CREATE EXTENSION IF NOT EXISTS pg_partman WITH SCHEMA %s;

%s%s
%s
`,
		time.Now().UTC().Format(time.RFC3339),
		partmanSchema,
		partmanSchema,
		schemaStatements(entriesIdent, archiveIdent),
		entriesDDL,
		archiveDDL,
	)

	writePartmanRegistration(&sb, archiveIdent, &config.Partitioning)

	switch config.Partitioning.PartmanMaintenance {
	case PartmanMaintenancePgCron:
		cronJobName := escapeSQLLiteral("partman-maintenance-" + strings.ToLower(archiveIdent.Qualified()))
		fmt.Fprintf(&sb, `
-- Automated maintenance with pg_cron
CREATE EXTENSION IF NOT EXISTS pg_cron;
SELECT cron.schedule('%s', '0 * * * *', $$CALL %s.run_maintenance_proc()$$);
`, cronJobName, partmanSchema)

	case PartmanMaintenanceBGW:
		sb.WriteString(`
-- pg_partman Background Worker (BGW) Configuration:
-- Configure postgresql.conf to enable automatic maintenance:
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
		return "", invalidMaintenanceError(config.Partitioning.PartmanMaintenance)
	}

	return sb.String(), nil
}

func formatEntriesSection(entriesIdent pgident.Table) (string, error) {
	table := entriesIdent.Qualified()
	idxIdemp, err := pgident.Fit("idx_", entriesIdent.Name, "_queue_idempotency")
	if err != nil {
		return "", err
	}
	idxQueueStatus, err := pgident.Fit("idx_", entriesIdent.Name, "_queue_status_created")
	if err != nil {
		return "", err
	}
	idxSubject, err := pgident.Fit("idx_", entriesIdent.Name, "_subject_payload")
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(`-- Hot active dead-letter entries table (unpartitioned)
CREATE TABLE IF NOT EXISTS %s (
    id UUID PRIMARY KEY,
    queue TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT '',
    original_id TEXT NOT NULL DEFAULT '',
    parent_id UUID,
    idempotency_key TEXT,
    subject_id TEXT,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'redriving')),
    error_class TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    attempts INT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    redrive_attempts INT NOT NULL DEFAULT 0 CHECK (redrive_attempts >= 0),
    last_redrive_error TEXT,
    payload BYTEA,
    payload_scrubbed_at TIMESTAMPTZ,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    leased_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS %s
    ON %s (queue, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS %s
    ON %s (queue, status, created_at, id);

CREATE INDEX IF NOT EXISTS %s
    ON %s (subject_id)
    WHERE subject_id IS NOT NULL AND payload IS NOT NULL;
`,
		table,
		idxIdemp, table,
		idxQueueStatus, table,
		idxSubject, table,
	), nil
}

func formatArchiveTable(archiveIdent pgident.Table, partitioned bool) (string, error) {
	table := archiveIdent.Qualified()
	idxQueueOutcome, err := pgident.Fit("idx_", archiveIdent.Name, "_queue_outcome_archived")
	if err != nil {
		return "", err
	}
	idxSubject, err := pgident.Fit("idx_", archiveIdent.Name, "_subject_payload")
	if err != nil {
		return "", err
	}
	idxArchivedAt, err := pgident.Fit("idx_", archiveIdent.Name, "_archived_at")
	if err != nil {
		return "", err
	}

	pk := "PRIMARY KEY (id)"
	clause := ";"
	if partitioned {
		pk = "PRIMARY KEY (id, archived_at)"
		clause = " PARTITION BY RANGE (archived_at);"
	}

	return fmt.Sprintf(`-- Terminal dead-letter archive table
CREATE TABLE IF NOT EXISTS %s (
    id UUID NOT NULL,
    queue TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT '',
    original_id TEXT NOT NULL DEFAULT '',
    parent_id UUID,
    idempotency_key TEXT,
    subject_id TEXT,
    error_class TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    attempts INT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    redrive_attempts INT NOT NULL DEFAULT 0 CHECK (redrive_attempts >= 0),
    last_redrive_error TEXT,
    payload BYTEA,
    payload_scrubbed_at TIMESTAMPTZ,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    outcome TEXT NOT NULL CHECK (outcome IN ('redriven', 'resolved', 'discarded')),
    actor TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    archived_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    original_created_at TIMESTAMPTZ NOT NULL,

    %s
)%s

CREATE INDEX IF NOT EXISTS %s
    ON %s (queue, outcome, archived_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS %s
    ON %s (subject_id, archived_at)
    WHERE subject_id IS NOT NULL AND payload IS NOT NULL;

CREATE INDEX IF NOT EXISTS %s
    ON %s (archived_at, id);
`,
		table,
		pk,
		clause,
		idxQueueOutcome, table,
		idxSubject, table,
		idxArchivedAt, table,
	), nil
}

func formatNativePartitions(archiveIdent pgident.Table, interval PartitionInterval, count int, now time.Time) (string, error) {
	parent := archiveIdent.Qualified()
	start := anchorTime(now.UTC(), interval)

	var sb strings.Builder
	sb.WriteString("-- Pre-allocated initial archive partitions\n")
	for i := range count {
		from := advanceTime(start, interval, i)
		to := advanceTime(start, interval, i+1)
		suffix := partitionSuffix(from, interval)
		partBase, err := pgident.Fit("", archiveIdent.Name, suffix)
		if err != nil {
			return "", err
		}
		partName := qualifyDerived(archiveIdent.Schema, partBase)
		fmt.Fprintf(&sb, "CREATE TABLE IF NOT EXISTS %s PARTITION OF %s\n    FOR VALUES FROM ('%s') TO ('%s');\n\n",
			partName,
			parent,
			from.Format(time.RFC3339),
			to.Format(time.RFC3339),
		)
	}

	defaultBase, err := pgident.Fit("", archiveIdent.Name, "_default")
	if err != nil {
		return "", err
	}
	defaultName := qualifyDerived(archiveIdent.Schema, defaultBase)
	fmt.Fprintf(&sb, "CREATE TABLE IF NOT EXISTS %s PARTITION OF %s DEFAULT;\n", defaultName, parent)
	return sb.String(), nil
}

func writePartmanRegistration(sb *strings.Builder, archiveIdent pgident.Table, cfg *PartitionConfig) {
	retentionSQL := ""
	if cfg.Retention != "" {
		retentionSQL = fmt.Sprintf(`
    UPDATE %s.part_config
    SET retention = '%s',
        retention_keep_table = false
    WHERE parent_table = %s;`,
			cfg.PartmanSchema,
			escapeSQLLiteral(cfg.Retention),
			parentTargetExpr(archiveIdent),
		)
	}

	if archiveIdent.Schema == "" {
		fmt.Fprintf(sb, `-- Register partitioned archive table with pg_partman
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
            p_control => 'archived_at',
            p_type => 'range',
            p_interval => '%s',
            p_premake => %d
        );
    END IF;%s
END
$$;
`,
			escapeSQLLiteral(strings.ToLower(archiveIdent.Name)),
			cfg.PartmanSchema,
			cfg.PartmanSchema,
			escapeSQLLiteral(string(cfg.Interval)),
			cfg.InitialPartitions,
			retentionSQL,
		)
		return
	}

	parentLiteral := escapeSQLLiteral(strings.ToLower(archiveIdent.Qualified()))
	fmt.Fprintf(sb, `-- Register partitioned archive table with pg_partman
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM %s.part_config
        WHERE parent_table = '%s'
    ) THEN
        PERFORM %s.create_parent(
            p_parent_table => '%s',
            p_control => 'archived_at',
            p_type => 'range',
            p_interval => '%s',
            p_premake => %d
        );
    END IF;%s
END
$$;
`,
		cfg.PartmanSchema,
		parentLiteral,
		cfg.PartmanSchema,
		parentLiteral,
		escapeSQLLiteral(string(cfg.Interval)),
		cfg.InitialPartitions,
		retentionSQL,
	)
}

func parentTargetExpr(archiveIdent pgident.Table) string {
	if archiveIdent.Schema == "" {
		return "v_parent_table"
	}
	return "'" + escapeSQLLiteral(strings.ToLower(archiveIdent.Qualified())) + "'"
}

func anchorTime(now time.Time, interval PartitionInterval) time.Time {
	switch interval {
	case PartitionIntervalDay:
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	case PartitionIntervalWeek:
		offset := (int(now.Weekday()) + 6) % 7
		monday := now.AddDate(0, 0, -offset)
		return time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, time.UTC)
	case PartitionIntervalMonth:
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
}

func advanceTime(start time.Time, interval PartitionInterval, step int) time.Time {
	switch interval {
	case PartitionIntervalDay:
		return start.AddDate(0, 0, step)
	case PartitionIntervalWeek:
		return start.AddDate(0, 0, step*7)
	case PartitionIntervalMonth:
		return start.AddDate(0, step, 0)
	default:
		return start.AddDate(0, step, 0)
	}
}

func partitionSuffix(from time.Time, interval PartitionInterval) string {
	switch interval {
	case PartitionIntervalDay, PartitionIntervalWeek:
		return "_p" + from.Format("20060102")
	case PartitionIntervalMonth:
		return "_p" + from.Format("200601")
	default:
		return "_p" + from.Format("200601")
	}
}

func qualifyDerived(schema, name string) string {
	if schema == "" {
		return name
	}
	return schema + "." + name
}

func schemaStatements(tables ...pgident.Table) string {
	seen := make(map[string]struct{})
	var statements []string
	for _, tbl := range tables {
		if tbl.Schema == "" {
			continue
		}
		key := strings.ToLower(tbl.Schema)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		statements = append(statements, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;\n", tbl.Schema))
	}
	if len(statements) == 0 {
		return ""
	}
	return strings.Join(statements, "") + "\n"
}

func escapeSQLLiteral(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}
