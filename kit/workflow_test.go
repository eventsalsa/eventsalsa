package kit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
	"eventsalsa.dev/kit/bundle"
)

func readFileMust(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func assertManagedHeaderAfterFrontmatter(t *testing.T, content string) {
	t.Helper()
	if !strings.HasPrefix(content, "---\n") {
		t.Fatalf("expected YAML frontmatter start, got:\n%s", content)
	}
	end := strings.Index(content[4:], "\n---")
	if end < 0 {
		t.Fatalf("expected YAML frontmatter close, got:\n%s", content)
	}
	after := content[4+end+len("\n---"):]
	wantPrefix := "\n<!-- managed-by: eventsalsa.dev/kit -->\n"
	if !strings.HasPrefix(after, wantPrefix) {
		t.Fatalf("expected managed header immediately after frontmatter, got prefix %q", after[:min(len(after), 80)])
	}
}

func TestCanonicalWorkflow_HappyPaths(t *testing.T) {
	t.Parallel()

	t.Run("K-H1 style only installs canonical skills, AGENTS index, and Claude symlinks", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		style := makeStyle("timba", "0.0.1")
		style.Workflow = map[bundle.WorkflowStage]string{
			bundle.WorkflowConfigure:  "- Style configure rule.",
			bundle.WorkflowGate1:      "- Style gate1 rule.",
			bundle.WorkflowGate2:      "- Style gate2 rule.",
			bundle.WorkflowGate3Probe: "- Style probe rule.",
			bundle.WorkflowGate3Audit: "- Style audit rule.",
		}
		if _, err := kit.Install(kit.InstallOptions{
			ProjectDir: dir,
			Style:      style,
			Targets:    []kit.Target{kit.TargetClaude},
		}); err != nil {
			t.Fatalf("Install: %v", err)
		}

		agents := readFileMust(t, filepath.Join(dir, "AGENTS.md"))
		for _, name := range bundle.ReservedSkillNames() {
			content := readFileMust(t, filepath.Join(dir, ".agents", "skills", name, "SKILL.md"))
			assertManagedHeaderAfterFrontmatter(t, content)
			if !strings.Contains(agents, "`"+name+"`") {
				t.Errorf("AGENTS.md missing canonical skill %s", name)
			}
			target, err := os.Readlink(filepath.Join(dir, ".claude", "skills", name))
			if err != nil || target != "../../.agents/skills/"+name {
				t.Errorf(".claude/skills/%s symlink = (%q, %v)", name, target, err)
			}
		}
	})

	t.Run("K-H2 precedence and deterministic alphabetical addon order", func(t *testing.T) {
		t.Parallel()
		style := makeStyle("timba", "0.0.1")
		style.Workflow = map[bundle.WorkflowStage]string{
			bundle.WorkflowGate2:      "- Style gate2 checkpoint.",
			bundle.WorkflowGate3Audit: "- Style audit rule.",
		}
		mkAddon := func(name string, wf map[bundle.WorkflowStage]string) kit.Bundle {
			a := makeAddon(name, "0.0.1")
			a.Workflow = wf
			return a
		}
		order1 := []kit.Bundle{
			mkAddon("ux", nil),
			mkAddon("monorepo", map[bundle.WorkflowStage]string{bundle.WorkflowGate2: "- Monorepo gate2.", bundle.WorkflowGate3Audit: "- Monorepo audit."}),
			mkAddon("fx", map[bundle.WorkflowStage]string{bundle.WorkflowGate3Audit: "- Fx audit."}),
			mkAddon("openapi-ogen", map[bundle.WorkflowStage]string{bundle.WorkflowGate2: "- OpenAPI gate2.", bundle.WorkflowGate3Audit: "- OpenAPI audit."}),
		}
		order2 := []kit.Bundle{order1[3], order1[1], order1[0], order1[2]}

		d1, d2 := t.TempDir(), t.TempDir()
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: d1, Style: style, Addons: order1}); err != nil {
			t.Fatalf("Install order1: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: d2, Style: style, Addons: order2}); err != nil {
			t.Fatalf("Install order2: %v", err)
		}
		for _, name := range bundle.ReservedSkillNames() {
			c1 := readFileMust(t, filepath.Join(d1, ".agents", "skills", name, "SKILL.md"))
			c2 := readFileMust(t, filepath.Join(d2, ".agents", "skills", name, "SKILL.md"))
			if c1 != c2 {
				t.Fatalf("%s differs across addon input orders", name)
			}
		}

		oracle := readFileMust(t, filepath.Join(d1, ".agents", "skills", "eventsalsa-oracle", "SKILL.md"))
		idxStyle := strings.Index(oracle, "### Style: timba")
		idxFx := strings.Index(oracle, "### Add-on: fx")
		idxMono := strings.Index(oracle, "### Add-on: monorepo")
		idxOapi := strings.Index(oracle, "### Add-on: openapi-ogen")
		if idxStyle <= 0 || idxStyle >= idxFx || idxFx >= idxMono || idxMono >= idxOapi {
			t.Fatalf("unexpected precedence order in oracle: style=%d fx=%d mono=%d oapi=%d", idxStyle, idxFx, idxMono, idxOapi)
		}
		if strings.Contains(oracle, "### Add-on: ux") {
			t.Fatalf("addon without gate3-audit hook must not appear in oracle")
		}
	})

	t.Run("K-H3 empty stage sections omitted cleanly", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("plain", "0.0.1")}); err != nil {
			t.Fatalf("Install: %v", err)
		}
		cfg := readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-configure", "SKILL.md"))
		if strings.Contains(cfg, "Active Style & Add-On Configuration Hooks") || strings.Contains(cfg, "### Style:") || strings.Contains(cfg, "### Add-on:") || strings.Contains(cfg, "<!-- HOOK:") {
			t.Fatalf("unexpected empty hook heading or leftover placeholder in configure:\n%s", cfg)
		}
		sdd := readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md"))
		if strings.Contains(sdd, "#### Style:") || strings.Contains(sdd, "#### Add-on:") || strings.Contains(sdd, "<!-- HOOK:") {
			t.Fatalf("unexpected empty hook heading or leftover placeholder in sdd:\n%s", sdd)
		}
	})

	t.Run("K-H4 removing addon recompiles canonical skills and preserves unmanaged notes", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		profile := "# Project Profile\n\nCustom project gates.\n"
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(profile), 0o600); err != nil {
			t.Fatalf("seed AGENTS.md: %v", err)
		}
		customDir := filepath.Join(dir, ".agents", "skills", "my-skill")
		if err := os.MkdirAll(customDir, 0o750); err != nil {
			t.Fatalf("mkdir custom: %v", err)
		}
		if err := os.WriteFile(filepath.Join(customDir, "SKILL.md"), []byte("# Mine\n"), 0o600); err != nil {
			t.Fatalf("write custom: %v", err)
		}

		style := makeStyle("timba", "0.0.1")
		addon := makeAddon("fx", "0.0.1")
		addon.Workflow = map[bundle.WorkflowStage]string{bundle.WorkflowGate3Audit: "- FX_AUDIT_MARKER"}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Addons: []kit.Bundle{addon}, Targets: []kit.Target{kit.TargetClaude}}); err != nil {
			t.Fatalf("Install with fx: %v", err)
		}
		if !strings.Contains(readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-oracle", "SKILL.md")), "FX_AUDIT_MARKER") {
			t.Fatal("expected FX_AUDIT_MARKER after install")
		}

		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Targets: []kit.Target{kit.TargetClaude}}); err != nil {
			t.Fatalf("Install without fx: %v", err)
		}
		if strings.Contains(readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-oracle", "SKILL.md")), "FX_AUDIT_MARKER") {
			t.Fatal("expected FX_AUDIT_MARKER stripped after removing fx")
		}
		if !strings.HasPrefix(readFileMust(t, filepath.Join(dir, "AGENTS.md")), profile) {
			t.Fatal("expected unmanaged AGENTS.md profile preserved")
		}
		if readFileMust(t, filepath.Join(customDir, "SKILL.md")) != "# Mine\n" {
			t.Fatal("expected custom skill preserved")
		}
	})

	t.Run("K-H5 idempotent second install and K-H7 disabling claude target removes canonical symlinks", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		style := makeStyle("timba", "0.0.1")
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Targets: []kit.Target{kit.TargetClaude}}); err != nil {
			t.Fatalf("first Install: %v", err)
		}
		actions2, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Targets: []kit.Target{kit.TargetClaude}})
		if err != nil {
			t.Fatalf("second Install: %v", err)
		}
		for _, a := range actions2 {
			if a.Status != "unchanged" {
				t.Errorf("expected unchanged, got %s %s", a.Status, a.Path)
			}
		}

		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Targets: nil}); err != nil {
			t.Fatalf("Install without claude: %v", err)
		}
		for _, name := range bundle.ReservedSkillNames() {
			if _, err := os.Lstat(filepath.Join(dir, ".claude", "skills", name)); !os.IsNotExist(err) {
				t.Errorf("expected .claude/skills/%s removed, err=%v", name, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
			t.Errorf("expected CLAUDE.md removed, err=%v", err)
		}
	})

	t.Run("K-H6 dry-run on fresh and existing directories writes nothing", func(t *testing.T) {
		t.Parallel()
		fresh := t.TempDir()
		actions, err := kit.Install(kit.InstallOptions{ProjectDir: fresh, Style: makeStyle("timba", "0.0.1"), Targets: []kit.Target{kit.TargetClaude}, DryRun: true})
		if err != nil || len(actions) == 0 {
			t.Fatalf("fresh dry-run: actions=%d err=%v", len(actions), err)
		}
		ents, err := os.ReadDir(fresh)
		if err != nil || len(ents) != 0 {
			t.Fatalf("fresh dry-run created entries: %v err=%v", ents, err)
		}

		existing := t.TempDir()
		style := makeStyle("timba", "0.0.1")
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: existing, Style: style}); err != nil {
			t.Fatalf("seed existing: %v", err)
		}
		style.Workflow = map[bundle.WorkflowStage]string{bundle.WorkflowGate1: "- New dry-run hook"}
		actions, err = kit.Install(kit.InstallOptions{ProjectDir: existing, Style: style, DryRun: true})
		if err != nil {
			t.Fatalf("existing dry-run: %v", err)
		}
		foundUpdated := false
		for _, a := range actions {
			if strings.HasSuffix(a.Path, filepath.Join("eventsalsa-sdd", "SKILL.md")) && a.Status == "updated" {
				foundUpdated = true
			}
		}
		if !foundUpdated {
			t.Fatalf("expected eventsalsa-sdd SKILL.md marked updated in dry-run, got %+v", actions)
		}
		if strings.Contains(readFileMust(t, filepath.Join(existing, ".agents", "skills", "eventsalsa-sdd", "SKILL.md")), "New dry-run hook") {
			t.Fatal("dry-run mutated existing eventsalsa-sdd SKILL.md")
		}
	})
}

func TestCanonicalWorkflow_FailuresEdgesAndSecurity(t *testing.T) {
	t.Parallel()

	t.Run("K-F1 reserved canonical skill passed programmatically rejected", func(t *testing.T) {
		t.Parallel()
		for _, reserved := range bundle.ReservedSkillNames() {
			dir := t.TempDir()
			style := makeStyle("timba", "0.0.1", kit.Skill{Name: reserved, Description: "bad", Content: "---\nname: " + reserved + "\ndescription: bad\n---\n"})
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style}); err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("style reserved %s: got %v", reserved, err)
			}
			addon := makeAddon("x", "0.0.1", kit.Skill{Name: reserved, Description: "bad", Content: "---\nname: " + reserved + "\ndescription: bad\n---\n"})
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1"), Addons: []kit.Bundle{addon}}); err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("addon reserved %s: got %v", reserved, err)
			}
		}
	})

	t.Run("K-F2 unknown WorkflowStage or empty hook rejected", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s1 := makeStyle("timba", "0.0.1")
		s1.Workflow = map[bundle.WorkflowStage]string{"gate99": "- bad"}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: s1}); err == nil || !strings.Contains(err.Error(), "unknown workflow stage") {
			t.Fatalf("expected unknown workflow stage error, got %v", err)
		}
		s2 := makeStyle("timba", "0.0.1")
		s2.Workflow = map[bundle.WorkflowStage]string{bundle.WorkflowGate1: "   \n\t "}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: s2}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("expected empty workflow hook error, got %v", err)
		}
	})

	t.Run("K-F3 invalid skill name and reference key rejected", func(t *testing.T) {
		t.Parallel()
		for _, badSkill := range []string{"../evil", "a/b", "BadCase"} {
			s := makeStyle("timba", "0.0.1", kit.Skill{Name: badSkill, Description: "bad"})
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: t.TempDir(), Style: s}); err == nil || !strings.Contains(err.Error(), "invalid skill name") {
				t.Fatalf("bad skill %q: got %v", badSkill, err)
			}
		}
		for _, badRef := range []string{"../escape.md", "references/sub/a.md", "references/a.txt", "references/../a.md"} {
			s := makeStyle("timba", "0.0.1", kit.Skill{
				Name:       "eventsalsa-alpha",
				References: map[string]string{badRef: "bad"},
			})
			if _, err := kit.Install(kit.InstallOptions{ProjectDir: t.TempDir(), Style: s}); err == nil {
				t.Fatalf("expected error for bad reference key %q, got nil", badRef)
			}
		}
	})

	t.Run("K-E1 CRLF normalization and K-E2 literal placeholder/marker strings preserved non-recursively", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		style := makeStyle("timba", "0.0.1")
		style.Workflow = map[bundle.WorkflowStage]string{
			bundle.WorkflowGate1: "\r\n\r\n- Literal <!-- HOOK:gate2 --> and {{ .Style }} and <!-- eventsalsa-kit:end -->\r\n\r\n",
			bundle.WorkflowGate2: "- Real gate2 line\r\n",
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style}); err != nil {
			t.Fatalf("Install: %v", err)
		}
		sdd := readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd", "SKILL.md"))
		if strings.Contains(sdd, "\r") {
			t.Fatal("expected CRLF normalized to LF")
		}
		if strings.Contains(sdd, "\n\n\n") {
			t.Fatal("expected no triple blank lines")
		}
		if !strings.HasSuffix(sdd, "\n") || strings.HasSuffix(sdd, "\n\n") {
			t.Fatal("expected single trailing newline")
		}
		if !strings.Contains(sdd, "Literal <!-- HOOK:gate2 --> and {{ .Style }} and <!-- eventsalsa-kit:end -->") {
			t.Fatalf("expected literal tokens preserved verbatim:\n%s", sdd)
		}
		if strings.Count(sdd, "Real gate2 line") != 1 {
			t.Fatalf("expected gate2 expanded exactly once (non-recursively):\n%s", sdd)
		}
		// AGENTS.md marker pairing remains valid on re-install.
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style}); err != nil {
			t.Fatalf("second Install failed: %v", err)
		}
	})

	t.Run("K-E3 configure hook mentioning managedHeader and markers stamps header and stays idempotent", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		style := makeStyle("timba", "0.0.1")
		style.Workflow = map[bundle.WorkflowStage]string{
			bundle.WorkflowConfigure: "- Mentions <!-- managed-by: eventsalsa.dev/kit --> and <!-- eventsalsa-kit:begin --> in prose.",
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style}); err != nil {
			t.Fatalf("first Install: %v", err)
		}
		cfg := readFileMust(t, filepath.Join(dir, ".agents", "skills", "eventsalsa-configure", "SKILL.md"))
		assertManagedHeaderAfterFrontmatter(t, cfg)
		actions2, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style})
		if err != nil {
			t.Fatalf("second Install: %v", err)
		}
		for _, a := range actions2 {
			if a.Status != "unchanged" {
				t.Errorf("expected unchanged, got %s %s", a.Status, a.Path)
			}
		}
	})

	t.Run("K-E4 malformed AGENTS.md writes zero canonical skills or lockfile", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("<!-- eventsalsa-kit:begin -->\nunclosed\n"), 0o600); err != nil {
			t.Fatalf("seed AGENTS.md: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1")}); err == nil {
			t.Fatal("expected error for malformed AGENTS.md")
		}
		for _, absent := range []string{".eventsalsa", ".agents"} {
			if _, err := os.Lstat(filepath.Join(dir, absent)); !os.IsNotExist(err) {
				t.Errorf("expected %s absent after malformed AGENTS.md failure, err=%v", absent, err)
			}
		}
	})

	t.Run("K-S1 unmanaged skill or reference file refuses overwrite atomically", func(t *testing.T) {
		t.Parallel()
		for _, rel := range []string{
			filepath.Join(".agents", "skills", "eventsalsa-sdd", "SKILL.md"),
			filepath.Join(".agents", "skills", "eventsalsa-configure", "SKILL.md"),
			filepath.Join(".agents", "skills", "eventsalsa-oracle", "SKILL.md"),
			filepath.Join(".agents", "skills", "eventsalsa-alpha", "SKILL.md"),
			filepath.Join(".agents", "skills", "eventsalsa-alpha", "references", "alpha.md"),
		} {
			t.Run(rel, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				target := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				const userBody = "# User Owned File\n"
				if err := os.WriteFile(target, []byte(userBody), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
				_, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1")})
				if err == nil || !strings.Contains(err.Error(), "unmanaged file") {
					t.Fatalf("expected unmanaged file refusal for %s, got %v", rel, err)
				}
				if readFileMust(t, target) != userBody {
					t.Fatalf("unmanaged file %s was modified", rel)
				}
				for _, absent := range []string{"AGENTS.md", kit.LockfileName} {
					if _, sErr := os.Lstat(filepath.Join(dir, absent)); !os.IsNotExist(sErr) {
						t.Errorf("atomic failure violated: %s was created (err=%v)", absent, sErr)
					}
				}
			})
		}
	})

	t.Run("K-S2 symlinks at managed paths fail closed atomically", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name  string
			setup func(t *testing.T, dir, outside string)
		}{
			{
				"symlink at .agents/skills/eventsalsa-sdd",
				func(t *testing.T, dir, outside string) {
					p := filepath.Join(dir, ".agents", "skills")
					if err := os.MkdirAll(p, 0o750); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.Symlink(outside, filepath.Join(p, "eventsalsa-sdd")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
			{
				"symlink at .agents/skills/eventsalsa-sdd/SKILL.md",
				func(t *testing.T, dir, outside string) {
					p := filepath.Join(dir, ".agents", "skills", "eventsalsa-sdd")
					if err := os.MkdirAll(p, 0o750); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.Symlink(filepath.Join(outside, "f.md"), filepath.Join(p, "SKILL.md")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
			{
				"symlink at .agents/skills",
				func(t *testing.T, dir, outside string) {
					p := filepath.Join(dir, ".agents")
					if err := os.MkdirAll(p, 0o750); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.Symlink(outside, filepath.Join(p, "skills")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
			{
				"symlink at .agents",
				func(t *testing.T, dir, outside string) {
					if err := os.Symlink(outside, filepath.Join(dir, ".agents")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
			{
				"symlink at .claude/skills/eventsalsa-sdd pointing outside",
				func(t *testing.T, dir, outside string) {
					p := filepath.Join(dir, ".claude", "skills")
					if err := os.MkdirAll(p, 0o750); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.Symlink(outside, filepath.Join(p, "eventsalsa-sdd")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
			{
				"symlink at .eventsalsa",
				func(t *testing.T, dir, outside string) {
					if err := os.Symlink(filepath.Join(outside, ".eventsalsa"), filepath.Join(dir, ".eventsalsa")); err != nil {
						t.Fatalf("symlink: %v", err)
					}
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				outside := t.TempDir()
				tc.setup(t, dir, outside)
				if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1"), Targets: []kit.Target{kit.TargetClaude}}); err == nil {
					t.Fatalf("%s: expected error, got nil", tc.name)
				}
				if _, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
					t.Fatalf("%s: atomic failure violated; AGENTS.md was written", tc.name)
				}
			})
		}
	})

	t.Run("K-S3 unmanaged dir at .claude/skills/eventsalsa-sdd fails closed atomically", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		unmanaged := filepath.Join(dir, ".claude", "skills", "eventsalsa-sdd")
		if err := os.MkdirAll(unmanaged, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		userFile := filepath.Join(unmanaged, "SKILL.md")
		if err := os.WriteFile(userFile, []byte("# Custom Claude Skill\n"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if _, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1"), Targets: []kit.Target{kit.TargetClaude}}); err == nil || !strings.Contains(err.Error(), "not solely kit-managed") {
			t.Fatalf("expected not solely kit-managed error, got %v", err)
		}
		if readFileMust(t, userFile) != "# Custom Claude Skill\n" {
			t.Fatal("unmanaged claude dir was modified")
		}
		if _, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
			t.Fatal("atomic failure violated: AGENTS.md was written")
		}
	})
}
