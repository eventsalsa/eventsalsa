//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"eventsalsa.dev/store/migrations"
)

func TestMigrations_TraceIndexAndNoCorrelationColumn(t *testing.T) {
	db := openSimpleProtocolTestDB(t)
	ctx := context.Background()

	checkLiveStrategy := func(schema string, strategy migrations.PartitionStrategy) {
		if _, err := db.Exec(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE; CREATE SCHEMA %s;", schema, schema)); err != nil {
			t.Fatalf("reset schema %s: %v", schema, err)
		}
		ddl, err := migrations.SQL(&migrations.Config{
			EventsTable:      schema + ".events",
			StreamHeadsTable: schema + ".stream_heads",
			Partitioning: migrations.PartitionConfig{
				Strategy:          strategy,
				PartitionSize:     1000,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("migrations.SQL(%s): %v", strategy, err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("apply %s DDL: %v", strategy, err)
		}

		var idxDef string
		if qErr := db.QueryRow(ctx, `
			SELECT indexdef FROM pg_indexes
			WHERE schemaname = $1 AND tablename = 'events' AND indexname = 'idx_events_trace'
		`, schema).Scan(&idxDef); qErr != nil {
			t.Fatalf("query idx_events_trace (%s): %v", strategy, qErr)
		}
		if !strings.Contains(idxDef, "trace_id") || !strings.Contains(idxDef, "IS NOT NULL") {
			t.Fatalf("unexpected trace index definition (%s): %s", strategy, idxDef)
		}

		var corrCols int
		if cErr := db.QueryRow(ctx, `
			SELECT count(*) FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = 'events' AND column_name = 'correlation_id'
		`, schema).Scan(&corrCols); cErr != nil || corrCols != 0 {
			t.Fatalf("correlation_id column check (%s): count=%d err=%v", strategy, corrCols, cErr)
		}
	}

	checkLiveStrategy("schema_none", migrations.PartitionStrategyNone)
	checkLiveStrategy("schema_native", migrations.PartitionStrategyNative)

	partmanSQL, err := migrations.SQL(&migrations.Config{
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Partitioning: migrations.PartitionConfig{
			Strategy:      migrations.PartitionStrategyPartman,
			PartitionSize: 1000,
			PartmanSchema: "partman",
		},
	})
	if err != nil {
		t.Fatalf("migrations.SQL partman: %v", err)
	}
	if !strings.Contains(partmanSQL, "idx_events_trace") || strings.Contains(partmanSQL, "correlation_id") {
		t.Fatalf("partman DDL trace/correlation mismatch")
	}
}

func TestMigrations_QuotedAndLongIdentifiers(t *testing.T) {
	db := openSimpleProtocolTestDB(t)
	ctx := context.Background()

	t.Run("quoted table with hyphen", func(t *testing.T) {
		if _, err := db.Exec(ctx, "DROP SCHEMA IF EXISTS ordering CASCADE;"); err != nil {
			t.Fatalf("reset schema ordering: %v", err)
		}
		ddl, err := migrations.SQL(&migrations.Config{
			EventsTable:      `ordering."events-v1"`,
			StreamHeadsTable: `ordering."stream-heads-v1"`,
			Partitioning: migrations.PartitionConfig{
				Strategy:          migrations.PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("apply DDL: %v\n%s", err, ddl)
		}

		var partCount int
		if err := db.QueryRow(ctx, `
			SELECT count(*) FROM pg_inherits
			WHERE inhparent = 'ordering."events-v1"'::regclass
		`).Scan(&partCount); err != nil || partCount != 2 {
			t.Fatalf("expected 2 partitions, got %d (err=%v)", partCount, err)
		}
	})

	t.Run("dot inside quoted table name", func(t *testing.T) {
		if _, err := db.Exec(ctx, `DROP TABLE IF EXISTS "public"."my.events" CASCADE; DROP TABLE IF EXISTS "public"."my.heads" CASCADE;`); err != nil {
			t.Fatalf("reset dotted tables: %v", err)
		}
		ddl, err := migrations.SQL(&migrations.Config{
			EventsTable:      `"public"."my.events"`,
			StreamHeadsTable: `"public"."my.heads"`,
			Partitioning: migrations.PartitionConfig{
				Strategy:          migrations.PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("apply DDL: %v\n%s", err, ddl)
		}

		var partCount int
		if err := db.QueryRow(ctx, `
			SELECT count(*) FROM pg_inherits
			WHERE inhparent = '"public"."my.events"'::regclass
		`).Scan(&partCount); err != nil || partCount != 2 {
			t.Fatalf("expected 2 partitions, got %d (err=%v)", partCount, err)
		}
	})

	t.Run("56-char table creates distinct partitions and indexes", func(t *testing.T) {
		const schema = "schema_long_ident"
		longTable := strings.Repeat("a", 56)
		if _, err := db.Exec(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE; CREATE SCHEMA %s;", schema, schema)); err != nil {
			t.Fatalf("reset schema %s: %v", schema, err)
		}
		ddl, err := migrations.SQL(&migrations.Config{
			EventsTable:      schema + "." + longTable,
			StreamHeadsTable: schema + ".stream_heads",
			Partitioning: migrations.PartitionConfig{
				Strategy:          migrations.PartitionStrategyNative,
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("apply DDL: %v\n%s", err, ddl)
		}

		var partCount int
		if err := db.QueryRow(ctx, fmt.Sprintf(`
			SELECT count(*) FROM pg_inherits
			WHERE inhparent = '%s.%s'::regclass
		`, schema, longTable)).Scan(&partCount); err != nil || partCount != 2 {
			t.Fatalf("expected 2 partitions, got %d (err=%v)", partCount, err)
		}

		var idxCount int
		if err := db.QueryRow(ctx, `
			SELECT count(*) FROM pg_indexes
			WHERE schemaname = $1 AND tablename = $2
		`, schema, longTable).Scan(&idxCount); err != nil || idxCount != 6 {
			// 1 primary key index + 5 secondary indexes
			t.Fatalf("expected 6 indexes on long events table, got %d (err=%v)", idxCount, err)
		}
	})

	t.Run("partman unqualified table honors search_path", func(t *testing.T) {
		ddl, err := migrations.SQL(&migrations.Config{
			EventsTable:      "events",
			StreamHeadsTable: "stream_heads",
			Partitioning: migrations.PartitionConfig{
				Strategy:          migrations.PartitionStrategyPartman,
				PartmanSchema:     "stub_partman",
				PartitionSize:     10,
				InitialPartitions: 2,
			},
		})
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		start := strings.Index(ddl, "DO $$")
		end := strings.Index(ddl, "\n$$;")
		if start < 0 || end < start {
			t.Fatalf("missing DO block in partman SQL:\n%s", ddl)
		}
		doBlock := ddl[start : end+len("\n$$;")]

		if _, err := db.Exec(ctx, `
			DROP SCHEMA IF EXISTS tenant_search_path CASCADE;
			DROP SCHEMA IF EXISTS stub_partman CASCADE;
			CREATE SCHEMA tenant_search_path;
			CREATE SCHEMA stub_partman;
			CREATE TABLE stub_partman.part_config (parent_table text PRIMARY KEY);
			CREATE FUNCTION stub_partman.create_parent(
				p_parent_table text,
				p_control text,
				p_type text,
				p_interval text,
				p_premake int
			) RETURNS boolean LANGUAGE plpgsql AS $$
			BEGIN
				INSERT INTO stub_partman.part_config (parent_table) VALUES (p_parent_table);
				RETURN true;
			END;
			$$;
		`); err != nil {
			t.Fatalf("setup stub_partman: %v", err)
		}
		defer func() {
			_, _ = db.Exec(ctx, "DROP SCHEMA IF EXISTS tenant_search_path CASCADE; DROP SCHEMA IF EXISTS stub_partman CASCADE;")
		}()

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, "SET LOCAL search_path TO tenant_search_path;"); err != nil {
			t.Fatalf("set search_path: %v", err)
		}
		if _, err := tx.Exec(ctx, doBlock); err != nil {
			t.Fatalf("execute partman DO block: %v\n%s", err, doBlock)
		}
		var recorded string
		if err := tx.QueryRow(ctx, "SELECT parent_table FROM stub_partman.part_config").Scan(&recorded); err != nil {
			t.Fatalf("query stub_partman.part_config: %v", err)
		}
		if recorded != "tenant_search_path.events" {
			t.Fatalf("expected parent_table=tenant_search_path.events, got %q", recorded)
		}
	})
}
