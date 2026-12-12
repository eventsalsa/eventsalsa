package forge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/forge"
)

func TestSkillsAndRulesLoaded(t *testing.T) {
	t.Parallel()

	rules, err := forge.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	if !strings.Contains(rules, "FORGE001") {
		t.Fatalf("expected FORGE001 in embedded rules")
	}

	skills, err := forge.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if len(skills) != 6 {
		t.Fatalf("expected 6 embedded skills, got %d", len(skills))
	}
	for _, sk := range skills {
		if sk.Name == "" || sk.Description == "" || sk.Content == "" {
			t.Fatalf("incomplete skill metadata: %+v", sk)
		}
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
		filepath.Join(".agents", "skills", "eventsalsa-factory", "SKILL.md"),
		filepath.Join(".claude", "skills", "eventsalsa-spec", "SKILL.md"),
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
