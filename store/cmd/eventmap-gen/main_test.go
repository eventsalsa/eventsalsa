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
