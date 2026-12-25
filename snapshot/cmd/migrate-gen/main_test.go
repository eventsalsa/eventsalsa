package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun_GeneratesSchemaAndQuotedTable(t *testing.T) {
	outDir := t.TempDir()
	var stdout, stderr bytes.Buffer

	code := run([]string{
		"-output", outDir,
		"-filename", "init.sql",
		"-snapshots-table", `"my.schema"."snap-shot"`,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run returned %d, stderr: %s", code, stderr.String())
	}

	wantPath := filepath.Join(outDir, "init.sql")
	if !strings.Contains(stdout.String(), wantPath) {
		t.Errorf("stdout %q missing path %q", stdout.String(), wantPath)
	}

	content, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	sql := string(content)
	if !strings.Contains(sql, `CREATE SCHEMA IF NOT EXISTS "my.schema";`) {
		t.Errorf("missing schema statement in SQL:\n%s", sql)
	}
	if !strings.Contains(sql, `CREATE TABLE IF NOT EXISTS "my.schema"."snap-shot" (`) {
		t.Errorf("missing table statement in SQL:\n%s", sql)
	}
}

func TestRun_RejectsExplicitEmptyAndBlankFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    func(outDir string) []string
		wantErr string
	}{
		{
			name:    "empty output flag",
			args:    func(_ string) []string { return []string{"-output", "", "-filename", "init.sql"} },
			wantErr: "output folder cannot be empty",
		},
		{
			name:    "blank output flag",
			args:    func(_ string) []string { return []string{"-output", "   ", "-filename", "init.sql"} },
			wantErr: "output folder cannot be empty",
		},
		{
			name:    "empty snapshots-table flag",
			args:    func(outDir string) []string { return []string{"-output", outDir, "-snapshots-table", ""} },
			wantErr: "snapshots table cannot be empty",
		},
		{
			name:    "blank snapshots-table flag",
			args:    func(outDir string) []string { return []string{"-output", outDir, "-snapshots-table", "   "} },
			wantErr: "snapshots table cannot be empty",
		},
		{
			name:    "explicit empty filename flag",
			args:    func(outDir string) []string { return []string{"-output", outDir, "-filename", ""} },
			wantErr: "output filename cannot be empty",
		},
		{
			name:    "explicit blank filename flag",
			args:    func(outDir string) []string { return []string{"-output", outDir, "-filename", "   "} },
			wantErr: "output filename cannot be empty",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			t.Chdir(tmpDir)
			outDir := filepath.Join(tmpDir, "should-not-exist")

			var stdout, stderr bytes.Buffer
			code := run(tc.args(outDir), &stdout, &stderr)
			if code != 1 {
				t.Fatalf("expected exit code 1, got %d (stderr: %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Errorf("stderr %q missing %q", stderr.String(), tc.wantErr)
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Fatalf("expected %q not to be created, stat err=%v", outDir, err)
			}
			if _, err := os.Stat(filepath.Join(tmpDir, "migrations")); !os.IsNotExist(err) {
				t.Fatalf("expected default migrations dir not to be created, stat err=%v", err)
			}
		})
	}
}

func TestRun_OmittedFilenameUsesTimestampDefault(t *testing.T) {
	outDir := t.TempDir()
	var stdout, stderr bytes.Buffer

	code := run([]string{"-output", outDir}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run returned %d, stderr: %s", code, stderr.String())
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("read outDir: %v", err)
	}
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), "_init_snapshots.sql") {
		t.Fatalf("unexpected generated files: %v", entries)
	}
}

func TestRun_InvalidTableReturnsErrorWithoutCreatingDir(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "should-not-exist")
	var stdout, stderr bytes.Buffer

	code := run([]string{
		"-output", outDir,
		"-filename", "init.sql",
		"-snapshots-table", "a.b.c",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit code 1, got %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "Error generating migration:") {
		t.Errorf("expected error message on stderr, got %q", stderr.String())
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatalf("expected %q not to be created, stat err=%v", outDir, err)
	}
}

func TestRun_HelpReturnsZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected exit code 0 for -h, got %d", code)
	}
}
