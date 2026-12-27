package migrations_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/migrations"
)

var (
	createIdxRe     = regexp.MustCompile(`CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+([A-Za-z0-9_]+)`)
	partitionNameRe = regexp.MustCompile(`CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(?:[A-Za-z0-9_]+\.)?([A-Za-z0-9_]+)\s+PARTITION\s+OF`)
	partitionRange  = regexp.MustCompile(`FOR VALUES FROM \('([^']+)'\) TO \('([^']+)'\)`)
)

// MIG-01
func TestGenerate_StrategyNone_Default(t *testing.T) {
	dir := t.TempDir()
	cfg := migrations.DefaultConfig()
	cfg.OutputFolder = dir
	cfg.OutputFilename = "001_dlq.sql"

	if err := migrations.GeneratePostgres(&cfg); err != nil {
		t.Fatalf("GeneratePostgres error = %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, cfg.OutputFilename))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	ddl := string(raw)

	for _, forbidden := range []string{"PARTITION BY", "partman", "pg_cron", "cron.schedule"} {
		if strings.Contains(ddl, forbidden) {
			t.Errorf("strategy=none unexpectedly contains %q", forbidden)
		}
	}
	for _, required := range []string{
		"CREATE TABLE IF NOT EXISTS dlq_entries",
		"CREATE TABLE IF NOT EXISTS dlq_archive",
		"payload BYTEA,",
		"payload_scrubbed_at TIMESTAMPTZ",
		"metadata JSONB NOT NULL DEFAULT '{}'::jsonb",
		"CHECK (status IN ('pending', 'redriving'))",
		"CHECK (outcome IN ('redriven', 'resolved', 'discarded'))",
		"redrive_attempts INT NOT NULL DEFAULT 0",
		"leased_until TIMESTAMPTZ",
		"parent_id UUID",
		"idempotency_key TEXT",
		"archived_at TIMESTAMPTZ",
	} {
		if !strings.Contains(ddl, required) {
			t.Errorf("strategy=none DDL missing %q:\n%s", required, ddl)
		}
	}
	if strings.Contains(ddl, "payload BYTEA NOT NULL") {
		t.Error("payload BYTEA must be nullable")
	}
}

// MIG-02
func TestGenerate_PartialIndexes_Exact(t *testing.T) {
	for _, strategy := range []migrations.PartitionStrategy{
		migrations.PartitionStrategyNone,
		migrations.PartitionStrategyNative,
		migrations.PartitionStrategyPartman,
	} {
		t.Run(string(strategy), func(t *testing.T) {
			cfg := migrations.DefaultConfig()
			cfg.Partitioning.Strategy = strategy
			ddl, err := migrations.SQL(&cfg)
			if err != nil {
				t.Fatalf("SQL(%s) error = %v", strategy, err)
			}

			// 1. Unique partial index on entries ONLY.
			wantIdemp := "ON dlq_entries (queue, idempotency_key)\n    WHERE idempotency_key IS NOT NULL;"
			if !strings.Contains(ddl, wantIdemp) {
				t.Errorf("missing entries idempotency partial unique index:\n%s", ddl)
			}
			if strings.Contains(ddl, "ON dlq_archive (queue, idempotency_key)") {
				t.Error("archive table MUST NOT have unique index on (queue, idempotency_key)")
			}

			// 2. Subject partial index on BOTH tables.
			if !strings.Contains(ddl, "ON dlq_entries (subject_id)\n    WHERE subject_id IS NOT NULL AND payload IS NOT NULL;") {
				t.Error("missing entries partial subject payload index")
			}
			if !strings.Contains(ddl, "ON dlq_archive (subject_id, archived_at)\n    WHERE subject_id IS NOT NULL AND payload IS NOT NULL;") {
				t.Error("missing archive partial subject payload index")
			}

			// 3. No foreign key constraints blocking delete/partitioning.
			if strings.Contains(strings.ToUpper(ddl), "REFERENCES ") || strings.Contains(strings.ToUpper(ddl), "FOREIGN KEY") {
				t.Error("DDL must not contain foreign keys")
			}
		})
	}
}

// MIG-03
func TestGenerate_StrategyNative_AllIntervals(t *testing.T) {
	for _, interval := range []migrations.PartitionInterval{
		migrations.PartitionIntervalDay,
		migrations.PartitionIntervalWeek,
		migrations.PartitionIntervalMonth,
	} {
		t.Run(string(interval), func(t *testing.T) {
			cfg := migrations.DefaultConfig()
			cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
			cfg.Partitioning.Interval = interval
			cfg.Partitioning.InitialPartitions = 3

			ddl, err := migrations.SQL(&cfg)
			if err != nil {
				t.Fatalf("SQL(%s) error = %v", interval, err)
			}
			if !strings.Contains(ddl, "PARTITION BY RANGE (archived_at);") {
				t.Error("missing PARTITION BY RANGE (archived_at)")
			}
			if !strings.Contains(ddl, "PRIMARY KEY (id, archived_at)") {
				t.Error("missing composite PK (id, archived_at)")
			}
			if !strings.Contains(ddl, "PARTITION OF dlq_archive DEFAULT;") {
				t.Error("missing DEFAULT partition")
			}

			ranges := partitionRange.FindAllStringSubmatch(ddl, -1)
			if len(ranges) != 3 {
				t.Fatalf("got %d initial partitions, want 3:\n%s", len(ranges), ddl)
			}
			for i := 1; i < len(ranges); i++ {
				if ranges[i][1] != ranges[i-1][2] {
					t.Errorf("partition gap/overlap between %v and %v", ranges[i-1], ranges[i])
				}
			}
		})
	}
}

// MIG-04
func TestGenerate_StrategyNative_InitialPartitionsBounds(t *testing.T) {
	t.Run("zero uses default", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
		cfg.Partitioning.InitialPartitions = 0
		ddl, err := migrations.SQL(&cfg)
		if err != nil {
			t.Fatalf("SQL(InitialPartitions=0) error = %v", err)
		}
		if got := len(partitionRange.FindAllStringSubmatch(ddl, -1)); got != 4 {
			t.Errorf("got %d partitions for default 0, want 4", got)
		}
	})

	for _, count := range []int{1, 12} {
		t.Run("valid count", func(t *testing.T) {
			cfg := migrations.DefaultConfig()
			cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
			cfg.Partitioning.InitialPartitions = count
			ddl, err := migrations.SQL(&cfg)
			if err != nil {
				t.Fatalf("SQL(count=%d) error = %v", count, err)
			}
			if got := len(partitionRange.FindAllStringSubmatch(ddl, -1)); got != count {
				t.Errorf("got %d partitions, want %d", got, count)
			}
			if !strings.Contains(ddl, "DEFAULT;") {
				t.Error("missing DEFAULT partition")
			}
		})
	}

	for _, count := range []int{-1, -100, 100000} {
		dir := filepath.Join(t.TempDir(), "should-not-exist")
		cfg := migrations.DefaultConfig()
		cfg.OutputFolder = dir
		cfg.OutputFilename = "bad.sql"
		cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
		cfg.Partitioning.InitialPartitions = count
		if err := migrations.GeneratePostgres(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("InitialPartitions=%d error = %v, want %v", count, err, dlq.ErrInvalidOption)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("InitialPartitions=%d unexpectedly created dir %s", count, dir)
		}
	}
}

// MIG-05
func TestGenerate_StrategyPartman_MaintenanceModes(t *testing.T) {
	modes := []migrations.PartmanMaintenance{
		migrations.PartmanMaintenanceNone,
		migrations.PartmanMaintenanceBGW,
		migrations.PartmanMaintenancePgCron,
	}
	intervals := []migrations.PartitionInterval{
		migrations.PartitionIntervalDay,
		migrations.PartitionIntervalWeek,
		migrations.PartitionIntervalMonth,
	}

	for _, mode := range modes {
		for _, interval := range intervals {
			t.Run(string(mode)+"/"+string(interval), func(t *testing.T) {
				cfg := migrations.DefaultConfig()
				cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
				cfg.Partitioning.Interval = interval
				cfg.Partitioning.PartmanSchema = "custom_partman"
				cfg.Partitioning.PartmanMaintenance = mode
				ddl, err := migrations.SQL(&cfg)
				if err != nil {
					t.Fatalf("SQL error = %v", err)
				}
				if !strings.Contains(ddl, "CREATE EXTENSION IF NOT EXISTS pg_partman WITH SCHEMA custom_partman;") {
					t.Errorf("missing custom partman schema extension DDL:\n%s", ddl)
				}
				if !strings.Contains(ddl, "custom_partman.create_parent(") {
					t.Error("missing custom_partman.create_parent call")
				}
				if !strings.Contains(ddl, "p_interval => '"+string(interval)+"'") {
					t.Errorf("missing interval %q", interval)
				}

				switch mode {
				case migrations.PartmanMaintenanceNone:
					if strings.Contains(ddl, "cron.schedule") || strings.Contains(ddl, "pg_partman_bgw") {
						t.Errorf("mode=none should not emit cron/bgw config:\n%s", ddl)
					}
				case migrations.PartmanMaintenanceBGW:
					if !strings.Contains(ddl, "pg_partman_bgw") {
						t.Error("mode=bgw missing pg_partman_bgw config")
					}
					if strings.Contains(ddl, "cron.schedule") {
						t.Error("mode=bgw must not emit cron.schedule")
					}
				case migrations.PartmanMaintenancePgCron:
					if !strings.Contains(ddl, "cron.schedule(") || !strings.Contains(ddl, "CALL custom_partman.run_maintenance_proc()") {
						t.Error("mode=pg_cron missing cron.schedule calling custom_partman.run_maintenance_proc()")
					}
					if strings.Contains(ddl, "pg_partman_bgw") {
						t.Error("mode=pg_cron must not emit pg_partman_bgw")
					}
				}
			})
		}
	}

	cfg := migrations.DefaultConfig()
	cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
	cfg.Partitioning.PartmanMaintenance = "invalid_mode"
	if _, err := migrations.SQL(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("invalid maintenance mode error = %v, want %v", err, dlq.ErrInvalidOption)
	}
}

// MIG-06
func TestGenerate_StrategyPartman_Retention(t *testing.T) {
	t.Run("empty omits retention", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
		ddl, err := migrations.SQL(&cfg)
		if err != nil {
			t.Fatalf("SQL error = %v", err)
		}
		if strings.Contains(ddl, "SET retention =") {
			t.Error("empty retention must omit retention UPDATE")
		}
	})

	for _, ret := range []string{"90 days", "6 months"} {
		t.Run(ret, func(t *testing.T) {
			cfg := migrations.DefaultConfig()
			cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
			cfg.Partitioning.Retention = ret
			ddl, err := migrations.SQL(&cfg)
			if err != nil {
				t.Fatalf("SQL error = %v", err)
			}
			if !strings.Contains(ddl, "SET retention = '"+ret+"'") {
				t.Errorf("missing retention UPDATE for %q:\n%s", ret, ddl)
			}
		})
	}

	dir := filepath.Join(t.TempDir(), "no-create")
	cfg := migrations.DefaultConfig()
	cfg.OutputFolder = dir
	cfg.OutputFilename = "bad.sql"
	cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
	cfg.Partitioning.Retention = "30 days'; DROP TABLE users;--"
	if err := migrations.GeneratePostgres(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("malicious retention error = %v, want %v", err, dlq.ErrInvalidOption)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("malicious retention created output dir")
	}
}

// MIG-07
func TestGenerate_InvalidStrategyAndInterval(t *testing.T) {
	t.Run("empty strategy defaults to none", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.Partitioning.Strategy = ""
		ddl, err := migrations.SQL(&cfg)
		if err != nil {
			t.Fatalf("SQL(empty strategy) error = %v", err)
		}
		if strings.Contains(ddl, "PARTITION BY") {
			t.Error("empty strategy should default to none")
		}
	})

	for _, bad := range []migrations.PartitionStrategy{"hash", "list", "NATIVE", "none; DROP TABLE x"} {
		dir := filepath.Join(t.TempDir(), "nope")
		cfg := migrations.DefaultConfig()
		cfg.OutputFolder = dir
		cfg.OutputFilename = "x.sql"
		cfg.Partitioning.Strategy = bad
		if err := migrations.GeneratePostgres(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("strategy %q error = %v, want %v", bad, err, dlq.ErrInvalidOption)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("strategy %q created dir", bad)
		}
	}

	t.Run("empty interval defaults to 1 month", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
		cfg.Partitioning.Interval = ""
		if _, err := migrations.SQL(&cfg); err != nil {
			t.Fatalf("SQL(empty interval) error = %v", err)
		}
	})

	for _, bad := range []migrations.PartitionInterval{"1 hour", "2 days", "1 year", "1 DAY", "1 day'--"} {
		dir := filepath.Join(t.TempDir(), "nope")
		cfg := migrations.DefaultConfig()
		cfg.OutputFolder = dir
		cfg.OutputFilename = "x.sql"
		cfg.Partitioning.Strategy = migrations.PartitionStrategyNative
		cfg.Partitioning.Interval = bad
		if err := migrations.GeneratePostgres(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("interval %q error = %v, want %v", bad, err, dlq.ErrInvalidOption)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("interval %q created dir", bad)
		}
	}
}

// MIG-08
func TestGenerate_SchemaQualifiedTables_Valid(t *testing.T) {
	max63 := strings.Repeat("s", 63)
	maxTableA := strings.Repeat("e", 63)
	maxTableB := strings.Repeat("a", 63)

	cases := []struct {
		name    string
		entries string
		archive string
	}{
		{"same schema", "billing.dlq_entries", "billing.dlq_archive"},
		{"cross schema", "ingest.entries", "audit.archive"},
		{"max 63 byte names", max63 + "." + maxTableA, max63 + "." + maxTableB},
	}

	for _, tc := range cases {
		for _, strategy := range []migrations.PartitionStrategy{
			migrations.PartitionStrategyNone,
			migrations.PartitionStrategyNative,
			migrations.PartitionStrategyPartman,
		} {
			t.Run(tc.name+"/"+string(strategy), func(t *testing.T) {
				cfg := migrations.DefaultConfig()
				cfg.EntriesTable = tc.entries
				cfg.ArchiveTable = tc.archive
				cfg.Partitioning.Strategy = strategy
				cfg.Partitioning.InitialPartitions = 3
				ddl, err := migrations.SQL(&cfg)
				if err != nil {
					t.Fatalf("SQL error = %v", err)
				}

				if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS "+tc.entries) {
					t.Errorf("missing qualified entries table %s", tc.entries)
				}
				if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS "+tc.archive) {
					t.Errorf("missing qualified archive table %s", tc.archive)
				}

				// Verify zero unqualified dlq_entries / dlq_archive leaks.
				if strings.Contains(ddl, " dlq_entries") || strings.Contains(ddl, " dlq_archive") {
					t.Errorf("found unqualified table leak in DDL:\n%s", ddl)
				}

				// Verify all index and partition names are <= 63 bytes and unique.
				seen := make(map[string]bool)
				for _, m := range createIdxRe.FindAllStringSubmatch(ddl, -1) {
					name := m[1]
					if len(name) > 63 {
						t.Errorf("index name %q exceeds 63 bytes (%d)", name, len(name))
					}
					if seen[name] {
						t.Errorf("duplicate index name %q", name)
					}
					seen[name] = true
				}
				for _, m := range partitionNameRe.FindAllStringSubmatch(ddl, -1) {
					name := m[1]
					if len(name) > 63 {
						t.Errorf("partition name %q exceeds 63 bytes (%d)", name, len(name))
					}
					if seen[name] {
						t.Errorf("duplicate partition/index name %q", name)
					}
					seen[name] = true
				}
			})
		}
	}
}

// MIG-09
func TestGenerate_TableNameValidation_Adversarial(t *testing.T) {
	badNames := []string{
		" ",
		".tbl",
		"schema.",
		"a.b.c",
		"a..b",
		strings.Repeat("a", 64),
		strings.Repeat("s", 64) + ".tbl",
		"schema." + strings.Repeat("t", 64),
		"dlq; DROP TABLE users;--",
		`dlq" OR 1=1--`,
		"dlq'",
		"dlq\nSELECT 1",
		"dlq/*c*/",
		"dlq\x00",
		"123abc",
		"foo-bar",
		"foo bar",
		"$tag$",
		strings.Repeat("a", 62) + "é",
	}

	for _, name := range badNames {
		cfg := migrations.DefaultConfig()
		cfg.EntriesTable = name
		if _, err := migrations.SQL(&cfg); !errors.Is(err, dlq.ErrInvalidTableName) {
			t.Errorf("EntriesTable=%q error = %v, want %v", name, err, dlq.ErrInvalidTableName)
		}

		cfg2 := migrations.DefaultConfig()
		cfg2.ArchiveTable = name
		if _, err := migrations.SQL(&cfg2); !errors.Is(err, dlq.ErrInvalidTableName) {
			t.Errorf("ArchiveTable=%q error = %v, want %v", name, err, dlq.ErrInvalidTableName)
		}

		cfg3 := migrations.DefaultConfig()
		cfg3.Partitioning.Strategy = migrations.PartitionStrategyPartman
		cfg3.Partitioning.PartmanSchema = name
		if _, err := migrations.SQL(&cfg3); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("PartmanSchema=%q error = %v, want %v", name, err, dlq.ErrInvalidOption)
		}
	}

	// Identical EntriesTable == ArchiveTable rejected.
	cfgSame := migrations.DefaultConfig()
	cfgSame.EntriesTable = "dlq_entries"
	cfgSame.ArchiveTable = "dlq_entries"
	if _, err := migrations.SQL(&cfgSame); !errors.Is(err, dlq.ErrInvalidTableName) {
		t.Errorf("identical table names error = %v, want %v", err, dlq.ErrInvalidTableName)
	}
}

// MIG-10
func TestGenerate_ZeroFilesystemSideEffectsOnError(t *testing.T) {
	badConfigs := []func(*migrations.Config){
		func(c *migrations.Config) { c.EntriesTable = "bad; DROP TABLE x;--" },
		func(c *migrations.Config) { c.ArchiveTable = strings.Repeat("a", 64) },
		func(c *migrations.Config) { c.Partitioning.Strategy = "invalid" },
		func(c *migrations.Config) { c.Partitioning.Interval = "9 hours" },
		func(c *migrations.Config) { c.Partitioning.Retention = "1 day'; DROP TABLE x;--" },
		func(c *migrations.Config) { c.Partitioning.PartmanMaintenance = "cron_bad" },
	}

	for i, mutate := range badConfigs {
		// (a) Non-existent nested dir.
		nonExistent := filepath.Join(t.TempDir(), "nested", "dir")
		cfgA := migrations.DefaultConfig()
		cfgA.OutputFolder = nonExistent
		cfgA.OutputFilename = "out.sql"
		mutate(&cfgA)
		if err := migrations.GeneratePostgres(&cfgA); err == nil {
			t.Fatalf("case %d (a): expected error", i)
		}
		if _, err := os.Stat(nonExistent); !os.IsNotExist(err) {
			t.Errorf("case %d (a): non-existent folder was created", i)
		}

		// (b) Existing empty dir.
		emptyDir := t.TempDir()
		cfgB := migrations.DefaultConfig()
		cfgB.OutputFolder = emptyDir
		cfgB.OutputFilename = "out.sql"
		mutate(&cfgB)
		if err := migrations.GeneratePostgres(&cfgB); err == nil {
			t.Fatalf("case %d (b): expected error", i)
		}
		entries, err := os.ReadDir(emptyDir)
		if err != nil {
			t.Fatalf("read emptyDir: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("case %d (b): expected empty dir, got %v", i, entries)
		}

		// (c) Existing sentinel target file.
		existingDir := t.TempDir()
		target := filepath.Join(existingDir, "out.sql")
		if err := os.WriteFile(target, []byte("KEEP-ME"), 0o600); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}
		cfgC := migrations.DefaultConfig()
		cfgC.OutputFolder = existingDir
		cfgC.OutputFilename = "out.sql"
		mutate(&cfgC)
		if err := migrations.GeneratePostgres(&cfgC); err == nil {
			t.Fatalf("case %d (c): expected error", i)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read sentinel: %v", err)
		}
		if string(got) != "KEEP-ME" {
			t.Errorf("case %d (c): sentinel corrupted: got %q, want %q", i, got, "KEEP-ME")
		}
	}
}

// MIG-11
func TestGenerate_PathAndWriteErrors(t *testing.T) {
	parent := t.TempDir()
	outDir := filepath.Join(parent, "out")

	for _, badFile := range []string{"../evil.sql", "sub/file.sql", ".", "..", "dir/"} {
		cfg := migrations.DefaultConfig()
		cfg.OutputFolder = outDir
		cfg.OutputFilename = badFile
		if err := migrations.GeneratePostgres(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
			t.Errorf("OutputFilename=%q error = %v, want %v", badFile, err, dlq.ErrInvalidOption)
		}
		if badFile == "../evil.sql" {
			if _, err := os.Stat(filepath.Join(parent, "evil.sql")); !os.IsNotExist(err) {
				t.Errorf("path traversal escaped OutputFolder for %q", badFile)
			}
		}
	}

	cfgBlankDir := migrations.DefaultConfig()
	cfgBlankDir.OutputFolder = "   "
	cfgBlankDir.OutputFilename = "ok.sql"
	if err := migrations.GeneratePostgres(&cfgBlankDir); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("blank OutputFolder error = %v, want %v", err, dlq.ErrInvalidOption)
	}

	cfgBlankFile := migrations.DefaultConfig()
	cfgBlankFile.OutputFolder = outDir
	cfgBlankFile.OutputFilename = "   "
	if err := migrations.GeneratePostgres(&cfgBlankFile); !errors.Is(err, dlq.ErrInvalidOption) {
		t.Errorf("blank OutputFilename error = %v, want %v", err, dlq.ErrInvalidOption)
	}

	if os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "readonly")
		if err := os.Mkdir(roDir, 0o500); err != nil {
			t.Fatalf("mkdir roDir: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(roDir, 0o700); err != nil {
				t.Logf("restore roDir mode: %v", err)
			}
		})

		cfgRO := migrations.DefaultConfig()
		cfgRO.OutputFolder = roDir
		cfgRO.OutputFilename = "fail.sql"
		if err := migrations.GeneratePostgres(&cfgRO); err == nil {
			t.Error("expected write error on read-only directory")
		}
		if _, err := os.Stat(filepath.Join(roDir, "fail.sql")); !os.IsNotExist(err) {
			t.Error("partial file left in read-only directory")
		}
	}
}

func TestGenerate_Partman_MixedCaseIdentifiersLowercased(t *testing.T) {
	t.Run("unqualified mixed case", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.EntriesTable = "MyEntries"
		cfg.ArchiveTable = "MyArchive"
		cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
		cfg.Partitioning.Retention = "90 days"
		ddl, err := migrations.SQL(&cfg)
		if err != nil {
			t.Fatalf("SQL: %v", err)
		}
		if !strings.Contains(ddl, "format('%I.%I', current_schema(), 'myarchive')") {
			t.Errorf("expected lowercased unqualified archive name in pg_partman format() call:\n%s", ddl)
		}
		if strings.Contains(ddl, "'MyArchive'") {
			t.Errorf("mixed-case literal 'MyArchive' would be double-quoted by %%I in PostgreSQL:\n%s", ddl)
		}
	})

	t.Run("schema qualified mixed case", func(t *testing.T) {
		cfg := migrations.DefaultConfig()
		cfg.EntriesTable = "MySchema.MyEntries"
		cfg.ArchiveTable = "myschema.MyArchive"
		cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
		cfg.Partitioning.PartmanMaintenance = migrations.PartmanMaintenancePgCron
		cfg.Partitioning.Retention = "90 days"
		ddl, err := migrations.SQL(&cfg)
		if err != nil {
			t.Fatalf("SQL: %v", err)
		}
		if !strings.Contains(ddl, "p_parent_table => 'myschema.myarchive'") {
			t.Errorf("expected lowercased schema-qualified parent_table in create_parent:\n%s", ddl)
		}
		if !strings.Contains(ddl, "WHERE parent_table = 'myschema.myarchive'") {
			t.Errorf("expected lowercased schema-qualified parent_table in part_config queries:\n%s", ddl)
		}
		if strings.Count(strings.ToLower(ddl), "create schema if not exists myschema;") != 1 {
			t.Errorf("expected deduplicated CREATE SCHEMA statement for mixed-case equivalent schemas:\n%s", ddl)
		}
	})
}

func TestGenerate_RejectsEquivalentTableNames(t *testing.T) {
	cases := []struct {
		entries string
		archive string
	}{
		{"public.dlq_entries", "dlq_entries"},
		{"dlq_entries", "public.dlq_entries"},
		{"DLQ_ENTRIES", "dlq_entries"},
		{"Billing.DLQ_Entries", "billing.dlq_entries"},
		{"PUBLIC.DLQ_ENTRIES", "dlq_entries"},
	}
	for _, tc := range cases {
		cfg := migrations.DefaultConfig()
		cfg.EntriesTable = tc.entries
		cfg.ArchiveTable = tc.archive
		if _, err := migrations.SQL(&cfg); !errors.Is(err, dlq.ErrInvalidTableName) {
			t.Errorf("SQL(entries=%q, archive=%q) error = %v, want %v", tc.entries, tc.archive, err, dlq.ErrInvalidTableName)
		}
	}
}

func TestGenerate_RejectsIncompatibleStrategyOptions(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*migrations.Config)
	}{
		{
			name: "retention with none",
			mutate: func(c *migrations.Config) {
				c.Partitioning.Strategy = migrations.PartitionStrategyNone
				c.Partitioning.Retention = "90 days"
			},
		},
		{
			name: "retention with native",
			mutate: func(c *migrations.Config) {
				c.Partitioning.Strategy = migrations.PartitionStrategyNative
				c.Partitioning.Retention = "90 days"
			},
		},
		{
			name: "pg_cron maintenance with none",
			mutate: func(c *migrations.Config) {
				c.Partitioning.Strategy = migrations.PartitionStrategyNone
				c.Partitioning.PartmanMaintenance = migrations.PartmanMaintenancePgCron
			},
		},
		{
			name: "bgw maintenance with native",
			mutate: func(c *migrations.Config) {
				c.Partitioning.Strategy = migrations.PartitionStrategyNative
				c.Partitioning.PartmanMaintenance = migrations.PartmanMaintenanceBGW
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := migrations.DefaultConfig()
			tc.mutate(&cfg)
			if _, err := migrations.SQL(&cfg); !errors.Is(err, dlq.ErrInvalidOption) {
				t.Errorf("SQL(%s) error = %v, want %v", tc.name, err, dlq.ErrInvalidOption)
			}
		})
	}
}
