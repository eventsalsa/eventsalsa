package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/forge/arch"
)

func TestCLI_InitSyncListAndCheckArch(t *testing.T) {
	t.Parallel()

	var listOut bytes.Buffer
	if err := run([]string{"list"}, &listOut); err != nil {
		t.Fatalf("forge list: %v", err)
	}
	if !strings.Contains(listOut.String(), "zed") ||
		!strings.Contains(listOut.String(), "eventsalsa-factory") ||
		!strings.Contains(listOut.String(), "proto-buf") {
		t.Fatalf("unexpected forge list output:\n%s", listOut.String())
	}

	tmp := t.TempDir()
	var initOut bytes.Buffer
	if err := run([]string{"init", "-dir", tmp, "-targets", "zed,agents-md"}, &initOut); err != nil {
		t.Fatalf("forge init: %v", err)
	}
	if !strings.Contains(initOut.String(), "created") {
		t.Fatalf("expected created actions in init output:\n%s", initOut.String())
	}

	// Sync should report unchanged for detected targets.
	var syncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", tmp}, &syncOut); err != nil {
		t.Fatalf("forge sync: %v", err)
	}
	if !strings.Contains(syncOut.String(), "unchanged") {
		t.Fatalf("expected unchanged actions in sync output:\n%s", syncOut.String())
	}

	// Verify check-arch passes on the committed with-event-sourcing example.
	exampleDir := filepath.Join("..", "..", "..", "choreo", "examples", "with-event-sourcing")
	var archOut bytes.Buffer
	if err := run([]string{"check-arch", "-dir", exampleDir}, &archOut); err != nil {
		t.Fatalf("forge check-arch on example failed: %v\n%s", err, archOut.String())
	}

	// Inject a violation into a temp Go service and test JSON failure output.
	badDir := filepath.Join(tmp, "svc")
	if mkErr := os.MkdirAll(filepath.Join(badDir, "bootstrap"), 0o750); mkErr != nil {
		t.Fatalf("mkdir bad svc: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(badDir, "go.mod"), []byte("module example.com/svc\n\ngo 1.27.4\n"), 0o600); wErr != nil {
		t.Fatalf("write go.mod: %v", wErr)
	}
	if wErr := os.WriteFile(filepath.Join(badDir, "bootstrap", "app.go"), []byte("package bootstrap\nimport _ \"net/http\"\n"), 0o600); wErr != nil {
		t.Fatalf("write bootstrap/app.go: %v", wErr)
	}

	var jsonOut bytes.Buffer
	if err := run([]string{"check-arch", "-dir", badDir, "-format", "json"}, &jsonOut); err == nil {
		t.Fatal("expected check-arch to fail on bootstrap -> net/http violation")
	}
	var parsed []arch.Violation
	if uErr := json.Unmarshal(jsonOut.Bytes(), &parsed); uErr != nil || len(parsed) != 1 || parsed[0].Code != "FORGE003" {
		t.Fatalf("expected FORGE003 JSON violation, got %s (err=%v)", jsonOut.String(), uErr)
	}

	// Subcommand -h prints flag usage cleanly.
	for _, sub := range []struct {
		args []string
		want string
	}{
		{[]string{"init", "-h"}, "-targets"},
		{[]string{"sync", "-h"}, "-dry-run"},
		{[]string{"list", "-h"}, "Usage: forge list"},
		{[]string{"check-arch", "-h"}, "-format"},
	} {
		var helpOut bytes.Buffer
		if err := run(sub.args, &helpOut); err != nil {
			t.Fatalf("%v: unexpected error %v", sub.args, err)
		}
		if !strings.Contains(helpOut.String(), sub.want) {
			t.Fatalf("%v: expected %q in help output:\n%s", sub.args, sub.want, helpOut.String())
		}
	}

	// Verify optional -addons lifecycle across init -> sync -> sync -addons none.
	addonDir := t.TempDir()
	var addonInitOut bytes.Buffer
	if err := run([]string{"init", "-dir", addonDir, "-targets", "zed,antigravity", "-addons", "proto-buf,testcontainers"}, &addonInitOut); err != nil {
		t.Fatalf("forge init -addons: %v", err)
	}
	if !strings.Contains(addonInitOut.String(), "eventsalsa-proto-buf") {
		t.Fatalf("expected proto-buf skill write in init output:\n%s", addonInitOut.String())
	}

	var addonSyncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", addonDir}, &addonSyncOut); err != nil {
		t.Fatalf("forge sync preserving addons: %v", err)
	}
	if !strings.Contains(addonSyncOut.String(), "unchanged") || strings.Contains(addonSyncOut.String(), "removed") {
		t.Fatalf("expected unchanged output on sync with preserved addons:\n%s", addonSyncOut.String())
	}

	var addonClearOut bytes.Buffer
	if err := run([]string{"sync", "-dir", addonDir, "-addons", "none"}, &addonClearOut); err != nil {
		t.Fatalf("forge sync -addons none: %v", err)
	}
	if !strings.Contains(addonClearOut.String(), "removed") {
		t.Fatalf("expected removed add-on skill files on -addons none:\n%s", addonClearOut.String())
	}
}
