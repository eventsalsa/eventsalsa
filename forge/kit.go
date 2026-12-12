package forge

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed assets/rules/eventsalsa.md assets/skills/*/SKILL.md
var assetsFS embed.FS

// Target identifies a supported AI coding assistant or editor rules format.
type Target string

const (
	// TargetAgentsMD manages the shared AGENTS.md root instruction block.
	TargetAgentsMD Target = "agents-md"
	// TargetAntigravity installs .agents/rules/eventsalsa.md and .agents/skills/*/SKILL.md.
	TargetAntigravity Target = "antigravity"
	// TargetClaude manages CLAUDE.md and .claude/skills/*/SKILL.md.
	TargetClaude Target = "claude"
	// TargetCursor installs .cursor/rules/eventsalsa.mdc.
	TargetCursor Target = "cursor"
	// TargetZed manages the root .rules instruction block for Zed.
	TargetZed Target = "zed"
)

const (
	beginMarker   = "<!-- eventsalsa-forge:begin -->"
	endMarker     = "<!-- eventsalsa-forge:end -->"
	managedHeader = "<!-- managed-by: eventsalsa.dev/forge -->"
	cursorBanner  = "---\ndescription: Eventsalsa DDD, Event Sourcing & Clean Architecture Rules\nalwaysApply: true\n---\n\n"
)

// Skill describes one embedded agent skill bundled inside eventsalsa.dev/forge.
type Skill struct {
	Name        string
	Description string
	Content     string
}

// InstallOptions configures where and how embedded AI Factory rules and skills are installed.
type InstallOptions struct {
	ProjectDir string
	Targets    []Target
	DryRun     bool
}

// FileAction describes the result of writing or checking one managed file.
type FileAction struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// AllTargets returns every supported target in deterministic order.
func AllTargets() []Target {
	return []Target{
		TargetAgentsMD,
		TargetAntigravity,
		TargetClaude,
		TargetCursor,
		TargetZed,
	}
}

// ParseTargets parses a comma-separated list of target identifiers ("all" expands to AllTargets).
func ParseTargets(csv string) ([]Target, error) {
	trimmed := strings.TrimSpace(csv)
	if trimmed == "" || strings.EqualFold(trimmed, "all") {
		return AllTargets(), nil
	}
	parts := strings.Split(trimmed, ",")
	seen := make(map[Target]bool, len(parts))
	out := make([]Target, 0, len(parts))
	for _, raw := range parts {
		t := Target(strings.ToLower(strings.TrimSpace(raw)))
		if !isValidTarget(t) {
			return nil, fmt.Errorf("forge: unknown target %q (want agents-md, antigravity, claude, cursor, zed, or all)", raw)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// DetectInstalledTargets inspects projectDir and returns targets that appear previously configured.
func DetectInstalledTargets(projectDir string) []Target {
	root := cleanProjectDir(projectDir)
	checks := []struct {
		target Target
		probe  string
	}{
		{TargetAgentsMD, filepath.Join(root, "AGENTS.md")},
		{TargetAntigravity, filepath.Join(root, ".agents", "rules", "eventsalsa.md")},
		{TargetClaude, filepath.Join(root, "CLAUDE.md")},
		{TargetCursor, filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc")},
		{TargetZed, filepath.Join(root, ".rules")},
	}
	var found []Target
	for _, ch := range checks {
		if _, err := os.Stat(ch.probe); err == nil {
			found = append(found, ch.target)
		}
	}
	if len(found) == 0 {
		return AllTargets()
	}
	return found
}

// RulesContent returns the embedded authoritative Eventsalsa rules markdown document.
func RulesContent() (string, error) {
	data, err := assetsFS.ReadFile("assets/rules/eventsalsa.md")
	if err != nil {
		return "", fmt.Errorf("forge: read embedded rules: %w", err)
	}
	return string(data), nil
}

// Skills returns all embedded Eventsalsa agent skills sorted by skill name.
func Skills() ([]Skill, error) {
	entries, err := fs.ReadDir(assetsFS, "assets/skills")
	if err != nil {
		return nil, fmt.Errorf("forge: list embedded skills: %w", err)
	}
	skills := make([]Skill, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, rErr := assetsFS.ReadFile("assets/skills/" + ent.Name() + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("forge: read skill %s: %w", ent.Name(), rErr)
		}
		content := string(raw)
		skills = append(skills, Skill{
			Name:        ent.Name(),
			Description: extractFrontmatterField(content, "description"),
			Content:     content,
		})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, nil
}

// Install renders and writes embedded rules and skills into opts.ProjectDir idempotently.
func Install(opts InstallOptions) ([]FileAction, error) {
	root := cleanProjectDir(opts.ProjectDir)
	targets := opts.Targets
	if len(targets) == 0 {
		targets = AllTargets()
	}
	for _, t := range targets {
		if !isValidTarget(t) {
			return nil, fmt.Errorf("forge: unsupported target %q", t)
		}
	}

	rules, err := RulesContent()
	if err != nil {
		return nil, err
	}
	skills, err := Skills()
	if err != nil {
		return nil, err
	}

	planned := make(map[string]string)
	for _, t := range targets {
		planTargetFiles(root, t, rules, skills, planned)
	}

	paths := make([]string, 0, len(planned))
	for p := range planned {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	actions := make([]FileAction, 0, len(paths))
	for _, p := range paths {
		act, applyErr := applyManagedFile(p, planned[p], opts.DryRun)
		if applyErr != nil {
			return nil, applyErr
		}
		actions = append(actions, act)
	}
	return actions, nil
}

func planTargetFiles(root string, target Target, rules string, skills []Skill, out map[string]string) {
	switch target {
	case TargetAgentsMD:
		p := filepath.Join(root, "AGENTS.md")
		out[p] = renderBlockFile(p, renderCombinedBlock(rules, skills))
	case TargetZed:
		p := filepath.Join(root, ".rules")
		out[p] = renderBlockFile(p, renderCombinedBlock(rules, skills))
	case TargetClaude:
		p := filepath.Join(root, "CLAUDE.md")
		out[p] = renderBlockFile(p, renderCombinedBlock(rules, skills))
		for i := range skills {
			sp := filepath.Join(root, ".claude", "skills", skills[i].Name, "SKILL.md")
			out[sp] = stampSkillContent(skills[i].Content)
		}
	case TargetAntigravity:
		rp := filepath.Join(root, ".agents", "rules", "eventsalsa.md")
		out[rp] = managedHeader + "\n\n" + rules
		for i := range skills {
			sp := filepath.Join(root, ".agents", "skills", skills[i].Name, "SKILL.md")
			out[sp] = stampSkillContent(skills[i].Content)
		}
	case TargetCursor:
		cp := filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc")
		out[cp] = cursorBanner + managedHeader + "\n\n" + rules
	}
}

func renderCombinedBlock(rules string, skills []Skill) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rules))
	b.WriteString("\n\n## Installed Eventsalsa Skills\n\n")
	b.WriteString("Use the workflow guides below (or invoke `.agents/skills` / `.claude/skills` when available):\n\n")
	for i := range skills {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", skills[i].Name, skills[i].Description)
	}
	return b.String()
}

func renderBlockFile(path, body string) string {
	fenced := beginMarker + "\n" + strings.TrimSpace(body) + "\n" + endMarker
	// #nosec G304 -- target path derived from caller ProjectDir
	//nolint:gosec // G304: target path derived from caller ProjectDir
	existingBytes, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fenced + "\n"
		}
		return fenced + "\n"
	}
	existing := string(existingBytes)
	startIdx := strings.Index(existing, beginMarker)
	endIdx := strings.Index(existing, endMarker)
	if startIdx >= 0 && endIdx >= startIdx {
		before := existing[:startIdx]
		after := existing[endIdx+len(endMarker):]
		return before + fenced + after
	}
	trimmed := strings.TrimRight(existing, "\n")
	if trimmed == "" {
		return fenced + "\n"
	}
	return trimmed + "\n\n" + fenced + "\n"
}

func stampSkillContent(content string) string {
	if strings.Contains(content, managedHeader) {
		return content
	}
	if strings.HasPrefix(content, "---\n") {
		if restIdx := strings.Index(content[4:], "\n---"); restIdx >= 0 {
			split := 4 + restIdx + len("\n---")
			head := content[:split]
			tail := strings.TrimLeft(content[split:], "\n")
			return head + "\n" + managedHeader + "\n\n" + tail
		}
	}
	return managedHeader + "\n\n" + content
}

func applyManagedFile(path, want string, dryRun bool) (FileAction, error) {
	clean := filepath.Clean(path)
	// #nosec G304 -- caller project directory file path
	//nolint:gosec // G304: caller project directory file path
	existing, err := os.ReadFile(clean)
	status := "created"
	if err == nil {
		if string(existing) == want {
			return FileAction{Path: clean, Status: "unchanged"}, nil
		}
		status = "updated"
	} else if !errors.Is(err, os.ErrNotExist) {
		return FileAction{}, fmt.Errorf("forge: read %s: %w", clean, err)
	}

	if dryRun {
		return FileAction{Path: clean, Status: status}, nil
	}
	// #nosec G301,G703 -- caller project directory
	//nolint:gosec // G301,G703: caller project directory
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return FileAction{}, fmt.Errorf("forge: mkdir %s: %w", filepath.Dir(clean), mkErr)
	}
	// #nosec G306,G703 -- markdown instructions and skill definitions readable by editors/CLI
	//nolint:gosec // G306,G703: markdown instructions and skill definitions
	if wErr := os.WriteFile(clean, []byte(want), 0o600); wErr != nil {
		return FileAction{}, fmt.Errorf("forge: write %s: %w", clean, wErr)
	}
	return FileAction{Path: clean, Status: status}, nil
}

func extractFrontmatterField(md, field string) string {
	if !strings.HasPrefix(md, "---\n") {
		return ""
	}
	end := strings.Index(md[4:], "\n---")
	if end < 0 {
		return ""
	}
	header := md[4 : 4+end]
	prefix := field + ":"
	for _, line := range strings.Split(header, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, prefix) {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, prefix)), `"'`)
		}
	}
	return ""
}

func isValidTarget(t Target) bool {
	switch t {
	case TargetAgentsMD, TargetAntigravity, TargetClaude, TargetCursor, TargetZed:
		return true
	default:
		return false
	}
}

func cleanProjectDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "."
	}
	return filepath.Clean(trimmed)
}
