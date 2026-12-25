package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/encryption/postgres"
)

func TestSQLDefaultConfigMatchesEmbeddedMigrations(t *testing.T) {
	t.Parallel()

	part1, err := FS.ReadFile("001_encryption_keys.sql")
	if err != nil {
		t.Fatalf("read embedded migration 001: %v", err)
	}
	part2, err := FS.ReadFile("002_encryption_keys_tombstones.sql")
	if err != nil {
		t.Fatalf("read embedded migration 002: %v", err)
	}
	want := strings.TrimSpace(string(part1)) + "\n\n" + strings.TrimSpace(string(part2)) + "\n"

	got, err := SQL(postgres.DefaultConfig())
	if err != nil {
		t.Fatalf("build migration SQL: %v", err)
	}

	if got != want {
		t.Fatalf("expected generated SQL to match embedded migrations")
	}
}

func TestSQLAppliesSchemaAndTableOverrides(t *testing.T) {
	t.Parallel()

	got, err := SQL(postgres.Config{
		Schema: "custom_schema",
		Table:  "custom_keys",
	})
	if err != nil {
		t.Fatalf("build migration SQL: %v", err)
	}

	if !strings.Contains(got, `CREATE TABLE IF NOT EXISTS "custom_schema"."custom_keys"`) {
		t.Fatalf("expected quoted custom schema and table in CREATE TABLE statement")
	}
	if !strings.Contains(got, `CREATE TABLE IF NOT EXISTS "custom_schema"."custom_keys_tombstones"`) {
		t.Fatalf("expected quoted custom schema and table in tombstones CREATE TABLE statement")
	}
	if !strings.Contains(got, `ON "custom_schema"."custom_keys"(scope, scope_id)`) {
		t.Fatalf("expected quoted custom schema and table in index statement")
	}
	if !strings.Contains(got, `CREATE UNIQUE INDEX IF NOT EXISTS "idx_custom_keys_active"`) {
		t.Fatalf("expected quoted active index name to follow custom table name")
	}
	if !strings.Contains(got, `CREATE INDEX IF NOT EXISTS "idx_custom_keys_kek_id"`) {
		t.Fatalf("expected quoted kek_id index name to follow custom table name")
	}
	if strings.Contains(got, "infrastructure") || strings.Contains(got, "encryption_keys") {
		t.Fatalf("did not expect default schema/table in custom migration")
	}
}

func TestSQLQuotesReservedIdentifiers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		schema string
		table  string
	}{
		{name: "order and user", schema: "order", table: "user"},
		{name: "group and order", schema: "group", table: "order"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := SQL(postgres.Config{Schema: tt.schema, Table: tt.table})
			if err != nil {
				t.Fatalf("build migration SQL: %v", err)
			}

			wantTable := `"` + tt.schema + `"."` + tt.table + `"`
			wantTombstones := `"` + tt.schema + `"."` + tt.table + `_tombstones"`
			wantActiveIdx := `"idx_` + tt.table + `_active"`
			wantKEKIdx := `"idx_` + tt.table + `_kek_id"`

			for _, snippet := range []string{
				"CREATE TABLE IF NOT EXISTS " + wantTable + " (",
				"CREATE TABLE IF NOT EXISTS " + wantTombstones + " (",
				"CREATE UNIQUE INDEX IF NOT EXISTS " + wantActiveIdx,
				"ON " + wantTable + "(scope, scope_id)",
				"CREATE INDEX IF NOT EXISTS " + wantKEKIdx,
				"ON " + wantTable + "(kek_id, scope, scope_id, key_version)",
			} {
				if !strings.Contains(got, snippet) {
					t.Fatalf("expected %q in SQL:\n%s", snippet, got)
				}
			}
			if strings.Contains(got, tt.schema+"."+tt.table) {
				t.Fatalf("did not expect unquoted %s.%s in SQL:\n%s", tt.schema, tt.table, got)
			}
		})
	}
}

func TestQuoteIdent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  string
	}{
		{input: "order", want: `"order"`},
		{input: "user", want: `"user"`},
		{input: "group", want: `"group"`},
		{input: `a"b`, want: `"a""b"`},
		{input: `foo""bar`, want: `"foo""""bar"`},
	}

	for _, tt := range tests {
		if got := quoteIdent(tt.input); got != tt.want {
			t.Fatalf("quoteIdent(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestSQLRejectsInvalidIdentifiers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  postgres.Config
	}{
		{name: "empty config", cfg: postgres.Config{}},
		{name: "empty schema", cfg: postgres.Config{Table: "custom_keys"}},
		{name: "blank schema", cfg: postgres.Config{Schema: "   ", Table: "custom_keys"}},
		{name: "empty table", cfg: postgres.Config{Schema: "custom_schema"}},
		{name: "blank table", cfg: postgres.Config{Schema: "custom_schema", Table: "   "}},
		{name: "invalid schema", cfg: postgres.Config{Schema: "custom-schema", Table: "custom_keys"}},
		{name: "invalid table", cfg: postgres.Config{Schema: "custom_schema", Table: "custom-keys"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := SQL(tc.cfg); err == nil {
				t.Fatalf("expected error for %+v", tc.cfg)
			}
		})
	}
}

func TestGeneratePostgresRejectsInvalidConfigWithoutMutatingOrCreatingDir(t *testing.T) {
	t.Parallel()

	t.Run("nil config", func(t *testing.T) {
		t.Parallel()
		if err := GeneratePostgres(nil); err == nil {
			t.Fatal("expected error for nil config")
		}
	})

	outDir := filepath.Join(t.TempDir(), "should-not-exist")
	cases := []struct {
		name string
		cfg  Config
	}{
		{
			name: "empty output folder",
			cfg:  Config{OutputFolder: "", OutputFilename: "m.sql", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "whitespace output folder",
			cfg:  Config{OutputFolder: "   ", OutputFilename: "m.sql", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "empty output filename",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "whitespace output filename",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "   ", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "dot output filename",
			cfg:  Config{OutputFolder: outDir, OutputFilename: ".", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "dot-dot output filename",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "..", Postgres: postgres.DefaultConfig()},
		},
		{
			name: "trailing separator output filename",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "dir" + string(os.PathSeparator), Postgres: postgres.DefaultConfig()},
		},
		{
			name: "empty schema",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "m.sql", Postgres: postgres.Config{Table: "keys"}},
		},
		{
			name: "blank schema",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "m.sql", Postgres: postgres.Config{Schema: "  ", Table: "keys"}},
		},
		{
			name: "empty table",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "m.sql", Postgres: postgres.Config{Schema: "s"}},
		},
		{
			name: "blank table",
			cfg:  Config{OutputFolder: outDir, OutputFilename: "m.sql", Postgres: postgres.Config{Schema: "s", Table: "  "}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := tc.cfg
			if err := GeneratePostgres(&tc.cfg); err == nil {
				t.Fatalf("expected error for %+v", tc.cfg)
			}
			if tc.cfg != before {
				t.Fatalf("GeneratePostgres mutated caller config: got %+v, want %+v", tc.cfg, before)
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Fatalf("output directory %q must not be created on error (stat err=%v)", outDir, err)
			}
		})
	}
}

func TestGeneratePostgresWritesFile(t *testing.T) {
	t.Parallel()

	config := DefaultConfig()
	config.OutputFolder = t.TempDir()
	config.OutputFilename = "custom.sql"
	config.Postgres = postgres.Config{
		Schema: "custom_schema",
		Table:  "custom_keys",
	}

	if err := GeneratePostgres(&config); err != nil {
		t.Fatalf("generate migration: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(config.OutputFolder, config.OutputFilename))
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}

	want, err := SQL(config.Postgres)
	if err != nil {
		t.Fatalf("build expected migration: %v", err)
	}

	if string(got) != want {
		t.Fatalf("generated file did not match expected migration")
	}
}
