//go:build integration

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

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
				"1. Created PII key v1",
				"2. Decrypted PII payload: alice.smith@example.com",
				"3. Destroyed keys, invalidated cache, and scrubbed blind index",
				"4. Verified IsDestroyed=true, CreateKey->ErrKeyDestroyed, read->[REDACTED], blind index scrubbed",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
		})
	}
}
