package kit_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
)

var bannedLeakTerms = []string{
	"ai-factory",
	"iteration-",
	"#149",
	"#200",
	"RegistrationService",
	"TxFromContext",
	"MustTxMiddleware",
	"NewTxMiddleware",
	"NewQueryTxMiddleware",
	"RequireTx",
	"AdoptTx",
	"TxEventRepository",
	"TxSnapshotAdapter",
	"WithErrorClassifier",
	"RecordEventEmission",
	"RunEventEmission",
	"context_store.go",
	"shipments.go",
	"bootstrap/rejections.go",
	"h.queries.Ask",
	"coldchain",
	".Ask(",
	"X-Test-Actor",
	"eventsalsa-consumer",
	"eventsalsa-ddd",
	"eventsalsa-domain",
	"eventsalsa-factory",
	"eventsalsa-go-arch-lint",
	"eventsalsa-package-layout",
	"eventsalsa-postgres",
	"eventsalsa-testcontainers",
	"eventsalsa-spec-workflow",
	"eventsalsa-watermill",
}

var refLinkPattern = regexp.MustCompile(`\]\((references/[A-Za-z0-9._-]+\.md)\)`)

func assertNoBannedTerms(t *testing.T, label, body string) {
	t.Helper()
	lower := strings.ToLower(body)
	for _, bad := range bannedLeakTerms {
		if strings.Contains(lower, strings.ToLower(bad)) {
			t.Errorf("%s must stay free of leaked or retired term %q", label, bad)
		}
	}
	// Guard against stray references to the retired eventsalsa-choreo skill
	// while permitting the active eventsalsa-choreo-trace skill and MCP server name.
	if strings.Contains(body, "`eventsalsa-choreo`") && !strings.Contains(body, "MCP") {
		t.Errorf("%s references retired skill `eventsalsa-choreo`", label)
	}
}

func assertReferencesLinked(t *testing.T, owner, body string, refs map[string]string) {
	t.Helper()
	matches := refLinkPattern.FindAllStringSubmatch(body, -1)
	linked := make(map[string]bool, len(matches))
	for _, m := range matches {
		rel := m[1]
		linked[rel] = true
		if _, ok := refs[rel]; !ok {
			t.Errorf("%s links to missing reference %q", owner, rel)
		}
	}
	for rel := range refs {
		if !linked[rel] {
			t.Errorf("%s has unlinked reference %q", owner, rel)
		}
	}
}

func assertValidFrontmatter(t *testing.T, label, content string) {
	t.Helper()
	if !strings.HasPrefix(content, "---\n") {
		t.Fatalf("%s must start with YAML frontmatter delimiter ---", label)
	}
	end := -1
	rest := content[4:]
	for offset := 0; ; {
		idx := strings.Index(rest[offset:], "\n---")
		if idx < 0 {
			break
		}
		pos := offset + idx
		after := pos + len("\n---")
		if after == len(rest) || rest[after] == '\n' {
			end = pos
			break
		}
		offset = after
	}
	if end < 0 {
		t.Fatalf("%s must close YAML frontmatter with --- on its own line", label)
	}
	header := rest[:end]
	seenKeys := make(map[string]bool)
	for lineIdx, line := range strings.Split(header, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		sep := strings.Index(trimmed, ": ")
		if sep <= 0 {
			t.Errorf("%s frontmatter line %d missing 'key: value' separator: %q", label, lineIdx+2, line)
			continue
		}
		key := strings.TrimSpace(trimmed[:sep])
		val := strings.TrimSpace(trimmed[sep+2:])
		if key == "" || val == "" {
			t.Errorf("%s frontmatter line %d must have non-empty key and value: %q", label, lineIdx+2, line)
			continue
		}
		if seenKeys[key] {
			t.Errorf("%s frontmatter line %d duplicates key %q", label, lineIdx+2, key)
			continue
		}
		seenKeys[key] = true
		switch {
		case strings.HasPrefix(val, `"`):
			if len(val) < 2 || !strings.HasSuffix(val, `"`) {
				t.Errorf("%s frontmatter line %d has unclosed double-quoted value: %q", label, lineIdx+2, val)
				continue
			}
			inner := val[1 : len(val)-1]
			escaped := false
			for i := 0; i < len(inner); i++ {
				if escaped {
					escaped = false
					continue
				}
				if inner[i] == '\\' {
					escaped = true
					continue
				}
				if inner[i] == '"' {
					t.Errorf("%s frontmatter line %d has unescaped quote inside double-quoted value: %q", label, lineIdx+2, val)
					break
				}
			}
			if escaped {
				t.Errorf("%s frontmatter line %d has trailing backslash escaping closing quote: %q", label, lineIdx+2, val)
			}
		case strings.HasPrefix(val, "'"):
			if len(val) < 2 || !strings.HasSuffix(val, "'") {
				t.Errorf("%s frontmatter line %d has unclosed single-quoted value: %q", label, lineIdx+2, val)
				continue
			}
			inner := val[1 : len(val)-1]
			for i := 0; i < len(inner); i++ {
				if inner[i] == '\'' {
					if i+1 < len(inner) && inner[i+1] == '\'' {
						i++
						continue
					}
					t.Errorf("%s frontmatter line %d has unescaped quote inside single-quoted value: %q", label, lineIdx+2, val)
					break
				}
			}
		default:
			if strings.Contains(val, ": ") || strings.HasSuffix(val, ":") {
				t.Errorf("%s frontmatter line %d has unquoted colon mapping indicator in value (quote it): %q", label, lineIdx+2, val)
			}
			if strings.HasPrefix(val, "#") || strings.Contains(val, " #") {
				t.Errorf("%s frontmatter line %d has unquoted comment indicator in value (quote it): %q", label, lineIdx+2, val)
			}
			if strings.HasPrefix(val, "- ") || strings.ContainsAny(val[:1], "[]{}*&!%@`|?>,\"'") {
				t.Errorf("%s frontmatter line %d starts with YAML indicator character (quote it): %q", label, lineIdx+2, val)
			}
		}
	}
}

func TestSkillsAndRulesLoaded(t *testing.T) {
	t.Parallel()

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	if strings.TrimSpace(rules) == "" {
		t.Fatal("rules document must not be empty")
	}
	assertNoBannedTerms(t, "rules", rules)
	for _, leak := range []string{"http/", "grpc/", "pgxpool", "InReadTx", "docker compose", "-tags="} {
		if strings.Contains(strings.ToLower(rules), strings.ToLower(leak)) {
			t.Errorf("rules/eventsalsa.md must remain layout- and stack-neutral without %q", leak)
		}
	}

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	wantSkills := []string{
		"eventsalsa-boundaries",
		"eventsalsa-choreo-trace",
		"eventsalsa-configure",
		"eventsalsa-cqrs",
		"eventsalsa-encryption",
		"eventsalsa-event-sourcing",
		"eventsalsa-messaging",
		"eventsalsa-oracle",
		"eventsalsa-query-builder",
		"eventsalsa-refactoring",
		"eventsalsa-runtime-config",
		"eventsalsa-sdd",
		"eventsalsa-state-based",
		"eventsalsa-tactical",
		"eventsalsa-testing",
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
		assertValidFrontmatter(t, "skill "+sk.Name, sk.Content)
		assertNoBannedTerms(t, "skill "+sk.Name, sk.Content)
		assertReferencesLinked(t, "skill "+sk.Name, sk.Content, sk.References)
		for rel, refBody := range sk.References {
			if strings.TrimSpace(refBody) == "" {
				t.Errorf("skill %s reference %s must not be empty", sk.Name, rel)
			}
			assertNoBannedTerms(t, "skill "+sk.Name+" "+rel, refBody)
		}
	}
}

func TestInstall_IdempotentAndPreservesUserSections(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	baseActions, err := kit.Install(kit.InstallOptions{ProjectDir: baseDir})
	if err != nil {
		t.Fatalf("Install baseline: %v", err)
	}
	if len(baseActions) == 0 {
		t.Fatal("expected non-empty baseline actions")
	}

	wantBaseline := []string{
		"AGENTS.md",
		filepath.Join(".agents", "skills", "eventsalsa-boundaries", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-boundaries", "references", "go-arch-lint.md"),
		filepath.Join(".agents", "skills", "eventsalsa-choreo-trace", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-choreo-trace", "references", "choreo-trace.md"),
		filepath.Join(".agents", "skills", "eventsalsa-configure", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-cqrs", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-cqrs", "references", "cqrs.md"),
		filepath.Join(".agents", "skills", "eventsalsa-encryption", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-encryption", "references", "encryption.md"),
		filepath.Join(".agents", "skills", "eventsalsa-event-sourcing", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-event-sourcing", "references", "event-sourcing.md"),
		filepath.Join(".agents", "skills", "eventsalsa-messaging", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-messaging", "references", "watermill.md"),
		filepath.Join(".agents", "skills", "eventsalsa-oracle", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-query-builder", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-query-builder", "references", "squirrel.md"),
		filepath.Join(".agents", "skills", "eventsalsa-refactoring", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-runtime-config", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-runtime-config", "references", "caarlos0-env.md"),
		filepath.Join(".agents", "skills", "eventsalsa-runtime-config", "references", "env-config.md"),
		filepath.Join(".agents", "skills", "eventsalsa-sdd", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-state-based", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-state-based", "references", "state-based.md"),
		filepath.Join(".agents", "skills", "eventsalsa-tactical", "SKILL.md"),
		filepath.Join(".agents", "skills", "eventsalsa-tactical", "references", "choreo-grammar.md"),
		filepath.Join(".agents", "skills", "eventsalsa-testing", "SKILL.md"),
	}
	for _, rel := range wantBaseline {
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

	// Claude target creates relative symlinks while preserving custom AGENTS.md prose.
	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	initialUser := "# Custom Project Notes\n\nKeep this header intact.\n"
	if wErr := os.WriteFile(agentsPath, []byte(initialUser), 0o600); wErr != nil {
		t.Fatalf("seed AGENTS.md: %v", wErr)
	}
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Targets: kit.AllTargets()}); err != nil {
		t.Fatalf("Install first pass: %v", err)
	}
	rawAgents, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if !strings.HasPrefix(string(rawAgents), initialUser) || !strings.Contains(string(rawAgents), "eventsalsa-kit:begin") {
		t.Fatalf("AGENTS.md should preserve custom prose and append managed block:\n%s", string(rawAgents))
	}
	assertSymlinkTarget(t, filepath.Join(dir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-tactical"), "../../.agents/skills/eventsalsa-tactical")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-messaging"), "../../.agents/skills/eventsalsa-messaging")
	assertSymlinkTarget(t, filepath.Join(dir, ".claude", "skills", "eventsalsa-sdd"), "../../.agents/skills/eventsalsa-sdd")
	if _, rErr := os.ReadFile(filepath.Join(dir, ".claude", "skills", "eventsalsa-messaging", "references", "watermill.md")); rErr != nil {
		t.Fatalf("read reference through symlink: %v", rErr)
	}

	// Second install must be completely unchanged.
	second, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Targets: kit.AllTargets()})
	if err != nil {
		t.Fatalf("Install second pass: %v", err)
	}
	for _, act := range second {
		if act.Status != "unchanged" {
			t.Errorf("expected unchanged status on second run for %s, got %s", act.Path, act.Status)
		}
	}

	// Legacy migration cleans deprecated rules and retired skills (incl. v0.0.29 renamed skills) while keeping user prose.
	legacyDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: legacyDir}); err != nil {
		t.Fatalf("seed legacyDir: %v", err)
	}
	rulesWithUser := "<!-- eventsalsa-kit:begin -->\nold rules\n<!-- eventsalsa-kit:end -->\n\n# Keep My Note\n"
	writeTestFile(t, filepath.Join(legacyDir, ".rules"), rulesWithUser)
	writeTestFile(t, filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")
	writeTestFile(t, filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")
	writeTestFile(t, filepath.Join(legacyDir, "CLAUDE.md"), "<!-- eventsalsa-kit:begin -->\nold claude\n<!-- eventsalsa-kit:end -->\n")
	writeTestFile(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-tactical", "SKILL.md"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")
	writeTestFile(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-tactical", "references", "old.md"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")

	retired := []string{
		"eventsalsa-choreo",
		"eventsalsa-consumer",
		"eventsalsa-ddd",
		"eventsalsa-domain",
		"eventsalsa-factory",
		"eventsalsa-go-arch-lint",
		"eventsalsa-package-layout",
		"eventsalsa-postgres",
		"eventsalsa-spec-workflow",
		"eventsalsa-testcontainers",
		"eventsalsa-watermill",
	}
	for _, name := range retired {
		writeTestFile(t, filepath.Join(legacyDir, ".agents", "skills", name, "SKILL.md"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")
		writeTestFile(t, filepath.Join(legacyDir, ".agents", "skills", name, "references", "stale.md"), "<!-- managed-by: eventsalsa.dev/kit -->\nold\n")
		link := filepath.Join(legacyDir, ".claude", "skills", name)
		if mkErr := os.MkdirAll(filepath.Dir(link), 0o750); mkErr != nil {
			t.Fatalf("mkdir .claude/skills: %v", mkErr)
		}
		if sErr := os.Symlink("../../.agents/skills/"+name, link); sErr != nil {
			t.Fatalf("symlink retired %s: %v", name, sErr)
		}
	}

	if _, err := kit.Install(kit.InstallOptions{ProjectDir: legacyDir, Targets: []kit.Target{kit.TargetClaude}}); err != nil {
		t.Fatalf("migrate legacyDir: %v", err)
	}
	assertSymlinkTarget(t, filepath.Join(legacyDir, "CLAUDE.md"), "AGENTS.md")
	assertSymlinkTarget(t, filepath.Join(legacyDir, ".claude", "skills", "eventsalsa-tactical"), "../../.agents/skills/eventsalsa-tactical")

	gotRules, err := os.ReadFile(filepath.Join(legacyDir, ".rules"))
	if err != nil || strings.Contains(string(gotRules), "eventsalsa-kit:begin") || !strings.Contains(string(gotRules), "# Keep My Note") {
		t.Fatalf("unexpected migrated .rules (%v):\n%s", err, string(gotRules))
	}
	for _, name := range retired {
		if _, statErr := os.Lstat(filepath.Join(legacyDir, ".agents", "skills", name)); !os.IsNotExist(statErr) {
			t.Errorf("expected retired skill %s removed, err=%v", name, statErr)
		}
		if _, statErr := os.Lstat(filepath.Join(legacyDir, ".claude", "skills", name)); !os.IsNotExist(statErr) {
			t.Errorf("expected retired symlink %s removed, err=%v", name, statErr)
		}
	}
	for _, removed := range []string{
		filepath.Join(legacyDir, ".agents", "rules", "eventsalsa.md"),
		filepath.Join(legacyDir, ".cursor", "rules", "eventsalsa.mdc"),
	} {
		if _, statErr := os.Lstat(removed); !os.IsNotExist(statErr) {
			t.Errorf("expected deprecated rule %s removed, err=%v", removed, statErr)
		}
	}

	// Custom non-kit CLAUDE.md must never be overwritten.
	customClaudeDir := t.TempDir()
	writeTestFile(t, filepath.Join(customClaudeDir, "CLAUDE.md"), "# Custom Team Claude Guide\n")
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: customClaudeDir, Targets: []kit.Target{kit.TargetClaude}}); err == nil {
		t.Fatal("expected error replacing non-kit CLAUDE.md with symlink")
	}
}

func TestInstall_ReferencesLifecycle(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    []kit.Target{kit.TargetClaude},
		Addons:     []kit.Addon{kit.AddonProtoBuf},
	}); err != nil {
		t.Fatalf("install with proto-buf: %v", err)
	}

	protoRef := filepath.Join(dir, ".agents", "skills", "eventsalsa-proto-buf", "references", "proto-buf.md")
	data, err := os.ReadFile(protoRef)
	if err != nil || !strings.Contains(string(data), "managed-by: eventsalsa.dev/kit") {
		t.Fatalf("expected managed proto-buf reference installed, err=%v", err)
	}

	// Seed a stale managed reference (should be pruned) and an unmanaged user reference (must survive).
	staleRef := filepath.Join(dir, ".agents", "skills", "eventsalsa-messaging", "references", "old-broker.md")
	userRef := filepath.Join(dir, ".agents", "skills", "eventsalsa-messaging", "references", "team-notes.md")
	writeTestFile(t, staleRef, "<!-- managed-by: eventsalsa.dev/kit -->\nstale\n")
	writeTestFile(t, userRef, "# Team Broker Notes\n")

	// Clear add-ons and re-sync.
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    []kit.Target{kit.TargetClaude},
		Addons:     nil,
	}); err != nil {
		t.Fatalf("sync without proto-buf: %v", err)
	}

	if _, statErr := os.Lstat(staleRef); !os.IsNotExist(statErr) {
		t.Errorf("expected stale managed reference %s removed, err=%v", staleRef, statErr)
	}
	assertFileContent(t, userRef, "# Team Broker Notes\n")
	if _, statErr := os.Lstat(filepath.Join(dir, ".agents", "skills", "eventsalsa-proto-buf")); !os.IsNotExist(statErr) {
		t.Errorf("expected disabled add-on directory including references pruned, err=%v", statErr)
	}
}

func TestAddonsAndParseAddons(t *testing.T) {
	t.Parallel()

	packs, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	wantAddons := []kit.Addon{
		kit.AddonDLQ,
		kit.AddonFx,
		kit.AddonGitHubCI,
		kit.AddonGuidedReview,
		kit.AddonMonorepo,
		kit.AddonOpenAPIOgen,
		kit.AddonPRWorkflows,
		kit.AddonProtoBuf,
		kit.AddonSchemaIsolation,
		kit.AddonStorming,
		kit.AddonTestingE2E,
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
		assertValidFrontmatter(t, "add-on "+string(p.ID), p.Content)
		assertNoBannedTerms(t, "add-on "+string(p.ID), p.Content)
		assertReferencesLinked(t, "add-on "+string(p.ID), p.Content, p.References)
		for rel, refBody := range p.References {
			if strings.TrimSpace(refBody) == "" {
				t.Errorf("add-on %s reference %s must not be empty", p.ID, rel)
			}
			assertNoBannedTerms(t, "add-on "+string(p.ID)+" "+rel, refBody)
		}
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
	if _, err := kit.ParseAddons("none,proto-buf"); err == nil {
		t.Fatal("expected error combining none with other add-ons")
	}
}

func TestInstall_AddonsDetectSyncAndSafeRemoval(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Targets:    kit.AllTargets(),
		Addons:     []kit.Addon{kit.AddonGitHubCI, kit.AddonProtoBuf},
	}); err != nil {
		t.Fatalf("Install with addons: %v", err)
	}

	rawAgents, rErr := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if rErr != nil {
		t.Fatalf("read AGENTS.md: %v", rErr)
	}
	text := string(rawAgents)
	if !strings.Contains(text, "<!-- eventsalsa-kit-addons: github-ci,proto-buf -->") ||
		!strings.Contains(text, "## Active Eventsalsa Skills") {
		t.Errorf("AGENTS.md unexpected add-on rendering:\n%s", text)
	}
	for _, name := range []string{"eventsalsa-github-ci", "eventsalsa-proto-buf", "eventsalsa-messaging", "eventsalsa-tactical", "eventsalsa-sdd"} {
		if strings.Count(text, "**`"+name+"`**") != 1 {
			t.Errorf("AGENTS.md should list %s as an active skill exactly once:\n%s", name, text)
		}
	}

	// Custom skills survive add-on and target clearing.
	customAgentsSkill := filepath.Join(dir, ".agents", "skills", "custom-team-skill", "SKILL.md")
	customClaudeSkill := filepath.Join(dir, ".claude", "skills", "custom-claude-skill", "SKILL.md")
	writeTestFile(t, customAgentsSkill, "# Team Notes\n")
	writeTestFile(t, customClaudeSkill, "# Claude Team Notes\n")

	detected, err := kit.DetectInstalledAddons(dir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons: %v", err)
	}
	if len(detected) != 2 || detected[0] != kit.AddonGitHubCI || detected[1] != kit.AddonProtoBuf {
		t.Fatalf("DetectInstalledAddons = %v, want [github-ci proto-buf]", detected)
	}

	cleared, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Targets: kit.AllTargets(), Addons: nil})
	if err != nil {
		t.Fatalf("clear addons: %v", err)
	}
	var removedCount int
	for _, act := range cleared {
		if act.Status == "removed" {
			removedCount++
		}
	}
	// github-ci SKILL.md + symlink, proto-buf SKILL.md + reference + symlink = 5
	if removedCount != 5 {
		t.Fatalf("expected 5 removed managed add-on files/symlinks, got %d (%+v)", removedCount, cleared)
	}
	assertFileContent(t, customAgentsSkill, "# Team Notes\n")
	assertFileContent(t, customClaudeSkill, "# Claude Team Notes\n")

	if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Targets: nil}); err != nil {
		t.Fatalf("disable claude target: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(statErr) {
		t.Fatalf("expected CLAUDE.md symlink removed, err=%v", statErr)
	}
	assertFileContent(t, customClaudeSkill, "# Claude Team Notes\n")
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
	if len(all) != 1 || all[0].ID != kit.PackRecommended {
		t.Fatalf("expected single recommended pack, got %+v", all)
	}
	for _, a := range all[0].Addons {
		if !validIDs[a] {
			t.Fatalf("pack %s references unregistered add-on %s", all[0].ID, a)
		}
	}

	mutated := kit.AllPacks()
	mutated[0].Addons[0] = kit.Addon("tampered")
	if allNow := kit.AllPacks(); allNow[0].Addons[0] == kit.Addon("tampered") {
		t.Fatal("AllPacks should return fresh slice copies")
	}

	for _, bad := range []string{"none,recommended", "unknown-pack", ",", "recommended,"} {
		if _, err := kit.ParsePacks(bad); err == nil {
			t.Fatalf("expected error on ParsePacks(%q)", bad)
		}
	}
	parsed, err := kit.ParsePacks("RECOMMENDED, recommended")
	if err != nil || len(parsed) != 1 || parsed[0] != kit.PackRecommended {
		t.Fatalf("ParsePacks dedup/sort/case = (%v, %v)", parsed, err)
	}
	exp, err := kit.ExpandPacks(kit.PackRecommended)
	wantRecommended := []kit.Addon{
		kit.AddonDLQ,
		kit.AddonFx,
		kit.AddonGitHubCI,
		kit.AddonPRWorkflows,
		kit.AddonProtoBuf,
		kit.AddonSchemaIsolation,
		kit.AddonTestingE2E,
	}
	if err != nil || len(exp) != len(wantRecommended) {
		t.Fatalf("ExpandPacks(recommended) = (%v, %v), want %v", exp, err, wantRecommended)
	}
	for i := range wantRecommended {
		if exp[i] != wantRecommended[i] {
			t.Fatalf("ExpandPacks(recommended)[%d] = %s, want %s", i, exp[i], wantRecommended[i])
		}
	}

	dir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Packs:      []kit.Pack{kit.PackRecommended},
		Addons:     []kit.Addon{kit.AddonFx, kit.AddonOpenAPIOgen},
	}); err != nil {
		t.Fatalf("Install with Packs + Addons: %v", err)
	}
	detected, err := kit.DetectInstalledAddons(dir)
	if err != nil {
		t.Fatalf("DetectInstalledAddons: %v", err)
	}
	want := kit.MergeAddons(exp, []kit.Addon{kit.AddonFx, kit.AddonOpenAPIOgen})
	if len(detected) != len(want) {
		t.Fatalf("DetectInstalledAddons = %v, want %v", detected, want)
	}
	for i := range want {
		if detected[i] != want[i] {
			t.Fatalf("DetectInstalledAddons[%d] = %s, want %s", i, detected[i], want[i])
		}
	}
}

func TestParseTargetsAndDetectInstalledTargets(t *testing.T) {
	t.Parallel()

	if got, err := kit.ParseTargets("  "); err != nil || len(got) != 0 {
		t.Fatalf("ParseTargets(empty) = (%v, %v)", got, err)
	}
	if got, err := kit.ParseTargets("none"); err != nil || len(got) != 0 {
		t.Fatalf("ParseTargets(none) = (%v, %v)", got, err)
	}
	if got, err := kit.ParseTargets("ALL"); err != nil || len(got) != len(kit.AllTargets()) {
		t.Fatalf("ParseTargets(ALL) = (%v, %v)", got, err)
	}
	for _, bad := range []string{"zed", "cursor", "antigravity", "agents-md", "claude,zed", "claude,none", "unknown"} {
		if _, err := kit.ParseTargets(bad); err == nil {
			t.Fatalf("expected error parsing target %q", bad)
		}
	}
	claudeDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: claudeDir, Targets: []kit.Target{kit.TargetClaude}}); err != nil {
		t.Fatalf("Install claude target: %v", err)
	}
	if got := kit.DetectInstalledTargets(claudeDir); len(got) != 1 || got[0] != kit.TargetClaude {
		t.Fatalf("DetectInstalledTargets(claude) = %v, want [claude]", got)
	}
}

func TestInstall_RejectsSymlinkEscapes(t *testing.T) {
	t.Parallel()

	const sentinel = "outside-victim-sentinel\n"

	t.Run("symlinked AGENTS.md file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "victim.md")
		writeTestFile(t, victim, sentinel)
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
	})

	t.Run("symlinked skill SKILL.md file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "victim-skill.md")
		writeTestFile(t, victim, sentinel)
		proj := t.TempDir()
		skillDir := filepath.Join(proj, ".agents", "skills", "eventsalsa-tactical")
		if err := os.MkdirAll(skillDir, 0o750); err != nil {
			t.Fatalf("mkdir skill dir: %v", err)
		}
		if err := os.Symlink(victim, filepath.Join(skillDir, "SKILL.md")); err != nil {
			t.Fatalf("symlink SKILL.md: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj}); err == nil {
			t.Fatal("expected Install to reject symlinked SKILL.md")
		}
		assertFileContent(t, victim, sentinel)
	})

	t.Run("symlinked references file", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		victim := filepath.Join(outside, "victim-ref.md")
		writeTestFile(t, victim, sentinel)
		proj := t.TempDir()
		refDir := filepath.Join(proj, ".agents", "skills", "eventsalsa-tactical", "references")
		if err := os.MkdirAll(refDir, 0o750); err != nil {
			t.Fatalf("mkdir ref dir: %v", err)
		}
		if err := os.Symlink(victim, filepath.Join(refDir, "choreo-grammar.md")); err != nil {
			t.Fatalf("symlink reference: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj}); err == nil {
			t.Fatal("expected Install to reject symlinked reference file")
		}
		assertFileContent(t, victim, sentinel)
	})

	for _, tc := range []struct {
		name    string
		relDir  string
		targets []kit.Target
	}{
		{name: "symlinked .agents dir", relDir: ".agents"},
		{name: "symlinked .agents/skills dir", relDir: filepath.Join(".agents", "skills")},
		{name: "symlinked .agents/skills/eventsalsa-tactical dir", relDir: filepath.Join(".agents", "skills", "eventsalsa-tactical")},
		{name: "symlinked .agents/skills/eventsalsa-tactical/references dir", relDir: filepath.Join(".agents", "skills", "eventsalsa-tactical", "references")},
		{name: "symlinked .claude dir", relDir: ".claude", targets: []kit.Target{kit.TargetClaude}},
		{name: "symlinked .claude/skills dir", relDir: filepath.Join(".claude", "skills"), targets: []kit.Target{kit.TargetClaude}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			outside := t.TempDir()
			outsideVictim := filepath.Join(outside, "choreo-grammar.md")
			writeTestFile(t, outsideVictim, "<!-- managed-by: eventsalsa.dev/kit -->\n"+sentinel)

			proj := t.TempDir()
			linkPath := filepath.Join(proj, tc.relDir)
			if err := os.MkdirAll(filepath.Dir(linkPath), 0o750); err != nil {
				t.Fatalf("mkdir link parent: %v", err)
			}
			if err := os.Symlink(outside, linkPath); err != nil {
				t.Fatalf("symlink %s: %v", tc.relDir, err)
			}
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, Targets: tc.targets}); err == nil {
				t.Fatalf("expected Install to reject %s", tc.name)
			}
			assertFileContent(t, outsideVictim, "<!-- managed-by: eventsalsa.dev/kit -->\n"+sentinel)
		})
	}
}

func TestInstall_ValidatesSymlinksBeforeWrites(t *testing.T) {
	t.Parallel()

	const (
		customClaude = "# Custom Team Claude Guide\n"
		sentinel     = "outside-target-sentinel\n"
	)

	proj := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.md")
	writeTestFile(t, victim, sentinel)
	skillLink := filepath.Join(proj, ".claude", "skills", "eventsalsa-tactical")
	if err := os.MkdirAll(filepath.Dir(skillLink), 0o750); err != nil {
		t.Fatalf("mkdir .claude/skills: %v", err)
	}
	if err := os.Symlink(outside, skillLink); err != nil {
		t.Fatalf("symlink skill dir: %v", err)
	}
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: proj, Targets: []kit.Target{kit.TargetClaude}}); err == nil {
		t.Fatal("expected Install to reject escaping .claude/skills symlink")
	}
	if _, err := os.Lstat(filepath.Join(proj, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("expected AGENTS.md untouched on rejected Install, err=%v", err)
	}
	assertFileContent(t, victim, sentinel)

	claudeProj := t.TempDir()
	writeTestFile(t, filepath.Join(claudeProj, "CLAUDE.md"), customClaude)
	if _, err := kit.Install(kit.InstallOptions{ProjectDir: claudeProj, Targets: []kit.Target{kit.TargetClaude}}); err == nil {
		t.Fatal("expected Install to reject custom CLAUDE.md")
	}
	assertFileContent(t, filepath.Join(claudeProj, "CLAUDE.md"), customClaude)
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

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
