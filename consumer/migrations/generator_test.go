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

	sql, err := generatePostgresSQL(&config)
	if err != nil {
		t.Fatalf("generatePostgresSQL failed: %v", err)
	}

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

	sql, err := generatePostgresSQL(&config)
	if err != nil {
		t.Fatalf("generatePostgresSQL failed: %v", err)
	}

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

	sql, err := generatePostgresSQL(&config)
	if err != nil {
		t.Fatalf("generatePostgresSQL failed: %v", err)
	}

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
	want, err := generatePostgresSQL(&config)
	if err != nil {
		t.Fatalf("generatePostgresSQL failed: %v", err)
	}
	if sql != want {
		t.Fatal("generated file contents do not match generated SQL")
	}
}

func TestGeneratePostgresSQL_QuotedIdentifiersAndDots(t *testing.T) {
	t.Run("schema-qualified quoted table names containing dots", func(t *testing.T) {
		config := DefaultConfig()
		config.InstancesTable = `"my.schema"."consumer.instances"`
		config.AssignmentsTable = `"my.schema"."consumer.assignments"`
		config.CheckpointsTable = `"my.schema"."consumer.checkpoints"`
		config.LeaderLeasesTable = `"my.schema"."consumer.leader_leases"`

		sql, err := generatePostgresSQL(&config)
		if err != nil {
			t.Fatalf("generatePostgresSQL failed: %v", err)
		}

		for _, want := range []string{
			`CREATE SCHEMA IF NOT EXISTS "my.schema";`,
			`CREATE TABLE IF NOT EXISTS "my.schema"."consumer.instances"`,
			`CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat`,
			`ON "my.schema"."consumer.instances" (heartbeat_at);`,
			`CREATE TABLE IF NOT EXISTS "my.schema"."consumer.assignments"`,
			`instance_id UUID REFERENCES "my.schema"."consumer.instances"(instance_id) ON DELETE SET NULL`,
			`CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance`,
			`ON "my.schema"."consumer.assignments" (instance_id);`,
			`CREATE TABLE IF NOT EXISTS "my.schema"."consumer.checkpoints"`,
			`CREATE TABLE IF NOT EXISTS "my.schema"."consumer.leader_leases"`,
			`leader_id UUID REFERENCES "my.schema"."consumer.instances"(instance_id) ON DELETE CASCADE`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}

		if got := strings.Count(sql, "CREATE SCHEMA IF NOT EXISTS"); got != 1 {
			t.Errorf("CREATE SCHEMA count = %d, want 1 in SQL:\n%s", got, sql)
		}
		if strings.Contains(sql, `"my.schema"."consumer;`) {
			t.Errorf("found corrupted schema statement in SQL:\n%s", sql)
		}
	})

	t.Run("unqualified quoted table name containing dots", func(t *testing.T) {
		config := DefaultConfig()
		config.InstancesTable = `"consumer.instances"`
		config.AssignmentsTable = `"consumer.assignments"`
		config.CheckpointsTable = `"consumer.checkpoints"`
		config.LeaderLeasesTable = `"consumer.leader_leases"`

		sql, err := generatePostgresSQL(&config)
		if err != nil {
			t.Fatalf("generatePostgresSQL failed: %v", err)
		}

		if strings.Contains(sql, "CREATE SCHEMA IF NOT EXISTS") {
			t.Errorf("unexpected CREATE SCHEMA for unqualified quoted table in SQL:\n%s", sql)
		}
		for _, want := range []string{
			`CREATE TABLE IF NOT EXISTS "consumer.instances"`,
			`CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat`,
			`ON "consumer.instances" (heartbeat_at);`,
			`CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance`,
			`ON "consumer.assignments" (instance_id);`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}
	})

	t.Run("escaped double quotes and sanitized index names", func(t *testing.T) {
		config := DefaultConfig()
		config.InstancesTable = `"my.""schema"""."consumer.""inst""."`
		config.AssignmentsTable = `"my.""schema"""."assign-v1.0"`
		config.CheckpointsTable = `"my.""schema"""."checkpoints"`
		config.LeaderLeasesTable = `"my.""schema"""."leader leases"`

		sql, err := generatePostgresSQL(&config)
		if err != nil {
			t.Fatalf("generatePostgresSQL failed: %v", err)
		}

		for _, want := range []string{
			`CREATE SCHEMA IF NOT EXISTS "my.""schema""";`,
			`CREATE TABLE IF NOT EXISTS "my.""schema"""."consumer.""inst""."`,
			`CREATE INDEX IF NOT EXISTS idx_consumer__inst___heartbeat`,
			`ON "my.""schema"""."consumer.""inst""." (heartbeat_at);`,
			`CREATE INDEX IF NOT EXISTS idx_assign_v1_0_instance`,
			`ON "my.""schema"""."assign-v1.0" (instance_id);`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}
		if got := strings.Count(sql, "CREATE SCHEMA IF NOT EXISTS"); got != 1 {
			t.Errorf("CREATE SCHEMA count = %d, want 1 in SQL:\n%s", got, sql)
		}
	})

	t.Run("unquoted uppercase table name folds in index name", func(t *testing.T) {
		config := DefaultConfig()
		config.InstancesTable = "Infra.Consumer_Instances"
		config.AssignmentsTable = "Infra.Consumer_Assignments"

		sql, err := generatePostgresSQL(&config)
		if err != nil {
			t.Fatalf("generatePostgresSQL failed: %v", err)
		}

		for _, want := range []string{
			"CREATE SCHEMA IF NOT EXISTS Infra;",
			"CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat",
			"CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}
	})

	t.Run("long table names produce bounded distinct index names", func(t *testing.T) {
		longA := strings.Repeat("a", 56)
		longB := strings.Repeat("a", 55) + "b"

		cfgA := DefaultConfig()
		cfgA.InstancesTable = longA
		sqlA, err := generatePostgresSQL(&cfgA)
		if err != nil {
			t.Fatalf("generatePostgresSQL(longA) failed: %v", err)
		}
		cfgB := DefaultConfig()
		cfgB.InstancesTable = longB
		sqlB, err := generatePostgresSQL(&cfgB)
		if err != nil {
			t.Fatalf("generatePostgresSQL(longB) failed: %v", err)
		}

		idxA, err := fitPGIdentifier("idx_", longA, "_heartbeat")
		if err != nil {
			t.Fatalf("fitPGIdentifier(longA) failed: %v", err)
		}
		idxB, err := fitPGIdentifier("idx_", longB, "_heartbeat")
		if err != nil {
			t.Fatalf("fitPGIdentifier(longB) failed: %v", err)
		}

		if len(idxA) > maxPGIdentifierBytes {
			t.Fatalf("idxA %q exceeds %d bytes (%d)", idxA, maxPGIdentifierBytes, len(idxA))
		}
		if len(idxB) > maxPGIdentifierBytes {
			t.Fatalf("idxB %q exceeds %d bytes (%d)", idxB, maxPGIdentifierBytes, len(idxB))
		}
		if idxA == idxB {
			t.Fatalf("distinct long table names collided on index name %q", idxA)
		}
		if !strings.Contains(sqlA, idxA) {
			t.Errorf("missing %q in SQL:\n%s", idxA, sqlA)
		}
		if !strings.Contains(sqlB, idxB) {
			t.Errorf("missing %q in SQL:\n%s", idxB, sqlB)
		}
	})

	t.Run("invalid identifiers return errors before creating output", func(t *testing.T) {
		for _, bad := range []string{
			`ordering."instances`,
			`.instances`,
			`ordering.`,
			`""`,
			`a.b.c`,
			`foo"bar`,
		} {
			outDir := filepath.Join(t.TempDir(), "nested")
			cfg := DefaultConfig()
			cfg.OutputFolder = outDir
			cfg.OutputFilename = "bad.sql"
			cfg.InstancesTable = bad
			err := GeneratePostgres(&cfg)
			if err == nil {
				t.Errorf("expected error for invalid InstancesTable %q, got nil", bad)
			}
			if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
				t.Errorf("output directory %q was created for invalid InstancesTable %q", outDir, bad)
			}
		}
	})
}

func TestGeneratePostgres_RejectsInvalidConfig(t *testing.T) {
	t.Run("nil config", func(t *testing.T) {
		if err := GeneratePostgres(nil); err == nil {
			t.Fatal("GeneratePostgres(nil) = nil, want error")
		}
		if _, err := generatePostgresSQL(nil); err == nil {
			t.Fatal("generatePostgresSQL(nil) = nil, want error")
		}
	})

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "empty output folder", mutate: func(c *Config) { c.OutputFolder = "" }},
		{name: "whitespace output folder", mutate: func(c *Config) { c.OutputFolder = "   " }},
		{name: "empty output filename", mutate: func(c *Config) { c.OutputFilename = "" }},
		{name: "whitespace output filename", mutate: func(c *Config) { c.OutputFilename = " \t " }},
		{name: "dot output filename", mutate: func(c *Config) { c.OutputFilename = "." }},
		{name: "dotdot output filename", mutate: func(c *Config) { c.OutputFilename = ".." }},
		{name: "trailing slash output filename", mutate: func(c *Config) { c.OutputFilename = "dir/" }},
		{name: "trailing backslash output filename", mutate: func(c *Config) { c.OutputFilename = `dir\` }},
		{name: "nested dot output filename", mutate: func(c *Config) { c.OutputFilename = "sub/." }},
		{name: "nested dotdot output filename", mutate: func(c *Config) { c.OutputFilename = "sub/.." }},
		{name: "empty instances table", mutate: func(c *Config) { c.InstancesTable = "" }},
		{name: "whitespace instances table", mutate: func(c *Config) { c.InstancesTable = "  " }},
		{name: "empty assignments table", mutate: func(c *Config) { c.AssignmentsTable = "" }},
		{name: "whitespace assignments table", mutate: func(c *Config) { c.AssignmentsTable = "\t" }},
		{name: "empty checkpoints table", mutate: func(c *Config) { c.CheckpointsTable = "" }},
		{name: "whitespace checkpoints table", mutate: func(c *Config) { c.CheckpointsTable = "  " }},
		{name: "empty leader leases table", mutate: func(c *Config) { c.LeaderLeasesTable = "" }},
		{name: "whitespace leader leases table", mutate: func(c *Config) { c.LeaderLeasesTable = "\n" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "should_not_exist")
			cfg := DefaultConfig()
			cfg.OutputFolder = outDir
			tc.mutate(&cfg)

			if err := GeneratePostgres(&cfg); err == nil {
				t.Fatalf("GeneratePostgres() = nil, want error for %s", tc.name)
			}
			if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
				t.Fatalf("output directory %q was created for invalid config %s", outDir, tc.name)
			}
		})
	}
}

func TestFitPGIdentifier_MaxBaseBoundaries(t *testing.T) {
	t.Run("maxBase zero succeeds with separator and hash", func(t *testing.T) {
		prefix := "idx_"
		// Leave zero bytes for base after prefix (4), separator (1), and hex hash (8).
		suffix := strings.Repeat("s", 50)
		got, err := fitPGIdentifier(prefix, "base_value", suffix)
		if err != nil {
			t.Fatalf("fitPGIdentifier(maxBase=0) error = %v, want nil", err)
		}
		if len(got) != maxPGIdentifierBytes {
			t.Fatalf("len(got) = %d, want %d (%q)", len(got), maxPGIdentifierBytes, got)
		}
		if !strings.HasPrefix(got, prefix+"_") || !strings.HasSuffix(got, suffix) {
			t.Fatalf("got = %q, want prefix %q and suffix %q", got, prefix+"_", suffix)
		}
	})

	t.Run("maxBase negative returns error", func(t *testing.T) {
		prefix := "idx_"
		suffix := strings.Repeat("s", 51)
		if _, err := fitPGIdentifier(prefix, "base_value", suffix); err == nil {
			t.Fatal("fitPGIdentifier(maxBase=-1) = nil, want error")
		}
	})
}
