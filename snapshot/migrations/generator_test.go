package migrations_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/snapshot/migrations"
)

func TestDefaultConfig(t *testing.T) {
	cfg := migrations.DefaultConfig()
	if cfg.SnapshotsTable != "snapshots" {
		t.Errorf("expected default table 'snapshots', got %s", cfg.SnapshotsTable)
	}
	if cfg.OutputFolder != "migrations" {
		t.Errorf("expected default folder 'migrations', got %s", cfg.OutputFolder)
	}
	if !strings.HasSuffix(cfg.OutputFilename, "_init_snapshots.sql") {
		t.Errorf("expected filename ending in '_init_snapshots.sql', got %s", cfg.OutputFilename)
	}
}

func TestGeneratePostgres_Default(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := migrations.Config{
		OutputFolder:   tmpDir,
		OutputFilename: "init.sql",
		SnapshotsTable: "snapshots",
	}

	err := migrations.GeneratePostgres(&cfg)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(tmpDir, "init.sql"))
	if err != nil {
		t.Fatalf("failed to read generated file: %v", err)
	}
	sql := string(content)

	expectedSnippets := []string{
		"-- Snapshots DDL Migration",
		"CREATE TABLE IF NOT EXISTS snapshots (",
		"stream_type TEXT NOT NULL,",
		"stream_id TEXT NOT NULL,",
		"stream_version BIGINT NOT NULL,",
		"schema_version INT NOT NULL,",
		"payload BYTEA NOT NULL,",
		"PRIMARY KEY (stream_type, stream_id, schema_version)",
		"CHECK (stream_version > 0),",
		"CHECK (schema_version > 0)",
	}

	for _, snippet := range expectedSnippets {
		if !strings.Contains(sql, snippet) {
			t.Errorf("expected SQL to contain %q, but got:\n%s", snippet, sql)
		}
	}

	if strings.Contains(sql, "CREATE INDEX") {
		t.Errorf("expected no secondary index in generated DDL, got:\n%s", sql)
	}
}

func TestGeneratePostgres_CustomTable(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := migrations.Config{
		OutputFolder:   tmpDir,
		OutputFilename: "custom.sql",
		SnapshotsTable: "custom_snapshots",
	}

	err := migrations.GeneratePostgres(&cfg)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(tmpDir, "custom.sql"))
	if err != nil {
		t.Fatalf("failed to read generated file: %v", err)
	}
	sql := string(content)

	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS custom_snapshots (") {
		t.Errorf("expected custom table name in DDL")
	}
	if strings.Contains(sql, "CREATE INDEX") {
		t.Errorf("expected no secondary index in custom table DDL, got:\n%s", sql)
	}
}

func TestEmbeddedFS(t *testing.T) {
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatalf("failed to read embedded FS dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one embedded sql file")
	}

	content, err := migrations.FS.ReadFile(entries[0].Name())
	if err != nil {
		t.Fatalf("failed to read embedded file %s: %v", entries[0].Name(), err)
	}

	sql := string(content)
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS snapshots (") {
		t.Errorf("expected embedded migration to create 'snapshots' table")
	}
	if !strings.Contains(sql, "stream_type TEXT NOT NULL") {
		t.Errorf("expected embedded migration to use stream_type")
	}
	if strings.Contains(sql, "aggregate") {
		t.Errorf("embedded migration should not contain 'aggregate', got:\n%s", sql)
	}
	if strings.Contains(sql, "CREATE INDEX") {
		t.Errorf("embedded migration should not contain 'CREATE INDEX', got:\n%s", sql)
	}
	if !strings.Contains(sql, "CHECK (stream_version > 0)") || !strings.Contains(sql, "CHECK (schema_version > 0)") {
		t.Errorf("embedded migration missing positive version CHECK constraints, got:\n%s", sql)
	}
}

func TestGeneratePostgres_NilAndEmptyDefaults(t *testing.T) {
	t.Run("nil config uses DefaultConfig", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Chdir(tmpDir)

		if err := migrations.GeneratePostgres(nil); err != nil {
			t.Fatalf("GeneratePostgres(nil) failed: %v", err)
		}

		entries, err := os.ReadDir(filepath.Join(tmpDir, "migrations"))
		if err != nil {
			t.Fatalf("read generated migrations dir: %v", err)
		}
		if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), "_init_snapshots.sql") {
			t.Fatalf("unexpected generated files: %v", entries)
		}

		content, err := os.ReadFile(filepath.Join(tmpDir, "migrations", entries[0].Name()))
		if err != nil {
			t.Fatalf("read generated migration: %v", err)
		}
		if !strings.Contains(string(content), "CREATE TABLE IF NOT EXISTS snapshots (") {
			t.Errorf("expected default snapshots table in SQL:\n%s", content)
		}
	})

	t.Run("empty filename and table fall back to defaults", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfg := migrations.Config{OutputFolder: tmpDir}
		if err := migrations.GeneratePostgres(&cfg); err != nil {
			t.Fatalf("GeneratePostgres failed: %v", err)
		}

		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			t.Fatalf("read tmpDir: %v", err)
		}
		if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), "_init_snapshots.sql") {
			t.Fatalf("unexpected generated files: %v", entries)
		}

		content, err := os.ReadFile(filepath.Join(tmpDir, entries[0].Name()))
		if err != nil {
			t.Fatalf("read generated migration: %v", err)
		}
		if !strings.Contains(string(content), "CREATE TABLE IF NOT EXISTS snapshots (") {
			t.Errorf("expected default snapshots table in SQL:\n%s", content)
		}
	})
}

func TestGeneratePostgres_SchemaAndQuoting(t *testing.T) {
	tests := []struct {
		name     string
		table    string
		wantDDL  []string
		avoidDDL []string
	}{
		{
			name:  "schema-qualified simple table",
			table: "app.snapshots",
			wantDDL: []string{
				"CREATE SCHEMA IF NOT EXISTS app;",
				"CREATE TABLE IF NOT EXISTS app.snapshots (",
			},
		},
		{
			name:  "quoted hyphenated table",
			table: `"my-snapshots"`,
			wantDDL: []string{
				`CREATE TABLE IF NOT EXISTS "my-snapshots" (`,
			},
			avoidDDL: []string{"CREATE SCHEMA"},
		},
		{
			name:  "quoted schema with dot and quoted table with hyphen",
			table: `"my.schema"."snap-shot"`,
			wantDDL: []string{
				`CREATE SCHEMA IF NOT EXISTS "my.schema";`,
				`CREATE TABLE IF NOT EXISTS "my.schema"."snap-shot" (`,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			cfg := migrations.Config{
				OutputFolder:   tmpDir,
				OutputFilename: "migration.sql",
				SnapshotsTable: tc.table,
			}
			if err := migrations.GeneratePostgres(&cfg); err != nil {
				t.Fatalf("GeneratePostgres failed: %v", err)
			}
			content, err := os.ReadFile(filepath.Join(tmpDir, "migration.sql"))
			if err != nil {
				t.Fatalf("read migration: %v", err)
			}
			sql := string(content)
			for _, want := range tc.wantDDL {
				if !strings.Contains(sql, want) {
					t.Errorf("missing %q in SQL:\n%s", want, sql)
				}
			}
			for _, avoid := range tc.avoidDDL {
				if strings.Contains(sql, avoid) {
					t.Errorf("unexpected %q in SQL:\n%s", avoid, sql)
				}
			}
		})
	}
}

func TestGeneratePostgres_RejectsInvalidConfigBeforeCreatingDir(t *testing.T) {
	tests := []struct {
		name string
		cfg  func(outDir string) migrations.Config
	}{
		{
			name: "blank output folder",
			cfg: func(_ string) migrations.Config {
				return migrations.Config{OutputFolder: "   ", OutputFilename: "init.sql", SnapshotsTable: "snapshots"}
			},
		},
		{
			name: "blank output filename",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "   ", SnapshotsTable: "snapshots"}
			},
		},
		{
			name: "dot output filename",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: ".", SnapshotsTable: "snapshots"}
			},
		},
		{
			name: "trailing slash output filename",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "sub/", SnapshotsTable: "snapshots"}
			},
		},
		{
			name: "whitespace table name",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "init.sql", SnapshotsTable: "   "}
			},
		},
		{
			name: "too many dots in table name",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "init.sql", SnapshotsTable: "a.b.c"}
			},
		},
		{
			name: "unterminated quoted table name",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "init.sql", SnapshotsTable: `app."snapshots`}
			},
		},
		{
			name: "unquoted hyphenated table name",
			cfg: func(outDir string) migrations.Config {
				return migrations.Config{OutputFolder: outDir, OutputFilename: "init.sql", SnapshotsTable: "my-snapshots"}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "should-not-exist")
			cfg := tc.cfg(outDir)
			if err := migrations.GeneratePostgres(&cfg); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Fatalf("expected %q not to be created, stat err=%v", outDir, err)
			}
		})
	}
}
