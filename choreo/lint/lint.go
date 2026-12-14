// Package lint performs semantic DDD, versioning, encryption, and cycle checks on .choreo workspaces.
package lint

import (
	"fmt"
	"sort"

	"eventsalsa.dev/choreo/spec"
)

// Config configures semantic linting behavior.
type Config struct {
	BaseWorkspace *spec.Workspace
}

// Analyze inspects ws and returns sorted semantic diagnostics (CHOREO002–CHOREO104).
func Analyze(ws *spec.Workspace, cfg Config) []spec.Diagnostic {
	if ws == nil {
		return nil
	}
	a := &analyzer{
		ws:     ws,
		cfg:    cfg,
		idx:    buildWorkspaceIndex(ws),
		byCode: make([]spec.Diagnostic, 0),
	}

	a.checkDuplicates()
	a.checkReferencesAndCoupling()
	a.checkVersionChains()
	a.checkFrozenAndContractCompatibility()
	a.checkCausalCycles()
	a.checkSecurityAndHygiene()

	diags := a.byCode
	sort.Slice(diags, func(i, j int) bool {
		if diags[i].Span.File != diags[j].Span.File {
			return diags[i].Span.File < diags[j].Span.File
		}
		if diags[i].Span.Start.Line != diags[j].Span.Start.Line {
			return diags[i].Span.Start.Line < diags[j].Span.Start.Line
		}
		if diags[i].Span.Start.Column != diags[j].Span.Start.Column {
			return diags[i].Span.Start.Column < diags[j].Span.Start.Column
		}
		return diags[i].Code < diags[j].Code
	})
	return diags
}

type wsIndex struct {
	actors     map[string]*spec.ActorDecl
	aggs       map[string]map[string]*spec.AggregateDecl
	projs      map[string]map[string]*spec.ProjectionDecl
	cmds       map[string]map[string]*spec.CommandDecl
	events     map[string]map[string][]*spec.EventDecl
	eventVer   map[string]map[string]*spec.EventDecl
	policies   map[string]map[string]*spec.PolicyDecl
	reactors   map[string]map[string]*spec.ReactorDecl
	contracts  map[string]*spec.ContractDecl
	allEvents  map[string][]string
	allCmds    map[string][]string
	allProjs   map[string][]string
	allPols    map[string][]string
	published  map[string]bool
	dispatched map[string]bool
}

func buildWorkspaceIndex(ws *spec.Workspace) *wsIndex {
	idx := &wsIndex{
		actors:     make(map[string]*spec.ActorDecl, len(ws.Actors)),
		aggs:       make(map[string]map[string]*spec.AggregateDecl),
		projs:      make(map[string]map[string]*spec.ProjectionDecl),
		cmds:       make(map[string]map[string]*spec.CommandDecl),
		events:     make(map[string]map[string][]*spec.EventDecl),
		eventVer:   make(map[string]map[string]*spec.EventDecl),
		policies:   make(map[string]map[string]*spec.PolicyDecl),
		reactors:   make(map[string]map[string]*spec.ReactorDecl),
		contracts:  make(map[string]*spec.ContractDecl),
		allEvents:  make(map[string][]string),
		allCmds:    make(map[string][]string),
		allProjs:   make(map[string][]string),
		allPols:    make(map[string][]string),
		published:  make(map[string]bool),
		dispatched: make(map[string]bool),
	}

	for _, act := range ws.Actors {
		if _, exists := idx.actors[act.Name]; !exists {
			idx.actors[act.Name] = act
		}
	}
	for bc, mc := range ws.Contexts {
		indexMergedContext(idx, bc, mc)
	}
	return idx
}

func indexMergedContext(idx *wsIndex, bc string, mc *spec.MergedContext) {
	idx.aggs[bc] = make(map[string]*spec.AggregateDecl)
	idx.projs[bc] = make(map[string]*spec.ProjectionDecl)
	idx.cmds[bc] = make(map[string]*spec.CommandDecl)
	idx.events[bc] = make(map[string][]*spec.EventDecl)
	idx.eventVer[bc] = make(map[string]*spec.EventDecl)
	idx.policies[bc] = make(map[string]*spec.PolicyDecl)
	idx.reactors[bc] = make(map[string]*spec.ReactorDecl)

	for _, agg := range mc.Aggregates {
		idx.aggs[bc][agg.Name] = agg
	}
	for _, pr := range mc.Projections {
		idx.projs[bc][pr.Name] = pr
		idx.allProjs[pr.Name] = append(idx.allProjs[pr.Name], bc)
	}
	for _, ct := range mc.Contracts {
		idx.contracts[ct.ID] = ct
	}
	for _, ev := range mc.Events {
		idx.events[bc][ev.Name] = append(idx.events[bc][ev.Name], ev)
		idx.eventVer[bc][fmt.Sprintf("%s@v%d", ev.Name, ev.Version)] = ev
		idx.allEvents[ev.Name] = append(idx.allEvents[ev.Name], bc)
	}
	for _, cmd := range mc.Commands {
		idx.cmds[bc][cmd.Name] = cmd
		idx.allCmds[cmd.Name] = append(idx.allCmds[cmd.Name], bc)
	}
	indexPoliciesAndReactions(idx, bc, mc)
}

func indexPoliciesAndReactions(idx *wsIndex, bc string, mc *spec.MergedContext) {
	for _, pol := range mc.Policies {
		idx.policies[bc][pol.Name] = pol
		idx.allPols[pol.Name] = append(idx.allPols[pol.Name], bc)
		for _, d := range pol.Dispatches {
			idx.dispatched[bc+"."+d.Name] = true
		}
		for i := range pol.ContractRules {
			for _, d := range pol.ContractRules[i].Dispatches {
				idx.dispatched[bc+"."+d.Name] = true
			}
		}
	}
	for _, rx := range mc.Reactions {
		for i := range rx.Publishes {
			idx.published[rx.Publishes[i].Contract.ID] = true
		}
	}
	for _, r := range mc.Reactors {
		idx.reactors[bc][r.Name] = r
		for ri := range r.Rules {
			rule := &r.Rules[ri]
			for pi := range rule.Publishes {
				idx.published[rule.Publishes[pi].Contract.ID] = true
			}
			for _, d := range rule.Dispatches {
				idx.dispatched[bc+"."+d.Name] = true
			}
		}
	}
}

type analyzer struct {
	ws     *spec.Workspace
	cfg    Config
	idx    *wsIndex
	byCode []spec.Diagnostic
}

func (a *analyzer) addDiag(code string, sev spec.Severity, sp spec.Span, format string, args ...any) {
	a.byCode = append(a.byCode, spec.Diagnostic{
		Code:     code,
		Severity: sev,
		Message:  fmt.Sprintf(format, args...),
		Span:     sp,
	})
}

func (a *analyzer) checkDuplicates() {
	seenActors := make(map[string]bool, len(a.ws.Actors))
	for _, act := range a.ws.Actors {
		if seenActors[act.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, act.NameSpan, "duplicate actor %q", act.Name)
		}
		seenActors[act.Name] = true
	}
	seenContracts := make(map[string]bool)
	for _, mc := range a.ws.Contexts {
		a.checkContextDuplicates(mc, seenContracts)
	}
	seenScenarios := make(map[string]bool)
	for _, sc := range a.ws.Scenarios {
		if seenScenarios[sc.FlowKey] {
			a.addDiag("CHOREO002", spec.SeverityError, sc.NameSpan, "duplicate scenario %q", sc.FlowKey)
		}
		seenScenarios[sc.FlowKey] = true
	}
}

func (a *analyzer) checkContextDuplicates(mc *spec.MergedContext, seenContracts map[string]bool) {
	seenAgg := make(map[string]bool)
	for _, agg := range mc.Aggregates {
		if seenAgg[agg.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, agg.NameSpan,
				"duplicate aggregate %q in context %q", agg.Name, mc.Name)
		}
		seenAgg[agg.Name] = true
	}
	seenProj := make(map[string]bool)
	for _, pr := range mc.Projections {
		if seenProj[pr.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, pr.NameSpan,
				"duplicate projection %q in context %q", pr.Name, mc.Name)
		}
		seenProj[pr.Name] = true
	}
	seenCmd := make(map[string]bool)
	for _, cmd := range mc.Commands {
		if seenCmd[cmd.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, cmd.NameSpan,
				"duplicate command %q in context %q", cmd.Name, mc.Name)
		}
		seenCmd[cmd.Name] = true
		seenCmdActors := make(map[string]bool, len(cmd.Actors))
		for _, actRef := range cmd.Actors {
			if seenCmdActors[actRef.Name] {
				a.addDiag("CHOREO002", spec.SeverityError, actRef.Span,
					"duplicate actor %q on command %q", actRef.Name, cmd.Name)
			}
			seenCmdActors[actRef.Name] = true
		}
	}
	seenEv := make(map[string]bool)
	for _, ev := range mc.Events {
		k := fmt.Sprintf("%s@v%d", ev.Name, ev.Version)
		if seenEv[k] {
			a.addDiag("CHOREO002", spec.SeverityError, ev.NameSpan,
				"duplicate event %q v%d in context %q", ev.Name, ev.Version, mc.Name)
		}
		seenEv[k] = true
	}
	seenPol := make(map[string]bool)
	for _, pol := range mc.Policies {
		if seenPol[pol.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, pol.NameSpan,
				"duplicate policy %q in context %q", pol.Name, mc.Name)
		}
		seenPol[pol.Name] = true
	}
	a.checkReactorAndContractDuplicates(mc, seenContracts)
}

func (a *analyzer) checkReactorAndContractDuplicates(mc *spec.MergedContext, seenContracts map[string]bool) {
	seenRct := make(map[string]bool)
	for _, r := range mc.Reactors {
		if seenRct[r.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, r.NameSpan,
				"duplicate reactor %q in context %q", r.Name, mc.Name)
		}
		seenRct[r.Name] = true
	}
	for _, ct := range mc.Contracts {
		if seenContracts[ct.ID] {
			a.addDiag("CHOREO002", spec.SeverityError, ct.NameSpan,
				"duplicate contract declaration %q", ct.ID)
		}
		seenContracts[ct.ID] = true
	}
}

func (a *analyzer) checkReferencesAndCoupling() {
	for bc, mc := range a.ws.Contexts {
		a.checkContextRefs(bc, mc)
	}
	a.checkScenarioRefs()
}

func (a *analyzer) checkContextRefs(bc string, mc *spec.MergedContext) {
	for _, ev := range mc.Events {
		if ev.Aggregate.Name != "" && a.idx.aggs[bc][ev.Aggregate.Name] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, ev.Aggregate.Span,
				"unknown aggregate %q on event %q in context %q", ev.Aggregate.Name, ev.Name, bc)
		}
	}
	for _, pr := range mc.Projections {
		a.checkProjectionRefs(bc, pr)
	}
	for _, cmd := range mc.Commands {
		a.checkCommandRefs(bc, cmd)
	}
	for _, rx := range mc.Reactions {
		a.checkReactionRefs(bc, rx)
	}
	for _, r := range mc.Reactors {
		a.checkReactorRefs(bc, r)
	}
	for _, pol := range mc.Policies {
		a.checkPolicyRefs(bc, pol)
	}
}

func (a *analyzer) checkProjectionRefs(bc string, pr *spec.ProjectionDecl) {
	for i := range pr.SideEffects {
		se := &pr.SideEffects[i]
		if se.CrossBC != "" {
			a.addDiag("CHOREO004", spec.SeverityError, se.Span,
				"projection %q in context %q cannot subscribe to foreign context %q event", pr.Name, bc, se.CrossBC)
			continue
		}
		a.addDiag("CHOREO004", spec.SeverityError, se.Span,
			"projection %q cannot perform side-effecting %s; use a reactor block instead", pr.Name, se.Statement)
	}
	for _, evRef := range pr.On {
		if len(a.idx.events[bc][evRef.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &evRef, a.idx.allEvents[evRef.Name])
		}
	}
}

func (a *analyzer) checkReactorRefs(bc string, r *spec.ReactorDecl) {
	for ri := range r.Rules {
		rule := &r.Rules[ri]
		if len(a.idx.events[bc][rule.Event.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &rule.Event, a.idx.allEvents[rule.Event.Name])
		}
		for _, projRef := range rule.Projects {
			a.addDiag("CHOREO004", spec.SeverityError, projRef.Span,
				"reactor %q cannot project read model %q directly; declare 'on %s' inside a projection block instead",
				r.Name, projRef.Name, rule.Event.Name)
		}
		a.checkPublishRefs(bc, fmt.Sprintf("reactor %q on %q", r.Name, rule.Event.Name), rule.Publishes)
		for _, trig := range rule.Triggers {
			if a.idx.policies[bc][trig.Name] == nil {
				a.reportMissingOrCrossBC("policy", bc, &trig, a.idx.allPols[trig.Name])
			}
		}
		for _, disp := range rule.Dispatches {
			if a.idx.cmds[bc][disp.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, &disp, a.idx.allCmds[disp.Name])
			}
		}
	}
}

func (a *analyzer) checkCommandRefs(bc string, cmd *spec.CommandDecl) {
	if cmd.Aggregate.Name != "" && a.idx.aggs[bc][cmd.Aggregate.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, cmd.Aggregate.Span,
			"unknown aggregate %q on command %q in context %q", cmd.Aggregate.Name, cmd.Name, bc)
	}
	if !cmd.Public && len(cmd.Actors) > 0 {
		a.addDiag("CHOREO004", spec.SeverityError, cmd.Actors[0].Span,
			"internal command %q in context %q cannot declare actors (only public commands accept 'by ...')", cmd.Name, bc)
	}
	for _, actRef := range cmd.Actors {
		if a.idx.actors[actRef.Name] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, actRef.Span,
				"unknown actor %q on command %q (declare 'actor %s' at top level)", actRef.Name, cmd.Name, actRef.Name)
		}
	}
	for _, ref := range cmd.Emits {
		if len(a.idx.events[bc][ref.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &ref, a.idx.allEvents[ref.Name])
		}
	}
}

func (a *analyzer) checkPolicyRefs(bc string, pol *spec.PolicyDecl) {
	for _, d := range pol.Dispatches {
		if a.idx.cmds[bc][d.Name] == nil {
			a.reportMissingOrCrossBC("command", bc, &d, a.idx.allCmds[d.Name])
		}
	}
	for i := range pol.ContractRules {
		cr := &pol.ContractRules[i]
		if a.idx.contracts[cr.Contract.ID] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, cr.Contract.Span,
				"unknown contract %q in policy %q", cr.Contract.ID, pol.Name)
		}
		for _, d := range cr.Dispatches {
			if a.idx.cmds[bc][d.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, &d, a.idx.allCmds[d.Name])
			}
		}
	}
}

func (a *analyzer) checkReactionRefs(bc string, rx *spec.ReactionDecl) {
	if len(a.idx.events[bc][rx.Event.Name]) == 0 {
		a.reportMissingOrCrossBC("event", bc, &rx.Event, a.idx.allEvents[rx.Event.Name])
	}
	for _, pr := range rx.Projects {
		if a.idx.projs[bc][pr.Name] == nil {
			a.reportMissingOrCrossBC("projection", bc, &pr, a.idx.allProjs[pr.Name])
		}
	}
	a.checkPublishRefs(bc, fmt.Sprintf("reaction on %q", rx.Event.Name), rx.Publishes)
	for _, trig := range rx.Triggers {
		if a.idx.policies[bc][trig.Name] == nil {
			a.reportMissingOrCrossBC("policy", bc, &trig, a.idx.allPols[trig.Name])
		}
	}
}

func (a *analyzer) checkPublishRefs(bc, owner string, publishes []spec.PublishRule) {
	for i := range publishes {
		pub := &publishes[i]
		ct := a.idx.contracts[pub.Contract.ID]
		if ct == nil {
			a.addDiag("CHOREO003", spec.SeverityError, pub.Contract.Span,
				"unknown contract %q published by %s", pub.Contract.ID, owner)
		} else if ct.Context != bc {
			a.addDiag("CHOREO004", spec.SeverityError, pub.Contract.Span,
				"context %q cannot publish contract %q owned by context %q", bc, ct.ID, ct.Context)
		}
	}
}

func (a *analyzer) reportMissingOrCrossBC(kind, bc string, ref *spec.IdentRef, otherBCs []string) {
	for _, other := range otherBCs {
		if other != bc {
			a.addDiag("CHOREO004", spec.SeverityError, ref.Span,
				"context %q cannot reference %s %q from context %q directly (use an integration contract)",
				bc, kind, ref.Name, other)
			return
		}
	}
	a.addDiag("CHOREO003", spec.SeverityError, ref.Span,
		"unknown %s %q in context %q", kind, ref.Name, bc)
}

func (a *analyzer) checkScenarioRefs() {
	for _, sc := range a.ws.Scenarios {
		for _, fl := range sc.Flows {
			if a.ws.Contexts[fl.Context] == nil {
				a.addDiag("CHOREO003", spec.SeverityError, fl.Command.Span,
					"unknown context %q in scenario %q", fl.Context, sc.FlowKey)
			} else if a.idx.cmds[fl.Context][fl.Command.Name] == nil {
				a.addDiag("CHOREO003", spec.SeverityError, fl.Command.Span,
					"unknown command %q in context %q (scenario %q)", fl.Command.Name, fl.Context, sc.FlowKey)
			}
			a.checkScenarioActorRef(sc.FlowKey, fl)
			for i := range fl.Reaches {
				reqEv := &fl.Reaches[i]
				if a.ws.Contexts[reqEv.Context] == nil || len(a.idx.events[reqEv.Context][reqEv.Name]) == 0 {
					a.addDiag("CHOREO003", spec.SeverityError, reqEv.Span,
						"unknown reached event %s.%s in scenario %q", reqEv.Context, reqEv.Name, sc.FlowKey)
				}
			}
			for _, reqPub := range fl.Publishes {
				if a.idx.contracts[reqPub.ID] == nil {
					a.addDiag("CHOREO003", spec.SeverityError, reqPub.Span,
						"unknown published contract %q in scenario %q", reqPub.ID, sc.FlowKey)
				}
			}
		}
	}
}

func (a *analyzer) checkScenarioActorRef(flowKey string, fl *spec.ScenarioFlow) {
	if fl.Actor.Name == "" {
		return
	}
	if a.idx.actors[fl.Actor.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, fl.Actor.Span,
			"unknown actor %q in scenario %q (declare 'actor %s' at top level)", fl.Actor.Name, flowKey, fl.Actor.Name)
		return
	}
	if a.ws.Contexts[fl.Context] == nil {
		return
	}
	cmd := a.idx.cmds[fl.Context][fl.Command.Name]
	if cmd == nil || len(cmd.Actors) == 0 {
		return
	}
	for _, declared := range cmd.Actors {
		if declared.Name == fl.Actor.Name {
			return
		}
	}
	a.addDiag("CHOREO003", spec.SeverityError, fl.Actor.Span,
		"scenario %q references actor %q which is not listed on command %s.%s",
		flowKey, fl.Actor.Name, fl.Context, fl.Command.Name)
}

func (a *analyzer) checkVersionChains() {
	for bc, evMap := range a.idx.events {
		for evName, list := range evMap {
			for _, ev := range list {
				if ev.UpcastsVersion > 0 {
					if ev.UpcastsVersion >= ev.Version {
						a.addDiag("CHOREO005", spec.SeverityError, ev.Span,
							"event %s v%d cannot upcast newer/equal version v%d", evName, ev.Version, ev.UpcastsVersion)
					} else if a.idx.eventVer[bc][fmt.Sprintf("%s@v%d", evName, ev.UpcastsVersion)] == nil {
						a.addDiag("CHOREO005", spec.SeverityError, ev.Span,
							"event %s v%d upcasts missing version v%d", evName, ev.Version, ev.UpcastsVersion)
					}
					continue
				}
				if ev.Version > 1 && hasEarlierVersion(list, ev.Version) {
					a.addDiag("CHOREO005", spec.SeverityError, ev.Span,
						"event %s v%d must declare 'upcasts v%d' when earlier versions exist",
						evName, ev.Version, ev.Version-1)
				}
			}
		}
	}
}

func hasEarlierVersion(list []*spec.EventDecl, ver int) bool {
	for _, cand := range list {
		if cand.Version < ver {
			return true
		}
	}
	return false
}

func (a *analyzer) checkFrozenAndContractCompatibility() {
	if a.cfg.BaseWorkspace == nil {
		return
	}
	baseIdx := buildWorkspaceIndex(a.cfg.BaseWorkspace)

	for bc, mc := range a.cfg.BaseWorkspace.Contexts {
		for _, baseEv := range mc.Events {
			headEv := a.idx.eventVer[bc][fmt.Sprintf("%s@v%d", baseEv.Name, baseEv.Version)]
			frozen := baseEv.Frozen || (headEv != nil && headEv.Frozen)
			if !frozen {
				continue
			}
			if headEv == nil {
				a.addDiag("CHOREO006", spec.SeverityError, spec.Span{File: mc.Name},
					"frozen event %s v%d in context %q was removed", baseEv.Name, baseEv.Version, bc)
				continue
			}
			if !equalFields(baseEv.Fields, headEv.Fields) {
				a.addDiag("CHOREO006", spec.SeverityError, headEv.NameSpan,
					"frozen event %s v%d in context %q mutated fields (add a v%d event instead)",
					headEv.Name, headEv.Version, bc, headEv.Version+1)
			}
		}
	}

	for id, baseCt := range baseIdx.contracts {
		if baseCt.Deprecated {
			continue
		}
		if a.idx.contracts[id] == nil {
			a.addDiag("CHOREO006", spec.SeverityError, spec.Span{},
				"published contract %q from baseline was removed without deprecation", id)
		}
	}
}

func equalFields(a, b []spec.FieldDecl) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name ||
			a[i].Type != b[i].Type ||
			a[i].PII != b[i].PII ||
			a[i].BlindIndex != b[i].BlindIndex ||
			a[i].Optional != b[i].Optional ||
			a[i].Nullable != b[i].Nullable {
			return false
		}
	}
	return true
}

func (a *analyzer) checkCausalCycles() {
	adj, spanOf := a.buildCausalGraph()

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(adj))
	reported := make(map[string]bool)

	keys := make([]string, 0, len(adj))
	for k := range adj {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var dfs func(u string)
	dfs = func(u string) {
		state[u] = visiting
		for _, v := range adj[u] {
			if state[v] == visiting && !reported[v] {
				reported[v] = true
				a.addDiag("CHOREO007", spec.SeverityError, spanOf[v],
					"unbounded causal cycle detected involving %s", v)
			} else if state[v] == unvisited {
				dfs(v)
			}
		}
		state[u] = visited
	}
	for _, k := range keys {
		if state[k] == unvisited {
			dfs(k)
		}
	}
}

func (a *analyzer) buildCausalGraph() (adj map[string][]string, spanOf map[string]spec.Span) {
	adj = make(map[string][]string)
	spanOf = make(map[string]spec.Span)
	for bc, mc := range a.ws.Contexts {
		for _, cmd := range mc.Commands {
			ck := "cmd:" + bc + "." + cmd.Name
			spanOf[ck] = cmd.NameSpan
			for _, em := range cmd.Emits {
				adj[ck] = append(adj[ck], "ev:"+bc+"."+em.Name)
			}
		}
		for _, rx := range mc.Reactions {
			ek := "ev:" + bc + "." + rx.Event.Name
			spanOf[ek] = rx.Event.Span
			for _, trig := range rx.Triggers {
				adj[ek] = append(adj[ek], "pol:"+bc+"."+trig.Name)
			}
			for i := range rx.Publishes {
				adj[ek] = append(adj[ek], "ct:"+rx.Publishes[i].Contract.ID)
			}
		}
		for _, r := range mc.Reactors {
			addReactorCausalEdges(bc, r, adj, spanOf)
		}
		for _, pol := range mc.Policies {
			pk := "pol:" + bc + "." + pol.Name
			spanOf[pk] = pol.NameSpan
			for _, d := range pol.Dispatches {
				adj[pk] = append(adj[pk], "cmd:"+bc+"."+d.Name)
			}
			for i := range pol.ContractRules {
				cr := &pol.ContractRules[i]
				ck := "ct:" + cr.Contract.ID
				adj[ck] = append(adj[ck], pk)
				for _, d := range cr.Dispatches {
					adj[pk] = append(adj[pk], "cmd:"+bc+"."+d.Name)
				}
			}
		}
	}
	return adj, spanOf
}

func addReactorCausalEdges(bc string, r *spec.ReactorDecl, adj map[string][]string, spanOf map[string]spec.Span) {
	for ri := range r.Rules {
		rule := &r.Rules[ri]
		// Key causal edges per (reactor, event) rule so independent event handlers
		// on the same reactor do not introduce false cycles across unrelated events.
		rk := fmt.Sprintf("rct:%s.%s#%s", bc, r.Name, rule.Event.Name)
		spanOf[rk] = r.NameSpan
		ek := "ev:" + bc + "." + rule.Event.Name
		if _, exists := spanOf[ek]; !exists {
			spanOf[ek] = rule.Event.Span
		}
		adj[ek] = append(adj[ek], rk)
		for _, trig := range rule.Triggers {
			adj[rk] = append(adj[rk], "pol:"+bc+"."+trig.Name)
		}
		for pi := range rule.Publishes {
			adj[rk] = append(adj[rk], "ct:"+rule.Publishes[pi].Contract.ID)
		}
		for _, d := range rule.Dispatches {
			adj[rk] = append(adj[rk], "cmd:"+bc+"."+d.Name)
		}
	}
}

func (a *analyzer) checkSecurityAndHygiene() {
	for bc, mc := range a.ws.Contexts {
		a.checkContextSecurityAndHygiene(bc, mc)
	}
}

func (a *analyzer) checkContextSecurityAndHygiene(bc string, mc *spec.MergedContext) {
	for _, ev := range mc.Events {
		if eventHasSensitiveFields(ev) && !a.aggregateHasCryptoShred(bc, mc, ev.Aggregate.Name) {
			a.addDiag("CHOREO101", spec.SeverityWarning, ev.NameSpan,
				"event %q contains @pii/@blind_index fields without aggregate crypto_shred protection", ev.Name)
		}
	}
	for _, cmd := range mc.Commands {
		a.checkCommandHygiene(bc, cmd)
	}
	for _, ct := range mc.Contracts {
		if !a.idx.published[ct.ID] {
			a.addDiag("CHOREO102", spec.SeverityWarning, ct.NameSpan,
				"contract %q is declared in context %q but never published", ct.ID, bc)
		}
	}
	for _, pol := range mc.Policies {
		for i := range pol.ContractRules {
			cr := &pol.ContractRules[i]
			if ct := a.idx.contracts[cr.Contract.ID]; ct != nil && ct.Deprecated {
				a.addDiag("CHOREO103", spec.SeverityWarning, cr.Contract.Span,
					"policy %q subscribes to deprecated contract %q", pol.Name, ct.ID)
			}
		}
	}
	a.checkReactiveHygiene(bc, mc)
}

func (a *analyzer) checkReactiveHygiene(bc string, mc *spec.MergedContext) {
	for _, rx := range mc.Reactions {
		if len(rx.Projects) > 0 && (len(rx.Publishes) > 0 || len(rx.Triggers) > 0) {
			a.addDiag("CHOREO104", spec.SeverityWarning, rx.Event.Span,
				"reaction on %q mixes read-model projections with side-effecting publishes/triggers; separate projection.on and reactor blocks",
				rx.Event.Name)
		}
	}
	for _, r := range mc.Reactors {
		if len(r.Rules) == 0 {
			a.addDiag("CHOREO102", spec.SeverityWarning, r.NameSpan,
				"reactor %q in context %q declares no event handlers", r.Name, bc)
		}
	}
}

func (a *analyzer) checkCommandHygiene(bc string, cmd *spec.CommandDecl) {
	if len(cmd.Emits) == 0 && len(cmd.Rejects) == 0 {
		a.addDiag("CHOREO102", spec.SeverityWarning, cmd.NameSpan,
			"command %q in context %q declares neither emits nor rejects", cmd.Name, bc)
	}
	if !cmd.Public && !a.idx.dispatched[bc+"."+cmd.Name] {
		a.addDiag("CHOREO102", spec.SeverityWarning, cmd.NameSpan,
			"internal command %q in context %q is never dispatched by any policy", cmd.Name, bc)
	}
	if len(a.ws.Actors) > 0 && cmd.Public && len(cmd.Actors) == 0 {
		a.addDiag("CHOREO102", spec.SeverityWarning, cmd.NameSpan,
			"public command %q in context %q omits 'by <Actor>'", cmd.Name, bc)
	}
}

func eventHasSensitiveFields(ev *spec.EventDecl) bool {
	for i := range ev.Fields {
		if ev.Fields[i].PII || ev.Fields[i].BlindIndex {
			return true
		}
	}
	return false
}

func (a *analyzer) aggregateHasCryptoShred(bc string, mc *spec.MergedContext, aggName string) bool {
	if aggName != "" {
		agg := a.idx.aggs[bc][aggName]
		return agg != nil && agg.CryptoShredField != ""
	}
	if len(mc.Aggregates) == 1 {
		return mc.Aggregates[0].CryptoShredField != ""
	}
	return false
}
