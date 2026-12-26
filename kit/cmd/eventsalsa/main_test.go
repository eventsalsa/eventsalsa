package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"eventsalsa.dev/kit/eventcheck"
	"eventsalsa.dev/kit/speccheck"
)

func TestCLI_InitSyncList(t *testing.T) {
	t.Parallel()

	var listOut bytes.Buffer
	if err := run([]string{"list"}, &listOut); err != nil {
		t.Fatalf("eventsalsa list: %v", err)
	}
	if !strings.Contains(listOut.String(), "claude") ||
		!strings.Contains(listOut.String(), "AGENTS.md") ||
		!strings.Contains(listOut.String(), "Skills (13):") ||
		!strings.Contains(listOut.String(), "eventsalsa-tactical") ||
		!strings.Contains(listOut.String(), "eventsalsa-cqrs") ||
		!strings.Contains(listOut.String(), "eventsalsa-boundaries") ||
		!strings.Contains(listOut.String(), "eventsalsa-configure") ||
		!strings.Contains(listOut.String(), "eventsalsa-event-sourcing") ||
		!strings.Contains(listOut.String(), "eventsalsa-state-based") ||
		!strings.Contains(listOut.String(), "eventsalsa-watermill") ||
		!strings.Contains(listOut.String(), "eventsalsa-choreo") ||
		!strings.Contains(listOut.String(), "eventsalsa-choreo-trace") ||
		!strings.Contains(listOut.String(), "eventsalsa-encryption") ||
		!strings.Contains(listOut.String(), "eventsalsa-spec-workflow") ||
		!strings.Contains(listOut.String(), "eventsalsa-oracle") ||
		!strings.Contains(listOut.String(), "eventsalsa-refactoring") ||
		!strings.Contains(listOut.String(), "recommended") ||
		!strings.Contains(listOut.String(), "Add-ons (8, opt-in via -addons):") ||
		!strings.Contains(listOut.String(), "github-ci") ||
		!strings.Contains(listOut.String(), "pr-workflows") ||
		!strings.Contains(listOut.String(), "fx") ||
		!strings.Contains(listOut.String(), "monorepo") ||
		!strings.Contains(listOut.String(), "proto-buf") ||
		!strings.Contains(listOut.String(), "storming") ||
		!strings.Contains(listOut.String(), "  - ux ") {
		t.Fatalf("unexpected eventsalsa list output:\n%s", listOut.String())
	}

	tmp := t.TempDir()
	var initOut bytes.Buffer
	if err := run([]string{"init", "-dir", tmp}, &initOut); err != nil {
		t.Fatalf("eventsalsa init: %v", err)
	}
	if !strings.Contains(initOut.String(), "created") || !strings.Contains(initOut.String(), "AGENTS.md") {
		t.Fatalf("expected created actions in init output:\n%s", initOut.String())
	}

	// Sync should report unchanged for detected targets.
	var syncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", tmp}, &syncOut); err != nil {
		t.Fatalf("eventsalsa sync: %v", err)
	}
	if !strings.Contains(syncOut.String(), "unchanged") {
		t.Fatalf("expected unchanged actions in sync output:\n%s", syncOut.String())
	}

	// Subcommand -h prints flag usage cleanly.
	for _, sub := range []struct {
		args []string
		want string
	}{
		{[]string{"init", "-h"}, "-targets"},
		{[]string{"sync", "-h"}, "-dry-run"},
		{[]string{"list", "-h"}, "Usage: eventsalsa list"},
		{[]string{"check-events", "-h"}, "-discovery"},
		{[]string{"check-events", "-h"}, "-against"},
		{[]string{"check-events", "-h"}, "-skip-encryption-parity"},
		{[]string{"check-specs", "-h"}, "-level"},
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
	if err := run([]string{"init", "-dir", addonDir, "-targets", "claude", "-addons", "proto-buf,fx"}, &addonInitOut); err != nil {
		t.Fatalf("eventsalsa init -addons: %v", err)
	}
	if !strings.Contains(addonInitOut.String(), "eventsalsa-proto-buf") || !strings.Contains(addonInitOut.String(), "eventsalsa-fx") || !strings.Contains(addonInitOut.String(), "eventsalsa-watermill") {
		t.Fatalf("expected proto-buf, fx, and baseline watermill skill writes in init output:\n%s", addonInitOut.String())
	}
	if target, lErr := os.Readlink(filepath.Join(addonDir, "CLAUDE.md")); lErr != nil || target != "AGENTS.md" {
		t.Fatalf("expected CLAUDE.md -> AGENTS.md symlink, got %q (err=%v)", target, lErr)
	}
	if target, lErr := os.Readlink(filepath.Join(addonDir, ".claude", "skills", "eventsalsa-watermill")); lErr != nil || target != "../../.agents/skills/eventsalsa-watermill" {
		t.Fatalf("expected .claude/skills/eventsalsa-watermill -> ../../.agents/skills/eventsalsa-watermill, got %q (err=%v)", target, lErr)
	}

	// Explicit -addons watermill returns default unknown add-on error with no special-case hint.
	var wmErrOut bytes.Buffer
	wmErr := run([]string{"init", "-dir", t.TempDir(), "-addons", "watermill"}, &wmErrOut)
	if wmErr == nil || !strings.Contains(wmErr.Error(), `unknown add-on "watermill"`) {
		t.Fatalf("eventsalsa init -addons watermill err = %v, want default unknown add-on error", wmErr)
	}
	if strings.Contains(strings.ToLower(wmErr.Error()), "baseline") || strings.Contains(strings.ToLower(wmErr.Error()), "always installed") {
		t.Fatalf("eventsalsa init -addons watermill must use default error without custom hint, got: %v", wmErr)
	}

	// Legacy repo with proto-buf,watermill marker fails loudly on unknown add-on during sync.
	legacySyncDir := t.TempDir()
	var legacySeedOut bytes.Buffer
	if err := run([]string{"init", "-dir", legacySyncDir, "-addons", "proto-buf"}, &legacySeedOut); err != nil {
		t.Fatalf("seed legacySyncDir: %v", err)
	}
	legacyAgentsPath := filepath.Join(legacySyncDir, "AGENTS.md")
	rawLegacy, rErr := os.ReadFile(legacyAgentsPath)
	if rErr != nil {
		t.Fatalf("read legacy AGENTS.md: %v", rErr)
	}
	withLegacyWM := strings.Replace(
		string(rawLegacy),
		"<!-- eventsalsa-kit-addons: proto-buf -->",
		"<!-- eventsalsa-kit-addons: proto-buf,watermill -->",
		1,
	)
	if wErr := os.WriteFile(legacyAgentsPath, []byte(withLegacyWM), 0o600); wErr != nil {
		t.Fatalf("write legacy AGENTS.md: %v", wErr)
	}
	var legacySyncOut bytes.Buffer
	legacyErr := run([]string{"sync", "-dir", legacySyncDir}, &legacySyncOut)
	if legacyErr == nil || !strings.Contains(legacyErr.Error(), `unknown add-on "watermill"`) {
		t.Fatalf("eventsalsa sync on legacy proto-buf,watermill marker err = %v, want unknown add-on \"watermill\"", legacyErr)
	}
	if _, sErr := os.Stat(filepath.Join(legacySyncDir, ".agents", "skills", "eventsalsa-watermill", "SKILL.md")); sErr != nil {
		t.Fatalf("expected eventsalsa-watermill kept installed after failed sync: %v", sErr)
	}

	var addonSyncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", addonDir}, &addonSyncOut); err != nil {
		t.Fatalf("eventsalsa sync preserving addons: %v", err)
	}
	if !strings.Contains(addonSyncOut.String(), "unchanged") || strings.Contains(addonSyncOut.String(), "removed") {
		t.Fatalf("expected unchanged output on sync with preserved addons:\n%s", addonSyncOut.String())
	}

	var addonClearOut bytes.Buffer
	if err := run([]string{"sync", "-dir", addonDir, "-addons", "none"}, &addonClearOut); err != nil {
		t.Fatalf("eventsalsa sync -addons none: %v", err)
	}
	if !strings.Contains(addonClearOut.String(), "removed") {
		t.Fatalf("expected removed add-on skill files on -addons none:\n%s", addonClearOut.String())
	}

	// Verify -packs expands recommended + merges additional -addons and preserves across sync.
	packDir := t.TempDir()
	var packInitOut bytes.Buffer
	if err := run([]string{
		"init", "-dir", packDir, "-targets", "claude",
		"-packs", "recommended", "-addons", "monorepo,openapi-ogen",
	}, &packInitOut); err != nil {
		t.Fatalf("eventsalsa init -packs: %v", err)
	}
	for _, wantSkill := range []string{"eventsalsa-configure", "eventsalsa-spec-workflow", "eventsalsa-monorepo", "eventsalsa-event-sourcing", "eventsalsa-state-based", "eventsalsa-encryption", "eventsalsa-oracle", "eventsalsa-refactoring", "eventsalsa-github-ci", "eventsalsa-proto-buf", "eventsalsa-watermill", "eventsalsa-openapi-ogen"} {
		if !strings.Contains(packInitOut.String(), wantSkill) {
			t.Fatalf("expected %s from baseline + -packs + -addons, got:\n%s", wantSkill, packInitOut.String())
		}
	}
	var packSyncOut bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir}, &packSyncOut); err != nil {
		t.Fatalf("eventsalsa sync preserving packs: %v", err)
	}
	if !strings.Contains(packSyncOut.String(), "unchanged") || strings.Contains(packSyncOut.String(), "removed") {
		t.Fatalf("expected unchanged sync for pack-installed dir, got:\n%s", packSyncOut.String())
	}
	var conflictOut bytes.Buffer
	if err := run([]string{"init", "-dir", packDir, "-packs", "recommended", "-addons", "none"}, &conflictOut); err == nil {
		t.Fatal("expected error combining -packs with -addons none")
	}
	if err := run([]string{"sync", "-dir", packDir, "-packs", "recommended", "-addons", "none"}, &conflictOut); err == nil {
		t.Fatal("expected sync error combining -packs with -addons none")
	}
	if err := run([]string{"sync", "-dir", packDir, "-packs", ","}, &conflictOut); err == nil {
		t.Fatal("expected error for malformed comma-only -packs")
	}
	if err := run([]string{"sync", "-dir", packDir, "-packs", "cqrs-postgres"}, &conflictOut); err == nil {
		t.Fatal("expected error for removed cqrs-postgres pack")
	}
	var dropPackKeepAddon bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir, "-packs", "none", "-addons", "proto-buf"}, &dropPackKeepAddon); err != nil {
		t.Fatalf("eventsalsa sync -packs none -addons proto-buf: %v", err)
	}
	if !strings.Contains(dropPackKeepAddon.String(), "eventsalsa-proto-buf") || !strings.Contains(dropPackKeepAddon.String(), "removed") {
		t.Fatalf("expected proto-buf kept & pack removed, got:\n%s", dropPackKeepAddon.String())
	}
	var clearPacksOut bytes.Buffer
	if err := run([]string{"sync", "-dir", packDir, "-packs", "none"}, &clearPacksOut); err != nil {
		t.Fatalf("eventsalsa sync -packs none: %v", err)
	}
	if !strings.Contains(clearPacksOut.String(), "removed") {
		t.Fatalf("expected sync -packs none to remove add-ons, got:\n%s", clearPacksOut.String())
	}
	noneInitDir := t.TempDir()
	var noneInitOut bytes.Buffer
	if err := run([]string{"init", "-dir", noneInitDir, "-packs", "none"}, &noneInitOut); err != nil {
		t.Fatalf("eventsalsa init -packs none: %v", err)
	}
}

func TestCLI_CheckEvents(t *testing.T) {
	t.Parallel()

	exampleDir := filepath.Join("..", "..", "..", "choreo", "examples", "with-event-sourcing")
	var textOut bytes.Buffer
	if err := run([]string{"check-events", "-dir", exampleDir}, &textOut); err != nil {
		t.Fatalf("eventsalsa check-events on example failed: %v\n%s", err, textOut.String())
	}
	if !strings.Contains(textOut.String(), "Event schema check passed") {
		t.Fatalf("expected pass message, got %q", textOut.String())
	}

	var emptyJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", exampleDir, "-format", "json"}, &emptyJSON); err != nil {
		t.Fatalf("eventsalsa check-events -format json on example failed: %v\n%s", err, emptyJSON.String())
	}
	var noViolations []eventcheck.Violation
	if err := json.Unmarshal(emptyJSON.Bytes(), &noViolations); err != nil || len(noViolations) != 0 {
		t.Fatalf("expected [] JSON violations, got %s (err=%v)", emptyJSON.String(), err)
	}

	if err := run([]string{"check-events", "-dir", exampleDir, "-format", "xml"}, &textOut); err == nil {
		t.Fatal("expected unsupported -format xml error")
	}
	if err := run([]string{"check-events", "-dir", exampleDir, "-discovery", "invalid"}, &textOut); err == nil {
		t.Fatal("expected unsupported -discovery invalid error")
	}

	var eventmapOnlyOut bytes.Buffer
	if err := run([]string{"check-events", "-dir", exampleDir, "-discovery", "eventmap-gen"}, &eventmapOnlyOut); err != nil {
		t.Fatalf("eventsalsa check-events -discovery eventmap-gen on example failed: %v\n%s", err, eventmapOnlyOut.String())
	}
	if !strings.Contains(eventmapOnlyOut.String(), "Event schema check passed") {
		t.Fatalf("expected pass message with -discovery eventmap-gen, got %q", eventmapOnlyOut.String())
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

	// Strict eventmap-gen discovery skips un-annotated domain/events Go diffing while
	// still flagging .choreo contexts that declare events with no matching discovered module.
	var strictOut bytes.Buffer
	if err := run([]string{
		"check-events",
		"-dir", repo,
		"-against", "main",
		"-discovery", "eventmap-gen",
		"-format", "json",
	}, &strictOut); err == nil {
		t.Fatal("expected -discovery eventmap-gen to fail with EVENT005 for ordering context lacking eventmap-gen module")
	}
	var strictParsed []eventcheck.Violation
	if err := json.Unmarshal(strictOut.Bytes(), &strictParsed); err != nil {
		t.Fatalf("unmarshal eventmap-gen JSON: %v\n%s", err, strictOut.String())
	}
	if len(strictParsed) != 1 || strictParsed[0].Code != eventcheck.CodeSpecParityDrift || strictParsed[0].Module != "ordering" || !strings.Contains(strictParsed[0].Message, "no matching Go events module") {
		t.Fatalf("expected single EVENT005 missing-module violation for ordering in eventmap-gen mode, got %s", strictOut.String())
	}

	// Verify EVENT006 JSON output via CLI when eventmap-gen is configured without -custom for an @encrypt field.
	encRepo := t.TempDir()
	writeCLIFile(t, encRepo, "go.mod", "module example.com/enc\n\ngo 1.27.4\n")
	writeCLIFile(t, encRepo, "specs/users.choreo", `context users {
  event UserRegistered v1 {
    fields {
      user_id: uuid
      email: string @encrypt(erasable)
    }
  }
}
`)
	writeCLIFile(t, encRepo, "internal/users/domain/events/v1/user_registered.go", `package v1
type UserRegistered struct {
	UserID string `+"`json:\"user_id\"`"+`
	Email  string `+"`json:\"email\"`"+`
}
`)
	writeCLIFile(t, encRepo, "internal/users/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
`)
	var encFailJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", encRepo, "-format", "json"}, &encFailJSON); err == nil {
		t.Fatal("expected check-events to fail with EVENT006 when -custom is omitted")
	}
	var encViolations []eventcheck.Violation
	if err := json.Unmarshal(encFailJSON.Bytes(), &encViolations); err != nil {
		t.Fatalf("unmarshal EVENT006 JSON: %v\n%s", err, encFailJSON.String())
	}
	if len(encViolations) != 1 || encViolations[0].Code != eventcheck.CodeEncryptionParity {
		t.Fatalf("expected single EVENT006 violation, got %+v", encViolations)
	}

	writeCLIFile(t, encRepo, "internal/users/infra/persistence/generate.go", `package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence -custom UserRegistered.v1.Email
`)
	var encPassJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", encRepo, "-format", "json"}, &encPassJSON); err != nil {
		t.Fatalf("expected check-events to pass with -custom UserRegistered.v1.Email, got %v\n%s", err, encPassJSON.String())
	}

	// Verify @encrypt context without eventmap-gen fails with EVENT006 by default and passes with -skip-encryption-parity.
	stateEncRepo := t.TempDir()
	writeCLIFile(t, stateEncRepo, "go.mod", "module example.com/stateenc\n\ngo 1.27.4\n")
	writeCLIFile(t, stateEncRepo, "specs/accounts.choreo", `context accounts {
  event AccountOpened v1 {
    fields {
      account_id: uuid
      owner_email: string @encrypt(erasable)
    }
  }
}
`)
	writeCLIFile(t, stateEncRepo, "internal/accounts/domain/events/v1/account_opened.go", `package v1
type AccountOpened struct {
	AccountID  string `+"`json:\"account_id\"`"+`
	OwnerEmail string `+"`json:\"owner_email\"`"+`
}
`)
	var stateEncFailJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", stateEncRepo, "-format", "json"}, &stateEncFailJSON); err == nil {
		t.Fatal("expected check-events to fail with EVENT006 when @encrypt has no eventmap-gen config")
	}
	var stateEncViolations []eventcheck.Violation
	if err := json.Unmarshal(stateEncFailJSON.Bytes(), &stateEncViolations); err != nil {
		t.Fatalf("unmarshal state EVENT006 JSON: %v\n%s", err, stateEncFailJSON.String())
	}
	if len(stateEncViolations) != 1 || stateEncViolations[0].Code != eventcheck.CodeEncryptionParity || !strings.Contains(stateEncViolations[0].Message, "-skip-encryption-parity") {
		t.Fatalf("expected single EVENT006 violation referencing -skip-encryption-parity, got %+v", stateEncViolations)
	}
	var stateEncSkipOut bytes.Buffer
	if err := run([]string{"check-events", "-dir", stateEncRepo, "-skip-encryption-parity", "-format", "json"}, &stateEncSkipOut); err != nil {
		t.Fatalf("expected check-events -skip-encryption-parity to pass, got %v\n%s", err, stateEncSkipOut.String())
	}

	// Verify confirmed State-Based context passes without -skip-encryption-parity.
	writeCLIFile(t, stateEncRepo, "internal/accounts/infra/persistence/repo.go", `package persistence

import "eventsalsa.dev/cqrs/persistence"

var _ persistence.StateRepository[struct{}, struct{}]
`)
	var stateAutoSkipOut bytes.Buffer
	if err := run([]string{"check-events", "-dir", stateEncRepo, "-format", "json"}, &stateAutoSkipOut); err != nil {
		t.Fatalf("expected check-events to auto-skip confirmed State-Based context, got %v\n%s", err, stateAutoSkipOut.String())
	}

	// Verify monorepo mixed ES + State-Based enforces ES and skips State-Based.
	mixedRepo := t.TempDir()
	writeCLIFile(t, mixedRepo, "go.work", "go 1.27.4\n\nuse ./services/backend\n")
	writeCLIFile(t, mixedRepo, "services/backend/go.mod", "module example.com/mixed\n\ngo 1.27.4\n")
	writeCLIFile(t, mixedRepo, "services/backend/specs/patrons.choreo", `context patrons {
  event PatronRegistered v1 {
    fields {
      patron_id: uuid
      email: string @encrypt(erasable)
    }
  }
}
`)
	writeCLIFile(t, mixedRepo, "services/backend/internal/component/patrons/domain/events/v1/patron_registered.go", `package v1
type PatronRegistered struct {
	PatronID string `+"`json:\"patron_id\"`"+`
	Email    string `+"`json:\"email\"`"+`
}
`)
	writeCLIFile(t, mixedRepo, "services/backend/internal/component/patrons/infra/persistence/repo.go", `package persistence

import "eventsalsa.dev/cqrs/persistence"

var _ persistence.StateRepository[struct{}, struct{}]
`)
	writeCLIFile(t, mixedRepo, "services/backend/specs/orders.choreo", `context orders {
  event OrderSubmitted v1 {
    fields {
      order_id: uuid
      address: string @encrypt(erasable)
    }
  }
}
`)
	writeCLIFile(t, mixedRepo, "services/backend/internal/component/orders/domain/events/v1/order_submitted.go", `package v1
type OrderSubmitted struct {
	OrderID string `+"`json:\"order_id\"`"+`
	Address string `+"`json:\"address\"`"+`
}
`)
	writeCLIFile(t, mixedRepo, "services/backend/internal/component/orders/infra/persistence/repo.go", `package persistence

import _ "eventsalsa.dev/store"
`)
	var mixedFailJSON bytes.Buffer
	if err := run([]string{"check-events", "-dir", mixedRepo, "-format", "json"}, &mixedFailJSON); err == nil {
		t.Fatal("expected check-events to fail with EVENT006 on mixed monorepo ES context")
	}
	var mixedViolations []eventcheck.Violation
	if err := json.Unmarshal(mixedFailJSON.Bytes(), &mixedViolations); err != nil {
		t.Fatalf("unmarshal mixed EVENT006 JSON: %v\n%s", err, mixedFailJSON.String())
	}
	if len(mixedViolations) != 1 || mixedViolations[0].Code != eventcheck.CodeEncryptionParity || mixedViolations[0].Module != "orders" {
		t.Fatalf("expected single EVENT006 on ES orders only, got %+v", mixedViolations)
	}
}

func TestCLI_ErrorPathsAndDryRunSync(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	for _, badArgs := range [][]string{
		{},
		{"unknown-cmd"},
		{"init", "-targets", "bogus"},
		{"init", "-targets", "zed"},
		{"init", "-targets", "antigravity"},
		{"init", "-targets", "cursor"},
		{"init", "-targets", "agents-md"},
		{"init", "-addons", "bogus"},
		{"sync", "-targets", "bogus"},
		{"sync", "-targets", "zed"},
		{"check-events", "-discovery", "bogus"},
		{"check-events", "-discovery", ""},
		{"check-events", "-dir", filepath.Join(t.TempDir(), "missing")},
	} {
		out.Reset()
		if err := run(badArgs, &out); err == nil {
			t.Fatalf("expected CLI error for args %v", badArgs)
		}
	}

	// Empty -h and -dry-run sync succeed cleanly without writing files.
	out.Reset()
	if err := run([]string{"-h"}, &out); err != nil {
		t.Fatalf("expected eventsalsa -h to succeed, got %v", err)
	}
	dryDir := t.TempDir()
	out.Reset()
	if err := run([]string{"sync", "-dir", dryDir, "-dry-run"}, &out); err != nil {
		t.Fatalf("expected dry-run sync to succeed, got %v", err)
	}
	if !strings.Contains(out.String(), "[dry-run] created") {
		t.Fatalf("expected dry-run output, got:\n%s", out.String())
	}
}

func TestCLI_UnexpectedPositionalArgs(t *testing.T) {
	t.Parallel()

	initDir := t.TempDir()
	syncDir := t.TempDir()
	checkDir := t.TempDir()
	cases := []struct {
		name string
		args []string
		dir  string
	}{
		{name: "init positional dir", args: []string{"init", "/nonexistent-dir"}},
		{name: "init trailing arg leaves dir empty", args: []string{"init", "-dir", initDir, "extra"}, dir: initDir},
		{name: "sync positional dir", args: []string{"sync", "/nonexistent-dir"}},
		{name: "sync trailing arg leaves dir empty", args: []string{"sync", "-dir", syncDir, "extra"}, dir: syncDir},
		{name: "check-events positional dir", args: []string{"check-events", "/nonexistent-dir"}},
		{name: "check-events trailing arg", args: []string{"check-events", "-dir", checkDir, "extra"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := run(tc.args, &out)
			if err == nil {
				t.Fatalf("run(%v) succeeded with output %q, want unexpected positional arguments error", tc.args, out.String())
			}
			if !strings.Contains(err.Error(), "unexpected positional arguments") {
				t.Fatalf("run(%v) error = %v, want unexpected positional arguments", tc.args, err)
			}
			if out.Len() != 0 {
				t.Fatalf("run(%v) wrote unexpected stdout %q", tc.args, out.String())
			}
			if tc.dir != "" {
				entries, rErr := os.ReadDir(tc.dir)
				if rErr != nil {
					t.Fatalf("ReadDir(%s): %v", tc.dir, rErr)
				}
				if len(entries) != 0 {
					t.Fatalf("run(%v) modified %s: %v", tc.args, tc.dir, entries)
				}
			}
		})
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

func TestCLI_VersionAndLDFlags(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"version"},
		{"-version"},
		{"--version"},
	} {
		var out bytes.Buffer
		if err := run(args, &out); err != nil {
			t.Fatalf("run(%v): %v", args, err)
		}
		if !strings.HasPrefix(out.String(), "eventsalsa version ") {
			t.Fatalf("run(%v) = %q, want prefix 'eventsalsa version '", args, out.String())
		}
	}

	var helpOut bytes.Buffer
	if err := run([]string{"version", "-h"}, &helpOut); err != nil {
		t.Fatalf("version -h: %v", err)
	}
	if !strings.Contains(helpOut.String(), "Usage: eventsalsa version") {
		t.Fatalf("unexpected version -h output: %q", helpOut.String())
	}

	var errOut bytes.Buffer
	if err := run([]string{"version", "extra"}, &errOut); err == nil {
		t.Fatal("expected error for unexpected positional arg to version")
	}

	got := formatVersion("0.0.3", "abc1234", "2026-12-15T16:30:00Z", &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.1"},
	})
	if got != "eventsalsa version 0.0.3 (commit abc1234, built 2026-12-15T16:30:00Z)" {
		t.Fatalf("formatVersion explicit = %q", got)
	}

	fallback := formatVersion("dev", "", "", &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.4"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.time", Value: "2026-12-15T17:00:00Z"},
		},
	})
	if fallback != "eventsalsa version 0.0.4 (commit deadbeef, built 2026-12-15T17:00:00Z)" {
		t.Fatalf("formatVersion fallback = %q", fallback)
	}

	devel := formatVersion("dev", "", "", &debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
	})
	if devel != "eventsalsa version dev" {
		t.Fatalf("formatVersion devel = %q", devel)
	}

	if testing.Short() {
		return
	}
	bin := filepath.Join(t.TempDir(), "eventsalsa")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	ldflags := "-s -w -X main.version=2.3.4 -X main.commit=feedface -X main.date=2026-12-15T18:00:00Z"
	buildCmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags", ldflags, "-o", bin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -ldflags: %v\n%s", err, out)
	}
	runCmd := exec.CommandContext(t.Context(), bin, "--version")
	out, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v\n%s", bin, err, out)
	}
	want := "eventsalsa version 2.3.4 (commit feedface, built 2026-12-15T18:00:00Z)"
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("built binary --version = %q, want %q", strings.TrimSpace(string(out)), want)
	}
}

func TestCLI_CheckSpecs(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeCLIFile(t, repo, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  command PlaceOrder {\n    aggregate Order\n  }\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeCLIFile(t, repo, "specs/ordering/domain.md", "# Ordering\n1. Positive quantities.\n")
	writeCLIFile(t, repo, "specs/ordering/scenarios/create.choreo", "scenario \"create\" {}\n")

	var passOut bytes.Buffer
	if err := run([]string{"check-specs", "-dir", repo}, &passOut); err != nil {
		t.Fatalf("check-specs strict pass: %v\n%s", err, passOut.String())
	}
	if !strings.Contains(passOut.String(), "Specs bundle check passed") {
		t.Fatalf("expected pass banner, got:\n%s", passOut.String())
	}

	writeCLIFile(t, repo, "specs/ordering/scenarios/bad.md", "# Scenario notes\n## Open Decisions\n- TBD\n")
	var jsonOut bytes.Buffer
	err := run([]string{"check-specs", "-dir", repo, "-format", "json"}, &jsonOut)
	if err == nil {
		t.Fatal("expected check-specs failure for scenario md + Open Decisions")
	}
	var decoded []speccheck.Violation
	if jErr := json.Unmarshal(jsonOut.Bytes(), &decoded); jErr != nil {
		t.Fatalf("unmarshal check-specs JSON: %v\n%s", jErr, jsonOut.String())
	}
	if len(decoded) < 2 {
		t.Fatalf("expected at least 2 violations, got %+v", decoded)
	}

	looseRepo := t.TempDir()
	writeCLIFile(t, looseRepo, "specs/quick.choreo", "context quick {\n  aggregate Quick\n}\n")
	writeCLIFile(t, looseRepo, "specs/quick/domain.md", "# Quick\n## Open Decisions\n- Pending legal sign-off.\n")
	var looseOut bytes.Buffer
	if err := run([]string{"check-specs", "-dir", looseRepo, "-level", "loose"}, &looseOut); err != nil {
		t.Fatalf("check-specs loose: %v\n%s", err, looseOut.String())
	}
	if err := run([]string{"check-specs", "-dir", looseRepo, "-level", "invalid"}, &looseOut); err == nil {
		t.Fatal("expected error for invalid -level")
	}
	if err := run([]string{"check-specs", "unexpected-arg"}, &looseOut); err == nil {
		t.Fatal("expected error for positional arg")
	}
}
