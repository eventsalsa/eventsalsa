package forge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/forge"
)

var bannedLeakIdentifiers = []string{
	"context_store.go",
	"upcast.go",
	"shipments.go",
	"bootstrap/rejections.go",
	"h.queries.Ask",
	"OrderPlaced",
	"cqrs.ObservabilityMiddleware",
	"scenarios_test.go",
	"helpers_test.go",
	"buf.yaml",
}

func assertNoBanned(t *testing.T, label, body string) {
	t.Helper()
	for _, bad := range bannedLeakIdentifiers {
		if strings.Contains(body, bad) {
			t.Fatalf("%s must stay generic and free of leaked/invalid identifier %q", label, bad)
		}
	}
}

func TestSkillsAndRulesLoaded(t *testing.T) {
	t.Parallel()

	rules, err := forge.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	if !strings.Contains(rules, "FORGE001") {
		t.Fatalf("expected FORGE001 in embedded rules")
	}

	maxRulesLines := 55
	if gotLines := len(strings.Split(strings.TrimSpace(rules), "\n")); gotLines > maxRulesLines {
		t.Fatalf("rules document too large: got %d lines, max %d", gotLines, maxRulesLines)
	}
	assertNoBanned(t, "rules", rules)

	skills, err := forge.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 slim base skills, got %d", len(skills))
	}
	for _, sk := range skills {
		if sk.Name == "" || sk.Description == "" || sk.Content == "" {
			t.Fatalf("incomplete skill metadata: %+v", sk)
		}
		if gotLines := len(strings.Split(strings.TrimSpace(sk.Content), "\n")); gotLines > 40 {
			t.Fatalf("base skill %s too large: got %d lines, max 40", sk.Name, gotLines)
		}
		assertNoBanned(t, "skill "+sk.Name, sk.Content)
	}
}

func TestInstall_IdempotentAndPreservesUserSections(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	initialUser := "# Custom Project Notes\n\nKeep this header intact.\n"
	if err := os.WriteFile(agentsPath, []byte(initialUser), 0o600); err != nil {
		t.Fatalf("seed AGENTS.md: %v", err)
	}

	actions, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Targets:    forge.AllTargets(),
	})
	if err != nil {
		t.Fatalf("Install first pass: %v", err)
	}
	if len(actions) == 0 {
		t.Fatal("expected non-empty install actions")
	}

	rawAgents, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	content := string(rawAgents)
	if !strings.HasPrefix(content, initialUser) || !strings.Contains(content, "eventsalsa-forge:begin") {
		t.Fatalf("AGENTS.md should preserve custom prose and append managed block:\n%s", content)
	}

	// Verify Antigravity, Claude, Cursor, and Zed files exist cleanly.
	for _, rel := range []string{
		".rules",
		"CLAUDE.md",
		filepath.Join(".agents", "rules", "eventsalsa.md"),
		filepath.Join(".agents", "skills", "eventsalsa-domain", "SKILL.md"),
		filepath.Join(".claude", "skills", "eventsalsa-cqrs", "SKILL.md"),
		filepath.Join(".cursor", "rules", "eventsalsa.mdc"),
	} {
		if _, statErr := os.Stat(filepath.Join(dir, rel)); statErr != nil {
			t.Errorf("expected installed file %s: %v", rel, statErr)
		}
	}

	// Second install must be completely unchanged.
	second, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Targets:    forge.AllTargets(),
	})
	if err != nil {
		t.Fatalf("Install second pass: %v", err)
	}
	for _, act := range second {
		if act.Status != "unchanged" {
			t.Errorf("expected unchanged status on second run for %s, got %s", act.Path, act.Status)
		}
	}
}

func TestAddonsAndParseAddons(t *testing.T) {
	t.Parallel()

	packs, err := forge.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	if len(packs) != 11 {
		t.Fatalf("expected 11 add-on packs, got %d", len(packs))
	}
	for _, p := range packs {
		if p.ID == "" || p.Name == "" || p.Summary == "" || p.Description == "" || p.Content == "" {
			t.Fatalf("incomplete add-on metadata: %+v", p)
		}
		if gotLines := len(strings.Split(strings.TrimSpace(p.Content), "\n")); gotLines > 40 {
			t.Fatalf("add-on %s too large: got %d lines, max 40", p.ID, gotLines)
		}
		assertNoBanned(t, "add-on "+string(p.ID), p.Content)
	}

	if none, err := forge.ParseAddons("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParseAddons(none) = (%v, %v), want empty nil", none, err)
	}
	if all, err := forge.ParseAddons("all"); err != nil || len(all) != 11 {
		t.Fatalf("ParseAddons(all) = (%v, %v), want 11", all, err)
	}
	parsed, err := forge.ParseAddons("testcontainers, proto-buf, testcontainers")
	if err != nil || len(parsed) != 2 || parsed[0] != forge.AddonProtoBuf || parsed[1] != forge.AddonTestcontainers {
		t.Fatalf("ParseAddons dedup/sort = (%v, %v)", parsed, err)
	}
	if _, err := forge.ParseAddons("unknown-pack"); err == nil {
		t.Fatal("expected error for unknown add-on")
	}
	if _, err := forge.ParseAddons("none,proto-buf"); err == nil {
		t.Fatal("expected error combining none with other add-ons")
	}
}

func TestInstall_AddonsDetectSyncAndSafeRemoval(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Targets:    forge.AllTargets(),
		Addons:     []forge.Addon{forge.AddonProtoBuf, forge.AddonTestcontainers},
	})
	if err != nil {
		t.Fatalf("Install with addons: %v", err)
	}

	// Verify marker & add-on summaries across rule files and skill directories.
	for _, rel := range []string{
		".rules",
		"AGENTS.md",
		"CLAUDE.md",
		filepath.Join(".agents", "rules", "eventsalsa.md"),
		filepath.Join(".cursor", "rules", "eventsalsa.mdc"),
	} {
		raw, rErr := os.ReadFile(filepath.Join(dir, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		text := string(raw)
		if !strings.Contains(text, "eventsalsa-forge-addons: proto-buf,testcontainers") ||
			!strings.Contains(text, "Optional Eventsalsa Add-On Contexts") {
			t.Errorf("%s missing expected add-on marker or section:\n%s", rel, text)
		}
	}

	for _, rel := range []string{
		filepath.Join(".agents", "skills", "eventsalsa-proto-buf", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-testcontainers", "SKILL.md"),
		filepath.Join(".claude", "skills", "eventsalsa-proto-buf", "SKILL.md"),
		filepath.Join(".claude", "skills", "eventsalsa-testcontainers", "SKILL.md"),
	} {
		if _, sErr := os.Stat(filepath.Join(dir, rel)); sErr != nil {
			t.Errorf("expected add-on skill %s: %v", rel, sErr)
		}
	}

	// Plant a user-authored custom skill and verify DetectInstalledAddons + safe clearing.
	customSkill := filepath.Join(dir, ".agents", "skills", "custom-team-skill", "SKILL.md")
	if mkErr := os.MkdirAll(filepath.Dir(customSkill), 0o750); mkErr != nil {
		t.Fatalf("mkdir custom skill: %v", mkErr)
	}
	if wErr := os.WriteFile(customSkill, []byte("# Team Notes\n"), 0o600); wErr != nil {
		t.Fatalf("write custom skill: %v", wErr)
	}

	detected := forge.DetectInstalledAddons(dir)
	if len(detected) != 2 || detected[0] != forge.AddonProtoBuf || detected[1] != forge.AddonTestcontainers {
		t.Fatalf("DetectInstalledAddons = %v, want [proto-buf testcontainers]", detected)
	}

	// Clear add-ons: managed add-on skills must be removed while custom skill survives.
	cleared, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Targets:    forge.AllTargets(),
		Addons:     nil,
	})
	if err != nil {
		t.Fatalf("clear addons: %v", err)
	}
	var removedCount int
	for _, act := range cleared {
		if act.Status == "removed" {
			removedCount++
		}
	}
	if removedCount != 4 {
		t.Fatalf("expected 4 removed managed add-on skill files, got %d (%+v)", removedCount, cleared)
	}
	if _, sErr := os.Stat(customSkill); sErr != nil {
		t.Fatalf("custom user skill should remain untouched: %v", sErr)
	}
	if len(forge.DetectInstalledAddons(dir)) != 0 {
		t.Fatalf("expected zero detected addons after clear, got %v", forge.DetectInstalledAddons(dir))
	}

	// Zed-only install also supports DetectInstalledAddons via .rules marker.
	zedDir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: zedDir,
		Targets:    []forge.Target{forge.TargetZed},
		Addons:     []forge.Addon{forge.AddonGitHubCI},
	}); err != nil {
		t.Fatalf("Install zed with github-ci: %v", err)
	}
	zedAddons := forge.DetectInstalledAddons(zedDir)
	if len(zedAddons) != 1 || zedAddons[0] != forge.AddonGitHubCI {
		t.Fatalf("zed DetectInstalledAddons = %v, want [github-ci]", zedAddons)
	}
}
