package kit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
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
	"coldchain",
	".Ask(",
	"X-Test-Actor",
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

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	if !strings.Contains(rules, "go-arch-lint") {
		t.Fatalf("expected go-arch-lint in embedded rules")
	}
	if strings.Contains(rules, "check-arch") {
		t.Fatalf("legacy kit check-arch rule references should be removed")
	}
	for _, leak := range []string{"http/", "grpc/", "pgxpool", "InReadTx"} {
		if strings.Contains(rules, leak) {
			t.Fatalf("rules/eventsalsa.md should remain layout-neutral and free of SDK leak %q", leak)
		}
	}
	if strings.TrimSpace(rules) == "" {
		t.Fatal("rules document must not be empty")
	}
	assertNoBanned(t, "rules", rules)

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	wantSkills := []string{
		"eventsalsa-boundaries",
		"eventsalsa-choreo",
		"eventsalsa-choreo-trace",
		"eventsalsa-configure",
		"eventsalsa-cqrs",
		"eventsalsa-encryption",
		"eventsalsa-event-sourcing",
		"eventsalsa-oracle",
		"eventsalsa-refactoring",
		"eventsalsa-spec-workflow",
		"eventsalsa-state-based",
		"eventsalsa-tactical",
		"eventsalsa-watermill",
	}
	if len(skills) != len(wantSkills) {
		t.Fatalf("expected %d baseline skills, got %d (%+v)", len(wantSkills), len(skills), skills)
	}
	for i, sk := range skills {
		if sk.Name != wantSkills[i] {
			t.Fatalf("skill[%d] = %q, want %q", i, sk.Name, wantSkills[i])
		}
		if sk.Name == "" || sk.Description == "" || strings.TrimSpace(sk.Content) == "" {
			t.Fatalf("incomplete skill metadata: %+v", sk)
		}
		assertNoBanned(t, "skill "+sk.Name, sk.Content)
	}
}

func TestInstall_IdempotentAndPreservesUserSections(t *testing.T) {
	t.Parallel()

	// Baseline-only install writes AGENTS.md and .agents/skills/ without creating compatibility symlinks or legacy rule files.
	baseDir := t.TempDir()
	baseActions, err := kit.Install(kit.InstallOptions{
		ProjectDir: baseDir,
	})
	if err != nil {
		t.Fatalf("Install baseline: %v", err)
	}
	if len(baseActions) == 0 {
		t.Fatal("expected non-empty baseline actions")
	}
	for _, rel := range []string{
		"AGENTS.md",
		filepath.Join(".agents", "skills", "eventsalsa-tactical", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-cqrs", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-boundaries", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-event-sourcing", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-state-based", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-choreo", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-choreo-trace", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-configure", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-encryption", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-spec-workflow", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-oracle", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-refactoring", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-watermill", "SKILL.md"),
	} {
		if _, statErr := os.Stat(filepath.Join(baseDir, rel)); statErr != nil {
			t.Errorf("expected baseline file %s: %v", rel, statErr)
		}
	}
	for _, absent := range []string{
		"CLAUDE.md",
		".rules",
		filepath.Join(".claude", "skills"),
		filepath.Join(".cursor", "rules", "eventsalsa.mdc"),
		filepath.Join(".agents", "rules", "eventsalsa.md"),
	} {
		if _, statErr := os.Lstat(filepath.Join(baseDir, absent)); !os.IsNotExist(statErr) {
			t.Errorf("expected %s to be absent on baseline-only install, got err=%v", absent, statErr)
		}
	}

	// Claude compatibility target creates relative symlinks to AGENTS.md and .agents/skills/ while preserving custom prose.
	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	initialUser := "# Custom Project Notes\n\nKeep this header intact.\n"
	if wErr := os.WriteFile(agentsPath, []byte(initialUser), 0o600); wErr != nil {
		t.Fatalf("seed AGENTS.md: %v", wErr)
	}

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    kit.AllTargets(),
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
	if !strings.HasPrefix(content, initialUser) || !strings.Contains(content, "eventsalsa-kit:begin") {
		t.Fatalf("AGENTS.md should preserve custom prose and append managed block:\n%s", content)
	}

	assertSymlinkTarget(t, filepath.Join(dir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-tactical"), "../../.agents/skills/eventsalsa-tactical")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-watermill"), "../../.agents/skills/eventsalsa-watermill")
	if _, rErr := os.ReadFile(filepath.Join(dir, ".claude", "skills", "eventsalsa-tactical", "SKILL.md")); rErr != nil {
		t.Fatalf("read skill through symlink: %v", rErr)
	}

	// Second install must be completely unchanged.
	second, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    kit.AllTargets(),
	})
	if err != nil {
		t.Fatalf("Install second pass: %v", err)
	}
	for _, act := range second {
		if act.Status != "unchanged" {
			t.Errorf("expected unchanged status on second run for %s, got %s", act.Path, act.Status)
		}
	}

	// Legacy migration cleans up kit-only deprecated files while preserving user prose.
	legacyDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: legacyDir}); err != nil {
		t.Fatalf("seed legacyDir: %v", err)
	}
	rulesWithUser := "<!-- eventsalsa-kit:begin -->\nold rules\n<!-- eventsalsa-kit:end -->\n\n# Keep My Zed Note\n"
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".rules"), []byte(rulesWithUser), 0o600); wErr != nil {
		t.Fatalf("seed legacy .rules: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".agents", "rules"), 0o750); mkErr != nil {
		t.Fatalf("mkdir .agents/rules: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .agents/rules/eventsalsa.md: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".cursor", "rules"), 0o750); mkErr != nil {
		t.Fatalf("mkdir .cursor/rules: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .cursor/rules/eventsalsa.mdc: %v", wErr)
	}
	// Pure-kit legacy CLAUDE.md and managed .claude skill dirs convert/clean safely.
	if wErr := os.WriteFile(filepath.Join(legacyDir, "CLAUDE.md"), []byte("<!-- eventsalsa-kit:begin -->\nold claude\n<!-- eventsalsa-kit:end -->\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy CLAUDE.md: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-choreo"), 0o750); mkErr != nil {
		t.Fatalf("mkdir legacy .claude skill: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-choreo", "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .claude skill: %v", wErr)
	}
	for _, retired := range []string{
		"eventsalsa-consumer",
		"eventsalsa-ddd",
		"eventsalsa-domain",
		"eventsalsa-factory",
		"eventsalsa-go-arch-lint",
		"eventsalsa-package-layout",
		"eventsalsa-postgres",
		"eventsalsa-testcontainers",
	} {
		if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".agents", "skills", retired), 0o750); mkErr != nil {
			t.Fatalf("mkdir retired .agents skill %s: %v", retired, mkErr)
		}
		if wErr := os.WriteFile(filepath.Join(legacyDir, ".agents", "skills", retired, "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
			t.Fatalf("seed retired .agents skill %s: %v", retired, wErr)
		}
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: legacyDir,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("migrate legacyDir: %v", err)
	}
	assertSymlinkTarget(t, filepath.Join(legacyDir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-choreo"), "../../.agents/skills/eventsalsa-choreo")
	gotRules, err := os.ReadFile(filepath.Join(legacyDir, ".rules"))
	if err != nil || strings.Contains(string(gotRules), "eventsalsa-kit:begin") || !strings.Contains(string(gotRules), "# Keep My Zed Note") {
		t.Fatalf("unexpected migrated .rules (%v):\n%s", err, string(gotRules))
	}
	for _, removed := range []string{
		filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"),
		filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-consumer"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-ddd"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-factory"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-go-arch-lint"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-package-layout"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-postgres"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-testcontainers"),
	} {
		if _, statErr := os.Lstat(removed); !os.IsNotExist(statErr) {
			t.Errorf("expected deprecated managed file %s to be removed, err=%v", removed, statErr)
		}
	}

	// Custom non-kit CLAUDE.md must never be silently clobbered.
	customClaudeDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(customClaudeDir, "CLAUDE.md"), []byte("# Custom Team Claude Guide\n"), 0o600); wErr != nil {
		t.Fatalf("seed custom CLAUDE.md: %v", wErr)
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: customClaudeDir,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err == nil {
		t.Fatal("expected error replacing non-kit CLAUDE.md with symlink")
	}
}

func assertSymlinkTarget(t *testing.T, linkPath, wantTarget string) {
	t.Helper()
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("Lstat %s: %v", linkPath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink (mode=%v)", linkPath, info.Mode())
	}
	got, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink %s: %v", linkPath, err)
	}
	if filepath.ToSlash(filepath.Clean(got)) != wantTarget {
		t.Fatalf("symlink %s -> %q, want %q", linkPath, got, wantTarget)
	}
}

func TestAddonsAndParseAddons(t *testing.T) {
	t.Parallel()

	packs, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	wantAddons := []kit.Addon{
		kit.AddonFx,
		kit.AddonGitHubCI,
		kit.AddonMonorepo,
		kit.AddonOpenAPIOgen,
		kit.AddonPRWorkflows,
		kit.AddonProtoBuf,
		kit.AddonStorming,
		kit.AddonUX,
	}
	if len(packs) != len(wantAddons) {
		t.Fatalf("expected %d add-on packs, got %d", len(wantAddons), len(packs))
	}
	for i, p := range packs {
		if p.ID != wantAddons[i] {
			t.Fatalf("addon[%d] = %q, want %q", i, p.ID, wantAddons[i])
		}
		if p.ID == "" || p.Name == "" || p.Summary == "" || p.Description == "" || strings.TrimSpace(p.Content) == "" {
			t.Fatalf("incomplete add-on metadata: %+v", p)
		}
		assertNoBanned(t, "add-on "+string(p.ID), p.Content)
	}

	if none, err := kit.ParseAddons("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParseAddons(none) = (%v, %v), want empty nil", none, err)
	}
	if all, err := kit.ParseAddons("all"); err != nil || len(all) != len(wantAddons) {
		t.Fatalf("ParseAddons(all) = (%v, %v), want %d", all, err, len(wantAddons))
	}
	for _, single := range wantAddons {
		got, err := kit.ParseAddons(string(single))
		if err != nil || len(got) != 1 || got[0] != single {
			t.Fatalf("ParseAddons(%s) = (%v, %v), want [%s]", single, got, err, single)
		}
	}
	parsed, err := kit.ParseAddons("fx, proto-buf, fx")
	if err != nil || len(parsed) != 2 || parsed[0] != kit.AddonFx || parsed[1] != kit.AddonProtoBuf {
		t.Fatalf("ParseAddons dedup/sort = (%v, %v)", parsed, err)
	}
	for _, bad := range []string{"consumer", "encryption", "event-sourcing", "factory", "go-arch-lint", "oracle", "package-layout", "postgres", "spec-workflow", "testcontainers", "watermill", "unknown-pack"} {
		if _, err := kit.ParseAddons(bad); err == nil {
			t.Fatalf("expected error for unknown/promoted add-on %q", bad)
		}
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: t.TempDir(),
		Addons:     []kit.Addon{kit.Addon("watermill")},
	}); err == nil || err.Error() != `kit: unsupported add-on "watermill"` {
		t.Fatalf("Install with promoted watermill addon = %v, want exact default unsupported add-on error", err)
	}
	if _, err := kit.ParseAddons("none,proto-buf"); err == nil {
		t.Fatal("expected error combining none with other add-ons")
	}
}

func TestInstall_AddonsDetectSyncAndSafeRemoval(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    kit.AllTargets(),
		Addons:     []kit.Addon{kit.AddonGitHubCI, kit.AddonProtoBuf},
	})
	if err != nil {
		t.Fatalf("Install with addons: %v", err)
	}

	rawAgents, rErr := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if rErr != nil {
		t.Fatalf("read AGENTS.md: %v", rErr)
	}
	text := string(rawAgents)
	if !strings.Contains(text, "<!-- eventsalsa-kit-addons: github-ci,proto-buf -->") ||
		!strings.Contains(text, "## Active Eventsalsa Skills") ||
		strings.Contains(text, "Optional Eventsalsa Add-On Contexts") ||
		strings.Contains(text, "eventsalsa init") ||
		strings.Contains(text, "workflow guides below") {
		t.Errorf("AGENTS.md unexpected add-on rendering:\n%s", text)
	}
	if strings.Count(text, "eventsalsa-github-ci") != 1 || strings.Count(text, "eventsalsa-proto-buf") != 1 || strings.Count(text, "eventsalsa-watermill") != 1 {
		t.Errorf("AGENTS.md should list each active add-on and baseline watermill skill exactly once:\n%s", text)
	}

	for _, rel := range []string{
		filepath.Join(".agents", "skills", "eventsalsa-github-ci", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-proto-buf", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-watermill", "SKILL.md"),
	} {
		if _, sErr := os.Stat(filepath.Join(dir, rel)); sErr != nil {
			t.Errorf("expected skill %s: %v", rel, sErr)
		}
	}
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-github-ci"), "../../.agents/skills/eventsalsa-github-ci")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-proto-buf"), "../../.agents/skills/eventsalsa-proto-buf")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-watermill"), "../../.agents/skills/eventsalsa-watermill")

	// Plant custom skills in both .agents/skills and .claude/skills and verify preservation.
	customAgentsSkill := filepath.Join(dir, ".agents", "skills", "custom-team-skill", "SKILL.md")
	customClaudeSkill := filepath.Join(dir, ".claude", "skills", "custom-claude-skill", "SKILL.md")
	for _, customPath := range []string{customAgentsSkill, customClaudeSkill} {
		if mkErr := os.MkdirAll(filepath.Dir(customPath), 0o750); mkErr != nil {
			t.Fatalf("mkdir custom skill %s: %v", customPath, mkErr)
		}
		if wErr := os.WriteFile(customPath, []byte("# Team Notes\n"), 0o600); wErr != nil {
			t.Fatalf("write custom skill %s: %v", customPath, wErr)
		}
	}

	detected, err := kit.DetectInstalledAddons(dir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons: %v", err)
	}
	if len(detected) != 2 || detected[0] != kit.AddonGitHubCI || detected[1] != kit.AddonProtoBuf {
		t.Fatalf("DetectInstalledAddons = %v, want [github-ci proto-buf]", detected)
	}

	// Clear add-ons: managed add-on skills and symlinks must be removed while custom skills survive.
	cleared, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    kit.AllTargets(),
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
		t.Fatalf("expected 4 removed managed add-on files/symlinks, got %d (%+v)", removedCount, cleared)
	}
	for _, customPath := range []string{customAgentsSkill, customClaudeSkill} {
		if _, sErr := os.Stat(customPath); sErr != nil {
			t.Fatalf("custom user skill %s should remain untouched: %v", customPath, sErr)
		}
	}
	afterClear, err := kit.DetectInstalledAddons(dir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons after clear: %v", err)
	}
	if len(afterClear) != 0 {
		t.Fatalf("expected zero detected addons after clear, got %v", afterClear)
	}

	// Disabling claude target cleans kit symlinks while preserving custom .claude/skills/ and AGENTS.md.
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    nil,
	}); err != nil {
		t.Fatalf("disable claude target: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(statErr) {
		t.Fatalf("expected CLAUDE.md symlink removed when claude target disabled, err=%v", statErr)
	}
	if _, statErr := os.Stat(customClaudeSkill); statErr != nil {
		t.Fatalf("custom .claude skill must remain untouched when disabling claude target: %v", statErr)
	}

	// Baseline-only install supports DetectInstalledAddons via AGENTS.md marker and .agents/skills/.
	baseDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: baseDir,
		Addons:     []kit.Addon{kit.AddonGitHubCI},
	}); err != nil {
		t.Fatalf("Install baseline with github-ci: %v", err)
	}
	baseAddons, err := kit.DetectInstalledAddons(baseDir)
	if err != nil {
		t.Fatalf("baseline DetectInstalledAddons: %v", err)
	}
	if len(baseAddons) != 1 || baseAddons[0] != kit.AddonGitHubCI {
		t.Fatalf("baseline DetectInstalledAddons = %v, want [github-ci]", baseAddons)
	}

	// Upgrading past retired/promoted add-ons cleans up retired kit-managed files while keeping active add-ons and relocated baseline skills.
	retiredDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: retiredDir,
		Targets:    []kit.Target{kit.TargetClaude},
		Addons:     []kit.Addon{kit.AddonProtoBuf},
	}); err != nil {
		t.Fatalf("seed retiredDir: %v", err)
	}
	rawRetiredAgents, err := os.ReadFile(filepath.Join(retiredDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read retiredDir AGENTS.md: %v", err)
	}
	withRetiredMarker := strings.Replace(
		string(rawRetiredAgents),
		"<!-- eventsalsa-kit-addons: proto-buf -->",
		"<!-- eventsalsa-kit-addons: consumer,encryption,event-sourcing,factory,go-arch-lint,oracle,package-layout,postgres,proto-buf,spec-workflow,testcontainers,watermill -->",
		1,
	)
	if wErr := os.WriteFile(filepath.Join(retiredDir, "AGENTS.md"), []byte(withRetiredMarker), 0o600); wErr != nil {
		t.Fatalf("seed retired marker: %v", wErr)
	}
	retiredNames := []string{
		"eventsalsa-consumer",
		"eventsalsa-ddd",
		"eventsalsa-factory",
		"eventsalsa-go-arch-lint",
		"eventsalsa-package-layout",
		"eventsalsa-postgres",
		"eventsalsa-testcontainers",
	}
	retiredArtifacts := make([]string, 0, len(retiredNames)*2)
	for _, retiredName := range retiredNames {
		retiredSkill := filepath.Join(retiredDir, ".agents", "skills", retiredName, "SKILL.md")
		if mkErr := os.MkdirAll(filepath.Dir(retiredSkill), 0o750); mkErr != nil {
			t.Fatalf("mkdir %s: %v", retiredName, mkErr)
		}
		if wErr := os.WriteFile(retiredSkill, []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
			t.Fatalf("write %s: %v", retiredName, wErr)
		}
		retiredLink := filepath.Join(retiredDir, ".claude", "skills", retiredName)
		if sErr := os.Symlink("../../.agents/skills/"+retiredName, retiredLink); sErr != nil {
			t.Fatalf("symlink %s: %v", retiredName, sErr)
		}
		retiredArtifacts = append(retiredArtifacts, retiredSkill, retiredLink)
	}
	if _, err := kit.DetectInstalledAddons(retiredDir); err == nil || !strings.Contains(err.Error(), "unknown add-on") {
		t.Fatalf("DetectInstalledAddons with legacy + proto-buf + watermill marker err = %v, want unknown add-on error", err)
	}
	if wErr := os.WriteFile(filepath.Join(retiredDir, "AGENTS.md"), rawRetiredAgents, 0o600); wErr != nil {
		t.Fatalf("restore valid retiredDir marker: %v", wErr)
	}
	survived, err := kit.DetectInstalledAddons(retiredDir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons with valid proto-buf marker: %v", err)
	}
	if len(survived) != 1 || survived[0] != kit.AddonProtoBuf {
		t.Fatalf("DetectInstalledAddons with valid proto-buf marker = %v, want [proto-buf]", survived)
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: retiredDir,
		Targets:    kit.DetectInstalledTargets(retiredDir),
		Addons:     survived,
	}); err != nil {
		t.Fatalf("sync past retired addon: %v", err)
	}
	for _, gone := range retiredArtifacts {
		if _, statErr := os.Lstat(gone); !os.IsNotExist(statErr) {
			t.Errorf("expected retired artifact %s removed, err=%v", gone, statErr)
		}
	}
	for _, kept := range []string{
		"eventsalsa-choreo",
		"eventsalsa-configure",
		"eventsalsa-cqrs",
		"eventsalsa-encryption",
		"eventsalsa-event-sourcing",
		"eventsalsa-oracle",
		"eventsalsa-refactoring",
		"eventsalsa-spec-workflow",
		"eventsalsa-watermill",
	} {
		skillFile := filepath.Join(retiredDir, ".agents", "skills", kept, "SKILL.md")
		data, rErr := os.ReadFile(skillFile)
		if rErr != nil || !strings.Contains(string(data), "managed-by: eventsalsa.dev/kit") {
			t.Fatalf("expected active baseline skill %s preserved and updated, err=%v", kept, rErr)
		}
		assertSymlinkTarget(t, filepath.Join(retiredDir, ".claude", "skills", kept), "../../.agents/skills/"+kept)
	}
	syncedRetiredAgents, err := os.ReadFile(filepath.Join(retiredDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read synced retiredDir AGENTS.md: %v", err)
	}
	if !strings.Contains(string(syncedRetiredAgents), "<!-- eventsalsa-kit-addons: proto-buf -->") {
		t.Fatalf("expected legacy marker rewritten to proto-buf only:\n%s", string(syncedRetiredAgents))
	}
	updatedEnc, encErr := os.ReadFile(filepath.Join(retiredDir, ".agents", "skills", "eventsalsa-encryption", "SKILL.md"))
	if encErr != nil || !strings.Contains(string(updatedEnc), "@encrypt(erasable") {
		t.Fatalf("expected eventsalsa-encryption content intact, got err=%v", encErr)
	}
}

func TestPacksParseExpandAndInstall(t *testing.T) {
	t.Parallel()

	installedAddons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	validIDs := make(map[kit.Addon]bool, len(installedAddons))
	for i := range installedAddons {
		validIDs[installedAddons[i].ID] = true
	}

	all := kit.AllPacks()
	if len(all) != 1 {
		t.Fatalf("expected 1 curated pack, got %d", len(all))
	}
	for _, p := range all {
		if p.ID == "" || p.Description == "" || len(p.Addons) == 0 {
			t.Fatalf("incomplete pack definition: %+v", p)
		}
		for _, a := range p.Addons {
			if !validIDs[a] {
				t.Fatalf("pack %s references unregistered add-on %s", p.ID, a)
			}
		}
	}

	// Mutating slices returned by AllPacks / ExpandPacks / MergeAddons must not alias state.
	mutated := kit.AllPacks()
	mutated[0].Addons[0] = kit.Addon("tampered")
	if allNow := kit.AllPacks(); allNow[0].Addons[0] == kit.Addon("tampered") {
		t.Fatal("AllPacks should return fresh slice copies")
	}

	if none, err := kit.ParsePacks("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParsePacks(none) = (%v, %v), want nil", none, err)
	}
	if empty, err := kit.ParsePacks("   "); err != nil || len(empty) != 0 {
		t.Fatalf("ParsePacks(spaces) = (%v, %v), want nil", empty, err)
	}
	for _, bad := range []string{"none,recommended", "ai-factory", "cqrs-postgres", "event-sourcing", "monorepo", "unknown-pack", ",", "recommended,"} {
		if _, err := kit.ParsePacks(bad); err == nil {
			t.Fatalf("expected error on ParsePacks(%q)", bad)
		}
	}
	for _, bad := range []string{",", "proto-buf,"} {
		if _, err := kit.ParseAddons(bad); err == nil {
			t.Fatalf("expected error on ParseAddons(%q)", bad)
		}
	}

	parsed, err := kit.ParsePacks("RECOMMENDED, recommended")
	if err != nil || len(parsed) != 1 || parsed[0] != kit.PackRecommended {
		t.Fatalf("ParsePacks dedup/sort/case = (%v, %v)", parsed, err)
	}

	if emptyExp, err := kit.ExpandPacks(); err != nil || len(emptyExp) != 0 {
		t.Fatalf("ExpandPacks() = (%v, %v), want nil", emptyExp, err)
	}
	aiExp, err := kit.ExpandPacks(kit.PackRecommended)
	if err != nil || len(aiExp) != 2 ||
		aiExp[0] != kit.AddonGitHubCI || aiExp[1] != kit.AddonProtoBuf {
		t.Fatalf("ExpandPacks(recommended) = (%v, %v), want [github-ci proto-buf]", aiExp, err)
	}
	if mergedNil := kit.MergeAddons(nil, nil); mergedNil != nil {
		t.Fatalf("MergeAddons(nil, nil) = %v, want nil", mergedNil)
	}
	merged := kit.MergeAddons([]kit.Addon{kit.AddonProtoBuf}, []kit.Addon{kit.AddonFx, kit.AddonProtoBuf})
	if len(merged) != 2 || merged[0] != kit.AddonFx || merged[1] != kit.AddonProtoBuf {
		t.Fatalf("MergeAddons = %v", merged)
	}

	dir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Packs:      []kit.Pack{kit.PackRecommended},
		Addons:     []kit.Addon{kit.AddonFx},
	}); err != nil {
		t.Fatalf("Install with Packs + Addons: %v", err)
	}

	detected, err := kit.DetectInstalledAddons(dir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons: %v", err)
	}
	want := kit.MergeAddons(aiExp, []kit.Addon{kit.AddonFx})
	if len(detected) != len(want) {
		t.Fatalf("DetectInstalledAddons = %v, want %v", detected, want)
	}
	for i := range want {
		if detected[i] != want[i] {
			t.Fatalf("DetectInstalledAddons[%d] = %s, want %s", i, detected[i], want[i])
		}
	}

	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Packs:      []kit.Pack{kit.Pack("missing")},
	}); err == nil {
		t.Fatal("expected error installing unknown pack")
	}
}

func TestParseTargetsAndDetectInstalledTargets(t *testing.T) {
	t.Parallel()

	emptyParsed, err := kit.ParseTargets("  ")
	if err != nil || len(emptyParsed) != 0 {
		t.Fatalf("ParseTargets(empty) = (%v, %v), want nil", emptyParsed, err)
	}
	noneParsed, err := kit.ParseTargets("none")
	if err != nil || len(noneParsed) != 0 {
		t.Fatalf("ParseTargets(none) = (%v, %v), want nil", noneParsed, err)
	}
	allKeyword, err := kit.ParseTargets("ALL")
	if err != nil || len(allKeyword) != len(kit.AllTargets()) {
		t.Fatalf("ParseTargets(ALL) = (%v, %v), want all targets", allKeyword, err)
	}
	sub, err := kit.ParseTargets("CLAUDE, claude")
	if err != nil || len(sub) != 1 || sub[0] != kit.TargetClaude {
		t.Fatalf("ParseTargets(dedup) = (%v, %v)", sub, err)
	}
	for _, bad := range []string{"zed", "cursor", "antigravity", "agents-md", "claude,zed", "claude,none", "unknown"} {
		if _, err := kit.ParseTargets(bad); err == nil {
			t.Fatalf("expected error parsing target %q", bad)
		}
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: t.TempDir(),
		Targets:    []kit.Target{kit.Target("zed")},
	}); err == nil {
		t.Fatal("expected error installing deprecated target zed")
	}

	emptyDir := t.TempDir()
	if got := kit.DetectInstalledTargets(emptyDir); len(got) != 0 {
		t.Fatalf("DetectInstalledTargets(empty) = %v, want nil", got)
	}

	claudeDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: claudeDir,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("Install claude target: %v", err)
	}
	detected := kit.DetectInstalledTargets(claudeDir)
	if len(detected) != 1 || detected[0] != kit.TargetClaude {
		t.Fatalf("DetectInstalledTargets(claude) = %v, want [claude]", detected)
	}
}

func TestBaselineRules_SingleCommandAggregateTxSafety(t *testing.T) {
	t.Parallel()

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}

	byName := make(map[string]string, len(skills))
	for _, sk := range skills {
		byName[sk.Name] = sk.Content
	}
	for _, name := range []string{"eventsalsa-tactical", "eventsalsa-cqrs", "eventsalsa-boundaries"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing embedded skill %s", name)
		}
	}

	for _, doc := range []struct {
		label string
		body  string
	}{
		{label: "rules", body: rules},
		{label: "eventsalsa-tactical", body: byName["eventsalsa-tactical"]},
		{label: "eventsalsa-cqrs", body: byName["eventsalsa-cqrs"]},
	} {
		lower := strings.ToLower(doc.body)
		if !strings.Contains(lower, "one aggregate") && !strings.Contains(lower, "single aggregate") {
			t.Errorf("%s should specify single-aggregate command isolation", doc.label)
		}
		if !strings.Contains(lower, "polic") {
			t.Errorf("%s should describe domain policy coordination", doc.label)
		}
	}

	boundaries := byName["eventsalsa-boundaries"]
	if !strings.Contains(boundaries, "mayDependOn: [ordering/domain]") {
		t.Error("eventsalsa-boundaries example should declare self-dependency for domain subpackages (e.g., events/v1)")
	}
	if !strings.Contains(boundaries, "mayDependOn: [ordering/infra,") {
		t.Error("eventsalsa-boundaries example should declare self-dependency for infra subpackages (e.g., infra/persistence)")
	}
	for _, want := range []string{"migrations/", "gen.go", "public/errors.go"} {
		if !strings.Contains(boundaries, want) {
			t.Errorf("eventsalsa-boundaries should document %q rule", want)
		}
	}
	if strings.Contains(boundaries, "in: http/**") {
		t.Error("eventsalsa-boundaries must stay layout-neutral without hardcoded root http/**")
	}
	if !strings.Contains(boundaries, "Package != Single File") {
		t.Error("eventsalsa-boundaries must state the generic anti-stacking cohesion rule")
	}
	for _, subpkg := range []string{"persistence/", "cqrs/", "projections/", "reactors/", "subscribers/", "messaging/", "gateways/"} {
		if !strings.Contains(boundaries, subpkg) {
			t.Errorf("eventsalsa-boundaries must define canonical <ctx>/infra/%s subpackage", subpkg)
		}
	}
	if !strings.Contains(boundaries, "`persistence/` never imports `cqrs/`, `reactors/`, `subscribers/`, or `messaging/`") {
		t.Error("eventsalsa-boundaries must document one-way internal infra import hygiene")
	}
}

func TestSpecsBundleConventions(t *testing.T) {
	t.Parallel()

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}

	docs := make(map[string]string, len(skills)+len(addons))
	for _, sk := range skills {
		docs[sk.Name] = sk.Content
	}
	for _, a := range addons {
		docs[string(a.ID)] = a.Content
	}

	for _, name := range []string{"eventsalsa-choreo", "eventsalsa-spec-workflow", "eventsalsa-oracle", "storming"} {
		body, ok := docs[name]
		if !ok {
			t.Fatalf("missing embedded doc %q", name)
		}
		if strings.Contains(strings.ToLower(body), "domain brief") {
			t.Errorf("%s should use living domain.md terminology instead of legacy Domain Brief wording", name)
		}
		if !strings.Contains(body, "domain.md") {
			t.Errorf("%s should reference domain.md", name)
		}
	}

	for _, name := range []string{"eventsalsa-choreo", "eventsalsa-spec-workflow", "eventsalsa-oracle", "eventsalsa-event-sourcing", "eventsalsa-state-based", "eventsalsa-encryption", "eventsalsa-watermill"} {
		if !strings.Contains(docs[name], "infra.md") {
			t.Errorf("%s should reference optional infra.md overrides", name)
		}
	}
	if !strings.Contains(docs["storming"], "@encrypt") || !strings.Contains(docs["storming"], "blind index") || !strings.Contains(docs["storming"], "infra.md") {
		t.Error("storming should document @encrypt tactical sensitivity annotation while keeping blind indexes in infra.md")
	}
	if !strings.Contains(docs["eventsalsa-choreo-trace"], "RecordProjectionUpdate") ||
		!strings.Contains(docs["eventsalsa-choreo-trace"], "ProjectionStep") ||
		!strings.Contains(docs["eventsalsa-choreo-trace"], "WrapInlineProjection") {
		t.Error("eventsalsa-choreo-trace should document both WrapInlineProjection and RecordProjectionUpdate/ProjectionStep")
	}
	if !strings.Contains(docs["eventsalsa-event-sourcing"], "go run eventsalsa.dev/store/cmd/migrate-gen@latest") {
		t.Error("eventsalsa-event-sourcing must instruct module-qualified go run migrate-gen@latest")
	}
	if !strings.Contains(docs["eventsalsa-event-sourcing"], "<bc>.consumer_*") {
		t.Error("eventsalsa-event-sourcing must document per-BC schema-qualified consumer tables")
	}
	if !strings.Contains(docs["eventsalsa-state-based"], "FromStateRepository") {
		t.Error("eventsalsa-state-based must document persistence.FromStateRepository alongside NewAdapter")
	}
	if !strings.Contains(docs["eventsalsa-encryption"], "FieldCodec.Encode") ||
		!strings.Contains(docs["eventsalsa-encryption"], "ErrKeyExists") ||
		!strings.Contains(docs["eventsalsa-encryption"], "ErrKeyDestroyed") ||
		!strings.Contains(docs["eventsalsa-encryption"], "IsDestroyed") ||
		!strings.Contains(docs["eventsalsa-encryption"], "_tombstones") ||
		!strings.Contains(docs["eventsalsa-encryption"], "tombstone") {
		t.Error("eventsalsa-encryption must forbid CreateKey/ErrKeyExists fallback in FieldCodec.Encode and document native erasure tombstones, IsDestroyed, and ErrKeyDestroyed")
	}
	wm := docs["eventsalsa-watermill"]
	if !strings.Contains(wm, "QueryExecModeExec") {
		t.Error("eventsalsa-watermill must preserve pgx.QueryExecModeExec JSON adaptation note")
	}
	if !strings.Contains(wm, "outbox_offsets") || !strings.Contains(wm, "resetDB") {
		t.Error("eventsalsa-watermill must document resetDB truncate lock order for outbox_offsets")
	}
	for _, stale := range []string{
		"#149",
		"#200",
		"ai-factory",
		"RegistrationService",
		"TxFromContext",
		"MustTxMiddleware",
		"NewTxMiddleware",
		"NewQueryTxMiddleware",
		"RequireTx",
		"AdoptTx",
		"TxEventRepository",
		"TxSnapshotAdapter",
		"eventsalsa-ddd",
		"eventsalsa-package-layout",
		"eventsalsa-go-arch-lint",
		"eventsalsa-postgres",
		"eventsalsa-consumer",
		"eventsalsa-testcontainers",
	} {
		for docName, body := range docs {
			if strings.Contains(body, stale) {
				t.Errorf("%s must not contain leaked or retired identifier %q", docName, stale)
			}
		}
	}
	if !strings.Contains(docs["eventsalsa-oracle"], "Spec Closure") || !strings.Contains(docs["eventsalsa-oracle"], "infra.md") {
		t.Error("eventsalsa-oracle must enforce Spec Closure traceability and whole-system infra.md coherence audits")
	}
	if !strings.Contains(strings.ToLower(docs["eventsalsa-spec-workflow"]), "open decision") {
		t.Error("eventsalsa-spec-workflow Gate 1 must explicitly block builder execution while open decisions remain")
	}
	for _, name := range []string{"eventsalsa-spec-workflow", "eventsalsa-oracle", "storming"} {
		if strings.Contains(docs[name], "specs/domain.md") {
			t.Errorf("%s must keep domain.md scoped per bounded context rather than defining root specs/domain.md", name)
		}
	}
	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	docs["rules"] = rules
	if strings.Contains(rules, "optional transaction middleware") || strings.Contains(rules, "read-transaction middleware") {
		t.Error("rules/eventsalsa.md must not reference transaction middleware or read-transaction middleware")
	}
	for _, name := range []string{"eventsalsa-choreo", "eventsalsa-oracle"} {
		lower := strings.ToLower(docs[name])
		if strings.Contains(lower, "transaction middleware") {
			t.Errorf("%s must not reference retired transaction middlewares", name)
		}
	}
	if !strings.Contains(docs["eventsalsa-choreo"], "EVENT001") || !strings.Contains(docs["eventsalsa-choreo"], "EVENT006") {
		t.Error("eventsalsa-choreo should document EVENT001-EVENT006 check-events coverage")
	}
	for _, name := range []string{"rules", "eventsalsa-choreo", "eventsalsa-spec-workflow", "eventsalsa-oracle", "github-ci"} {
		if !strings.Contains(docs[name], "check-specs") {
			t.Errorf("%s should reference eventsalsa check-specs", name)
		}
	}
	if !strings.Contains(docs["storming"], "-level loose") || strings.Contains(docs["storming"], "choreo lint -strict\n") {
		t.Error("storming should guide agents to use -level loose and avoid strict workshop blocking")
	}
	if !strings.Contains(docs["storming"], "event_storming/YYYY-MM-DD-<topic-slug>/") {
		t.Error("storming must document session-scoped event_storming/YYYY-MM-DD-<topic-slug>/ output layout")
	}
	if !strings.Contains(docs["storming"], "eventsalsa-choreo") || !strings.Contains(docs["storming"], "choreo_render") {
		t.Error("storming must document eventsalsa-choreo MCP tooling and choreo_render visualization")
	}
	if strings.Contains(strings.ToLower(docs["storming"]), "handoff") {
		t.Error("storming must not include handoff guidance")
	}
	mono := docs["monorepo"]
	if strings.Contains(mono, "go.work") {
		t.Error("monorepo skill must not enforce go.work")
	}
	if !strings.Contains(mono, "services/backend") || !strings.Contains(mono, "release-please") || !strings.Contains(mono, "Ask the user for Docker") {
		t.Error("monorepo skill must define services/backend layout, release-please hotfix workflow, and Docker prompt guardrail")
	}
	for _, wantPath := range []string{"component/<ctx>/", "delivery/", "bootstrap/", "shared/"} {
		if !strings.Contains(mono, wantPath) {
			t.Errorf("monorepo skill must document services/backend/internal/%s layout", wantPath)
		}
	}
	if !strings.Contains(mono, "never declare an empty `mayDependOn: []`") {
		t.Error("monorepo skill must reflect go-arch-lint v3 rule omitting zero-dep shared kernel from deps:")
	}
	if !strings.Contains(docs["github-ci"], "--release_created") {
		t.Error("github-ci should document path-prefixed release-please outputs for monorepos")
	}
	if !strings.Contains(docs["github-ci"], "--build-tags integration") || !strings.Contains(docs["github-ci"], "../../.git#") {
		t.Error("github-ci should document --build-tags integration and relative ../../.git# buf breaking paths")
	}

	// #252: Zero stale actors.choreo, SPEC005, WithPublicCommands, PublicCommand, public by, or public from references.
	for _, stale := range []string{
		"actors.choreo",
		"SPEC005",
		"WithPublicCommands",
		"PublicCommand",
		"public by",
		"public from",
	} {
		for docName, body := range docs {
			if strings.Contains(body, stale) {
				t.Errorf("%s must not contain stale #252 reference %q", docName, stale)
			}
		}
	}
	for _, want := range []string{"dispatches", "CHOREO002", "CHOREO004", "CHOREO102", "SPEC001", "SPEC004", "infra.md"} {
		if !strings.Contains(docs["eventsalsa-choreo"], want) {
			t.Errorf("eventsalsa-choreo must document %q under context-scoped trigger syntax", want)
		}
	}

	// #251/#275: Iter 6 & 7 skill refinements across choreo-trace, standalone modules, watermill, proto-buf, event-sourcing, cqrs, boundaries, choreo, and oracle.
	choreoTrace := docs["eventsalsa-choreo-trace"]
	if !strings.Contains(choreoTrace, "<bc>.<projection_name>") ||
		!strings.Contains(choreoTrace, "recorded verbatim") ||
		strings.Contains(choreoTrace, "v0.0.9") ||
		strings.Contains(choreoTrace, "automatically prefixed") ||
		strings.Contains(choreoTrace, "~readModel") {
		t.Error("eventsalsa-choreo-trace must document verbatim readModel recording and passing <bc>.<projection_name> explicitly")
	}
	if !strings.Contains(choreoTrace, "OutboxWriter") ||
		!strings.Contains(choreoTrace, "TxBuffer") ||
		!strings.Contains(choreoTrace, "default: return nil") {
		t.Error("eventsalsa-choreo-trace must warn State-Based OutboxWriter + TxBuffer wrappers to handle non-outbox internal events explicitly instead of silent default: return nil drops")
	}
	for _, name := range []string{"eventsalsa-event-sourcing", "eventsalsa-state-based", "eventsalsa-cqrs"} {
		for _, mod := range []string{"eventsalsa.dev/cqrs/persistence", "eventsalsa.dev/cqrs/persistence/postgres"} {
			if !strings.Contains(docs[name], mod) || !strings.Contains(strings.ToLower(docs[name]), "standalone go module") {
				t.Errorf("%s must note standalone Go module path %q", name, mod)
			}
		}
	}
	if !strings.Contains(docs["eventsalsa-choreo-trace"], "eventsalsa.dev/choreo/trace") ||
		!strings.Contains(strings.ToLower(docs["eventsalsa-choreo-trace"]), "standalone go module") {
		t.Error("eventsalsa-choreo-trace must note eventsalsa.dev/choreo/trace is a standalone Go module")
	}
	for _, want := range []string{
		"DefaultPostgreSQLSchema",
		"PostgreSQLQueueSchema",
		"outbox_messages",
		"outbox_offsets",
		"GenerateMessagesTableName",
		"GenerateMessagesOffsetsTableName",
		"GeneratePayloadType",
		"BYTEA",
		`PRIMARY KEY ("transaction_id", "offset")`,
		`PRIMARY KEY ("transaction_id", "offset", "created_at")`,
		"BeforeSubscribingQueries",
		"pg_partman",
		"BuildAAD",
		"ErrKeyDestroyed",
		"components/forwarder",
		"BlockPublishUntilSubscriberAck",
		"AddNoPublisherHandler",
		"func(*message.Message)",
		"cmd/worker",
	} {
		if !strings.Contains(wm, want) {
			t.Errorf("eventsalsa-watermill must document %q", want)
		}
	}
	// Verify router middleware order: PoisonQueueWithFilter -> Retry -> Recoverer -> Decrypt.
	poisonIdx := strings.Index(wm, "PoisonQueueWithFilter")
	retryIdx := strings.Index(wm, "middleware.Retry")
	recoverIdx := strings.Index(wm, "middleware.Recoverer")
	decryptIdx := strings.Index(wm, "`SkipDestroyed` / `Decrypt`")
	if poisonIdx < 0 || retryIdx <= poisonIdx || recoverIdx <= retryIdx || decryptIdx <= recoverIdx {
		t.Errorf("eventsalsa-watermill must order router middlewares PoisonQueueWithFilter -> Retry -> Recoverer -> Decrypt (got %d, %d, %d, %d)", poisonIdx, retryIdx, recoverIdx, decryptIdx)
	}
	if !strings.Contains(docs["eventsalsa-boundaries"], "cmd/worker") {
		t.Error("eventsalsa-boundaries must document cmd/worker entrypoint requirement")
	}
	if !strings.Contains(docs["eventsalsa-oracle"], "PoisonQueueWithFilter") ||
		!strings.Contains(docs["eventsalsa-oracle"], "outbox_messages") ||
		!strings.Contains(docs["eventsalsa-oracle"], "outbox_offsets") ||
		!strings.Contains(docs["eventsalsa-oracle"], `PRIMARY KEY ("transaction_id", "offset", "created_at")`) ||
		!strings.Contains(docs["eventsalsa-oracle"], "cmd/worker") {
		t.Error("eventsalsa-oracle must enforce blocking worker cmd/, DLQ encryption order, and outbox schema/optional partitioning checks")
	}
	for _, want := range []string{
		"contracts/protos",
		"protoregistry",
		"PACKAGE_SAME_GO_PACKAGE",
		`local: ["go", "-C", "<module-dir>", "tool", "protoc-gen-go"]`,
		"-I /usr/include",
	} {
		if !strings.Contains(docs["proto-buf"], want) {
			t.Errorf("proto-buf add-on must document %q", want)
		}
	}

	// #279: Generated event decoding in projections (avoid silent drift and encryption bypass).
	for _, name := range []string{"eventsalsa-oracle", "eventsalsa-event-sourcing", "eventsalsa-cqrs"} {
		body := docs[name]
		for _, want := range []string{"eventmap-gen", "switch ev := decoded.(type)", "event.EventType", "json.Unmarshal(event.Payload"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s must document generated projection decoding guidance %q", name, want)
			}
		}
	}

	// #280: General CQRS boundary rule for driving adapters and public/ contracts.
	for _, name := range []string{"eventsalsa-oracle", "eventsalsa-boundaries"} {
		body := docs[name]
		for _, want := range []string{"command.Bus", "query.Bus", "public/", "choreography tracing"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s must document #280 CQRS boundary principle %q", name, want)
			}
		}
		if strings.Contains(strings.ToLower(body), "kiosk") {
			t.Errorf("%s must not embed benchmark-specific kiosk examples", name)
		}
	}

	// #282: General one cohesive concept per file rule regardless of line count.
	for _, name := range []string{"eventsalsa-oracle", "eventsalsa-boundaries"} {
		body := docs[name]
		for _, want := range []string{"one cohesive concept per file", "regardless of line count"} {
			if !strings.Contains(strings.ToLower(body), want) {
				t.Errorf("%s must document #282 anti-stacking principle %q", name, want)
			}
		}
	}

	// #275 item 5: Avoid sharing <bc>.consumer_* tables across different handler registries.
	if !strings.Contains(docs["eventsalsa-event-sourcing"], "different handler registries") ||
		!strings.Contains(docs["eventsalsa-event-sourcing"], "same registry") {
		t.Error("eventsalsa-event-sourcing must explain why two consumer daemons with different handler registries should not share <bc>.consumer_* tables")
	}

	// Declarative policy when guards vs. unconditional fan-out and distinct domain events.
	choreoSkill := docs["eventsalsa-choreo"]
	for _, want := range []string{
		`on <Event> when "<condition>"`,
		`on contract <ID> via "<ACL>" when "<condition>"`,
		"declarative, human-readable guard labels",
		"unconditional fan-out",
		"atomic under that rule's guard",
		"distinct domain events",
	} {
		if !strings.Contains(choreoSkill, want) {
			t.Errorf("eventsalsa-choreo must document policy when guard guidance %q", want)
		}
	}
	if strings.Contains(choreoSkill, "has no `if` condition") {
		t.Error("eventsalsa-choreo must not claim policies lack conditional guards")
	}

	// #291 live-PG findings folded into eventsalsa-watermill.
	if !strings.Contains(wm, "msg.Copy()") || !strings.Contains(wm, "handler.AddMiddleware") {
		t.Error("eventsalsa-watermill must document msg.Copy() before decrypt mutation and per-handler middleware alongside forwarder")
	}

	// #328: Forwarder scoping for global router middleware, context cancellation retry exemption, and metadata-only DLQ payloads.
	for _, want := range []string{
		"router.AddMiddleware",
		"forwarder.Forwarder",
		"silently dropping",
		"own `Router`",
		"context.Canceled",
		"context.DeadlineExceeded",
		"failure.IsPermanent",
		"command.IsRejected",
		"metadata-only",
	} {
		if !strings.Contains(wm, want) {
			t.Errorf("eventsalsa-watermill must document %q for #328", want)
		}
	}

	// #281: Document direct single InTx/LoadTx/AppendTx for lifecycle handlers over generic hook wrappers.
	for _, name := range []string{"eventsalsa-encryption", "eventsalsa-event-sourcing"} {
		if !strings.Contains(docs[name], "InTx") || !strings.Contains(docs[name], "LoadTx") || !strings.Contains(docs[name], "AppendTx") || strings.Contains(docs[name], "ShouldSave") {
			t.Errorf("%s must document direct InTx/LoadTx/AppendTx guidance (without ShouldSave) for #281", name)
		}
	}

	// #206: Encryption-in-transit guidance across eventsalsa-encryption and eventsalsa-watermill.
	enc := docs["eventsalsa-encryption"]
	for _, want := range []string{
		"SealedPayload",
		"envelope.Seal",
		"envelope.Open",
		"CHOREO105",
		"Omit `nonce`",
		"Omit `aad`",
		"MetaEncryption: none",
		"Scoped rotatable KEK pool",
	} {
		if !strings.Contains(enc, want) {
			t.Errorf("eventsalsa-encryption must document %q for #206", want)
		}
	}
	if !strings.Contains(wm, "SealedPayload") || !strings.Contains(wm, "MetaEncryption: none") || !strings.Contains(wm, "envelope.Seal") {
		t.Error("eventsalsa-watermill must distinguish whole-payload MetaEncryption: transit from Proto SealedPayload (MetaEncryption: none) for #206")
	}

	// Iteration 8 skill polish (architectural phrasing + context lifetime note).
	if !strings.Contains(enc, "Fail-closed receiver verification") || !strings.Contains(enc, "transient KMS") {
		t.Error("eventsalsa-encryption must document fail-closed receiver verification and transient vs permanent retry classification")
	}
	if !strings.Contains(wm, "context.WithoutCancel") {
		t.Error("eventsalsa-watermill must document detaching short-lived Reactor/watermill-sql contexts with context.WithoutCancel")
	}
	if !strings.Contains(docs["eventsalsa-choreo-trace"], "trace-only dummy projections") {
		t.Error("eventsalsa-choreo-trace must instruct wiring trace adapters strictly around real production handlers and projections")
	}
	if !strings.Contains(docs["eventsalsa-choreo"], "projection's `on` clause") {
		t.Error("eventsalsa-choreo must note that projection on clauses have no if condition")
	}
	addonPacks, addonErr := kit.Addons()
	if addonErr != nil {
		t.Fatalf("Addons: %v", addonErr)
	}
	var ogenDoc string
	for _, a := range addonPacks {
		if a.ID == kit.AddonOpenAPIOgen {
			ogenDoc = a.Content
		}
	}
	for _, want := range []string{"organize handlers by resource", "fail-closed", "SecurityError", "`default` error response"} {
		if !strings.Contains(ogenDoc, want) {
			t.Errorf("openapi-ogen add-on must document %q", want)
		}
	}

	// #237 & #302: Document native eventmap-gen -upcast and trace.WithPolicy.
	if !strings.Contains(docs["eventsalsa-event-sourcing"], "-upcast") || !strings.Contains(docs["eventsalsa-event-sourcing"], "NewDecoder") || !strings.Contains(docs["eventsalsa-event-sourcing"], "NewCodec[D](custom, upcasters)") {
		t.Error("eventsalsa-event-sourcing must document eventmap-gen -upcast, NewDecoder, and NewCodec[D](custom, upcasters)")
	}
	if !strings.Contains(enc, "-upcast") || !strings.Contains(enc, "NewCodec[D](custom, upcasters)") {
		t.Error("eventsalsa-encryption must document decrypt-before-upcast with -upcast and NewCodec[D](custom, upcasters)")
	}
	if !strings.Contains(docs["eventsalsa-choreo-trace"], "trace.WithPolicy") || !strings.Contains(docs["eventsalsa-choreo-trace"], "trace.WrapTxReactor") {
		t.Error("eventsalsa-choreo-trace must document WrapTxReactor and trace.WithPolicy on ForMessageMetadata")
	}

	// #311 PR 1: Enforce MCP choreo_render over CLI fallback in storming and choreo skills.
	var stormingDoc string
	for _, a := range addonPacks {
		if a.ID == kit.AddonStorming {
			stormingDoc = a.Content
		}
	}
	for _, want := range []string{"ui://choreo/viewer", "always call MCP `choreo_render`", "inline `files: [{path, content}]`", "offline file export"} {
		if !strings.Contains(stormingDoc, want) {
			t.Errorf("storming add-on must document %q for #311", want)
		}
	}
	if !strings.Contains(docs["eventsalsa-choreo"], "ui://choreo/viewer") || !strings.Contains(docs["eventsalsa-choreo"], "prefer MCP `choreo_render`") {
		t.Error("eventsalsa-choreo must note preferring MCP choreo_render (ui://choreo/viewer) over CLI choreo render")
	}

	// Refactoring skill: boy-scout + bloat triggers, stacking smells, subpackage placement, and cross-references.
	refDoc := docs["eventsalsa-refactoring"]
	for _, want := range []string{
		"Boy-scout rule on touched files",
		"Bloat / cohesion backstop",
		"What to Leave Alone",
		"errors.go",
		"register.go",
		"order_handlers.go",
		"invoice_queries.go",
		"infra/reactors/",
		"infra/subscribers/",
		"infra/messaging/",
		"infra/persistence/",
		"infra/projections/",
		"infra/reactors/",
		"infra/subscribers/",
		"infra/cqrs/",
		"infra/gateways/",
		"delivery/",
		"one-way foundation",
		"go test -race -count=1 ./...",
		"go-arch-lint check",
	} {
		if !strings.Contains(refDoc, want) {
			t.Errorf("eventsalsa-refactoring must document %q", want)
		}
	}
	for _, anecdote := range []string{"clinic-queue", "library-loans", "Iteration 9"} {
		if strings.Contains(refDoc, anecdote) {
			t.Errorf("eventsalsa-refactoring must not include benchmark anecdote %q", anecdote)
		}
	}
	if strings.Contains(docs["eventsalsa-boundaries"], "group by behavioral unit or capability instead") {
		t.Error("eventsalsa-boundaries must not contain contradicting 'group by behavioral unit or capability instead' wording")
	}
	for _, name := range []string{"eventsalsa-boundaries", "eventsalsa-oracle"} {
		if !strings.Contains(docs[name], "eventsalsa-refactoring") {
			t.Errorf("%s must cross-reference eventsalsa-refactoring", name)
		}
	}
	if !strings.Contains(docs["eventsalsa-oracle"], "touched files in the diff") {
		t.Error("eventsalsa-oracle must instruct auditing touched files in the diff against eventsalsa-refactoring")
	}

	// #331: Redacted/PII-free projection codecs, write-vs-erasure serialization, and durable poison for ErrKeyNotFound.
	for _, want := range []string{
		"redacted/PII-free codec",
		"unrelated read-model rebuilds",
		"SELECT ... FOR UPDATE",
		"concurrent writes and follow-ups",
		"unrecoverable key misses",
		"durable storage with replay capability",
		"in-memory channels",
	} {
		if !strings.Contains(enc, want) {
			t.Errorf("eventsalsa-encryption must document %q for #331", want)
		}
	}
	for _, anecdote := range []string{"clinic-queue", "RecordConsultation", "EraseConsultationPatient", "Iteration 9"} {
		if strings.Contains(enc, anecdote) || strings.Contains(wm, anecdote) {
			t.Errorf("encryption/watermill skills must not include benchmark anecdote %q", anecdote)
		}
	}
	if !strings.Contains(wm, "durable `eventsalsa.poison` sink with replay capability") ||
		!strings.Contains(wm, "unrecoverable `encryption.ErrKeyNotFound`") {
		t.Error("eventsalsa-watermill must document durable poison sink with replay capability and unrecoverable ErrKeyNotFound retry classification for #331")
	}

	// #334: Incremental Phase B builder checkpoints in eventsalsa-spec-workflow.
	specWorkflow := docs["eventsalsa-spec-workflow"]
	for _, want := range []string{
		"Incremental Checkpoints",
		"Contracts + Domain + `spectest`",
		"Persistence + Migrations + Codegen",
		"CQRS + Messaging + Delivery + `bootstrap` + Integration Tests + `choreo verify/diff`",
		"while context is fresh",
		"accumulating errors",
		"eventsalsa check-events",
		"choreo verify",
		"Gate 2",
	} {
		if !strings.Contains(specWorkflow, want) {
			t.Errorf("eventsalsa-spec-workflow must document %q for #334", want)
		}
	}
	for _, anecdote := range []string{"clinic-queue", "library-loans", "treasury-ledger", "Iteration 9", "Wave 1", "Wave 2", "190", "233"} {
		if strings.Contains(specWorkflow, anecdote) {
			t.Errorf("eventsalsa-spec-workflow must not include benchmark anecdote or turn count %q", anecdote)
		}
	}

	// EVENT006 applies deterministically only to contexts using eventmap-gen; eventmap-gen targets Go 1.27 stdlib "uuid" (uuid.Nil()).
	stateBased := docs["eventsalsa-state-based"]
	for _, want := range []string{
		"EVENT006",
		"repository field layer",
		"event_mapping.gen.go",
		"eventsalsa.dev/store",
	} {
		if !strings.Contains(stateBased, want) {
			t.Errorf("eventsalsa-state-based must document %q for #332", want)
		}
	}
	for _, want := range []string{
		"EVENT006",
		"repository field layer",
		"event_mapping.gen.go",
		"Go 1.27 stdlib `\"uuid\"`",
		"`uuid.Nil()`",
		"`github.com/google/uuid`",
		"post-processors",
	} {
		if !strings.Contains(enc, want) {
			t.Errorf("eventsalsa-encryption must document %q for #332", want)
		}
	}
	for _, name := range []string{"eventsalsa-choreo", "eventsalsa-state-based", "eventsalsa-encryption"} {
		if strings.Contains(docs[name], "-skip-encryption-parity") {
			t.Errorf("%s must not reference removed -skip-encryption-parity flag (#736)", name)
		}
	}
	if !strings.Contains(choreoSkill, "two-step diff gate `choreo diff -base <base> -head <head> -json-out <diff.json>`") ||
		!strings.Contains(choreoSkill, "does **not** accept `-base` or `-head`") {
		t.Error("eventsalsa-choreo must clarify two-step choreo diff -> choreo check -diff usage (#335)")
	}
	for _, anecdote := range []string{"library-loans", "eventmapgenfix", "Iteration 9"} {
		if strings.Contains(stateBased, anecdote) || strings.Contains(enc, anecdote) || strings.Contains(choreoSkill, anecdote) {
			t.Errorf("skills must not include benchmark anecdote %q", anecdote)
		}
	}

	// Single-aggregate write boundary across tactical DDD, CQRS, and Oracle skills.
	for _, tc := range []struct {
		name string
		want string
	}{
		{"eventsalsa-tactical", "second aggregate's table/stream"},
		{"eventsalsa-cqrs", "bypasses that aggregate's `Decider`, OCC, and choreography tracing"},
		{"eventsalsa-oracle", "Single-aggregate write boundary (blocking):"},
	} {
		if !strings.Contains(docs[tc.name], tc.want) {
			t.Errorf("%s must document single-aggregate write boundary (%q)", tc.name, tc.want)
		}
	}
	for _, anecdote := range []string{"EnsureCopyOnLoan", "library-loans", "ReturnLoan"} {
		for _, name := range []string{"eventsalsa-tactical", "eventsalsa-cqrs", "eventsalsa-oracle"} {
			if strings.Contains(docs[name], anecdote) {
				t.Errorf("%s must not contain benchmark anecdote %q", name, anecdote)
			}
		}
	}

	// #336: go.mod tool pinning examples for buf/protoc-gen-go/eventmap-gen/migrate-gen and gosec G304/G306 note.
	protoDoc := docs["proto-buf"]
	for _, want := range []string{
		"tool (",
		"github.com/bufbuild/buf/cmd/buf",
		"google.golang.org/protobuf/cmd/protoc-gen-go",
		"//go:generate go tool buf generate",
		"eventsalsa init",
	} {
		if !strings.Contains(protoDoc, want) {
			t.Errorf("proto-buf add-on must document %q for #336", want)
		}
	}
	esDoc := docs["eventsalsa-event-sourcing"]
	for _, want := range []string{
		"tool (",
		"eventsalsa.dev/store/cmd/eventmap-gen",
		"eventsalsa.dev/store/cmd/migrate-gen",
		"go tool eventsalsa.dev/store/cmd/migrate-gen",
		"//go:generate go tool eventmap-gen",
	} {
		if !strings.Contains(esDoc, want) {
			t.Errorf("eventsalsa-event-sourcing must document %q for #336", want)
		}
	}
	ciDoc := docs["github-ci"]
	for _, want := range []string{
		"// #nosec G304 --",
		"// #nosec G306 --",
		"eventsalsa init",
		".github/workflows/ci.yml",
		"buf",
	} {
		if !strings.Contains(ciDoc, want) {
			t.Errorf("github-ci add-on must document %q for #336", want)
		}
	}
	for _, anecdote := range []string{"treasury-ledger", "library-loans", "Iteration 9"} {
		if strings.Contains(protoDoc, anecdote) || strings.Contains(esDoc, anecdote) || strings.Contains(ciDoc, anecdote) {
			t.Errorf("skills must not include benchmark anecdote %q", anecdote)
		}
	}

	// #346: Re-entrant eventsalsa-configure skill for Day-0 setup, Day-2 add-on bootstrapping, and mini-Oracle skeleton gate.
	configureDoc := docs["eventsalsa-configure"]
	for _, want := range []string{
		"Re-entrant, idempotent",
		"Re-invoke it",
		"Day-0 (greenfield)",
		"Day-2 (delta / add-on bootstrap)",
		"<!-- eventsalsa-kit-addons: ... -->",
		"Project Profile",
		"specs/infra.md",
		"single source of truth",
		"mini-Oracle",
		"go-arch-lint check",
		"buf lint",
		"eventsalsa check-specs",
		"eventsalsa-spec-workflow",
		"eventsalsa init -addons <new>",
		"Spawn a project-local skill sparingly",
		"distinct PostgreSQL schemas per bounded context (recommended)",
		"Docker Compose",
		"`contracts/`",
		"OpenTelemetry",
		"MCP",
	} {
		if !strings.Contains(configureDoc, want) {
			t.Errorf("eventsalsa-configure must document %q for #346", want)
		}
	}
	for _, addon := range []string{"proto-buf", "openapi-ogen", "github-ci", "fx", "monorepo", "pr-workflows", "storming", "ux"} {
		if !strings.Contains(configureDoc, "`"+addon+"`") {
			t.Errorf("eventsalsa-configure add-on delta checklist must cover %q", addon)
		}
	}
	if !strings.Contains(specWorkflow, "eventsalsa-configure") {
		t.Error("eventsalsa-spec-workflow must reference eventsalsa-configure for Day-0/Day-2 setup")
	}

	// #352: Standalone ux add-on documenting optional DESIGN.md + ux.md under specs/_ux/ without touching eventsalsa-choreo.
	var uxDoc string
	for _, a := range addonPacks {
		if a.ID == kit.AddonUX {
			uxDoc = a.Content
		}
	}
	for _, want := range []string{
		"DESIGN.md",
		"ux.md",
		"specs/_ux/",
		"clients/<client>/",
		"Google Stitch",
		"eventual-consistency",
		"reserved pass-through",
	} {
		if !strings.Contains(uxDoc, want) {
			t.Errorf("ux add-on must document %q for #352", want)
		}
	}
	if strings.Contains(choreoSkill, "DESIGN.md") || strings.Contains(choreoSkill, "_ux") {
		t.Error("eventsalsa-choreo must stay unrelated to DESIGN.md / specs/_ux/")
	}
}

func TestChoreoScenarioSyntaxGuardrails(t *testing.T) {
	t.Parallel()

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}

	docs := make(map[string]string, len(skills)+len(addons))
	for _, sk := range skills {
		docs[sk.Name] = sk.Content
	}
	for _, a := range addons {
		docs[string(a.ID)] = a.Content
	}

	for _, name := range []string{"eventsalsa-choreo", "storming"} {
		body, ok := docs[name]
		if !ok {
			t.Fatalf("missing embedded doc %q", name)
		}
		for _, want := range []string{
			"step <ctx>.<Cmd>",
			"by <Actor>",
			"from <External>",
			"multi-emit",
			"-> Ev1[, Ev2]",
			`when "<label>"`,
			"unguarded rules always run",
			"-> rejected",
			"-> noop",
			"<ctx>.<External> -> rejected",
			"<ctx>.<Policy> -> rejected",
			"OutcomeRejected",
			"compensating siblings",
			"Empty bodies, duplicate rules, unused rules, and unrequested branches fail loudly",
			"distinct dashed path per uncovered declared actor and per uncovered declared external system",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s must document minimal step scenario rule %q", name, want)
			}
		}
	}

	// Ensure no stale scenario directives or historical phrasing appear in choreo-related skills.
	checkedDocs := []string{
		"eventsalsa-choreo",
		"storming",
		"eventsalsa-choreo-trace",
		"eventsalsa-oracle",
		"eventsalsa-spec-workflow",
		"eventsalsa-tactical",
	}
	staleDirectives := []string{
		"reaches",
		"-> succeeded",
		"flow <ctx>.",
		"flow booking.",
		"flow ordering.",
		"flow payments.",
	}
	bannedHistory := []string{
		"no longer",
		"previously",
		"removed reaches",
		"deprecated reaches",
		"used to",
		"formerly",
		"legacy flow",
	}
	for _, name := range checkedDocs {
		body, ok := docs[name]
		if !ok {
			t.Fatalf("missing embedded doc %q", name)
		}
		for _, stale := range staleDirectives {
			if strings.Contains(body, stale) {
				t.Errorf("%s must not contain stale scenario directive %q", name, stale)
			}
		}
		lower := strings.ToLower(body)
		for _, phrase := range bannedHistory {
			if strings.Contains(lower, phrase) {
				t.Errorf("%s must describe final state only without historical phrase %q", name, phrase)
			}
		}
	}
}

func TestInstall_RejectsSymlinkEscapes(t *testing.T) {
	t.Parallel()

	const sentinel = "outside-victim-sentinel\n"

	t.Run("symlinked AGENTS.md file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "victim.md")
		if err := os.WriteFile(victim, []byte(sentinel), 0o600); err != nil {
			t.Fatalf("seed victim: %v", err)
		}
		proj := t.TempDir()
		if err := os.Symlink(victim, filepath.Join(proj, "AGENTS.md")); err != nil {
			t.Fatalf("symlink AGENTS.md: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, DryRun: true}); err == nil {
			t.Fatal("expected dry-run Install to reject symlinked AGENTS.md")
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj}); err == nil {
			t.Fatal("expected Install to reject symlinked AGENTS.md")
		}
		assertFileContent(t, victim, sentinel)
		if _, err := os.Lstat(filepath.Join(proj, ".agents")); !os.IsNotExist(err) {
			t.Fatalf("expected .agents untouched when AGENTS.md is symlinked, err=%v", err)
		}
	})

	t.Run("dangling symlinked AGENTS.md file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "created-outside.md")
		proj := t.TempDir()
		if err := os.Symlink(victim, filepath.Join(proj, "AGENTS.md")); err != nil {
			t.Fatalf("symlink dangling AGENTS.md: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj}); err == nil {
			t.Fatal("expected Install to reject dangling symlinked AGENTS.md")
		}
		if _, err := os.Lstat(victim); !os.IsNotExist(err) {
			t.Fatalf("expected outside target not created, err=%v", err)
		}
	})

	t.Run("symlinked skill SKILL.md file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "victim-skill.md")
		if err := os.WriteFile(victim, []byte(sentinel), 0o600); err != nil {
			t.Fatalf("seed victim skill: %v", err)
		}
		proj := t.TempDir()
		skillDir := filepath.Join(proj, ".agents", "skills", "eventsalsa-tactical")
		if err := os.MkdirAll(skillDir, 0o750); err != nil {
			t.Fatalf("mkdir skill dir: %v", err)
		}
		if err := os.Symlink(victim, filepath.Join(skillDir, "SKILL.md")); err != nil {
			t.Fatalf("symlink SKILL.md: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, DryRun: true}); err == nil {
			t.Fatal("expected dry-run Install to reject symlinked SKILL.md")
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj}); err == nil {
			t.Fatal("expected Install to reject symlinked SKILL.md")
		}
		assertFileContent(t, victim, sentinel)
		if _, err := os.Lstat(filepath.Join(proj, "AGENTS.md")); !os.IsNotExist(err) {
			t.Fatalf("expected AGENTS.md untouched when SKILL.md is symlinked, err=%v", err)
		}
	})

	for _, tc := range []struct {
		name    string
		relDir  string
		targets []kit.Target
	}{
		{name: "symlinked .agents dir", relDir: ".agents"},
		{name: "symlinked .agents/skills dir", relDir: filepath.Join(".agents", "skills")},
		{name: "symlinked .agents/skills/eventsalsa-tactical dir", relDir: filepath.Join(".agents", "skills", "eventsalsa-tactical")},
		{name: "symlinked .agents/rules dir", relDir: filepath.Join(".agents", "rules")},
		{name: "symlinked .claude dir", relDir: ".claude", targets: []kit.Target{kit.TargetClaude}},
		{name: "symlinked .claude/skills dir on enable", relDir: filepath.Join(".claude", "skills"), targets: []kit.Target{kit.TargetClaude}},
		{name: "symlinked .claude/skills dir on disable", relDir: filepath.Join(".claude", "skills"), targets: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			outside := t.TempDir()
			outsideSkill := filepath.Join(outside, "eventsalsa-tactical")
			if err := os.MkdirAll(outsideSkill, 0o750); err != nil {
				t.Fatalf("mkdir outside skill: %v", err)
			}
			outsideVictim := filepath.Join(outsideSkill, "SKILL.md")
			if err := os.WriteFile(outsideVictim, []byte("<!-- managed-by: eventsalsa.dev/kit -->\n"+sentinel), 0o600); err != nil {
				t.Fatalf("seed outside file: %v", err)
			}

			proj := t.TempDir()
			linkPath := filepath.Join(proj, tc.relDir)
			if err := os.MkdirAll(filepath.Dir(linkPath), 0o750); err != nil {
				t.Fatalf("mkdir link parent: %v", err)
			}
			if err := os.Symlink(outside, linkPath); err != nil {
				t.Fatalf("symlink %s: %v", tc.relDir, err)
			}
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, Targets: tc.targets, DryRun: true}); err == nil {
				t.Fatalf("expected dry-run Install to reject %s", tc.name)
			}
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, Targets: tc.targets}); err == nil {
				t.Fatalf("expected Install to reject %s", tc.name)
			}
			assertFileContent(t, outsideVictim, "<!-- managed-by: eventsalsa.dev/kit -->\n"+sentinel)
			if _, err := os.Lstat(filepath.Join(proj, "AGENTS.md")); !os.IsNotExist(err) {
				t.Fatalf("expected AGENTS.md untouched on %s, err=%v", tc.name, err)
			}
			if _, err := os.Lstat(filepath.Join(proj, "CLAUDE.md")); !os.IsNotExist(err) {
				t.Fatalf("expected CLAUDE.md untouched on %s, err=%v", tc.name, err)
			}
		})
	}

	t.Run("normal TargetClaude symlinks continue to work", func(t *testing.T) {
		t.Parallel()
		proj := t.TempDir()
		if _, err := kit.Install(kit.InstallOptions{
			ProjectDir: proj,
			Targets:    []kit.Target{kit.TargetClaude},
		}); err != nil {
			t.Fatalf("Install TargetClaude: %v", err)
		}
		assertSymlinkTarget(t, filepath.Join(proj, "CLAUDE.md"), "AGENTS.md")
		assertSymlinkTarget(t, filepath.Join(proj, ".claude", "skills", "eventsalsa-tactical"), "../../.agents/skills/eventsalsa-tactical")
		second, err := kit.Install(kit.InstallOptions{
			ProjectDir: proj,
			Targets:    []kit.Target{kit.TargetClaude},
		})
		if err != nil {
			t.Fatalf("re-Install TargetClaude: %v", err)
		}
		for _, act := range second {
			if act.Status != "unchanged" {
				t.Errorf("expected unchanged for %s, got %s", act.Path, act.Status)
			}
		}
	})
}

func TestInstall_ValidatesSymlinksBeforeWrites(t *testing.T) {
	t.Parallel()

	const (
		customClaude = "# Custom Team Claude Guide\n"
		customAgents = "# Existing Team Agents Notes\n"
		sentinel     = "outside-target-sentinel\n"
	)

	cases := []struct {
		name             string
		seedExistingArgs bool
		setup            func(t *testing.T, proj, outside string) (verify func(t *testing.T))
	}{
		{
			name: "custom CLAUDE.md leaves AGENTS.md and .agents absent",
			setup: func(t *testing.T, proj, _ string) func(t *testing.T) {
				t.Helper()
				claudePath := filepath.Join(proj, "CLAUDE.md")
				if err := os.WriteFile(claudePath, []byte(customClaude), 0o600); err != nil {
					t.Fatalf("seed CLAUDE.md: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, claudePath, customClaude)
				}
			},
		},
		{
			name:             "custom CLAUDE.md leaves pre-existing AGENTS.md unmodified",
			seedExistingArgs: true,
			setup: func(t *testing.T, proj, _ string) func(t *testing.T) {
				t.Helper()
				claudePath := filepath.Join(proj, "CLAUDE.md")
				if err := os.WriteFile(claudePath, []byte(customClaude), 0o600); err != nil {
					t.Fatalf("seed CLAUDE.md: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, claudePath, customClaude)
				}
			},
		},
		{
			name: "CLAUDE.md symlink to wrong target",
			setup: func(t *testing.T, proj, _ string) func(t *testing.T) {
				t.Helper()
				claudePath := filepath.Join(proj, "CLAUDE.md")
				if err := os.Symlink("OTHER.md", claudePath); err != nil {
					t.Fatalf("symlink CLAUDE.md: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertSymlinkTarget(t, claudePath, "OTHER.md")
				}
			},
		},
		{
			name: "CLAUDE.md symlink escaping project root",
			setup: func(t *testing.T, proj, outside string) func(t *testing.T) {
				t.Helper()
				victim := filepath.Join(outside, "victim.md")
				if err := os.WriteFile(victim, []byte(sentinel), 0o600); err != nil {
					t.Fatalf("seed victim: %v", err)
				}
				claudePath := filepath.Join(proj, "CLAUDE.md")
				if err := os.Symlink(victim, claudePath); err != nil {
					t.Fatalf("symlink CLAUDE.md: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, victim, sentinel)
					assertSymlinkTarget(t, claudePath, filepath.ToSlash(filepath.Clean(victim)))
				}
			},
		},
		{
			name: "custom regular file at .claude/skills/eventsalsa-tactical",
			setup: func(t *testing.T, proj, _ string) func(t *testing.T) {
				t.Helper()
				skillPath := filepath.Join(proj, ".claude", "skills", "eventsalsa-tactical")
				if err := os.MkdirAll(filepath.Dir(skillPath), 0o750); err != nil {
					t.Fatalf("mkdir .claude/skills: %v", err)
				}
				if err := os.WriteFile(skillPath, []byte(sentinel), 0o600); err != nil {
					t.Fatalf("seed skill file: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, skillPath, sentinel)
					if _, err := os.Lstat(filepath.Join(proj, "CLAUDE.md")); !os.IsNotExist(err) {
						t.Fatalf("expected CLAUDE.md untouched, err=%v", err)
					}
				}
			},
		},
		{
			name: "non-kit directory at .claude/skills/eventsalsa-tactical",
			setup: func(t *testing.T, proj, _ string) func(t *testing.T) {
				t.Helper()
				skillFile := filepath.Join(proj, ".claude", "skills", "eventsalsa-tactical", "SKILL.md")
				if err := os.MkdirAll(filepath.Dir(skillFile), 0o750); err != nil {
					t.Fatalf("mkdir skill dir: %v", err)
				}
				if err := os.WriteFile(skillFile, []byte("# Custom skill\n"), 0o600); err != nil {
					t.Fatalf("seed custom SKILL.md: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, skillFile, "# Custom skill\n")
					if _, err := os.Lstat(filepath.Join(proj, "CLAUDE.md")); !os.IsNotExist(err) {
						t.Fatalf("expected CLAUDE.md untouched, err=%v", err)
					}
				}
			},
		},
		{
			name: "escaping symlink at .claude/skills/eventsalsa-tactical",
			setup: func(t *testing.T, proj, outside string) func(t *testing.T) {
				t.Helper()
				outsideSkill := filepath.Join(outside, "skill")
				if err := os.MkdirAll(outsideSkill, 0o750); err != nil {
					t.Fatalf("mkdir outside skill: %v", err)
				}
				victim := filepath.Join(outsideSkill, "SKILL.md")
				if err := os.WriteFile(victim, []byte(sentinel), 0o600); err != nil {
					t.Fatalf("seed victim SKILL.md: %v", err)
				}
				skillLink := filepath.Join(proj, ".claude", "skills", "eventsalsa-tactical")
				if err := os.MkdirAll(filepath.Dir(skillLink), 0o750); err != nil {
					t.Fatalf("mkdir .claude/skills: %v", err)
				}
				if err := os.Symlink(outsideSkill, skillLink); err != nil {
					t.Fatalf("symlink skill dir: %v", err)
				}
				return func(t *testing.T) {
					t.Helper()
					assertFileContent(t, victim, sentinel)
					assertSymlinkTarget(t, skillLink, filepath.ToSlash(filepath.Clean(outsideSkill)))
					if _, err := os.Lstat(filepath.Join(proj, "CLAUDE.md")); !os.IsNotExist(err) {
						t.Fatalf("expected CLAUDE.md untouched, err=%v", err)
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			proj := t.TempDir()
			outside := t.TempDir()
			agentsPath := filepath.Join(proj, "AGENTS.md")
			if tc.seedExistingArgs {
				if err := os.WriteFile(agentsPath, []byte(customAgents), 0o600); err != nil {
					t.Fatalf("seed AGENTS.md: %v", err)
				}
			}
			verify := tc.setup(t, proj, outside)

			opts := kit.InstallOptions{
				ProjectDir: proj,
				Targets:    []kit.Target{kit.TargetClaude},
			}
			dryOpts := opts
			dryOpts.DryRun = true
			if _, err := kit.Install(dryOpts); err == nil {
				t.Fatal("expected dry-run Install to fail on conflicting symlink target")
			}
			if _, err := kit.Install(opts); err == nil {
				t.Fatal("expected Install to fail on conflicting symlink target")
			}

			verify(t)
			if tc.seedExistingArgs {
				assertFileContent(t, agentsPath, customAgents)
			} else if _, err := os.Lstat(agentsPath); !os.IsNotExist(err) {
				t.Fatalf("expected AGENTS.md absent after rejected Install, err=%v", err)
			}
			if _, err := os.Lstat(filepath.Join(proj, ".agents")); !os.IsNotExist(err) {
				t.Fatalf("expected .agents absent after rejected Install, err=%v", err)
			}
		})
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s content = %q, want %q", path, string(got), want)
	}
}

func TestExternalSystemsGuardrails(t *testing.T) {
	t.Parallel()

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}

	docs := make(map[string]string, 1+len(skills)+len(addons))
	docs["rules"] = rules
	for _, sk := range skills {
		docs[sk.Name] = sk.Content
	}
	for _, a := range addons {
		docs[string(a.ID)] = a.Content
	}

	for _, removed := range []string{
		"ExternalWebhookMiddleware",
		"RunExternalWebhook",
		"WithWebhookMatcher",
		"WithWebhookResolver",
		"WithExternalExtractor",
		"WithHTTPOutcomeClassifier",
		"WrapHTTPClient",
		"WrapHTTPTransport",
	} {
		for docName, body := range docs {
			if strings.Contains(body, removed) {
				t.Errorf("%s must not reference removed helper %q", docName, removed)
			}
		}
	}

	tactical := docs["eventsalsa-tactical"]
	for _, want := range []string{
		"**Actor:**",
		"**Peer Bounded Context",
		"**External System & ACLs:**",
		"**Outbound ACL**",
		"**Inbound ACL**",
		"Production code (`<ctx>/infra/gateways/`",
		"never own external infrastructure or ACL logic",
	} {
		if !strings.Contains(tactical, want) {
			t.Errorf("eventsalsa-tactical must document %q", want)
		}
	}

	choreo := docs["eventsalsa-choreo"]
	if !strings.Contains(choreo, `via "<ACL Name>"`) {
		t.Error(`eventsalsa-choreo must require explicit via "<ACL Name>"`)
	}
	if strings.Contains(choreo, "[via") {
		t.Error("eventsalsa-choreo must not mark via as optional ([via)")
	}

	choreoTrace := docs["eventsalsa-choreo-trace"]
	for _, want := range []string{
		"trace.RunExternalCall",
		"trace.RunInboundExternal",
		"BoundaryInboundACL",
		`Step.External = "<External>"`,
		"Never implement those responsibilities inside `*_test.go`",
		"never emit synthesized `RunExternalCall` or `RunInboundExternal` spans without running the real production adapter",
	} {
		if !strings.Contains(choreoTrace, want) {
			t.Errorf("eventsalsa-choreo-trace must document %q", want)
		}
	}

	oracle := docs["eventsalsa-oracle"]
	for _, want := range []string{
		"production ownership of external boundaries (blocking):",
		"production code owns all external gateways",
		"hosting external infrastructure or ACL logic",
		"synthesized `RunExternalCall` / `RunInboundExternal` spans without running the real production adapter",
	} {
		if !strings.Contains(oracle, want) {
			t.Errorf("eventsalsa-oracle must document %q", want)
		}
	}

	fx := docs[string(kit.AddonFx)]
	for _, want := range []string{
		"outbound gateway port interfaces",
		"ingress adapter seams",
		"trace.RunExternalCall",
		"trace.RunInboundExternal",
	} {
		if !strings.Contains(fx, want) {
			t.Errorf("eventsalsa-fx must document %q", want)
		}
	}
	for _, stale := range []string{"outbound `*http.Client` transports", "webhook `http.Handler`s"} {
		if strings.Contains(fx, stale) {
			t.Errorf("eventsalsa-fx must not reference %q", stale)
		}
	}

	storming := docs[string(kit.AddonStorming)]
	for _, want := range []string{
		"RecordPaymentNotification",
		"PaymentGateway Inbound ACL",
		"PaymentGateway Outbound ACL",
	} {
		if !strings.Contains(storming, want) {
			t.Errorf("storming add-on must document %q", want)
		}
	}
	for _, stale := range []string{
		"HandleGatewayWebhook",
		"PaymentGateway Webhook ACL",
		"PaymentGateway Charge ACL",
	} {
		if strings.Contains(storming, stale) {
			t.Errorf("storming add-on must not reference %q", stale)
		}
	}
}

func TestIteration10SkillGuardrails(t *testing.T) {
	t.Parallel()

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}

	docs := make(map[string]string, 1+len(skills)+len(addons))
	docs["rules"] = rules
	for _, sk := range skills {
		docs[sk.Name] = sk.Content
	}
	for _, a := range addons {
		docs[string(a.ID)] = a.Content
	}

	// Regression guard: zero stale WithErrorClassifier, go run ogen, or bloated 3rd-party docs.
	for docName, body := range docs {
		for _, stale := range []string{
			"WithErrorClassifier",
			"go run github.com/ogen-go/ogen",
			"ogenerrors.Decode",
			"MaxDeliver",
			"RecordEventEmission",
			"RunEventEmission",
		} {
			if strings.Contains(body, stale) {
				t.Errorf("%s must not contain stale or bloated string %q", docName, stale)
			}
		}
	}

	// #715: Universal .choreo gates and trace authenticity in rules/eventsalsa.md (project-agnostic).
	for _, want := range []string{
		"choreo lint -strict",
		"CHOREO_TRACE_OUT",
		"choreo verify",
		"choreo diff -base ./specs -head <trace>",
		"+0 / -0 / ~0",
		"never manually synthesized in tests",
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules/eventsalsa.md must document %q (#715)", want)
		}
	}
	for _, projectSpecific := range []string{"venom", "docker compose", "-tags="} {
		if strings.Contains(strings.ToLower(rules), projectSpecific) {
			t.Errorf("rules/eventsalsa.md must remain project-agnostic without %q (#715)", projectSpecific)
		}
	}

	// #715: Project-specific verification gates in eventsalsa-configure (§2 & §4) and eventsalsa-oracle.
	configureDoc := docs["eventsalsa-configure"]
	if strings.Count(strings.ToLower(configureDoc), "project-specific verification gate") < 2 {
		t.Error("eventsalsa-configure must cover project-specific verification gates in both §2 and §4 (#715)")
	}
	oracle := docs["eventsalsa-oracle"]
	for _, want := range []string{
		"project-specific verification gate",
		"Project Profile",
		"RecordStepCtx",
		"SaveSnapshot",
		"LoadSnapshot",
		"V1`/`V2",
		"command.ErrorClassifierMiddleware",
	} {
		if !strings.Contains(oracle, want) {
			t.Errorf("eventsalsa-oracle must document %q (#715/#720/#722/#724)", want)
		}
	}

	// #716: Canonical command bus middleware order using command.ErrorClassifierMiddleware.
	const wantCmdOrder = "command.ObservabilityMiddleware -> command.DisallowNestedCommandMiddleware -> [optional inner / test trace middleware] -> command.ErrorClassifierMiddleware -> command.RetryMiddleware"
	for _, name := range []string{"rules", "eventsalsa-cqrs"} {
		if !strings.Contains(docs[name], wantCmdOrder) {
			t.Errorf("%s must document canonical command bus order %q (#716)", name, wantCmdOrder)
		}
	}

	// #717: State-Based & transport-agnostic contract/policy tracing.
	choreoTrace := docs["eventsalsa-choreo-trace"]
	for _, want := range []string{
		"trace.WrapStateAdapter[S, E]",
		"trace.StateEventContext",
		"trace.WithStateInlineProjections",
		"trace.RunOutboundContract",
		"trace.RunInboundContract",
		"trace.RunPolicy",
		"thin custom transport wrappers",
		"never to synthesize skipped production hops",
	} {
		if !strings.Contains(choreoTrace, want) {
			t.Errorf("eventsalsa-choreo-trace must document %q (#717)", want)
		}
	}
	if strings.Contains(choreoTrace, "RecordStepCtx`/`RunInStep") {
		t.Error("eventsalsa-choreo-trace must not instruct manual RecordStepCtx/RunInStep for broker/ACL flows (#717)")
	}

	// #718: Pinned go tool ogen and uniform non-disclosing 4xx trust-boundary clause.
	ogen := docs[string(kit.AddonOpenAPIOgen)]
	for _, want := range []string{
		"go get -tool github.com/ogen-go/ogen/cmd/ogen",
		"//go:generate go tool ogen",
		"uniform, non-disclosing `4xx` responses (never `500`)",
	} {
		if !strings.Contains(ogen, want) {
			t.Errorf("openapi-ogen add-on must document %q (#718)", want)
		}
	}

	// #719: Fail-closed inbound broker validation and BYTEA raw poison payloads.
	wm := docs["eventsalsa-watermill"]
	for _, want := range []string{
		"fail-closed before domain dispatch",
		"zero-value defaults",
		"raw poison payloads as `BYTEA`",
	} {
		if !strings.Contains(wm, want) {
			t.Errorf("eventsalsa-watermill must document %q (#719)", want)
		}
	}

	// #720 & #724: All-Protobuf public/ contracts, compact errors.go, contract-only topics.go, no V1/V2 message suffix.
	for _, name := range []string{string(kit.AddonProtoBuf), "eventsalsa-boundaries", "eventsalsa-cqrs", string(kit.AddonMonorepo)} {
		body := docs[name]
		for _, want := range []string{
			"contracts/protos/<ctx>/{commands,queries,events}/v1/",
			"<ctx>/public/{commands,queries,events}/v1/",
			"public/errors.go",
			"command.ErrorClassifierMiddleware",
			"topics.go",
			"public/commands/",
			"V1`/`V2",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s must document %q (#720/#724)", name, want)
			}
		}
	}

	// #721: Encryption key conflict classification.
	enc := docs["eventsalsa-encryption"]
	for _, want := range []string{
		"ErrKeyConflict",
		"ErrKeyExists",
		"command.RetryMiddleware",
		"ErrKeyDestroyed",
		"never retry",
	} {
		if !strings.Contains(enc, want) {
			t.Errorf("eventsalsa-encryption must document %q (#721)", want)
		}
	}

	// #736: EVENT006 scoped deterministically to eventmap-gen; runtime canary guardrail documented.
	for _, name := range []string{"eventsalsa-state-based", "eventsalsa-encryption", "eventsalsa-choreo"} {
		bodyLower := strings.ToLower(docs[name])
		if !strings.Contains(bodyLower, "eventmap-gen") || !strings.Contains(bodyLower, "canary") {
			t.Errorf("%s must scope EVENT006 to eventmap-gen and point to runtime canary verification (#736)", name)
		}
	}
	if !strings.Contains(strings.ToLower(docs["eventsalsa-encryption"]), "runtime confidentiality guardrail") {
		t.Error("eventsalsa-encryption must document the runtime confidentiality guardrail (#736)")
	}
	// #737: Conceptual poison/DLQ and fail-fast worker supervision principles in eventsalsa-watermill.
	wmLower := strings.ToLower(docs["eventsalsa-watermill"])
	for _, want := range []string{"dead-letter / poison boundary", "never restrict dead-lettering to domain rejections alone", "missing/empty metadata", "supervise concurrent worker loops"} {
		if !strings.Contains(wmLower, want) {
			t.Errorf("eventsalsa-watermill must document %q (#737)", want)
		}
	}
}

func TestWorkflowOracleAndConfigureGuardrails(t *testing.T) {
	t.Parallel()

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	docs := make(map[string]string, len(skills))
	for _, sk := range skills {
		docs[sk.Name] = sk.Content
	}

	// eventsalsa-spec-workflow: isolated sessions, Gate 2 live trace + spec-vs-trace diff + Project Profile, mandatory two-session Gate 3 + completion contract (#735).
	sw := docs["eventsalsa-spec-workflow"]
	swLower := strings.ToLower(sw)
	for _, want := range []string{
		"thin orchestrator",
		"builder subagent",
		"read-only subagent sessions",
		"eventsalsa-choreo-trace",
		"choreo_trace_out",
		"choreo verify",
		"choreo diff -base ./specs -head <trace>",
		"+0 / -0 / ~0",
		"project profile",
		"golangci-lint",
		"session a",
		"session b",
		"both session a and session b must return",
		"verbatim oracle findings",
		"re-verify gate 2",
		"never reusing an earlier round's oracle context",
		"isolated delegation is unavailable",
		"## completion contract",
		"gate 3 verification summary",
	} {
		if !strings.Contains(swLower, want) {
			t.Errorf("eventsalsa-spec-workflow must document %q", want)
		}
	}

	// eventsalsa-oracle: explicit two-session Execution Model, Session A allowlist + cold-start gates, canary confidentiality (#736), lint/security & snapshots (#738), unused add-ons (#740).
	oracle := docs["eventsalsa-oracle"]
	oracleLower := strings.ToLower(oracle)
	for _, want := range []string{
		"## execution model",
		"session a",
		"session b",
		"agents.md",
		"project profile",
		"<ctx>/domain",
		"domain/*_test.go",
		"<ctx>/infra",
		"never edit repository source files",
		"isolated temporary copy",
		"tear down any ephemeral services",
		"isolated ephemeral service names and ports",
		"both session a and session b must return",
		"never reuse an oracle session across fix rounds",
		"choreo diff -base ./specs -head <path>",
		"+0 / -0 / ~0",
		"clean cold start",
		"golangci-lint",
		"runtime canary confidentiality check",
		"both unwired and write-only snapshots",
		"left unused in favor of hand-written equivalents",
	} {
		if !strings.Contains(oracleLower, want) {
			t.Errorf("eventsalsa-oracle must document %q", want)
		}
	}

	// eventsalsa-configure: forbid non-spec placeholders like specs/README.md and verify stable tool pins (#739).
	configure := docs["eventsalsa-configure"]
	configureLower := strings.ToLower(configure)
	for _, want := range []string{
		"omitted or empty",
		"do not place non-spec files such as `specs/readme.md`",
		"eventsalsa check-specs",
		"both strict and loose modes",
		"strictly to stable releases",
	} {
		if !strings.Contains(configureLower, want) {
			t.Errorf("eventsalsa-configure must document %q", want)
		}
	}

	// Anti-slop / project-agnostic guard across workflow and oracle skills.
	for _, name := range []string{"eventsalsa-spec-workflow", "eventsalsa-oracle"} {
		lower := strings.ToLower(docs[name])
		for _, forbidden := range []string{"venom", "docker compose", "nats", "iteration", "benchmark", "buf@"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("%s must stay generic without %q", name, forbidden)
			}
		}
	}
	for _, forbidden := range []string{"venom", "nats", "iteration", "benchmark", "buf@"} {
		if strings.Contains(configureLower, forbidden) {
			t.Errorf("eventsalsa-configure must stay generic without %q", forbidden)
		}
	}
}
