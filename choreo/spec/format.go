package spec

import (
	"fmt"
	"sort"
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

	items := make([]formatItem, 0, len(f.Contexts)+len(f.Scenarios))
	for _, ctx := range f.Contexts {
		c := ctx
		items = append(items, formatItem{
			fn:    func() { w.formatContext(c) },
			pos:   c.Span.Start,
			order: len(items),
		})
	}
	for _, sc := range f.Scenarios {
		s := sc
		items = append(items, formatItem{
			fn:    func() { w.formatScenario(s) },
			pos:   s.Span.Start,
			order: len(items),
		})
	}
	sortFormatItems(items)

	for i, it := range items {
		if i > 0 {
			w.line("")
		}
		w.emitCommentsBeforePos(it.pos, "")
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

func posBefore(a, b Position) bool {
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Column < b.Column
}

func compareFormatPos(pi, pj Position, orderI, orderJ int) bool {
	if pi.Line > 0 && pj.Line > 0 {
		return posBefore(pi, pj)
	}
	if pi.Line > 0 || pj.Line > 0 {
		return pi.Line > 0
	}
	return orderI < orderJ
}

func (w *formatter) emitCommentsBeforePos(limit Position, indent string) {
	if limit.Line <= 0 {
		return
	}
	for w.commentIdx < len(w.comments) {
		c := &w.comments[w.commentIdx]
		if !posBefore(c.Span.Start, limit) {
			break
		}
		w.emitComment(indent, c)
		w.commentIdx++
	}
}

func (w *formatter) hasCommentsInRange(start, end Position) bool {
	if end.Line <= 0 {
		return false
	}
	for i := w.commentIdx; i < len(w.comments); i++ {
		c := &w.comments[i]
		if !posBefore(c.Span.Start, end) {
			break
		}
		if start.Line <= 0 || !posBefore(c.Span.Start, start) {
			return true
		}
	}
	return false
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
	fn    func()
	pos   Position
	order int
}

func sortFormatItems(items []formatItem) {
	sort.SliceStable(items, func(i, j int) bool {
		return compareFormatPos(items[i].pos, items[j].pos, items[i].order, items[j].order)
	})
}

func (w *formatter) emitBlockItems(items []formatItem, endPos Position, indent string) {
	sortFormatItems(items)
	for _, it := range items {
		w.emitCommentsBeforePos(it.pos, indent)
		it.fn()
	}
	w.emitCommentsBeforePos(endPos, indent)
}

func (w *formatter) formatContext(ctx *ContextDecl) {
	w.line("context " + ctx.Name + " {")

	total := len(ctx.Actors) + len(ctx.Externals) + len(ctx.Aggregates) + len(ctx.Projections) +
		len(ctx.Contracts) + len(ctx.Events) + len(ctx.Commands) + len(ctx.Reactions) + len(ctx.Policies)
	items := make([]formatItem, 0, total)
	for _, act := range ctx.Actors {
		a := act
		items = append(items, formatItem{fn: func() { w.formatActor(a) }, pos: a.Span.Start, order: len(items)})
	}
	for _, ext := range ctx.Externals {
		e := ext
		items = append(items, formatItem{fn: func() { w.formatExternal(e) }, pos: e.Span.Start, order: len(items)})
	}
	for _, agg := range ctx.Aggregates {
		a := agg
		items = append(items, formatItem{fn: func() { w.formatAggregate(a) }, pos: a.Span.Start, order: len(items)})
	}
	for _, proj := range ctx.Projections {
		p := proj
		items = append(items, formatItem{fn: func() { w.formatProjection(p) }, pos: p.Span.Start, order: len(items)})
	}
	for _, ct := range ctx.Contracts {
		c := ct
		items = append(items, formatItem{fn: func() { w.formatContract(c) }, pos: c.Span.Start, order: len(items)})
	}
	for _, ev := range ctx.Events {
		e := ev
		items = append(items, formatItem{fn: func() { w.formatEvent(e) }, pos: e.Span.Start, order: len(items)})
	}
	for _, cmd := range ctx.Commands {
		c := cmd
		items = append(items, formatItem{fn: func() { w.formatCommand(c) }, pos: c.Span.Start, order: len(items)})
	}
	for _, rx := range ctx.Reactions {
		r := rx
		items = append(items, formatItem{fn: func() { w.formatReaction(r) }, pos: r.Span.Start, order: len(items)})
	}
	for _, pol := range ctx.Policies {
		p := pol
		items = append(items, formatItem{fn: func() { w.formatPolicy(p) }, pos: p.Span.Start, order: len(items)})
	}
	sortFormatItems(items)

	for i, it := range items {
		if i > 0 {
			w.line("")
		}
		w.emitCommentsBeforePos(it.pos, "  ")
		it.fn()
	}
	w.emitCommentsBeforePos(ctx.Span.End, "  ")
	w.line("}")
}

func (w *formatter) formatActor(act *ActorDecl) {
	if len(act.Dispatches) == 0 && !w.hasCommentsInRange(act.Span.Start, act.Span.End) {
		w.line("  actor " + act.Name)
		return
	}
	w.line("  actor " + act.Name + " {")
	items := make([]formatItem, 0, 1)
	if len(act.Dispatches) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    dispatches " + joinIdentRefs(act.Dispatches)) },
			pos:   act.DispatchesSpan.Start,
			order: 0,
		})
	}
	w.emitBlockItems(items, act.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatExternal(ext *ExternalDecl) {
	if len(ext.Dispatches) == 0 && !w.hasCommentsInRange(ext.Span.Start, ext.Span.End) {
		w.line("  external " + ext.Name)
		return
	}
	w.line("  external " + ext.Name + " {")
	items := make([]formatItem, 0, len(ext.Dispatches))
	for i := range ext.Dispatches {
		rule := &ext.Dispatches[i]
		items = append(items, formatItem{
			fn:    func() { w.formatExternalDispatchRule("    ", rule) },
			pos:   rule.Span.Start,
			order: i,
		})
	}
	w.emitBlockItems(items, ext.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatExternalDispatchRule(indent string, rule *ExternalDispatchRule) {
	line := indent + "dispatches " + rule.Command.Name
	if rule.ViaACL != "" {
		line += " via " + strconv.Quote(rule.ViaACL)
	}
	w.line(line)
}

func (w *formatter) formatAggregate(agg *AggregateDecl) {
	items := make([]formatItem, 0, 2)
	if agg.SnapshotEvery > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line(fmt.Sprintf("    snapshot every %d", agg.SnapshotEvery)) },
			pos:   agg.SnapshotSpan.Start,
			order: 0,
		})
	}
	if agg.Partition != "" {
		items = append(items, formatItem{
			fn:    func() { w.line("    partition " + agg.Partition) },
			pos:   agg.PartitionSpan.Start,
			order: 1,
		})
	}
	if len(items) == 0 && !w.hasCommentsInRange(agg.Span.Start, agg.Span.End) {
		w.line("  aggregate " + agg.Name)
		return
	}
	w.line("  aggregate " + agg.Name + " {")
	w.emitBlockItems(items, agg.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatProjection(proj *ProjectionDecl) {
	items := w.collectProjectionItems(proj)
	if len(items) == 0 && !w.hasCommentsInRange(proj.Span.Start, proj.Span.End) {
		w.line("  projection " + proj.Name)
		return
	}
	w.line("  projection " + proj.Name + " {")
	w.emitBlockItems(items, proj.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) collectProjectionItems(proj *ProjectionDecl) []formatItem {
	defaultTable := proj.Context + "." + proj.Name
	emitTable := proj.ExplicitTable || proj.Table != defaultTable
	emitDelivery := proj.ExplicitDelivery || proj.Delivery != "inline"
	emitOperation := proj.ExplicitOperation || proj.Operation != "upsert"

	items := make([]formatItem, 0, 4+len(proj.SideEffects))
	if emitTable {
		items = append(items, formatItem{
			fn:    func() { w.line("    table " + strconv.Quote(proj.Table)) },
			pos:   proj.TableSpan.Start,
			order: 0,
		})
	}
	if emitDelivery {
		items = append(items, formatItem{
			fn:    func() { w.line("    delivery " + proj.Delivery) },
			pos:   proj.DeliverySpan.Start,
			order: 1,
		})
	}
	if emitOperation {
		items = append(items, formatItem{
			fn:    func() { w.line("    operation " + strconv.Quote(proj.Operation)) },
			pos:   proj.OperationSpan.Start,
			order: 2,
		})
	}

	if onItem, ok := w.buildProjectionOnItem(proj); ok {
		items = append(items, onItem)
	}
	for i := range proj.SideEffects {
		se := &proj.SideEffects[i]
		if se.InOnBlock || se.Statement == "on" {
			continue
		}
		s := se
		items = append(items, formatItem{
			fn:    func() { w.formatProjectionSideEffect("    ", s) },
			pos:   s.Span.Start,
			order: 4 + i,
		})
	}
	return items
}

func (w *formatter) buildProjectionOnItem(proj *ProjectionDecl) (formatItem, bool) {
	type onTarget struct {
		name  string
		pos   Position
		order int
	}
	targets := make([]onTarget, 0, len(proj.On))
	for i, ref := range proj.On {
		targets = append(targets, onTarget{name: ref.Name, pos: ref.Span.Start, order: i})
	}
	var inOnBlock []*ProjectionSideEffect
	for i := range proj.SideEffects {
		se := &proj.SideEffects[i]
		switch {
		case se.Statement == "on":
			targets = append(targets, onTarget{
				name:  se.CrossBC + "." + se.Event,
				pos:   se.Span.Start,
				order: len(proj.On) + i,
			})
		case se.InOnBlock:
			inOnBlock = append(inOnBlock, se)
		}
	}
	hasOnComments := w.hasCommentsInRange(proj.OnBlockSpan.Start, proj.OnBlockSpan.End)
	if len(targets) == 0 && len(inOnBlock) == 0 && !hasOnComments {
		return formatItem{}, false
	}

	sort.SliceStable(targets, func(i, j int) bool {
		return compareFormatPos(targets[i].pos, targets[j].pos, targets[i].order, targets[j].order)
	})
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.name
	}
	header := "    on " + strings.Join(names, ", ")
	if len(inOnBlock) == 0 && !hasOnComments {
		return formatItem{
			fn:    func() { w.line(header) },
			pos:   proj.OnSpan.Start,
			order: 3,
		}, true
	}
	return formatItem{
		fn: func() {
			w.line(header + " {")
			for _, se := range inOnBlock {
				w.emitCommentsBeforePos(se.Span.Start, "      ")
				w.formatProjectionSideEffect("      ", se)
			}
			w.emitCommentsBeforePos(proj.OnBlockSpan.End, "      ")
			w.line("    }")
		},
		pos:   proj.OnSpan.Start,
		order: 3,
	}, true
}

func (w *formatter) formatProjectionSideEffect(indent string, se *ProjectionSideEffect) {
	switch se.Statement {
	case "publishes":
		w.formatPublishRule(indent, &se.Publish)
	case "triggers", "dispatches":
		if len(se.Targets) > 0 {
			w.line(indent + se.Statement + " " + joinIdentRefs(se.Targets))
			return
		}
		w.line(indent + se.Statement)
	}
}

func (w *formatter) formatContract(ct *ContractDecl) {
	header := "  contract " + formatContractID(ct.ID)
	if ct.Deprecated {
		header += " deprecated"
	}
	defaultDisplay := defaultContractDisplayName(ct.ID)
	hasDisplay := ct.DisplayName != "" && ct.DisplayName != defaultDisplay
	hasFields := len(ct.Fields) > 0 || w.hasCommentsInRange(ct.FieldsSpan.Start, ct.FieldsSpan.End)
	if !hasDisplay && !hasFields && !w.hasCommentsInRange(ct.Span.Start, ct.Span.End) {
		w.line(header)
		return
	}

	items := make([]formatItem, 0, 2)
	if hasDisplay {
		items = append(items, formatItem{
			fn:    func() { w.line("    name " + strconv.Quote(ct.DisplayName)) },
			pos:   ct.DisplayNameSpan.Start,
			order: 0,
		})
	}
	if hasFields {
		items = append(items, formatItem{
			fn:    func() { w.formatFields("    ", ct.Fields, ct.FieldsSpan.End) },
			pos:   ct.FieldsSpan.Start,
			order: 1,
		})
	}

	w.line(header + " {")
	w.emitBlockItems(items, ct.Span.End, "    ")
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
	hasFields := len(ev.Fields) > 0 || w.hasCommentsInRange(ev.FieldsSpan.Start, ev.FieldsSpan.End)
	if ev.Aggregate.Name == "" && !hasFields && !w.hasCommentsInRange(ev.Span.Start, ev.Span.End) {
		w.line(header.String())
		return
	}

	items := make([]formatItem, 0, 2)
	if ev.Aggregate.Name != "" {
		items = append(items, formatItem{
			fn:    func() { w.line("    aggregate " + ev.Aggregate.Name) },
			pos:   ev.AggregateSpan.Start,
			order: 0,
		})
	}
	if hasFields {
		items = append(items, formatItem{
			fn:    func() { w.formatFields("    ", ev.Fields, ev.FieldsSpan.End) },
			pos:   ev.FieldsSpan.Start,
			order: 1,
		})
	}

	header.WriteString(" {")
	w.line(header.String())
	w.emitBlockItems(items, ev.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatCommand(cmd *CommandDecl) {
	header := "  command " + cmd.Name
	if cmd.Aggregate.Name == "" && len(cmd.Rejects) == 0 && len(cmd.Emits) == 0 &&
		len(cmd.SideEffects) == 0 && !w.hasCommentsInRange(cmd.Span.Start, cmd.Span.End) {
		w.line(header)
		return
	}

	items := make([]formatItem, 0, 3+len(cmd.SideEffects))
	if cmd.Aggregate.Name != "" {
		items = append(items, formatItem{
			fn:    func() { w.line("    aggregate " + cmd.Aggregate.Name) },
			pos:   cmd.AggregateSpan.Start,
			order: 0,
		})
	}
	if len(cmd.Rejects) > 0 {
		items = append(items, formatItem{
			fn: func() {
				quoted := make([]string, len(cmd.Rejects))
				for i, r := range cmd.Rejects {
					quoted[i] = strconv.Quote(r)
				}
				w.line("    rejects " + strings.Join(quoted, ", "))
			},
			pos:   cmd.RejectsSpan.Start,
			order: 1,
		})
	}
	if len(cmd.Emits) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    emits " + joinIdentRefs(cmd.Emits)) },
			pos:   cmd.EmitsSpan.Start,
			order: 2,
		})
	}
	for i := range cmd.SideEffects {
		se := &cmd.SideEffects[i]
		items = append(items, formatItem{
			fn:    func() { w.formatCallRule("    ", se) },
			pos:   se.Span.Start,
			order: 3 + i,
		})
	}

	w.line(header + " {")
	w.emitBlockItems(items, cmd.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatCallRule(indent string, cr *CallRule) {
	line := indent + "calls " + cr.External.Name
	if cr.ViaACL != "" {
		line += " via " + strconv.Quote(cr.ViaACL)
	}
	w.line(line)
}

func (w *formatter) formatPublishRule(indent string, pub *PublishRule) {
	line := indent + "publishes " + formatContractID(pub.Contract.ID)
	if pub.ViaACL != "" {
		line += " via " + strconv.Quote(pub.ViaACL)
	}
	w.line(line)
}

func (w *formatter) formatReaction(rx *ReactionDecl) {
	w.line("  on " + rx.Event.Name + " {")

	items := make([]formatItem, 0, 2+len(rx.Publishes))
	if len(rx.Projects) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    projects " + joinIdentRefs(rx.Projects)) },
			pos:   rx.ProjectsSpan.Start,
			order: 0,
		})
	}
	for i := range rx.Publishes {
		pub := &rx.Publishes[i]
		items = append(items, formatItem{
			fn:    func() { w.formatPublishRule("    ", pub) },
			pos:   pub.Span.Start,
			order: 1 + i,
		})
	}
	if len(rx.Triggers) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    triggers " + joinIdentRefs(rx.Triggers)) },
			pos:   rx.TriggersSpan.Start,
			order: 1 + len(rx.Publishes),
		})
	}

	w.emitBlockItems(items, rx.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatPolicy(pol *PolicyDecl) {
	w.line("  policy " + pol.Name + " {")

	items := make([]formatItem, 0, 1+len(pol.Calls)+len(pol.EventRules)+len(pol.ContractRules))
	if len(pol.Dispatches) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    dispatches " + joinIdentRefs(pol.Dispatches)) },
			pos:   pol.DispatchesSpan.Start,
			order: 0,
		})
	}
	for i := range pol.Calls {
		cr := &pol.Calls[i]
		items = append(items, formatItem{
			fn:    func() { w.formatCallRule("    ", cr) },
			pos:   cr.Span.Start,
			order: 1 + i,
		})
	}
	baseOrder := 1 + len(pol.Calls)
	for i := range pol.EventRules {
		rule := &pol.EventRules[i]
		items = append(items, formatItem{
			fn:    func() { w.formatPolicyEventRule(rule) },
			pos:   rule.Span.Start,
			order: baseOrder + i,
		})
	}
	for i := range pol.ContractRules {
		rule := &pol.ContractRules[i]
		items = append(items, formatItem{
			fn:    func() { w.formatPolicyContractRule(rule) },
			pos:   rule.Span.Start,
			order: baseOrder + len(pol.EventRules) + i,
		})
	}

	w.emitBlockItems(items, pol.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatPolicyEventRule(rule *PolicyEventRule) {
	header := "    on " + rule.Event.Name
	if rule.When != "" {
		header += " when " + strconv.Quote(rule.When)
	}
	w.line(header + " {")
	w.formatPolicyRuleBody(rule.Dispatches, rule.DispatchesSpan, rule.Calls, rule.Span.End)
}

func (w *formatter) formatPolicyContractRule(rule *PolicyContractRule) {
	header := "    on contract " + formatContractID(rule.Contract.ID)
	if rule.ViaACL != "" {
		header += " via " + strconv.Quote(rule.ViaACL)
	}
	if rule.When != "" {
		header += " when " + strconv.Quote(rule.When)
	}
	w.line(header + " {")
	w.formatPolicyRuleBody(rule.Dispatches, rule.DispatchesSpan, rule.Calls, rule.Span.End)
}

func (w *formatter) formatPolicyRuleBody(dispatches []IdentRef, dispatchesSpan Span, calls []CallRule, endPos Position) {
	items := make([]formatItem, 0, 1+len(calls))
	if len(dispatches) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("      dispatches " + joinIdentRefs(dispatches)) },
			pos:   dispatchesSpan.Start,
			order: 0,
		})
	}
	for i := range calls {
		cr := &calls[i]
		items = append(items, formatItem{
			fn:    func() { w.formatCallRule("      ", cr) },
			pos:   cr.Span.Start,
			order: 1 + i,
		})
	}
	w.emitBlockItems(items, endPos, "      ")
	w.line("    }")
}

func (w *formatter) formatScenario(sc *ScenarioDecl) {
	w.line("scenario " + strconv.Quote(sc.FlowKey) + " {")
	for _, fl := range sc.Flows {
		w.emitCommentsBeforePos(fl.Span.Start, "  ")
		w.formatScenarioFlow(fl)
	}
	w.emitCommentsBeforePos(sc.Span.End, "  ")
	w.line("}")
}

func (w *formatter) formatScenarioFlow(fl *ScenarioFlow) {
	header := "  flow " + fl.Context + "." + fl.Command.Name
	if fl.Actor.Name != "" {
		header += " by " + fl.Actor.Name
	}
	if fl.External.Name != "" {
		header += " from " + fl.External.Name
	}
	if fl.Noop {
		header += " -> noop"
	} else {
		header += " -> " + string(fl.Outcome)
	}

	if len(fl.Reaches) == 0 && len(fl.Publishes) == 0 && len(fl.Calls) == 0 &&
		!w.hasCommentsInRange(fl.Span.Start, fl.Span.End) {
		w.line(header)
		return
	}

	items := make([]formatItem, 0, 3)
	if len(fl.Reaches) > 0 {
		items = append(items, formatItem{
			fn: func() {
				parts := make([]string, len(fl.Reaches))
				for i := range fl.Reaches {
					q := &fl.Reaches[i]
					parts[i] = q.Context + "." + q.Name
				}
				w.line("    reaches " + strings.Join(parts, ", "))
			},
			pos:   fl.ReachesSpan.Start,
			order: 0,
		})
	}
	if len(fl.Publishes) > 0 {
		items = append(items, formatItem{
			fn: func() {
				parts := make([]string, len(fl.Publishes))
				for i, c := range fl.Publishes {
					parts[i] = formatContractID(c.ID)
				}
				w.line("    publishes " + strings.Join(parts, ", "))
			},
			pos:   fl.PublishesSpan.Start,
			order: 1,
		})
	}
	if len(fl.Calls) > 0 {
		items = append(items, formatItem{
			fn:    func() { w.line("    calls " + joinIdentRefs(fl.Calls)) },
			pos:   fl.CallsSpan.Start,
			order: 2,
		})
	}

	w.line(header + " {")
	w.emitBlockItems(items, fl.Span.End, "    ")
	w.line("  }")
}

func (w *formatter) formatFields(indent string, fields []FieldDecl, endPos Position) {
	w.line(indent + "fields {")
	innerIndent := indent + "  "
	for i := range fields {
		fd := &fields[i]
		w.emitCommentsBeforePos(fd.Span.Start, innerIndent)
		line := innerIndent + fd.Name + ": " + fd.Type
		if fd.Encrypt != nil {
			line += " " + formatEncryptAttr(fd.Encrypt)
		}
		if fd.Optional {
			line += " @optional"
		}
		if fd.Nullable {
			line += " @nullable"
		}
		w.line(line)
	}
	w.emitCommentsBeforePos(endPos, innerIndent)
	w.line(indent + "}")
}

func formatEncryptAttr(enc *EncryptSpec) string {
	if enc.ByField != "" {
		return fmt.Sprintf("@encrypt(%s, by: %s)", enc.Lifecycle, enc.ByField)
	}
	return fmt.Sprintf("@encrypt(%s)", enc.Lifecycle)
}

func joinIdentRefs(refs []IdentRef) string {
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = r.Name
	}
	return strings.Join(parts, ", ")
}

func formatContractID(id string) string {
	if isDottedIdent(id) {
		return id
	}
	return strconv.Quote(id)
}

func isDottedIdent(id string) bool {
	if id == "" {
		return false
	}
	for _, seg := range strings.Split(id, ".") {
		if seg == "" || strings.Contains(seg, "->") {
			return false
		}
		for i, r := range seg {
			if i == 0 {
				if !isIdentStart(r) {
					return false
				}
			} else if !isIdentContinue(r) {
				return false
			}
		}
	}
	return true
}
