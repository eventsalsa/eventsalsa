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

func TestRun_EmptyFlagsFallBackToDefaults(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"-output", "",
		"-filename", "init.sql",
		"-snapshots-table", "",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run returned %d, stderr: %s", code, stderr.String())
	}

	wantPath := filepath.Join("migrations", "init.sql")
	if !strings.Contains(stdout.String(), wantPath) {
		t.Errorf("stdout %q missing default path %q", stdout.String(), wantPath)
	}

	content, err := os.ReadFile(filepath.Join(tmpDir, wantPath))
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	if !strings.Contains(string(content), "CREATE TABLE IF NOT EXISTS snapshots (") {
		t.Errorf("expected default table in SQL:\n%s", content)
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
