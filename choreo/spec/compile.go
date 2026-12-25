package spec

import (
	"errors"
	"fmt"
	"sort"

	"eventsalsa.dev/choreo"
)

type subscriberRef struct {
	bc     string
	policy *PolicyDecl
	rule   PolicyContractRule
}

type policyEventRuleRef struct {
	policy *PolicyDecl
	rule   PolicyEventRule
}

type compiler struct {
	ws       *Workspace
	idx      *specIndex
	raw      []choreo.RawNode
	traceSeq int
	stepSeq  int
}

func (c *compiler) emitCall(traceID, flowKey, polID, bc, polName string, cr *CallRule) {
	aclName := cr.ViaACL
	if aclName == "" {
		aclName = cr.External.Name + " Outbound ACL"
	}
	outID := c.nextStepID()
	c.raw = append(c.raw,
		choreo.RawNode{
			ID:           outID,
			ParentID:     polID,
			TraceID:      traceID,
			FlowKey:      flowKey,
			BC:           bc,
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryOutboundACL,
			Name:         aclName,
			External:     cr.External.Name,
			Mapping:      fmt.Sprintf("%s.%s -> %s", bc, polName, cr.External.Name),
			Outcome:      choreo.OutcomeSucceeded,
		},
		choreo.RawNode{
			ID:       c.nextStepID(),
			ParentID: outID,
			TraceID:  traceID,
			FlowKey:  flowKey,
			BC:       "",
			Kind:     choreo.KindExternal,
			Name:     cr.External.Name,
			Outcome:  choreo.OutcomeSucceeded,
		},
	)
}

type cmdExternalSource struct {
	name   string
	viaACL string
}

type specIndex struct {
	cmds            map[string]map[string]*CommandDecl
	cmdActors       map[string][]string
	cmdExternals    map[string][]cmdExternalSource
	projs           map[string]map[string]*ProjectionDecl
	projSubscribers map[string]map[string][]*ProjectionDecl
	reactions       map[string]map[string][]*ReactionDecl
	policyEvents    map[string]map[string][]policyEventRuleRef
	policies        map[string]map[string]*PolicyDecl
	contracts       map[string]*ContractDecl
	subscribers     map[string][]subscriberRef
}

func buildIndex(ws *Workspace) *specIndex {
	idx := &specIndex{
		cmds:            make(map[string]map[string]*CommandDecl, len(ws.Contexts)),
		cmdActors:       make(map[string][]string),
		cmdExternals:    make(map[string][]cmdExternalSource),
		projs:           make(map[string]map[string]*ProjectionDecl, len(ws.Contexts)),
		projSubscribers: make(map[string]map[string][]*ProjectionDecl, len(ws.Contexts)),
		reactions:       make(map[string]map[string][]*ReactionDecl, len(ws.Contexts)),
		policyEvents:    make(map[string]map[string][]policyEventRuleRef, len(ws.Contexts)),
		policies:        make(map[string]map[string]*PolicyDecl, len(ws.Contexts)),
		contracts:       make(map[string]*ContractDecl),
		subscribers:     make(map[string][]subscriberRef),
	}
	for bc, mc := range ws.Contexts {
		idx.cmds[bc] = make(map[string]*CommandDecl, len(mc.Commands))
		for _, c := range mc.Commands {
			idx.cmds[bc][c.Name] = c
		}
		indexContextDispatchers(idx, bc, mc)
		idx.projs[bc] = make(map[string]*ProjectionDecl, len(mc.Projections))
		idx.projSubscribers[bc] = make(map[string][]*ProjectionDecl)
		for _, pr := range mc.Projections {
			idx.projs[bc][pr.Name] = pr
			for _, evRef := range pr.On {
				idx.projSubscribers[bc][evRef.Name] = append(idx.projSubscribers[bc][evRef.Name], pr)
			}
		}
		idx.reactions[bc] = make(map[string][]*ReactionDecl)
		for _, rx := range mc.Reactions {
			idx.reactions[bc][rx.Event.Name] = append(idx.reactions[bc][rx.Event.Name], rx)
		}
		idx.policyEvents[bc] = make(map[string][]policyEventRuleRef)
		idx.policies[bc] = make(map[string]*PolicyDecl, len(mc.Policies))
		for _, pol := range mc.Policies {
			idx.policies[bc][pol.Name] = pol
			for i := range pol.EventRules {
				er := pol.EventRules[i]
				idx.policyEvents[bc][er.Event.Name] = append(idx.policyEvents[bc][er.Event.Name], policyEventRuleRef{
					policy: pol,
					rule:   er,
				})
			}
			for i := range pol.ContractRules {
				cr := pol.ContractRules[i]
				idx.subscribers[cr.Contract.ID] = append(idx.subscribers[cr.Contract.ID], subscriberRef{
					bc:     bc,
					policy: pol,
					rule:   cr,
				})
			}
		}
		for _, ct := range mc.Contracts {
			idx.contracts[ct.ID] = ct
		}
	}
	return idx
}

func indexContextDispatchers(idx *specIndex, bc string, mc *MergedContext) {
	actorSets := make(map[string]map[string]bool)
	for _, act := range mc.Actors {
		for _, d := range act.Dispatches {
			k := bc + "." + d.Name
			if actorSets[k] == nil {
				actorSets[k] = make(map[string]bool)
			}
			actorSets[k][act.Name] = true
		}
	}
	for k, set := range actorSets {
		names := make([]string, 0, len(set))
		for name := range set {
			names = append(names, name)
		}
		sort.Strings(names)
		idx.cmdActors[k] = names
	}

	extMaps := make(map[string]map[string]cmdExternalSource)
	for _, ext := range mc.Externals {
		for i := range ext.Dispatches {
			d := &ext.Dispatches[i]
			k := bc + "." + d.Command.Name
			if extMaps[k] == nil {
				extMaps[k] = make(map[string]cmdExternalSource)
			}
			prev, exists := extMaps[k][ext.Name]
			if !exists || (prev.viaACL == "" && d.ViaACL != "") {
				extMaps[k][ext.Name] = cmdExternalSource{name: ext.Name, viaACL: d.ViaACL}
			}
		}
	}
	for k, m := range extMaps {
		sources := make([]cmdExternalSource, 0, len(m))
		for _, src := range m {
			sources = append(sources, src)
		}
		sort.Slice(sources, func(i, j int) bool { return sources[i].name < sources[j].name })
		idx.cmdExternals[k] = sources
	}
}

type initiatorKind uint8

const (
	initiatorUnspecified initiatorKind = iota
	initiatorActor
	initiatorExternal
)

type entryKey struct {
	bc   string
	cmd  string
	name string
	kind initiatorKind
}

func markCoveredEntry(covered map[entryKey]bool, fl *ScenarioFlow) {
	if fl.Actor.Name != "" {
		covered[entryKey{bc: fl.Context, cmd: fl.Command.Name, kind: initiatorActor, name: fl.Actor.Name}] = true
	}
	if fl.External.Name != "" {
		covered[entryKey{bc: fl.Context, cmd: fl.Command.Name, kind: initiatorExternal, name: fl.External.Name}] = true
	}
	if fl.Actor.Name == "" && fl.External.Name == "" {
		covered[entryKey{bc: fl.Context, cmd: fl.Command.Name, kind: initiatorUnspecified}] = true
	}
}

func (c *compiler) synthesizeUncoveredEntries(
	bc, cmdName string,
	actors []string,
	exts []cmdExternalSource,
	covered map[entryKey]bool,
) {
	if len(actors) == 0 && len(exts) == 0 {
		return
	}
	unspecifiedCovered := covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorUnspecified}]
	if len(actors) > 0 && !unspecifiedCovered {
		c.synthesizeUncoveredActors(bc, cmdName, actors, covered)
	}
	if len(actors) == 0 && unspecifiedCovered {
		return
	}
	for i := range exts {
		if covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorExternal, name: exts[i].name}] {
			continue
		}
		fl := &ScenarioFlow{
			Context:  bc,
			Command:  QualifiedRef{Context: bc, Name: cmdName},
			External: IdentRef{Name: exts[i].name},
			Outcome:  choreo.OutcomeSucceeded,
		}
		c.emitScenarioFlow("", fl, true)
	}
}

func (c *compiler) synthesizeUncoveredActors(
	bc, cmdName string,
	actors []string,
	covered map[entryKey]bool,
) {
	anyCovered := false
	var uncovered []string
	for _, actor := range actors {
		if covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorActor, name: actor}] {
			anyCovered = true
		} else {
			uncovered = append(uncovered, actor)
		}
	}
	if !anyCovered {
		fl := &ScenarioFlow{
			Context: bc,
			Command: QualifiedRef{Context: bc, Name: cmdName},
			Outcome: choreo.OutcomeSucceeded,
		}
		c.emitScenarioFlow("", fl, true)
		return
	}
	for _, actor := range uncovered {
		fl := &ScenarioFlow{
			Context: bc,
			Command: QualifiedRef{Context: bc, Name: cmdName},
			Actor:   IdentRef{Name: actor},
			Outcome: choreo.OutcomeSucceeded,
		}
		c.emitScenarioFlow("", fl, true)
	}
}

// CompileSnapshot compiles a parsed Workspace into a canonical deterministic choreo.Snapshot.
func CompileSnapshot(ws *Workspace, opts ...choreo.CompileOption) (*choreo.Snapshot, error) {
	if ws == nil {
		return nil, errors.New("choreo spec: workspace cannot be nil")
	}
	idx := buildIndex(ws)
	c := &compiler{
		ws:  ws,
		idx: idx,
	}

	coveredEntry := make(map[entryKey]bool)
	for _, sc := range ws.Scenarios {
		for _, fl := range sc.Flows {
			markCoveredEntry(coveredEntry, fl)
			c.emitScenarioFlow(sc.FlowKey, fl, false)
		}
	}

	bcNames := sortedContextNames(ws)
	for _, bc := range bcNames {
		mc := ws.Contexts[bc]
		cmds := append([]*CommandDecl(nil), mc.Commands...)
		sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
		for _, cmd := range cmds {
			key := bc + "." + cmd.Name
			c.synthesizeUncoveredEntries(bc, cmd.Name, idx.cmdActors[key], idx.cmdExternals[key], coveredEntry)
		}
	}

	return choreo.Canonicalize(c.raw, opts...)
}

func (c *compiler) nextStepID() string {
	c.stepSeq++
	return fmt.Sprintf("spec-step-%d", c.stepSeq)
}

func (c *compiler) emitScenarioFlow(flowKey string, fl *ScenarioFlow, synthesized bool) {
	c.traceSeq++
	traceID := fmt.Sprintf("spec-trace-%d", c.traceSeq)

	targets := make(map[string]bool, len(fl.Reaches)+len(fl.Publishes)+len(fl.Calls))
	for i := range fl.Reaches {
		targets["event:"+fl.Reaches[i].Context+"."+fl.Reaches[i].Name] = true
	}
	for _, p := range fl.Publishes {
		targets["contract:"+p.ID] = true
	}
	for _, ext := range fl.Calls {
		targets["external:"+ext.Name] = true
	}

	noDownstream := fl.Noop || (!synthesized && len(targets) == 0)
	c.expandCommand(traceID, flowKey, "", fl.Context, fl.Command.Name, fl.Actor.Name, fl.External.Name, true, fl.Outcome, noDownstream, targets, 0)
}

type commandInitiation struct {
	parentID       string
	singleActor    string
	multiActors    []string
	singleExternal string
	multiExternals []string
}

func resolveEntryActorMeta(actors []string, flowActor, flowExternal string) (single string, multi []string) {
	switch {
	case flowActor != "":
		return flowActor, nil
	case flowExternal != "":
		return "", nil
	case len(actors) == 1:
		return actors[0], nil
	case len(actors) > 1:
		return "", choreo.NormalizeActors(actors...)
	default:
		return "", nil
	}
}

func (c *compiler) resolveEntryInitiation(
	traceID, flowKey, parentID, bc, flowActor, flowExternal string,
	cmd *CommandDecl,
) commandInitiation {
	key := bc + "." + cmd.Name
	actors := c.idx.cmdActors[key]
	exts := c.idx.cmdExternals[key]

	init := commandInitiation{parentID: parentID}
	init.singleActor, init.multiActors = resolveEntryActorMeta(actors, flowActor, flowExternal)

	extName, extACL := resolveCommandExternalOrigin(actors, exts, flowExternal)
	if extName != "" && init.parentID == "" {
		init.singleExternal = extName
		extNodeID := c.nextStepID()
		inACL := extACL
		if inACL == "" {
			inACL = extName + " Inbound ACL"
		}
		inID := c.nextStepID()
		c.raw = append(c.raw,
			choreo.RawNode{
				ID:      extNodeID,
				TraceID: traceID,
				FlowKey: flowKey,
				BC:      "",
				Kind:    choreo.KindExternal,
				Name:    extName,
				Outcome: choreo.OutcomeSucceeded,
			},
			choreo.RawNode{
				ID:           inID,
				ParentID:     extNodeID,
				TraceID:      traceID,
				FlowKey:      flowKey,
				BC:           bc,
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryInboundACL,
				Name:         inACL,
				External:     extName,
				Mapping:      fmt.Sprintf("%s -> %s.%s", extName, bc, cmd.Name),
				Outcome:      choreo.OutcomeSucceeded,
			},
		)
		init.parentID = inID
	} else if len(actors) == 0 && len(exts) > 1 {
		names := make([]string, len(exts))
		for i := range exts {
			names[i] = exts[i].name
		}
		init.multiExternals = choreo.NormalizeExternals(names...)
	}
	return init
}

func (c *compiler) expandCommand(
	traceID, flowKey, parentID, bc, cmdName, flowActor, flowExternal string,
	isEntry bool,
	outcome choreo.Outcome,
	noop bool,
	targets map[string]bool,
	depth int,
) {
	if depth > choreo.DefaultMaxCausalDepth {
		return
	}
	cmd, ok := c.idx.cmds[bc][cmdName]
	if !ok {
		return
	}

	init := commandInitiation{parentID: parentID}
	if isEntry {
		init = c.resolveEntryInitiation(traceID, flowKey, parentID, bc, flowActor, flowExternal, cmd)
	}

	cmdID := c.nextStepID()
	node := choreo.RawNode{
		ID:        cmdID,
		ParentID:  init.parentID,
		TraceID:   traceID,
		FlowKey:   flowKey,
		Actor:     init.singleActor,
		External:  init.singleExternal,
		BC:        bc,
		Kind:      choreo.KindCommand,
		Name:      cmd.Name,
		Outcome:   outcome,
		Actors:    init.multiActors,
		Externals: init.multiExternals,
	}
	c.raw = append(c.raw, node)
	if noop || outcome == choreo.OutcomeRejected {
		return
	}

	selectedEmits := c.selectEmittedEvents(bc, cmd.Emits, targets)
	for _, evRef := range selectedEmits {
		c.expandEvent(traceID, flowKey, cmdID, bc, evRef.Name, targets, depth+1)
	}
}

func resolveCommandExternalOrigin(actors []string, exts []cmdExternalSource, flowExternal string) (name, viaACL string) {
	if len(exts) == 0 {
		return flowExternal, ""
	}
	if flowExternal != "" {
		for i := range exts {
			if exts[i].name == flowExternal {
				return flowExternal, exts[i].viaACL
			}
		}
		return flowExternal, ""
	}
	if len(exts) == 1 && len(actors) == 0 {
		return exts[0].name, exts[0].viaACL
	}
	return "", ""
}

func (c *compiler) selectEmittedEvents(bc string, emits []IdentRef, targets map[string]bool) []IdentRef {
	if len(emits) <= 1 || len(targets) == 0 {
		return emits
	}
	var matched []IdentRef
	for _, evRef := range emits {
		if c.eventReachesAnyTarget(bc, evRef.Name, targets) {
			matched = append(matched, evRef)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return emits
}

func (c *compiler) eventReachesAnyTarget(bc, evName string, targets map[string]bool) bool {
	return c.walkEventTargets(bc, evName, targets, make(map[string]bool), 0)
}

func (c *compiler) walkEventTargets(
	curBC, curEvent string,
	targets, visited map[string]bool,
	depth int,
) bool {
	if depth > choreo.DefaultMaxCausalDepth {
		return false
	}
	key := curBC + "." + curEvent
	if targets["event:"+key] {
		return true
	}
	if visited[key] {
		return false
	}
	visited[key] = true
	for _, rx := range c.idx.reactions[curBC][curEvent] {
		if c.reactionReachesTarget(curBC, rx, targets, visited, depth) {
			return true
		}
	}
	for i := range c.idx.policyEvents[curBC][curEvent] {
		pr := &c.idx.policyEvents[curBC][curEvent][i]
		if c.callsReachTarget(pr.rule.Calls, targets) ||
			c.dispatchesReachTarget(curBC, pr.rule.Dispatches, targets, visited, depth) {
			return true
		}
	}
	return false
}

func (c *compiler) reactionReachesTarget(
	curBC string,
	rx *ReactionDecl,
	targets, visited map[string]bool,
	depth int,
) bool {
	if c.publishTargetsReach(rx.Publishes, targets, visited, depth) {
		return true
	}
	return c.triggerTargetsReach(curBC, rx.Triggers, targets, visited, depth)
}

func (c *compiler) publishTargetsReach(
	publishes []PublishRule,
	targets, visited map[string]bool,
	depth int,
) bool {
	for i := range publishes {
		pub := &publishes[i]
		if targets["contract:"+pub.Contract.ID] {
			return true
		}
		subs := c.idx.subscribers[pub.Contract.ID]
		for si := range subs {
			if c.callsReachTarget(subs[si].rule.Calls, targets) ||
				c.dispatchesReachTarget(subs[si].bc, subs[si].rule.Dispatches, targets, visited, depth) {
				return true
			}
		}
	}
	return false
}

func (c *compiler) triggerTargetsReach(
	curBC string,
	triggers []IdentRef,
	targets, visited map[string]bool,
	depth int,
) bool {
	for _, trig := range triggers {
		if pol, ok := c.idx.policies[curBC][trig.Name]; ok {
			if c.callsReachTarget(pol.Calls, targets) ||
				c.dispatchesReachTarget(curBC, pol.Dispatches, targets, visited, depth) {
				return true
			}
		}
	}
	return false
}

func (c *compiler) callsReachTarget(calls []CallRule, targets map[string]bool) bool {
	for i := range calls {
		if targets["external:"+calls[i].External.Name] {
			return true
		}
	}
	return false
}

func (c *compiler) dispatchesReachTarget(
	bc string,
	dispatches []IdentRef,
	targets, visited map[string]bool,
	depth int,
) bool {
	for _, disp := range dispatches {
		cmd, ok := c.idx.cmds[bc][disp.Name]
		if !ok {
			continue
		}
		for _, nextEv := range cmd.Emits {
			if c.walkEventTargets(bc, nextEv.Name, targets, visited, depth+1) {
				return true
			}
		}
	}
	return false
}

func (c *compiler) expandEvent(
	traceID, flowKey, cmdID, bc, evName string,
	targets map[string]bool,
	depth int,
) {
	if depth > choreo.DefaultMaxCausalDepth {
		return
	}
	evID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:       evID,
		ParentID: cmdID,
		TraceID:  traceID,
		FlowKey:  flowKey,
		BC:       bc,
		Kind:     choreo.KindEvent,
		Name:     evName,
		Outcome:  choreo.OutcomeSucceeded,
	})

	emittedProjs := make(map[string]bool)
	for _, proj := range c.idx.projSubscribers[bc][evName] {
		if emittedProjs[proj.Name] {
			continue
		}
		emittedProjs[proj.Name] = true
		c.emitProjectionNode(traceID, flowKey, evID, bc, proj.Name, proj)
	}
	for _, rx := range c.idx.reactions[bc][evName] {
		c.emitReactionProjections(traceID, flowKey, evID, bc, rx, emittedProjs)
	}
	for _, rx := range c.selectReactions(bc, c.idx.reactions[bc][evName], targets) {
		c.expandReaction(traceID, flowKey, evID, bc, evName, rx, targets, depth)
	}
	policyEvents := c.selectPolicyEvents(bc, c.idx.policyEvents[bc][evName], targets)
	for i := range policyEvents {
		pr := &policyEvents[i]
		c.expandPolicyNode(traceID, flowKey, evID, bc, pr.policy, pr.rule.When, pr.rule.Dispatches, pr.rule.Calls, targets, depth)
	}
}

func (c *compiler) emitProjectionNode(
	traceID, flowKey, evID, bc, name string,
	proj *ProjectionDecl,
) {
	table := bc + "." + name
	op := "upsert"
	delivery := choreo.DeliveryInline
	if proj != nil {
		table = proj.Table
		op = proj.Operation
		if proj.Delivery != "" {
			delivery = proj.Delivery
		}
	}
	c.raw = append(c.raw, choreo.RawNode{
		ID:        c.nextStepID(),
		ParentID:  evID,
		TraceID:   traceID,
		FlowKey:   flowKey,
		BC:        bc,
		Kind:      choreo.KindProjection,
		Name:      name,
		ReadModel: table,
		Operation: op,
		Delivery:  delivery,
		Outcome:   choreo.OutcomeSucceeded,
	})
}

// emitReactionProjections emits reaction-declared projections unconditionally, matching
// projection { on Event } subscriptions regardless of scenario branch selection.
func (c *compiler) emitReactionProjections(
	traceID, flowKey, evID, bc string,
	rx *ReactionDecl,
	emittedProjs map[string]bool,
) {
	for _, projRef := range rx.Projects {
		if emittedProjs[projRef.Name] {
			continue
		}
		emittedProjs[projRef.Name] = true
		c.emitProjectionNode(traceID, flowKey, evID, bc, projRef.Name, c.idx.projs[bc][projRef.Name])
	}
}

func (c *compiler) expandReaction(
	traceID, flowKey, evID, bc, evName string,
	rx *ReactionDecl,
	targets map[string]bool,
	depth int,
) {
	pubs := c.selectPublishes(rx.Publishes, targets)
	for i := range pubs {
		c.expandPublish(traceID, flowKey, evID, bc, evName, &pubs[i], targets, depth)
	}

	c.expandTriggers(traceID, flowKey, evID, bc, c.selectTriggers(bc, rx.Triggers, targets), targets, depth)
}

func (c *compiler) expandTriggers(
	traceID, flowKey, parentID, bc string,
	triggers []IdentRef,
	targets map[string]bool,
	depth int,
) {
	for _, trigRef := range triggers {
		pol, ok := c.idx.policies[bc][trigRef.Name]
		if !ok {
			continue
		}
		c.expandPolicyNode(traceID, flowKey, parentID, bc, pol, "", pol.Dispatches, pol.Calls, targets, depth)
	}
}

func (c *compiler) expandPolicyNode(
	traceID, flowKey, parentID, bc string,
	pol *PolicyDecl,
	when string,
	dispatches []IdentRef,
	calls []CallRule,
	targets map[string]bool,
	depth int,
) {
	var metadata map[string]any
	if when != "" {
		metadata = map[string]any{"when": when}
	}
	polID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:       polID,
		ParentID: parentID,
		TraceID:  traceID,
		FlowKey:  flowKey,
		BC:       bc,
		Kind:     choreo.KindPolicy,
		Name:     pol.Name,
		Outcome:  choreo.OutcomeSucceeded,
		Metadata: metadata,
	})
	for i := range calls {
		c.emitCall(traceID, flowKey, polID, bc, pol.Name, &calls[i])
	}
	for _, disp := range dispatches {
		c.expandCommand(traceID, flowKey, polID, bc, disp.Name, "", "", false, choreo.OutcomeSucceeded, false, targets, depth+1)
	}
}

func (c *compiler) selectReactions(bc string, rxs []*ReactionDecl, targets map[string]bool) []*ReactionDecl {
	if len(rxs) <= 1 || len(targets) == 0 {
		return rxs
	}
	var matched []*ReactionDecl
	for _, rx := range rxs {
		if c.reactionReachesTarget(bc, rx, targets, make(map[string]bool), 0) {
			matched = append(matched, rx)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return rxs
}

func filterGuardedRules[T any](rules []T, guardOf func(*T) string, matches func(*T) bool) []T {
	hasGuarded := false
	matched := make([]bool, len(rules))
	matchCount := 0
	for i := range rules {
		if guardOf(&rules[i]) == "" {
			continue
		}
		hasGuarded = true
		if matches(&rules[i]) {
			matched[i] = true
			matchCount++
		}
	}
	if !hasGuarded || matchCount == 0 {
		return rules
	}
	out := make([]T, 0, len(rules)-1)
	for i := range rules {
		if guardOf(&rules[i]) == "" || matched[i] {
			out = append(out, rules[i])
		}
	}
	return out
}

func (c *compiler) selectPolicyEvents(bc string, prs []policyEventRuleRef, targets map[string]bool) []policyEventRuleRef {
	if len(prs) <= 1 || len(targets) == 0 {
		return prs
	}
	return filterGuardedRules(prs, func(pr *policyEventRuleRef) string {
		return pr.rule.When
	}, func(pr *policyEventRuleRef) bool {
		return c.callsReachTarget(pr.rule.Calls, targets) ||
			c.dispatchesReachTarget(bc, pr.rule.Dispatches, targets, make(map[string]bool), 0)
	})
}

func (c *compiler) selectPublishes(pubs []PublishRule, targets map[string]bool) []PublishRule {
	if len(pubs) <= 1 || len(targets) == 0 {
		return pubs
	}
	var matched []PublishRule
	for i := range pubs {
		if c.publishTargetsReach(pubs[i:i+1], targets, make(map[string]bool), 0) {
			matched = append(matched, pubs[i])
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return pubs
}

func (c *compiler) selectTriggers(bc string, triggers []IdentRef, targets map[string]bool) []IdentRef {
	if len(triggers) <= 1 || len(targets) == 0 {
		return triggers
	}
	var matched []IdentRef
	for _, trig := range triggers {
		if c.triggerTargetsReach(bc, []IdentRef{trig}, targets, make(map[string]bool), 0) {
			matched = append(matched, trig)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return triggers
}

func (c *compiler) selectSubscribers(subs []subscriberRef, targets map[string]bool) []subscriberRef {
	if len(subs) <= 1 || len(targets) == 0 {
		return subs
	}
	return filterGuardedRules(subs, func(sub *subscriberRef) string {
		return sub.rule.When
	}, func(sub *subscriberRef) bool {
		return c.callsReachTarget(sub.rule.Calls, targets) ||
			c.dispatchesReachTarget(sub.bc, sub.rule.Dispatches, targets, make(map[string]bool), 0)
	})
}

func (c *compiler) expandPublish(
	traceID, flowKey, evID, bc, evName string,
	pub *PublishRule,
	targets map[string]bool,
	depth int,
) {
	ct := c.idx.contracts[pub.Contract.ID]
	aclName := pub.ViaACL
	if aclName == "" {
		aclName = evName + " Outbound ACL"
	}
	display := defaultContractDisplayName(pub.Contract.ID)
	if ct != nil && ct.DisplayName != "" {
		display = ct.DisplayName
	}

	outID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:           outID,
		ParentID:     evID,
		TraceID:      traceID,
		FlowKey:      flowKey,
		BC:           bc,
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryOutboundACL,
		Name:         aclName,
		Contract:     pub.Contract.ID,
		Mapping:      fmt.Sprintf("domain.%s -> %s", evName, pub.Contract.ID),
		Outcome:      choreo.OutcomeSucceeded,
	})

	ieID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:           ieID,
		ParentID:     outID,
		TraceID:      traceID,
		FlowKey:      flowKey,
		BC:           bc,
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryIntegrationEvent,
		Name:         display,
		Contract:     pub.Contract.ID,
		Mapping:      "Published integration contract",
		Outcome:      choreo.OutcomeSucceeded,
	})

	subs := c.selectSubscribers(c.idx.subscribers[pub.Contract.ID], targets)
	for si := range subs {
		sub := &subs[si]
		inACL := sub.rule.ViaACL
		if inACL == "" {
			inACL = stripVersionSuffix(display) + " Inbound ACL"
		}
		inID := c.nextStepID()
		c.raw = append(c.raw, choreo.RawNode{
			ID:           inID,
			ParentID:     ieID,
			TraceID:      traceID,
			FlowKey:      flowKey,
			BC:           sub.bc,
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Name:         inACL,
			Contract:     pub.Contract.ID,
			Outcome:      choreo.OutcomeSucceeded,
		})

		c.expandPolicyNode(traceID, flowKey, inID, sub.bc, sub.policy, sub.rule.When, sub.rule.Dispatches, sub.rule.Calls, targets, depth)
	}
}

func stripVersionSuffix(display string) string {
	for i := len(display) - 1; i >= 0; i-- {
		if display[i] == ' ' && i+2 <= len(display) && display[i+1] == 'v' {
			return display[:i]
		}
	}
	return display
}

func sortedContextNames(ws *Workspace) []string {
	names := make([]string, 0, len(ws.Contexts))
	for name := range ws.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
