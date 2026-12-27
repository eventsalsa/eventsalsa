package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"eventsalsa.dev/dlq/migrations"
)

var generatedHeaderRe = regexp.MustCompile(`-- Generated: [^\n]+`)

func buildMigrateGen(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "migrate-gen")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build migrate-gen: %v\n%s", err, out)
	}
	return bin
}

// CLI-01
func TestCLI_HappyPath_MatchesLibrary(t *testing.T) {
	bin := buildMigrateGen(t)

	cases := []struct {
		name string
		cfg  migrations.Config
		args []string
	}{
		{
			name: "none_schema_qualified",
			cfg: migrations.Config{
				EntriesTable: "billing.dlq_entries",
				ArchiveTable: "billing.dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:          migrations.PartitionStrategyNone,
					Interval:          migrations.PartitionIntervalMonth,
					InitialPartitions: 4,
					PartmanSchema:     "partman",
				},
			},
			args: []string{
				"-entries-table", "billing.dlq_entries",
				"-archive-table", "billing.dlq_archive",
				"-partition-strategy", "none",
			},
		},
		{
			name: "native_day",
			cfg: migrations.Config{
				EntriesTable: "dlq_entries",
				ArchiveTable: "dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:          migrations.PartitionStrategyNative,
					Interval:          migrations.PartitionIntervalDay,
					InitialPartitions: 3,
					PartmanSchema:     "partman",
				},
			},
			args: []string{
				"-partition-strategy", "native",
				"-partition-interval", "1 day",
				"-initial-partitions", "3",
			},
		},
		{
			name: "native_week",
			cfg: migrations.Config{
				EntriesTable: "ops.entries",
				ArchiveTable: "ops.archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:          migrations.PartitionStrategyNative,
					Interval:          migrations.PartitionIntervalWeek,
					InitialPartitions: 2,
					PartmanSchema:     "partman",
				},
			},
			args: []string{
				"-entries-table", "ops.entries",
				"-archive-table", "ops.archive",
				"-partition-strategy", "native",
				"-partition-interval", "1 week",
				"-initial-partitions", "2",
			},
		},
		{
			name: "native_month",
			cfg: migrations.Config{
				EntriesTable: "dlq_entries",
				ArchiveTable: "dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:          migrations.PartitionStrategyNative,
					Interval:          migrations.PartitionIntervalMonth,
					InitialPartitions: 5,
					PartmanSchema:     "partman",
				},
			},
			args: []string{
				"-partition-strategy", "native",
				"-partition-interval", "1 month",
				"-initial-partitions", "5",
			},
		},
		{
			name: "partman_none",
			cfg: migrations.Config{
				EntriesTable: "audit.dlq_entries",
				ArchiveTable: "audit.dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:           migrations.PartitionStrategyPartman,
					Interval:           migrations.PartitionIntervalMonth,
					InitialPartitions:  4,
					PartmanSchema:      "pm",
					PartmanMaintenance: migrations.PartmanMaintenanceNone,
				},
			},
			args: []string{
				"-entries-table", "audit.dlq_entries",
				"-archive-table", "audit.dlq_archive",
				"-partition-strategy", "partman",
				"-partman-schema", "pm",
				"-partman-maintenance", "none",
			},
		},
		{
			name: "partman_bgw_retention",
			cfg: migrations.Config{
				EntriesTable: "audit.dlq_entries",
				ArchiveTable: "audit.dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:           migrations.PartitionStrategyPartman,
					Interval:           migrations.PartitionIntervalWeek,
					InitialPartitions:  3,
					PartmanSchema:      "partman",
					PartmanMaintenance: migrations.PartmanMaintenanceBGW,
					Retention:          "90 days",
				},
			},
			args: []string{
				"-entries-table", "audit.dlq_entries",
				"-archive-table", "audit.dlq_archive",
				"-partition-strategy", "partman",
				"-partition-interval", "1 week",
				"-initial-partitions", "3",
				"-partman-maintenance", "bgw",
				"-retention", "90 days",
			},
		},
		{
			name: "partman_pg_cron_retention",
			cfg: migrations.Config{
				EntriesTable: "billing.dlq_entries",
				ArchiveTable: "billing.dlq_archive",
				Partitioning: migrations.PartitionConfig{
					Strategy:           migrations.PartitionStrategyPartman,
					Interval:           migrations.PartitionIntervalDay,
					InitialPartitions:  7,
					PartmanSchema:      "partman_ext",
					PartmanMaintenance: migrations.PartmanMaintenancePgCron,
					Retention:          "6 months",
				},
			},
			args: []string{
				"-entries-table", "billing.dlq_entries",
				"-archive-table", "billing.dlq_archive",
				"-partition-strategy", "partman",
				"-partition-interval", "1 day",
				"-initial-partitions", "7",
				"-partman-schema", "partman_ext",
				"-partman-maintenance", "pg_cron",
				"-retention", "6 months",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			const filename = "001_init.sql"
			args := append([]string{"-output", outDir, "-filename", filename}, tc.args...)

			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, args...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("migrate-gen %v failed: %v\n%s", args, err, out)
			}

			gotBytes, err := os.ReadFile(filepath.Join(outDir, filename))
			if err != nil {
				t.Fatalf("read CLI output: %v", err)
			}

			libCfg := tc.cfg
			libCfg.OutputFolder = outDir
			libCfg.OutputFilename = filename
			wantSQL, err := migrations.SQL(&libCfg)
			if err != nil {
				t.Fatalf("migrations.SQL error = %v", err)
			}

			// Normalize RFC3339 generation timestamp line in case a second boundary ticked between calls.
			gotNorm := generatedHeaderRe.ReplaceAllString(string(gotBytes), "-- Generated: <TS>")
			wantNorm := generatedHeaderRe.ReplaceAllString(wantSQL, "-- Generated: <TS>")
			if gotNorm != wantNorm {
				t.Errorf("CLI output differs from library output:\n--- CLI ---\n%s\n--- LIB ---\n%s", gotNorm, wantNorm)
			}
		})
	}
}

// CLI-02
func TestCLI_InvalidFlags_ZeroSideEffects(t *testing.T) {
	bin := buildMigrateGen(t)

	badArgs := []struct {
		name string
		args []string
	}{
		{"unknown flag", []string{"-no-such-flag"}},
		{"invalid strategy", []string{"-partition-strategy", "hash"}},
		{"invalid interval", []string{"-partition-strategy", "native", "-partition-interval", "2 days"}},
		{"sqli table", []string{"-entries-table", "dlq; DROP TABLE users;--"}},
		{"64 byte table", []string{"-archive-table", strings.Repeat("a", 64)}},
		{"invalid maintenance", []string{"-partition-strategy", "partman", "-partman-maintenance", "systemd"}},
		{"invalid retention", []string{"-partition-strategy", "partman", "-retention", "30 days'; DROP TABLE x;--"}},
		{"negative initial partitions", []string{"-partition-strategy", "native", "-initial-partitions", "-1"}},
		{"zero initial partitions", []string{"-partition-strategy", "native", "-initial-partitions", "0"}},
		{"unexpected positional arg", []string{"extra-arg"}},
		{"multiple unexpected positional args", []string{"native", "1 month"}},
	}

	for _, tc := range badArgs {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			sentinelPath := filepath.Join(outDir, "target.sql")
			if err := os.WriteFile(sentinelPath, []byte("SENTINEL"), 0o600); err != nil {
				t.Fatalf("write sentinel: %v", err)
			}

			args := append([]string{"-output", outDir, "-filename", "target.sql"}, tc.args...)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, args...)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			err := cmd.Run()
			if err == nil {
				t.Fatalf("expected non-zero exit for %v", args)
			}
			if strings.TrimSpace(stderr.String()) == "" {
				t.Errorf("expected actionable stderr for %v", args)
			}

			got, readErr := os.ReadFile(sentinelPath)
			if readErr != nil {
				t.Fatalf("read sentinel: %v", readErr)
			}
			if string(got) != "SENTINEL" {
				t.Errorf("sentinel file modified: got %q, want %q", got, "SENTINEL")
			}

			entries, err := os.ReadDir(outDir)
			if err != nil {
				t.Fatalf("read outDir: %v", err)
			}
			if len(entries) != 1 {
				t.Errorf("unexpected extra files created: %v", entries)
			}
		})
	}
}
