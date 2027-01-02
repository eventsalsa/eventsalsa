package kit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
)

func TestRealMonorepoBundles_EndToEnd(t *testing.T) {
	t.Parallel()

	stylesDir := filepath.Join("..", "styles", "timba")
	if _, err := os.Stat(stylesDir); os.IsNotExist(err) {
		t.Skip("monorepo ../styles/timba not present in standalone module build")
	}

	timba, err := kit.LoadBundleDir(stylesDir, kit.SourceLocal, stylesDir, "")
	if err != nil {
		t.Fatalf("LoadBundleDir timba: %v", err)
	}
	if len(timba.Skills) != 16 {
		t.Fatalf("timba skills = %d, want 16", len(timba.Skills))
	}

	addonNames := []string{"openapi-ogen", "monorepo", "fx"} // deliberately unsorted
	addons := make([]kit.Bundle, 0, len(addonNames))
	for _, name := range addonNames {
		p := filepath.Join("..", "addons", name)
		ab, aErr := kit.LoadBundleDir(p, kit.SourceLocal, p, "")
		if aErr != nil {
			t.Fatalf("LoadBundleDir %s: %v", name, aErr)
		}
		addons = append(addons, ab)
	}

	projDir := t.TempDir()
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: projDir,
		Style:      timba,
		Addons:     addons,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("Install real bundles: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(projDir, ".agents", "skills"))
	if err != nil {
		t.Fatalf("readdir skills: %v", err)
	}
	if len(entries) != 22 {
		t.Fatalf("installed skill count = %d, want 22 (16 timba + 3 addons + 3 canonical)", len(entries))
	}

	configure := readFileMust(t, filepath.Join(projDir, ".agents", "skills", "eventsalsa-configure", "SKILL.md"))
	sdd := readFileMust(t, filepath.Join(projDir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md"))
	oracle := readFileMust(t, filepath.Join(projDir, ".agents", "skills", "eventsalsa-oracle", "SKILL.md"))
	agents := readFileMust(t, filepath.Join(projDir, "AGENTS.md"))
	tactical := readFileMust(t, filepath.Join(projDir, ".agents", "skills", "eventsalsa-tactical", "SKILL.md"))

	// Zero hardcoded 7-add-on list in timba configure hook.
	if strings.Contains(configure, "guided-review") || strings.Contains(configure, "pr-workflows") || strings.Contains(configure, "storming") {
		t.Fatal("eventsalsa-configure must not hardcode uninstalled add-on list")
	}

	// Style precedes sorted add-ons in configure & oracle Session B.
	sessionBIdx := strings.Index(oracle, "## Session B")
	if sessionBIdx < 0 {
		t.Fatal("eventsalsa-oracle missing Session B heading")
	}
	oracleSessionB := oracle[sessionBIdx:]
	for label, doc := range map[string]string{"configure": configure, "oracle Session B": oracleSessionB} {
		idxStyle := strings.Index(doc, "### Style: timba")
		idxFx := strings.Index(doc, "### Add-on: fx")
		idxMono := strings.Index(doc, "### Add-on: monorepo")
		idxOapi := strings.Index(doc, "### Add-on: openapi-ogen")
		if idxStyle <= 0 || idxStyle >= idxFx || idxFx >= idxMono || idxMono >= idxOapi {
			t.Errorf("%s precedence order invalid: style=%d fx=%d mono=%d oapi=%d", label, idxStyle, idxFx, idxMono, idxOapi)
		}
	}

	// Verify key add-on & timba preserved details.
	for _, want := range []string{
		"specs/_openapi/<surface>/<component>/v<N>/openapi.yaml",
		"specs/_openapi/<surface>/v<N>/openapi.yaml",
		"`contracts/`",
	} {
		if !strings.Contains(configure, want) {
			t.Errorf("eventsalsa-configure missing %q", want)
		}
	}

	for _, want := range []string{
		"immutable during Gate 2",
		"freeze the declarative OpenAPI specification",
		"specs/_openapi/",
		"services/backend/contracts/",
		"go tool ogen ... --clean",
		"go-arch-lint check --project-path services/backend",
		"never skip either Oracle session on any round",
		"never internal file paths or implementation details",
	} {
		if !strings.Contains(sdd, want) {
			t.Errorf("eventsalsa-sdd missing %q", want)
		}
	}

	for label, doc := range map[string]string{"configure": configure, "sdd": sdd, "oracle": oracle} {
		if strings.Contains(doc, "contracts/openapi") {
			t.Errorf("%s must not reference legacy contracts/openapi path", label)
		}
	}

	for _, want := range []string{
		"fx.ExitCode",
		"go-arch-lint check --project-path services/backend",
		"advisory note whenever an inline or async projection appears to enforce write-side invariants",
		"*_refs",
		"eventsalsa-dlq",
		"flat Go `integration_test/` entrypoint prefixes",
		"Comment hygiene (advisory)",
		"runtime canary confidentiality",
		"Runtime canary confidentiality",
		"never skip Session A",
		"never skip Session B",
		"Anti-bias check",
		"derive the manual code-audit surface independently from `git diff` and `choreo diff`",
		"in-scope live async boundaries",
		"relying on the full cold-start E2E suite for untouched baseline operations",
	} {
		if !strings.Contains(strings.ToLower(oracle), strings.ToLower(want)) {
			t.Errorf("eventsalsa-oracle missing %q", want)
		}
	}

	// Option A infra.md wording without hardcoded HTTP/gRPC/CLI route-table ban.
	if strings.Contains(tactical, "HTTP/gRPC/CLI route tables") || strings.Contains(agents, "contracts/`/`delivery/` routes") {
		t.Fatal("expected Option A general single-owner rule without hardcoded route-table ban")
	}
	if !strings.Contains(tactical, "Single-owner rule") || !strings.Contains(agents, "single-owner rule") {
		t.Fatal("expected Option A single-owner rule in both eventsalsa-tactical and AGENTS.md")
	}
}
