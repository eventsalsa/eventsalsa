package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/forge/arch"
	"eventsalsa.dev/forge/eventcheck"
)

func TestCLI_InitSyncListAndCheckArch(t *testing.T) {
	t.Parallel()

	var listOut bytes.Buffer
	if err := run([]string{"list"}, &listOut); err != nil {
		t.Fatalf("forge list: %v", err)
	}
	if !strings.Contains(listOut.String(), "zed") ||
		!strings.Contains(listOut.String(), "eventsalsa-domain") ||
		!strings.Contains(listOut.String(), "eventsalsa-cqrs") ||
		!strings.Contains(listOut.String(), "ai-factory") ||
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
		{[]string{"check-events", "-h"}, "-against"},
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

	// Verify -packs expands bundle + merges additional -addons and preserves across sync.
	packDir := t.TempDir()
	var packInitOut bytes.Buffer
	if err := run([]string{
		"init", "-dir", packDir, "-targets", "zed,antigravity",
		"-packs", "cqrs-postgres", "-addons", "openapi-ogen",
	}, &packInitOut); err != nil {
		t.Fatalf("forge init -packs: %v", err)
	}
	for _, wantSkill := range []string{"eventsalsa-postgres", "eventsalsa-testcontainers", "eventsalsa-openapi-ogen"} {
		if !strings.Contains(packInitOut.String(), wantSkill) {
			t.Fatalf("expected %s from -packs + -addons, got:\n%s", wantSkill, packInitOut.String())
		}
	}
	var packSyncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir}, &packSyncOut); err != nil {
		t.Fatalf("forge sync preserving packs: %v", err)
	}
	if !strings.Contains(packSyncOut.String(), "unchanged") || strings.Contains(packSyncOut.String(), "removed") {
		t.Fatalf("expected unchanged sync for pack-installed dir, got:\n%s", packSyncOut.String())
	}
	var conflictOut bytes.Buffer
	if err := run([]string{"init", "-dir", packDir, "-packs", "cqrs-postgres", "-addons", "none"}, &conflictOut); err == nil {
		t.Fatal("expected error combining -packs with -addons none")
	}
	if err := run([]string{"sync", "-dir", packDir, "-packs", "cqrs-postgres", "-addons", "none"}, &conflictOut); err == nil {
		t.Fatal("expected sync error combining -packs with -addons none")
	}
	if err := run([]string{"sync", "-dir", packDir, "-packs", ","}, &conflictOut); err == nil {
		t.Fatal("expected error for malformed comma-only -packs")
	}
	var replaceOut bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir, "-packs", "event-sourcing"}, &replaceOut); err != nil {
		t.Fatalf("forge sync -packs event-sourcing: %v", err)
	}
	if !strings.Contains(replaceOut.String(), "removed") || !strings.Contains(replaceOut.String(), "eventsalsa-watermill") {
		t.Fatalf("expected replaced add-ons in sync -packs output, got:\n%s", replaceOut.String())
	}
	var dropPackKeepAddon bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir, "-packs", "none", "-addons", "proto-buf"}, &dropPackKeepAddon); err != nil {
		t.Fatalf("forge sync -packs none -addons proto-buf: %v", err)
	}
	if !strings.Contains(dropPackKeepAddon.String(), "eventsalsa-proto-buf") || !strings.Contains(dropPackKeepAddon.String(), "removed") {
		t.Fatalf("expected proto-buf added & pack removed, got:\n%s", dropPackKeepAddon.String())
	}
	var clearPacksOut bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir, "-packs", "none"}, &clearPacksOut); err != nil {
		t.Fatalf("forge sync -packs none: %v", err)
	}
	if !strings.Contains(clearPacksOut.String(), "removed") {
		t.Fatalf("expected sync -packs none to remove add-ons, got:\n%s", clearPacksOut.String())
	}
	noneInitDir := t.TempDir()
	var noneInitOut bytes.Buffer
	if err := run([]string{"init", "-dir", noneInitDir, "-targets", "zed", "-packs", "none"}, &noneInitOut); err != nil {
		t.Fatalf("forge init -packs none: %v", err)
	}
}

func TestCLI_CheckEvents(t *testing.T) {
	t.Parallel()

	exampleDir := filepath.Join("..", "..", "..", "choreo", "examples", "with-event-sourcing")
	var textOut bytes.Buffer
	if err := run([]string{"check-events", "-dir", exampleDir}, &textOut); err != nil {
		t.Fatalf("forge check-events on example failed: %v\n%s", err, textOut.String())
	}
	if !strings.Contains(textOut.String(), "Event schema check passed") {
		t.Fatalf("expected pass message, got %q", textOut.String())
	}

	var emptyJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", exampleDir, "-format", "json"}, &emptyJSON); err != nil {
		t.Fatalf("forge check-events -format json on example failed: %v\n%s", err, emptyJSON.String())
	}
	var noViolations []eventcheck.Violation
	if err := json.Unmarshal(emptyJSON.Bytes(), &noViolations); err != nil || len(noViolations) != 0 {
		t.Fatalf("expected [] JSON violations, got %s (err=%v)", emptyJSON.String(), err)
	}

	if err := run([]string{"check-events", "-dir", exampleDir, "-format", "xml"}, &textOut); err == nil {
		t.Fatal("expected unsupported -format xml error")
	}

	repo := t.TempDir()
	runGitCLI(t, repo, "init", "-b", "main")
	runGitCLI(t, repo, "config", "user.email", "cli@eventsalsa.dev")
	runGitCLI(t, repo, "config", "user.name", "CLI Test")
	runGitCLI(t, repo, "config", "commit.gpgsign", "false")

	writeCLIFile(t, repo, "go.mod", "module example.com/svc\n\ngo 1.27.4\n")
	writeCLIFile(t, repo, "specs/ordering.choreo", `context ordering {
  event OrderCreated v1 {
    fields {
      customer_id: string
    }
  }
}
`)
	writeCLIFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	CustomerID string `+"`json:\"customer_id\"`"+`
}
`)
	runGitCLI(t, repo, "add", ".")
	runGitCLI(t, repo, "commit", "-m", "feat: baseline")

	// Clean check against main passes.
	var cleanGitOut bytes.Buffer
	if err := run([]string{
		"check-events",
		"-dir", repo,
		"-against", filepath.Join(repo, ".git") + "#branch=main",
		"-specs", filepath.Join(repo, "specs"),
	}, &cleanGitOut); err != nil {
		t.Fatalf("expected clean git check-events, got %v\n%s", err, cleanGitOut.String())
	}

	// Mutate v1 in working tree and verify JSON violation output.
	writeCLIFile(t, repo, "internal/ordering/domain/events/v1/order_created.go", `package v1
type OrderCreated struct {
	CustomerID string `+"`json:\"customer_id\"`"+`
	ExtraField string `+"`json:\"extra_field\"`"+`
}
`)

	var failJSON bytes.Buffer
	if err := run([]string{
		"check-events",
		"-dir", repo,
		"-against", "main",
		"-format", "json",
	}, &failJSON); err == nil {
		t.Fatal("expected check-events to fail on mutated v1 event")
	}
	var parsed []eventcheck.Violation
	if err := json.Unmarshal(failJSON.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal check-events JSON: %v\n%s", err, failJSON.String())
	}
	seenCodes := make(map[string]bool)
	for i := range parsed {
		seenCodes[parsed[i].Code] = true
	}
	if !seenCodes[eventcheck.CodeVersionMutated] || !seenCodes[eventcheck.CodeSpecParityDrift] {
		t.Fatalf("expected EVENT004 and EVENT005 violations, got %+v", parsed)
	}
}

func writeCLIFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func runGitCLI(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
