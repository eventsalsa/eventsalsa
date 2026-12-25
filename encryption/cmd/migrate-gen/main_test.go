package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/encryption/postgres/migrations"
)

func TestRun_FileMode(t *testing.T) {
	t.Parallel()

	t.Run("writes custom filename", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		var stdout, stderr bytes.Buffer

		code := run([]string{"-output", dir, "-filename", "custom.sql", "-schema", "app_sec", "-table", "deks"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() = %d, stderr = %q", code, stderr.String())
		}

		got, err := os.ReadFile(filepath.Join(dir, "custom.sql"))
		if err != nil {
			t.Fatalf("read generated file: %v", err)
		}
		want, err := migrations.SQL(postgres.Config{Schema: "app_sec", Table: "deks"})
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		if string(got) != want {
			t.Fatalf("generated SQL mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
		if !strings.Contains(stdout.String(), filepath.Join(dir, "custom.sql")) {
			t.Fatalf("stdout = %q, expected generated path", stdout.String())
		}
	})

	t.Run("omitted filename uses timestamp default", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		var stdout, stderr bytes.Buffer

		code := run([]string{"-output", dir}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() = %d, stderr = %q", code, stderr.String())
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("readdir: %v", err)
		}
		if len(entries) != 1 {
			t.Fatalf("generated %d files, want 1", len(entries))
		}
		if !strings.HasSuffix(entries[0].Name(), "_init_encryption_keys.sql") {
			t.Fatalf("unexpected default filename %q", entries[0].Name())
		}
	})
}

func TestRun_StdoutMode(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run([]string{"-stdout"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %q", code, stderr.String())
	}

	want, err := migrations.SQL(postgres.DefaultConfig())
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if stdout.String() != want {
		t.Fatalf("stdout SQL mismatch:\ngot:\n%s\nwant:\n%s", stdout.String(), want)
	}
}

func TestRun_RejectsExplicitBlankFlags(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "file empty output", args: []string{"-output", ""}, want: "-output cannot be empty"},
		{name: "file blank output", args: []string{"-output", "   "}, want: "-output cannot be empty"},
		{name: "file empty filename", args: []string{"-filename", ""}, want: "-filename cannot be empty"},
		{name: "file blank filename", args: []string{"-filename", "   "}, want: "-filename cannot be empty"},
		{name: "file empty schema", args: []string{"-schema", ""}, want: "-schema cannot be empty"},
		{name: "file blank schema", args: []string{"-schema", "   "}, want: "-schema cannot be empty"},
		{name: "file empty table", args: []string{"-table", ""}, want: "-table cannot be empty"},
		{name: "file blank table", args: []string{"-table", "   "}, want: "-table cannot be empty"},
		{name: "stdout empty output", args: []string{"-stdout", "-output", ""}, want: "-output cannot be empty"},
		{name: "stdout blank output", args: []string{"-stdout", "-output", "   "}, want: "-output cannot be empty"},
		{name: "stdout empty filename", args: []string{"-stdout", "-filename", ""}, want: "-filename cannot be empty"},
		{name: "stdout blank filename", args: []string{"-stdout", "-filename", "   "}, want: "-filename cannot be empty"},
		{name: "stdout empty schema", args: []string{"-stdout", "-schema", ""}, want: "-schema cannot be empty"},
		{name: "stdout blank schema", args: []string{"-stdout", "-schema", "   "}, want: "-schema cannot be empty"},
		{name: "stdout empty table", args: []string{"-stdout", "-table", ""}, want: "-table cannot be empty"},
		{name: "stdout blank table", args: []string{"-stdout", "-table", "   "}, want: "-table cannot be empty"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("run(%v) = %d, want 1 (stderr=%q)", tc.args, code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.want)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestRun_FlagErrorsAndHelp(t *testing.T) {
	t.Parallel()

	t.Run("help returns zero", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-help"}, &stdout, &stderr); code != 0 {
			t.Fatalf("run(-help) = %d, want 0", code)
		}
	})

	t.Run("unknown flag returns 2", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-does-not-exist"}, &stdout, &stderr); code != 2 {
			t.Fatalf("run(-does-not-exist) = %d, want 2", code)
		}
	})
}

func TestRun_RejectsInvalidFilenameWithoutCreatingDir(t *testing.T) {
	t.Parallel()

	outDir := filepath.Join(t.TempDir(), "not-created")
	var stdout, stderr bytes.Buffer
	code := run([]string{"-output", outDir, "-filename", ".."}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatalf("output directory %q must not be created (stat err=%v)", outDir, err)
	}
}
