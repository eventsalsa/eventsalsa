package lsp

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"eventsalsa.dev/choreo/spec"
)

const (
	symbolKindNamespace = 3
	symbolKindClass     = 5
	symbolKindMethod    = 6
	symbolKindEvent     = 24
	symbolKindStruct    = 23
	symbolKindInterface = 11
	symbolKindModule    = 2
)

type symbolEntry struct {
	key   string
	name  string
	kind  string
	hover string
	defs  []spec.Span
	refs  []spec.Span
}

type symbolIndex struct {
	byKey map[string]*symbolEntry
	order []*symbolEntry
}

func buildSymbolIndex(ws *spec.Workspace) *symbolIndex {
	idx := &symbolIndex{
		byKey: make(map[string]*symbolEntry),
	}
	if ws == nil {
		return idx
	}

	for _, act := range ws.Actors {
		idx.addDef("actor:"+act.Name, "actor", act.Name, formatActorHover(act, ws), act.NameSpan)
	}
	for _, name := range sortedContextKeys(ws) {
		mc := ws.Contexts[name]
		idx.indexContext(mc)
	}
	for _, sc := range ws.Scenarios {
		idx.indexScenario(sc)
	}
	return idx
}

func (idx *symbolIndex) ensure(key, kind, name, hover string) *symbolEntry {
	if ent, exists := idx.byKey[key]; exists {
		if hover != "" && ent.hover == "" {
			ent.hover = hover
		}
		return ent
	}
	ent := &symbolEntry{
		key:   key,
		kind:  kind,
		name:  name,
		hover: hover,
	}
	idx.byKey[key] = ent
	idx.order = append(idx.order, ent)
	return ent
}

func (idx *symbolIndex) addDef(key, kind, name, hover string, sp spec.Span) {
	ent := idx.ensure(key, kind, name, hover)
	if hover != "" {
		ent.hover = hover
	}
	if isValidSpan(sp) {
		ent.defs = append(ent.defs, sp)
	}
}

func (idx *symbolIndex) addRef(key string, sp spec.Span) {
	if !isValidSpan(sp) {
		return
	}
	if ent, exists := idx.byKey[key]; exists {
		ent.refs = append(ent.refs, sp)
	}
}

func (idx *symbolIndex) indexContext(mc *spec.MergedContext) {
	bc := mc.Name
	ctxHover := fmt.Sprintf("**context** %#q", bc)
	for _, sp := range mc.NameSpans {
		idx.addDef("ctx:"+bc, "context", bc, ctxHover, sp)
	}
	for _, agg := range mc.Aggregates {
		idx.addDef("agg:"+bc+"."+agg.Name, "aggregate", agg.Name, formatAggregateHover(bc, agg), agg.NameSpan)
	}
	for _, pr := range mc.Projections {
		idx.addDef("proj:"+bc+"."+pr.Name, "projection", pr.Name, formatProjectionHover(bc, pr), pr.NameSpan)
	}
	for _, ct := range mc.Contracts {
		idx.addDef("contract:"+ct.ID, "contract", ct.ID, formatContractHover(bc, ct), ct.NameSpan)
	}
	for _, ev := range mc.Events {
		idx.addDef("event:"+bc+"."+ev.Name, "event", ev.Name, formatEventHover(bc, ev), ev.NameSpan)
	}
	for _, cmd := range mc.Commands {
		idx.addDef("cmd:"+bc+"."+cmd.Name, "command", cmd.Name, formatCommandHover(bc, cmd), cmd.NameSpan)
	}
	for _, pol := range mc.Policies {
		idx.addDef("policy:"+bc+"."+pol.Name, "policy", pol.Name, formatPolicyHover(bc, pol), pol.NameSpan)
	}
	for _, r := range mc.Reactors {
		idx.addDef("reactor:"+bc+"."+r.Name, "reactor", r.Name, formatReactorHover(bc, r), r.NameSpan)
	}

	idx.indexContextReferences(mc)
}

func (idx *symbolIndex) indexContextReferences(mc *spec.MergedContext) {
	bc := mc.Name
	for _, pr := range mc.Projections {
		for _, evRef := range pr.On {
			idx.addRef("event:"+bc+"."+evRef.Name, evRef.Span)
		}
	}
	for _, ev := range mc.Events {
		if ev.Aggregate.Name != "" {
			idx.addRef("agg:"+bc+"."+ev.Aggregate.Name, ev.Aggregate.Span)
		}
	}
	for _, cmd := range mc.Commands {
		if cmd.Aggregate.Name != "" {
			idx.addRef("agg:"+bc+"."+cmd.Aggregate.Name, cmd.Aggregate.Span)
		}
		for _, act := range cmd.Actors {
			idx.addRef("actor:"+act.Name, act.Span)
		}
		for _, em := range cmd.Emits {
			idx.addRef("event:"+bc+"."+em.Name, em.Span)
		}
	}
	for _, rx := range mc.Reactions {
		idx.addRef("event:"+bc+"."+rx.Event.Name, rx.Event.Span)
		for _, pr := range rx.Projects {
			idx.addRef("proj:"+bc+"."+pr.Name, pr.Span)
		}
		for i := range rx.Publishes {
			idx.addRef("contract:"+rx.Publishes[i].Contract.ID, rx.Publishes[i].Contract.Span)
		}
		for _, trig := range rx.Triggers {
			idx.addRef("policy:"+bc+"."+trig.Name, trig.Span)
		}
	}
	idx.indexReactorAndPolicyReferences(bc, mc)
}

func (idx *symbolIndex) indexReactorAndPolicyReferences(bc string, mc *spec.MergedContext) {
	for _, r := range mc.Reactors {
		for ri := range r.Rules {
			rule := &r.Rules[ri]
			idx.addRef("event:"+bc+"."+rule.Event.Name, rule.Event.Span)
			for _, pr := range rule.Projects {
				idx.addRef("proj:"+bc+"."+pr.Name, pr.Span)
			}
			for pi := range rule.Publishes {
				idx.addRef("contract:"+rule.Publishes[pi].Contract.ID, rule.Publishes[pi].Contract.Span)
			}
			for _, trig := range rule.Triggers {
				idx.addRef("policy:"+bc+"."+trig.Name, trig.Span)
			}
			for _, d := range rule.Dispatches {
				idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
			}
		}
	}
	for _, pol := range mc.Policies {
		for _, d := range pol.Dispatches {
			idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
		}
		for i := range pol.ContractRules {
			cr := &pol.ContractRules[i]
			idx.addRef("contract:"+cr.Contract.ID, cr.Contract.Span)
			for _, d := range cr.Dispatches {
				idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
			}
		}
	}
}

func (idx *symbolIndex) indexScenario(sc *spec.ScenarioDecl) {
	hover := fmt.Sprintf("**scenario** %q (%d flow(s))", sc.FlowKey, len(sc.Flows))
	idx.addDef("scenario:"+sc.FlowKey, "scenario", sc.FlowKey, hover, sc.NameSpan)
	for _, fl := range sc.Flows {
		if fl.Actor.Name != "" {
			idx.addRef("actor:"+fl.Actor.Name, fl.Actor.Span)
		}
		idx.addRef("cmd:"+fl.Command.Context+"."+fl.Command.Name, fl.Command.Span)
		for i := range fl.Reaches {
			ev := &fl.Reaches[i]
			idx.addRef("event:"+ev.Context+"."+ev.Name, ev.Span)
		}
		for _, pub := range fl.Publishes {
			idx.addRef("contract:"+pub.ID, pub.Span)
		}
	}
}

func (idx *symbolIndex) lookupAt(filePath string, line, col int) *symbolEntry {
	target := normalizeLSPPath(filePath)
	var best *symbolEntry
	bestWidth := 1 << 30

	consider := func(ent *symbolEntry, sp spec.Span) {
		if normalizeLSPPath(sp.File) != target || !sp.Contains(line, col) {
			return
		}
		width := spanWidth(sp)
		if best == nil || width < bestWidth {
			best = ent
			bestWidth = width
		}
	}

	for _, ent := range idx.order {
		for _, sp := range ent.defs {
			consider(ent, sp)
		}
		for _, sp := range ent.refs {
			consider(ent, sp)
		}
	}
	return best
}

func spanWidth(sp spec.Span) int {
	if sp.Start.Line != sp.End.Line {
		return (sp.End.Line-sp.Start.Line)*10000 + sp.End.Column
	}
	return max(sp.End.Column-sp.Start.Column, 0)
}

func isValidSpan(sp spec.Span) bool {
	return sp.Start.Line > 0 && sp.Start.Column > 0
}

func docSymbolsForFile(f *spec.File, src []byte) []DocumentSymbol {
	if f == nil {
		return nil
	}
	out := make([]DocumentSymbol, 0, len(f.Actors)+len(f.Contexts)+len(f.Scenarios))
	for _, act := range f.Actors {
		out = append(out, DocumentSymbol{
			Name:           act.Name,
			Detail:         "actor",
			Kind:           symbolKindClass,
			Range:          SpanToRange(src, act.Span),
			SelectionRange: SpanToRange(src, act.NameSpan),
		})
	}
	for _, ctx := range f.Contexts {
		sym := DocumentSymbol{
			Name:           ctx.Name,
			Detail:         "context",
			Kind:           symbolKindNamespace,
			Range:          SpanToRange(src, ctx.Span),
			SelectionRange: SpanToRange(src, ctx.NameSpan),
			Children:       contextChildrenSymbols(ctx, src),
		}
		out = append(out, sym)
	}
	for _, sc := range f.Scenarios {
		children := make([]DocumentSymbol, 0, len(sc.Flows))
		for _, fl := range sc.Flows {
			r := SpanToRange(src, fl.Span)
			children = append(children, DocumentSymbol{
				Name:           fl.Command.Context + "." + fl.Command.Name,
				Detail:         string(fl.Outcome),
				Kind:           symbolKindMethod,
				Range:          r,
				SelectionRange: SpanToRange(src, fl.Command.Span),
			})
		}
		out = append(out, DocumentSymbol{
			Name:           sc.FlowKey,
			Detail:         "scenario",
			Kind:           symbolKindModule,
			Range:          SpanToRange(src, sc.Span),
			SelectionRange: SpanToRange(src, sc.NameSpan),
			Children:       children,
		})
	}
	return out
}

func contextChildrenSymbols(ctx *spec.ContextDecl, src []byte) []DocumentSymbol {
	total := len(ctx.Aggregates) + len(ctx.Projections) + len(ctx.Contracts) +
		len(ctx.Events) + len(ctx.Commands) + len(ctx.Reactors) + len(ctx.Policies)
	children := make([]DocumentSymbol, 0, total)
	for _, agg := range ctx.Aggregates {
		children = append(children, DocumentSymbol{
			Name:           agg.Name,
			Detail:         "aggregate",
			Kind:           symbolKindClass,
			Range:          SpanToRange(src, agg.Span),
			SelectionRange: SpanToRange(src, agg.NameSpan),
		})
	}
	for _, pr := range ctx.Projections {
		children = append(children, DocumentSymbol{
			Name:           pr.Name,
			Detail:         "projection (" + pr.Delivery + ")",
			Kind:           symbolKindStruct,
			Range:          SpanToRange(src, pr.Span),
			SelectionRange: SpanToRange(src, pr.NameSpan),
		})
	}
	for _, ct := range ctx.Contracts {
		children = append(children, DocumentSymbol{
			Name:           ct.ID,
			Detail:         "contract",
			Kind:           symbolKindInterface,
			Range:          SpanToRange(src, ct.Span),
			SelectionRange: SpanToRange(src, ct.NameSpan),
		})
	}
	for _, ev := range ctx.Events {
		children = append(children, DocumentSymbol{
			Name:           fmt.Sprintf("%s v%d", ev.Name, ev.Version),
			Detail:         "event",
			Kind:           symbolKindEvent,
			Range:          SpanToRange(src, ev.Span),
			SelectionRange: SpanToRange(src, ev.NameSpan),
		})
	}
	for _, cmd := range ctx.Commands {
		detail := "command"
		if cmd.Public {
			detail = "public command"
		}
		children = append(children, DocumentSymbol{
			Name:           cmd.Name,
			Detail:         detail,
			Kind:           symbolKindMethod,
			Range:          SpanToRange(src, cmd.Span),
			SelectionRange: SpanToRange(src, cmd.NameSpan),
		})
	}
	for _, pol := range ctx.Policies {
		children = append(children, DocumentSymbol{
			Name:           pol.Name,
			Detail:         "policy",
			Kind:           symbolKindInterface,
			Range:          SpanToRange(src, pol.Span),
			SelectionRange: SpanToRange(src, pol.NameSpan),
		})
	}
	for _, r := range ctx.Reactors {
		children = append(children, DocumentSymbol{
			Name:           r.Name,
			Detail:         "reactor",
			Kind:           symbolKindInterface,
			Range:          SpanToRange(src, r.Span),
			SelectionRange: SpanToRange(src, r.NameSpan),
		})
	}
	return children
}

func formatAggregateHover(bc string, agg *spec.AggregateDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**aggregate** `%s.%s`", bc, agg.Name)
	if agg.SnapshotEvery > 0 {
		fmt.Fprintf(&b, "\n- Snapshot: every %d events", agg.SnapshotEvery)
	}
	if agg.Partition != "" {
		fmt.Fprintf(&b, "\n- Partition: `%s`", agg.Partition)
	}
	if agg.CryptoShredField != "" {
		fmt.Fprintf(&b, "\n- Crypto-shred subject: `%s`", agg.CryptoShredField)
	}
	return b.String()
}

func formatProjectionHover(bc string, pr *spec.ProjectionDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b,
		"**projection** %#q\n- Table: %#q\n- Delivery: %#q (%s)",
		bc+"."+pr.Name, pr.Table, pr.Delivery, pr.Operation,
	)
	if len(pr.On) > 0 {
		events := make([]string, len(pr.On))
		for i, ev := range pr.On {
			events[i] = ev.Name
		}
		fmt.Fprintf(&b, "\n- Events: %s", strings.Join(events, ", "))
	}
	return b.String()
}

func formatReactorHover(bc string, r *spec.ReactorDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**reactor** %#q", bc+"."+r.Name)
	if len(r.Rules) > 0 {
		events := make([]string, len(r.Rules))
		for i := range r.Rules {
			events[i] = r.Rules[i].Event.Name
		}
		fmt.Fprintf(&b, "\n- Reacts on: %s", strings.Join(events, ", "))
	}
	return b.String()
}

func formatContractHover(bc string, ct *spec.ContractDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**contract** `%s` (owner: `%s`)", ct.ID, bc)
	if ct.DisplayName != "" {
		fmt.Fprintf(&b, "\n- Name: %s", ct.DisplayName)
	}
	if ct.Deprecated {
		b.WriteString("\n- Status: **deprecated**")
	}
	appendFieldsHover(&b, ct.Fields)
	return b.String()
}

func formatEventHover(bc string, ev *spec.EventDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**event** `%s.%s` (`v%d`", bc, ev.Name, ev.Version)
	if ev.Frozen {
		b.WriteString(", frozen")
	}
	b.WriteByte(')')
	if ev.UpcastsVersion > 0 {
		fmt.Fprintf(&b, "\n- Upcasts: `v%d`", ev.UpcastsVersion)
	}
	if ev.Aggregate.Name != "" {
		fmt.Fprintf(&b, "\n- Aggregate: `%s`", ev.Aggregate.Name)
	}
	appendFieldsHover(&b, ev.Fields)
	return b.String()
}

func appendFieldsHover(b *strings.Builder, fields []spec.FieldDecl) {
	if len(fields) == 0 {
		return
	}
	fmt.Fprintf(b, "\n- Fields: %d", len(fields))
	for i := range fields {
		f := &fields[i]
		fmt.Fprintf(b, "\n  - `%s: %s`", f.Name, f.Type)
		var traits []string
		if f.PII {
			traits = append(traits, "@pii")
		}
		if f.BlindIndex {
			traits = append(traits, "@blind_index")
		}
		if f.Optional {
			traits = append(traits, "@optional")
		}
		if f.Nullable {
			traits = append(traits, "@nullable")
		}
		if len(traits) > 0 {
			fmt.Fprintf(b, " (%s)", strings.Join(traits, " "))
		}
	}
}

func formatCommandHover(bc string, cmd *spec.CommandDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**command** `%s.%s`", bc, cmd.Name)
	if cmd.Public {
		b.WriteString(" (`public`)")
	}
	if len(cmd.Actors) > 0 {
		actors := make([]string, len(cmd.Actors))
		for i, a := range cmd.Actors {
			actors[i] = a.Name
		}
		fmt.Fprintf(&b, "\n- Actors: %s", strings.Join(actors, ", "))
	}
	if cmd.Aggregate.Name != "" {
		fmt.Fprintf(&b, "\n- Aggregate: `%s`", cmd.Aggregate.Name)
	}
	if len(cmd.Rejects) > 0 {
		fmt.Fprintf(&b, "\n- Rejects: %s", strings.Join(cmd.Rejects, ", "))
	}
	if len(cmd.Emits) > 0 {
		emits := make([]string, len(cmd.Emits))
		for i, e := range cmd.Emits {
			emits[i] = e.Name
		}
		fmt.Fprintf(&b, "\n- Emits: %s", strings.Join(emits, ", "))
	}
	return b.String()
}

func formatActorHover(act *spec.ActorDecl, ws *spec.Workspace) string {
	var usedBy []string
	if ws != nil {
		for _, bc := range sortedContextKeys(ws) {
			for _, cmd := range ws.Contexts[bc].Commands {
				for _, a := range cmd.Actors {
					if a.Name == act.Name {
						usedBy = append(usedBy, bc+"."+cmd.Name)
						break
					}
				}
			}
		}
	}
	if len(usedBy) == 0 {
		return fmt.Sprintf("**actor** %#q", act.Name)
	}
	return fmt.Sprintf("**actor** %#q\n- Initiates: %s", act.Name, strings.Join(usedBy, ", "))
}

func formatPolicyHover(bc string, pol *spec.PolicyDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**policy** `%s.%s`", bc, pol.Name)
	if len(pol.ContractRules) > 0 {
		contracts := make([]string, len(pol.ContractRules))
		for i := range pol.ContractRules {
			contracts[i] = pol.ContractRules[i].Contract.ID
		}
		fmt.Fprintf(&b, "\n- Subscribes: %s", strings.Join(contracts, ", "))
	}
	return b.String()
}

func sortedContextKeys(ws *spec.Workspace) []string {
	keys := make([]string, 0, len(ws.Contexts))
	for k := range ws.Contexts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func normalizeLSPPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}
