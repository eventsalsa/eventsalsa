package migrations

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig()

	if config.OutputFolder != "migrations" {
		t.Fatalf("OutputFolder = %q, want %q", config.OutputFolder, "migrations")
	}

	outputFilenamePattern := regexp.MustCompile(`^\d{14}_init_consumer_infrastructure\.sql$`)
	if !outputFilenamePattern.MatchString(config.OutputFilename) {
		t.Fatalf("OutputFilename = %q, want timestamped consumer migration filename", config.OutputFilename)
	}

	if config.InstancesTable != "consumer_instances" {
		t.Fatalf("InstancesTable = %q, want %q", config.InstancesTable, "consumer_instances")
	}

	if config.AssignmentsTable != "consumer_assignments" {
		t.Fatalf("AssignmentsTable = %q, want %q", config.AssignmentsTable, "consumer_assignments")
	}

	if config.CheckpointsTable != "consumer_checkpoints" {
		t.Fatalf("CheckpointsTable = %q, want %q", config.CheckpointsTable, "consumer_checkpoints")
	}
	if config.LeaderLeasesTable != "consumer_leader_leases" {
		t.Fatalf("LeaderLeasesTable = %q, want %q", config.LeaderLeasesTable, "consumer_leader_leases")
	}
}

func TestGeneratePostgresSQL(t *testing.T) {
	config := Config{
		OutputFolder:      t.TempDir(),
		OutputFilename:    "consumer_migration.sql",
		InstancesTable:    "consumer_instances",
		AssignmentsTable:  "consumer_assignments",
		CheckpointsTable:  "consumer_checkpoints",
		LeaderLeasesTable: "consumer_leader_leases",
	}

	sql := generatePostgresSQL(&config)

	requiredStrings := []string{
		"-- Consumer Infrastructure Migration",
		"CREATE TABLE IF NOT EXISTS consumer_instances",
		"CREATE TABLE IF NOT EXISTS consumer_assignments",
		"CREATE TABLE IF NOT EXISTS consumer_checkpoints",
		"CREATE TABLE IF NOT EXISTS consumer_leader_leases",
		"handler_name TEXT PRIMARY KEY",
		"instance_id UUID PRIMARY KEY",
		"heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW()",
		"created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()",
		"instance_id UUID REFERENCES consumer_instances(instance_id) ON DELETE SET NULL",
		"leader_id UUID REFERENCES consumer_instances(instance_id) ON DELETE CASCADE",
		"last_transaction_id xid8 NOT NULL DEFAULT '0'",
		"last_position BIGINT NOT NULL DEFAULT 0",
		"updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()",
	}

	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Errorf("Generated SQL missing required string: %s", required)
		}
	}

	if strings.Contains(sql, "projection_gap_skips") {
		t.Error("Generated SQL should not contain projection_gap_skips")
	}

	requiredIndexes := []string{
		"CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat",
		"ON consumer_instances (heartbeat_at)",
		"CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance",
		"ON consumer_assignments (instance_id)",
	}

	for _, required := range requiredIndexes {
		if !strings.Contains(sql, required) {
			t.Errorf("Generated SQL missing required index definition: %s", required)
		}
	}
}

func TestGeneratePostgresSQL_CustomTableNames(t *testing.T) {
	config := Config{
		OutputFolder:      t.TempDir(),
		OutputFilename:    "custom_consumer_migration.sql",
		InstancesTable:    "custom_consumer_instances",
		AssignmentsTable:  "custom_consumer_assignments",
		CheckpointsTable:  "custom_consumer_checkpoints",
		LeaderLeasesTable: "custom_consumer_leases",
	}

	sql := generatePostgresSQL(&config)

	requiredStrings := []string{
		"CREATE TABLE IF NOT EXISTS custom_consumer_instances",
		"CREATE TABLE IF NOT EXISTS custom_consumer_assignments",
		"CREATE TABLE IF NOT EXISTS custom_consumer_checkpoints",
		"CREATE TABLE IF NOT EXISTS custom_consumer_leases",
		"instance_id UUID REFERENCES custom_consumer_instances(instance_id) ON DELETE SET NULL",
		"leader_id UUID REFERENCES custom_consumer_instances(instance_id) ON DELETE CASCADE",
		"CREATE INDEX IF NOT EXISTS idx_custom_consumer_instances_heartbeat",
		"CREATE INDEX IF NOT EXISTS idx_custom_consumer_assignments_instance",
	}

	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Errorf("Generated SQL missing custom configuration string: %s", required)
		}
	}
}

func TestGeneratePostgresSQL_SchemaQualifiedTableNames(t *testing.T) {
	config := Config{
		OutputFolder:      t.TempDir(),
		OutputFilename:    "schema_consumer_migration.sql",
		InstancesTable:    "infra.consumer_instances",
		AssignmentsTable:  "infra.consumer_assignments",
		CheckpointsTable:  "infra.consumer_checkpoints",
		LeaderLeasesTable: "infra.consumer_leader_leases",
	}

	sql := generatePostgresSQL(&config)

	requiredStrings := []string{
		"CREATE SCHEMA IF NOT EXISTS infra;",
		"CREATE TABLE IF NOT EXISTS infra.consumer_instances",
		"CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat",
		"ON infra.consumer_instances (heartbeat_at)",
		"CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance",
		"ON infra.consumer_assignments (instance_id)",
	}

	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Errorf("Generated SQL missing schema-qualified string: %s", required)
		}
	}
}

func TestGeneratePostgres_WritesFile(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:      tmpDir,
		OutputFilename:    "test_consumer_migration.sql",
		InstancesTable:    "consumer_instances",
		AssignmentsTable:  "consumer_assignments",
		CheckpointsTable:  "consumer_checkpoints",
		LeaderLeasesTable: "consumer_leader_leases",
	}

	if err := GeneratePostgres(&config); err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)
	if sql != generatePostgresSQL(&config) {
		t.Fatal("generated file contents do not match generated SQL")
	}
}
