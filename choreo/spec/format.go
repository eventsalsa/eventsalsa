package spec

import (
	"fmt"
	"strconv"
	"strings"
)

// FormatSource parses src and renders a canonically formatted .choreo file preserving comments.
func FormatSource(path string, src []byte) ([]byte, error) {
	f, diags := ParseFile(path, src)
	for i := range diags {
		if diags[i].Severity == SeverityError {
			return nil, fmt.Errorf("%s", diags[i].String())
		}
	}
	return FormatFile(f), nil
}

// FormatFile renders f in canonical 2-space-indented .choreo format.
func FormatFile(f *File) []byte {
	if f == nil {
		return nil
	}
	var w formatter
	w.comments = f.Comments

	type topKind int
	const (
		topActor topKind = iota
		topOther
	)
	type topItem struct {
		fn   func()
		kind topKind
		line int
	}

	items := make([]topItem, 0, len(f.Actors)+len(f.Contexts)+len(f.Scenarios))
	for _, act := range f.Actors {
		a := act
		items = append(items, topItem{
			fn:   func() { w.line("actor " + a.Name) },
			kind: topActor,
			line: a.Span.Start.Line,
		})
	}
	for _, ctx := range f.Contexts {
		c := ctx
		items = append(items, topItem{
			fn:   func() { w.formatContext(c) },
			kind: topOther,
			line: c.Span.Start.Line,
		})
	}
	for _, sc := range f.Scenarios {
		s := sc
		items = append(items, topItem{
			fn:   func() { w.formatScenario(s) },
			kind: topOther,
			line: s.Span.Start.Line,
		})
	}
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].line < items[j-1].line; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}

	for i, it := range items {
		if i > 0 && (it.kind != topActor || items[i-1].kind != topActor) {
			w.line("")
		}
		w.emitCommentsBefore(it.line, "")
		it.fn()
	}
	w.emitRemainingComments("")
	return []byte(w.sb.String())
}

type formatter struct {
	sb         strings.Builder
	comments   []Comment
	commentIdx int
}

func (w *formatter) line(s string) {
	w.sb.WriteString(s)
	w.sb.WriteByte('\n')
}

func (w *formatter) emitCommentsBefore(maxLine int, indent string) {
	for w.commentIdx < len(w.comments) {
		c := &w.comments[w.commentIdx]
		if c.Span.Start.Line >= maxLine {
			break
		}
		w.emitComment(indent, c)
		w.commentIdx++
	}
}

func (w *formatter) emitRemainingComments(indent string) {
	for w.commentIdx < len(w.comments) {
		w.emitComment(indent, &w.comments[w.commentIdx])
		w.commentIdx++
	}
}

func (w *formatter) emitComment(indent string, c *Comment) {
	if c.Block {
		w.line(indent + "/*" + c.Text + "*/")
		return
	}
	w.line(indent + "//" + c.Text)
}

type formatItem struct {
	fn   func()
	line int
}

func (w *formatter) formatContext(ctx *ContextDecl) {
	w.line("context " + ctx.Name + " {")

	total := len(ctx.Aggregates) + len(ctx.Projections) + len(ctx.Contracts) +
		len(ctx.Events) + len(ctx.Commands) + len(ctx.Reactions) + len(ctx.Reactors) + len(ctx.Policies)
	items := make([]formatItem, 0, total)
	for _, agg := range ctx.Aggregates {
		a := agg
		items = append(items, formatItem{fn: func() { w.formatAggregate(a) }, line: a.Span.Start.Line})
	}
	for _, proj := range ctx.Projections {
		p := proj
		items = append(items, formatItem{fn: func() { w.formatProjection(p) }, line: p.Span.Start.Line})
	}
	for _, ct := range ctx.Contracts {
		c := ct
		items = append(items, formatItem{fn: func() { w.formatContract(c) }, line: c.Span.Start.Line})
	}
	for _, ev := range ctx.Events {
		e := ev
		items = append(items, formatItem{fn: func() { w.formatEvent(e) }, line: e.Span.Start.Line})
	}
	for _, cmd := range ctx.Commands {
		c := cmd
		items = append(items, formatItem{fn: func() { w.formatCommand(c) }, line: c.Span.Start.Line})
	}
	for _, rx := range ctx.Reactions {
		r := rx
		items = append(items, formatItem{fn: func() { w.formatReaction(r) }, line: r.Span.Start.Line})
	}
	for _, rct := range ctx.Reactors {
		r := rct
		items = append(items, formatItem{fn: func() { w.formatReactor(r) }, line: r.Span.Start.Line})
	}
	for _, pol := range ctx.Policies {
		p := pol
		items = append(items, formatItem{fn: func() { w.formatPolicy(p) }, line: p.Span.Start.Line})
	}
	sortItemsByLine(items)

	for i, it := range items {
		if i > 0 {
			w.line("")
		}
		w.emitCommentsBefore(it.line, "  ")
		it.fn()
	}
	w.line("}")
}

func sortItemsByLine(items []formatItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].line < items[j-1].line; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func (w *formatter) formatAggregate(agg *AggregateDecl) {
	hasBody := agg.SnapshotEvery > 0 || agg.Partition != "" || agg.CryptoShredField != ""
	if !hasBody {
		w.line("  aggregate " + agg.Name)
		return
	}
	w.line("  aggregate " + agg.Name + " {")
	if agg.SnapshotEvery > 0 {
		w.line(fmt.Sprintf("    snapshot every %d", agg.SnapshotEvery))
	}
	if agg.Partition != "" {
		w.line("    partition " + agg.Partition)
	}
	if agg.CryptoShredField != "" {
		w.line("    crypto_shred " + agg.CryptoShredField)
	}
	w.line("  }")
}

func (w *formatter) formatProjection(proj *ProjectionDecl) {
	defaultTable := proj.Context + "." + proj.Name
	hasBody := proj.Table != defaultTable || proj.Delivery != "inline" ||
		proj.Operation != "upsert" || len(proj.On) > 0
	if !hasBody {
		w.line("  projection " + proj.Name)
		return
	}
	w.line("  projection " + proj.Name + " {")
	if proj.Table != defaultTable {
		w.line("    table " + strconv.Quote(proj.Table))
	}
	if proj.Delivery != "inline" {
		w.line("    delivery " + proj.Delivery)
	}
	if proj.Operation != "upsert" {
		w.line("    operation " + strconv.Quote(proj.Operation))
	}
	if len(proj.On) > 0 {
		w.line("    on " + joinIdentRefs(proj.On))
	}
	w.line("  }")
}

func (w *formatter) formatContract(ct *ContractDecl) {
	header := "  contract " + ct.ID
	if ct.Deprecated {
		header += " deprecated"
	}
	defaultDisplay := defaultContractDisplayName(ct.ID)
	hasDisplay := ct.DisplayName != "" && ct.DisplayName != defaultDisplay
	if !hasDisplay && len(ct.Fields) == 0 {
		w.line(header)
		return
	}
	w.line(header + " {")
	if hasDisplay {
		w.line("    name " + strconv.Quote(ct.DisplayName))
	}
	if len(ct.Fields) > 0 {
		w.formatFields("    ", ct.Fields)
	}
	w.line("  }")
}

func (w *formatter) formatEvent(ev *EventDecl) {
	var header strings.Builder
	fmt.Fprintf(&header, "  event %s v%d", ev.Name, ev.Version)
	if ev.Frozen {
		header.WriteString(" frozen")
	}
	if ev.UpcastsVersion > 0 {
		fmt.Fprintf(&header, " upcasts v%d", ev.UpcastsVersion)
	}
	if ev.Aggregate.Name == "" && len(ev.Fields) == 0 {
		w.line(header.String())
		return
	}
	header.WriteString(" {")
	w.line(header.String())
	if ev.Aggregate.Name != "" {
		w.line("    aggregate " + ev.Aggregate.Name)
	}
	if len(ev.Fields) > 0 {
		w.formatFields("    ", ev.Fields)
	}
	w.line("  }")
}

func (w *formatter) formatCommand(cmd *CommandDecl) {
	header := "  command " + cmd.Name
	if cmd.Public {
		header += " public"
	}
	if len(cmd.Actors) > 0 {
		header += " by " + joinIdentRefs(cmd.Actors)
	}
	if cmd.Aggregate.Name == "" && len(cmd.Rejects) == 0 && len(cmd.Emits) == 0 {
		w.line(header)
		return
	}
	w.line(header + " {")
	if cmd.Aggregate.Name != "" {
		w.line("    aggregate " + cmd.Aggregate.Name)
	}
	if len(cmd.Rejects) > 0 {
		quoted := make([]string, len(cmd.Rejects))
		for i, r := range cmd.Rejects {
			quoted[i] = strconv.Quote(r)
		}
		w.line("    rejects " + strings.Join(quoted, ", "))
	}
	if len(cmd.Emits) > 0 {
		w.line("    emits " + joinIdentRefs(cmd.Emits))
	}
	w.line("  }")
}

func (w *formatter) formatReaction(rx *ReactionDecl) {
	w.line("  on " + rx.Event.Name + " {")
	if len(rx.Projects) > 0 {
		w.line("    projects " + joinIdentRefs(rx.Projects))
	}
	for i := range rx.Publishes {
		pub := &rx.Publishes[i]
		line := "    publishes " + pub.Contract.ID
		if pub.ViaACL != "" {
			line += " via " + strconv.Quote(pub.ViaACL)
		}
		w.line(line)
	}
	if len(rx.Triggers) > 0 {
		w.line("    triggers " + joinIdentRefs(rx.Triggers))
	}
	w.line("  }")
}

func (w *formatter) formatReactor(rct *ReactorDecl) {
	w.line("  reactor " + rct.Name + " {")
	for i := range rct.Rules {
		rule := &rct.Rules[i]
		w.line("    on " + rule.Event.Name + " {")
		if len(rule.Projects) > 0 {
			w.line("      projects " + joinIdentRefs(rule.Projects))
		}
		for j := range rule.Publishes {
			pub := &rule.Publishes[j]
			line := "      publishes " + pub.Contract.ID
			if pub.ViaACL != "" {
				line += " via " + strconv.Quote(pub.ViaACL)
			}
			w.line(line)
		}
		if len(rule.Triggers) > 0 {
			w.line("      triggers " + joinIdentRefs(rule.Triggers))
		}
		if len(rule.Dispatches) > 0 {
			w.line("      dispatches " + joinIdentRefs(rule.Dispatches))
		}
		w.line("    }")
	}
	w.line("  }")
}

func (w *formatter) formatPolicy(pol *PolicyDecl) {
	w.line("  policy " + pol.Name + " {")
	if len(pol.Dispatches) > 0 {
		w.line("    dispatches " + joinIdentRefs(pol.Dispatches))
	}
	for i := range pol.ContractRules {
		rule := &pol.ContractRules[i]
		header := "    on contract " + rule.Contract.ID
		if rule.ViaACL != "" {
			header += " via " + strconv.Quote(rule.ViaACL)
		}
		w.line(header + " {")
		if len(rule.Dispatches) > 0 {
			w.line("      dispatches " + joinIdentRefs(rule.Dispatches))
		}
		w.line("    }")
	}
	w.line("  }")
}

func (w *formatter) formatScenario(sc *ScenarioDecl) {
	w.line("scenario " + strconv.Quote(sc.FlowKey) + " {")
	for _, fl := range sc.Flows {
		header := "  flow " + fl.Context + "." + fl.Command.Name
		if fl.Actor.Name != "" {
			header += " by " + fl.Actor.Name
		}
		header += " -> " + string(fl.Outcome)
		if len(fl.Reaches) == 0 && len(fl.Publishes) == 0 {
			w.line(header)
			continue
		}
		w.line(header + " {")
		if len(fl.Reaches) > 0 {
			parts := make([]string, len(fl.Reaches))
			for i := range fl.Reaches {
				q := &fl.Reaches[i]
				parts[i] = q.Context + "." + q.Name
			}
			w.line("    reaches " + strings.Join(parts, ", "))
		}
		if len(fl.Publishes) > 0 {
			parts := make([]string, len(fl.Publishes))
			for i, c := range fl.Publishes {
				parts[i] = c.ID
			}
			w.line("    publishes " + strings.Join(parts, ", "))
		}
		w.line("  }")
	}
	w.line("}")
}

func (w *formatter) formatFields(indent string, fields []FieldDecl) {
	w.line(indent + "fields {")
	for i := range fields {
		fd := &fields[i]
		line := indent + "  " + fd.Name + ": " + fd.Type
		if fd.PII {
			line += " @pii"
		}
		if fd.BlindIndex {
			line += " @blind_index"
		}
		if fd.Optional {
			line += " @optional"
		}
		if fd.Nullable {
			line += " @nullable"
		}
		w.line(line)
	}
	w.line(indent + "}")
}

func joinIdentRefs(refs []IdentRef) string {
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = r.Name
	}
	return strings.Join(parts, ", ")
}
