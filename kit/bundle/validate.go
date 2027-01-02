package bundle

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	kebabNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	semverPattern    = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)
	refLinkPattern   = regexp.MustCompile(`\]\((references/[A-Za-z0-9._-]+\.md)\)`)
)

// ValidateSemver returns an error unless v is a strict X.Y.Z semver string with no leading "v".
func ValidateSemver(v string) error {
	if !semverPattern.MatchString(v) {
		return fmt.Errorf("invalid semver %q (expected X.Y.Z with no leading v)", v)
	}
	return nil
}

// ValidateDir validates a single style or add-on bundle directory.
func ValidateDir(dir string) (*ValidatedBundle, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve bundle dir %q: %w", dir, err)
	}
	info, err := os.Lstat(absDir)
	if err != nil {
		return nil, fmt.Errorf("stat bundle dir %q: %w", absDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("bundle dir %q must not be a symlink", absDir)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("bundle path %q is not a directory", absDir)
	}
	if walkErr := rejectSymlinks(absDir); walkErr != nil {
		return nil, walkErr
	}

	root, err := os.OpenRoot(absDir)
	if err != nil {
		return nil, fmt.Errorf("open bundle root %q: %w", absDir, err)
	}
	defer func() { _ = root.Close() }()

	cfg, err := readAndValidateConfig(root, filepath.Base(absDir))
	if err != nil {
		return nil, err
	}
	version, err := readAndValidateVersion(root)
	if err != nil {
		return nil, err
	}
	rules, err := validateRules(root, absDir, cfg.Kind)
	if err != nil {
		return nil, err
	}
	skills, err := validateSkills(root, absDir)
	if err != nil {
		return nil, err
	}
	workflow, err := validateWorkflow(root, absDir)
	if err != nil {
		return nil, err
	}

	return &ValidatedBundle{
		Dir:      absDir,
		Config:   cfg,
		Version:  version,
		Rules:    rules,
		Skills:   skills,
		Workflow: workflow,
	}, nil
}

// ValidateRoot validates every immediate bundle subdirectory under rootDir and ensures each matches wantKind.
func ValidateRoot(rootDir string, wantKind Kind) ([]*ValidatedBundle, error) {
	if wantKind != KindStyle && wantKind != KindAddon {
		return nil, fmt.Errorf("invalid expected bundle kind %q", wantKind)
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve root dir %q: %w", rootDir, err)
	}
	entries, err := os.ReadDir(absRoot)
	if err != nil {
		return nil, fmt.Errorf("read root dir %q: %w", absRoot, err)
	}

	var bundles []*ValidatedBundle
	for _, entry := range entries {
		fullPath := filepath.Join(absRoot, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("bundle root entry %q must not be a symlink", fullPath)
		}
		if !entry.IsDir() {
			continue
		}
		vb, vErr := ValidateDir(fullPath)
		if vErr != nil {
			return nil, fmt.Errorf("bundle %s: %w", entry.Name(), vErr)
		}
		if vb.Config.Kind != wantKind {
			return nil, fmt.Errorf("bundle %s has kind %q, want %q", entry.Name(), vb.Config.Kind, wantKind)
		}
		bundles = append(bundles, vb)
	}

	sort.Slice(bundles, func(i, j int) bool {
		return bundles[i].Config.Name < bundles[j].Config.Name
	})
	return bundles, nil
}

func rejectSymlinks(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			rel, relErr := filepath.Rel(root, p)
			if relErr != nil {
				rel = p
			}
			return fmt.Errorf("symlink rejected inside bundle: %s", filepath.ToSlash(rel))
		}
		return nil
	})
}

func readAndValidateConfig(root *os.Root, base string) (BundleConfig, error) {
	raw, err := root.ReadFile(BundleConfigFile)
	if err != nil {
		return BundleConfig{}, fmt.Errorf("read %s: %w", BundleConfigFile, err)
	}
	var cfg BundleConfig
	if err := decodeStrictJSON(raw, &cfg); err != nil {
		return BundleConfig{}, fmt.Errorf("parse %s: %w", BundleConfigFile, err)
	}
	if cfg.SchemaVersion != CurrentSchemaVersion {
		return BundleConfig{}, fmt.Errorf("%s schema_version = %d, want %d", BundleConfigFile, cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.Kind != KindStyle && cfg.Kind != KindAddon {
		return BundleConfig{}, fmt.Errorf("%s kind %q must be %q or %q", BundleConfigFile, cfg.Kind, KindStyle, KindAddon)
	}
	if !kebabNamePattern.MatchString(cfg.Name) {
		return BundleConfig{}, fmt.Errorf("%s name %q must be lowercase kebab-case", BundleConfigFile, cfg.Name)
	}
	if cfg.Name != base {
		return BundleConfig{}, fmt.Errorf("%s name %q does not match directory name %q", BundleConfigFile, cfg.Name, base)
	}
	if strings.TrimSpace(cfg.Description) == "" {
		return BundleConfig{}, fmt.Errorf("%s description must not be empty", BundleConfigFile)
	}
	return cfg, nil
}

func readAndValidateVersion(root *os.Root) (string, error) {
	raw, err := root.ReadFile(VersionFile)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read %s: %w", VersionFile, err)
	}
	ver := strings.TrimSpace(string(raw))
	if err := ValidateSemver(ver); err != nil {
		return "", fmt.Errorf("%s: %w", VersionFile, err)
	}
	return ver, nil
}

func validateRules(root *os.Root, absDir string, kind Kind) ([]string, error) {
	rulesDir := filepath.Join(absDir, "rules")
	info, err := os.Lstat(rulesDir)
	if err != nil {
		if os.IsNotExist(err) {
			if kind == KindStyle {
				return nil, fmt.Errorf("style bundle requires rules/eventsalsa.md")
			}
			return nil, nil
		}
		return nil, fmt.Errorf("stat rules dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("rules must be a directory")
	}

	var rules []string
	var hasEventsalsa bool
	walkErr := filepath.WalkDir(rulesDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(absDir, p)
		if rErr != nil {
			return rErr
		}
		posixRel := filepath.ToSlash(rel)
		if !strings.HasSuffix(posixRel, ".md") {
			return fmt.Errorf("rule file %s must have .md extension", posixRel)
		}
		data, rdErr := root.ReadFile(rel)
		if rdErr != nil {
			return fmt.Errorf("read rule %s: %w", posixRel, rdErr)
		}
		if err := validateTextFile(posixRel, data); err != nil {
			return fmt.Errorf("rule file %s: %w", posixRel, err)
		}
		if posixRel == "rules/eventsalsa.md" {
			hasEventsalsa = true
		}
		rules = append(rules, posixRel)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	if kind == KindStyle && !hasEventsalsa {
		return nil, fmt.Errorf("style bundle requires non-empty rules/eventsalsa.md")
	}
	sort.Strings(rules)
	return rules, nil
}

func validateSkills(root *os.Root, absDir string) ([]string, error) {
	skillsDir := filepath.Join(absDir, "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return nil, fmt.Errorf("read skills dir: %w", err)
	}

	var skills []string
	for _, entry := range entries {
		if !entry.IsDir() {
			return nil, fmt.Errorf("unexpected non-directory entry skills/%s", entry.Name())
		}
		skillName := entry.Name()
		if !kebabNamePattern.MatchString(skillName) {
			return nil, fmt.Errorf("skill directory name %q must be lowercase kebab-case", skillName)
		}
		if IsReservedSkillName(skillName) {
			return nil, fmt.Errorf(
				"skill %q is reserved for CLI-managed canonical workflow skills; contribute stage hooks via %s/*.md instead",
				skillName, WorkflowDir,
			)
		}
		if err := validateSingleSkill(root, absDir, skillName); err != nil {
			return nil, fmt.Errorf("skill %s: %w", skillName, err)
		}
		skills = append(skills, skillName)
	}
	if len(skills) == 0 {
		return nil, fmt.Errorf("bundle must contain at least one skill under skills/")
	}
	sort.Strings(skills)
	return skills, nil
}

func validateSingleSkill(root *os.Root, absDir, skillName string) error {
	skillRel := filepath.Join("skills", skillName)
	raw, err := root.ReadFile(filepath.Join(skillRel, "SKILL.md"))
	if err != nil {
		return fmt.Errorf("read SKILL.md: %w", err)
	}
	if vErr := validateTextFile("SKILL.md", raw); vErr != nil {
		return vErr
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")

	fields, err := parseFrontmatter(content)
	if err != nil {
		return err
	}
	if got := fields["name"]; got != skillName {
		return fmt.Errorf("frontmatter name %q does not match skill directory %q", got, skillName)
	}
	if strings.TrimSpace(fields["description"]) == "" {
		return fmt.Errorf("frontmatter description must not be empty")
	}

	refs, err := collectSkillReferences(root, absDir, skillRel)
	if err != nil {
		return err
	}
	return checkReferencesLinked(content, refs)
}

func collectSkillReferences(root *os.Root, absDir, skillRel string) (map[string]struct{}, error) {
	skillDir := filepath.Join(absDir, skillRel)
	refsDir := filepath.Join(skillDir, "references")
	info, err := os.Lstat(refsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat references dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("references must be a directory")
	}

	refs := make(map[string]struct{})
	walkErr := filepath.WalkDir(refsDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			return nil
		}
		bundleRel, brErr := filepath.Rel(absDir, p)
		if brErr != nil {
			return brErr
		}
		rel, rErr := filepath.Rel(skillDir, p)
		if rErr != nil {
			return rErr
		}
		posixRel := filepath.ToSlash(rel)
		if !strings.HasSuffix(posixRel, ".md") {
			return fmt.Errorf("reference file %s must have .md extension", posixRel)
		}
		data, rdErr := root.ReadFile(bundleRel)
		if rdErr != nil {
			return fmt.Errorf("read reference %s: %w", posixRel, rdErr)
		}
		if err := validateTextFile(posixRel, data); err != nil {
			return fmt.Errorf("reference file %s: %w", posixRel, err)
		}
		refs[posixRel] = struct{}{}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return refs, nil
}

func checkReferencesLinked(body string, refs map[string]struct{}) error {
	matches := refLinkPattern.FindAllStringSubmatch(body, -1)
	linked := make(map[string]bool, len(matches))
	for _, m := range matches {
		rel := m[1]
		linked[rel] = true
		if _, ok := refs[rel]; !ok {
			return fmt.Errorf("links to missing reference %q", rel)
		}
	}
	var unlinked []string
	for rel := range refs {
		if !linked[rel] {
			unlinked = append(unlinked, rel)
		}
	}
	if len(unlinked) > 0 {
		sort.Strings(unlinked)
		return fmt.Errorf("has unlinked reference %q", unlinked[0])
	}
	return nil
}

func validateWorkflow(root *os.Root, absDir string) ([]string, error) {
	workflowDir := filepath.Join(absDir, WorkflowDir)
	info, err := os.Lstat(workflowDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat %s dir: %w", WorkflowDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("symlink rejected inside bundle: %s", WorkflowDir)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", WorkflowDir)
	}

	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		return nil, fmt.Errorf("read %s dir: %w", WorkflowDir, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s directory must not be empty", WorkflowDir)
	}

	hooks := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		posixRel := WorkflowDir + "/" + name
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink rejected inside bundle: %s", posixRel)
		}
		if entry.IsDir() {
			return nil, fmt.Errorf("nested directory %s is not allowed in %s/", posixRel, WorkflowDir)
		}
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("non-regular file rejected inside bundle: %s", posixRel)
		}
		if !IsAllowedWorkflowPath(posixRel) {
			return nil, fmt.Errorf("disallowed workflow file %s (allowed: configure.md, gate1.md, gate2.md, gate3-probe.md, gate3-audit.md)", posixRel)
		}
		data, rdErr := root.ReadFile(filepath.Join(WorkflowDir, name))
		if rdErr != nil {
			return nil, fmt.Errorf("read workflow file %s: %w", posixRel, rdErr)
		}
		if err := validateTextFile(posixRel, data); err != nil {
			return nil, fmt.Errorf("workflow file %s: %w", posixRel, err)
		}
		hooks = append(hooks, posixRel)
	}

	sort.Strings(hooks)
	return hooks, nil
}

func validateTextFile(label string, data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("%s must be valid UTF-8", label)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return fmt.Errorf("%s must not contain NUL bytes", label)
	}
	if strings.TrimSpace(string(data)) == "" {
		return fmt.Errorf("%s must not be empty", label)
	}
	return nil
}

func parseFrontmatter(content string) (map[string]string, error) {
	if !strings.HasPrefix(content, "---\n") {
		return nil, fmt.Errorf("must start with YAML frontmatter delimiter ---")
	}
	end := findFrontmatterEnd(content[4:])
	if end < 0 {
		return nil, fmt.Errorf("must close YAML frontmatter with --- on its own line")
	}
	header := content[4 : 4+end]
	fields := make(map[string]string)
	for lineIdx, line := range strings.Split(header, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		key, val, err := parseFrontmatterLine(trimmed, lineIdx+2)
		if err != nil {
			return nil, err
		}
		if _, dup := fields[key]; dup {
			return nil, fmt.Errorf("frontmatter line %d duplicates key %q", lineIdx+2, key)
		}
		fields[key] = unquoteYAMLValue(val)
	}
	return fields, nil
}

func findFrontmatterEnd(rest string) int {
	for offset := 0; ; {
		idx := strings.Index(rest[offset:], "\n---")
		if idx < 0 {
			return -1
		}
		pos := offset + idx
		after := pos + len("\n---")
		if after == len(rest) || rest[after] == '\n' {
			return pos
		}
		offset = after
	}
}

func parseFrontmatterLine(trimmed string, lineNum int) (key, val string, err error) {
	sep := strings.Index(trimmed, ": ")
	if sep <= 0 {
		return "", "", fmt.Errorf("frontmatter line %d missing 'key: value' separator: %q", lineNum, trimmed)
	}
	key = strings.TrimSpace(trimmed[:sep])
	val = strings.TrimSpace(trimmed[sep+2:])
	if key == "" || val == "" {
		return "", "", fmt.Errorf("frontmatter line %d must have non-empty key and value: %q", lineNum, trimmed)
	}
	if err := validateYAMLScalar(val, lineNum); err != nil {
		return "", "", err
	}
	return key, val, nil
}

func validateYAMLScalar(val string, lineNum int) error {
	switch {
	case strings.HasPrefix(val, `"`):
		return validateDoubleQuotedYAML(val, lineNum)
	case strings.HasPrefix(val, "'"):
		return validateSingleQuotedYAML(val, lineNum)
	default:
		if strings.Contains(val, ": ") || strings.HasSuffix(val, ":") {
			return fmt.Errorf("frontmatter line %d has unquoted colon mapping indicator in value (quote it): %q", lineNum, val)
		}
		if strings.HasPrefix(val, "#") || strings.Contains(val, " #") {
			return fmt.Errorf("frontmatter line %d has unquoted comment indicator in value (quote it): %q", lineNum, val)
		}
		if strings.HasPrefix(val, "- ") || strings.ContainsAny(val[:1], "[]{}*&!%@`|?>,\"'") {
			return fmt.Errorf("frontmatter line %d starts with YAML indicator character (quote it): %q", lineNum, val)
		}
		return nil
	}
}

func validateDoubleQuotedYAML(val string, lineNum int) error {
	if len(val) < 2 || !strings.HasSuffix(val, `"`) {
		return fmt.Errorf("frontmatter line %d has unclosed double-quoted value: %q", lineNum, val)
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
			return fmt.Errorf("frontmatter line %d has unescaped quote inside double-quoted value: %q", lineNum, val)
		}
	}
	if escaped {
		return fmt.Errorf("frontmatter line %d has trailing backslash escaping closing quote: %q", lineNum, val)
	}
	return nil
}

func validateSingleQuotedYAML(val string, lineNum int) error {
	if len(val) < 2 || !strings.HasSuffix(val, "'") {
		return fmt.Errorf("frontmatter line %d has unclosed single-quoted value: %q", lineNum, val)
	}
	inner := val[1 : len(val)-1]
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\'' {
			if i+1 < len(inner) && inner[i+1] == '\'' {
				i++
				continue
			}
			return fmt.Errorf("frontmatter line %d has unescaped quote inside single-quoted value: %q", lineNum, val)
		}
	}
	return nil
}

func unquoteYAMLValue(val string) string {
	if len(val) >= 2 && strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`) {
		return val[1 : len(val)-1]
	}
	if len(val) >= 2 && strings.HasPrefix(val, "'") && strings.HasSuffix(val, "'") {
		return strings.ReplaceAll(val[1:len(val)-1], "''", "'")
	}
	return val
}
