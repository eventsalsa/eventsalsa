package kit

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

//go:embed assets/rules/eventsalsa.md assets/skills assets/addons
var assetsFS embed.FS

// Target identifies an optional compatibility target installed as symlinks over the AGENTS.md / .agents baseline.
type Target string

const (
	// TargetClaude installs CLAUDE.md and .claude/skills/<name> symlinks pointing to AGENTS.md and .agents/skills/.
	TargetClaude Target = "claude"
)

// Addon identifies an optional composable context add-on.
type Addon string

const (
	// AddonDLQ adds PostgreSQL dead-letter queue guardrails and consumer/Watermill/CLI integration references.
	AddonDLQ Addon = "dlq"
	// AddonFx adds Uber fx DI module boundary, middleware group, and fx.Decorate testability rules.
	AddonFx Addon = "fx"
	// AddonGitHubCI adds GitHub Actions CI/Security + choreography PR diff workflow context.
	AddonGitHubCI Addon = "github-ci"
	// AddonGuidedReview adds local AI-assisted review walkthroughs for single and stacked PRs.
	AddonGuidedReview Addon = "guided-review"
	// AddonMonorepo adds monolith-first monorepo layout, blast-radius Shared Kernel, and trunk-based release/hotfix guidance.
	AddonMonorepo Addon = "monorepo"
	// AddonOpenAPIOgen adds contract-first OpenAPI + ogen transport handler context.
	AddonOpenAPIOgen Addon = "openapi-ogen"
	// AddonPRWorkflows adds guidance for fitting eventsalsa choreography diffs and graph previews into PR workflows.
	AddonPRWorkflows Addon = "pr-workflows"
	// AddonProtoBuf adds Protobuf + buf contract context (*pb pointer safety, timestamppb guards).
	AddonProtoBuf Addon = "proto-buf"
	// AddonSchemaIsolation adds PostgreSQL schema-level BC isolation using LOGIN NOINHERIT CQRS roles and SET LOCAL ROLE.
	AddonSchemaIsolation Addon = "schema-isolation"
	// AddonStorming adds interactive Event Storming workshop facilitation producing .choreo specs and living domain.md specifications.
	AddonStorming Addon = "storming"
	// AddonTestingE2E adds black-box end-to-end testing guardrails and Venom / Bruno OpenCollection references.
	AddonTestingE2E Addon = "testing-e2e"
	// AddonUX adds optional client UI/UX spec separation guidance (DESIGN.md + ux.md under specs/_ux/).
	AddonUX Addon = "ux"
)

const (
	beginMarker       = "<!-- eventsalsa-kit:begin -->"
	endMarker         = "<!-- eventsalsa-kit:end -->"
	managedHeader     = "<!-- managed-by: eventsalsa.dev/kit -->"
	addonsBeginPrefix = "<!-- eventsalsa-kit-addons: "
	addonsEndSuffix   = " -->"
)

// Skill describes one embedded core agent skill bundled inside eventsalsa.dev/kit.
type Skill struct {
	References  map[string]string
	Name        string
	Description string
	Content     string
}

// AddonPack describes one optional composable context/skill pack bundled inside eventsalsa.dev/kit.
type AddonPack struct {
	References  map[string]string
	ID          Addon
	Name        string
	Summary     string
	Description string
	Content     string
}

// Pack identifies a curated bundle of related optional Eventsalsa add-ons.
type Pack string

const (
	// PackRecommended enables the opinionated production service add-on bundle.
	PackRecommended Pack = "recommended"
)

// PackDefinition describes a curated bundle of optional add-on IDs.
type PackDefinition struct {
	ID          Pack
	Description string
	Addons      []Addon
}

// InstallOptions configures where and how embedded rules, skills, packs, and add-ons are installed.
type InstallOptions struct {
	ProjectDir string
	Targets    []Target
	Packs      []Pack
	Addons     []Addon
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

// AllAddons returns every supported optional add-on ID in deterministic order.
func AllAddons() []Addon {
	return []Addon{
		AddonDLQ,
		AddonFx,
		AddonGitHubCI,
		AddonGuidedReview,
		AddonMonorepo,
		AddonOpenAPIOgen,
		AddonPRWorkflows,
		AddonProtoBuf,
		AddonSchemaIsolation,
		AddonStorming,
		AddonTestingE2E,
		AddonUX,
	}
}

// AllPacks returns every curated add-on bundle pack in deterministic order.
func AllPacks() []PackDefinition {
	return []PackDefinition{
		{
			ID:          PackRecommended,
			Description: "Opinionated production service add-ons (DI, Protobuf, schema isolation, DLQ, E2E, CI, PR workflows)",
			Addons: []Addon{
				AddonDLQ,
				AddonFx,
				AddonGitHubCI,
				AddonPRWorkflows,
				AddonProtoBuf,
				AddonSchemaIsolation,
				AddonTestingE2E,
			},
		},
	}
}

// ExpandPacks resolves one or more packs into deduplicated, sorted add-on IDs.
func ExpandPacks(packs ...Pack) ([]Addon, error) {
	if len(packs) == 0 {
		return nil, nil
	}
	defs := AllPacks()
	byID := make(map[Pack][]Addon, len(defs))
	for _, p := range defs {
		byID[p.ID] = p.Addons
	}
	var collected []Addon
	for _, p := range packs {
		addons, ok := byID[p]
		if !ok {
			return nil, fmt.Errorf("kit: unknown pack %q (want %s, or none)", p, validPackNames())
		}
		collected = append(collected, addons...)
	}
	return MergeAddons(collected), nil
}

// MergeAddons combines add-on slices into a deduplicated, sorted list.
func MergeAddons(groups ...[]Addon) []Addon {
	seen := make(map[Addon]bool)
	for _, g := range groups {
		for _, a := range g {
			seen[a] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]Addon, 0, len(seen))
	for a := range seen {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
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
		if deprecatedTarget(token) {
			return nil, deprecatedTargetError(raw)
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

// ParsePacks parses a comma-separated list of curated add-on packs ("none" or "" returns empty).
func ParsePacks(csv string) ([]Pack, error) {
	trimmed := strings.TrimSpace(csv)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return nil, nil
	}
	return parseTokenCSV(trimmed, "pack", "packs", isValidPack, validPackNames()+", or none")
}

// ParseAddons parses a comma-separated list of optional add-on identifiers ("none"/"", "all").
func ParseAddons(csv string) ([]Addon, error) {
	trimmed := strings.TrimSpace(csv)
	if trimmed == "" || strings.EqualFold(trimmed, "none") {
		return nil, nil
	}
	if strings.EqualFold(trimmed, "all") {
		return AllAddons(), nil
	}
	return parseTokenCSV(trimmed, "add-on", "add-ons", isValidAddon, validAddonNames()+", all, or none")
}

func parseTokenCSV[T ~string](
	trimmed, singular, plural string,
	isValid func(T) bool,
	validHint string,
) ([]T, error) {
	parts := strings.Split(trimmed, ",")
	seen := make(map[T]bool, len(parts))
	out := make([]T, 0, len(parts))
	for _, raw := range parts {
		token := strings.ToLower(strings.TrimSpace(raw))
		if token == "" {
			return nil, fmt.Errorf("kit: empty %s name in %q", singular, trimmed)
		}
		if token == "none" {
			return nil, fmt.Errorf(`kit: "none" cannot be combined with other %s`, plural)
		}
		val := T(token)
		if !isValid(val) {
			return nil, fmt.Errorf("kit: unknown %s %q (want %s)", singular, raw, validHint)
		}
		if !seen[val] {
			seen[val] = true
			out = append(out, val)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// DetectInstalledTargets inspects projectDir and returns optional compatibility targets that appear configured.
func DetectInstalledTargets(projectDir string) []Target {
	root := cleanProjectDir(projectDir)
	if hasClaudeTargetInstalled(root) {
		return []Target{TargetClaude}
	}
	return nil
}

func hasClaudeTargetInstalled(root string) bool {
	return hasClaudeInstructionInstalled(root) || hasClaudeSkillInstalled(root)
}

func hasClaudeInstructionInstalled(root string) bool {
	claudeMD := filepath.Join(root, "CLAUDE.md")
	info, err := os.Lstat(claudeMD)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, rErr := os.Readlink(claudeMD)
		return rErr == nil && filepath.Clean(target) == "AGENTS.md"
	}
	// Detect legacy non-symlink kit-managed CLAUDE.md during upgrades.
	// #nosec G304 -- caller project directory file path
	//nolint:gosec // G304: caller project directory file path
	data, rErr := os.ReadFile(filepath.Clean(claudeMD))
	return rErr == nil && strings.Contains(string(data), beginMarker)
}

func hasClaudeSkillInstalled(root string) bool {
	skillsDir := filepath.Join(root, ".claude", "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "eventsalsa-") {
			continue
		}
		if isManagedClaudeSkillEntry(filepath.Join(skillsDir, name), name) {
			return true
		}
	}
	return false
}

func isManagedClaudeSkillEntry(entryPath, name string) bool {
	info, err := os.Lstat(entryPath)
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, rErr := os.Readlink(entryPath)
		return rErr == nil && filepath.ToSlash(filepath.Clean(target)) == "../../.agents/skills/"+name
	}
	// #nosec G304 -- caller project directory skill file path
	//nolint:gosec // G304: caller project directory skill file path
	data, rErr := os.ReadFile(filepath.Join(entryPath, "SKILL.md"))
	return rErr == nil && strings.Contains(string(data), managedHeader)
}

// DetectInstalledAddons inspects projectDir for previously enabled optional add-on packs.
func DetectInstalledAddons(projectDir string) ([]Addon, error) {
	root := cleanProjectDir(projectDir)
	ruleFiles := []string{
		filepath.Join(root, "AGENTS.md"),
		filepath.Join(root, ".rules"),
		filepath.Join(root, "CLAUDE.md"),
		filepath.Join(root, ".agents", "rules", "eventsalsa.md"),
		filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc"),
	}
	var detected []Addon
	for _, rf := range ruleFiles {
		addons, err := readAddonsMarker(rf)
		if err != nil {
			return nil, err
		}
		detected = append(detected, addons...)
	}

	addons, err := Addons()
	if err != nil {
		return nil, err
	}
	for i := range addons {
		if hasAddonSkillDir(root, &addons[i]) {
			detected = append(detected, addons[i].ID)
		}
	}

	return MergeAddons(detected), nil
}

func hasAddonSkillDir(root string, addon *AddonPack) bool {
	candidates := []string{
		filepath.Join(root, ".agents", "skills", addon.Name, "SKILL.md"),
		filepath.Join(root, ".claude", "skills", addon.Name, "SKILL.md"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return true
		}
	}
	return false
}

func readAddonsMarker(path string) ([]Addon, error) {
	clean := filepath.Clean(path)
	// #nosec G304 -- target path derived from caller ProjectDir
	//nolint:gosec // G304: target path derived from caller ProjectDir
	data, err := os.ReadFile(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: read %s: %w", clean, err)
	}
	content := string(data)
	startIdx, endIdx, found, err := findManagedBlock(content)
	if err != nil {
		return nil, fmt.Errorf("kit: parse managed block in %s: %w", clean, err)
	}
	if !found {
		return nil, nil
	}
	block := content[startIdx+len(beginMarker) : endIdx]
	start := strings.Index(block, addonsBeginPrefix)
	if start < 0 {
		return nil, nil
	}
	rest := block[start+len(addonsBeginPrefix):]
	end := strings.Index(rest, addonsEndSuffix)
	if end < 0 {
		return nil, fmt.Errorf("kit: unclosed add-ons marker in %s", clean)
	}
	rawList := rest[:end]
	if strings.Contains(rawList, "\n") {
		return nil, fmt.Errorf("kit: multiline add-ons marker in %s", clean)
	}
	if strings.Contains(rest[end+len(addonsEndSuffix):], addonsBeginPrefix) {
		return nil, fmt.Errorf("kit: duplicate add-ons marker in %s", clean)
	}
	parts := strings.Split(rawList, ",")
	out := make([]Addon, 0, len(parts))
	for _, raw := range parts {
		token := strings.ToLower(strings.TrimSpace(raw))
		if token == "" {
			return nil, fmt.Errorf("kit: empty add-on name in marker %q in %s", rawList, clean)
		}
		a := Addon(token)
		if !isValidAddon(a) {
			return nil, fmt.Errorf("kit: unknown add-on %q in %s (want %s)", strings.TrimSpace(raw), clean, validAddonNames())
		}
		out = append(out, a)
	}
	return MergeAddons(out), nil
}

// RulesContent returns the embedded authoritative Eventsalsa rules markdown document.
func RulesContent() (string, error) {
	data, err := assetsFS.ReadFile("assets/rules/eventsalsa.md")
	if err != nil {
		return "", fmt.Errorf("kit: read embedded rules: %w", err)
	}
	return string(data), nil
}

// Skills returns all embedded core Eventsalsa agent skills sorted by skill name.
func Skills() ([]Skill, error) {
	entries, err := fs.ReadDir(assetsFS, "assets/skills")
	if err != nil {
		return nil, fmt.Errorf("kit: list embedded skills: %w", err)
	}
	skills := make([]Skill, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		baseDir := "assets/skills/" + ent.Name()
		raw, rErr := assetsFS.ReadFile(baseDir + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("kit: read skill %s: %w", ent.Name(), rErr)
		}
		refs, refErr := loadReferences(baseDir)
		if refErr != nil {
			return nil, fmt.Errorf("kit: load references for skill %s: %w", ent.Name(), refErr)
		}
		content := string(raw)
		skills = append(skills, Skill{
			Name:        ent.Name(),
			Description: extractFrontmatterField(content, "description"),
			Content:     content,
			References:  refs,
		})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, nil
}

// Addons returns all embedded optional Eventsalsa add-on context packs sorted by add-on ID.
func Addons() ([]AddonPack, error) {
	entries, err := fs.ReadDir(assetsFS, "assets/addons")
	if err != nil {
		return nil, fmt.Errorf("kit: list embedded add-ons: %w", err)
	}
	packs := make([]AddonPack, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		baseDir := "assets/addons/" + ent.Name()
		raw, rErr := assetsFS.ReadFile(baseDir + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("kit: read add-on %s: %w", ent.Name(), rErr)
		}
		refs, refErr := loadReferences(baseDir)
		if refErr != nil {
			return nil, fmt.Errorf("kit: load references for add-on %s: %w", ent.Name(), refErr)
		}
		content := string(raw)
		id := Addon(extractFrontmatterField(content, "addon"))
		if id == "" {
			id = Addon(ent.Name())
		}
		packs = append(packs, AddonPack{
			ID:          id,
			Name:        extractFrontmatterField(content, "name"),
			Summary:     extractFrontmatterField(content, "summary"),
			Description: extractFrontmatterField(content, "description"),
			Content:     content,
			References:  refs,
		})
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].ID < packs[j].ID })
	return packs, nil
}

func loadReferences(baseDir string) (map[string]string, error) {
	refDir := baseDir + "/references"
	entries, err := fs.ReadDir(assetsFS, refDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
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
		raw, rErr := assetsFS.ReadFile(refDir + "/" + ent.Name())
		if rErr != nil {
			return nil, rErr
		}
		if refs == nil {
			refs = make(map[string]string, len(entries))
		}
		refs["references/"+ent.Name()] = string(raw)
	}
	return refs, nil
}

// Install renders and writes embedded rules, skills, and selected optional add-ons into opts.ProjectDir idempotently.
//
//nolint:gocritic // hugeParam: value InstallOptions struct simplifies caller literals
func Install(opts InstallOptions) (actions []FileAction, err error) {
	root := cleanProjectDir(opts.ProjectDir)
	targets, err := resolveTargets(opts.Targets)
	if err != nil {
		return nil, err
	}
	allPacks, err := Addons()
	if err != nil {
		return nil, err
	}
	selectedPacks, activeAddons, err := resolveAddonPacks(opts.Packs, opts.Addons, allPacks)
	if err != nil {
		return nil, err
	}
	rules, err := RulesContent()
	if err != nil {
		return nil, err
	}
	skills, err := Skills()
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
	if err := planBaseline(projRoot, root, rules, skills, allPacks, selectedPacks, activeAddons, &plan); err != nil {
		return nil, err
	}
	planLegacyRuleCleanup(projRoot, root, &plan)
	planClaudeTarget(root, containsTarget(targets, TargetClaude), skills, allPacks, activeAddons, &plan)
	return executeInstallPlan(projRoot, root, &plan, opts.DryRun)
}

func resolveTargets(targets []Target) ([]Target, error) {
	for _, t := range targets {
		if deprecatedTarget(string(t)) {
			return nil, deprecatedTargetError(string(t))
		}
		if !isValidTarget(t) {
			return nil, fmt.Errorf("kit: unsupported target %q", t)
		}
	}
	return targets, nil
}

func deprecatedTarget(token string) bool {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "agents-md", "antigravity", "cursor", "zed":
		return true
	default:
		return false
	}
}

func deprecatedTargetError(raw string) error {
	return fmt.Errorf(
		"kit: target %q has been removed — AGENTS.md and .agents/skills/ are always installed by default; use -targets claude only for Claude Code symlinks (or omit -targets)",
		raw,
	)
}

func containsTarget(targets []Target, want Target) bool {
	for _, t := range targets {
		if t == want {
			return true
		}
	}
	return false
}

func resolveAddonPacks(
	packs []Pack,
	requested []Addon,
	allPacks []AddonPack,
) ([]AddonPack, map[Addon]bool, error) {
	packAddons, err := ExpandPacks(packs...)
	if err != nil {
		return nil, nil, err
	}
	merged := MergeAddons(packAddons, requested)
	active := make(map[Addon]bool, len(merged))
	for _, a := range merged {
		if !isValidAddon(a) {
			return nil, nil, fmt.Errorf("kit: unsupported add-on %q", a)
		}
		active[a] = true
	}
	selected := make([]AddonPack, 0, len(active))
	for i := range allPacks {
		if active[allPacks[i].ID] {
			selected = append(selected, allPacks[i])
		}
	}
	return selected, active, nil
}

type symlinkSpec struct {
	targetRel     string
	isInstruction bool
}

type installPlan struct {
	writes          map[string]string
	removals        map[string]bool
	symlinks        map[string]symlinkSpec
	symlinkRemovals map[string]symlinkSpec
	fencedCleanups  map[string]bool
}

func newInstallPlan() installPlan {
	return installPlan{
		writes:          make(map[string]string),
		removals:        make(map[string]bool),
		symlinks:        make(map[string]symlinkSpec),
		symlinkRemovals: make(map[string]symlinkSpec),
		fencedCleanups:  make(map[string]bool),
	}
}

func executeInstallPlan(projRoot *os.Root, root string, plan *installPlan, dryRun bool) ([]FileAction, error) {
	writePaths := sortedMapKeys(plan.writes)
	symlinkPaths := sortedSymlinkKeys(plan.symlinks)
	removePaths := sortedBoolKeys(plan.removals)
	removeLinkPaths := sortedSymlinkKeys(plan.symlinkRemovals)
	cleanupPaths := sortedBoolKeys(plan.fencedCleanups)

	if err := validateInstallPlan(
		projRoot, root, plan.symlinks, writePaths, symlinkPaths, removePaths, removeLinkPaths, cleanupPaths,
	); err != nil {
		return nil, err
	}

	actions := make([]FileAction, 0, len(writePaths)+len(symlinkPaths)+len(removePaths)+len(removeLinkPaths)+len(cleanupPaths))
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
	for _, p := range cleanupPaths {
		act, clErr := cleanupLegacyFencedFile(projRoot, root, p, dryRun)
		if clErr != nil {
			return nil, clErr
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
	symlinks map[string]symlinkSpec,
	writePaths, symlinkPaths, removePaths, removeLinkPaths, cleanupPaths []string,
) error {
	for _, p := range writePaths {
		if _, _, err := checkManagedTarget(projRoot, root, p); err != nil {
			return err
		}
	}
	for _, p := range symlinkPaths {
		rel, err := checkConfinedPath(projRoot, root, p)
		if err != nil {
			return err
		}
		if projRoot != nil {
			if _, sErr := inspectExistingSymlinkTarget(projRoot, filepath.Clean(p), rel, symlinks[p]); sErr != nil {
				return sErr
			}
		}
	}
	for _, group := range [][]string{removePaths, removeLinkPaths, cleanupPaths} {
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
	allPacks, selectedPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) error {
	agentsPath := filepath.Join(root, "AGENTS.md")
	rendered, err := renderBlockFile(projRoot, root, agentsPath, renderCombinedBlock(rules, skills, selectedPacks))
	if err != nil {
		return err
	}
	plan.writes[agentsPath] = rendered
	planSkillDirectory(projRoot, root, filepath.Join(root, ".agents", "skills"), skills, allPacks, activeAddons, plan)
	return nil
}

func planLegacyRuleCleanup(projRoot *os.Root, root string, plan *installPlan) {
	// Clean up obsolete kit-managed rule and retired skill files while keeping user files intact.
	plan.removals[filepath.Join(root, ".agents", "rules", "eventsalsa.md")] = true
	plan.removals[filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc")] = true
	for _, retired := range []string{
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
	} {
		skillDir := filepath.Join(root, ".agents", "skills", retired)
		plan.removals[filepath.Join(skillDir, "SKILL.md")] = true
		planStaleReferences(projRoot, root, skillDir, nil, plan)
		plan.symlinkRemovals[filepath.Join(root, ".claude", "skills", retired)] = symlinkSpec{
			targetRel: "../../.agents/skills/" + retired,
		}
	}
	plan.fencedCleanups[filepath.Join(root, ".rules")] = true
}

func planClaudeTarget(
	root string,
	enabled bool,
	coreSkills []Skill,
	allPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) {
	claudeMD := filepath.Join(root, "CLAUDE.md")
	claudeSkillsDir := filepath.Join(root, ".claude", "skills")
	if !enabled {
		plan.symlinkRemovals[claudeMD] = symlinkSpec{targetRel: "AGENTS.md", isInstruction: true}
		for i := range coreSkills {
			name := coreSkills[i].Name
			plan.symlinkRemovals[filepath.Join(claudeSkillsDir, name)] = symlinkSpec{
				targetRel: "../../.agents/skills/" + name,
			}
		}
		for i := range allPacks {
			name := allPacks[i].Name
			plan.symlinkRemovals[filepath.Join(claudeSkillsDir, name)] = symlinkSpec{
				targetRel: "../../.agents/skills/" + name,
			}
		}
		return
	}

	plan.symlinks[claudeMD] = symlinkSpec{targetRel: "AGENTS.md", isInstruction: true}
	for i := range coreSkills {
		name := coreSkills[i].Name
		plan.symlinks[filepath.Join(claudeSkillsDir, name)] = symlinkSpec{
			targetRel: "../../.agents/skills/" + name,
		}
	}
	for i := range allPacks {
		name := allPacks[i].Name
		linkPath := filepath.Join(claudeSkillsDir, name)
		spec := symlinkSpec{
			targetRel: "../../.agents/skills/" + name,
		}
		if activeAddons[allPacks[i].ID] {
			plan.symlinks[linkPath] = spec
		} else {
			plan.symlinkRemovals[linkPath] = spec
		}
	}
}

func planSkillDirectory(
	projRoot *os.Root,
	root string,
	skillsDir string,
	coreSkills []Skill,
	allPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) {
	for i := range coreSkills {
		skillDir := filepath.Join(skillsDir, coreSkills[i].Name)
		plan.writes[filepath.Join(skillDir, "SKILL.md")] = stampSkillContent(coreSkills[i].Content)
		planSkillReferences(projRoot, root, skillDir, coreSkills[i].References, true, plan)
	}
	for i := range allPacks {
		skillDir := filepath.Join(skillsDir, allPacks[i].Name)
		sp := filepath.Join(skillDir, "SKILL.md")
		if activeAddons[allPacks[i].ID] {
			plan.writes[sp] = stampSkillContent(allPacks[i].Content)
			planSkillReferences(projRoot, root, skillDir, allPacks[i].References, true, plan)
		} else {
			plan.removals[sp] = true
			planSkillReferences(projRoot, root, skillDir, allPacks[i].References, false, plan)
		}
	}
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
	if strings.Contains(content, managedHeader) {
		return content
	}
	return managedHeader + "\n\n" + content
}

func appendAddonsMarker(b *strings.Builder, selectedPacks []AddonPack) {
	if len(selectedPacks) == 0 {
		return
	}
	ids := make([]string, len(selectedPacks))
	for i := range selectedPacks {
		ids[i] = string(selectedPacks[i].ID)
	}
	b.WriteString("\n\n")
	b.WriteString(addonsBeginPrefix)
	b.WriteString(strings.Join(ids, ","))
	b.WriteString(addonsEndSuffix)
}

func renderCombinedBlock(rules string, skills []Skill, selectedPacks []AddonPack) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rules))
	appendAddonsMarker(&b, selectedPacks)
	b.WriteString("\n\n## Active Eventsalsa Skills\n\n")
	b.WriteString(
		"Full skill guides live in `.agents/skills/<name>/SKILL.md` (with optional idiomatic examples under `references/`):\n\n",
	)
	for i := range skills {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", skills[i].Name, skills[i].Description)
	}
	for i := range selectedPacks {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", selectedPacks[i].Name, selectedPacks[i].Summary)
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
		return cleanupLegacyFencedFile(projRoot, root, clean, dryRun)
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

func cleanupLegacyFencedFile(projRoot *os.Root, root, path string, dryRun bool) (*FileAction, error) {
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
	raw, rErr := projRoot.ReadFile(rel)
	if rErr != nil {
		return nil, fmt.Errorf("kit: read %s: %w", clean, rErr)
	}
	stripped, hadBlock, err := stripKitFencedBlock(string(raw))
	if err != nil {
		return nil, fmt.Errorf("kit: %s: %w", clean, err)
	}
	if !hadBlock {
		return nil, nil
	}
	return applyStrippedFile(projRoot, clean, rel, stripped, dryRun)
}

func applyStrippedFile(projRoot *os.Root, clean, rel, stripped string, dryRun bool) (*FileAction, error) {
	if strings.TrimSpace(stripped) == "" {
		if !dryRun {
			if rmErr := projRoot.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
			}
		}
		return &FileAction{Path: clean, Status: "removed"}, nil
	}
	if !dryRun {
		if wErr := projRoot.WriteFile(rel, []byte(stripped), 0o600); wErr != nil {
			return nil, fmt.Errorf("kit: write %s: %w", clean, wErr)
		}
	}
	return &FileAction{Path: clean, Status: "updated"}, nil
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

func isValidAddon(a Addon) bool {
	for _, valid := range AllAddons() {
		if a == valid {
			return true
		}
	}
	return false
}

func isValidPack(p Pack) bool {
	for _, def := range AllPacks() {
		if p == def.ID {
			return true
		}
	}
	return false
}

func validAddonNames() string {
	all := AllAddons()
	names := make([]string, len(all))
	for i := range all {
		names[i] = string(all[i])
	}
	return strings.Join(names, ", ")
}

func validPackNames() string {
	all := AllPacks()
	names := make([]string, len(all))
	for i := range all {
		names[i] = string(all[i].ID)
	}
	return strings.Join(names, ", ")
}

func cleanProjectDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "."
	}
	return filepath.Clean(trimmed)
}
