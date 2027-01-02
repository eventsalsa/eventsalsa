package kit

import (
	"embed"
	"fmt"
	"sort"
	"strings"

	"eventsalsa.dev/kit/bundle"
)

//go:embed workflow/configure.md workflow/sdd.md workflow/oracle.md
var canonicalWorkflowFS embed.FS

type canonicalWorkflowSpec struct {
	skillName string
	assetPath string
	stages    []canonicalStageSlot
}

type canonicalStageSlot struct {
	stage        bundle.WorkflowStage
	placeholder  string
	sectionTitle string // optional outer heading emitted only when >= 1 hook exists
	entryHeading string // heading prefix for Style:/Add-on: entries (e.g. "### " or "#### ")
}

var canonicalWorkflowSpecs = []canonicalWorkflowSpec{
	{
		skillName: "eventsalsa-configure",
		assetPath: "workflow/configure.md",
		stages: []canonicalStageSlot{
			{
				stage:        bundle.WorkflowConfigure,
				placeholder:  "<!-- HOOK:configure -->",
				sectionTitle: "## Active Style & Add-On Configuration Hooks",
				entryHeading: "### ",
			},
		},
	},
	{
		skillName: "eventsalsa-sdd",
		assetPath: "workflow/sdd.md",
		stages: []canonicalStageSlot{
			{
				stage:        bundle.WorkflowGate1,
				placeholder:  "<!-- HOOK:gate1 -->",
				entryHeading: "#### ",
			},
			{
				stage:        bundle.WorkflowGate2,
				placeholder:  "<!-- HOOK:gate2 -->",
				entryHeading: "#### ",
			},
		},
	},
	{
		skillName: "eventsalsa-oracle",
		assetPath: "workflow/oracle.md",
		stages: []canonicalStageSlot{
			{
				stage:        bundle.WorkflowGate3Probe,
				placeholder:  "<!-- HOOK:gate3-probe -->",
				entryHeading: "### ",
			},
			{
				stage:        bundle.WorkflowGate3Audit,
				placeholder:  "<!-- HOOK:gate3-audit -->",
				entryHeading: "### ",
			},
		},
	},
}

func compileCanonicalWorkflowSkills(style *Bundle, addons []Bundle) ([]Skill, error) {
	sortedAddons := make([]Bundle, len(addons))
	copy(sortedAddons, addons)
	sort.Slice(sortedAddons, func(i, j int) bool {
		return sortedAddons[i].Name < sortedAddons[j].Name
	})

	out := make([]Skill, 0, len(canonicalWorkflowSpecs))
	for _, spec := range canonicalWorkflowSpecs {
		raw, err := canonicalWorkflowFS.ReadFile(spec.assetPath)
		if err != nil {
			return nil, fmt.Errorf("kit: read embedded workflow shell %s: %w", spec.assetPath, err)
		}
		tmpl := strings.ReplaceAll(string(raw), "\r\n", "\n")

		// Build all stage replacements in a single pass with strings.NewReplacer so
		// placeholder strings appearing literally inside hook bodies are never expanded.
		oldNew := make([]string, 0, len(spec.stages)*2)
		for _, slot := range spec.stages {
			rendered := renderStageHookBlock(slot, style, sortedAddons)
			oldNew = append(oldNew, slot.placeholder, rendered)
		}
		compiled := strings.NewReplacer(oldNew...).Replace(tmpl)
		compiled = normalizeCompiledMarkdown(compiled)
		compiled = stampManagedHeader(compiled)

		out = append(out, Skill{
			Name:        spec.skillName,
			Description: extractFrontmatterField(compiled, "description"),
			Summary:     extractFrontmatterField(compiled, "summary"),
			Content:     compiled,
		})
	}
	return out, nil
}

func renderStageHookBlock(slot canonicalStageSlot, style *Bundle, sortedAddons []Bundle) string {
	var sections []string
	if body := normalizeHookBody(style.Workflow[slot.stage]); body != "" {
		sections = append(sections, slot.entryHeading+"Style: "+style.Name+"\n\n"+body)
	}
	for i := range sortedAddons {
		if body := normalizeHookBody(sortedAddons[i].Workflow[slot.stage]); body != "" {
			sections = append(sections, slot.entryHeading+"Add-on: "+sortedAddons[i].Name+"\n\n"+body)
		}
	}
	if len(sections) == 0 {
		return ""
	}
	var b strings.Builder
	if slot.sectionTitle != "" {
		b.WriteString(slot.sectionTitle)
		b.WriteString("\n\n")
	}
	b.WriteString(strings.Join(sections, "\n\n"))
	return b.String()
}

func normalizeHookBody(raw string) string {
	if raw == "" {
		return ""
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return strings.TrimSpace(normalized)
}

func normalizeCompiledMarkdown(md string) string {
	normalized := strings.ReplaceAll(md, "\r\n", "\n")
	// Collapse 3+ consecutive newlines produced when an optional placeholder renders empty,
	// without mutating literal content inside single/double blank-line blocks.
	for strings.Contains(normalized, "\n\n\n") {
		normalized = strings.ReplaceAll(normalized, "\n\n\n", "\n\n")
	}
	return strings.TrimRight(normalized, "\n") + "\n"
}

// stampManagedHeader places managedHeader immediately after YAML frontmatter
// (or at the top of content without frontmatter), ignoring mentions of the marker in body prose.
func stampManagedHeader(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if strings.HasPrefix(normalized, "---\n") {
		if restIdx := strings.Index(normalized[4:], "\n---"); restIdx >= 0 {
			split := 4 + restIdx + len("\n---")
			head := normalized[:split]
			tail := strings.TrimLeft(normalized[split:], "\n")
			if strings.HasPrefix(tail, managedHeader+"\n") || tail == managedHeader {
				return normalized
			}
			return head + "\n" + managedHeader + "\n\n" + tail
		}
	}
	if strings.HasPrefix(normalized, managedHeader+"\n") || normalized == managedHeader {
		return normalized
	}
	return managedHeader + "\n\n" + normalized
}
