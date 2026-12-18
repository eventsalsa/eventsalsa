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

//go:embed assets/rules/eventsalsa.md assets/skills/*/SKILL.md assets/addons/*/SKILL.md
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
	// AddonConsumer adds async consumer Projector/Reactor, pool sizing, and DLQ guidance.
	AddonConsumer Addon = "consumer"
	// AddonEncryption adds envelope encryption, @encrypt lifecycle (erasable/rotatable), blind indexing, and crypto-shredding rules.
	AddonEncryption Addon = "encryption"
	// AddonEventSourcing adds store partitioning, directory-versioned eventmap-gen upcasting, and snapshots.
	AddonEventSourcing Addon = "event-sourcing"
	// AddonFx adds Uber fx DI module boundary, middleware group, and fx.Decorate testability rules.
	AddonFx Addon = "fx"
	// AddonGitHubCI adds GitHub Actions CI/Security + choreography PR diff workflow context.
	AddonGitHubCI Addon = "github-ci"
	// AddonGoArchLint adds .go-arch-lint.yml package & vendor allowlist matrix context.
	AddonGoArchLint Addon = "go-arch-lint"
	// AddonMonorepo adds monolith-first monorepo layout, blast-radius Shared Kernel, and trunk-based release/hotfix guidance.
	AddonMonorepo Addon = "monorepo"
	// AddonOpenAPIOgen adds contract-first OpenAPI + ogen transport handler context.
	AddonOpenAPIOgen Addon = "openapi-ogen"
	// AddonOracle adds clean-room verification oracle stages (symbolic gates, Spec Closure -> spectest traceability, blind acceptance tests, fidelity, and infra.md drift audits).
	AddonOracle Addon = "oracle"
	// AddonPackageLayout adds single-responsibility layer decomposition, cohesive infra packaging, and flat entrypoint-aligned integration suite guidance.
	AddonPackageLayout Addon = "package-layout"
	// AddonPostgres adds cqrs/persistence/postgres tx ownership, inline projections, and PgBouncer rules.
	AddonPostgres Addon = "postgres"
	// AddonPRWorkflows adds guidance for fitting eventsalsa choreography diffs and graph previews into PR workflows.
	AddonPRWorkflows Addon = "pr-workflows"
	// AddonProtoBuf adds Protobuf + buf contract context (*pb pointer safety, timestamppb guards).
	AddonProtoBuf Addon = "proto-buf"
	// AddonSpecWorkflow adds the architect-led spec-first workflow across spec negotiation, cohesive building, and Oracle verification.
	AddonSpecWorkflow Addon = "spec-workflow"
	// AddonStorming adds interactive Event Storming workshop facilitation producing .choreo specs and living domain.md specifications.
	AddonStorming Addon = "storming"
	// AddonTestcontainers adds PostgreSQL testcontainers integration & scenario purity context.
	AddonTestcontainers Addon = "testcontainers"
	// AddonWatermill adds outbox-free Reactor relays, SQL outboxes, shared Router, and causation rules.
	AddonWatermill Addon = "watermill"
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
	Name        string
	Description string
	Content     string
}

// AddonPack describes one optional composable context/skill pack bundled inside eventsalsa.dev/kit.
type AddonPack struct {
	ID          Addon
	Name        string
	Summary     string
	Description string
	Content     string
}

// Pack identifies a curated bundle of related optional Eventsalsa add-ons.
type Pack string

const (
	// PackRecommended enables the opinionated spec-driven Event Sourcing, CQRS, and Oracle verification add-on suite.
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
		AddonConsumer,
		AddonEncryption,
		AddonEventSourcing,
		AddonFx,
		AddonGitHubCI,
		AddonGoArchLint,
		AddonMonorepo,
		AddonOpenAPIOgen,
		AddonOracle,
		AddonPackageLayout,
		AddonPostgres,
		AddonPRWorkflows,
		AddonProtoBuf,
		AddonSpecWorkflow,
		AddonStorming,
		AddonTestcontainers,
		AddonWatermill,
	}
}

// AllPacks returns every curated add-on bundle pack in deterministic order.
func AllPacks() []PackDefinition {
	return []PackDefinition{
		{
			ID:          PackRecommended,
			Description: "Opinionated spec-driven DDD stack (agent workflow, package layout, Event Sourcing, Postgres, Encryption, consumer, Watermill, Protobuf, go-arch-lint, testcontainers, oracle, CI)",
			Addons: []Addon{
				AddonConsumer,
				AddonEncryption,
				AddonEventSourcing,
				AddonGitHubCI,
				AddonGoArchLint,
				AddonOracle,
				AddonPackageLayout,
				AddonPostgres,
				AddonProtoBuf,
				AddonSpecWorkflow,
				AddonTestcontainers,
				AddonWatermill,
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
func DetectInstalledAddons(projectDir string) []Addon {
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
		detected = append(detected, readAddonsMarker(rf)...)
	}

	if addons, err := Addons(); err == nil {
		for i := range addons {
			if hasAddonSkillDir(root, &addons[i]) {
				detected = append(detected, addons[i].ID)
			}
		}
	}

	return MergeAddons(detected)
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

func readAddonsMarker(path string) []Addon {
	clean := filepath.Clean(path)
	// #nosec G304 -- target path derived from caller ProjectDir
	//nolint:gosec // G304: target path derived from caller ProjectDir
	data, err := os.ReadFile(clean)
	if err != nil {
		return nil
	}
	content := string(data)
	start := strings.Index(content, addonsBeginPrefix)
	if start < 0 {
		return nil
	}
	rest := content[start+len(addonsBeginPrefix):]
	end := strings.Index(rest, addonsEndSuffix)
	if end < 0 {
		return nil
	}
	var out []Addon
	for _, raw := range strings.Split(rest[:end], ",") {
		a := Addon(strings.ToLower(strings.TrimSpace(raw)))
		if isValidAddon(a) {
			out = append(out, a)
		}
	}
	return MergeAddons(out)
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
		raw, rErr := assetsFS.ReadFile("assets/skills/" + ent.Name() + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("kit: read skill %s: %w", ent.Name(), rErr)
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
		raw, rErr := assetsFS.ReadFile("assets/addons/" + ent.Name() + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("kit: read add-on %s: %w", ent.Name(), rErr)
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
		})
	}
	sort.Slice(packs, func(i, j int) bool { return packs[i].ID < packs[j].ID })
	return packs, nil
}

// Install renders and writes embedded rules, skills, and selected optional add-ons into opts.ProjectDir idempotently.
//
//nolint:gocritic // hugeParam: value InstallOptions struct simplifies caller literals
func Install(opts InstallOptions) ([]FileAction, error) {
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

	plan := newInstallPlan()
	planBaseline(root, rules, skills, allPacks, selectedPacks, activeAddons, &plan)
	planLegacyRuleCleanup(root, &plan)
	planClaudeTarget(root, containsTarget(targets, TargetClaude), skills, allPacks, activeAddons, &plan)
	return executeInstallPlan(&plan, opts.DryRun)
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

func executeInstallPlan(plan *installPlan, dryRun bool) ([]FileAction, error) {
	writePaths := sortedMapKeys(plan.writes)
	symlinkPaths := sortedSymlinkKeys(plan.symlinks)
	removePaths := sortedBoolKeys(plan.removals)
	removeLinkPaths := sortedSymlinkKeys(plan.symlinkRemovals)
	cleanupPaths := sortedBoolKeys(plan.fencedCleanups)

	actions := make([]FileAction, 0, len(writePaths)+len(symlinkPaths)+len(removePaths)+len(removeLinkPaths)+len(cleanupPaths))
	for _, p := range writePaths {
		act, applyErr := applyManagedFile(p, plan.writes[p], dryRun)
		if applyErr != nil {
			return nil, applyErr
		}
		actions = append(actions, act)
	}
	for _, p := range symlinkPaths {
		act, symErr := applyCompatibilitySymlink(p, plan.symlinks[p], dryRun)
		if symErr != nil {
			return nil, symErr
		}
		actions = append(actions, act)
	}
	for _, p := range removePaths {
		act, rmErr := removeManagedSkillFile(p, dryRun)
		if rmErr != nil {
			return nil, rmErr
		}
		if act != nil {
			actions = append(actions, *act)
		}
	}
	for _, p := range removeLinkPaths {
		act, rmErr := removeCompatibilitySymlink(p, plan.symlinkRemovals[p], dryRun)
		if rmErr != nil {
			return nil, rmErr
		}
		if act != nil {
			actions = append(actions, *act)
		}
	}
	for _, p := range cleanupPaths {
		act, clErr := cleanupLegacyFencedFile(p, dryRun)
		if clErr != nil {
			return nil, clErr
		}
		if act != nil {
			actions = append(actions, *act)
		}
	}
	return actions, nil
}

func planBaseline(
	root, rules string,
	skills []Skill,
	allPacks, selectedPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) {
	agentsPath := filepath.Join(root, "AGENTS.md")
	plan.writes[agentsPath] = renderBlockFile(agentsPath, renderCombinedBlock(rules, skills, selectedPacks))
	planSkillDirectory(filepath.Join(root, ".agents", "skills"), skills, allPacks, activeAddons, plan)
}

func planLegacyRuleCleanup(root string, plan *installPlan) {
	// Clean up obsolete kit-managed rule and retired skill files while keeping user files intact.
	plan.removals[filepath.Join(root, ".agents", "rules", "eventsalsa.md")] = true
	plan.removals[filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc")] = true
	for _, retired := range []string{
		"eventsalsa-choreo",
		"eventsalsa-cqrs",
		"eventsalsa-domain",
		"eventsalsa-factory",
	} {
		plan.removals[filepath.Join(root, ".agents", "skills", retired, "SKILL.md")] = true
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
	skillsDir string,
	coreSkills []Skill,
	allPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) {
	for i := range coreSkills {
		sp := filepath.Join(skillsDir, coreSkills[i].Name, "SKILL.md")
		plan.writes[sp] = stampSkillContent(coreSkills[i].Content)
	}
	for i := range allPacks {
		sp := filepath.Join(skillsDir, allPacks[i].Name, "SKILL.md")
		if activeAddons[allPacks[i].ID] {
			plan.writes[sp] = stampSkillContent(allPacks[i].Content)
		} else {
			plan.removals[sp] = true
		}
	}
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
		"Full skill guides live in `.agents/skills/<name>/SKILL.md`:\n\n",
	)
	for i := range skills {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", skills[i].Name, skills[i].Description)
	}
	for i := range selectedPacks {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", selectedPacks[i].Name, selectedPacks[i].Summary)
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
		return FileAction{}, fmt.Errorf("kit: read %s: %w", clean, err)
	}

	if dryRun {
		return FileAction{Path: clean, Status: status}, nil
	}
	// #nosec G301,G703 -- caller project directory
	//nolint:gosec // G301,G703: caller project directory
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return FileAction{}, fmt.Errorf("kit: mkdir %s: %w", filepath.Dir(clean), mkErr)
	}
	// #nosec G306,G703 -- markdown instructions and skill definitions readable by editors/CLI
	//nolint:gosec // G306,G703: markdown instructions and skill definitions
	if wErr := os.WriteFile(clean, []byte(want), 0o600); wErr != nil {
		return FileAction{}, fmt.Errorf("kit: write %s: %w", clean, wErr)
	}
	return FileAction{Path: clean, Status: status}, nil
}

func removeManagedSkillFile(path string, dryRun bool) (*FileAction, error) {
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return nil, nil
	}
	// #nosec G304 -- caller project directory file path
	//nolint:gosec // G304: caller project directory file path
	existing, err := os.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("kit: read %s: %w", clean, err)
	}
	if !strings.Contains(string(existing), managedHeader) {
		return nil, nil
	}
	if !dryRun {
		// #nosec G304,G703 -- caller project directory managed file cleanup
		//nolint:gosec // G304,G703: caller project directory managed file cleanup
		if rmErr := os.Remove(clean); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
		}
		pruneEmptyDirHierarchy(filepath.Dir(clean), 2)
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
}

func applyCompatibilitySymlink(path string, spec symlinkSpec, dryRun bool) (FileAction, error) {
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	status := "created"
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			gotTarget, rErr := os.Readlink(clean)
			if rErr != nil {
				return FileAction{}, fmt.Errorf("kit: readlink %s: %w", clean, rErr)
			}
			if filepath.ToSlash(filepath.Clean(gotTarget)) == spec.targetRel {
				return FileAction{Path: clean, Status: "unchanged"}, nil
			}
			return FileAction{}, fmt.Errorf("kit: %s already symlinks to %q; align or remove it manually before creating link to %q", clean, gotTarget, spec.targetRel)
		}
		if spec.isInstruction {
			// #nosec G304 -- caller project directory file path
			//nolint:gosec // G304: caller project directory file path
			raw, rErr := os.ReadFile(clean)
			if rErr != nil {
				return FileAction{}, fmt.Errorf("kit: read %s: %w", clean, rErr)
			}
			if !isOnlyKitFencedContent(string(raw)) {
				return FileAction{}, fmt.Errorf("kit: existing %s contains custom content; merge notes into AGENTS.md or link %s -> %s manually", clean, filepath.Base(clean), spec.targetRel)
			}
		} else if !isManagedSkillDirOnly(clean) {
			return FileAction{}, fmt.Errorf("kit: existing %s is not solely kit-managed; remove or link %s -> %s manually", clean, clean, spec.targetRel)
		}
		status = "updated"
	} else if !errors.Is(err, os.ErrNotExist) {
		return FileAction{}, fmt.Errorf("kit: stat %s: %w", clean, err)
	}

	if dryRun {
		return FileAction{Path: clean, Status: status}, nil
	}
	if status == "updated" {
		// #nosec G304,G703 -- replacing verified kit-only file/dir with symlink
		//nolint:gosec // G304,G703: replacing verified kit-only file/dir
		if rmErr := os.RemoveAll(clean); rmErr != nil {
			return FileAction{}, fmt.Errorf("kit: replace %s: %w", clean, rmErr)
		}
	}
	// #nosec G301,G703 -- caller project directory
	//nolint:gosec // G301,G703: caller project directory
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return FileAction{}, fmt.Errorf("kit: mkdir %s: %w", filepath.Dir(clean), mkErr)
	}
	if symErr := os.Symlink(spec.targetRel, clean); symErr != nil {
		return FileAction{}, fmt.Errorf("kit: symlink %s -> %s: %w", clean, spec.targetRel, symErr)
	}
	return FileAction{Path: clean, Status: status}, nil
}

func removeCompatibilitySymlink(path string, spec symlinkSpec, dryRun bool) (*FileAction, error) {
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		gotTarget, rErr := os.Readlink(clean)
		if rErr != nil {
			return nil, fmt.Errorf("kit: readlink %s: %w", clean, rErr)
		}
		if filepath.ToSlash(filepath.Clean(gotTarget)) != spec.targetRel {
			return nil, nil
		}
		if !dryRun {
			// #nosec G304,G703 -- removing kit compatibility symlink only
			//nolint:gosec // G304,G703: removing kit compatibility symlink
			if rmErr := os.Remove(clean); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return nil, fmt.Errorf("kit: remove symlink %s: %w", clean, rmErr)
			}
			if !spec.isInstruction {
				pruneEmptyDirHierarchy(filepath.Dir(clean), 2)
			}
		}
		return &FileAction{Path: clean, Status: "removed"}, nil
	}

	if spec.isInstruction {
		return cleanupLegacyFencedFile(clean, dryRun)
	}
	if !isManagedSkillDirOnly(clean) {
		return nil, nil
	}
	if !dryRun {
		// #nosec G304,G703 -- removing legacy kit-only skill dir
		//nolint:gosec // G304,G703: removing legacy kit-only skill dir
		if rmErr := os.RemoveAll(clean); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
		}
		pruneEmptyDirHierarchy(filepath.Dir(clean), 2)
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
}

func cleanupLegacyFencedFile(path string, dryRun bool) (*FileAction, error) {
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit: stat %s: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return nil, nil
	}
	// #nosec G304 -- caller project directory file path
	//nolint:gosec // G304: caller project directory file path
	raw, rErr := os.ReadFile(clean)
	if rErr != nil {
		return nil, fmt.Errorf("kit: read %s: %w", clean, rErr)
	}
	stripped, hadBlock := stripKitFencedBlock(string(raw))
	if !hadBlock {
		return nil, nil
	}
	if strings.TrimSpace(stripped) == "" {
		if !dryRun {
			// #nosec G304,G703 -- caller project directory managed file cleanup
			//nolint:gosec // G304,G703: caller project directory managed file cleanup
			if rmErr := os.Remove(clean); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return nil, fmt.Errorf("kit: remove %s: %w", clean, rmErr)
			}
		}
		return &FileAction{Path: clean, Status: "removed"}, nil
	}
	if !dryRun {
		// #nosec G306,G703 -- markdown instructions readable by editors/CLI
		//nolint:gosec // G306,G703: markdown instructions
		if wErr := os.WriteFile(clean, []byte(stripped), 0o600); wErr != nil {
			return nil, fmt.Errorf("kit: write %s: %w", clean, wErr)
		}
	}
	return &FileAction{Path: clean, Status: "updated"}, nil
}

func isOnlyKitFencedContent(raw string) bool {
	stripped, hadBlock := stripKitFencedBlock(raw)
	return hadBlock && strings.TrimSpace(stripped) == ""
}

func stripKitFencedBlock(raw string) (string, bool) {
	startIdx := strings.Index(raw, beginMarker)
	endIdx := strings.Index(raw, endMarker)
	if startIdx < 0 || endIdx < startIdx {
		return raw, false
	}
	before := strings.TrimRight(raw[:startIdx], "\n")
	after := strings.TrimLeft(raw[endIdx+len(endMarker):], "\n")
	switch {
	case before != "" && after != "":
		return before + "\n\n" + after + "\n", true
	case before != "":
		return before + "\n", true
	case after != "":
		return after, true
	default:
		return "", true
	}
}

func isManagedSkillDirOnly(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "SKILL.md" || entries[0].IsDir() {
		return false
	}
	// #nosec G304 -- caller project directory skill file path
	//nolint:gosec // G304: caller project directory skill file path
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	return err == nil && strings.Contains(string(data), managedHeader)
}

func pruneEmptyDirHierarchy(dir string, depth int) {
	cur := dir
	for i := 0; i < depth; i++ {
		if rmErr := os.Remove(cur); rmErr != nil {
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
