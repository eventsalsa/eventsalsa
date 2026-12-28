// Package lint performs semantic DDD, versioning, hygiene, and cycle checks on .choreo workspaces.
package lint

import (
	"errors"
	"fmt"
	"sort"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

// Config configures semantic linting behavior.
type Config struct {
	BaseWorkspace *spec.Workspace
}

// Analyze inspects ws and returns sorted semantic diagnostics (CHOREO002–CHOREO106).
func Analyze(ws *spec.Workspace, cfg Config) ([]spec.Diagnostic, error) {
	if ws == nil {
		return nil, errors.New("choreo/lint: workspace cannot be nil")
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
	a.checkHygiene()
	a.checkScenarioCoverage()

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
		if diags[i].Code != diags[j].Code {
			return diags[i].Code < diags[j].Code
		}
		return diags[i].Message < diags[j].Message
	})
	return diags, nil
}

type wsIndex struct {
	actors                map[string]map[string]*spec.ActorDecl
	externals             map[string]map[string]*spec.ExternalDecl
	actorDispatchesCmd    map[string]map[string]map[string]bool
	externalDispatchesCmd map[string]map[string]map[string]bool
	actorDispatched       map[string]bool
	externalDispatched    map[string]bool
	actorHasDispatches    map[string]bool
	externalHasDispatches map[string]bool
	usedExternals         map[string]bool
	allExternals          map[string][]string
	aggs                  map[string]map[string]*spec.AggregateDecl
	projs                 map[string]map[string]*spec.ProjectionDecl
	cmds                  map[string]map[string]*spec.CommandDecl
	events                map[string]map[string][]*spec.EventDecl
	eventVer              map[string]map[string]*spec.EventDecl
	reactions             map[string]map[string][]*spec.ReactionDecl
	policies              map[string]map[string]*spec.PolicyDecl
	contracts             map[string]*spec.ContractDecl
	allEvents             map[string][]string
	allCmds               map[string][]string
	allProjs              map[string][]string
	allPols               map[string][]string
	published             map[string]bool
	dispatched            map[string]bool
}

func buildWorkspaceIndex(ws *spec.Workspace) *wsIndex {
	idx := &wsIndex{
		actors:                make(map[string]map[string]*spec.ActorDecl),
		externals:             make(map[string]map[string]*spec.ExternalDecl),
		actorDispatchesCmd:    make(map[string]map[string]map[string]bool),
		externalDispatchesCmd: make(map[string]map[string]map[string]bool),
		actorDispatched:       make(map[string]bool),
		externalDispatched:    make(map[string]bool),
		actorHasDispatches:    make(map[string]bool),
		externalHasDispatches: make(map[string]bool),
		usedExternals:         make(map[string]bool),
		allExternals:          make(map[string][]string),
		aggs:                  make(map[string]map[string]*spec.AggregateDecl),
		projs:                 make(map[string]map[string]*spec.ProjectionDecl),
		cmds:                  make(map[string]map[string]*spec.CommandDecl),
		events:                make(map[string]map[string][]*spec.EventDecl),
		eventVer:              make(map[string]map[string]*spec.EventDecl),
		reactions:             make(map[string]map[string][]*spec.ReactionDecl),
		policies:              make(map[string]map[string]*spec.PolicyDecl),
		contracts:             make(map[string]*spec.ContractDecl),
		allEvents:             make(map[string][]string),
		allCmds:               make(map[string][]string),
		allProjs:              make(map[string][]string),
		allPols:               make(map[string][]string),
		published:             make(map[string]bool),
		dispatched:            make(map[string]bool),
	}

	for bc, mc := range ws.Contexts {
		indexMergedContext(idx, bc, mc)
	}
	return idx
}

func indexMergedContext(idx *wsIndex, bc string, mc *spec.MergedContext) {
	idx.actors[bc] = make(map[string]*spec.ActorDecl)
	idx.externals[bc] = make(map[string]*spec.ExternalDecl)
	idx.actorDispatchesCmd[bc] = make(map[string]map[string]bool)
	idx.externalDispatchesCmd[bc] = make(map[string]map[string]bool)
	idx.aggs[bc] = make(map[string]*spec.AggregateDecl)
	idx.projs[bc] = make(map[string]*spec.ProjectionDecl)
	idx.cmds[bc] = make(map[string]*spec.CommandDecl)
	idx.events[bc] = make(map[string][]*spec.EventDecl)
	idx.eventVer[bc] = make(map[string]*spec.EventDecl)
	idx.reactions[bc] = make(map[string][]*spec.ReactionDecl)
	idx.policies[bc] = make(map[string]*spec.PolicyDecl)

	indexContextTriggers(idx, bc, mc)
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

func indexContextTriggers(idx *wsIndex, bc string, mc *spec.MergedContext) {
	for _, act := range mc.Actors {
		if _, exists := idx.actors[bc][act.Name]; !exists {
			idx.actors[bc][act.Name] = act
		}
		if idx.actorDispatchesCmd[bc][act.Name] == nil {
			idx.actorDispatchesCmd[bc][act.Name] = make(map[string]bool)
		}
		if len(act.Dispatches) > 0 {
			idx.actorHasDispatches[bc+"."+act.Name] = true
		}
		for _, d := range act.Dispatches {
			idx.actorDispatchesCmd[bc][act.Name][d.Name] = true
			idx.actorDispatched[bc+"."+d.Name] = true
		}
	}
	for _, ext := range mc.Externals {
		if _, exists := idx.externals[bc][ext.Name]; !exists {
			idx.externals[bc][ext.Name] = ext
			idx.allExternals[ext.Name] = append(idx.allExternals[ext.Name], bc)
		}
		if idx.externalDispatchesCmd[bc][ext.Name] == nil {
			idx.externalDispatchesCmd[bc][ext.Name] = make(map[string]bool)
		}
		if len(ext.Dispatches) > 0 {
			idx.externalHasDispatches[bc+"."+ext.Name] = true
		}
		for i := range ext.Dispatches {
			cmdName := ext.Dispatches[i].Command.Name
			idx.externalDispatchesCmd[bc][ext.Name][cmdName] = true
			idx.externalDispatched[bc+"."+cmdName] = true
		}
	}
}

func indexPoliciesAndReactions(idx *wsIndex, bc string, mc *spec.MergedContext) {
	for _, pol := range mc.Policies {
		idx.policies[bc][pol.Name] = pol
		idx.allPols[pol.Name] = append(idx.allPols[pol.Name], bc)
		for i := range pol.Calls {
			idx.usedExternals[bc+"."+pol.Calls[i].External.Name] = true
		}
		for _, d := range pol.Dispatches {
			idx.dispatched[bc+"."+d.Name] = true
		}
		for i := range pol.EventRules {
			for j := range pol.EventRules[i].Calls {
				idx.usedExternals[bc+"."+pol.EventRules[i].Calls[j].External.Name] = true
			}
			for _, d := range pol.EventRules[i].Dispatches {
				idx.dispatched[bc+"."+d.Name] = true
			}
		}
		for i := range pol.ContractRules {
			for j := range pol.ContractRules[i].Calls {
				idx.usedExternals[bc+"."+pol.ContractRules[i].Calls[j].External.Name] = true
			}
			for _, d := range pol.ContractRules[i].Dispatches {
				idx.dispatched[bc+"."+d.Name] = true
			}
		}
	}
	for _, rx := range mc.Reactions {
		idx.reactions[bc][rx.Event.Name] = append(idx.reactions[bc][rx.Event.Name], rx)
		for i := range rx.Publishes {
			idx.published[rx.Publishes[i].Contract.ID] = true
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
	a.checkTriggerDispatchDuplicates(mc)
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
	a.checkContractDuplicates(mc, seenContracts)
}

func (a *analyzer) checkTriggerDispatchDuplicates(mc *spec.MergedContext) {
	seenActorDispatches := make(map[string]map[string]bool)
	for _, act := range mc.Actors {
		seen := seenActorDispatches[act.Name]
		if seen == nil {
			seen = make(map[string]bool)
			seenActorDispatches[act.Name] = seen
		}
		for _, d := range act.Dispatches {
			if seen[d.Name] {
				a.addDiag("CHOREO002", spec.SeverityError, d.Span,
					"duplicate dispatch %q for actor %q in context %q", d.Name, act.Name, mc.Name)
			}
			seen[d.Name] = true
		}
	}
	seenExtDispatches := make(map[string]map[string]bool)
	for _, ext := range mc.Externals {
		seen := seenExtDispatches[ext.Name]
		if seen == nil {
			seen = make(map[string]bool)
			seenExtDispatches[ext.Name] = seen
		}
		for i := range ext.Dispatches {
			d := &ext.Dispatches[i].Command
			if seen[d.Name] {
				a.addDiag("CHOREO002", spec.SeverityError, d.Span,
					"duplicate dispatch %q for external system %q in context %q", d.Name, ext.Name, mc.Name)
			}
			seen[d.Name] = true
		}
	}
}

func (a *analyzer) checkContractDuplicates(mc *spec.MergedContext, seenContracts map[string]bool) {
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
	for _, ct := range mc.Contracts {
		a.checkFieldEncryptionRefs(bc, "contract", ct.ID, ct.Fields)
	}
	for _, ev := range mc.Events {
		if ev.Aggregate.Name != "" && a.idx.aggs[bc][ev.Aggregate.Name] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, ev.Aggregate.Span,
				"unknown aggregate %q on event %q in context %q", ev.Aggregate.Name, ev.Name, bc)
		}
		a.checkFieldEncryptionRefs(bc, "event", fmt.Sprintf("%s v%d", ev.Name, ev.Version), ev.Fields)
	}
	for _, pr := range mc.Projections {
		a.checkProjectionRefs(bc, pr)
	}
	for _, cmd := range mc.Commands {
		a.checkCommandRefs(bc, cmd)
	}
	for _, act := range mc.Actors {
		for i := range act.Dispatches {
			d := &act.Dispatches[i]
			if a.idx.cmds[bc][d.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, d, a.idx.allCmds[d.Name])
			}
		}
	}
	for _, ext := range mc.Externals {
		for i := range ext.Dispatches {
			d := &ext.Dispatches[i].Command
			if a.idx.cmds[bc][d.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, d, a.idx.allCmds[d.Name])
			}
		}
	}
	seenPublishes := make(map[string]map[publishRuleKey]bool)
	for _, rx := range mc.Reactions {
		a.checkReactionRefs(bc, rx, seenPublishes)
	}
	for _, pol := range mc.Policies {
		a.checkPolicyRefs(bc, pol)
	}
}

func (a *analyzer) checkFieldEncryptionRefs(bc, ownerKind, ownerName string, fields []spec.FieldDecl) {
	if len(fields) == 0 {
		return
	}
	byName := make(map[string]*spec.FieldDecl, len(fields))
	for i := range fields {
		f := &fields[i]
		if f.Name == "" {
			continue
		}
		if _, exists := byName[f.Name]; !exists {
			byName[f.Name] = f
		}
	}
	for i := range fields {
		f := &fields[i]
		if f.Encrypt == nil || f.Encrypt.ByField == "" {
			continue
		}
		sp := f.Encrypt.ByFieldSpan
		if sp.Start.Line == 0 {
			sp = f.Span
		}
		target := byName[f.Encrypt.ByField]
		if target == nil {
			a.addDiag("CHOREO003", spec.SeverityError, sp,
				"unknown @encrypt scope field %q on field %q of %s %q in context %q (must exist in the same fields block)",
				f.Encrypt.ByField, f.Name, ownerKind, ownerName, bc)
			continue
		}
		if target.Encrypt != nil {
			a.addDiag("CHOREO003", spec.SeverityError, sp,
				"@encrypt scope field %q on field %q of %s %q in context %q cannot itself be @encrypt",
				f.Encrypt.ByField, f.Name, ownerKind, ownerName, bc)
		}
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
			"projection %q cannot perform side-effecting %s; use a policy or context-level 'on' block instead", pr.Name, se.Statement)
	}
	for _, evRef := range pr.On {
		if len(a.idx.events[bc][evRef.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &evRef, a.idx.allEvents[evRef.Name])
		}
	}
}

func (a *analyzer) checkCommandRefs(bc string, cmd *spec.CommandDecl) {
	if cmd.Aggregate.Name != "" && a.idx.aggs[bc][cmd.Aggregate.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, cmd.Aggregate.Span,
			"unknown aggregate %q on command %q in context %q", cmd.Aggregate.Name, cmd.Name, bc)
	}
	for i := range cmd.SideEffects {
		se := &cmd.SideEffects[i]
		a.addDiag("CHOREO004", spec.SeverityError, se.Span,
			"command %q in context %q cannot call external system %q directly; emit an event and use a policy instead",
			cmd.Name, bc, se.External.Name)
	}
	for _, ref := range cmd.Emits {
		if len(a.idx.events[bc][ref.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &ref, a.idx.allEvents[ref.Name])
		}
	}
}

func (a *analyzer) checkPolicyRefs(bc string, pol *spec.PolicyDecl) {
	a.checkExternalCalls(bc, pol.Calls, fmt.Sprintf("policy %q", pol.Name))
	for _, d := range pol.Dispatches {
		if a.idx.cmds[bc][d.Name] == nil {
			a.reportMissingOrCrossBC("command", bc, &d, a.idx.allCmds[d.Name])
		}
	}
	type policyRuleKey struct {
		target string
		when   string
	}
	seenEvents := make(map[policyRuleKey]bool, len(pol.EventRules))
	for i := range pol.EventRules {
		er := &pol.EventRules[i]
		rk := policyRuleKey{target: er.Event.Name, when: er.When}
		if seenEvents[rk] {
			if er.When == "" {
				a.addDiag("CHOREO002", spec.SeverityError, er.Event.Span,
					"duplicate unguarded 'on %s' rule in policy %q", er.Event.Name, pol.Name)
			} else {
				a.addDiag("CHOREO002", spec.SeverityError, er.WhenSpan,
					"duplicate 'on %s when %q' rule in policy %q", er.Event.Name, er.When, pol.Name)
			}
		}
		seenEvents[rk] = true
		if len(a.idx.events[bc][er.Event.Name]) == 0 {
			a.reportMissingOrCrossBC("event", bc, &er.Event, a.idx.allEvents[er.Event.Name])
		}
		a.checkExternalCalls(bc, er.Calls, fmt.Sprintf("policy %q", pol.Name))
		for _, d := range er.Dispatches {
			if a.idx.cmds[bc][d.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, &d, a.idx.allCmds[d.Name])
			}
		}
	}
	seenContracts := make(map[policyRuleKey]bool, len(pol.ContractRules))
	for i := range pol.ContractRules {
		cr := &pol.ContractRules[i]
		rk := policyRuleKey{target: cr.Contract.ID, when: cr.When}
		if seenContracts[rk] {
			if cr.When == "" {
				a.addDiag("CHOREO002", spec.SeverityError, cr.Contract.Span,
					"duplicate unguarded 'on contract %s' rule in policy %q", cr.Contract.ID, pol.Name)
			} else {
				a.addDiag("CHOREO002", spec.SeverityError, cr.WhenSpan,
					"duplicate 'on contract %s when %q' rule in policy %q", cr.Contract.ID, cr.When, pol.Name)
			}
		}
		seenContracts[rk] = true
		if a.idx.contracts[cr.Contract.ID] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, cr.Contract.Span,
				"unknown contract %q in policy %q", cr.Contract.ID, pol.Name)
		}
		a.checkExternalCalls(bc, cr.Calls, fmt.Sprintf("policy %q", pol.Name))
		for _, d := range cr.Dispatches {
			if a.idx.cmds[bc][d.Name] == nil {
				a.reportMissingOrCrossBC("command", bc, &d, a.idx.allCmds[d.Name])
			}
		}
	}
}

func (a *analyzer) checkExternalCalls(bc string, calls []spec.CallRule, owner string) {
	for i := range calls {
		extRef := &calls[i].External
		if a.idx.externals[bc][extRef.Name] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, extRef.Span,
				"unknown external system %q called by %s in context %q (declare 'external %s' in context %q)",
				extRef.Name, owner, bc, extRef.Name, bc)
		}
	}
}

type publishRuleKey struct {
	contract string
	when     string
}

func (a *analyzer) checkReactionRefs(bc string, rx *spec.ReactionDecl, seenPublishes map[string]map[publishRuleKey]bool) {
	if len(a.idx.events[bc][rx.Event.Name]) == 0 {
		a.reportMissingOrCrossBC("event", bc, &rx.Event, a.idx.allEvents[rx.Event.Name])
	}
	for _, pr := range rx.Projects {
		if a.idx.projs[bc][pr.Name] == nil {
			a.reportMissingOrCrossBC("projection", bc, &pr, a.idx.allProjs[pr.Name])
		}
	}
	seen := seenPublishes[rx.Event.Name]
	if seen == nil {
		seen = make(map[publishRuleKey]bool, len(rx.Publishes))
		seenPublishes[rx.Event.Name] = seen
	}
	for i := range rx.Publishes {
		pub := &rx.Publishes[i]
		pk := publishRuleKey{contract: pub.Contract.ID, when: pub.When}
		if seen[pk] {
			if pub.When == "" {
				a.addDiag("CHOREO002", spec.SeverityError, pub.Contract.Span,
					"duplicate unguarded 'publishes %s' rule in reaction on %q", pub.Contract.ID, rx.Event.Name)
			} else {
				a.addDiag("CHOREO002", spec.SeverityError, pub.WhenSpan,
					"duplicate 'publishes %s when %q' rule in reaction on %q", pub.Contract.ID, pub.When, rx.Event.Name)
			}
		}
		seen[pk] = true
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
		for _, st := range sc.Steps {
			a.checkScenarioCommandRef(sc.FlowKey, st)
			a.checkScenarioActorRef(sc.FlowKey, st)
			a.checkScenarioExternalRef(sc.FlowKey, st)
			a.checkScenarioStepOutcome(sc.FlowKey, st)
			a.checkScenarioStepRules(sc.FlowKey, st)
		}
	}
}

func (a *analyzer) checkScenarioCommandRef(flowKey string, st *spec.ScenarioStep) {
	if a.ws.Contexts[st.Context] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, st.Command.Span,
			"unknown context %q in scenario %q", st.Context, flowKey)
		return
	}
	if a.idx.cmds[st.Context][st.Command.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, st.Command.Span,
			"unknown command %q in context %q (scenario %q)", st.Command.Name, st.Context, flowKey)
		return
	}
	hasActor := st.Actor.Name != ""
	hasExt := st.External.Name != ""
	if hasActor == hasExt {
		a.addDiag("CHOREO004", spec.SeverityError, st.Command.Span,
			"scenario %q step %s.%s must declare exactly one initiator ('by <Actor>' or 'from <External>')",
			flowKey, st.Context, st.Command.Name)
	}
}

func (a *analyzer) checkScenarioStepOutcome(flowKey string, st *spec.ScenarioStep) {
	if st.Noop || st.Outcome == choreo.OutcomeRejected {
		kind := string(st.Outcome)
		if st.Noop {
			kind = "noop"
		}
		if len(st.Emits) > 0 || len(st.Rules) > 0 {
			a.addDiag("CHOREO004", spec.SeverityError, st.Span,
				"scenario %q %s step %s.%s must not declare emitted events or downstream rules",
				flowKey, kind, st.Context, st.Command.Name)
		} else if st.HasBody {
			a.addDiag("CHOREO004", spec.SeverityError, st.Span,
				"scenario %q %s step %s.%s must not have a body block",
				flowKey, kind, st.Context, st.Command.Name)
		}
		return
	}
	if st.HasBody && len(st.Rules) == 0 {
		a.addDiag("CHOREO004", spec.SeverityError, st.Span,
			"scenario %q step %s.%s must not have an empty body block",
			flowKey, st.Context, st.Command.Name)
	}
	cmd := a.idx.cmds[st.Context][st.Command.Name]
	if cmd == nil {
		return
	}
	if len(st.Emits) > 0 {
		a.checkSelectedEmits(flowKey, st.Context, cmd, st.Emits)
		return
	}
	if len(cmd.Emits) > 1 {
		a.addDiag("CHOREO004", spec.SeverityError, st.Command.Span,
			"scenario %q step %s.%s emits multiple events; specify '-> <Event>' explicitly",
			flowKey, st.Context, st.Command.Name)
	}
}

func (a *analyzer) checkSelectedEmits(flowKey, bc string, cmd *spec.CommandDecl, selected []spec.IdentRef) {
	allowed := make(map[string]bool, len(cmd.Emits))
	for _, ev := range cmd.Emits {
		allowed[ev.Name] = true
	}
	seen := make(map[string]bool, len(selected))
	for _, ev := range selected {
		if seen[ev.Name] {
			a.addDiag("CHOREO002", spec.SeverityError, ev.Span,
				"duplicate emitted event %q for %s.%s in scenario %q", ev.Name, bc, cmd.Name, flowKey)
			continue
		}
		seen[ev.Name] = true
		if len(a.idx.events[bc][ev.Name]) == 0 {
			a.addDiag("CHOREO003", spec.SeverityError, ev.Span,
				"unknown event %s.%s in scenario %q", bc, ev.Name, flowKey)
		} else if !allowed[ev.Name] {
			a.addDiag("CHOREO004", spec.SeverityError, ev.Span,
				"command %s.%s does not emit event %q (scenario %q)", bc, cmd.Name, ev.Name, flowKey)
		}
	}
}

func (a *analyzer) checkScenarioStepRules(flowKey string, st *spec.ScenarioStep) {
	entryKey := st.Context + "." + st.Command.Name
	seenOutcome := make(map[string]bool)
	seenWhen := make(map[string]bool)

	for i := range st.Rules {
		r := &st.Rules[i]
		targetKey := r.Target.Context + "." + r.Target.Name
		if targetKey == entryKey {
			a.addDiag("CHOREO004", spec.SeverityError, r.TargetSpan,
				"scenario %q step %s cannot repeat entry command inside its own rule block", flowKey, entryKey)
			continue
		}
		if a.ws.Contexts[r.Target.Context] == nil {
			a.addDiag("CHOREO003", spec.SeverityError, r.TargetSpan,
				"unknown context %q in scenario %q", r.Target.Context, flowKey)
			continue
		}
		a.checkOneStepRule(flowKey, targetKey, r, seenOutcome, seenWhen)
	}
}

func (a *analyzer) checkOneStepRule(
	flowKey, targetKey string,
	r *spec.StepRule,
	seenOutcome, seenWhen map[string]bool,
) {
	if r.Kind == spec.StepRuleWhen {
		wk := targetKey + "#" + r.When
		if seenWhen[wk] {
			a.addDiag("CHOREO002", spec.SeverityError, r.WhenSpan,
				"duplicate 'when %q' rule for %s in scenario %q", r.When, targetKey, flowKey)
			return
		}
		seenWhen[wk] = true
	} else {
		if seenOutcome[targetKey] {
			a.addDiag("CHOREO002", spec.SeverityError, r.TargetSpan,
				"duplicate rule for %s in scenario %q", targetKey, flowKey)
			return
		}
		seenOutcome[targetKey] = true
	}

	cmd := a.idx.cmds[r.Target.Context][r.Target.Name]
	pol := a.idx.policies[r.Target.Context][r.Target.Name]
	ext := a.idx.externals[r.Target.Context][r.Target.Name]
	hasEvent := len(a.idx.events[r.Target.Context][r.Target.Name]) > 0
	reactions := a.idx.reactions[r.Target.Context][r.Target.Name]

	if r.Kind == spec.StepRuleWhen {
		a.checkWhenStepRule(flowKey, targetKey, r, cmd, pol, ext, hasEvent, reactions)
		return
	}

	switch {
	case cmd != nil:
		switch r.Kind {
		case spec.StepRuleEmits:
			a.checkSelectedEmits(flowKey, r.Target.Context, cmd, r.Emits)
		case spec.StepRuleRejected, spec.StepRuleNoop:
		case spec.StepRuleWhen:
		}
	case pol != nil:
		a.checkPolicyStepRule(flowKey, targetKey, pol, r)
	case ext != nil:
		if r.Kind != spec.StepRuleRejected {
			a.addDiag("CHOREO004", spec.SeverityError, r.Span,
				"external %s only supports '-> rejected' in scenario %q", targetKey, flowKey)
		}
	case hasEvent:
		a.addDiag("CHOREO004", spec.SeverityError, r.Span,
			"event %s only supports 'when \"...\"' in scenario %q", targetKey, flowKey)
	default:
		a.addDiag("CHOREO003", spec.SeverityError, r.TargetSpan,
			"unknown step rule target %s in scenario %q", targetKey, flowKey)
	}
}

func (a *analyzer) checkWhenStepRule(
	flowKey, targetKey string,
	r *spec.StepRule,
	cmd *spec.CommandDecl,
	pol *spec.PolicyDecl,
	ext *spec.ExternalDecl,
	hasEvent bool,
	reactions []*spec.ReactionDecl,
) {
	switch {
	case pol != nil && policyHasGuard(pol, r.When):
		return
	case hasEvent && eventHasPublishGuard(reactions, r.When):
		return
	case pol != nil:
		a.addDiag("CHOREO003", spec.SeverityError, r.WhenSpan,
			"unknown guard %q on policy %s in scenario %q", r.When, targetKey, flowKey)
	case hasEvent:
		a.addDiag("CHOREO003", spec.SeverityError, r.WhenSpan,
			"unknown guard %q on event %s in scenario %q", r.When, targetKey, flowKey)
	case cmd != nil:
		a.addDiag("CHOREO004", spec.SeverityError, r.Span,
			"command %s cannot use 'when' rule in scenario %q", targetKey, flowKey)
	case ext != nil:
		a.addDiag("CHOREO004", spec.SeverityError, r.Span,
			"external %s only supports '-> rejected' in scenario %q", targetKey, flowKey)
	default:
		a.addDiag("CHOREO003", spec.SeverityError, r.TargetSpan,
			"unknown step rule target %s in scenario %q", targetKey, flowKey)
	}
}

func policyHasGuard(pol *spec.PolicyDecl, guard string) bool {
	for i := range pol.EventRules {
		if pol.EventRules[i].When == guard {
			return true
		}
	}
	for i := range pol.ContractRules {
		if pol.ContractRules[i].When == guard {
			return true
		}
	}
	return false
}

func eventHasPublishGuard(reactions []*spec.ReactionDecl, guard string) bool {
	for _, rx := range reactions {
		for i := range rx.Publishes {
			if rx.Publishes[i].When == guard {
				return true
			}
		}
	}
	return false
}

func (a *analyzer) checkPolicyStepRule(flowKey, targetKey string, pol *spec.PolicyDecl, r *spec.StepRule) {
	switch r.Kind {
	case spec.StepRuleWhen:
		if !policyHasGuard(pol, r.When) {
			a.addDiag("CHOREO003", spec.SeverityError, r.WhenSpan,
				"unknown guard %q on policy %s in scenario %q", r.When, targetKey, flowKey)
		}
	case spec.StepRuleRejected:
		return
	default:
		a.addDiag("CHOREO004", spec.SeverityError, r.Span,
			"policy %s only supports '-> rejected' or 'when \"...\"' in scenario %q", targetKey, flowKey)
	}
}

func (a *analyzer) checkScenarioActorRef(flowKey string, st *spec.ScenarioStep) {
	if st.Actor.Name == "" || a.ws.Contexts[st.Context] == nil {
		return
	}
	if a.idx.actors[st.Context][st.Actor.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, st.Actor.Span,
			"unknown actor %q in context %q (scenario %q)", st.Actor.Name, st.Context, flowKey)
		return
	}
	if a.idx.cmds[st.Context][st.Command.Name] == nil {
		return
	}
	if a.idx.actorDispatchesCmd[st.Context][st.Actor.Name][st.Command.Name] {
		return
	}
	a.addDiag("CHOREO004", spec.SeverityError, st.Actor.Span,
		"scenario %q step %s.%s by %s is not permitted: actor %q does not dispatch %q in context %q",
		flowKey, st.Context, st.Command.Name, st.Actor.Name, st.Actor.Name, st.Command.Name, st.Context)
}

func (a *analyzer) checkScenarioExternalRef(flowKey string, st *spec.ScenarioStep) {
	if st.External.Name == "" || a.ws.Contexts[st.Context] == nil {
		return
	}
	if a.idx.externals[st.Context][st.External.Name] == nil {
		a.addDiag("CHOREO003", spec.SeverityError, st.External.Span,
			"unknown external system %q in context %q (scenario %q)", st.External.Name, st.Context, flowKey)
		return
	}
	if a.idx.cmds[st.Context][st.Command.Name] == nil {
		return
	}
	if a.idx.externalDispatchesCmd[st.Context][st.External.Name][st.Command.Name] {
		return
	}
	a.addDiag("CHOREO004", spec.SeverityError, st.External.Span,
		"scenario %q step %s.%s from %s is not permitted: external system %q does not dispatch %q in context %q",
		flowKey, st.Context, st.Command.Name, st.External.Name, st.External.Name, st.Command.Name, st.Context)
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
				a.addDiag("CHOREO006", spec.SeverityError, baseEv.NameSpan,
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
			a.addDiag("CHOREO006", spec.SeverityError, baseCt.NameSpan,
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
			a[i].Optional != b[i].Optional ||
			a[i].Nullable != b[i].Nullable ||
			!equalEncryptSpec(a[i].Encrypt, b[i].Encrypt) {
			return false
		}
	}
	return true
}

func equalEncryptSpec(a, b *spec.EncryptSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Lifecycle == b.Lifecycle && a.ByField == b.ByField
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
	bcs := make([]string, 0, len(a.ws.Contexts))
	for bc := range a.ws.Contexts {
		bcs = append(bcs, bc)
	}
	sort.Strings(bcs)

	for _, bc := range bcs {
		mc := a.ws.Contexts[bc]
		for _, ct := range mc.Contracts {
			ck := "ct:" + ct.ID
			if _, exists := spanOf[ck]; !exists {
				spanOf[ck] = ct.NameSpan
			}
		}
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
				ck := "ct:" + rx.Publishes[i].Contract.ID
				if _, exists := spanOf[ck]; !exists {
					spanOf[ck] = rx.Publishes[i].Contract.Span
				}
				adj[ek] = append(adj[ek], ck)
			}
		}
		for _, pol := range mc.Policies {
			addPolicyCausalEdges(bc, pol, adj, spanOf)
		}
	}
	for k := range adj {
		sort.Strings(adj[k])
	}
	return adj, spanOf
}

func addPolicyCausalEdges(bc string, pol *spec.PolicyDecl, adj map[string][]string, spanOf map[string]spec.Span) {
	pk := "pol:" + bc + "." + pol.Name
	spanOf[pk] = pol.NameSpan
	for _, d := range pol.Dispatches {
		adj[pk] = append(adj[pk], "cmd:"+bc+"."+d.Name)
	}
	// Key causal edges per (policy, event/contract, rule index) so independent
	// subscriptions (including multiple 'on ... when' rules) handled by the same
	// policy do not introduce false cycles across unrelated flows.
	for i := range pol.EventRules {
		er := &pol.EventRules[i]
		rk := fmt.Sprintf("pol:%s.%s#ev:%s#%d", bc, pol.Name, er.Event.Name, i)
		spanOf[rk] = pol.NameSpan
		ek := "ev:" + bc + "." + er.Event.Name
		if _, exists := spanOf[ek]; !exists {
			spanOf[ek] = er.Event.Span
		}
		adj[ek] = append(adj[ek], rk)
		for _, d := range er.Dispatches {
			adj[rk] = append(adj[rk], "cmd:"+bc+"."+d.Name)
		}
	}
	for i := range pol.ContractRules {
		cr := &pol.ContractRules[i]
		rk := fmt.Sprintf("pol:%s.%s#ct:%s#%d", bc, pol.Name, cr.Contract.ID, i)
		spanOf[rk] = pol.NameSpan
		ck := "ct:" + cr.Contract.ID
		if _, exists := spanOf[ck]; !exists {
			spanOf[ck] = cr.Contract.Span
		}
		adj[ck] = append(adj[ck], rk)
		for _, d := range cr.Dispatches {
			adj[rk] = append(adj[rk], "cmd:"+bc+"."+d.Name)
		}
	}
}

func (a *analyzer) checkHygiene() {
	for bc, mc := range a.ws.Contexts {
		a.checkContextHygiene(bc, mc)
	}
}

func (a *analyzer) checkContextHygiene(bc string, mc *spec.MergedContext) {
	a.checkTriggerHygiene(bc, mc)
	for _, cmd := range mc.Commands {
		a.checkCommandHygiene(bc, cmd)
	}
	for _, ct := range mc.Contracts {
		if !ct.Deprecated && !a.idx.published[ct.ID] {
			a.addDiag("CHOREO102", spec.SeverityWarning, ct.NameSpan,
				"contract %q is declared in context %q but never published", ct.ID, bc)
		}
		for i := range ct.Fields {
			f := &ct.Fields[i]
			if f.Encrypt != nil && f.Encrypt.Lifecycle == spec.EncryptErasable {
				sp := f.Encrypt.Span
				if sp.Start.Line == 0 {
					sp = f.Span
				}
				a.addDiag("CHOREO105", spec.SeverityWarning, sp,
					"contract %q field %q uses @encrypt(erasable): integration contracts cross bounded-context boundaries with stateless in-transit DEKs; prefer data minimization or explicit cross-context erasure coordination",
					ct.ID, f.Name)
			}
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

func (a *analyzer) checkTriggerHygiene(bc string, mc *spec.MergedContext) {
	seenActors := make(map[string]bool)
	for _, act := range mc.Actors {
		if seenActors[act.Name] {
			continue
		}
		seenActors[act.Name] = true
		if !a.idx.actorHasDispatches[bc+"."+act.Name] {
			a.addDiag("CHOREO102", spec.SeverityWarning, act.NameSpan,
				"actor %q in context %q dispatches no commands", act.Name, bc)
		}
	}
	seenExternals := make(map[string]bool)
	for _, ext := range mc.Externals {
		if seenExternals[ext.Name] {
			continue
		}
		seenExternals[ext.Name] = true
		key := bc + "." + ext.Name
		if !a.idx.externalHasDispatches[key] && !a.idx.usedExternals[key] {
			a.addDiag("CHOREO102", spec.SeverityWarning, ext.NameSpan,
				"external system %q in context %q is declared but never used (no dispatches and no policy calls)", ext.Name, bc)
		}
	}
}

func (a *analyzer) checkReactiveHygiene(bc string, mc *spec.MergedContext) {
	projEvents := make(map[string]map[string]bool, len(mc.Projections))
	for _, pr := range mc.Projections {
		for _, evRef := range pr.On {
			if projEvents[pr.Name] == nil {
				projEvents[pr.Name] = make(map[string]bool)
			}
			projEvents[pr.Name][evRef.Name] = true
		}
	}
	for _, rx := range mc.Reactions {
		if len(rx.Projects) > 0 && (len(rx.Publishes) > 0 || len(rx.Triggers) > 0) {
			a.addDiag("CHOREO104", spec.SeverityWarning, rx.Event.Span,
				"reaction on %q mixes read-model projections with side-effecting publishes/triggers; separate projection and policy blocks",
				rx.Event.Name)
		}
		for _, prRef := range rx.Projects {
			if projEvents[prRef.Name][rx.Event.Name] {
				a.addDiag("CHOREO104", spec.SeverityWarning, prRef.Span,
					"reaction on %q redundantly projects %q, which already declares 'on %s'",
					rx.Event.Name, prRef.Name, rx.Event.Name)
			}
		}
	}
	for _, pol := range mc.Policies {
		if len(pol.Dispatches) == 0 && len(pol.Calls) == 0 && len(pol.EventRules) == 0 && len(pol.ContractRules) == 0 {
			a.addDiag("CHOREO102", spec.SeverityWarning, pol.NameSpan,
				"policy %q in context %q declares no event or contract rules", pol.Name, bc)
		}
	}
}

func (a *analyzer) checkCommandHygiene(bc string, cmd *spec.CommandDecl) {
	if len(cmd.Emits) == 0 && len(cmd.Rejects) == 0 {
		a.addDiag("CHOREO102", spec.SeverityWarning, cmd.NameSpan,
			"command %q in context %q declares neither emits nor rejects", cmd.Name, bc)
	}
	key := bc + "." + cmd.Name
	if !a.idx.actorDispatched[key] && !a.idx.externalDispatched[key] && !a.idx.dispatched[key] {
		a.addDiag("CHOREO102", spec.SeverityWarning, cmd.NameSpan,
			"command %q in context %q is unreachable (not dispatched by any actor, external system, or policy)", cmd.Name, bc)
	}
}

type scenarioTriggerKind uint8

const (
	scenarioTriggerActor scenarioTriggerKind = iota + 1
	scenarioTriggerExternal
)

type scenarioTriggerKey struct {
	bc   string
	cmd  string
	name string
	kind scenarioTriggerKind
}

func (a *analyzer) checkScenarioCoverage() {
	if len(a.ws.Scenarios) == 0 {
		return
	}
	covered := a.collectCoveredTriggers()

	bcs := make([]string, 0, len(a.ws.Contexts))
	for bc := range a.ws.Contexts {
		bcs = append(bcs, bc)
	}
	sort.Strings(bcs)

	reported := make(map[scenarioTriggerKey]bool)
	for _, bc := range bcs {
		a.checkContextScenarioCoverage(bc, a.ws.Contexts[bc], covered, reported)
	}
}

func (a *analyzer) collectCoveredTriggers() map[scenarioTriggerKey]bool {
	covered := make(map[scenarioTriggerKey]bool)
	for _, sc := range a.ws.Scenarios {
		for _, st := range sc.Steps {
			if st.Actor.Name != "" {
				covered[scenarioTriggerKey{bc: st.Context, cmd: st.Command.Name, name: st.Actor.Name, kind: scenarioTriggerActor}] = true
			}
			if st.External.Name != "" {
				covered[scenarioTriggerKey{bc: st.Context, cmd: st.Command.Name, name: st.External.Name, kind: scenarioTriggerExternal}] = true
			}
		}
	}
	return covered
}

func (a *analyzer) checkContextScenarioCoverage(
	bc string,
	mc *spec.MergedContext,
	covered, reported map[scenarioTriggerKey]bool,
) {
	for _, act := range mc.Actors {
		for i := range act.Dispatches {
			a.reportUncoveredTrigger(bc, scenarioTriggerActor, act.Name, &act.Dispatches[i], covered, reported)
		}
	}
	for _, ext := range mc.Externals {
		for i := range ext.Dispatches {
			a.reportUncoveredTrigger(bc, scenarioTriggerExternal, ext.Name, &ext.Dispatches[i].Command, covered, reported)
		}
	}
}

func (a *analyzer) reportUncoveredTrigger(
	bc string,
	kind scenarioTriggerKind,
	name string,
	cmdRef *spec.IdentRef,
	covered, reported map[scenarioTriggerKey]bool,
) {
	if a.idx.cmds[bc][cmdRef.Name] == nil {
		return
	}
	tk := scenarioTriggerKey{bc: bc, cmd: cmdRef.Name, name: name, kind: kind}
	if reported[tk] || covered[tk] {
		return
	}
	reported[tk] = true
	label := "actor"
	if kind == scenarioTriggerExternal {
		label = "external"
	}
	a.addDiag("CHOREO106", spec.SeverityWarning, cmdRef.Span,
		"%s %q -> command %s.%s has no covering scenario step", label, name, bc, cmdRef.Name)
}
