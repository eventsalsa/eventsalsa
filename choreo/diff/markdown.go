package diff

import (
	"fmt"
	"strings"
)

// RenderMarkdown formats d as a GitHub Pull Request comment summarizing touched workflows,
// added/removed/changed contracts and mappings, and a compact Mermaid graph preview.
func RenderMarkdown(d *ChoreographyDiff) string {
	if d == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Choreography Diff Summary\n\n")
	if d.BaseRef != "" || d.HeadRef != "" {
		fmt.Fprintf(
			&sb,
			"**Comparison:** `%s` -> `%s`\n\n",
			escapeMarkdownInline(emptyFallback(d.BaseRef, "base")),
			escapeMarkdownInline(emptyFallback(d.HeadRef, "head")),
		)
	}

	fmt.Fprintf(
		&sb,
		"- **Nodes:** +%d added / -%d removed / ~%d changed / %d unchanged\n"+
			"- **Edges:** +%d added / -%d removed\n"+
			"- **Contracts:** %d changed (%d removed)\n"+
			"- **Touched flows:** %d of %d\n\n",
		d.Summary.AddedNodes,
		d.Summary.RemovedNodes,
		d.Summary.ChangedNodes,
		d.Summary.UnchangedNodes,
		d.Summary.AddedEdges,
		d.Summary.RemovedEdges,
		d.Summary.ChangedContracts,
		d.Summary.RemovedContracts,
		d.Summary.TouchedFlows,
		len(d.Flows),
	)

	writeTouchedFlowsSection(&sb, d)
	writeContractChangesSection(&sb, d)
	writeMermaidPreview(&sb, d)

	return sb.String()
}

func writeTouchedFlowsSection(sb *strings.Builder, d *ChoreographyDiff) {
	sb.WriteString("### Touched Flows\n\n")
	sb.WriteString("| Flow | Context | Status | Outcome | + / - / ~ |\n")
	sb.WriteString("| :--- | :--- | :--- | :--- | :--- |\n")
	written := 0
	for i := range d.Flows {
		f := &d.Flows[i]
		if f.Status == StatusUnchanged {
			continue
		}
		written++
		label := f.Name
		if f.FlowKey != "" {
			label = fmt.Sprintf("%s (%s)", f.Name, f.FlowKey)
		}
		fmt.Fprintf(
			sb,
			"| `%s` | `%s` | **%s** | `%s` | +%d / -%d / ~%d |\n",
			escapeMarkdownCell(label),
			escapeMarkdownCell(f.BC),
			escapeMarkdownCell(string(f.Status)),
			escapeMarkdownCell(string(f.Outcome)),
			f.Added,
			f.Removed,
			f.Changed,
		)
	}
	if written == 0 {
		sb.WriteString("| *(none)* | - | unchanged | - | +0 / -0 / ~0 |\n")
	}
	sb.WriteByte('\n')
}

type contractBulletEntry struct {
	flows map[string]struct{}
	line  string
	count int
}

func writeContractChangesSection(sb *strings.Builder, d *ChoreographyDiff) {
	var entries []*contractBulletEntry
	byKey := make(map[string]*contractBulletEntry)

	for i := range d.Nodes {
		n := &d.Nodes[i]
		line, ok := formatContractChangeBullet(n)
		if !ok {
			continue
		}
		entry, exists := byKey[line]
		if !exists {
			entry = &contractBulletEntry{line: line}
			byKey[line] = entry
			entries = append(entries, entry)
		}
		entry.count++
		if flowID := emptyFallback(n.FlowKey, n.TraceID); flowID != "" {
			if entry.flows == nil {
				entry.flows = make(map[string]struct{})
			}
			entry.flows[flowID] = struct{}{}
		}
	}
	if len(entries) == 0 {
		return
	}
	sb.WriteString("### Contract & Node Changes\n\n")
	for _, e := range entries {
		sb.WriteString(e.line)
		switch {
		case len(e.flows) > 1:
			fmt.Fprintf(sb, " (%d flows)", len(e.flows))
		case e.count > 1:
			fmt.Fprintf(sb, " (%d occurrences)", e.count)
		}
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')
}

func formatContractChangeBullet(n *DiffNode) (string, bool) {
	if n.Status == StatusUnchanged {
		return "", false
	}
	if !isContractNode(&n.Node) && n.Status != StatusChanged {
		return "", false
	}
	kind := escapeMarkdownInline(string(n.Kind))
	switch n.Status {
	case StatusAdded:
		target := emptyFallback(n.Contract, emptyFallback(n.External, n.Mapping))
		return fmt.Sprintf(
			"- **Added** %s %s %s (%s)",
			formatContractCode(n.BC),
			kind,
			formatContractCode(n.Name),
			formatContractCode(target),
		), true
	case StatusRemoved:
		target := emptyFallback(n.Contract, emptyFallback(n.External, n.Mapping))
		return fmt.Sprintf(
			"- **Removed** %s %s %s (%s)",
			formatContractCode(n.BC),
			kind,
			formatContractCode(n.Name),
			formatContractCode(target),
		), true
	case StatusChanged:
		fieldDiffs := make([]string, 0, len(n.ChangedFields))
		for _, c := range n.ChangedFields {
			fieldDiffs = append(fieldDiffs, fmt.Sprintf(
				"%s: %s -> %s",
				formatContractCode(c.Field),
				formatContractCode(c.Before),
				formatContractCode(c.After),
			))
		}
		return fmt.Sprintf(
			"- **Changed** %s %s %s: %s",
			formatContractCode(n.BC),
			kind,
			formatContractCode(n.Name),
			strings.Join(fieldDiffs, ", "),
		), true
	case StatusUnchanged:
		return "", false
	default:
		return "", false
	}
}

func writeMermaidPreview(sb *strings.Builder, d *ChoreographyDiff) {
	edges, nodeMap := collectTouchedMermaidEdges(d)
	if len(edges) == 0 {
		return
	}

	sb.WriteString("### Diff Graph Preview\n\n```mermaid\nflowchart LR\n")
	alias := make(map[string]string)
	for _, e := range edges {
		fromID := ensureMermaidAlias(sb, alias, nodeMap, e.From)
		toID := ensureMermaidAlias(sb, alias, nodeMap, e.To)
		fmt.Fprintf(sb, "    %s %s %s\n", fromID, mermaidArrow(e.Status), toID)
	}
	sb.WriteString("```\n")
}

func collectTouchedMermaidEdges(d *ChoreographyDiff) (edges []DiffEdge, nodeMap map[string]DiffNode) {
	changedSet := make(map[string]bool)
	nodeMap = make(map[string]DiffNode, len(d.Nodes))
	for i := range d.Nodes {
		nodeMap[d.Nodes[i].ID] = d.Nodes[i]
		if d.Nodes[i].Status != StatusUnchanged {
			changedSet[d.Nodes[i].ID] = true
		}
	}

	for i := range d.Edges {
		e := d.Edges[i]
		if e.Status != StatusUnchanged || changedSet[e.From] || changedSet[e.To] {
			edges = append(edges, e)
		}
	}
	if len(edges) > 25 {
		edges = edges[:25]
	}
	return edges, nodeMap
}

func ensureMermaidAlias(
	sb *strings.Builder,
	alias map[string]string,
	nodeMap map[string]DiffNode,
	id string,
) string {
	if a, ok := alias[id]; ok {
		return a
	}
	a := fmt.Sprintf("n%d", len(alias)+1)
	alias[id] = a
	if n, ok := nodeMap[id]; ok {
		fmt.Fprintf(sb, "    %s[\"%s: %s%s\"]\n", a, sanitizeMermaid(n.BC), sanitizeMermaid(n.Name), statusTag(n.Status))
	}
	return a
}

func statusTag(st Status) string {
	switch st {
	case StatusAdded:
		return " [+]"
	case StatusRemoved:
		return " [-]"
	case StatusChanged:
		return " [~]"
	case StatusUnchanged:
		return ""
	default:
		return ""
	}
}

func mermaidArrow(st Status) string {
	switch st {
	case StatusRemoved:
		return "-.->|removed|"
	case StatusAdded:
		return "==>|added|"
	case StatusChanged, StatusUnchanged:
		return "-->"
	default:
		return "-->"
	}
}

func sanitizeMermaid(s string) string {
	r := strings.NewReplacer(
		`"`, "'",
		"`", "'",
		`<`, "&lt;",
		`>`, "&gt;",
		"\r\n", " ",
		"\n", " ",
		"\r", " ",
	)
	return r.Replace(s)
}

func escapeMarkdownInline(s string) string {
	r := strings.NewReplacer(
		"\r\n", " ",
		"\n", " ",
		"\r", " ",
		"`", "'",
	)
	return r.Replace(s)
}

func escapeMarkdownCell(s string) string {
	return strings.ReplaceAll(escapeMarkdownInline(s), "|", `\|`)
}

func formatContractCode(s string) string {
	q := fmt.Sprintf("%#q", s)
	if strings.HasPrefix(q, `"`) {
		return strings.ReplaceAll(q, "`", "&#96;")
	}
	return q
}

func emptyFallback(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}
