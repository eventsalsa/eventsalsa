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

	rules, err := forge.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	if !strings.Contains(rules, "go-arch-lint") {
		t.Fatalf("expected go-arch-lint in embedded rules")
	}
	if strings.Contains(rules, "FORGE001") || strings.Contains(rules, "check-arch") {
		t.Fatalf("legacy forge check-arch rule references should be removed")
	}
	if strings.TrimSpace(rules) == "" {
		t.Fatal("rules document must not be empty")
	}
	assertNoBanned(t, "rules", rules)

	skills, err := forge.Skills()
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
	baseActions, err := forge.Install(forge.InstallOptions{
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

	assertSymlinkTarget(t, filepath.Join(dir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-ddd"), "../../.agents/skills/eventsalsa-ddd")
	if _, rErr := os.ReadFile(filepath.Join(dir, ".claude", "skills", "eventsalsa-ddd", "SKILL.md")); rErr != nil {
		t.Fatalf("read skill through symlink: %v", rErr)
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

	// Legacy migration cleans up Forge-only deprecated files while preserving user prose.
	legacyDir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{ProjectDir: legacyDir}); err != nil {
		t.Fatalf("seed legacyDir: %v", err)
	}
	rulesWithUser := "<!-- eventsalsa-forge:begin -->\nold rules\n<!-- eventsalsa-forge:end -->\n\n# Keep My Zed Note\n"
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".rules"), []byte(rulesWithUser), 0o600); wErr != nil {
		t.Fatalf("seed legacy .rules: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".agents", "rules"), 0o750); mkErr != nil {
		t.Fatalf("mkdir .agents/rules: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"), []byte("<!-- managed-by: eventsalsa.dev/forge -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .agents/rules/eventsalsa.md: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".cursor", "rules"), 0o750); mkErr != nil {
		t.Fatalf("mkdir .cursor/rules: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"), []byte("<!-- managed-by: eventsalsa.dev/forge -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .cursor/rules/eventsalsa.mdc: %v", wErr)
	}
	// Pure-Forge legacy CLAUDE.md and managed .claude skill dirs convert/clean safely.
	if wErr := os.WriteFile(filepath.Join(legacyDir, "CLAUDE.md"), []byte("<!-- eventsalsa-forge:begin -->\nold claude\n<!-- eventsalsa-forge:end -->\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy CLAUDE.md: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd"), 0o750); mkErr != nil {
		t.Fatalf("mkdir legacy .claude skill: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd", "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/forge -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed legacy .claude skill: %v", wErr)
	}
	if mkErr := os.MkdirAll(filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain"), 0o750); mkErr != nil {
		t.Fatalf("mkdir retired .agents skill: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(legacyDir, ".agents", "skills", "eventsalsa-domain", "SKILL.md"), []byte("<!-- managed-by: eventsalsa.dev/forge -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("seed retired .agents skill: %v", wErr)
	}
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: legacyDir,
		Targets:    []forge.Target{forge.TargetClaude},
	}); err != nil {
		t.Fatalf("migrate legacyDir: %v", err)
	}
	assertSymlinkTarget(t, filepath.Join(legacyDir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-ddd"), "../../.agents/skills/eventsalsa-ddd")
	gotRules, err := os.ReadFile(filepath.Join(legacyDir, ".rules"))
	if err != nil || strings.Contains(string(gotRules), "eventsalsa-forge:begin") || !strings.Contains(string(gotRules), "# Keep My Zed Note") {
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

	// Custom non-Forge CLAUDE.md must never be silently clobbered.
	customClaudeDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(customClaudeDir, "CLAUDE.md"), []byte("# Custom Team Claude Guide\n"), 0o600); wErr != nil {
		t.Fatalf("seed custom CLAUDE.md: %v", wErr)
	}
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: customClaudeDir,
		Targets:    []forge.Target{forge.TargetClaude},
	}); err == nil {
		t.Fatal("expected error replacing non-Forge CLAUDE.md with symlink")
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

	packs, err := forge.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	if len(packs) != 15 {
		t.Fatalf("expected 15 add-on packs, got %d", len(packs))
	}
	var seenFactory, seenFx, seenOracle, seenPackageLayout, seenPRWorkflows, seenStorming bool
	for _, p := range packs {
		if p.ID == forge.AddonFactory {
			seenFactory = true
		}
		if p.ID == forge.AddonFx {
			seenFx = true
		}
		if p.ID == forge.AddonOracle {
			seenOracle = true
		}
		if p.ID == forge.AddonPackageLayout {
			seenPackageLayout = true
		}
		if p.ID == forge.AddonPRWorkflows {
			seenPRWorkflows = true
		}
		if p.ID == forge.AddonStorming {
			seenStorming = true
		}
		if p.ID == "" || p.Name == "" || p.Summary == "" || p.Description == "" || strings.TrimSpace(p.Content) == "" {
			t.Fatalf("incomplete add-on metadata: %+v", p)
		}
		assertNoBanned(t, "add-on "+string(p.ID), p.Content)
	}
	if !seenFactory || !seenFx || !seenOracle || !seenPackageLayout || !seenPRWorkflows || !seenStorming {
		t.Fatalf("expected factory, fx, oracle, package-layout, pr-workflows, storming add-ons to be registered (factory=%v fx=%v oracle=%v package-layout=%v pr=%v storming=%v)", seenFactory, seenFx, seenOracle, seenPackageLayout, seenPRWorkflows, seenStorming)
	}

	if none, err := forge.ParseAddons("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParseAddons(none) = (%v, %v), want empty nil", none, err)
	}
	if all, err := forge.ParseAddons("all"); err != nil || len(all) != 15 {
		t.Fatalf("ParseAddons(all) = (%v, %v), want 15", all, err)
	}
	if fxOnly, err := forge.ParseAddons("fx"); err != nil || len(fxOnly) != 1 || fxOnly[0] != forge.AddonFx {
		t.Fatalf("ParseAddons(fx) = (%v, %v), want [fx]", fxOnly, err)
	}
	if prWorkflowsOnly, err := forge.ParseAddons("pr-workflows"); err != nil || len(prWorkflowsOnly) != 1 || prWorkflowsOnly[0] != forge.AddonPRWorkflows {
		t.Fatalf("ParseAddons(pr-workflows) = (%v, %v), want [pr-workflows]", prWorkflowsOnly, err)
	}
	if stormingOnly, err := forge.ParseAddons("storming"); err != nil || len(stormingOnly) != 1 || stormingOnly[0] != forge.AddonStorming {
		t.Fatalf("ParseAddons(storming) = (%v, %v), want [storming]", stormingOnly, err)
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

	rawAgents, rErr := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if rErr != nil {
		t.Fatalf("read AGENTS.md: %v", rErr)
	}
	text := string(rawAgents)
	if !strings.Contains(text, "<!-- eventsalsa-forge-addons: proto-buf,testcontainers -->") ||
		!strings.Contains(text, "## Active Eventsalsa Skills") ||
		strings.Contains(text, "Optional Eventsalsa Add-On Contexts") ||
		strings.Contains(text, "forge init") ||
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

	detected := forge.DetectInstalledAddons(dir)
	if len(detected) != 2 || detected[0] != forge.AddonProtoBuf || detected[1] != forge.AddonTestcontainers {
		t.Fatalf("DetectInstalledAddons = %v, want [proto-buf testcontainers]", detected)
	}

	// Clear add-ons: managed add-on skills and symlinks must be removed while custom skills survive.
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
		t.Fatalf("expected 4 removed managed add-on files/symlinks, got %d (%+v)", removedCount, cleared)
	}
	for _, customPath := range []string{customAgentsSkill, customClaudeSkill} {
		if _, sErr := os.Stat(customPath); sErr != nil {
			t.Fatalf("custom user skill %s should remain untouched: %v", customPath, sErr)
		}
	}
	if len(forge.DetectInstalledAddons(dir)) != 0 {
		t.Fatalf("expected zero detected addons after clear, got %v", forge.DetectInstalledAddons(dir))
	}

	// Disabling claude target cleans Forge symlinks while preserving custom .claude/skills/ and AGENTS.md.
	if _, err := forge.Install(forge.InstallOptions{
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
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: baseDir,
		Addons:     []forge.Addon{forge.AddonGitHubCI},
	}); err != nil {
		t.Fatalf("Install baseline with github-ci: %v", err)
	}
	baseAddons := forge.DetectInstalledAddons(baseDir)
	if len(baseAddons) != 1 || baseAddons[0] != forge.AddonGitHubCI {
		t.Fatalf("baseline DetectInstalledAddons = %v, want [github-ci]", baseAddons)
	}

	// Upgrading past a retired add-on cleans up Forge-managed files while keeping surviving add-ons.
	retiredDir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: retiredDir,
		Targets:    []forge.Target{forge.TargetClaude},
		Addons:     []forge.Addon{forge.AddonPostgres},
	}); err != nil {
		t.Fatalf("seed retiredDir: %v", err)
	}
	rawRetiredAgents, err := os.ReadFile(filepath.Join(retiredDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read retiredDir AGENTS.md: %v", err)
	}
	withRetiredMarker := strings.Replace(
		string(rawRetiredAgents),
		"<!-- eventsalsa-forge-addons: postgres -->",
		"<!-- eventsalsa-forge-addons: encryption,postgres -->",
		1,
	)
	if wErr := os.WriteFile(filepath.Join(retiredDir, "AGENTS.md"), []byte(withRetiredMarker), 0o600); wErr != nil {
		t.Fatalf("seed retired marker: %v", wErr)
	}
	retiredSkill := filepath.Join(retiredDir, ".agents", "skills", "eventsalsa-encryption", "SKILL.md")
	if mkErr := os.MkdirAll(filepath.Dir(retiredSkill), 0o750); mkErr != nil {
		t.Fatalf("mkdir retiredSkill: %v", mkErr)
	}
	if wErr := os.WriteFile(retiredSkill, []byte("<!-- managed-by: eventsalsa.dev/forge -->\nold\n"), 0o600); wErr != nil {
		t.Fatalf("write retiredSkill: %v", wErr)
	}
	if sErr := os.Symlink("../../.agents/skills/eventsalsa-encryption", filepath.Join(retiredDir, ".claude", "skills", "eventsalsa-encryption")); sErr != nil {
		t.Fatalf("symlink retiredSkill: %v", sErr)
	}
	survived := forge.DetectInstalledAddons(retiredDir)
	if len(survived) != 1 || survived[0] != forge.AddonPostgres {
		t.Fatalf("DetectInstalledAddons with retired marker = %v, want [postgres]", survived)
	}
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: retiredDir,
		Targets:    forge.DetectInstalledTargets(retiredDir),
		Addons:     survived,
	}); err != nil {
		t.Fatalf("sync past retired addon: %v", err)
	}
	for _, gone := range []string{
		retiredSkill,
		filepath.Join(retiredDir, ".claude", "skills", "eventsalsa-encryption"),
	} {
		if _, statErr := os.Lstat(gone); !os.IsNotExist(statErr) {
			t.Errorf("expected retired artifact %s removed, err=%v", gone, statErr)
		}
	}
}

func TestPacksParseExpandAndInstall(t *testing.T) {
	t.Parallel()

	installedAddons, err := forge.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	validIDs := make(map[forge.Addon]bool, len(installedAddons))
	for i := range installedAddons {
		validIDs[installedAddons[i].ID] = true
	}

	all := forge.AllPacks()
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
	mutated := forge.AllPacks()
	mutated[0].Addons[0] = forge.Addon("tampered")
	if allNow := forge.AllPacks(); allNow[0].Addons[0] == forge.Addon("tampered") {
		t.Fatal("AllPacks should return fresh slice copies")
	}

	if none, err := forge.ParsePacks("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParsePacks(none) = (%v, %v), want nil", none, err)
	}
	if empty, err := forge.ParsePacks("   "); err != nil || len(empty) != 0 {
		t.Fatalf("ParsePacks(spaces) = (%v, %v), want nil", empty, err)
	}
	for _, bad := range []string{"none,ai-factory", "cqrs-postgres", "event-sourcing", "unknown-pack", ",", "ai-factory,"} {
		if _, err := forge.ParsePacks(bad); err == nil {
			t.Fatalf("expected error on ParsePacks(%q)", bad)
		}
	}
	for _, bad := range []string{",", "proto-buf,"} {
		if _, err := forge.ParseAddons(bad); err == nil {
			t.Fatalf("expected error on ParseAddons(%q)", bad)
		}
	}

	parsed, err := forge.ParsePacks("AI-FACTORY, ai-factory")
	if err != nil || len(parsed) != 1 || parsed[0] != forge.PackAIFactory {
		t.Fatalf("ParsePacks dedup/sort/case = (%v, %v)", parsed, err)
	}

	if emptyExp, err := forge.ExpandPacks(); err != nil || len(emptyExp) != 0 {
		t.Fatalf("ExpandPacks() = (%v, %v), want nil", emptyExp, err)
	}
	aiExp, err := forge.ExpandPacks(forge.PackAIFactory)
	if err != nil || len(aiExp) != 11 {
		t.Fatalf("ExpandPacks(ai-factory) = (%v, %v), want 11", aiExp, err)
	}
	if mergedNil := forge.MergeAddons(nil, nil); mergedNil != nil {
		t.Fatalf("MergeAddons(nil, nil) = %v, want nil", mergedNil)
	}
	merged := forge.MergeAddons([]forge.Addon{forge.AddonWatermill}, []forge.Addon{forge.AddonOracle, forge.AddonWatermill})
	if len(merged) != 2 || merged[0] != forge.AddonOracle || merged[1] != forge.AddonWatermill {
		t.Fatalf("MergeAddons = %v", merged)
	}

	dir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Packs:      []forge.Pack{forge.PackAIFactory},
		Addons:     []forge.Addon{forge.AddonFx},
	}); err != nil {
		t.Fatalf("Install with Packs + Addons: %v", err)
	}

	detected := forge.DetectInstalledAddons(dir)
	want := forge.MergeAddons(aiExp, []forge.Addon{forge.AddonFx})
	if len(detected) != len(want) {
		t.Fatalf("DetectInstalledAddons = %v, want %v", detected, want)
	}
	for i := range want {
		if detected[i] != want[i] {
			t.Fatalf("DetectInstalledAddons[%d] = %s, want %s", i, detected[i], want[i])
		}
	}

	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Packs:      []forge.Pack{forge.Pack("missing")},
	}); err == nil {
		t.Fatal("expected error installing unknown pack")
	}
}

func TestParseTargetsAndDetectInstalledTargets(t *testing.T) {
	t.Parallel()

	emptyParsed, err := forge.ParseTargets("  ")
	if err != nil || len(emptyParsed) != 0 {
		t.Fatalf("ParseTargets(empty) = (%v, %v), want nil", emptyParsed, err)
	}
	noneParsed, err := forge.ParseTargets("none")
	if err != nil || len(noneParsed) != 0 {
		t.Fatalf("ParseTargets(none) = (%v, %v), want nil", noneParsed, err)
	}
	allKeyword, err := forge.ParseTargets("ALL")
	if err != nil || len(allKeyword) != len(forge.AllTargets()) {
		t.Fatalf("ParseTargets(ALL) = (%v, %v), want all targets", allKeyword, err)
	}
	sub, err := forge.ParseTargets("CLAUDE, claude")
	if err != nil || len(sub) != 1 || sub[0] != forge.TargetClaude {
		t.Fatalf("ParseTargets(dedup) = (%v, %v)", sub, err)
	}
	for _, bad := range []string{"zed", "cursor", "antigravity", "agents-md", "claude,zed", "claude,none", "unknown"} {
		if _, err := forge.ParseTargets(bad); err == nil {
			t.Fatalf("expected error parsing target %q", bad)
		}
	}
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: t.TempDir(),
		Targets:    []forge.Target{forge.Target("zed")},
	}); err == nil {
		t.Fatal("expected error installing deprecated target zed")
	}

	emptyDir := t.TempDir()
	if got := forge.DetectInstalledTargets(emptyDir); len(got) != 0 {
		t.Fatalf("DetectInstalledTargets(empty) = %v, want nil", got)
	}

	claudeDir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: claudeDir,
		Targets:    []forge.Target{forge.TargetClaude},
	}); err != nil {
		t.Fatalf("Install claude target: %v", err)
	}
	detected := forge.DetectInstalledTargets(claudeDir)
	if len(detected) != 1 || detected[0] != forge.TargetClaude {
		t.Fatalf("DetectInstalledTargets(claude) = %v, want [claude]", detected)
	}
}

func TestBaselineRules_SingleCommandAggregateTxSafety(t *testing.T) {
	t.Parallel()

	rules, err := forge.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	skills, err := forge.Skills()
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

	addons, err := forge.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	var archAddon string
	for _, a := range addons {
		if a.ID == forge.AddonGoArchLint {
			archAddon = a.Content
			break
		}
	}
	if !strings.Contains(archAddon, "mayDependOn: [ordering/domain]") {
		t.Error("go-arch-lint add-on example should declare self-dependency for domain subpackages (e.g., events/v1)")
	}
}
