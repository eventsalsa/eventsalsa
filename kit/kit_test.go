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
	if strings.TrimSpace(rules) == "" {
		t.Fatal("rules document must not be empty")
	}
	assertNoBanned(t, "rules", rules)

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 unified core skill, got %d", len(skills))
	}
	for _, sk := range skills {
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
		filepath.Join(".agents", "skills", "eventsalsa-ddd", "SKILL.md"),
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
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-ddd"), "../../.agents/skills/eventsalsa-ddd")
	if _, rErr := os.ReadFile(filepath.Join(dir, ".claude", "skills", "eventsalsa-ddd", "SKILL.md")); rErr != nil {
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
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd"), 0o750); mkErr != nil {
		t.Fatalf("mkdir legacy .claude skill: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd", "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .claude skill: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain"), 0o750); mkErr != nil {
		t.Fatalf("mkdir retired .agents skill: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain", "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed retired .agents skill: %v", wErr)
	}
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: legacyDir,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("migrate legacyDir: %v", err)
	}
	assertSymlinkTarget(t, filepath.Join(legacyDir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd"), "../../.agents/skills/eventsalsa-ddd")
	gotRules, err := os.ReadFile(filepath.Join(legacyDir, ".rules"))
	if err != nil || strings.Contains(string(gotRules), "eventsalsa-kit:begin") || !strings.Contains(string(gotRules), "# Keep My Zed Note") {
		t.Fatalf("unexpected migrated .rules (%v):\n%s", err, string(gotRules))
	}
	for _, removed := range []string{
		filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"),
		filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"),
		filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain"),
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
	if len(packs) != 17 {
		t.Fatalf("expected 17 add-on packs, got %d", len(packs))
	}
	var seenEncryption, seenFx, seenMonorepo, seenOracle, seenPackageLayout, seenPRWorkflows, seenSpecWorkflow, seenStorming bool
	for _, p := range packs {
		if p.ID == kit.AddonEncryption {
			seenEncryption = true
		}
		if p.ID == kit.AddonFx {
			seenFx = true
		}
		if p.ID == kit.AddonMonorepo {
			seenMonorepo = true
		}
		if p.ID == kit.AddonOracle {
			seenOracle = true
		}
		if p.ID == kit.AddonPackageLayout {
			seenPackageLayout = true
		}
		if p.ID == kit.AddonPRWorkflows {
			seenPRWorkflows = true
		}
		if p.ID == kit.AddonSpecWorkflow {
			seenSpecWorkflow = true
		}
		if p.ID == kit.AddonStorming {
			seenStorming = true
		}
		if p.ID == "" || p.Name == "" || p.Summary == "" || p.Description == "" || strings.TrimSpace(p.Content) == "" {
			t.Fatalf("incomplete add-on metadata: %+v", p)
		}
		assertNoBanned(t, "add-on "+string(p.ID), p.Content)
	}
	if !seenEncryption || !seenFx || !seenMonorepo || !seenOracle || !seenPackageLayout || !seenPRWorkflows || !seenSpecWorkflow || !seenStorming {
		t.Fatalf("expected encryption, fx, monorepo, oracle, package-layout, pr-workflows, spec-workflow, storming add-ons to be registered (encryption=%v fx=%v monorepo=%v oracle=%v package-layout=%v pr=%v spec-workflow=%v storming=%v)", seenEncryption, seenFx, seenMonorepo, seenOracle, seenPackageLayout, seenPRWorkflows, seenSpecWorkflow, seenStorming)
	}

	if none, err := kit.ParseAddons("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParseAddons(none) = (%v, %v), want empty nil", none, err)
	}
	if all, err := kit.ParseAddons("all"); err != nil || len(all) != 17 {
		t.Fatalf("ParseAddons(all) = (%v, %v), want 17", all, err)
	}
	if encOnly, err := kit.ParseAddons("encryption"); err != nil || len(encOnly) != 1 || encOnly[0] != kit.AddonEncryption {
		t.Fatalf("ParseAddons(encryption) = (%v, %v), want [encryption]", encOnly, err)
	}
	if fxOnly, err := kit.ParseAddons("fx"); err != nil || len(fxOnly) != 1 || fxOnly[0] != kit.AddonFx {
		t.Fatalf("ParseAddons(fx) = (%v, %v), want [fx]", fxOnly, err)
	}
	if monorepoOnly, err := kit.ParseAddons("monorepo"); err != nil || len(monorepoOnly) != 1 || monorepoOnly[0] != kit.AddonMonorepo {
		t.Fatalf("ParseAddons(monorepo) = (%v, %v), want [monorepo]", monorepoOnly, err)
	}
	if prWorkflowsOnly, err := kit.ParseAddons("pr-workflows"); err != nil || len(prWorkflowsOnly) != 1 || prWorkflowsOnly[0] != kit.AddonPRWorkflows {
		t.Fatalf("ParseAddons(pr-workflows) = (%v, %v), want [pr-workflows]", prWorkflowsOnly, err)
	}
	if specWorkflowOnly, err := kit.ParseAddons("spec-workflow"); err != nil || len(specWorkflowOnly) != 1 || specWorkflowOnly[0] != kit.AddonSpecWorkflow {
		t.Fatalf("ParseAddons(spec-workflow) = (%v, %v), want [spec-workflow]", specWorkflowOnly, err)
	}
	if stormingOnly, err := kit.ParseAddons("storming"); err != nil || len(stormingOnly) != 1 || stormingOnly[0] != kit.AddonStorming {
		t.Fatalf("ParseAddons(storming) = (%v, %v), want [storming]", stormingOnly, err)
	}
	parsed, err := kit.ParseAddons("testcontainers, proto-buf, testcontainers")
	if err != nil || len(parsed) != 2 || parsed[0] != kit.AddonProtoBuf || parsed[1] != kit.AddonTestcontainers {
		t.Fatalf("ParseAddons dedup/sort = (%v, %v)", parsed, err)
	}
	for _, bad := range []string{"factory", "unknown-pack"} {
		if _, err := kit.ParseAddons(bad); err == nil {
			t.Fatalf("expected error for unknown add-on %q", bad)
		}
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
		Addons:     []kit.Addon{kit.AddonProtoBuf, kit.AddonTestcontainers},
	})
	if err != nil {
		t.Fatalf("Install with addons: %v", err)
	}

	rawAgents, rErr := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if rErr != nil {
		t.Fatalf("read AGENTS.md: %v", rErr)
	}
	text := string(rawAgents)
	if !strings.Contains(text, "<!-- eventsalsa-kit-addons: proto-buf,testcontainers -->") ||
		!strings.Contains(text, "## Active Eventsalsa Skills") ||
		strings.Contains(text, "Optional Eventsalsa Add-On Contexts") ||
		strings.Contains(text, "eventsalsa init") ||
		strings.Contains(text, "workflow guides below") {
		t.Errorf("AGENTS.md unexpected add-on rendering:\n%s", text)
	}
	if strings.Count(text, "eventsalsa-proto-buf") != 1 || strings.Count(text, "eventsalsa-testcontainers") != 1 {
		t.Errorf("AGENTS.md should list each active add-on skill exactly once:\n%s", text)
	}

	for _, rel := range []string{
		filepath.Join(".agents", "skills", "eventsalsa-proto-buf", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-testcontainers", "SKILL.md"),
	} {
		if _, sErr := os.Stat(filepath.Join(dir, rel)); sErr != nil {
			t.Errorf("expected add-on skill %s: %v", rel, sErr)
		}
	}
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-proto-buf"), "../../.agents/skills/eventsalsa-proto-buf")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-testcontainers"), "../../.agents/skills/eventsalsa-testcontainers")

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

	detected := kit.DetectInstalledAddons(dir)
	if len(detected) != 2 || detected[0] != kit.AddonProtoBuf || detected[1] != kit.AddonTestcontainers {
		t.Fatalf("DetectInstalledAddons = %v, want [proto-buf testcontainers]", detected)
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
	if len(kit.DetectInstalledAddons(dir)) != 0 {
		t.Fatalf("expected zero detected addons after clear, got %v", kit.DetectInstalledAddons(dir))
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
	baseAddons := kit.DetectInstalledAddons(baseDir)
	if len(baseAddons) != 1 || baseAddons[0] != kit.AddonGitHubCI {
		t.Fatalf("baseline DetectInstalledAddons = %v, want [github-ci]", baseAddons)
	}

	// Upgrading past a retired add-on cleans up kit-managed files while keeping surviving add-ons.
	retiredDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: retiredDir,
		Targets:    []kit.Target{kit.TargetClaude},
		Addons:     []kit.Addon{kit.AddonPostgres},
	}); err != nil {
		t.Fatalf("seed retiredDir: %v", err)
	}
	rawRetiredAgents, err := os.ReadFile(filepath.Join(retiredDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read retiredDir AGENTS.md: %v", err)
	}
	withRetiredMarker := strings.Replace(
		string(rawRetiredAgents),
		"<!-- eventsalsa-kit-addons: postgres -->",
		"<!-- eventsalsa-kit-addons: choreo,encryption,factory,postgres -->",
		1,
	)
	if wErr := os.WriteFile(filepath.Join(retiredDir, "AGENTS.md"), []byte(withRetiredMarker), 0o600); wErr != nil {
		t.Fatalf("seed retired marker: %v", wErr)
	}
	retiredNames := []string{"eventsalsa-choreo", "eventsalsa-factory"}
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
	encSkill := filepath.Join(retiredDir, ".agents", "skills", "eventsalsa-encryption", "SKILL.md")
	if mkErr := os.MkdirAll(filepath.Dir(encSkill), 0o750); mkErr != nil {
		t.Fatalf("mkdir eventsalsa-encryption: %v", mkErr)
	}
	if wErr := os.WriteFile(encSkill, []byte("<!-- managed-by: eventsalsa.dev/kit -->\nold encryption\n"), 0o600); wErr != nil {
		t.Fatalf("write eventsalsa-encryption: %v", wErr)
	}
	encLink := filepath.Join(retiredDir, ".claude", "skills", "eventsalsa-encryption")
	if sErr := os.Symlink("../../.agents/skills/eventsalsa-encryption", encLink); sErr != nil {
		t.Fatalf("symlink eventsalsa-encryption: %v", sErr)
	}
	survived := kit.DetectInstalledAddons(retiredDir)
	if len(survived) != 2 || survived[0] != kit.AddonEncryption || survived[1] != kit.AddonPostgres {
		t.Fatalf("DetectInstalledAddons with retired + encryption marker = %v, want [encryption postgres]", survived)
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
	updatedEnc, encErr := os.ReadFile(encSkill)
	if encErr != nil || !strings.Contains(string(updatedEnc), "@encrypt(erasable") {
		t.Fatalf("expected eventsalsa-encryption preserved and updated, got err=%v content=%q", encErr, string(updatedEnc))
	}
	assertSymlinkTarget(t, encLink, "../../.agents/skills/eventsalsa-encryption")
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
	if err != nil || len(aiExp) != 12 {
		t.Fatalf("ExpandPacks(recommended) = (%v, %v), want 12", aiExp, err)
	}
	if mergedNil := kit.MergeAddons(nil, nil); mergedNil != nil {
		t.Fatalf("MergeAddons(nil, nil) = %v, want nil", mergedNil)
	}
	merged := kit.MergeAddons([]kit.Addon{kit.AddonWatermill}, []kit.Addon{kit.AddonOracle, kit.AddonWatermill})
	if len(merged) != 2 || merged[0] != kit.AddonOracle || merged[1] != kit.AddonWatermill {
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

	detected := kit.DetectInstalledAddons(dir)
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
	dddSkill, ok := byName["eventsalsa-ddd"]
	if !ok {
		t.Fatal("missing embedded skill eventsalsa-ddd")
	}

	for _, doc := range []struct {
		label string
		body  string
	}{
		{label: "rules", body: rules},
		{label: "eventsalsa-ddd", body: dddSkill},
	} {
		lower := strings.ToLower(doc.body)
		if !strings.Contains(lower, "one aggregate") && !strings.Contains(lower, "single aggregate") {
			t.Errorf("%s should specify single-aggregate command isolation", doc.label)
		}
		if !strings.Contains(lower, "polic") {
			t.Errorf("%s should describe domain policy coordination", doc.label)
		}
	}

	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	var archAddon string
	for _, a := range addons {
		if a.ID == kit.AddonGoArchLint {
			archAddon = a.Content
			break
		}
	}
	if !strings.Contains(archAddon, "mayDependOn: [ordering/domain]") {
		t.Error("go-arch-lint add-on example should declare self-dependency for domain subpackages (e.g., events/v1)")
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

	for _, name := range []string{"eventsalsa-ddd", "spec-workflow", "oracle", "storming"} {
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

	for _, name := range []string{"eventsalsa-ddd", "spec-workflow", "oracle", "consumer", "watermill", "postgres", "event-sourcing", "encryption"} {
		if !strings.Contains(docs[name], "infra.md") {
			t.Errorf("%s should reference optional infra.md overrides", name)
		}
	}
	if !strings.Contains(docs["storming"], "@encrypt") || !strings.Contains(docs["storming"], "blind index") || !strings.Contains(docs["storming"], "infra.md") {
		t.Error("storming should document @encrypt tactical sensitivity annotation while keeping blind indexes in infra.md")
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
	} {
		for docName, body := range docs {
			if strings.Contains(body, stale) {
				t.Errorf("%s must not contain leaked or retired identifier %q", docName, stale)
			}
		}
	}
	if !strings.Contains(docs["oracle"], "Spec Closure") || !strings.Contains(docs["oracle"], "infra.md") {
		t.Error("oracle must enforce Spec Closure traceability and whole-system infra.md coherence audits")
	}
	if !strings.Contains(strings.ToLower(docs["spec-workflow"]), "open decision") {
		t.Error("spec-workflow Gate 1 must explicitly block builder execution while open decisions remain")
	}
	for _, name := range []string{"eventsalsa-ddd", "spec-workflow", "oracle", "storming"} {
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
	for _, name := range []string{"eventsalsa-ddd", "oracle"} {
		lower := strings.ToLower(docs[name])
		if strings.Contains(lower, "transaction middleware") {
			t.Errorf("%s must not reference retired transaction middlewares", name)
		}
	}
	if !strings.Contains(docs["eventsalsa-ddd"], "EVENT001") || !strings.Contains(docs["eventsalsa-ddd"], "EVENT006") {
		t.Error("eventsalsa-ddd should document EVENT001-EVENT006 check-events coverage")
	}
	for _, name := range []string{"rules", "eventsalsa-ddd", "spec-workflow", "oracle", "github-ci"} {
		if !strings.Contains(docs[name], "check-specs") {
			t.Errorf("%s should reference eventsalsa check-specs", name)
		}
	}
	if !strings.Contains(docs["storming"], "-level loose") || strings.Contains(docs["storming"], "choreo lint -strict\n") {
		t.Error("storming should guide agents to use -level loose and avoid strict workshop blocking")
	}
	mono := docs["monorepo"]
	if strings.Contains(mono, "go.work") {
		t.Error("monorepo skill must not enforce go.work")
	}
	if !strings.Contains(mono, "services/backend") || !strings.Contains(mono, "release-please") || !strings.Contains(mono, "Ask the user for Docker") {
		t.Error("monorepo skill must define services/backend layout, release-please hotfix workflow, and Docker prompt guardrail")
	}
	if !strings.Contains(mono, "never declare an empty `mayDependOn: []`") {
		t.Error("monorepo skill must reflect go-arch-lint v3 rule omitting zero-dep shared kernel from deps:")
	}
	if !strings.Contains(docs["github-ci"], "--release_created") {
		t.Error("github-ci should document path-prefixed release-please outputs for monorepos")
	}
}
