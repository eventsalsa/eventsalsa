//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/encryption/examples/internal/pgutil"
	"eventsalsa.dev/encryption/postgres"
)

func TestRunIntegration(t *testing.T) {
	ctx := context.Background()
	cfg := postgres.DefaultConfig()

	pool, cleanup, err := pgutil.Connect(ctx, cfg)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer cleanup()

	for _, name := range []string{"first_run", "repeat_run_same_db"} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(ctx, pool, cfg, &out); err != nil {
				t.Fatalf("run: %v", err)
			}
			got := out.String()
			for _, want := range []string{
				"1. Created v1",
				"2. RewrapKeys migrated 2 rows in 2 batches (dry-run matched 2); retired",
				"3. DeleteKeys cleared scope without tombstone (IsDestroyed=false), recreated v1, and cleaned up",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}

			fqtn := pgx.Identifier{cfg.Schema, cfg.Table}.Sanitize()
			var remaining int
			if err := pool.QueryRow(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE scope = $1", fqtn), scope).Scan(&remaining); err != nil {
				t.Fatalf("count remaining rows: %v", err)
			}
			if remaining != 0 {
				t.Fatalf("expected 0 remaining %q rows after cleanup, got %d", scope, remaining)
			}
		})
	}
}
