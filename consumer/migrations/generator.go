package migrations

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config configures consumer migration generation.
type Config struct {
	// OutputFolder is the directory where the migration file will be written.
	OutputFolder string

	// OutputFilename is the name of the migration file.
	OutputFilename string

	// InstancesTable is the name of the consumer instance registration table.
	InstancesTable string

	// AssignmentsTable is the name of the handler assignment table.
	AssignmentsTable string

	// CheckpointsTable is the name of the handler checkpoint table.
	CheckpointsTable string

	// LeaderLeasesTable is the name of the leader election lease table.
	LeaderLeasesTable string
}

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	timestamp := time.Now().Format("20060102150405")

	return Config{
		OutputFolder:      "migrations",
		OutputFilename:    fmt.Sprintf("%s_init_consumer_infrastructure.sql", timestamp),
		InstancesTable:    "consumer_instances",
		AssignmentsTable:  "consumer_assignments",
		CheckpointsTable:  "consumer_checkpoints",
		LeaderLeasesTable: "consumer_leader_leases",
	}
}

// GeneratePostgres generates a PostgreSQL migration file.
func GeneratePostgres(config *Config) error {
	normalized := normalizeConfig(config)

	if err := os.MkdirAll(normalized.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("failed to create output folder: %w", err)
	}

	sql := generatePostgresSQL(&normalized)

	outputPath := filepath.Join(normalized.OutputFolder, normalized.OutputFilename)
	if err := os.WriteFile(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("failed to write migration file: %w", err)
	}

	return nil
}

func generatePostgresSQL(config *Config) string {
	normalized := normalizeConfig(config)

	schemaDDL := schemaStatements(
		normalized.InstancesTable,
		normalized.AssignmentsTable,
		normalized.CheckpointsTable,
		normalized.LeaderLeasesTable,
	)

	return fmt.Sprintf(`-- Consumer Infrastructure Migration
-- Generated: %s
--
-- These tables coordinate distributed consumer execution:
-- - %s tracks consumer instances and heartbeats
-- - %s maps handlers to consumer instances
-- - %s stores each handler's last processed event cursor (last_transaction_id, last_position)
-- - %s manages active leader leases
%s
CREATE TABLE IF NOT EXISTS %s (
    instance_id UUID PRIMARY KEY,
    heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_%s_heartbeat
    ON %s (heartbeat_at);

CREATE TABLE IF NOT EXISTS %s (
    projection_name TEXT PRIMARY KEY,
    instance_id UUID REFERENCES %s(instance_id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_%s_instance
    ON %s (instance_id);

CREATE TABLE IF NOT EXISTS %s (
    projection_name TEXT PRIMARY KEY,
    last_transaction_id xid8 NOT NULL DEFAULT '0',
    last_position BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS %s (
    lease_key TEXT PRIMARY KEY,
    leader_id UUID REFERENCES %s(instance_id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`,
		time.Now().Format(time.RFC3339),
		normalized.InstancesTable,
		normalized.AssignmentsTable,
		normalized.CheckpointsTable,
		normalized.LeaderLeasesTable,
		schemaDDL,
		normalized.InstancesTable,
		indexNameComponent(normalized.InstancesTable), normalized.InstancesTable,
		normalized.AssignmentsTable,
		normalized.InstancesTable,
		indexNameComponent(normalized.AssignmentsTable), normalized.AssignmentsTable,
		normalized.CheckpointsTable,
		normalized.LeaderLeasesTable,
		normalized.InstancesTable,
	)
}

func normalizeConfig(config *Config) Config {
	normalized := DefaultConfig()
	if config == nil {
		return normalized
	}

	if config.OutputFolder != "" {
		normalized.OutputFolder = config.OutputFolder
	}
	if config.OutputFilename != "" {
		normalized.OutputFilename = config.OutputFilename
	}
	if config.InstancesTable != "" {
		normalized.InstancesTable = config.InstancesTable
	}
	if config.AssignmentsTable != "" {
		normalized.AssignmentsTable = config.AssignmentsTable
	}
	if config.CheckpointsTable != "" {
		normalized.CheckpointsTable = config.CheckpointsTable
	}
	if config.LeaderLeasesTable != "" {
		normalized.LeaderLeasesTable = config.LeaderLeasesTable
	}

	return normalized
}

func schemaStatements(tableNames ...string) string {
	seen := make(map[string]struct{})
	var statements []string

	for _, tableName := range tableNames {
		schemaName := schemaName(tableName)
		if schemaName == "" {
			continue
		}
		if _, ok := seen[schemaName]; ok {
			continue
		}

		seen[schemaName] = struct{}{}
		statements = append(statements, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;\n", schemaName))
	}

	if len(statements) == 0 {
		return ""
	}

	return strings.Join(statements, "")
}

func schemaName(tableName string) string {
	if idx := strings.LastIndex(tableName, "."); idx >= 0 {
		return tableName[:idx]
	}

	return ""
}

func indexNameComponent(tableName string) string {
	base := tableName
	if idx := strings.LastIndex(base, "."); idx >= 0 {
		base = base[idx+1:]
	}

	base = strings.Trim(base, `"`)
	base = strings.ReplaceAll(base, "-", "_")
	base = strings.ReplaceAll(base, " ", "_")

	return base
}
