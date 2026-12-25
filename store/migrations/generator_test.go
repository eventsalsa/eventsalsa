package migrations

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratePostgres(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "test_migration.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	// Verify file was created
	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	// Verify essential components are present
	requiredStrings := []string{
		"CREATE TABLE IF NOT EXISTS events",
		"global_position BIGSERIAL PRIMARY KEY",
		"transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id()",
		"stream_type TEXT NOT NULL",
		"stream_id TEXT NOT NULL",
		"stream_version BIGINT NOT NULL",
		"event_id UUID NOT NULL UNIQUE",
		"event_type TEXT NOT NULL",
		"event_version INT NOT NULL DEFAULT 1",
		"payload BYTEA NOT NULL",
		"trace_id TEXT",
		"causation_id TEXT",
		"metadata JSONB",
		"created_at TIMESTAMPTZ NOT NULL",
		"CREATE TABLE IF NOT EXISTS stream_heads",
	}

	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Errorf("Generated SQL missing required string: %s", required)
		}
	}

	// Verify indexes are created
	requiredIndexes := []string{
		"idx_events_stream",
		"idx_events_event_type",
		"idx_events_trace",
		"idx_events_stream_type_position",
		"idx_events_transaction_position",
	}

	for _, idx := range requiredIndexes {
		if !strings.Contains(sql, idx) {
			t.Errorf("Generated SQL missing index: %s", idx)
		}
	}

	// Verify correlation_id column and index are NOT present (removed)
	if strings.Contains(sql, "correlation_id") {
		t.Error("Generated SQL should not contain correlation_id (removed)")
	}
	if strings.Contains(sql, "idx_events_correlation") {
		t.Error("Generated SQL should not contain idx_events_correlation (removed)")
	}

	// Verify bounded_context is NOT present (removed)
	if strings.Contains(sql, "bounded_context") {
		t.Error("Generated SQL should not contain bounded_context (removed)")
	}

	// Verify consumer tables are NOT present (removed)
	if strings.Contains(sql, "consumer_segments") {
		t.Error("Generated SQL should not contain consumer_segments (removed)")
	}
	if strings.Contains(sql, "consumer_workers") {
		t.Error("Generated SQL should not contain consumer_workers (removed)")
	}

	// Verify correct unique constraint on events (no bounded_context)
	if !strings.Contains(sql, "UNIQUE (stream_type, stream_id, stream_version)") {
		t.Error("Generated SQL missing correct unique constraint on events")
	}

	// Verify correct primary key on stream_heads (no bounded_context)
	if !strings.Contains(sql, "PRIMARY KEY (stream_type, stream_id)") {
		t.Error("Generated SQL missing correct primary key on stream_heads")
	}
}

func TestGeneratePostgres_CustomTableNames(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "custom_migration.sql",
		EventsTable:      "custom_events",
		StreamHeadsTable: "custom_stream_heads",
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	// Verify custom table names are used
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS custom_events") {
		t.Error("Custom events table name not used")
	}
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS custom_stream_heads") {
		t.Error("Custom stream_heads table name not used")
	}
}

func TestGeneratePostgres_NativePartitioning(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "native_partitioned.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:          PartitionStrategyNative,
			PartitionSize:     1000,
			InitialPartitions: 3,
		},
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	// Check sequence creation
	if !strings.Contains(sql, "CREATE SEQUENCE IF NOT EXISTS events_global_position_seq") {
		t.Error("Missing events sequence creation")
	}

	// Check partitioned table definition
	if !strings.Contains(sql, "PARTITION BY RANGE (global_position)") {
		t.Error("Missing PARTITION BY RANGE (global_position)")
	}

	// Check initial partitions
	expectedPartitions := []string{
		"CREATE TABLE IF NOT EXISTS events_p0000000001_p0000001000 PARTITION OF events\n    FOR VALUES FROM (1) TO (1001);",
		"CREATE TABLE IF NOT EXISTS events_p0000001001_p0000002000 PARTITION OF events\n    FOR VALUES FROM (1001) TO (2001);",
		"CREATE TABLE IF NOT EXISTS events_p0000002001_p0000003000 PARTITION OF events\n    FOR VALUES FROM (2001) TO (3001);",
	}

	for _, p := range expectedPartitions {
		if !strings.Contains(sql, p) {
			t.Errorf("Missing expected partition in SQL:\n%s", p)
		}
	}

	// Check stream_heads
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS stream_heads") {
		t.Error("Missing stream_heads table in partitioned SQL")
	}
	if !strings.Contains(sql, "idx_events_trace") {
		t.Error("Missing idx_events_trace in native partitioned SQL")
	}
	if strings.Contains(sql, "correlation_id") || strings.Contains(sql, "idx_events_correlation") {
		t.Error("Native partitioned SQL should not contain correlation_id")
	}
}

func TestGeneratePostgres_Partman_PgCron(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "partman_cron.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyPartman,
			PartitionSize:      5000000,
			InitialPartitions:  6,
			PartmanSchema:      "partman",
			PartmanMaintenance: PartmanMaintenancePgCron,
		},
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	// Verify partman extension and schema
	if !strings.Contains(sql, "CREATE EXTENSION IF NOT EXISTS pg_partman WITH SCHEMA partman;") {
		t.Error("Missing pg_partman extension creation")
	}

	// Verify idempotent partman create_parent call resolves unqualified table via current_schema()
	for _, want := range []string{
		"DO $$",
		"DECLARE",
		"v_parent_table text := format('%I.%I', current_schema(), 'events');",
		"FROM partman.part_config",
		"WHERE parent_table = v_parent_table",
		"PERFORM partman.create_parent(",
		"p_parent_table => v_parent_table,",
		"p_type => 'range',",
		"p_interval => '5000000'",
		"p_premake => 6",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("Missing %q in partman SQL:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "public.events") {
		t.Errorf("Partman SQL must not hardcode public.events for unqualified tables:\n%s", sql)
	}
	if strings.Contains(sql, "p_type => 'native'") {
		t.Errorf("Partman SQL must not emit p_type => 'native':\n%s", sql)
	}

	// Verify pg_cron configuration
	if !strings.Contains(sql, "CREATE EXTENSION IF NOT EXISTS pg_cron;") {
		t.Error("Missing pg_cron extension creation")
	}
	if !strings.Contains(sql, "SELECT cron.schedule('partman-maintenance-events', '0 * * * *', $$CALL partman.run_maintenance_proc()$$);") {
		t.Error("Missing cron.schedule call for partman maintenance")
	}
	if !strings.Contains(sql, "idx_events_trace") {
		t.Error("Missing idx_events_trace in partman SQL")
	}
	if strings.Contains(sql, "correlation_id") || strings.Contains(sql, "idx_events_correlation") {
		t.Error("Partman SQL should not contain correlation_id")
	}
}

func TestGeneratePostgres_Partman_BGW(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "partman_bgw.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyPartman,
			PartitionSize:      10000000,
			InitialPartitions:  4,
			PartmanSchema:      "partman",
			PartmanMaintenance: PartmanMaintenanceBGW,
		},
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	if !strings.Contains(sql, "pg_partman Background Worker (BGW) Configuration:") {
		t.Error("Missing BGW configuration comments")
	}
	if !strings.Contains(sql, "shared_preload_libraries = 'pg_partman_bgw'") {
		t.Error("Missing shared_preload_libraries instruction in BGW comment")
	}
}

func TestGeneratePostgres_Partman_Manual(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		OutputFolder:     tmpDir,
		OutputFilename:   "partman_manual.sql",
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyPartman,
			PartitionSize:      10000000,
			InitialPartitions:  4,
			PartmanSchema:      "partman",
			PartmanMaintenance: PartmanMaintenanceNone,
		},
	}

	err := GeneratePostgres(&config)
	if err != nil {
		t.Fatalf("GeneratePostgres failed: %v", err)
	}

	outputPath := filepath.Join(tmpDir, config.OutputFilename)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	sql := string(content)

	if !strings.Contains(sql, "CALL partman.run_maintenance_proc();") {
		t.Error("Missing manual CALL partman.run_maintenance_proc() instruction")
	}
}

func TestSQL_TransactionIDAndSchemaPrefix(t *testing.T) {
	t.Run("unpartitioned schema-qualified", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      "ordering.events",
			StreamHeadsTable: "ordering.stream_heads",
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			"CREATE SCHEMA IF NOT EXISTS ordering;",
			"transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),",
			"CREATE INDEX IF NOT EXISTS idx_events_stream \n    ON ordering.events",
			"CREATE INDEX IF NOT EXISTS idx_events_transaction_position \n    ON ordering.events (transaction_id, global_position);",
			"CREATE INDEX IF NOT EXISTS idx_stream_heads_updated \n    ON ordering.stream_heads (updated_at);",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in generated SQL:\n%s", want, sql)
			}
		}

		for _, unwanted := range []string{
			"idx_ordering.events",
			"idx_ordering.stream_heads",
		} {
			if strings.Contains(sql, unwanted) {
				t.Errorf("generated SQL must not contain schema-prefixed index name %q:\n%s", unwanted, sql)
			}
		}
	})

	t.Run("native partitioned schema-qualified", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      "ordering.events",
			StreamHeadsTable: "ordering.stream_heads",
			Partitioning: PartitionConfig{
				Strategy:          PartitionStrategyNative,
				PartitionSize:     1000,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			"CREATE SCHEMA IF NOT EXISTS ordering;",
			"transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),",
			"CREATE INDEX IF NOT EXISTS idx_events_transaction_position \n    ON ordering.events (transaction_id, global_position);",
			"CREATE INDEX IF NOT EXISTS idx_stream_heads_updated \n    ON ordering.stream_heads (updated_at);",
			"PARTITION OF ordering.events",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in native partitioned SQL:\n%s", want, sql)
			}
		}

		if strings.Contains(sql, "idx_ordering.") {
			t.Errorf("native partitioned SQL must not contain schema-prefixed index name:\n%s", sql)
		}
	})

	t.Run("partman schema-qualified", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      "ordering.events",
			StreamHeadsTable: "ordering.stream_heads",
			Partitioning: PartitionConfig{
				Strategy: PartitionStrategyPartman,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			"CREATE SCHEMA IF NOT EXISTS ordering;",
			"transaction_id xid8 NOT NULL DEFAULT pg_current_xact_id(),",
			"CREATE INDEX IF NOT EXISTS idx_events_transaction_position \n    ON ordering.events (transaction_id, global_position);",
			"p_parent_table => 'ordering.events'",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in partman SQL:\n%s", want, sql)
			}
		}

		if strings.Contains(sql, "idx_ordering.") {
			t.Errorf("partman SQL must not contain schema-prefixed index name:\n%s", sql)
		}
	})
}

func TestSQL_PartmanIdempotentGuardCustomSchema(t *testing.T) {
	sql, err := SQL(&Config{
		EventsTable:      "ordering.events",
		StreamHeadsTable: "ordering.stream_heads",
		Partitioning: PartitionConfig{
			Strategy:           PartitionStrategyPartman,
			PartmanSchema:      "custom_partman",
			PartitionSize:      2500,
			InitialPartitions:  3,
			PartmanMaintenance: PartmanMaintenanceNone,
		},
	})
	if err != nil {
		t.Fatalf("SQL failed: %v", err)
	}

	for _, want := range []string{
		"DO $$",
		"FROM custom_partman.part_config",
		"WHERE parent_table = 'ordering.events'",
		"PERFORM custom_partman.create_parent(",
		"p_parent_table => 'ordering.events',",
		"p_type => 'range',",
		"p_interval => '2500',",
		"p_premake => 3",
		"END\n$$;",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in partman SQL:\n%s", want, sql)
		}
	}

	if strings.Contains(sql, "SELECT custom_partman.create_parent(") {
		t.Errorf("partman SQL must guard create_parent in DO block:\n%s", sql)
	}
	if strings.Contains(sql, "p_type => 'native'") {
		t.Errorf("partman SQL must use p_type => 'range':\n%s", sql)
	}
}

func TestSQL_PartmanEscapesSingleQuotesInLiterals(t *testing.T) {
	tests := []struct {
		name         string
		eventsTable  string
		wantParent   string
		wantCronName string
		rawParent    string
		rawCronName  string
	}{
		{
			name:         "single quote in quoted table name",
			eventsTable:  `public."ev'ents"`,
			wantParent:   `public."ev''ents"`,
			wantCronName: `partman-maintenance-public."ev''ents"`,
			rawParent:    `public."ev'ents"`,
			rawCronName:  `partman-maintenance-public."ev'ents"`,
		},
		{
			name:         "multiple quotes in quoted table name",
			eventsTable:  `public."a'b'c"`,
			wantParent:   `public."a''b''c"`,
			wantCronName: `partman-maintenance-public."a''b''c"`,
			rawParent:    `public."a'b'c"`,
			rawCronName:  `partman-maintenance-public."a'b'c"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sql, err := SQL(&Config{
				EventsTable:      tc.eventsTable,
				StreamHeadsTable: "stream_heads",
				Partitioning: PartitionConfig{
					Strategy:           PartitionStrategyPartman,
					PartmanSchema:      "partman",
					PartmanMaintenance: PartmanMaintenancePgCron,
				},
			})
			if err != nil {
				t.Fatalf("SQL failed: %v", err)
			}

			for _, want := range []string{
				"WHERE parent_table = '" + tc.wantParent + "'",
				"p_parent_table => '" + tc.wantParent + "',",
				"p_type => 'range',",
				"SELECT cron.schedule('" + tc.wantCronName + "', '0 * * * *', $$CALL partman.run_maintenance_proc()$$);",
			} {
				if !strings.Contains(sql, want) {
					t.Errorf("missing %q in partman SQL:\n%s", want, sql)
				}
			}

			for _, unwanted := range []string{
				"WHERE parent_table = '" + tc.rawParent + "'",
				"p_parent_table => '" + tc.rawParent + "',",
				"SELECT cron.schedule('" + tc.rawCronName + "',",
			} {
				if strings.Contains(sql, unwanted) {
					t.Errorf("found unescaped SQL literal %q in partman SQL:\n%s", unwanted, sql)
				}
			}
			if strings.Contains(sql, "idx_ev'ents") || strings.Contains(sql, "idx_a'b'c") {
				t.Errorf("found unquoted single quote in index name:\n%s", sql)
			}
		})
	}
}

func TestSQL_QuotedIdentifiersAndDots(t *testing.T) {
	t.Run("quoted table suffix placed inside quotes", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      `ordering."events-v1"`,
			StreamHeadsTable: `ordering."stream-heads-v1"`,
			Partitioning: PartitionConfig{
				Strategy:          PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			"CREATE SCHEMA IF NOT EXISTS ordering;",
			`CREATE SEQUENCE IF NOT EXISTS ordering."events-v1_global_position_seq";`,
			`DEFAULT nextval('ordering."events-v1_global_position_seq"'),`,
			`CREATE TABLE IF NOT EXISTS ordering."events-v1"`,
			`CREATE TABLE IF NOT EXISTS ordering."events-v1_p0000000001_p0000000010" PARTITION OF ordering."events-v1"`,
			`CREATE TABLE IF NOT EXISTS ordering."events-v1_p0000000011_p0000000020" PARTITION OF ordering."events-v1"`,
			`CREATE INDEX IF NOT EXISTS idx_events_v1_stream`,
			`CREATE INDEX IF NOT EXISTS idx_stream_heads_v1_updated`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}

		for _, unwanted := range []string{
			`"events-v1"_global_position_seq`,
			`"events-v1"_p0000000001_p0000000010`,
		} {
			if strings.Contains(sql, unwanted) {
				t.Errorf("found malformed quoted identifier suffix %q in SQL:\n%s", unwanted, sql)
			}
		}
	})

	t.Run("dot inside quoted table name splits quote-aware", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      `"public"."my.events"`,
			StreamHeadsTable: `"public"."my.heads"`,
			Partitioning: PartitionConfig{
				Strategy:          PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			`CREATE SCHEMA IF NOT EXISTS "public";`,
			`CREATE SEQUENCE IF NOT EXISTS "public"."my.events_global_position_seq";`,
			`DEFAULT nextval('"public"."my.events_global_position_seq"'),`,
			`CREATE TABLE IF NOT EXISTS "public"."my.events_p0000000001_p0000000010" PARTITION OF "public"."my.events"`,
			`CREATE INDEX IF NOT EXISTS idx_my_events_stream`,
			`CREATE INDEX IF NOT EXISTS idx_my_heads_updated`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}

		if strings.Contains(sql, `"public"."my;`) {
			t.Errorf("found corrupted schema statement in SQL:\n%s", sql)
		}
	})

	t.Run("unqualified quoted table with dot uses current_schema in partman", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      `"my.events"`,
			StreamHeadsTable: "stream_heads",
			Partitioning: PartitionConfig{
				Strategy: PartitionStrategyPartman,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			`CREATE SEQUENCE IF NOT EXISTS "my.events_global_position_seq";`,
			`DEFAULT nextval('"my.events_global_position_seq"'),`,
			`v_parent_table text := format('%I.%I', current_schema(), 'my.events');`,
			`WHERE parent_table = v_parent_table`,
			`p_parent_table => v_parent_table,`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}
		if strings.Contains(sql, `CREATE SCHEMA IF NOT EXISTS "my`) {
			t.Errorf("unqualified quoted table with dot must not emit CREATE SCHEMA for table prefix:\n%s", sql)
		}
	})

	t.Run("single quote escaped in nextval literal", func(t *testing.T) {
		sql, err := SQL(&Config{
			EventsTable:      `public."ev'ents"`,
			StreamHeadsTable: "stream_heads",
			Partitioning: PartitionConfig{
				Strategy:          PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 1,
			},
		})
		if err != nil {
			t.Fatalf("SQL failed: %v", err)
		}

		for _, want := range []string{
			`CREATE SEQUENCE IF NOT EXISTS public."ev'ents_global_position_seq";`,
			`DEFAULT nextval('public."ev''ents_global_position_seq"'),`,
			`CREATE TABLE IF NOT EXISTS public."ev'ents_p0000000001_p0000000010" PARTITION OF public."ev'ents"`,
			`CREATE INDEX IF NOT EXISTS idx_ev_ents_stream`,
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("missing %q in SQL:\n%s", want, sql)
			}
		}
	})

	t.Run("invalid identifiers return errors", func(t *testing.T) {
		for _, bad := range []string{
			`ordering."events`,
			`.events`,
			`ordering.`,
			`""`,
			`a.b.c`,
			`foo"bar`,
		} {
			if _, err := SQL(&Config{EventsTable: bad}); err == nil {
				t.Errorf("expected error for invalid EventsTable %q, got nil", bad)
			}
		}
	})
}

func TestSQL_PartitionOverflowRejected(t *testing.T) {
	tests := []struct {
		name              string
		partitionSize     int64
		initialPartitions int
		wantErr           bool
	}{
		{
			name:              "half max with 3 partitions overflows",
			partitionSize:     math.MaxInt64 / 2,
			initialPartitions: 3,
			wantErr:           true,
		},
		{
			name:              "half max plus one with 2 partitions overflows",
			partitionSize:     math.MaxInt64/2 + 1,
			initialPartitions: 2,
			wantErr:           true,
		},
		{
			name:              "max int64 with 1 partition overflows exclusive upper bound",
			partitionSize:     math.MaxInt64,
			initialPartitions: 1,
			wantErr:           true,
		},
		{
			name:              "half max with 2 partitions fits",
			partitionSize:     math.MaxInt64 / 2,
			initialPartitions: 2,
			wantErr:           false,
		},
		{
			name:              "max int64 minus one with 1 partition fits",
			partitionSize:     math.MaxInt64 - 1,
			initialPartitions: 1,
			wantErr:           false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sql, err := SQL(&Config{
				EventsTable:      "events",
				StreamHeadsTable: "stream_heads",
				Partitioning: PartitionConfig{
					Strategy:          PartitionStrategyNative,
					PartitionSize:     tc.partitionSize,
					InitialPartitions: tc.initialPartitions,
				},
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected overflow error, got SQL:\n%s", sql)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.Contains(sql, "TO (-") {
				t.Fatalf("generated SQL contains negative upper bound:\n%s", sql)
			}
		})
	}
}

func TestSQL_LongEventsTableIdentifiersWithinLimit(t *testing.T) {
	longTable := strings.Repeat("a", 56)
	sql, err := SQL(&Config{
		EventsTable:      longTable,
		StreamHeadsTable: "stream_heads",
		Partitioning: PartitionConfig{
			Strategy:          PartitionStrategyNative,
			PartitionSize:     10,
			InitialPartitions: 2,
		},
	})
	if err != nil {
		t.Fatalf("SQL failed: %v", err)
	}

	seqIdent := fitPGIdentifier("", longTable, "_global_position_seq")
	p1Ident := fitPGIdentifier("", longTable, "_p0000000001_p0000000010")
	p2Ident := fitPGIdentifier("", longTable, "_p0000000011_p0000000020")
	idxStream := fitPGIdentifier("idx_", longTable, "_stream")
	idxStreamTypePos := fitPGIdentifier("idx_", longTable, "_stream_type_position")

	seen := make(map[string]struct{})
	for _, ident := range []string{seqIdent, p1Ident, p2Ident, idxStream, idxStreamTypePos} {
		if len(ident) > maxPGIdentifierBytes {
			t.Errorf("identifier %q exceeds %d bytes (%d)", ident, maxPGIdentifierBytes, len(ident))
		}
		if !strings.Contains(sql, ident) {
			t.Errorf("missing identifier %q in SQL:\n%s", ident, sql)
		}
		if _, dup := seen[ident]; dup {
			t.Errorf("duplicate identifier %q", ident)
		}
		seen[ident] = struct{}{}
	}
	if p1Ident == p2Ident {
		t.Errorf("partition names collided: %q", p1Ident)
	}

	altLongTable := strings.Repeat("a", 55) + "b"
	if fitPGIdentifier("", altLongTable, "_p0000000001_p0000000010") == p1Ident {
		t.Errorf("distinct long table names produced identical partition name %q", p1Ident)
	}
}

func TestSQL_ValidPartitionDefaultsAndOptions(t *testing.T) {
	tests := []struct {
		name     string
		config   *Config
		wantSub  []string
		avoidSub []string
	}{
		{
			name:     "nil config defaults to unpartitioned",
			config:   nil,
			wantSub:  []string{"CREATE TABLE IF NOT EXISTS events", "global_position BIGSERIAL PRIMARY KEY"},
			avoidSub: []string{"PARTITION BY RANGE"},
		},
		{
			name:     "zero config defaults to unpartitioned",
			config:   &Config{},
			wantSub:  []string{"CREATE TABLE IF NOT EXISTS events", "global_position BIGSERIAL PRIMARY KEY"},
			avoidSub: []string{"PARTITION BY RANGE"},
		},
		{
			name: "native strategy uses default size and initial partitions when zero",
			config: &Config{
				Partitioning: PartitionConfig{
					Strategy: PartitionStrategyNative,
				},
			},
			wantSub: []string{
				"PARTITION BY RANGE (global_position)",
				"events_p0000000001_p0010000000",
				"events_p0030000001_p0040000000",
			},
			avoidSub: []string{"events_p0040000001_p0050000000"},
		},
		{
			name: "partman strategy uses default size, premake, and manual maintenance when zero",
			config: &Config{
				Partitioning: PartitionConfig{
					Strategy: PartitionStrategyPartman,
				},
			},
			wantSub: []string{
				"p_interval => '10000000'",
				"p_premake => 4",
				"CALL partman.run_maintenance_proc();",
			},
		},
		{
			name: "explicit none strategy and none maintenance succeed",
			config: &Config{
				Partitioning: PartitionConfig{
					Strategy:           PartitionStrategyNone,
					PartmanMaintenance: PartmanMaintenanceNone,
					PartitionSize:      100,
					InitialPartitions:  2,
				},
			},
			wantSub:  []string{"global_position BIGSERIAL PRIMARY KEY"},
			avoidSub: []string{"PARTITION BY RANGE"},
		},
		{
			name: "partman strategy with bgw maintenance succeeds",
			config: &Config{
				Partitioning: PartitionConfig{
					Strategy:           PartitionStrategyPartman,
					PartmanMaintenance: PartmanMaintenanceBGW,
				},
			},
			wantSub: []string{"shared_preload_libraries = 'pg_partman_bgw'"},
		},
		{
			name: "partman strategy with pg_cron maintenance succeeds",
			config: &Config{
				Partitioning: PartitionConfig{
					Strategy:           PartitionStrategyPartman,
					PartmanMaintenance: PartmanMaintenancePgCron,
				},
			},
			wantSub: []string{"CREATE EXTENSION IF NOT EXISTS pg_cron;"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sql, err := SQL(tc.config)
			if err != nil {
				t.Fatalf("SQL returned unexpected error: %v", err)
			}
			for _, want := range tc.wantSub {
				if !strings.Contains(sql, want) {
					t.Errorf("missing %q in SQL:\n%s", want, sql)
				}
			}
			for _, avoid := range tc.avoidSub {
				if strings.Contains(sql, avoid) {
					t.Errorf("unexpected %q in SQL:\n%s", avoid, sql)
				}
			}
		})
	}
}

func TestSQLAndGeneratePostgres_RejectInvalidPartitionConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  PartitionConfig
		wantErr string
	}{
		{
			name:    "invalid strategy range",
			config:  PartitionConfig{Strategy: "range"},
			wantErr: `invalid partition strategy "range"`,
		},
		{
			name:    "invalid strategy case sensitive",
			config:  PartitionConfig{Strategy: "NONE"},
			wantErr: `invalid partition strategy "NONE"`,
		},
		{
			name:    "invalid maintenance with partman strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyPartman, PartmanMaintenance: "cron"},
			wantErr: `invalid partman maintenance mode "cron"`,
		},
		{
			name:    "invalid maintenance with none strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyNone, PartmanMaintenance: "cron"},
			wantErr: `invalid partman maintenance mode "cron"`,
		},
		{
			name:    "invalid maintenance case sensitive",
			config:  PartitionConfig{Strategy: PartitionStrategyPartman, PartmanMaintenance: "PG_CRON"},
			wantErr: `invalid partman maintenance mode "PG_CRON"`,
		},
		{
			name:    "negative partition size with none strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyNone, PartitionSize: -1},
			wantErr: "invalid partition size -1",
		},
		{
			name:    "negative partition size with native strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyNative, PartitionSize: -100},
			wantErr: "invalid partition size -100",
		},
		{
			name:    "negative partition size with partman strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyPartman, PartitionSize: -100},
			wantErr: "invalid partition size -100",
		},
		{
			name:    "negative initial partitions with none strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyNone, InitialPartitions: -1},
			wantErr: "invalid initial partitions -1",
		},
		{
			name:    "negative initial partitions with native strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyNative, InitialPartitions: -2},
			wantErr: "invalid initial partitions -2",
		},
		{
			name:    "negative initial partitions with partman strategy",
			config:  PartitionConfig{Strategy: PartitionStrategyPartman, InitialPartitions: -2},
			wantErr: "invalid initial partitions -2",
		},
		{
			name:    "whitespace-only partman schema",
			config:  PartitionConfig{Strategy: PartitionStrategyPartman, PartmanSchema: "   "},
			wantErr: "invalid partman schema",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "should-not-exist")
			cfg := Config{
				OutputFolder:     outDir,
				OutputFilename:   "invalid.sql",
				EventsTable:      "events",
				StreamHeadsTable: "stream_heads",
				Partitioning:     tc.config,
			}

			sql, err := SQL(&cfg)
			if err == nil {
				t.Fatalf("SQL returned nil error, want %q; sql:\n%s", tc.wantErr, sql)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("SQL error = %q, want substring %q", err.Error(), tc.wantErr)
			}

			err = GeneratePostgres(&cfg)
			if err == nil {
				t.Fatalf("GeneratePostgres returned nil error, want %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("GeneratePostgres error = %q, want substring %q", err.Error(), tc.wantErr)
			}
			if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
				t.Fatalf("expected output dir %q not to be created, statErr=%v", outDir, statErr)
			}
		})
	}
}

func TestGeneratePartitionedSQL_RejectsNonPositiveAndBlankValues(t *testing.T) {
	eventsIdent := tableIdentifier{table: "events", tableName: "events"}
	headsIdent := tableIdentifier{table: "stream_heads", tableName: "stream_heads"}

	t.Run("native rejects zero or negative partition size", func(t *testing.T) {
		for _, size := range []int64{0, -10} {
			cfg := Config{Partitioning: PartitionConfig{PartitionSize: size, InitialPartitions: 2}}
			if _, err := generateNativePartitionedSQL(&cfg, eventsIdent, headsIdent); err == nil || !strings.Contains(err.Error(), "invalid partition size") {
				t.Fatalf("generateNativePartitionedSQL(size=%d) err = %v, want invalid partition size", size, err)
			}
		}
	})

	t.Run("native rejects zero or negative initial partitions", func(t *testing.T) {
		for _, count := range []int{0, -2} {
			cfg := Config{Partitioning: PartitionConfig{PartitionSize: 100, InitialPartitions: count}}
			if _, err := generateNativePartitionedSQL(&cfg, eventsIdent, headsIdent); err == nil || !strings.Contains(err.Error(), "invalid initial partitions") {
				t.Fatalf("generateNativePartitionedSQL(count=%d) err = %v, want invalid initial partitions", count, err)
			}
		}
	})

	t.Run("partman rejects zero or negative partition size", func(t *testing.T) {
		for _, size := range []int64{0, -10} {
			cfg := Config{Partitioning: PartitionConfig{PartitionSize: size, InitialPartitions: 2, PartmanSchema: "partman", PartmanMaintenance: PartmanMaintenanceNone}}
			if _, err := generatePartmanPartitionedSQL(&cfg, eventsIdent, headsIdent); err == nil || !strings.Contains(err.Error(), "invalid partition size") {
				t.Fatalf("generatePartmanPartitionedSQL(size=%d) err = %v, want invalid partition size", size, err)
			}
		}
	})

	t.Run("partman rejects zero or negative initial partitions", func(t *testing.T) {
		for _, count := range []int{0, -2} {
			cfg := Config{Partitioning: PartitionConfig{PartitionSize: 100, InitialPartitions: count, PartmanSchema: "partman", PartmanMaintenance: PartmanMaintenanceNone}}
			if _, err := generatePartmanPartitionedSQL(&cfg, eventsIdent, headsIdent); err == nil || !strings.Contains(err.Error(), "invalid initial partitions") {
				t.Fatalf("generatePartmanPartitionedSQL(count=%d) err = %v, want invalid initial partitions", count, err)
			}
		}
	})

	t.Run("partman rejects empty or whitespace schema", func(t *testing.T) {
		for _, schema := range []string{"", "   "} {
			cfg := Config{Partitioning: PartitionConfig{PartitionSize: 100, InitialPartitions: 2, PartmanSchema: schema, PartmanMaintenance: PartmanMaintenanceNone}}
			if _, err := generatePartmanPartitionedSQL(&cfg, eventsIdent, headsIdent); err == nil || !strings.Contains(err.Error(), "invalid partman schema") {
				t.Fatalf("generatePartmanPartitionedSQL(schema=%q) err = %v, want invalid partman schema", schema, err)
			}
		}
	})
}

func TestNormalizeConfig_RejectsBlankFolderAndInvalidFilename(t *testing.T) {
	t.Run("blank output folder", func(t *testing.T) {
		outDir := "   "
		cfg := Config{OutputFolder: outDir, OutputFilename: "init.sql"}
		if _, err := normalizeConfig(&cfg); err == nil || !strings.Contains(err.Error(), "output folder cannot be empty") {
			t.Fatalf("normalizeConfig() err = %v, want output folder cannot be empty", err)
		}
		if err := GeneratePostgres(&cfg); err == nil || !strings.Contains(err.Error(), "output folder cannot be empty") {
			t.Fatalf("GeneratePostgres() err = %v, want output folder cannot be empty", err)
		}
	})

	for _, badFilename := range []string{"   ", ".", "..", "dir" + string(os.PathSeparator)} {
		t.Run("invalid output filename "+badFilename, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "should-not-exist")
			cfg := Config{OutputFolder: outDir, OutputFilename: badFilename}
			if _, err := normalizeConfig(&cfg); err == nil || !strings.Contains(err.Error(), "invalid output filename") {
				t.Fatalf("normalizeConfig(%q) err = %v, want invalid output filename", badFilename, err)
			}
			if err := GeneratePostgres(&cfg); err == nil || !strings.Contains(err.Error(), "invalid output filename") {
				t.Fatalf("GeneratePostgres(%q) err = %v, want invalid output filename", badFilename, err)
			}
			if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
				t.Fatalf("expected output dir %q not to be created, statErr=%v", outDir, statErr)
			}
		})
	}
}
