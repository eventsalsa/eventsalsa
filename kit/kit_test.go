package kit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
	"eventsalsa.dev/kit/bundle"
)

func makeStyle(name, ver string, skills ...kit.Skill) kit.Bundle {
	if len(skills) == 0 {
		skills = []kit.Skill{
			{
				Name:        "eventsalsa-alpha",
				Description: "Alpha skill",
				Content:     "---\nname: eventsalsa-alpha\ndescription: Alpha skill\n---\n\n# Alpha\n",
				References: map[string]string{
					"references/alpha.md": "# Alpha Reference\n",
				},
			},
		}
	}
	return kit.Bundle{
		Kind:        bundle.KindStyle,
		Name:        name,
		Version:     ver,
		Description: "Test style",
		Source:      kit.SourceRegistry,
		SHA256:      strings.Repeat("a", 64),
		Rules:       "# Rules for " + name + "\n\nKeep invariants strict.",
		Skills:      skills,
	}
}

func makeAddon(name, ver string, skills ...kit.Skill) kit.Bundle {
	if len(skills) == 0 {
		skills = []kit.Skill{
			{
				Name:        "eventsalsa-" + name,
				Description: name + " skill",
				Content:     "---\nname: eventsalsa-" + name + "\ndescription: " + name + " skill\n---\n\n# " + name + "\n",
			},
		}
	}
	return kit.Bundle{
		Kind:        bundle.KindAddon,
		Name:        name,
		Version:     ver,
		Description: "Test addon " + name,
		Source:      kit.SourceRegistry,
		SHA256:      strings.Repeat("b", 64),
		Skills:      skills,
	}
}

func TestInstall_IdempotentAndClaudeTarget(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	style := makeStyle("timba", "0.0.1")
	addon := makeAddon("guided-review", "0.0.1")

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Style:      style,
		Addons:     []kit.Bundle{addon},
		Targets:    []kit.Target{kit.TargetClaude},
	})
	if err != nil {
		t.Fatalf("first Install: %v", err)
	}
	if len(actions) == 0 {
		t.Fatal("expected file actions on first install")
	}

	// Verify .eventsalsa written strictly.
	lf, err := kit.ReadLockfile(dir)
	if err != nil {
		t.Fatalf("ReadLockfile: %v", err)
	}
	if lf.SchemaVersion != 1 || lf.Style.Name != "timba" || lf.Style.Version != "0.0.1" {
		t.Fatalf("unexpected lockfile style: %+v", lf)
	}
	if len(lf.Addons) != 1 || lf.Addons[0].Name != "guided-review" {
		t.Fatalf("unexpected lockfile addons: %+v", lf.Addons)
	}
	if len(lf.Targets) != 1 || lf.Targets[0] != kit.TargetClaude {
		t.Fatalf("unexpected lockfile targets: %+v", lf.Targets)
	}

	// Verify AGENTS.md has no legacy add-on marker.
	agentsBytes, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if strings.Contains(string(agentsBytes), "eventsalsa-kit-addons") {
		t.Fatalf("unexpected legacy marker in AGENTS.md")
	}

	// Verify CLAUDE.md and .claude/skills symlinks.
	claudeTarget, err := os.Readlink(filepath.Join(dir, "CLAUDE.md"))
	if err != nil || claudeTarget != "AGENTS.md" {
		t.Fatalf("CLAUDE.md symlink = (%q, %v), want AGENTS.md", claudeTarget, err)
	}
	for _, skillName := range []string{"eventsalsa-alpha", "eventsalsa-guided-review"} {
		got, sErr := os.Readlink(filepath.Join(dir, ".claude", "skills", skillName))
		want := "../../.agents/skills/" + skillName
		if sErr != nil || got != want {
			t.Fatalf(".claude/skills/%s symlink = (%q, %v), want %q", skillName, got, sErr, want)
		}
	}

	// Second install must be completely unchanged.
	actions2, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Style:      style,
		Addons:     []kit.Bundle{addon},
		Targets:    []kit.Target{kit.TargetClaude},
	})
	if err != nil {
		t.Fatalf("second Install: %v", err)
	}
	for _, act := range actions2 {
		if act.Status != "unchanged" {
			t.Errorf("expected unchanged on second install, got %s %s", act.Status, act.Path)
		}
	}
}

func TestInstall_DynamicCleanupPreservesCustomSkillsAndRemovesStaleManaged(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Seed a user-authored custom skill + symlink pointing elsewhere.
	customSkillDir := filepath.Join(dir, ".agents", "skills", "my-custom-skill")
	if err := os.MkdirAll(customSkillDir, 0o750); err != nil {
		t.Fatalf("mkdir custom skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(customSkillDir, "SKILL.md"), []byte("---\nname: my-custom-skill\ndescription: user skill\n---\n\n# Mine\n"), 0o600); err != nil {
		t.Fatalf("write custom skill: %v", err)
	}
	customClaudeDir := filepath.Join(dir, ".claude", "skills")
	if err := os.MkdirAll(customClaudeDir, 0o750); err != nil {
		t.Fatalf("mkdir claude skills: %v", err)
	}
	if err := os.Symlink("../other/my-custom-skill", filepath.Join(customClaudeDir, "my-custom-skill")); err != nil {
		t.Fatalf("symlink custom skill: %v", err)
	}

	// Install style with alpha + beta (with ref) + addon fx.
	styleV1 := makeStyle("timba", "0.0.1",
		kit.Skill{
			Name:        "eventsalsa-alpha",
			Description: "Alpha",
			Content:     "---\nname: eventsalsa-alpha\ndescription: Alpha\n---\n",
			References: map[string]string{
				"references/old.md":  "# Old ref\n",
				"references/keep.md": "# Keep ref\n",
			},
		},
		kit.Skill{
			Name:        "eventsalsa-beta",
			Description: "Beta",
			Content:     "---\nname: eventsalsa-beta\ndescription: Beta\n---\n",
			References: map[string]string{
				"references/beta.md": "# Beta ref\n",
			},
		},
	)
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Style:      styleV1,
		Addons:     []kit.Bundle{makeAddon("fx", "0.0.1")},
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("Install v1: %v", err)
	}

	// Upgrade to style v2 without beta and without old.md, and drop addon fx.
	styleV2 := makeStyle("timba", "0.0.2",
		kit.Skill{
			Name:        "eventsalsa-alpha",
			Description: "Alpha v2",
			Content:     "---\nname: eventsalsa-alpha\ndescription: Alpha v2\n---\n",
			References: map[string]string{
				"references/keep.md": "# Keep ref v2\n",
			},
		},
	)
	if _, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Style:      styleV2,
		Targets:    []kit.Target{kit.TargetClaude},
	}); err != nil {
		t.Fatalf("Install v2: %v", err)
	}

	// Stale managed skills, references, and symlinks must be gone.
	for _, absent := range []string{
		filepath.Join(dir, ".agents", "skills", "eventsalsa-beta"),
		filepath.Join(dir, ".agents", "skills", "eventsalsa-fx"),
		filepath.Join(dir, ".agents", "skills", "eventsalsa-alpha", "references", "old.md"),
		filepath.Join(dir, ".claude", "skills", "eventsalsa-beta"),
		filepath.Join(dir, ".claude", "skills", "eventsalsa-fx"),
	} {
		if _, err := os.Lstat(absent); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed, got err=%v", absent, err)
		}
	}

	// Active skill and user custom skill + symlink must remain intact.
	for _, present := range []string{
		filepath.Join(dir, ".agents", "skills", "eventsalsa-alpha", "SKILL.md"),
		filepath.Join(dir, ".agents", "skills", "eventsalsa-alpha", "references", "keep.md"),
		filepath.Join(customSkillDir, "SKILL.md"),
		filepath.Join(customClaudeDir, "my-custom-skill"),
	} {
		if _, err := os.Lstat(present); err != nil {
			t.Errorf("expected %s to remain present, got err=%v", present, err)
		}
	}
}

func TestInstall_RejectsSkillCollisionAndSymlinkEscape(t *testing.T) {
	t.Parallel()

	t.Run("rejects skill collision across style and addon", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		style := makeStyle("timba", "0.0.1", kit.Skill{
			Name:        "shared-skill",
			Description: "From style",
			Content:     "---\nname: shared-skill\ndescription: From style\n---\n",
		})
		addon := makeAddon("extra", "0.0.1", kit.Skill{
			Name:        "shared-skill",
			Description: "From addon",
			Content:     "---\nname: shared-skill\ndescription: From addon\n---\n",
		})
		_, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: style, Addons: []kit.Bundle{addon}})
		if err == nil || !strings.Contains(err.Error(), "skill name collision") {
			t.Fatalf("expected skill name collision error, got %v", err)
		}
	})

	t.Run("rejects symlink escape for AGENTS.md", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.md")
		if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "AGENTS.md")); err != nil {
			t.Fatalf("symlink AGENTS.md: %v", err)
		}
		_, err := kit.Install(kit.InstallOptions{ProjectDir: dir, Style: makeStyle("timba", "0.0.1")})
		if err == nil || !strings.Contains(err.Error(), "refusing to follow symlink") {
			t.Fatalf("expected symlink refusal error, got %v", err)
		}
	})
}

func TestInstall_DryRunDoesNotWriteLockfileOrFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: dir,
		Style:      makeStyle("timba", "0.0.1"),
		Targets:    []kit.Target{kit.TargetClaude},
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("Install dry-run: %v", err)
	}
	if len(actions) == 0 {
		t.Fatal("expected dry-run actions")
	}
	for _, mustNotExist := range []string{kit.LockfileName, "AGENTS.md", "CLAUDE.md", ".agents"} {
		if _, err := os.Lstat(filepath.Join(dir, mustNotExist)); !os.IsNotExist(err) {
			t.Errorf("dry-run must not create %s, got err=%v", mustNotExist, err)
		}
	}
}

func TestLockfile_StrictValidation(t *testing.T) {
	t.Parallel()

	validSHA := strings.Repeat("a", 64)
	validRegistry := `{
  "schema_version": 1,
  "style": { "name": "timba", "version": "0.0.1", "sha256": "` + validSHA + `" },
  "addons": [
    { "name": "guided-review", "version": "0.0.1", "sha256": "` + strings.Repeat("b", 64) + `" }
  ],
  "targets": ["claude"]
}`
	lf, err := kit.ParseLockfile([]byte(validRegistry))
	if err != nil {
		t.Fatalf("ParseLockfile valid registry: %v", err)
	}
	if lf.Style.EffectiveSource() != kit.SourceRegistry {
		t.Fatalf("expected registry source, got %q", lf.Style.EffectiveSource())
	}

	validLocal := `{
  "schema_version": 1,
  "style": { "name": "timba", "version": "local", "source": "local", "path": "./styles/timba" }
}`
	if _, err := kit.ParseLockfile([]byte(validLocal)); err != nil {
		t.Fatalf("ParseLockfile valid local: %v", err)
	}

	badCases := []struct {
		name string
		raw  string
	}{
		{"unknown field", `{"schema_version":1,"style":{"name":"timba","version":"0.0.1","sha256":"` + validSHA + `"},"extra":1}`},
		{"wrong schema version", `{"schema_version":2,"style":{"name":"timba","version":"0.0.1","sha256":"` + validSHA + `"}}`},
		{"missing sha256 on registry", `{"schema_version":1,"style":{"name":"timba","version":"0.0.1"}}`},
		{"sha256 on local", `{"schema_version":1,"style":{"name":"timba","version":"local","source":"local","path":"./x","sha256":"` + validSHA + `"}}`},
		{"missing path on local", `{"schema_version":1,"style":{"name":"timba","version":"local","source":"local"}}`},
		{"duplicate addon", `{"schema_version":1,"style":{"name":"timba","version":"0.0.1","sha256":"` + validSHA + `"},"addons":[{"name":"fx","version":"0.0.1","sha256":"` + validSHA + `"},{"name":"fx","version":"0.0.2","sha256":"` + validSHA + `"}]}`},
		{"unknown target", `{"schema_version":1,"style":{"name":"timba","version":"0.0.1","sha256":"` + validSHA + `"},"targets":["cursor"]}`},
		{"trailing json", validRegistry + "{}"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := kit.ParseLockfile([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
