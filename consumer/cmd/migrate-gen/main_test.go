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
	if !regexp.MustCompile(`^\d{14}_init_consumer_infrastructure\.sql$`).MatchString(outputFilename) {
		t.Fatalf("output filename = %q, want timestamped consumer migration filename", outputFilename)
	}

	content, err := os.ReadFile(filepath.Join(outputDir, outputFilename))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	sql := string(content)
	requiredStrings := []string{
		"CREATE TABLE IF NOT EXISTS consumer_instances",
		"CREATE TABLE IF NOT EXISTS consumer_assignments",
		"CREATE TABLE IF NOT EXISTS consumer_checkpoints",
		"last_transaction_id xid8 NOT NULL DEFAULT '0'",
		"CREATE TABLE IF NOT EXISTS consumer_leader_leases",
	}
	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Fatalf("generated SQL missing %q", required)
		}
	}
	if strings.Contains(sql, "projection_gap_skips") {
		t.Fatal("generated SQL should not contain projection_gap_skips")
	}

	expectedOutput := "Generated PostgreSQL migration: " + filepath.Join(outputDir, outputFilename) + "\n"
	if stdout.String() != expectedOutput {
		t.Fatalf("stdout = %q, want %q", stdout.String(), expectedOutput)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunGeneratesMigrationWithOverrides(t *testing.T) {
	outputDir := t.TempDir()
	outputFilename := "002_consumer_tables.sql"
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run([]string{
		"-output", outputDir,
		"-filename", outputFilename,
		"-instances-table", "infra.consumer_instances",
		"-assignments-table", "infra.consumer_assignments",
		"-checkpoints-table", "infra.consumer_checkpoints",
		"-leader-leases-table", "infra.consumer_leader_leases",
	}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("run exit code = %d, want 0; stderr=%q", exitCode, stderr.String())
	}

	content, err := os.ReadFile(filepath.Join(outputDir, outputFilename))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	sql := string(content)
	requiredStrings := []string{
		"CREATE SCHEMA IF NOT EXISTS infra;",
		"CREATE TABLE IF NOT EXISTS infra.consumer_instances",
		"CREATE TABLE IF NOT EXISTS infra.consumer_assignments",
		"CREATE TABLE IF NOT EXISTS infra.consumer_checkpoints",
		"CREATE TABLE IF NOT EXISTS infra.consumer_leader_leases",
	}
	for _, required := range requiredStrings {
		if !strings.Contains(sql, required) {
			t.Fatalf("generated SQL missing %q", required)
		}
	}

	expectedOutput := "Generated PostgreSQL migration: " + filepath.Join(outputDir, outputFilename) + "\n"
	if stdout.String() != expectedOutput {
		t.Fatalf("stdout = %q, want %q", stdout.String(), expectedOutput)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunReturnsParseError(t *testing.T) {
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
}

func TestRunRejectsExplicitBlankFlags(t *testing.T) {
	cases := []struct {
		name string
		flag string
		val  string
	}{
		{name: "blank output", flag: "-output", val: ""},
		{name: "whitespace output", flag: "-output", val: "   "},
		{name: "blank filename", flag: "-filename", val: ""},
		{name: "whitespace filename", flag: "-filename", val: "   "},
		{name: "blank instances table", flag: "-instances-table", val: ""},
		{name: "whitespace instances table", flag: "-instances-table", val: "  "},
		{name: "blank assignments table", flag: "-assignments-table", val: ""},
		{name: "whitespace assignments table", flag: "-assignments-table", val: "\t"},
		{name: "blank checkpoints table", flag: "-checkpoints-table", val: ""},
		{name: "whitespace checkpoints table", flag: "-checkpoints-table", val: " "},
		{name: "blank leader leases table", flag: "-leader-leases-table", val: ""},
		{name: "whitespace leader leases table", flag: "-leader-leases-table", val: "\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := t.TempDir()
			args := []string{"-output", outputDir}
			if tc.flag == "-output" {
				args = []string{tc.flag, tc.val}
			} else {
				args = append(args, tc.flag, tc.val)
			}

			var stdout bytes.Buffer
			var stderr bytes.Buffer
			exitCode := run(args, &stdout, &stderr)
			if exitCode != 1 {
				t.Fatalf("run(%v) exit code = %d, want 1; stdout=%q stderr=%q", args, exitCode, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			if !strings.Contains(stderr.String(), "Error generating migration:") {
				t.Fatalf("stderr = %q, want generation error", stderr.String())
			}
			entries, err := os.ReadDir(outputDir)
			if err != nil {
				t.Fatalf("ReadDir failed: %v", err)
			}
			if len(entries) != 0 {
				t.Fatalf("expected no files created, got %d", len(entries))
			}
		})
	}
}
