//go:build integration

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestBasicExample_Integration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("eventsalsa_example"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer termCancel()
		if termErr := pgContainer.Terminate(termCtx); termErr != nil {
			t.Logf("terminate postgres container: %v", termErr)
		}
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("get connection string: %v", err)
	}

	var out bytes.Buffer
	summary, err := run(ctx, connStr, &out)
	if err != nil {
		t.Fatalf("run() failed: %v\noutput:\n%s", err, out.String())
	}

	if summary.StreamVersion != 4 {
		t.Errorf("StreamVersion = %d, want 4", summary.StreamVersion)
	}
	if summary.PartialRangeLen != 2 {
		t.Errorf("PartialRangeLen = %d, want 2", summary.PartialRangeLen)
	}
	if summary.PaginatedEvents != 5 {
		t.Errorf("PaginatedEvents = %d, want 5", summary.PaginatedEvents)
	}
	if summary.PaginationPages != 3 {
		t.Errorf("PaginationPages = %d, want 3", summary.PaginationPages)
	}
	if summary.HeadCursor.IsZero() {
		t.Error("HeadCursor must not be zero")
	}
	if !summary.SawConflictError {
		t.Error("expected optimistic concurrency conflict to be observed")
	}
	if !summary.SawDuplicateErr {
		t.Error("expected duplicate event ID error to be observed")
	}
	if !strings.Contains(out.String(), `Appended short stream "u-1"`) {
		t.Errorf("output missing short stream entry:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "cmd-email-change-1") {
		t.Errorf("output missing causation ID:\n%s", out.String())
	}
}
