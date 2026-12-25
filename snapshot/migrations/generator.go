// Package migrations provides SQL migration generation for snapshot infrastructure.
package migrations

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"eventsalsa.dev/snapshot/internal/pgident"
)

// Config configures migration generation.
type Config struct {
	// OutputFolder is the directory where the migration file will be written.
	OutputFolder string

	// OutputFilename is the name of the migration file.
	OutputFilename string

	// SnapshotsTable is the name of the snapshots table.
	SnapshotsTable string
}

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	timestamp := time.Now().Format("20060102150405")
	return Config{
		OutputFolder:   "migrations",
		OutputFilename: fmt.Sprintf("%s_init_snapshots.sql", timestamp),
		SnapshotsTable: "snapshots",
	}
}

// GeneratePostgres generates a PostgreSQL migration file.
// A nil config or empty fields select DefaultConfig defaults. Invalid table
// identifiers, blank output folders, and invalid output filenames return an
// error before any directory or file is created. When SnapshotsTable includes
// a schema, the migration emits CREATE SCHEMA IF NOT EXISTS before creating
// the table.
func GeneratePostgres(config *Config) error {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return err
	}

	table, err := pgident.ParseTable(normalized.SnapshotsTable)
	if err != nil {
		return err
	}

	sql := generatePostgresSQL(table)

	if err := os.MkdirAll(normalized.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("failed to create output folder: %w", err)
	}

	outputPath := filepath.Join(normalized.OutputFolder, normalized.OutputFilename)
	if err := os.WriteFile(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("failed to write migration file: %w", err)
	}

	return nil
}

func normalizeConfig(config *Config) (Config, error) {
	normalized := DefaultConfig()
	if config != nil {
		if config.OutputFolder != "" {
			normalized.OutputFolder = config.OutputFolder
		}
		if config.OutputFilename != "" {
			normalized.OutputFilename = config.OutputFilename
		}
		if config.SnapshotsTable != "" {
			normalized.SnapshotsTable = config.SnapshotsTable
		}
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

func generatePostgresSQL(table pgident.Table) string {
	schemaDDL := ""
	if table.Schema != "" {
		schemaDDL = fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;\n\n", table.Schema)
	}

	return fmt.Sprintf(`-- Snapshots DDL Migration
-- Generated: %s
--
-- Note: Snapshots contain derived, disposable cache data. This table can be
-- safely truncated or dropped at any time without data loss. Missing snapshots
-- will be transparently rehydrated on demand by replaying the event store log.

%sCREATE TABLE IF NOT EXISTS %s (
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    schema_version INT NOT NULL,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (stream_type, stream_id, schema_version),
    CHECK (stream_version > 0),
    CHECK (schema_version > 0)
);
`,
		time.Now().Format(time.RFC3339),
		schemaDDL,
		table.Qualified(),
	)
}
