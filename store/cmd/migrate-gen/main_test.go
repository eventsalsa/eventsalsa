package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRunGeneratesMigrationWithDefaults(t *testing.T) {
	outputDir := t.TempDir()
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run([]string{"-output", outputDir}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("run exit code = %d, want 0; stderr=%q", exitCode, stderr.String())
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("generated files = %d, want 1", len(entries))
	}

	outputFilename := entries[0].Name()
	if !regexp.MustCompile(`^\d{14}_init_event_sourcing\.sql$`).MatchString(outputFilename) {
		t.Fatalf("output filename = %q, want timestamped event sourcing migration filename", outputFilename)
	}

	content, err := os.ReadFile(filepath.Join(outputDir, outputFilename))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	sql := string(content)
	if !strings.Contains(sql, "global_position BIGSERIAL PRIMARY KEY") {
		t.Fatalf("generated SQL missing unpartitioned global_position column:\n%s", sql)
	}

	wantStdout := "Generated PostgreSQL migration: " + outputDir + "/" + outputFilename + "\n"
	if stdout.String() != wantStdout {
		t.Fatalf("stdout = %q, want %q", stdout.String(), wantStdout)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunGeneratesMigrationWithValidPartitionOptions(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantSub []string
	}{
		{
			name: "native partitioning",
			args: []string{
				"-partition-strategy", "native",
				"-partition-size", "1000",
				"-initial-partitions", "2",
			},
			wantSub: []string{
				"PARTITION BY RANGE (global_position)",
				"events_p0000000001_p0000001000",
				"events_p0000001001_p0000002000",
			},
		},
		{
			name: "partman manual",
			args: []string{
				"-partition-strategy", "partman",
				"-partman-maintenance", "none",
			},
			wantSub: []string{
				"CREATE EXTENSION IF NOT EXISTS pg_partman",
				"CALL partman.run_maintenance_proc();",
			},
		},
		{
			name: "partman bgw",
			args: []string{
				"-partition-strategy", "partman",
				"-partman-maintenance", "bgw",
			},
			wantSub: []string{"shared_preload_libraries = 'pg_partman_bgw'"},
		},
		{
			name: "partman pg_cron",
			args: []string{
				"-partition-strategy", "partman",
				"-partman-maintenance", "pg_cron",
			},
			wantSub: []string{"CREATE EXTENSION IF NOT EXISTS pg_cron;"},
		},
		{
			name: "explicit none strategy and none maintenance",
			args: []string{
				"-partition-strategy", "none",
				"-partman-maintenance", "none",
			},
			wantSub: []string{"global_position BIGSERIAL PRIMARY KEY"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := t.TempDir()
			outputFilename := "migration.sql"
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			args := append([]string{"-output", outputDir, "-filename", outputFilename}, tc.args...)
			exitCode := run(args, &stdout, &stderr)
			if exitCode != 0 {
				t.Fatalf("run exit code = %d, want 0; stderr=%q", exitCode, stderr.String())
			}

			content, err := os.ReadFile(filepath.Join(outputDir, outputFilename))
			if err != nil {
				t.Fatalf("ReadFile failed: %v", err)
			}

			sql := string(content)
			for _, want := range tc.wantSub {
				if !strings.Contains(sql, want) {
					t.Errorf("generated SQL missing %q:\n%s", want, sql)
				}
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

func TestRunRejectsInvalidPartitionFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "invalid partition strategy",
			args:    []string{"-partition-strategy", "range"},
			wantErr: `invalid partition strategy "range"`,
		},
		{
			name:    "empty partition strategy",
			args:    []string{"-partition-strategy", ""},
			wantErr: `invalid partition strategy ""`,
		},
		{
			name:    "invalid partman maintenance with default strategy",
			args:    []string{"-partman-maintenance", "cron"},
			wantErr: `invalid partman maintenance mode "cron"`,
		},
		{
			name:    "empty partman maintenance",
			args:    []string{"-partman-maintenance", ""},
			wantErr: `invalid partman maintenance mode ""`,
		},
		{
			name:    "invalid partman maintenance with partman strategy",
			args:    []string{"-partition-strategy", "partman", "-partman-maintenance", "cron"},
			wantErr: `invalid partman maintenance mode "cron"`,
		},
		{
			name:    "zero partition size",
			args:    []string{"-partition-size", "0"},
			wantErr: "invalid partition size 0",
		},
		{
			name:    "negative partition size",
			args:    []string{"-partition-size", "-1"},
			wantErr: "invalid partition size -1",
		},
		{
			name:    "zero initial partitions",
			args:    []string{"-initial-partitions", "0"},
			wantErr: "invalid initial partitions 0",
		},
		{
			name:    "negative initial partitions",
			args:    []string{"-initial-partitions", "-3"},
			wantErr: "invalid initial partitions -3",
		},
		{
			name:    "blank output folder",
			args:    []string{"-output", "   "},
			wantErr: "output folder cannot be empty",
		},
		{
			name:    "blank events table",
			args:    []string{"-events-table", "   "},
			wantErr: "events table cannot be empty",
		},
		{
			name:    "blank stream heads table",
			args:    []string{"-stream-heads-table", "   "},
			wantErr: "stream heads table cannot be empty",
		},
		{
			name:    "blank partman schema",
			args:    []string{"-partman-schema", "   "},
			wantErr: "partman schema cannot be empty",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := filepath.Join(t.TempDir(), "should-not-exist")
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			args := append([]string{"-output", outputDir, "-filename", "bad.sql"}, tc.args...)
			exitCode := run(args, &stdout, &stderr)
			if exitCode != 1 {
				t.Fatalf("run exit code = %d, want 1; stderr=%q", exitCode, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
			}
			if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
				t.Fatalf("expected output dir %q not to be created, err=%v", outputDir, err)
			}
		})
	}
}

func TestRunRejectsExplicitBlankFilenameAndInvalidFilename(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		wantErr  string
	}{
		{name: "empty filename", filename: "", wantErr: "output filename cannot be empty"},
		{name: "whitespace filename", filename: "   ", wantErr: "output filename cannot be empty"},
		{name: "dot filename", filename: ".", wantErr: `invalid output filename "."`},
		{name: "dotdot filename", filename: "..", wantErr: `invalid output filename ".."`},
		{name: "trailing separator filename", filename: "sub" + string(os.PathSeparator), wantErr: "invalid output filename"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := filepath.Join(t.TempDir(), "should-not-exist")
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			exitCode := run([]string{"-output", outputDir, "-filename", tc.filename}, &stdout, &stderr)
			if exitCode != 1 {
				t.Fatalf("run exit code = %d, want 1; stderr=%q", exitCode, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
			}
			if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
				t.Fatalf("expected output dir %q not to be created, err=%v", outputDir, err)
			}
		})
	}
}

func TestRunHelpAndParseError(t *testing.T) {
	t.Run("help returns 0", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer

		exitCode := run([]string{"-h"}, &stdout, &stderr)
		if exitCode != 0 {
			t.Fatalf("run exit code = %d, want 0", exitCode)
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout = %q, want empty", stdout.String())
		}
	})

	t.Run("unknown flag returns 2", func(t *testing.T) {
		var stdout bytes.Buffer
		var stderr bytes.Buffer

		exitCode := run([]string{"-does-not-exist"}, &stdout, &stderr)
		if exitCode != 2 {
			t.Fatalf("run exit code = %d, want 2", exitCode)
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout = %q, want empty", stdout.String())
		}
		if !strings.Contains(stderr.String(), "flag provided but not defined") {
			t.Fatalf("stderr = %q, want parse error", stderr.String())
		}
	})
}
