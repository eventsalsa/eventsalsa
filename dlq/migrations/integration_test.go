//go:build integration

package migrations_test

import (
	"context"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/dlq/internal/pgident"
	"eventsalsa.dev/dlq/migrations"
)

var testConnStr string

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("dlq_migrations_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		log.Fatalf("start postgres container: %v", err)
	}

	testConnStr, err = pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		_ = pgContainer.Terminate(context.Background())
		log.Fatalf("get connection string: %v", err)
	}

	code := m.Run()

	termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer termCancel()
	if err := pgContainer.Terminate(termCtx); err != nil {
		log.Printf("terminate postgres container: %v", err)
	}
	os.Exit(code)
}

func openPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), testConnStr)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// MIG-12
func TestGenerate_NativeSQL_IdempotentReapply(t *testing.T) {
	pool := openPool(t)
	ctx := t.Context()

	cases := []struct {
		name         string
		schema       string
		entriesTable string
		archiveTable string
		strategy     migrations.PartitionStrategy
	}{
		{"none_public", "public", "dlq_entries", "dlq_archive", migrations.PartitionStrategyNone},
		{"native_schema_qualified", "mig_native_test", "mig_native_test.dlq_entries", "mig_native_test.dlq_archive", migrations.PartitionStrategyNative},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.schema != "public" {
				if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+tc.schema+" CASCADE"); err != nil {
					t.Fatalf("drop schema: %v", err)
				}
				t.Cleanup(func() {
					_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+tc.schema+" CASCADE")
				})
			} else {
				if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS public.dlq_entries, public.dlq_archive CASCADE"); err != nil {
					t.Fatalf("drop public tables: %v", err)
				}
				t.Cleanup(func() {
					_, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS public.dlq_entries, public.dlq_archive CASCADE")
				})
			}

			cfg := migrations.DefaultConfig()
			cfg.EntriesTable = tc.entriesTable
			cfg.ArchiveTable = tc.archiveTable
			cfg.Partitioning.Strategy = tc.strategy
			cfg.Partitioning.Interval = migrations.PartitionIntervalMonth
			cfg.Partitioning.InitialPartitions = 3

			ddl, err := migrations.SQL(&cfg)
			if err != nil {
				t.Fatalf("migrations.SQL: %v", err)
			}

			// Apply twice sequentially.
			if _, err := pool.Exec(ctx, ddl); err != nil {
				t.Fatalf("first apply failed: %v", err)
			}
			firstIdxCount := countIndexes(t, ctx, pool, tc.schema)
			firstPartCount := countPartitions(t, ctx, pool, tc.schema, "dlq_archive")

			if _, err := pool.Exec(ctx, ddl); err != nil {
				t.Fatalf("second (idempotent) apply failed: %v", err)
			}
			secondIdxCount := countIndexes(t, ctx, pool, tc.schema)
			secondPartCount := countPartitions(t, ctx, pool, tc.schema, "dlq_archive")

			if firstIdxCount != secondIdxCount || firstIdxCount == 0 {
				t.Errorf("index count mismatch: first=%d second=%d", firstIdxCount, secondIdxCount)
			}
			if firstPartCount != secondPartCount {
				t.Errorf("partition count mismatch: first=%d second=%d", firstPartCount, secondPartCount)
			}
			if tc.strategy == migrations.PartitionStrategyNative && secondPartCount != 4 {
				t.Errorf("native partition count = %d, want 4 (3 ranged + DEFAULT)", secondPartCount)
			}
			if tc.strategy == migrations.PartitionStrategyNone && secondPartCount != 0 {
				t.Errorf("unpartitioned partition count = %d, want 0", secondPartCount)
			}
		})
	}
}

func countIndexes(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema string) int {
	t.Helper()
	var n int
	err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM pg_indexes
		WHERE schemaname = $1
		  AND tablename IN ('dlq_entries', 'dlq_archive')
	`, schema).Scan(&n)
	if err != nil {
		t.Fatalf("count indexes: %v", err)
	}
	return n
}

func countPartitions(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, table string) int {
	t.Helper()
	var n int
	err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM pg_inherits i
		JOIN pg_class parent ON parent.oid = i.inhparent
		JOIN pg_namespace ns ON ns.oid = parent.relnamespace
		WHERE ns.nspname = $1
		  AND parent.relname = $2
	`, schema, table).Scan(&n)
	if err != nil {
		t.Fatalf("count partitions: %v", err)
	}
	return n
}

// MIG-13
func TestGenerate_PartmanSQL_SyntaxAndLive(t *testing.T) {
	pool := openPool(t)
	ctx := t.Context()

	cfg := migrations.DefaultConfig()
	cfg.EntriesTable = "mig_partman_test.dlq_entries"
	cfg.ArchiveTable = "mig_partman_test.dlq_archive"
	cfg.Partitioning.Strategy = migrations.PartitionStrategyPartman
	cfg.Partitioning.Interval = migrations.PartitionIntervalMonth
	cfg.Partitioning.InitialPartitions = 3
	cfg.Partitioning.PartmanSchema = "partman"
	cfg.Partitioning.PartmanMaintenance = migrations.PartmanMaintenanceNone
	cfg.Partitioning.Retention = "90 days"

	ddl, err := migrations.SQL(&cfg)
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}

	// Unconditionally validate the table/index portion of generated partman SQL on real PostgreSQL.
	idx := strings.Index(ddl, "-- Hot active dead-letter entries table")
	endIdx := strings.Index(ddl, "-- Register partitioned archive table")
	if idx < 0 || endIdx < 0 || endIdx <= idx {
		t.Fatalf("unexpected partman DDL structure:\n%s", ddl)
	}
	tableDDL := "CREATE SCHEMA IF NOT EXISTS mig_partman_test;\n" + ddl[idx:endIdx]
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS mig_partman_test CASCADE")
	})
	if _, err := pool.Exec(ctx, tableDDL); err != nil {
		t.Fatalf("partman table DDL rejected by PostgreSQL: %v\n%s", err, tableDDL)
	}

	// Verify whether pg_partman extension is installed in this Postgres container image.
	var available bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'pg_partman')`).Scan(&available); err != nil {
		t.Fatalf("check pg_available_extensions: %v", err)
	}
	if !available {
		t.Skipf("pg_partman extension is not available in postgres:16-alpine image; table/index DDL verified live, full partman.part_config execution requires a pg_partman-enabled image")
	}

	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS mig_partman_test CASCADE; DROP SCHEMA IF EXISTS partman CASCADE;"); err != nil {
		t.Fatalf("reset schemas: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS partman CASCADE")
	})
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply partman DDL: %v", err)
	}

	var interval, retention string
	err = pool.QueryRow(ctx, `
		SELECT partition_interval, retention
		FROM partman.part_config
		WHERE parent_table = $1
	`, "mig_partman_test.dlq_archive").Scan(&interval, &retention)
	if err != nil {
		t.Fatalf("query partman.part_config: %v", err)
	}
	if interval != "1 mon" && interval != "1 month" {
		t.Errorf("part_config partition_interval = %q, want 1 month", interval)
	}
	if retention != "90 days" {
		t.Errorf("part_config retention = %q, want %q", retention, "90 days")
	}
}

func TestPostgres_ReservedKeywordsRejected(t *testing.T) {
	pool := openPool(t)
	ctx := t.Context()

	rows, err := pool.Query(ctx, `SELECT word FROM pg_get_keywords() WHERE catcode = 'R' ORDER BY word`)
	if err != nil {
		t.Fatalf("pg_get_keywords: %v", err)
	}
	defer rows.Close()

	var count int
	for rows.Next() {
		var word string
		if err := rows.Scan(&word); err != nil {
			t.Fatalf("scan keyword: %v", err)
		}
		count++
		if err := pgident.ValidatePart(word); err == nil {
			t.Errorf("pgident.ValidatePart(%q) = nil, want error for PostgreSQL reserved keyword", word)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("keywords rows.Err: %v", err)
	}
	if count == 0 {
		t.Fatal("pg_get_keywords returned zero reserved keywords")
	}
}

func TestPostgres_UnquotedMixedCaseFoldsToLowercase(t *testing.T) {
	pool := openPool(t)
	ctx := t.Context()

	const schema = "mig_mixed_case_test"
	if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE; CREATE SCHEMA "+schema+"; CREATE TABLE "+schema+".MyArchive (id INT);"); err != nil {
		t.Fatalf("create mixed-case table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})

	var mixedFound, lowerFound bool
	if err := pool.QueryRow(
		ctx,
		"SELECT to_regclass(format('%I.%I', $1::text, $2::text)) IS NOT NULL, to_regclass(format('%I.%I', lower($1::text), lower($2::text))) IS NOT NULL",
		schema,
		"MyArchive",
	).Scan(&mixedFound, &lowerFound); err != nil {
		t.Fatalf("to_regclass check: %v", err)
	}
	if mixedFound {
		t.Errorf("unexpectedly found quoted mixed-case table")
	}
	if !lowerFound {
		t.Errorf("expected lowercased table to exist")
	}
}
