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
	byKey       map[string]*symbolEntry
	extContexts map[string][]string
	order       []*symbolEntry
}

func buildSymbolIndex(ws *spec.Workspace) *symbolIndex {
	idx := &symbolIndex{
		byKey:       make(map[string]*symbolEntry),
		extContexts: make(map[string][]string),
	}
	if ws == nil {
		return idx
	}

	ctxKeys := sortedContextKeys(ws)
	for _, name := range ctxKeys {
		mc := ws.Contexts[name]
		idx.indexContextDefs(mc)
	}
	for _, name := range ctxKeys {
		idx.indexContextReferences(ws.Contexts[name])
	}
	for _, sc := range ws.Scenarios {
		idx.indexScenario(ws, sc)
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

func (idx *symbolIndex) indexContextDefs(mc *spec.MergedContext) {
	bc := mc.Name
	ctxHover := fmt.Sprintf("**context** %#q", bc)
	for _, sp := range mc.NameSpans {
		idx.addDef("ctx:"+bc, "context", bc, ctxHover, sp)
	}
	seenActors := make(map[string]bool)
	for _, act := range mc.Actors {
		seenActors[act.Name] = true
		idx.addDef("actor:"+bc+"."+act.Name, "actor", act.Name, formatActorHover(bc, act.Name, mc), act.NameSpan)
	}
	seenExts := make(map[string]bool)
	for _, ext := range mc.Externals {
		if !seenExts[ext.Name] {
			seenExts[ext.Name] = true
			idx.extContexts[ext.Name] = append(idx.extContexts[ext.Name], bc)
		}
		idx.addDef("external:"+bc+"."+ext.Name, "external", ext.Name, formatExternalHover(bc, ext.Name, mc), ext.NameSpan)
	}
	_ = seenActors
	for _, agg := range mc.Aggregates {
		idx.addDef("agg:"+bc+"."+agg.Name, "aggregate", agg.Name, formatAggregateHover(bc, agg), agg.NameSpan)
	}
	for _, pr := range mc.Projections {
		idx.addDef("proj:"+bc+"."+pr.Name, "projection", pr.Name, formatProjectionHover(bc, pr), pr.NameSpan)
	}
	for _, ct := range mc.Contracts {
		idx.addDef("contract:"+ct.ID, "contract", ct.ID, formatContractHover(bc, ct), ct.NameSpan)
		idx.indexFieldDefs("field:ct:"+ct.ID+":", "contract "+ct.ID, ct.Fields)
	}
	for _, ev := range mc.Events {
		idx.addDef("event:"+bc+"."+ev.Name, "event", ev.Name, formatEventHover(bc, ev), ev.NameSpan)
		idx.indexFieldDefs(
			fmt.Sprintf("field:ev:%s.%s@v%d:", bc, ev.Name, ev.Version),
			fmt.Sprintf("%s.%s v%d", bc, ev.Name, ev.Version),
			ev.Fields,
		)
	}
	for _, cmd := range mc.Commands {
		idx.addDef("cmd:"+bc+"."+cmd.Name, "command", cmd.Name, formatCommandHover(bc, cmd, mc), cmd.NameSpan)
	}
	for _, pol := range mc.Policies {
		idx.addDef("policy:"+bc+"."+pol.Name, "policy", pol.Name, formatPolicyHover(bc, pol), pol.NameSpan)
	}
}

func (idx *symbolIndex) indexFieldDefs(prefix, owner string, fields []spec.FieldDecl) {
	for i := range fields {
		f := &fields[i]
		idx.addDef(prefix+f.Name, "field", f.Name, formatFieldHover(owner, f), f.NameSpan)
	}
}

func (idx *symbolIndex) indexFieldEncryptRefs(prefix string, fields []spec.FieldDecl) {
	for i := range fields {
		f := &fields[i]
		if f.Encrypt != nil && f.Encrypt.ByField != "" {
			idx.addRef(prefix+f.Encrypt.ByField, f.Encrypt.ByFieldSpan)
		}
	}
}

func (idx *symbolIndex) indexContextReferences(mc *spec.MergedContext) {
	bc := mc.Name
	for _, pr := range mc.Projections {
		for _, evRef := range pr.On {
			idx.addRef("event:"+bc+"."+evRef.Name, evRef.Span)
		}
	}
	for _, ct := range mc.Contracts {
		idx.indexFieldEncryptRefs("field:ct:"+ct.ID+":", ct.Fields)
	}
	for _, ev := range mc.Events {
		if ev.Aggregate.Name != "" {
			idx.addRef("agg:"+bc+"."+ev.Aggregate.Name, ev.Aggregate.Span)
		}
		idx.indexFieldEncryptRefs(fmt.Sprintf("field:ev:%s.%s@v%d:", bc, ev.Name, ev.Version), ev.Fields)
	}
	idx.indexCommandReferences(bc, mc)
	idx.indexReactionReferences(bc, mc)
	idx.indexPolicyReferences(bc, mc)
}

func (idx *symbolIndex) indexCommandReferences(bc string, mc *spec.MergedContext) {
	for _, act := range mc.Actors {
		for _, d := range act.Dispatches {
			idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
		}
	}
	for _, ext := range mc.Externals {
		for i := range ext.Dispatches {
			idx.addRef("cmd:"+bc+"."+ext.Dispatches[i].Command.Name, ext.Dispatches[i].Command.Span)
		}
	}
	for _, cmd := range mc.Commands {
		if cmd.Aggregate.Name != "" {
			idx.addRef("agg:"+bc+"."+cmd.Aggregate.Name, cmd.Aggregate.Span)
		}
		for i := range cmd.SideEffects {
			idx.addRef("external:"+bc+"."+cmd.SideEffects[i].External.Name, cmd.SideEffects[i].External.Span)
		}
		for _, em := range cmd.Emits {
			idx.addRef("event:"+bc+"."+em.Name, em.Span)
		}
	}
}

func (idx *symbolIndex) indexReactionReferences(bc string, mc *spec.MergedContext) {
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
}

func (idx *symbolIndex) indexPolicyReferences(bc string, mc *spec.MergedContext) {
	for _, pol := range mc.Policies {
		for _, d := range pol.Dispatches {
			idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
		}
		for i := range pol.Calls {
			idx.addRef("external:"+bc+"."+pol.Calls[i].External.Name, pol.Calls[i].External.Span)
		}
		for i := range pol.EventRules {
			er := &pol.EventRules[i]
			idx.addRef("event:"+bc+"."+er.Event.Name, er.Event.Span)
			for _, d := range er.Dispatches {
				idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
			}
			for j := range er.Calls {
				idx.addRef("external:"+bc+"."+er.Calls[j].External.Name, er.Calls[j].External.Span)
			}
		}
		for i := range pol.ContractRules {
			cr := &pol.ContractRules[i]
			idx.addRef("contract:"+cr.Contract.ID, cr.Contract.Span)
			for _, d := range cr.Dispatches {
				idx.addRef("cmd:"+bc+"."+d.Name, d.Span)
			}
			for j := range cr.Calls {
				idx.addRef("external:"+bc+"."+cr.Calls[j].External.Name, cr.Calls[j].External.Span)
			}
		}
	}
}

func (idx *symbolIndex) indexScenario(ws *spec.Workspace, sc *spec.ScenarioDecl) {
	hover := fmt.Sprintf("**scenario** %q (%d step(s))", sc.FlowKey, len(sc.Steps))
	idx.addDef("scenario:"+sc.FlowKey, "scenario", sc.FlowKey, hover, sc.NameSpan)
	for _, st := range sc.Steps {
		if st.Actor.Name != "" {
			idx.addRef("actor:"+st.Context+"."+st.Actor.Name, st.Actor.Span)
		}
		if st.External.Name != "" {
			idx.addRef("external:"+st.Context+"."+st.External.Name, st.External.Span)
		}
		idx.addRef("cmd:"+st.Command.Context+"."+st.Command.Name, st.Command.Span)
		for _, ev := range st.Emits {
			idx.addRef("event:"+st.Context+"."+ev.Name, ev.Span)
		}
		for i := range st.Rules {
			r := &st.Rules[i]
			targetKey := r.Target.Context + "." + r.Target.Name
			if r.Kind == spec.StepRuleWhen {
				mc := ws.Contexts[r.Target.Context]
				switch {
				case mc != nil && policyMatchesGuard(mc, r.Target.Name, r.When):
					idx.addRef("policy:"+targetKey, r.Target.Span)
				case mc != nil && eventMatchesPublishGuard(mc, r.Target.Name, r.When):
					idx.addRef("event:"+targetKey, r.Target.Span)
				default:
					idx.addRef("policy:"+targetKey, r.Target.Span)
					if mc == nil || !hasPolicyDecl(mc, r.Target.Name) {
						idx.addRef("event:"+targetKey, r.Target.Span)
					}
				}
			} else {
				idx.addRef("cmd:"+targetKey, r.Target.Span)
				idx.addRef("policy:"+targetKey, r.Target.Span)
				idx.addRef("external:"+targetKey, r.Target.Span)
			}
			for _, ev := range r.Emits {
				idx.addRef("event:"+r.Target.Context+"."+ev.Name, ev.Span)
			}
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
	out := make([]DocumentSymbol, 0, len(f.Contexts)+len(f.Scenarios))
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
		children := make([]DocumentSymbol, 0, len(sc.Steps))
		for _, st := range sc.Steps {
			detail := string(st.Outcome)
			if st.Noop {
				detail = "noop"
			}
			r := SpanToRange(src, st.Span)
			children = append(children, DocumentSymbol{
				Name:           st.Command.Context + "." + st.Command.Name,
				Detail:         detail,
				Kind:           symbolKindMethod,
				Range:          r,
				SelectionRange: SpanToRange(src, st.Command.Span),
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
	total := len(ctx.Actors) + len(ctx.Externals) + len(ctx.Aggregates) + len(ctx.Projections) +
		len(ctx.Contracts) + len(ctx.Events) + len(ctx.Commands) + len(ctx.Policies)
	children := make([]DocumentSymbol, 0, total)
	for _, act := range ctx.Actors {
		children = append(children, DocumentSymbol{
			Name:           act.Name,
			Detail:         "actor",
			Kind:           symbolKindClass,
			Range:          SpanToRange(src, act.Span),
			SelectionRange: SpanToRange(src, act.NameSpan),
		})
	}
	for _, ext := range ctx.Externals {
		children = append(children, DocumentSymbol{
			Name:           ext.Name,
			Detail:         "external",
			Kind:           symbolKindInterface,
			Range:          SpanToRange(src, ext.Span),
			SelectionRange: SpanToRange(src, ext.NameSpan),
		})
	}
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
		children = append(children, DocumentSymbol{
			Name:           cmd.Name,
			Detail:         "command",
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
		if f.Encrypt != nil {
			traits = append(traits, formatEncryptTrait(f.Encrypt))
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

func formatEncryptTrait(enc *spec.EncryptSpec) string {
	if enc.ByField != "" {
		return fmt.Sprintf("@encrypt(%s, by: %s)", enc.Lifecycle, enc.ByField)
	}
	return fmt.Sprintf("@encrypt(%s)", enc.Lifecycle)
}

func formatFieldHover(owner string, f *spec.FieldDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**field** `%s: %s` (in `%s`)", f.Name, f.Type, owner)
	if f.Encrypt != nil {
		fmt.Fprintf(&b, "\n- Encryption: `%s`", formatEncryptTrait(f.Encrypt))
		if f.Encrypt.Lifecycle == spec.EncryptErasable {
			b.WriteString(" — GDPR crypto-shredding via `DestroyKeys` (non-rotatable DEK)")
		} else {
			b.WriteString(" — operational secret rotation via `RotateKey` / `RewrapKeys`")
		}
		if f.Encrypt.ByField != "" {
			fmt.Fprintf(&b, "\n- Scope key field: `%s`", f.Encrypt.ByField)
		}
	}
	if f.Optional {
		b.WriteString("\n- `@optional`")
	}
	if f.Nullable {
		b.WriteString("\n- `@nullable`")
	}
	return b.String()
}

func hoverEncryptAt(f *spec.File, line, col int) string {
	if f == nil {
		return ""
	}
	for _, ctx := range f.Contexts {
		for _, ct := range ctx.Contracts {
			if h := hoverEncryptInFields(ct.Fields, line, col); h != "" {
				return h
			}
		}
		for _, ev := range ctx.Events {
			if h := hoverEncryptInFields(ev.Fields, line, col); h != "" {
				return h
			}
		}
	}
	return ""
}

func hoverEncryptInFields(fields []spec.FieldDecl, line, col int) string {
	for i := range fields {
		fd := &fields[i]
		if fd.Encrypt == nil || !fd.Encrypt.Span.Contains(line, col) {
			continue
		}
		if fd.Encrypt.LifecycleSpan.Contains(line, col) {
			return formatEncryptLifecycleHover(fd.Encrypt.Lifecycle)
		}
		return formatEncryptAttrHover(fd)
	}
	return ""
}

func formatEncryptLifecycleHover(lc spec.EncryptLifecycle) string {
	if lc == spec.EncryptErasable {
		return "**erasable** (`@encrypt(erasable)`)\n\n" +
			"Personal data protected with a non-rotatable, subject-scoped DEK erased via `Store.DestroyKeys` (GDPR crypto-shredding)."
	}
	return "**rotatable** (`@encrypt(rotatable)`)\n\n" +
		"Operational credentials or secrets protected with a rotatable DEK managed via `Store.RotateKey` and `RewrapKeys`."
}

func formatEncryptAttrHover(fd *spec.FieldDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "`%s` on field `%s: %s`\n\n", formatEncryptTrait(fd.Encrypt), fd.Name, fd.Type)
	if fd.Encrypt.Lifecycle == spec.EncryptErasable {
		b.WriteString("Lifecycle: `erasable` — GDPR crypto-shredding via `Store.DestroyKeys` (non-rotatable DEK).")
	} else {
		b.WriteString("Lifecycle: `rotatable` — operational secret rotation via `Store.RotateKey` / `RewrapKeys`.")
	}
	if fd.Encrypt.ByField != "" {
		fmt.Fprintf(&b, "\n- DEK scope key: `%s` (sibling field in same `fields` block)", fd.Encrypt.ByField)
	}
	return b.String()
}

func formatCommandHover(bc string, cmd *spec.CommandDecl, mc *spec.MergedContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**command** `%s.%s`", bc, cmd.Name)
	var actors, externals, policies []string
	if mc != nil {
		actors, externals, policies = commandDispatchers(cmd.Name, mc)
	}
	if len(actors) > 0 {
		fmt.Fprintf(&b, "\n- Actors: %s", strings.Join(actors, ", "))
	}
	if len(externals) > 0 {
		fmt.Fprintf(&b, "\n- Externals: %s", strings.Join(externals, ", "))
	}
	if len(policies) > 0 {
		fmt.Fprintf(&b, "\n- Policies: %s", strings.Join(policies, ", "))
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

func commandDispatchers(cmdName string, mc *spec.MergedContext) (actors, externals, policies []string) {
	actSet := make(map[string]bool)
	for _, act := range mc.Actors {
		for _, d := range act.Dispatches {
			if d.Name == cmdName {
				actSet[act.Name] = true
			}
		}
	}
	extSet := make(map[string]bool)
	for _, ext := range mc.Externals {
		for i := range ext.Dispatches {
			if ext.Dispatches[i].Command.Name == cmdName {
				extSet[ext.Name] = true
			}
		}
	}
	polSet := make(map[string]bool)
	for _, pol := range mc.Policies {
		if policyDispatchesCmd(pol, cmdName) {
			polSet[pol.Name] = true
		}
	}
	return sortedSetKeys(actSet), sortedSetKeys(extSet), sortedSetKeys(polSet)
}

func policyDispatchesCmd(pol *spec.PolicyDecl, cmdName string) bool {
	for _, d := range pol.Dispatches {
		if d.Name == cmdName {
			return true
		}
	}
	for i := range pol.EventRules {
		for _, d := range pol.EventRules[i].Dispatches {
			if d.Name == cmdName {
				return true
			}
		}
	}
	for i := range pol.ContractRules {
		for _, d := range pol.ContractRules[i].Dispatches {
			if d.Name == cmdName {
				return true
			}
		}
	}
	return false
}

func sortedSetKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func formatActorHover(bc, name string, mc *spec.MergedContext) string {
	dispatched := make(map[string]bool)
	if mc != nil {
		for _, act := range mc.Actors {
			if act.Name != name {
				continue
			}
			for _, d := range act.Dispatches {
				dispatched[d.Name] = true
			}
		}
	}
	usedBy := sortedSetKeys(dispatched)
	if len(usedBy) == 0 {
		return fmt.Sprintf("**actor** `%s.%s`", bc, name)
	}
	return fmt.Sprintf("**actor** `%s.%s`\n- Dispatches: %s", bc, name, strings.Join(usedBy, ", "))
}

func formatExternalHover(bc, name string, mc *spec.MergedContext) string {
	calledBy := make(map[string]bool)
	dispatched := make(map[string]bool)
	if mc != nil {
		for _, ext := range mc.Externals {
			if ext.Name != name {
				continue
			}
			for i := range ext.Dispatches {
				dispatched[ext.Dispatches[i].Command.Name] = true
			}
		}
		for _, pol := range mc.Policies {
			if policyCallsExternal(pol, name) {
				calledBy[pol.Name] = true
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**external** `%s.%s`", bc, name)
	if list := sortedSetKeys(calledBy); len(list) > 0 {
		fmt.Fprintf(&b, "\n- Called by: %s", strings.Join(list, ", "))
	}
	if list := sortedSetKeys(dispatched); len(list) > 0 {
		fmt.Fprintf(&b, "\n- Dispatches: %s", strings.Join(list, ", "))
	}
	return b.String()
}

func policyCallsExternal(pol *spec.PolicyDecl, extName string) bool {
	for i := range pol.Calls {
		if pol.Calls[i].External.Name == extName {
			return true
		}
	}
	for i := range pol.EventRules {
		for j := range pol.EventRules[i].Calls {
			if pol.EventRules[i].Calls[j].External.Name == extName {
				return true
			}
		}
	}
	for i := range pol.ContractRules {
		for j := range pol.ContractRules[i].Calls {
			if pol.ContractRules[i].Calls[j].External.Name == extName {
				return true
			}
		}
	}
	return false
}

func formatPolicyHover(bc string, pol *spec.PolicyDecl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**policy** `%s.%s`", bc, pol.Name)
	if len(pol.EventRules) > 0 {
		events := make([]string, len(pol.EventRules))
		for i := range pol.EventRules {
			events[i] = pol.EventRules[i].Event.Name
		}
		fmt.Fprintf(&b, "\n- On events: %s", strings.Join(events, ", "))
	}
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
