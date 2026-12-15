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
	if len(packs) != 14 {
		t.Fatalf("expected 14 add-on packs, got %d", len(packs))
	}
	var seenFx, seenPRWorkflows, seenStorming bool
	for _, p := range packs {
		if p.ID == forge.AddonFx {
			seenFx = true
		}
		if p.ID == forge.AddonPRWorkflows {
			seenPRWorkflows = true
		}
		if p.ID == forge.AddonStorming {
			seenStorming = true
		}
		if p.ID == "" || p.Name == "" || p.Summary == "" || p.Description == "" || p.Content == "" {
			t.Fatalf("incomplete add-on metadata: %+v", p)
		}
		maxLines := 40
		if p.ID == forge.AddonStorming {
			maxLines = 95
		}
		if gotLines := len(strings.Split(strings.TrimSpace(p.Content), "\n")); gotLines > maxLines {
			t.Fatalf("add-on %s too large: got %d lines, max %d", p.ID, gotLines, maxLines)
		}
		assertNoBanned(t, "add-on "+string(p.ID), p.Content)
	}
	if !seenFx {
		t.Fatal("expected fx add-on pack to be registered")
	}
	if !seenPRWorkflows {
		t.Fatal("expected pr-workflows add-on pack to be registered")
	}
	if !seenStorming {
		t.Fatal("expected storming add-on pack to be registered")
	}

	if none, err := forge.ParseAddons("none"); err != nil || len(none) != 0 {
		t.Fatalf("ParseAddons(none) = (%v, %v), want empty nil", none, err)
	}
	if all, err := forge.ParseAddons("all"); err != nil || len(all) != 14 {
		t.Fatalf("ParseAddons(all) = (%v, %v), want 14", all, err)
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

	// Verify marker & non-duplicated active skill sections across rule files.
	for _, rel := range []string{
		".rules",
		"AGENTS.md",
		"CLAUDE.md",
	} {
		raw, rErr := os.ReadFile(filepath.Join(dir, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		text := string(raw)
		if !strings.Contains(text, "<!-- eventsalsa-forge-addons: proto-buf,testcontainers -->") ||
			!strings.Contains(text, "## Active Eventsalsa Skills") ||
			strings.Contains(text, "Optional Eventsalsa Add-On Contexts") ||
			strings.Contains(text, "forge init") ||
			strings.Contains(text, "workflow guides below") {
			t.Errorf("%s unexpected add-on rendering:\n%s", rel, text)
		}
		if strings.Count(text, "eventsalsa-proto-buf") != 1 || strings.Count(text, "eventsalsa-testcontainers") != 1 {
			t.Errorf("%s should list each active add-on skill exactly once:\n%s", rel, text)
		}
	}
	for _, rel := range []string{
		filepath.Join(".agents", "rules", "eventsalsa.md"),
		filepath.Join(".cursor", "rules", "eventsalsa.mdc"),
	} {
		raw, rErr := os.ReadFile(filepath.Join(dir, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		text := string(raw)
		if !strings.Contains(text, "<!-- eventsalsa-forge-addons: proto-buf,testcontainers -->") ||
			!strings.Contains(text, "## Active Eventsalsa Stack Skills") ||
			strings.Contains(text, "Optional Eventsalsa Add-On Contexts") ||
			strings.Contains(text, "forge init") {
			t.Errorf("%s unexpected stack rules rendering:\n%s", rel, text)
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
	if len(all) != 3 {
		t.Fatalf("expected 3 curated packs, got %d", len(all))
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
	for _, bad := range []string{"none,ai-factory", "unknown-pack", ",", "ai-factory,"} {
		if _, err := forge.ParsePacks(bad); err == nil {
			t.Fatalf("expected error on ParsePacks(%q)", bad)
		}
	}
	for _, bad := range []string{",", "proto-buf,"} {
		if _, err := forge.ParseAddons(bad); err == nil {
			t.Fatalf("expected error on ParseAddons(%q)", bad)
		}
	}

	parsed, err := forge.ParsePacks("EVENT-SOURCING, cqrs-postgres, event-sourcing")
	if err != nil || len(parsed) != 2 || parsed[0] != forge.PackCQRSPostgres || parsed[1] != forge.PackEventSourcing {
		t.Fatalf("ParsePacks dedup/sort/case = (%v, %v)", parsed, err)
	}

	if emptyExp, err := forge.ExpandPacks(); err != nil || len(emptyExp) != 0 {
		t.Fatalf("ExpandPacks() = (%v, %v), want nil", emptyExp, err)
	}
	expanded, err := forge.ExpandPacks(forge.PackCQRSPostgres)
	if err != nil {
		t.Fatalf("ExpandPacks(cqrs-postgres): %v", err)
	}
	if len(expanded) != 3 || expanded[0] != forge.AddonGoArchLint || expanded[1] != forge.AddonPostgres || expanded[2] != forge.AddonTestcontainers {
		t.Fatalf("unexpected cqrs-postgres add-ons: %v", expanded)
	}
	esExp, err := forge.ExpandPacks(forge.PackEventSourcing)
	if err != nil || len(esExp) != 6 {
		t.Fatalf("ExpandPacks(event-sourcing) = (%v, %v), want 6", esExp, err)
	}
	aiExp, err := forge.ExpandPacks(forge.PackAIFactory)
	if err != nil || len(aiExp) != 10 {
		t.Fatalf("ExpandPacks(ai-factory) = (%v, %v), want 10", aiExp, err)
	}
	if multi, err := forge.ExpandPacks(forge.PackCQRSPostgres, forge.PackEventSourcing); err != nil || len(multi) != 6 {
		t.Fatalf("ExpandPacks multi-pack dedup = (%v, %v), want 6", multi, err)
	}
	if mergedNil := forge.MergeAddons(nil, nil); mergedNil != nil {
		t.Fatalf("MergeAddons(nil, nil) = %v, want nil", mergedNil)
	}
	merged := forge.MergeAddons([]forge.Addon{forge.AddonWatermill}, []forge.Addon{forge.AddonChoreo, forge.AddonWatermill})
	if len(merged) != 2 || merged[0] != forge.AddonChoreo || merged[1] != forge.AddonWatermill {
		t.Fatalf("MergeAddons = %v", merged)
	}

	dir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: dir,
		Targets:    []forge.Target{forge.TargetAntigravity},
		Packs:      []forge.Pack{forge.PackEventSourcing},
		Addons:     []forge.Addon{forge.AddonProtoBuf},
	}); err != nil {
		t.Fatalf("Install with Packs + Addons: %v", err)
	}

	detected := forge.DetectInstalledAddons(dir)
	want := forge.MergeAddons(expanded, []forge.Addon{
		forge.AddonConsumer,
		forge.AddonEventSourcing,
		forge.AddonWatermill,
		forge.AddonProtoBuf,
	})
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

	allParsed, err := forge.ParseTargets("  ")
	if err != nil || len(allParsed) != len(forge.AllTargets()) {
		t.Fatalf("ParseTargets(empty) = (%v, %v), want all targets", allParsed, err)
	}
	allKeyword, err := forge.ParseTargets("ALL")
	if err != nil || len(allKeyword) != len(forge.AllTargets()) {
		t.Fatalf("ParseTargets(ALL) = (%v, %v), want all targets", allKeyword, err)
	}
	sub, err := forge.ParseTargets("ZED, claude, zed")
	if err != nil || len(sub) != 2 || sub[0] != forge.TargetZed || sub[1] != forge.TargetClaude {
		t.Fatalf("ParseTargets(dedup) = (%v, %v)", sub, err)
	}
	if _, err := forge.ParseTargets("zed,unknown"); err == nil {
		t.Fatal("expected error parsing unknown target")
	}

	emptyDir := t.TempDir()
	if got := forge.DetectInstalledTargets(emptyDir); len(got) != len(forge.AllTargets()) {
		t.Fatalf("DetectInstalledTargets(empty) = %v, want all", got)
	}

	partialDir := t.TempDir()
	if _, err := forge.Install(forge.InstallOptions{
		ProjectDir: partialDir,
		Targets:    []forge.Target{forge.TargetZed, forge.TargetClaude},
	}); err != nil {
		t.Fatalf("Install partial targets: %v", err)
	}
	detected := forge.DetectInstalledTargets(partialDir)
	if len(detected) != 2 || detected[0] != forge.TargetClaude || detected[1] != forge.TargetZed {
		t.Fatalf("DetectInstalledTargets(partial) = %v, want [claude zed]", detected)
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
	cqrsSkill, ok := byName["eventsalsa-cqrs"]
	if !ok {
		t.Fatal("missing embedded skill eventsalsa-cqrs")
	}
	domainSkill, ok := byName["eventsalsa-domain"]
	if !ok {
		t.Fatal("missing embedded skill eventsalsa-domain")
	}

	const asyncReactors = "policies/reactors"
	checks := []struct {
		label   string
		body    string
		needles []string
	}{
		{
			label: "rules",
			body:  rules,
			needles: []string{
				"One command, one aggregate, atomic tx safety",
				"at most one aggregate",
				"No client or handler multi-command orchestration",
				"command.Bus.Dispatch",
				asyncReactors,
			},
		},
		{
			label: "eventsalsa-cqrs",
			body:  cqrsSkill,
			needles: []string{
				"Single-command edge dispatch & tx boundaries",
				"at most one aggregate",
				"at most one command intent per write call",
				"command.Bus.Dispatch",
				"client orchestration",
				asyncReactors,
			},
		},
		{
			label: "eventsalsa-domain",
			body:  domainSkill,
			needles: []string{
				"One command -> one aggregate",
				"single aggregate instance/stream",
				"multi-aggregate commands",
				"caller/handler orchestration",
				"committed domain events",
				asyncReactors,
			},
		},
	}

	for _, tc := range checks {
		for _, want := range tc.needles {
			if !strings.Contains(tc.body, want) {
				t.Errorf("%s missing single-command/single-aggregate tx safety invariant %q", tc.label, want)
			}
		}
	}
}
