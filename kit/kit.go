package kit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"eventsalsa.dev/kit/bundle"
)

// Target identifies an optional compatibility target installed as symlinks over the AGENTS.md / .agents baseline.
type Target string

const (
	// TargetClaude installs CLAUDE.md and .claude/skills/<name> symlinks pointing to AGENTS.md and .agents/skills/.
	TargetClaude Target = "claude"
)

const (
	beginMarker   = "<!-- eventsalsa-kit:begin -->"
	endMarker     = "<!-- eventsalsa-kit:end -->"
	managedHeader = "<!-- managed-by: eventsalsa.dev/kit -->"
)

// Skill describes one agent skill loaded from a style or add-on bundle.
type Skill struct {
	References  map[string]string
	Name        string
	Description string
	Summary     string
	Content     string
}

// Bundle represents a validated local or cryptographically verified registry style or add-on bundle.
type Bundle struct {
	Workflow    map[bundle.WorkflowStage]string // optional workflow/<stage>.md hooks
	Kind        bundle.Kind
	Name        string
	Version     string
	Description string
	Source      string // SourceRegistry or SourceLocal
	Path        string // selector path when Source == SourceLocal
	SHA256      string // 64 lowercase hex digest when Source == SourceRegistry
	Rules       string // combined rules/*.md for styles
	Skills      []Skill
}

// InstallOptions configures where and how a style bundle, optional add-on bundles,
// compatibility targets, and .eventsalsa lockfile are installed.
type InstallOptions struct {
	ProjectDir string
	Style      Bundle
	Addons     []Bundle
	Targets    []Target
	DryRun     bool
}

// FileAction describes the result of writing, checking, or removing one managed file.
type FileAction struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// AllTargets returns every supported optional compatibility target in deterministic order.
func AllTargets() []Target {
	return []Target{
		TargetClaude,
	}
}

// ParseTargets parses a comma-separated list of optional compatibility targets ("none"/"" for baseline only, "all" for AllTargets).
func ParseTargets(csv string) ([]Target, error) {
	trimmed := strings.TrimSpace(csv)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return nil, nil
	}
	if strings.EqualFold(trimmed, "all") {
		return AllTargets(), nil
	}
	parts := strings.Split(trimmed, ",")
	seen := make(map[Target]bool, len(parts))
	out := make([]Target, 0, len(parts))
	for _, raw := range parts {
		token := strings.ToLower(strings.TrimSpace(raw))
		if token == "" {
			return nil, fmt.Errorf("kit: empty target name in %q", csv)
		}
		if token == "none" {
			return nil, errors.New(`kit: "none" cannot be combined with other targets`)
		}
		t := Target(token)
		if !isValidTarget(t) {
			return nil, fmt.Errorf("kit: unknown target %q (want claude, all, or none)", raw)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// LoadBundleDir validates a bundle directory with bundle.ValidateDir and loads its rules and skills.
func LoadBundleDir(dir, source, localPath, sha256Hex string) (Bundle, error) {
	vb, err := bundle.ValidateDir(dir)
	if err != nil {
		return Bundle{}, fmt.Errorf("kit: validate bundle %q: %w", dir, err)
	}
	root, err := os.OpenRoot(vb.Dir)
	if err != nil {
		return Bundle{}, fmt.Errorf("kit: open bundle root %q: %w", vb.Dir, err)
	}
	defer func() { _ = root.Close() }()

	rules, err := loadBundleRules(root, vb.Rules)
	if err != nil {
		return Bundle{}, err
	}
	skills, err := loadBundleSkills(root, vb.Skills)
	if err != nil {
		return Bundle{}, err
	}
	workflow, err := loadBundleWorkflow(root, vb.Workflow)
	if err != nil {
		return Bundle{}, err
	}

	ver := vb.Version
	if ver == "" && source == SourceLocal {
		ver = "local"
	}
	if source == "" {
		source = SourceLocal
	}
	return Bundle{
		Kind:        vb.Config.Kind,
		Name:        vb.Config.Name,
		Version:     ver,
		Description: vb.Config.Description,
		Source:      source,
		Path:        localPath,
		SHA256:      sha256Hex,
		Rules:       rules,
		Skills:      skills,
		Workflow:    workflow,
	}, nil
}

// LoadBundleArchive extracts verified tarGzBytes into a temporary subdirectory named bundleName,
// validates it, and loads its rules and skills as a registry Bundle.
func LoadBundleArchive(tarGzBytes []byte, bundleName, wantSHA256 string) (Bundle, error) {
	if !lockKebabNamePattern.MatchString(bundleName) {
		return Bundle{}, fmt.Errorf("kit: invalid bundle name %q", bundleName)
	}
	tmpDir, err := os.MkdirTemp("", "eventsalsa-bundle-*")
	if err != nil {
		return Bundle{}, fmt.Errorf("kit: create temp dir for bundle: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	extractDir := filepath.Join(tmpDir, bundleName)
	if err := bundle.ExtractVerified(tarGzBytes, wantSHA256, extractDir); err != nil {
		return Bundle{}, fmt.Errorf("kit: extract bundle: %w", err)
	}
	return LoadBundleDir(extractDir, SourceRegistry, "", wantSHA256)
}

func loadBundleRules(root *os.Root, rulePaths []string) (string, error) {
	if len(rulePaths) == 0 {
		return "", nil
	}
	ordered := make([]string, 0, len(rulePaths))
	hasPrimary := false
	for _, p := range rulePaths {
		if p == "rules/eventsalsa.md" {
			hasPrimary = true
			continue
		}
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	if hasPrimary {
		ordered = append([]string{"rules/eventsalsa.md"}, ordered...)
	}

	sections := make([]string, 0, len(ordered))
	for _, rel := range ordered {
		data, err := root.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			return "", fmt.Errorf("kit: read rule %s: %w", rel, err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed != "" {
			sections = append(sections, trimmed)
		}
	}
	return strings.Join(sections, "\n\n"), nil
}

func loadBundleSkills(root *os.Root, skillNames []string) ([]Skill, error) {
	skills := make([]Skill, 0, len(skillNames))
	for _, name := range skillNames {
		skillRel := filepath.Join("skills", name)
		raw, err := root.ReadFile(filepath.Join(skillRel, "SKILL.md"))
		if err != nil {
			return nil, fmt.Errorf("kit: read skill %s: %w", name, err)
		}
		refs, err := loadBundleReferences(root, skillRel)
		if err != nil {
			return nil, fmt.Errorf("kit: load references for skill %s: %w", name, err)
		}
		content := strings.ReplaceAll(string(raw), "\r\n", "\n")
		skills = append(skills, Skill{
			Name:        name,
			Description: extractFrontmatterField(content, "description"),
			Summary:     extractFrontmatterField(content, "summary"),
			Content:     content,
			References:  refs,
		})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, nil
}

func loadBundleReferences(root *os.Root, skillRel string) (map[string]string, error) {
	refRel := filepath.Join(skillRel, "references")
	info, err := root.Lstat(refRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("references must be a regular directory")
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(refRel))
	if err != nil {
		return nil, err
	}
	var refs map[string]string
	for _, ent := range entries {
		if ent.IsDir() {
			return nil, fmt.Errorf("nested directory %q is not allowed in references/", ent.Name())
		}
		if !strings.HasSuffix(ent.Name(), ".md") {
			return nil, fmt.Errorf("non-markdown file %q is not allowed in references/", ent.Name())
		}
		raw, rErr := root.ReadFile(filepath.Join(refRel, ent.Name()))
		if rErr != nil {
			return nil, rErr
		}
		if refs == nil {
			refs = make(map[string]string, len(entries))
		}
		refs["references/"+ent.Name()] = strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	return refs, nil
}

func loadBundleWorkflow(root *os.Root, workflowPaths []string) (map[bundle.WorkflowStage]string, error) {
	if len(workflowPaths) == 0 {
		return nil, nil
	}
	hooks := make(map[bundle.WorkflowStage]string, len(workflowPaths))
	for _, posixRel := range workflowPaths {
		stage, ok := bundle.WorkflowStageFromPath(posixRel)
		if !ok {
			return nil, fmt.Errorf("kit: disallowed workflow path %q", posixRel)
		}
		raw, err := root.ReadFile(filepath.FromSlash(posixRel))
		if err != nil {
			return nil, fmt.Errorf("kit: read workflow hook %s: %w", posixRel, err)
		}
		body := normalizeHookBody(string(raw))
		if body == "" {
			return nil, fmt.Errorf("kit: workflow hook %s must not be empty", posixRel)
		}
		hooks[stage] = body
	}
	return hooks, nil
}

// Install renders and writes the style rules, merged style+addon skills, optional
// compatibility symlinks, and .eventsalsa lockfile into opts.ProjectDir idempotently.
//
//nolint:gocritic // hugeParam: value InstallOptions struct simplifies caller literals
func Install(opts InstallOptions) (actions []FileAction, err error) {
	root := cleanProjectDir(opts.ProjectDir)
	targets, err := resolveTargets(opts.Targets)
	if err != nil {
		return nil, err
	}
	if vErr := validateInstallBundles(&opts.Style, opts.Addons); vErr != nil {
		return nil, vErr
	}
	mergedSkills, err := mergeAndCheckSkills(&opts.Style, opts.Addons)
	if err != nil {
		return nil, err
	}
	lockfileBytes, err := buildLockfileBytes(&opts.Style, opts.Addons, targets)
	if err != nil {
		return nil, err
	}

	projRoot, err := openProjectRoot(root, opts.DryRun)
	if err != nil {
		return nil, err
	}
	if projRoot != nil {
		defer func() {
			if closeErr := projRoot.Close(); err == nil && closeErr != nil {
				err = fmt.Errorf("kit: close project root %s: %w", root, closeErr)
			}
		}()
	}

	plan := newInstallPlan()
	if err := planBaseline(projRoot, root, opts.Style.Rules, mergedSkills, lockfileBytes, &plan); err != nil {
		return nil, err
	}
	planClaudeTarget(projRoot, root, containsTarget(targets, TargetClaude), mergedSkills, &plan)
	return executeInstallPlan(projRoot, root, &plan, opts.DryRun)
}

func validateInstallBundles(style *Bundle, addons []Bundle) error {
	if style.Kind != bundle.KindStyle {
		return fmt.Errorf("kit: style bundle %q has kind %q, want %q", style.Name, style.Kind, bundle.KindStyle)
	}
	if strings.TrimSpace(style.Rules) == "" {
		return fmt.Errorf("kit: style bundle %q must contain non-empty rules", style.Name)
	}
	if err := validateBundleContent("style "+style.Name, style); err != nil {
		return err
	}
	seenAddons := make(map[string]bool, len(addons))
	for i := range addons {
		a := &addons[i]
		if a.Kind != bundle.KindAddon {
			return fmt.Errorf("kit: add-on bundle %q has kind %q, want %q", a.Name, a.Kind, bundle.KindAddon)
		}
		if seenAddons[a.Name] {
			return fmt.Errorf("kit: duplicate add-on bundle %q", a.Name)
		}
		if err := validateBundleContent("addon "+a.Name, a); err != nil {
			return err
		}
		seenAddons[a.Name] = true
	}
	return nil
}

func validateBundleContent(label string, b *Bundle) error {
	for i := range b.Skills {
		sk := &b.Skills[i]
		if !lockKebabNamePattern.MatchString(sk.Name) {
			return fmt.Errorf("kit: %s has invalid skill name %q (must be lowercase kebab-case)", label, sk.Name)
		}
		if bundle.IsReservedSkillName(sk.Name) {
			return fmt.Errorf(
				"kit: %s provides reserved canonical workflow skill %q; contribute stage hooks via workflow/*.md instead",
				label, sk.Name,
			)
		}
		for refKey := range sk.References {
			if err := validateReferenceKey(refKey); err != nil {
				return fmt.Errorf("kit: %s skill %q: %w", label, sk.Name, err)
			}
		}
	}
	for stage, body := range b.Workflow {
		if !bundle.IsValidWorkflowStage(stage) {
			return fmt.Errorf("kit: %s has unknown workflow stage %q", label, stage)
		}
		if strings.TrimSpace(body) == "" {
			return fmt.Errorf("kit: %s workflow stage %q must not be empty", label, stage)
		}
	}
	return nil
}

func validateReferenceKey(refKey string) error {
	if strings.ContainsRune(refKey, 0) || strings.ContainsRune(refKey, '\\') {
		return fmt.Errorf("invalid reference key %q", refKey)
	}
	parts := strings.Split(refKey, "/")
	if len(parts) != 2 || parts[0] != "references" {
		return fmt.Errorf("reference key %q must be a flat path under references/", refKey)
	}
	file := parts[1]
	if file == "" || file == ".md" || file == ".." || strings.Contains(file, "..") || !strings.HasSuffix(file, ".md") {
		return fmt.Errorf("invalid reference filename in %q", refKey)
	}
	return nil
}

func mergeAndCheckSkills(style *Bundle, addons []Bundle) ([]Skill, error) {
	owner := make(map[string]string)
	var merged []Skill

	add := func(bundleLabel string, skills []Skill) error {
		for _, sk := range skills {
			if prev, exists := owner[sk.Name]; exists {
				return fmt.Errorf("kit: skill name collision: %q is provided by both %s and %s", sk.Name, prev, bundleLabel)
			}
			owner[sk.Name] = bundleLabel
			merged = append(merged, sk)
		}
		return nil
	}

	canonical, err := compileCanonicalWorkflowSkills(style, addons)
	if err != nil {
		return nil, err
	}
	if err := add("kit canonical workflow", canonical); err != nil {
		return nil, err
	}
	if err := add("style "+style.Name, style.Skills); err != nil {
		return nil, err
	}
	for i := range addons {
		if err := add("addon "+addons[i].Name, addons[i].Skills); err != nil {
			return nil, err
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Name < merged[j].Name })
	return merged, nil
}

func buildLockfileBytes(style *Bundle, addons []Bundle, targets []Target) ([]byte, error) {
	lf := Lockfile{
		SchemaVersion: LockfileSchemaVersion,
		Style:         lockEntryFromBundle(style),
		Targets:       targets,
	}
	if len(addons) > 0 {
		lf.Addons = make([]LockedEntry, len(addons))
		for i := range addons {
			lf.Addons[i] = lockEntryFromBundle(&addons[i])
		}
	}
	return MarshalLockfile(&lf)
}

func resolveTargets(targets []Target) ([]Target, error) {
	for _, t := range targets {
		if !isValidTarget(t) {
			return nil, fmt.Errorf("kit: unsupported target %q (want claude)", t)
		}
	}
	return targets, nil
}

func containsTarget(targets []Target, want Target) bool {
	for _, t := range targets {
		if t == want {
			return true
		}
	}
	return false
}

type symlinkSpec struct {
	targetRel     string
	isInstruction bool
}

type installPlan struct {
	writes              map[string]string
	managedHeaderWrites map[string]bool
	removals            map[string]bool
	symlinks            map[string]symlinkSpec
	symlinkRemovals     map[string]symlinkSpec
}

func newInstallPlan() installPlan {
	return installPlan{
		writes:              make(map[string]string),
		managedHeaderWrites: make(map[string]bool),
		removals:            make(map[string]bool),
		symlinks:            make(map[string]symlinkSpec),
		symlinkRemovals:     make(map[string]symlinkSpec),
	}
}

func executeInstallPlan(projRoot *os.Root, root string, plan *installPlan, dryRun bool) ([]FileAction, error) {
	writePaths := sortedMapKeys(plan.writes)
	symlinkPaths := sortedSymlinkKeys(plan.symlinks)
	removePaths := sortedBoolKeys(plan.removals)
	removeLinkPaths := sortedSymlinkKeys(plan.symlinkRemovals)

	if err := validateInstallPlan(
		projRoot, root, plan, writePaths, symlinkPaths, removePaths, removeLinkPaths,
	); err != nil {
		return nil, err
	}

	actions := make([]FileAction, 0, len(writePaths)+len(symlinkPaths)+len(removePaths)+len(removeLinkPaths))
	for _, p := range writePaths {
		act, applyErr := applyManagedFile(projRoot, root, p, plan.writes[p], dryRun)
		if applyErr != nil {
			return nil, applyErr
		}
		actions = append(actions, act)
	}
	for _, p := range symlinkPaths {
		act, symErr := applyCompatibilitySymlink(projRoot, root, p, plan.symlinks[p], dryRun)
		if symErr != nil {
			return nil, symErr
		}
		actions = append(actions, act)
	}
	for _, p := range removePaths {
		act, rmErr := removeManagedSkillFile(projRoot, root, p, dryRun)
		if rmErr != nil {
			return nil, rmErr
		}
		if act != nil {
			actions = append(actions, *act)
		}
	}
	for _, p := range removeLinkPaths {
		act, rmErr := removeCompatibilitySymlink(projRoot, root, p, plan.symlinkRemovals[p], dryRun)
		if rmErr != nil {
			return nil, rmErr
		}
		if act != nil {
			actions = append(actions, *act)
		}
	}
	return actions, nil
}

func validateInstallPlan(
	projRoot *os.Root,
	root string,
	plan *installPlan,
	writePaths, symlinkPaths, removePaths, removeLinkPaths []string,
) error {
	for _, p := range writePaths {
		rel, info, err := checkManagedTarget(projRoot, root, p)
		if err != nil {
			return err
		}
		if projRoot != nil && info != nil && plan.managedHeaderWrites[p] {
			existing, rErr := projRoot.ReadFile(rel)
			if rErr != nil {
				return fmt.Errorf("kit: read %s: %w", filepath.Clean(p), rErr)
			}
			if !strings.Contains(string(existing), managedHeader) {
				return fmt.Errorf(
					"kit: refusing to overwrite unmanaged file %s (missing %s); back up or remove it manually",
					filepath.Clean(p), managedHeader,
				)
			}
		}
	}
	for _, p := range symlinkPaths {
		rel, err := checkConfinedPath(projRoot, root, p)
		if err != nil {
			return err
		}
		if projRoot != nil {
			if _, sErr := inspectExistingSymlinkTarget(projRoot, filepath.Clean(p), rel, plan.symlinks[p]); sErr != nil {
				return sErr
			}
		}
	}
	for _, group := range [][]string{removePaths, removeLinkPaths} {
		for _, p := range group {
			if _, err := checkConfinedPath(projRoot, root, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func planBaseline(
	projRoot *os.Root,
	root, rules string,
	skills []Skill,
	lockfileBytes []byte,
	plan *installPlan,
) error {
	agentsPath := filepath.Join(root, "AGENTS.md")
	rendered, err := renderBlockFile(projRoot, root, agentsPath, renderCombinedBlock(rules, skills))
	if err != nil {
		return err
	}
	plan.writes[agentsPath] = rendered
	plan.writes[filepath.Join(root, LockfileName)] = string(lockfileBytes)
	planSkillDirectory(projRoot, root, filepath.Join(root, ".agents", "skills"), skills, plan)
	return nil
}

func planSkillDirectory(
	projRoot *os.Root,
	root string,
	skillsDir string,
	activeSkills []Skill,
	plan *installPlan,
) {
	activeSet := make(map[string]bool, len(activeSkills))
	for i := range activeSkills {
		sk := &activeSkills[i]
		activeSet[sk.Name] = true
		skillDir := filepath.Join(skillsDir, sk.Name)
		skillMD := filepath.Join(skillDir, "SKILL.md")
		plan.writes[skillMD] = stampSkillContent(sk.Content)
		plan.managedHeaderWrites[skillMD] = true
		planSkillReferences(projRoot, root, skillDir, sk.References, true, plan)
	}

	// Dynamically prune any stale managed skill directories not in the active set.
	// User-authored custom skills without managedHeader are left untouched.
	planStaleManagedSkills(projRoot, root, skillsDir, activeSet, plan)
}

func planStaleManagedSkills(
	projRoot *os.Root,
	root string,
	skillsDir string,
	activeSet map[string]bool,
	plan *installPlan,
) {
	if projRoot == nil {
		return
	}
	relSkillsDir, err := checkConfinedPath(projRoot, root, skillsDir)
	if err != nil {
		return
	}
	info, err := projRoot.Lstat(relSkillsDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := fs.ReadDir(projRoot.FS(), filepath.ToSlash(relSkillsDir))
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		if activeSet[name] {
			continue
		}
		relSkillDir := filepath.Join(relSkillsDir, name)
		if !isManagedRegularFile(projRoot, filepath.Join(relSkillDir, "SKILL.md")) {
			continue
		}
		skillDir := filepath.Join(skillsDir, name)
		plan.removals[filepath.Join(skillDir, "SKILL.md")] = true
		planStaleReferences(projRoot, root, skillDir, nil, plan)
		// Also schedule removal of its Claude compatibility symlink if present.
		plan.symlinkRemovals[filepath.Join(root, ".claude", "skills", name)] = symlinkSpec{
			targetRel: "../../.agents/skills/" + name,
		}
	}
}

func planClaudeTarget(
	projRoot *os.Root,
	root string,
	enabled bool,
	skills []Skill,
	plan *installPlan,
) {
	claudeMD := filepath.Join(root, "CLAUDE.md")
	claudeSkillsDir := filepath.Join(root, ".claude", "skills")

	activeSet := make(map[string]bool, len(skills))
	for i := range skills {
		activeSet[skills[i].Name] = true
	}

	if !enabled {
		plan.symlinkRemovals[claudeMD] = symlinkSpec{targetRel: "AGENTS.md", isInstruction: true}
		for i := range skills {
			name := skills[i].Name
			plan.symlinkRemovals[filepath.Join(claudeSkillsDir, name)] = symlinkSpec{
				targetRel: "../../.agents/skills/" + name,
			}
		}
		planStaleClaudeSymlinks(projRoot, root, claudeSkillsDir, nil, plan)
		return
	}

	plan.symlinks[claudeMD] = symlinkSpec{targetRel: "AGENTS.md", isInstruction: true}
	for i := range skills {
		name := skills[i].Name
		plan.symlinks[filepath.Join(claudeSkillsDir, name)] = symlinkSpec{
			targetRel: "../../.agents/skills/" + name,
		}
	}
	planStaleClaudeSymlinks(projRoot, root, claudeSkillsDir, activeSet, plan)
}

func planStaleClaudeSymlinks(
	projRoot *os.Root,
	root string,
	claudeSkillsDir string,
	activeSet map[string]bool,
	plan *installPlan,
) {
	if projRoot == nil {
		return
	}
	relDir, err := checkConfinedPath(projRoot, root, claudeSkillsDir)
	if err != nil {
		return
	}
	info, err := projRoot.Lstat(relDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := fs.ReadDir(projRoot.FS(), filepath.ToSlash(relDir))
	if err != nil {
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if activeSet != nil && activeSet[name] {
			continue
		}
		if spec, ok := staleClaudeSymlinkSpec(projRoot, relDir, name); ok {
			plan.symlinkRemovals[filepath.Join(claudeSkillsDir, name)] = spec
		}
	}
}

func staleClaudeSymlinkSpec(projRoot *os.Root, relDir, name string) (symlinkSpec, bool) {
	spec := symlinkSpec{targetRel: "../../.agents/skills/" + name}
	relEntry := filepath.Join(relDir, name)
	entInfo, sErr := projRoot.Lstat(relEntry)
	if sErr != nil {
		return symlinkSpec{}, false
	}
	if entInfo.Mode()&os.ModeSymlink != 0 {
		gotTarget, rErr := projRoot.Readlink(relEntry)
		return spec, rErr == nil && filepath.ToSlash(filepath.Clean(gotTarget)) == spec.targetRel
	}
	return spec, entInfo.IsDir() && isManagedSkillDirOnly(projRoot, relEntry)
}

func planSkillReferences(
	projRoot *os.Root,
	root string,
	skillDir string,
	refs map[string]string,
	active bool,
	plan *installPlan,
) {
	for rel, content := range refs {
		dst := filepath.Join(skillDir, filepath.FromSlash(rel))
		if active {
			plan.writes[dst] = stampReferenceContent(content)
			plan.managedHeaderWrites[dst] = true
		} else {
			plan.removals[dst] = true
		}
	}
	if active {
		planStaleReferences(projRoot, root, skillDir, refs, plan)
	} else {
		planStaleReferences(projRoot, root, skillDir, nil, plan)
	}
}

func planStaleReferences(
	projRoot *os.Root,
	root string,
	skillDir string,
	keep map[string]string,
	plan *installPlan,
) {
	if projRoot == nil {
		return
	}
	refDir := filepath.Join(skillDir, "references")
	relRefDir, err := checkConfinedPath(projRoot, root, refDir)
	if err != nil {
		return
	}
	info, err := projRoot.Lstat(relRefDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := fs.ReadDir(projRoot.FS(), filepath.ToSlash(relRefDir))
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		key := "references/" + ent.Name()
		if _, ok := keep[key]; ok {
			continue
		}
		plan.removals[filepath.Join(refDir, ent.Name())] = true
	}
}

func stampReferenceContent(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if strings.HasPrefix(normalized, managedHeader+"\n") || normalized == managedHeader {
		return normalized
	}
	return managedHeader + "\n\n" + normalized
}

func renderCombinedBlock(rules string, skills []Skill) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rules))
	b.WriteString("\n\n## Active Eventsalsa Skills\n\n")
	b.WriteString(
		"Full skill guides live in `.agents/skills/<name>/SKILL.md` (with optional idiomatic examples under `references/`):\n\n",
	)
	for i := range skills {
		detail := skills[i].Summary
		if detail == "" {
			detail = skills[i].Description
		}
		fmt.Fprintf(&b, "- **`%s`**: %s\n", skills[i].Name, detail)
	}
	return b.String()
}

func openProjectRoot(root string, dryRun bool) (*os.Root, error) {
	if !dryRun {
		// #nosec G301,G703 -- caller project directory
		//nolint:gosec // G301,G703: caller project directory
		if mkErr := os.MkdirAll(root, 0o750); mkErr != nil {
			return nil, fmt.Errorf("kit: mkdir %s: %w", root, mkErr)
		}
	}
	projRoot, err := os.OpenRoot(root)
	if err != nil {
		if dryRun && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: open project root %s: %w", root, err)
	}
	return projRoot, nil
}

func relPathInRoot(root, clean string) (string, error) {
	rel, err := filepath.Rel(root, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("kit: path %s escapes project directory %s", clean, root)
	}
	return rel, nil
}

func ensureNoSymlinkParents(projRoot *os.Root, root, rel string) error {
	if projRoot == nil {
		return nil
	}
	dir := filepath.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		info, err := projRoot.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("kit: stat %s: %w", filepath.Join(root, cur), err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("kit: refusing to traverse symlink directory %s", filepath.Join(root, cur))
		}
		if !info.IsDir() {
			return fmt.Errorf("kit: parent path %s is not a directory", filepath.Join(root, cur))
		}
	}
	return nil
}

func checkConfinedPath(projRoot *os.Root, root, path string) (string, error) {
	clean := filepath.Clean(path)
	rel, err := relPathInRoot(root, clean)
	if err != nil {
		return "", err
	}
	if err := ensureNoSymlinkParents(projRoot, root, rel); err != nil {
		return "", err
	}
	return rel, nil
}

func checkManagedTarget(projRoot *os.Root, root, path string) (rel string, info os.FileInfo, err error) {
	clean := filepath.Clean(path)
	rel, err = checkConfinedPath(projRoot, root, clean)
	if err != nil {
		return "", nil, err
	}
	if projRoot == nil {
		return rel, nil, nil
	}
	info, err = projRoot.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rel, nil, nil
		}
		return "", nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", nil, fmt.Errorf("kit: refusing to follow symlink %s", clean)
	}
	if info.IsDir() {
		return "", nil, fmt.Errorf("kit: target path %s is a directory", clean)
	}
	return rel, info, nil
}

func markerPositions(content, marker string) []int {
	var positions []int
	offset := 0
	for {
		idx := strings.Index(content[offset:], marker)
		if idx < 0 {
			return positions
		}
		pos := offset + idx
		positions = append(positions, pos)
		offset = pos + len(marker)
	}
}

func findManagedBlock(content string) (startIdx, endIdx int, found bool, err error) {
	begins := markerPositions(content, beginMarker)
	ends := markerPositions(content, endMarker)
	if len(begins) == 0 && len(ends) == 0 {
		return -1, -1, false, nil
	}
	if len(begins) == 0 {
		return -1, -1, false, fmt.Errorf("malformed managed block: found %d %s without %s", len(ends), endMarker, beginMarker)
	}
	if len(ends) == 0 {
		return -1, -1, false, fmt.Errorf("malformed managed block: found %d %s without %s", len(begins), beginMarker, endMarker)
	}
	if len(begins) != 1 || len(ends) != 1 {
		return -1, -1, false, fmt.Errorf(
			"malformed managed block: expected 1 %s and 1 %s, found %d begin and %d end",
			beginMarker, endMarker, len(begins), len(ends),
		)
	}
	if ends[0] < begins[0] {
		return -1, -1, false, fmt.Errorf("malformed managed block: %s appears before %s", endMarker, beginMarker)
	}
	return begins[0], ends[0], true, nil
}

func renderBlockFile(projRoot *os.Root, root, path, body string) (string, error) {
	fenced := beginMarker + "\n" + strings.TrimSpace(body) + "\n" + endMarker
	clean := filepath.Clean(path)
	rel, info, err := checkManagedTarget(projRoot, root, clean)
	if err != nil {
		return "", err
	}
	if projRoot == nil || info == nil {
		return fenced + "\n", nil
	}
	existingBytes, err := projRoot.ReadFile(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fenced + "\n", nil
		}
		return "", fmt.Errorf("kit: read %s: %w", clean, err)
	}
	existing := string(existingBytes)
	startIdx, endIdx, found, err := findManagedBlock(existing)
	if err != nil {
		return "", fmt.Errorf("kit: %s: %w", clean, err)
	}
	if found {
		before := existing[:startIdx]
		after := existing[endIdx+len(endMarker):]
		return before + fenced + after, nil
	}
	trimmed := strings.TrimRight(existing, "\n")
	if trimmed == "" {
		return fenced + "\n", nil
	}
	return trimmed + "\n\n" + fenced + "\n", nil
}

func stampSkillContent(content string) string {
	return stampManagedHeader(content)
}

func applyManagedFile(projRoot *os.Root, root, path, want string, dryRun bool) (FileAction, error) {
	clean := filepath.Clean(path)
	rel, info, err := checkManagedTarget(projRoot, root, clean)
	if err != nil {
		return FileAction{}, err
	}
	status := "created"
	if info != nil {
		existing, rErr := projRoot.ReadFile(rel)
		if rErr != nil {
			if !errors.Is(rErr, os.ErrNotExist) {
				return FileAction{}, fmt.Errorf("kit: read %s: %w", clean, rErr)
			}
		} else {
			if string(existing) == want {
				return FileAction{Path: clean, Status: "unchanged"}, nil
			}
			status = "updated"
		}
	}

	if dryRun {
		return FileAction{Path: clean, Status: status}, nil
	}
	if dir := filepath.Dir(rel); dir != "." {
		if mkErr := projRoot.MkdirAll(dir, 0o750); mkErr != nil {
			return FileAction{}, fmt.Errorf("kit: mkdir %s: %w", filepath.Dir(clean), mkErr)
		}
	}
	if wErr := projRoot.WriteFile(rel, []byte(want), 0o600); wErr != nil {
		return FileAction{}, fmt.Errorf("kit: write %s: %w", clean, wErr)
	}
	return FileAction{Path: clean, Status: status}, nil
}

func removeManagedSkillFile(projRoot *os.Root, root, path string, dryRun bool) (*FileAction, error) {
	clean := filepath.Clean(path)
	rel, err := checkConfinedPath(projRoot, root, clean)
	if err != nil {
		return nil, err
	}
	if projRoot == nil {
		return nil, nil
	}
	info, err := projRoot.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return nil, nil
	}
	existing, err := projRoot.ReadFile(rel)
	if err != nil {
		return nil, fmt.Errorf("kit: read %s: %w", clean, err)
	}
	if !strings.Contains(string(existing), managedHeader) {
		return nil, nil
	}
	if !dryRun {
		if rmErr := projRoot.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
		}
		pruneEmptyDirHierarchy(projRoot, filepath.Dir(rel), 3)
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
}

func applyCompatibilitySymlink(
	projRoot *os.Root,
	root, path string,
	spec symlinkSpec,
	dryRun bool,
) (FileAction, error) {
	clean := filepath.Clean(path)
	rel, err := checkConfinedPath(projRoot, root, clean)
	if err != nil {
		return FileAction{}, err
	}
	if projRoot == nil {
		return FileAction{Path: clean, Status: "created"}, nil
	}
	status, err := inspectExistingSymlinkTarget(projRoot, clean, rel, spec)
	if err != nil {
		return FileAction{}, err
	}
	if status == "unchanged" || dryRun {
		return FileAction{Path: clean, Status: status}, nil
	}
	if status == "updated" {
		if rmErr := projRoot.RemoveAll(rel); rmErr != nil {
			return FileAction{}, fmt.Errorf("kit: replace %s: %w", clean, rmErr)
		}
	}
	if dir := filepath.Dir(rel); dir != "." {
		if mkErr := projRoot.MkdirAll(dir, 0o750); mkErr != nil {
			return FileAction{}, fmt.Errorf("kit: mkdir %s: %w", filepath.Dir(clean), mkErr)
		}
	}
	if symErr := projRoot.Symlink(spec.targetRel, rel); symErr != nil {
		return FileAction{}, fmt.Errorf("kit: symlink %s -> %s: %w", clean, spec.targetRel, symErr)
	}
	return FileAction{Path: clean, Status: status}, nil
}

func inspectExistingSymlinkTarget(projRoot *os.Root, clean, rel string, spec symlinkSpec) (string, error) {
	info, err := projRoot.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "created", nil
		}
		return "", fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		gotTarget, rErr := projRoot.Readlink(rel)
		if rErr != nil {
			return "", fmt.Errorf("kit: readlink %s: %w", clean, rErr)
		}
		if filepath.ToSlash(filepath.Clean(gotTarget)) == spec.targetRel {
			return "unchanged", nil
		}
		return "", fmt.Errorf(
			"kit: %s already symlinks to %q; align or remove it manually before creating link to %q",
			clean, gotTarget, spec.targetRel,
		)
	}
	if spec.isInstruction {
		raw, rErr := projRoot.ReadFile(rel)
		if rErr != nil {
			return "", fmt.Errorf("kit: read %s: %w", clean, rErr)
		}
		if !isOnlyKitFencedContent(string(raw)) {
			return "", fmt.Errorf(
				"kit: existing %s contains custom content; merge notes into AGENTS.md or link %s -> %s manually",
				clean, filepath.Base(clean), spec.targetRel,
			)
		}
		return "updated", nil
	}
	if !isManagedSkillDirOnly(projRoot, rel) {
		return "", fmt.Errorf(
			"kit: existing %s is not solely kit-managed; remove or link %s -> %s manually",
			clean, clean, spec.targetRel,
		)
	}
	return "updated", nil
}

func removeCompatibilitySymlink(
	projRoot *os.Root,
	root, path string,
	spec symlinkSpec,
	dryRun bool,
) (*FileAction, error) {
	clean := filepath.Clean(path)
	rel, err := checkConfinedPath(projRoot, root, clean)
	if err != nil {
		return nil, err
	}
	if projRoot == nil {
		return nil, nil
	}
	info, err := projRoot.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return removeExistingSymlink(projRoot, clean, rel, spec, dryRun)
	}
	if spec.isInstruction {
		return nil, nil
	}
	if !isManagedSkillDirOnly(projRoot, rel) {
		return nil, nil
	}
	if !dryRun {
		if rmErr := projRoot.RemoveAll(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
		}
		pruneEmptyDirHierarchy(projRoot, filepath.Dir(rel), 3)
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
}

func removeExistingSymlink(
	projRoot *os.Root,
	clean, rel string,
	spec symlinkSpec,
	dryRun bool,
) (*FileAction, error) {
	gotTarget, rErr := projRoot.Readlink(rel)
	if rErr != nil {
		return nil, fmt.Errorf("kit: readlink %s: %w", clean, rErr)
	}
	if filepath.ToSlash(filepath.Clean(gotTarget)) != spec.targetRel {
		return nil, nil
	}
	if !dryRun {
		if rmErr := projRoot.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: remove symlink %s: %w", clean, rmErr)
		}
		if !spec.isInstruction {
			pruneEmptyDirHierarchy(projRoot, filepath.Dir(rel), 3)
		}
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
}

func isOnlyKitFencedContent(raw string) bool {
	stripped, hadBlock, err := stripKitFencedBlock(raw)
	return err == nil && hadBlock && strings.TrimSpace(stripped) == ""
}

func stripKitFencedBlock(raw string) (stripped string, hadBlock bool, err error) {
	startIdx, endIdx, found, err := findManagedBlock(raw)
	if err != nil {
		return raw, false, err
	}
	if !found {
		return raw, false, nil
	}
	before := strings.TrimRight(raw[:startIdx], "\n")
	after := strings.TrimLeft(raw[endIdx+len(endMarker):], "\n")
	switch {
	case before != "" && after != "":
		return before + "\n\n" + after + "\n", true, nil
	case before != "":
		return before + "\n", true, nil
	case after != "":
		return after, true, nil
	default:
		return "", true, nil
	}
}

func isManagedSkillDirOnly(projRoot *os.Root, relDir string) bool {
	dirInfo, err := projRoot.Lstat(relDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	entries, err := fs.ReadDir(projRoot.FS(), filepath.ToSlash(relDir))
	if err != nil || len(entries) == 0 {
		return false
	}
	hasSkillMD := false
	for _, ent := range entries {
		switch ent.Name() {
		case "SKILL.md":
			if !isManagedRegularFile(projRoot, filepath.Join(relDir, ent.Name())) {
				return false
			}
			hasSkillMD = true
		case "references":
			if !isManagedReferencesDirOnly(projRoot, filepath.Join(relDir, ent.Name())) {
				return false
			}
		default:
			return false
		}
	}
	return hasSkillMD
}

func isManagedRegularFile(projRoot *os.Root, relFile string) bool {
	info, err := projRoot.Lstat(relFile)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := projRoot.ReadFile(relFile)
	return err == nil && strings.Contains(string(data), managedHeader)
}

func isManagedReferencesDirOnly(projRoot *os.Root, relRefDir string) bool {
	info, err := projRoot.Lstat(relRefDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	entries, err := fs.ReadDir(projRoot.FS(), filepath.ToSlash(relRefDir))
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			return false
		}
		if !isManagedRegularFile(projRoot, filepath.Join(relRefDir, ent.Name())) {
			return false
		}
	}
	return true
}

func pruneEmptyDirHierarchy(projRoot *os.Root, relDir string, depth int) {
	cur := relDir
	for i := 0; i < depth; i++ {
		if cur == "." || cur == "" {
			return
		}
		if rmErr := projRoot.Remove(cur); rmErr != nil {
			return
		}
		cur = filepath.Dir(cur)
	}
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

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedBoolKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedSymlinkKeys(m map[string]symlinkSpec) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func isValidTarget(t Target) bool {
	return t == TargetClaude
}

func cleanProjectDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "."
	}
	return filepath.Clean(trimmed)
}
