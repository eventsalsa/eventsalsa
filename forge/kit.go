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

//go:embed assets/rules/eventsalsa.md assets/skills/*/SKILL.md assets/addons/*/SKILL.md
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

// Addon identifies an optional composable AI Factory context pack.
type Addon string

const (
	// AddonChoreo adds .choreo spec-driven 4-step AI Factory workflow and test tracing rules.
	AddonChoreo Addon = "choreo"
	// AddonConsumer adds async consumer Projector/Reactor, pool sizing, and DLQ guidance.
	AddonConsumer Addon = "consumer"
	// AddonEncryption adds PII/secret envelope encryption, key-lifecycle rules, KMS, and blind indexing.
	AddonEncryption Addon = "encryption"
	// AddonEventSourcing adds store partitioning, directory-versioned eventmap-gen upcasting, and snapshots.
	AddonEventSourcing Addon = "event-sourcing"
	// AddonFx adds Uber fx DI module boundary, middleware group, and fx.Decorate testability rules.
	AddonFx Addon = "fx"
	// AddonGitHubCI adds GitHub Actions CI/Security + choreography PR diff workflow context.
	AddonGitHubCI Addon = "github-ci"
	// AddonGoArchLint adds .go-arch-lint.yml package & vendor allowlist matrix context.
	AddonGoArchLint Addon = "go-arch-lint"
	// AddonOpenAPIOgen adds contract-first OpenAPI + ogen transport handler context.
	AddonOpenAPIOgen Addon = "openapi-ogen"
	// AddonPostgres adds cqrs/persistence/postgres tx ownership, inline projections, and PgBouncer rules.
	AddonPostgres Addon = "postgres"
	// AddonPRWorkflows adds guidance for fitting eventsalsa choreography diffs and graph previews into PR workflows.
	AddonPRWorkflows Addon = "pr-workflows"
	// AddonProtoBuf adds Protobuf + buf contract context (*pb pointer safety, timestamppb guards).
	AddonProtoBuf Addon = "proto-buf"
	// AddonStorming adds interactive Event Storming workshop facilitation producing .choreo specs and domain briefs.
	AddonStorming Addon = "storming"
	// AddonTestcontainers adds PostgreSQL testcontainers integration & scenario purity context.
	AddonTestcontainers Addon = "testcontainers"
	// AddonWatermill adds outbox-free Reactor relays, SQL outboxes, shared Router, and causation rules.
	AddonWatermill Addon = "watermill"
)

const (
	beginMarker       = "<!-- eventsalsa-forge:begin -->"
	endMarker         = "<!-- eventsalsa-forge:end -->"
	managedHeader     = "<!-- managed-by: eventsalsa.dev/forge -->"
	addonsBeginPrefix = "<!-- eventsalsa-forge-addons: "
	addonsEndSuffix   = " -->"
	cursorBanner      = "---\ndescription: Eventsalsa DDD, Event Sourcing & Clean Architecture Rules\nalwaysApply: true\n---\n\n"
)

// Skill describes one embedded core agent skill bundled inside eventsalsa.dev/forge.
type Skill struct {
	Name        string
	Description string
	Content     string
}

// AddonPack describes one optional composable context/skill pack bundled inside eventsalsa.dev/forge.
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
	// PackAIFactory enables the full spec-driven Event Sourcing AI Factory add-on suite.
	PackAIFactory Pack = "ai-factory"
	// PackCQRSPostgres enables relational CQRS on PostgreSQL with testcontainers-go suites.
	PackCQRSPostgres Pack = "cqrs-postgres"
	// PackEventSourcing enables Event Sourcing, async consumer, Watermill, Postgres, and testcontainers add-ons.
	PackEventSourcing Pack = "event-sourcing"
)

// PackDefinition describes a curated bundle of optional add-on IDs.
type PackDefinition struct {
	ID          Pack
	Description string
	Addons      []Addon
}

// InstallOptions configures where and how embedded AI Factory rules, skills, packs, and add-ons are installed.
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

// AllAddons returns every supported optional add-on ID in deterministic order.
func AllAddons() []Addon {
	return []Addon{
		AddonChoreo,
		AddonConsumer,
		AddonEncryption,
		AddonEventSourcing,
		AddonFx,
		AddonGitHubCI,
		AddonGoArchLint,
		AddonOpenAPIOgen,
		AddonPostgres,
		AddonPRWorkflows,
		AddonProtoBuf,
		AddonStorming,
		AddonTestcontainers,
		AddonWatermill,
	}
}

// AllPacks returns every curated add-on bundle pack in deterministic order.
func AllPacks() []PackDefinition {
	return []PackDefinition{
		{
			ID:          PackAIFactory,
			Description: "Full spec-driven DDD AI Factory (.choreo, Protobuf, crypto-shredding, go-arch-lint, CI)",
			Addons: []Addon{
				AddonChoreo,
				AddonConsumer,
				AddonEncryption,
				AddonEventSourcing,
				AddonGitHubCI,
				AddonGoArchLint,
				AddonPostgres,
				AddonProtoBuf,
				AddonTestcontainers,
				AddonWatermill,
			},
		},
		{
			ID:          PackCQRSPostgres,
			Description: "Relational CQRS with PostgreSQL transactions, testcontainers-go, and go-arch-lint",
			Addons: []Addon{
				AddonGoArchLint,
				AddonPostgres,
				AddonTestcontainers,
			},
		},
		{
			ID:          PackEventSourcing,
			Description: "Schema-isolated Event Sourcing (store/snapshot, consumer, Watermill, PostgreSQL, go-arch-lint)",
			Addons: []Addon{
				AddonConsumer,
				AddonEventSourcing,
				AddonGoArchLint,
				AddonPostgres,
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
			return nil, fmt.Errorf("forge: unknown pack %q (want %s, or none)", p, validPackNames())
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
			return nil, fmt.Errorf("forge: empty %s name in %q", singular, trimmed)
		}
		if token == "none" {
			return nil, fmt.Errorf(`forge: "none" cannot be combined with other %s`, plural)
		}
		val := T(token)
		if !isValid(val) {
			return nil, fmt.Errorf("forge: unknown %s %q (want %s)", singular, raw, validHint)
		}
		if !seen[val] {
			seen[val] = true
			out = append(out, val)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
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
	parsed, err := ParseAddons(rest[:end])
	if err != nil {
		return nil
	}
	return parsed
}

// RulesContent returns the embedded authoritative Eventsalsa rules markdown document.
func RulesContent() (string, error) {
	data, err := assetsFS.ReadFile("assets/rules/eventsalsa.md")
	if err != nil {
		return "", fmt.Errorf("forge: read embedded rules: %w", err)
	}
	return string(data), nil
}

// Skills returns all embedded core Eventsalsa agent skills sorted by skill name.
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

// Addons returns all embedded optional Eventsalsa add-on context packs sorted by add-on ID.
func Addons() ([]AddonPack, error) {
	entries, err := fs.ReadDir(assetsFS, "assets/addons")
	if err != nil {
		return nil, fmt.Errorf("forge: list embedded add-ons: %w", err)
	}
	packs := make([]AddonPack, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, rErr := assetsFS.ReadFile("assets/addons/" + ent.Name() + "/SKILL.md")
		if rErr != nil {
			return nil, fmt.Errorf("forge: read add-on %s: %w", ent.Name(), rErr)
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
	for _, t := range targets {
		planTargetFiles(root, t, rules, skills, allPacks, selectedPacks, activeAddons, &plan)
	}
	return executeInstallPlan(&plan, opts.DryRun)
}

func resolveTargets(targets []Target) ([]Target, error) {
	if len(targets) == 0 {
		return AllTargets(), nil
	}
	for _, t := range targets {
		if !isValidTarget(t) {
			return nil, fmt.Errorf("forge: unsupported target %q", t)
		}
	}
	return targets, nil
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
			return nil, nil, fmt.Errorf("forge: unsupported add-on %q", a)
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

type installPlan struct {
	writes   map[string]string
	removals map[string]bool
}

func newInstallPlan() installPlan {
	return installPlan{
		writes:   make(map[string]string),
		removals: make(map[string]bool),
	}
}

func executeInstallPlan(plan *installPlan, dryRun bool) ([]FileAction, error) {
	writePaths := sortedMapKeys(plan.writes)
	removePaths := sortedBoolKeys(plan.removals)

	actions := make([]FileAction, 0, len(writePaths)+len(removePaths))
	for _, p := range writePaths {
		act, applyErr := applyManagedFile(p, plan.writes[p], dryRun)
		if applyErr != nil {
			return nil, applyErr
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
	return actions, nil
}

func planTargetFiles(
	root string,
	target Target,
	rules string,
	skills []Skill,
	allPacks []AddonPack,
	selectedPacks []AddonPack,
	activeAddons map[Addon]bool,
	plan *installPlan,
) {
	switch target {
	case TargetAgentsMD:
		p := filepath.Join(root, "AGENTS.md")
		plan.writes[p] = renderBlockFile(p, renderCombinedBlock(rules, skills, selectedPacks))
	case TargetZed:
		p := filepath.Join(root, ".rules")
		plan.writes[p] = renderBlockFile(p, renderCombinedBlock(rules, skills, selectedPacks))
	case TargetClaude:
		p := filepath.Join(root, "CLAUDE.md")
		plan.writes[p] = renderBlockFile(p, renderCombinedBlock(rules, skills, selectedPacks))
		planSkillDirectory(filepath.Join(root, ".claude", "skills"), skills, allPacks, activeAddons, plan)
	case TargetAntigravity:
		rp := filepath.Join(root, ".agents", "rules", "eventsalsa.md")
		plan.writes[rp] = managedHeader + "\n\n" + renderRulesDocument(rules, selectedPacks) + "\n"
		planSkillDirectory(filepath.Join(root, ".agents", "skills"), skills, allPacks, activeAddons, plan)
	case TargetCursor:
		cp := filepath.Join(root, ".cursor", "rules", "eventsalsa.mdc")
		plan.writes[cp] = cursorBanner + managedHeader + "\n\n" + renderRulesDocument(rules, selectedPacks) + "\n"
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

func renderRulesDocument(rules string, selectedPacks []AddonPack) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rules))
	if len(selectedPacks) == 0 {
		return b.String()
	}
	appendAddonsMarker(&b, selectedPacks)
	b.WriteString("\n\n## Active Eventsalsa Stack Skills\n\n")
	for i := range selectedPacks {
		fmt.Fprintf(&b, "- **`%s`**: %s\n", selectedPacks[i].Name, selectedPacks[i].Summary)
	}
	return b.String()
}

func renderCombinedBlock(rules string, skills []Skill, selectedPacks []AddonPack) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(rules))
	appendAddonsMarker(&b, selectedPacks)
	b.WriteString("\n\n## Active Eventsalsa Skills\n\n")
	b.WriteString(
		"Full skill guides live in `.agents/skills/<name>/SKILL.md` or `.claude/skills/<name>/SKILL.md` when present:\n\n",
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

func removeManagedSkillFile(path string, dryRun bool) (*FileAction, error) {
	clean := filepath.Clean(path)
	// #nosec G304 -- caller project directory file path
	//nolint:gosec // G304: caller project directory file path
	existing, err := os.ReadFile(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("forge: read %s: %w", clean, err)
	}
	if !strings.Contains(string(existing), managedHeader) {
		return nil, nil
	}
	if !dryRun {
		// #nosec G304,G703 -- caller project directory managed file cleanup
		//nolint:gosec // G304,G703: caller project directory managed file cleanup
		if rmErr := os.Remove(clean); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return nil, fmt.Errorf("forge: remove %s: %w", clean, rmErr)
		}
		_ = os.Remove(filepath.Dir(clean))
	}
	return &FileAction{Path: clean, Status: "removed"}, nil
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

func isValidTarget(t Target) bool {
	switch t {
	case TargetAgentsMD, TargetAntigravity, TargetClaude, TargetCursor, TargetZed:
		return true
	default:
		return false
	}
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
