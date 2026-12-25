package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun_CustomFlag(t *testing.T) {
	inputDir := filepath.Join("..", "..", "eventmap", "testdata", "events")

	t.Run("valid custom flag", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-package", "generated",
			"-module", "eventsalsa.dev/store/eventmap/testdata/events",
			"-custom", "UserRegistered.Email,UserEmailChanged.v1.NewEmail",
		}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("run() failed: %v\nstderr: %s", err, stderr.String())
		}

		content, readErr := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		code := string(content)
		for _, want := range []string{
			"UserRegisteredV1Email",
			"UserRegisteredV2Email",
			"UserEmailChangedV1NewEmail",
			"NewCodec",
		} {
			if !strings.Contains(code, want) {
				t.Errorf("generated file missing %q", want)
			}
		}
	})

	t.Run("without custom flag remains backwards compatible", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-package", "generated",
			"-module", "eventsalsa.dev/store/eventmap/testdata/events",
		}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("run() failed: %v\nstderr: %s", err, stderr.String())
		}

		content, readErr := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		if strings.Contains(string(content), "CustomCodecs") {
			t.Fatal("generated file without -custom should not contain CustomCodecs")
		}
	})

	t.Run("malformed custom flag fails", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-custom", "UserRegistered.v0.Email",
		}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for malformed -custom spec")
		}
	})

	t.Run("unknown custom field fails", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-custom", "UserRegistered.Missing",
		}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for unknown custom field")
		}
	})
}

func TestRun_UpcastFlag(t *testing.T) {
	inputDir := filepath.Join("..", "..", "eventmap", "testdata", "events")

	t.Run("valid upcast flag", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-package", "generated",
			"-module", "eventsalsa.dev/store/eventmap/testdata/events",
			"-upcast", "UserRegistered",
		}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("run() failed: %v\nstderr: %s", err, stderr.String())
		}

		content, readErr := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		code := string(content)
		for _, want := range []string{"type Upcasters struct", "UserRegisteredV1ToV2", "NewDecoder", "DecodeWith"} {
			if !strings.Contains(code, want) {
				t.Errorf("generated file missing %q", want)
			}
		}
	})

	t.Run("malformed upcast flag fails", func(t *testing.T) {
		outDir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", inputDir,
			"-output", outDir,
			"-upcast", "UserRegistered.v2->v1",
		}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for invalid -upcast spec")
		}
	})
}

func TestParseModulePath(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
		wantErr string
	}{
		{
			name:    "plain module directive",
			content: "module example.com/app\n",
			want:    "example.com/app",
		},
		{
			name:    "leading blank lines and comments",
			content: "\n  \n// header comment\n\t// indented comment\n  module example.com/app\n",
			want:    "example.com/app",
		},
		{
			name:    "crlf line endings",
			content: "// header\r\n\r\nmodule example.com/app\r\ngo 1.27.4\r\n",
			want:    "example.com/app",
		},
		{
			name:    "tab separator",
			content: "module\texample.com/app\n",
			want:    "example.com/app",
		},
		{
			name:    "mixed spaces and tabs separator",
			content: "module \t \texample.com/app\t \n",
			want:    "example.com/app",
		},
		{
			name:    "double quoted module path",
			content: "module \"example.com/app/v2\"\n",
			want:    "example.com/app/v2",
		},
		{
			name:    "raw quoted module path",
			content: "module `example.com/app/v2`\n",
			want:    "example.com/app/v2",
		},
		{
			name:    "escaped double quoted module path",
			content: "module \"example.com/app\\x2fv2\"\n",
			want:    "example.com/app/v2",
		},
		{
			name:    "inline comment after unquoted path",
			content: "module example.com/app // module comment\n",
			want:    "example.com/app",
		},
		{
			name:    "inline comment without preceding space",
			content: "module example.com/app//comment\n",
			want:    "example.com/app",
		},
		{
			name:    "inline comment after double quoted path",
			content: "module \"example.com/app\" // trailing comment\r\n",
			want:    "example.com/app",
		},
		{
			name:    "double slash inside double quoted path",
			content: "module \"example.com/a//b\" // trailing comment\n",
			want:    "example.com/a//b",
		},
		{
			name:    "double slash inside raw quoted path",
			content: "module `example.com/a//b` // trailing comment\n",
			want:    "example.com/a//b",
		},
		{
			name:    "escaped quote before double slash inside double quoted path",
			content: "module \"example.com/a\\\"//b\" // trailing comment\n",
			want:    "example.com/a\"//b",
		},
		{
			name:    "escaped backslash before closing double quote",
			content: "module \"example.com/a\\\\\" // trailing comment\n",
			want:    "example.com/a\\",
		},
		{
			name:    "raw quoted path ending with backslash",
			content: "module `example.com/a\\` // trailing comment\n",
			want:    "example.com/a\\",
		},
		{
			name:    "tab and quotes and inline comment with crlf",
			content: "// lead\r\n\r\n\tmodule\t\"example.com/app/v2\" // comment\r\n",
			want:    "example.com/app/v2",
		},
		{
			name: "preceding directives and block comments",
			content: `// (open paren in comment
go 1.27.4

modules example.com/ignored

require (
	module v1.0.0 // inside block
)

module example.com/real
`,
			want: "example.com/real",
		},
		{
			name:    "empty file",
			content: "",
			wantErr: "missing module directive",
		},
		{
			name:    "comments and blank lines only",
			content: "// comment\n\n\t  \n// another\r\n",
			wantErr: "missing module directive",
		},
		{
			name:    "no module directive",
			content: "go 1.27.4\nrequire example.com/dep v1.0.0\n",
			wantErr: "missing module directive",
		},
		{
			name:    "module directive only inside block",
			content: "require (\n\tmodule example.com/ignored\n)\n",
			wantErr: "missing module directive",
		},
		{
			name:    "module keyword without path",
			content: "module\n",
			wantErr: "missing module path",
		},
		{
			name:    "module keyword with only spaces",
			content: "module   \t\r\n",
			wantErr: "missing module path",
		},
		{
			name:    "module keyword with only inline comment",
			content: "module // missing path\n",
			wantErr: "missing module path",
		},
		{
			name:    "unterminated double quoted path",
			content: "module \"example.com/app // comment\n",
			wantErr: "invalid quoted module path",
		},
		{
			name:    "unterminated double quoted path ending in backslash",
			content: "module \"example.com/app\\",
			wantErr: "invalid quoted module path",
		},
		{
			name:    "unterminated raw quoted path",
			content: "module `example.com/app\n",
			wantErr: "invalid quoted module path",
		},
		{
			name:    "empty double quoted path",
			content: "module \"\"\n",
			wantErr: "invalid module path",
		},
		{
			name:    "empty raw quoted path",
			content: "module ``\n",
			wantErr: "invalid module path",
		},
		{
			name:    "whitespace only quoted path",
			content: "module \"   \"\n",
			wantErr: "invalid module path",
		},
		{
			name:    "quoted path with embedded space",
			content: "module \"example.com/a b\"\n",
			wantErr: "invalid module path",
		},
		{
			name:    "quoted path with embedded newline",
			content: "module \"example.com/a\\nb\"\n",
			wantErr: "invalid module path",
		},
		{
			name:    "trailing token after unquoted path",
			content: "module example.com/app extra\n",
			wantErr: "invalid module path",
		},
		{
			name:    "trailing token after quoted path",
			content: "module \"example.com/app\" extra\n",
			wantErr: "invalid quoted module path",
		},
		{
			name:    "single quoted path",
			content: "module 'example.com/app'\n",
			wantErr: "invalid module path",
		},
		{
			name:    "unquoted path with quote",
			content: "module example.com/\"app\"\n",
			wantErr: "invalid module path",
		},
		{
			name:    "unquoted path with parentheses",
			content: "module (example.com/app)\n",
			wantErr: "invalid module path",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseModulePath([]byte(tc.content))
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("parseModulePath() succeeded with %q, want error containing %q", got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseModulePath() error = %q, want substring %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseModulePath() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("parseModulePath() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDetectModulePath(t *testing.T) {
	t.Run("resolves root module with comment tab quotes and inline comment", func(t *testing.T) {
		root := t.TempDir()
		goMod := "// module header\r\n\r\nmodule\t\"example.com/app\" // inline comment\r\n"
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o600); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}

		got, err := detectModulePath(root)
		if err != nil {
			t.Fatalf("detectModulePath() error: %v", err)
		}
		if got != "example.com/app" {
			t.Fatalf("detectModulePath() = %q, want %q", got, "example.com/app")
		}
	})

	t.Run("appends relative subdirectory path", func(t *testing.T) {
		root := t.TempDir()
		eventsDir := filepath.Join(root, "internal", "domain", "events")
		if err := os.MkdirAll(eventsDir, 0o750); err != nil {
			t.Fatalf("mkdir events dir: %v", err)
		}
		goMod := "\n// leading comment\nmodule\texample.com/app // comment\n"
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o600); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}

		got, err := detectModulePath(eventsDir)
		if err != nil {
			t.Fatalf("detectModulePath() error: %v", err)
		}
		want := "example.com/app/internal/domain/events"
		if got != want {
			t.Fatalf("detectModulePath() = %q, want %q", got, want)
		}
	})

	t.Run("returns parse error from nearest go.mod without walking further up", func(t *testing.T) {
		parent := t.TempDir()
		child := filepath.Join(parent, "sub")
		if err := os.MkdirAll(child, 0o750); err != nil {
			t.Fatalf("mkdir child: %v", err)
		}
		if err := os.WriteFile(filepath.Join(parent, "go.mod"), []byte("module example.com/parent\n"), 0o600); err != nil {
			t.Fatalf("write parent go.mod: %v", err)
		}
		if err := os.WriteFile(filepath.Join(child, "go.mod"), []byte("go 1.27.4\n"), 0o600); err != nil {
			t.Fatalf("write child go.mod: %v", err)
		}

		if _, err := detectModulePath(child); err == nil {
			t.Fatal("expected error for invalid nearest go.mod")
		} else if !strings.Contains(err.Error(), "missing module directive") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("returns not found when no go.mod exists", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := detectModulePath(dir); err == nil {
			t.Fatal("expected error when go.mod is absent")
		} else if !strings.Contains(err.Error(), "go.mod not found") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("fails immediately when startDir cannot be opened", func(t *testing.T) {
		parent := t.TempDir()
		if err := os.WriteFile(filepath.Join(parent, "go.mod"), []byte("module example.com/parent\n"), 0o600); err != nil {
			t.Fatalf("write parent go.mod: %v", err)
		}
		missing := filepath.Join(parent, "does-not-exist")
		if _, err := detectModulePath(missing); err == nil {
			t.Fatal("expected error when startDir does not exist")
		} else if !strings.Contains(err.Error(), "open directory") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("fails immediately when go.mod is a directory without walking up", func(t *testing.T) {
		parent := t.TempDir()
		child := filepath.Join(parent, "sub")
		if err := os.MkdirAll(filepath.Join(child, "go.mod"), 0o750); err != nil {
			t.Fatalf("mkdir fake go.mod dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(parent, "go.mod"), []byte("module example.com/parent\n"), 0o600); err != nil {
			t.Fatalf("write parent go.mod: %v", err)
		}
		if _, err := detectModulePath(child); err == nil {
			t.Fatal("expected error when go.mod is a directory")
		} else if !strings.Contains(err.Error(), "read go.mod") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("fails immediately when go.mod is unreadable without walking up", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("skipping permission test running as root")
		}
		parent := t.TempDir()
		child := filepath.Join(parent, "sub")
		if err := os.MkdirAll(child, 0o750); err != nil {
			t.Fatalf("mkdir child: %v", err)
		}
		if err := os.WriteFile(filepath.Join(parent, "go.mod"), []byte("module example.com/parent\n"), 0o600); err != nil {
			t.Fatalf("write parent go.mod: %v", err)
		}
		goModPath := filepath.Join(child, "go.mod")
		if err := os.WriteFile(goModPath, []byte("module example.com/child\n"), 0o000); err != nil {
			t.Fatalf("write unreadable go.mod: %v", err)
		}
		t.Cleanup(func() {
			//nolint:errcheck // best-effort chmod for TempDir cleanup
			_ = os.Chmod(goModPath, 0o600)
		})
		if _, err := detectModulePath(child); err == nil {
			t.Fatal("expected error when go.mod is unreadable")
		} else if !strings.Contains(err.Error(), "read go.mod") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestRun_ModuleAutoDetection(t *testing.T) {
	const eventSrc = `package events

type OrderCreated struct {
	ID string ` + "`json:\"id\"`" + `
}
`

	writeSampleEvent := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("mkdir events dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "order_created.go"), []byte(eventSrc), 0o600); err != nil {
			t.Fatalf("write event file: %v", err)
		}
	}

	t.Run("missing go.mod without -module fails loudly", func(t *testing.T) {
		root := t.TempDir()
		eventsDir := filepath.Join(root, "events")
		outDir := filepath.Join(root, "generated")
		writeSampleEvent(t, eventsDir)

		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", eventsDir,
			"-output", outDir,
		}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error when go.mod is missing and -module is omitted")
		}
		for _, want := range []string{"could not auto-detect module path", "pass -module explicitly", "go.mod not found"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), want)
			}
		}
		if _, statErr := os.Stat(filepath.Join(outDir, "event_mapping.gen.go")); !os.IsNotExist(statErr) {
			t.Fatalf("expected no generated output file, stat err = %v", statErr)
		}
	})

	t.Run("malformed go.mod without -module fails loudly", func(t *testing.T) {
		root := t.TempDir()
		eventsDir := filepath.Join(root, "events")
		outDir := filepath.Join(root, "generated")
		writeSampleEvent(t, eventsDir)
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("go 1.27.4\n"), 0o600); err != nil {
			t.Fatalf("write malformed go.mod: %v", err)
		}

		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", eventsDir,
			"-output", outDir,
		}, &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error when go.mod is malformed and -module is omitted")
		}
		for _, want := range []string{"could not auto-detect module path", "pass -module explicitly", "missing module directive"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), want)
			}
		}
		if _, statErr := os.Stat(filepath.Join(outDir, "event_mapping.gen.go")); !os.IsNotExist(statErr) {
			t.Fatalf("expected no generated output file, stat err = %v", statErr)
		}
	})

	t.Run("explicit -module succeeds without go.mod", func(t *testing.T) {
		root := t.TempDir()
		eventsDir := filepath.Join(root, "events")
		outDir := filepath.Join(root, "generated")
		writeSampleEvent(t, eventsDir)

		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", eventsDir,
			"-output", outDir,
			"-module", "example.com/explicit/events",
		}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("run() unexpected error: %v\nstderr: %s", err, stderr.String())
		}

		content, readErr := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		if !strings.Contains(string(content), `"example.com/explicit/events"`) {
			t.Fatalf("generated file missing explicit module import:\n%s", string(content))
		}
	})

	t.Run("valid go.mod auto-detects module path", func(t *testing.T) {
		root := t.TempDir()
		eventsDir := filepath.Join(root, "internal", "events")
		outDir := filepath.Join(root, "generated")
		writeSampleEvent(t, eventsDir)
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/detected\n"), 0o600); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}

		var stdout, stderr bytes.Buffer
		err := run([]string{
			"-input", eventsDir,
			"-output", outDir,
		}, &stdout, &stderr)
		if err != nil {
			t.Fatalf("run() unexpected error: %v\nstderr: %s", err, stderr.String())
		}

		content, readErr := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if readErr != nil {
			t.Fatalf("read generated file: %v", readErr)
		}
		if !strings.Contains(string(content), `"example.com/detected/internal/events"`) {
			t.Fatalf("generated file missing auto-detected module import:\n%s", string(content))
		}
	})
}
