package spec

import (
	"errors"
	"fmt"
	"sort"
	"strings"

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
	ws          *Workspace
	idx         *specIndex
	visiting    map[string]bool
	raw         []choreo.RawNode
	traceSeq    int
	stepSeq     int
	synthesized bool
}

func (c *compiler) emitCall(traceID, flowKey, polID, bc, polName string, cr *CallRule) error {
	if strings.TrimSpace(cr.ViaACL) == "" {
		return fmt.Errorf("choreo spec: call to external %q from policy %s.%s requires explicit via ACL name", cr.External.Name, bc, polName)
	}
	aclName := cr.ViaACL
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
			Synthesized:  c.synthesized,
		},
		choreo.RawNode{
			ID:          c.nextStepID(),
			ParentID:    outID,
			TraceID:     traceID,
			FlowKey:     flowKey,
			BC:          "",
			Kind:        choreo.KindExternal,
			Name:        cr.External.Name,
			Outcome:     choreo.OutcomeSucceeded,
			Synthesized: c.synthesized,
		},
	)
	return nil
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

type eventVersionKey struct {
	name    string
	version int
}

func buildIndex(ws *Workspace) (*specIndex, error) {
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
	for _, bc := range sortedContextNames(ws) {
		if err := indexContext(idx, bc, ws.Contexts[bc]); err != nil {
			return nil, err
		}
	}
	seenScenarios := make(map[string]bool, len(ws.Scenarios))
	for _, sc := range ws.Scenarios {
		if seenScenarios[sc.FlowKey] {
			return nil, fmt.Errorf("choreo spec: duplicate scenario %q", sc.FlowKey)
		}
		seenScenarios[sc.FlowKey] = true
	}
	return idx, nil
}

func indexContext(idx *specIndex, bc string, mc *MergedContext) error {
	if err := checkUniqueAggregatesAndEvents(bc, mc); err != nil {
		return err
	}
	if err := indexContextCommands(idx, bc, mc); err != nil {
		return err
	}
	if err := indexContextDispatchers(idx, bc, mc); err != nil {
		return err
	}
	if err := indexContextProjections(idx, bc, mc); err != nil {
		return err
	}
	idx.reactions[bc] = make(map[string][]*ReactionDecl)
	for _, rx := range mc.Reactions {
		idx.reactions[bc][rx.Event.Name] = append(idx.reactions[bc][rx.Event.Name], rx)
	}
	if err := indexContextPolicies(idx, bc, mc); err != nil {
		return err
	}
	for _, ct := range mc.Contracts {
		if _, exists := idx.contracts[ct.ID]; exists {
			return fmt.Errorf("choreo spec: duplicate contract %q", ct.ID)
		}
		idx.contracts[ct.ID] = ct
	}
	return nil
}

func checkUniqueAggregatesAndEvents(bc string, mc *MergedContext) error {
	seenAggs := make(map[string]bool, len(mc.Aggregates))
	for _, agg := range mc.Aggregates {
		if seenAggs[agg.Name] {
			return fmt.Errorf("choreo spec: duplicate aggregate %q in context %q", agg.Name, bc)
		}
		seenAggs[agg.Name] = true
	}
	seenEvents := make(map[eventVersionKey]bool, len(mc.Events))
	for _, ev := range mc.Events {
		ek := eventVersionKey{name: ev.Name, version: ev.Version}
		if seenEvents[ek] {
			return fmt.Errorf("choreo spec: duplicate event %q v%d in context %q", ev.Name, ev.Version, bc)
		}
		seenEvents[ek] = true
	}
	return nil
}

func indexContextCommands(idx *specIndex, bc string, mc *MergedContext) error {
	idx.cmds[bc] = make(map[string]*CommandDecl, len(mc.Commands))
	for _, c := range mc.Commands {
		if _, exists := idx.cmds[bc][c.Name]; exists {
			return fmt.Errorf("choreo spec: duplicate command %q in context %q", c.Name, bc)
		}
		idx.cmds[bc][c.Name] = c
	}
	return nil
}

func indexContextProjections(idx *specIndex, bc string, mc *MergedContext) error {
	idx.projs[bc] = make(map[string]*ProjectionDecl, len(mc.Projections))
	idx.projSubscribers[bc] = make(map[string][]*ProjectionDecl)
	for _, pr := range mc.Projections {
		if _, exists := idx.projs[bc][pr.Name]; exists {
			return fmt.Errorf("choreo spec: duplicate projection %q in context %q", pr.Name, bc)
		}
		idx.projs[bc][pr.Name] = pr
		for _, evRef := range pr.On {
			idx.projSubscribers[bc][evRef.Name] = append(idx.projSubscribers[bc][evRef.Name], pr)
		}
	}
	return nil
}

func indexContextPolicies(idx *specIndex, bc string, mc *MergedContext) error {
	idx.policyEvents[bc] = make(map[string][]policyEventRuleRef)
	idx.policies[bc] = make(map[string]*PolicyDecl, len(mc.Policies))
	for _, pol := range mc.Policies {
		if _, exists := idx.policies[bc][pol.Name]; exists {
			return fmt.Errorf("choreo spec: duplicate policy %q in context %q", pol.Name, bc)
		}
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
	return nil
}

func indexContextDispatchers(idx *specIndex, bc string, mc *MergedContext) error {
	actorSets := make(map[string]map[string]bool)
	for _, act := range mc.Actors {
		for _, d := range act.Dispatches {
			k := bc + "." + d.Name
			if actorSets[k] == nil {
				actorSets[k] = make(map[string]bool)
			}
			if actorSets[k][act.Name] {
				return fmt.Errorf("choreo spec: duplicate dispatch %q for actor %q in context %q", d.Name, act.Name, bc)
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
			if prev, exists := extMaps[k][ext.Name]; exists {
				if prev.viaACL != d.ViaACL {
					return fmt.Errorf(
						"choreo spec: conflicting dispatch %q for external system %q in context %q (via %q vs %q)",
						d.Command.Name, ext.Name, bc, prev.viaACL, d.ViaACL,
					)
				}
				return fmt.Errorf(
					"choreo spec: duplicate dispatch %q for external system %q in context %q",
					d.Command.Name, ext.Name, bc,
				)
			}
			extMaps[k][ext.Name] = cmdExternalSource{name: ext.Name, viaACL: d.ViaACL}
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
	return nil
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
) error {
	if len(actors) == 0 && len(exts) == 0 {
		return nil
	}
	unspecifiedCovered := covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorUnspecified}]
	if len(actors) > 0 && !unspecifiedCovered {
		if err := c.synthesizeUncoveredActors(bc, cmdName, actors, covered); err != nil {
			return err
		}
	}
	if len(actors) == 0 && unspecifiedCovered {
		return nil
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
		if err := c.emitScenarioFlow("", fl, true); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) synthesizeUncoveredActors(
	bc, cmdName string,
	actors []string,
	covered map[entryKey]bool,
) error {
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
		return c.emitScenarioFlow("", fl, true)
	}
	for _, actor := range uncovered {
		fl := &ScenarioFlow{
			Context: bc,
			Command: QualifiedRef{Context: bc, Name: cmdName},
			Actor:   IdentRef{Name: actor},
			Outcome: choreo.OutcomeSucceeded,
		}
		if err := c.emitScenarioFlow("", fl, true); err != nil {
			return err
		}
	}
	return nil
}

// CompileSnapshot compiles only declared scenarios in ws into a canonical deterministic choreo.Snapshot.
func CompileSnapshot(ws *Workspace, opts ...choreo.CompileOption) (*choreo.Snapshot, error) {
	return compileWorkspace(ws, false, opts...)
}

// CompilePreviewSnapshot compiles all declared scenarios in ws and synthesizes uncovered declared
// actor/external triggers, marking every node and flow emitted inside a synthesized flow with Synthesized: true.
func CompilePreviewSnapshot(ws *Workspace, opts ...choreo.CompileOption) (*choreo.Snapshot, error) {
	return compileWorkspace(ws, true, opts...)
}

func compileWorkspace(ws *Workspace, includeUncovered bool, opts ...choreo.CompileOption) (*choreo.Snapshot, error) {
	if ws == nil {
		return nil, errors.New("choreo spec: workspace cannot be nil")
	}
	idx, err := buildIndex(ws)
	if err != nil {
		return nil, err
	}
	c := &compiler{
		ws:       ws,
		idx:      idx,
		visiting: make(map[string]bool),
	}

	coveredEntry := make(map[entryKey]bool)
	for _, sc := range ws.Scenarios {
		for _, fl := range sc.Flows {
			markCoveredEntry(coveredEntry, fl)
			if err := c.emitScenarioFlow(sc.FlowKey, fl, false); err != nil {
				return nil, err
			}
		}
	}

	if includeUncovered {
		bcNames := sortedContextNames(ws)
		for _, bc := range bcNames {
			mc := ws.Contexts[bc]
			cmds := append([]*CommandDecl(nil), mc.Commands...)
			sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
			for _, cmd := range cmds {
				key := bc + "." + cmd.Name
				if err := c.synthesizeUncoveredEntries(bc, cmd.Name, idx.cmdActors[key], idx.cmdExternals[key], coveredEntry); err != nil {
					return nil, err
				}
			}
		}
	}

	return choreo.Canonicalize(c.raw, opts...)
}

func (c *compiler) nextStepID() string {
	c.stepSeq++
	return fmt.Sprintf("spec-step-%d", c.stepSeq)
}

func (c *compiler) emitScenarioFlow(flowKey string, fl *ScenarioFlow, synthesized bool) error {
	prevSynthesized := c.synthesized
	c.synthesized = synthesized
	defer func() { c.synthesized = prevSynthesized }()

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
	if !synthesized && fl.Outcome == choreo.OutcomeSucceeded && !fl.Noop && len(targets) > 0 {
		cmd, err := c.lookupCommand(fl.Context, fl.Command.Name)
		if err != nil {
			return err
		}
		if valErr := c.validateFlowTargets(fl.Context, cmd, targets); valErr != nil {
			return valErr
		}
	}
	return c.expandCommand(traceID, flowKey, "", fl.Context, fl.Command.Name, fl.Actor.Name, fl.External.Name, true, fl.Outcome, noDownstream, targets)
}

func (c *compiler) validateFlowTargets(bc string, cmd *CommandDecl, targets map[string]bool) error {
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, targetKey := range keys {
		single := map[string]bool{targetKey: true}
		reachable := false
		for _, evRef := range cmd.Emits {
			ok, err := c.eventReachesAnyTarget(bc, evRef.Name, single)
			if err != nil {
				return err
			}
			if ok {
				reachable = true
				break
			}
		}
		if !reachable {
			return fmt.Errorf("choreo spec: unreachable target %s from command %s.%s", targetKey, bc, cmd.Name)
		}
	}
	return nil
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
) (commandInitiation, error) {
	key := bc + "." + cmd.Name
	actors := c.idx.cmdActors[key]
	exts := c.idx.cmdExternals[key]

	init := commandInitiation{parentID: parentID}
	init.singleActor, init.multiActors = resolveEntryActorMeta(actors, flowActor, flowExternal)

	extName, extACL, err := resolveCommandExternalOrigin(bc, cmd.Name, actors, exts, flowExternal)
	if err != nil {
		return commandInitiation{}, err
	}
	if extName != "" && init.parentID == "" {
		if strings.TrimSpace(extACL) == "" {
			return commandInitiation{}, fmt.Errorf("choreo spec: external %q dispatching %s.%s requires explicit via ACL name", extName, bc, cmd.Name)
		}
		init.singleExternal = extName
		extNodeID := c.nextStepID()
		inID := c.nextStepID()
		c.raw = append(c.raw,
			choreo.RawNode{
				ID:          extNodeID,
				TraceID:     traceID,
				FlowKey:     flowKey,
				BC:          "",
				Kind:        choreo.KindExternal,
				Name:        extName,
				Outcome:     choreo.OutcomeSucceeded,
				Synthesized: c.synthesized,
			},
			choreo.RawNode{
				ID:           inID,
				ParentID:     extNodeID,
				TraceID:      traceID,
				FlowKey:      flowKey,
				BC:           bc,
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryInboundACL,
				Name:         extACL,
				External:     extName,
				Mapping:      fmt.Sprintf("%s -> %s.%s", extName, bc, cmd.Name),
				Outcome:      choreo.OutcomeSucceeded,
				Synthesized:  c.synthesized,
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
	return init, nil
}

func (c *compiler) lookupCommand(bc, cmdName string) (*CommandDecl, error) {
	ctxCmds, ok := c.idx.cmds[bc]
	if !ok {
		return nil, fmt.Errorf("choreo spec: undeclared context %q", bc)
	}
	cmd, ok := ctxCmds[cmdName]
	if !ok {
		return nil, fmt.Errorf("choreo spec: undeclared command %s.%s", bc, cmdName)
	}
	return cmd, nil
}

func (c *compiler) lookupPolicy(bc, polName string) (*PolicyDecl, error) {
	ctxPolicies, ok := c.idx.policies[bc]
	if !ok {
		return nil, fmt.Errorf("choreo spec: undeclared context %q", bc)
	}
	pol, ok := ctxPolicies[polName]
	if !ok {
		return nil, fmt.Errorf("choreo spec: undeclared policy %s.%s", bc, polName)
	}
	return pol, nil
}

func (c *compiler) expandCommand(
	traceID, flowKey, parentID, bc, cmdName, flowActor, flowExternal string,
	isEntry bool,
	outcome choreo.Outcome,
	noop bool,
	targets map[string]bool,
) error {
	cmd, err := c.lookupCommand(bc, cmdName)
	if err != nil {
		return err
	}
	visitKey := bc + "." + cmdName
	if c.visiting[visitKey] {
		return fmt.Errorf("choreo spec: causal cycle detected at command %s", visitKey)
	}
	c.visiting[visitKey] = true
	defer delete(c.visiting, visitKey)

	init := commandInitiation{parentID: parentID}
	if isEntry {
		init, err = c.resolveEntryInitiation(traceID, flowKey, parentID, bc, flowActor, flowExternal, cmd)
		if err != nil {
			return err
		}
	}

	cmdID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          cmdID,
		ParentID:    init.parentID,
		TraceID:     traceID,
		FlowKey:     flowKey,
		Actor:       init.singleActor,
		External:    init.singleExternal,
		BC:          bc,
		Kind:        choreo.KindCommand,
		Name:        cmd.Name,
		Outcome:     outcome,
		Actors:      init.multiActors,
		Externals:   init.multiExternals,
		Synthesized: c.synthesized,
	})
	if noop || outcome == choreo.OutcomeRejected {
		return nil
	}

	selectedEmits, err := c.selectEmittedEvents(bc, cmd.Emits, targets)
	if err != nil {
		return err
	}
	for _, evRef := range selectedEmits {
		if err := c.expandEvent(traceID, flowKey, cmdID, bc, evRef.Name, targets); err != nil {
			return err
		}
	}
	return nil
}

func resolveCommandExternalOrigin(bc, cmdName string, actors []string, exts []cmdExternalSource, flowExternal string) (name, viaACL string, err error) {
	if flowExternal != "" {
		for i := range exts {
			if exts[i].name == flowExternal {
				return flowExternal, exts[i].viaACL, nil
			}
		}
		return "", "", fmt.Errorf("choreo spec: undeclared external %q for command %s.%s", flowExternal, bc, cmdName)
	}
	if len(exts) == 1 && len(actors) == 0 {
		return exts[0].name, exts[0].viaACL, nil
	}
	return "", "", nil
}

func (c *compiler) selectEmittedEvents(bc string, emits []IdentRef, targets map[string]bool) ([]IdentRef, error) {
	if len(emits) <= 1 || len(targets) == 0 {
		return emits, nil
	}
	var matched []IdentRef
	for _, evRef := range emits {
		ok, err := c.eventReachesAnyTarget(bc, evRef.Name, targets)
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, evRef)
		}
	}
	return matched, nil
}

func (c *compiler) eventReachesAnyTarget(bc, evName string, targets map[string]bool) (bool, error) {
	return c.walkEventTargets(bc, evName, targets, make(map[string]bool), make(map[string]bool))
}

func (c *compiler) walkEventTargets(
	curBC, curEvent string,
	targets, visiting, done map[string]bool,
) (bool, error) {
	key := curBC + "." + curEvent
	if targets["event:"+key] {
		return true, nil
	}
	if visiting[key] {
		return false, fmt.Errorf("choreo spec: causal cycle detected at event %s", key)
	}
	if done[key] {
		return false, nil
	}
	visiting[key] = true
	defer func() {
		delete(visiting, key)
		done[key] = true
	}()

	for _, rx := range c.idx.reactions[curBC][curEvent] {
		ok, err := c.reactionReachesTarget(curBC, rx, targets, visiting, done)
		if err != nil || ok {
			return ok, err
		}
	}
	for i := range c.idx.policyEvents[curBC][curEvent] {
		pr := &c.idx.policyEvents[curBC][curEvent][i]
		if c.callsReachTarget(pr.rule.Calls, targets) {
			return true, nil
		}
		ok, err := c.dispatchesReachTarget(curBC, pr.rule.Dispatches, targets, visiting, done)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func (c *compiler) reactionReachesTarget(
	curBC string,
	rx *ReactionDecl,
	targets, visiting, done map[string]bool,
) (bool, error) {
	ok, err := c.publishTargetsReach(rx.Publishes, targets, visiting, done)
	if err != nil || ok {
		return ok, err
	}
	return c.triggerTargetsReach(curBC, rx.Triggers, targets, visiting, done)
}

func (c *compiler) publishTargetsReach(
	publishes []PublishRule,
	targets, visiting, done map[string]bool,
) (bool, error) {
	for i := range publishes {
		pub := &publishes[i]
		if targets["contract:"+pub.Contract.ID] {
			return true, nil
		}
		subs := c.idx.subscribers[pub.Contract.ID]
		for si := range subs {
			if c.callsReachTarget(subs[si].rule.Calls, targets) {
				return true, nil
			}
			ok, err := c.dispatchesReachTarget(subs[si].bc, subs[si].rule.Dispatches, targets, visiting, done)
			if err != nil || ok {
				return ok, err
			}
		}
	}
	return false, nil
}

func (c *compiler) triggerTargetsReach(
	curBC string,
	triggers []IdentRef,
	targets, visiting, done map[string]bool,
) (bool, error) {
	for _, trig := range triggers {
		pol, err := c.lookupPolicy(curBC, trig.Name)
		if err != nil {
			return false, err
		}
		if c.callsReachTarget(pol.Calls, targets) {
			return true, nil
		}
		ok, err := c.dispatchesReachTarget(curBC, pol.Dispatches, targets, visiting, done)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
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
	targets, visiting, done map[string]bool,
) (bool, error) {
	for _, disp := range dispatches {
		cmd, err := c.lookupCommand(bc, disp.Name)
		if err != nil {
			return false, err
		}
		for _, nextEv := range cmd.Emits {
			ok, err := c.walkEventTargets(bc, nextEv.Name, targets, visiting, done)
			if err != nil || ok {
				return ok, err
			}
		}
	}
	return false, nil
}

func (c *compiler) eventMetadata(bc, evName string) map[string]any {
	mc, ok := c.ws.Contexts[bc]
	if !ok {
		return nil
	}
	found := false
	ver := 0
	for _, ev := range mc.Events {
		if ev.Name != evName {
			continue
		}
		if !found || ev.Version > ver {
			ver = ev.Version
			found = true
		}
	}
	if !found {
		return nil
	}
	return map[string]any{"eventVersion": ver}
}

func (c *compiler) expandEvent(
	traceID, flowKey, cmdID, bc, evName string,
	targets map[string]bool,
) error {
	evID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          evID,
		ParentID:    cmdID,
		TraceID:     traceID,
		FlowKey:     flowKey,
		BC:          bc,
		Kind:        choreo.KindEvent,
		Name:        evName,
		Outcome:     choreo.OutcomeSucceeded,
		Metadata:    c.eventMetadata(bc, evName),
		Synthesized: c.synthesized,
	})

	emittedProjs := make(map[string]bool)
	for _, proj := range c.idx.projSubscribers[bc][evName] {
		if emittedProjs[proj.Name] {
			continue
		}
		emittedProjs[proj.Name] = true
		if err := c.emitProjectionNode(traceID, flowKey, evID, bc, proj.Name, proj); err != nil {
			return err
		}
	}
	for _, rx := range c.idx.reactions[bc][evName] {
		if err := c.emitReactionProjections(traceID, flowKey, evID, bc, rx, emittedProjs); err != nil {
			return err
		}
	}
	rxs, err := c.selectReactions(bc, c.idx.reactions[bc][evName], targets)
	if err != nil {
		return err
	}
	for _, rx := range rxs {
		if expErr := c.expandReaction(traceID, flowKey, evID, bc, evName, rx, targets); expErr != nil {
			return expErr
		}
	}
	policyEvents, err := c.selectPolicyEvents(bc, c.idx.policyEvents[bc][evName], targets)
	if err != nil {
		return err
	}
	for i := range policyEvents {
		pr := &policyEvents[i]
		if polErr := c.expandPolicyNode(traceID, flowKey, evID, bc, pr.policy, pr.rule.When, pr.rule.Dispatches, pr.rule.Calls, targets); polErr != nil {
			return polErr
		}
	}
	return nil
}

func (c *compiler) emitProjectionNode(
	traceID, flowKey, evID, bc, name string,
	proj *ProjectionDecl,
) error {
	if proj == nil {
		return fmt.Errorf("choreo spec: undeclared projection %s.%s", bc, name)
	}
	delivery := proj.Delivery
	if delivery == "" {
		delivery = choreo.DeliveryInline
	}
	c.raw = append(c.raw, choreo.RawNode{
		ID:          c.nextStepID(),
		ParentID:    evID,
		TraceID:     traceID,
		FlowKey:     flowKey,
		BC:          bc,
		Kind:        choreo.KindProjection,
		Name:        name,
		ReadModel:   proj.Table,
		Operation:   proj.Operation,
		Delivery:    delivery,
		Outcome:     choreo.OutcomeSucceeded,
		Synthesized: c.synthesized,
	})
	return nil
}

// emitReactionProjections emits reaction-declared projections unconditionally, matching
// projection { on Event } subscriptions regardless of scenario branch selection.
func (c *compiler) emitReactionProjections(
	traceID, flowKey, evID, bc string,
	rx *ReactionDecl,
	emittedProjs map[string]bool,
) error {
	for _, projRef := range rx.Projects {
		if emittedProjs[projRef.Name] {
			continue
		}
		emittedProjs[projRef.Name] = true
		if err := c.emitProjectionNode(traceID, flowKey, evID, bc, projRef.Name, c.idx.projs[bc][projRef.Name]); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) expandReaction(
	traceID, flowKey, evID, bc, evName string,
	rx *ReactionDecl,
	targets map[string]bool,
) error {
	pubs, err := c.selectPublishes(rx.Publishes, targets)
	if err != nil {
		return err
	}
	for i := range pubs {
		if pubErr := c.expandPublish(traceID, flowKey, evID, bc, evName, &pubs[i], targets); pubErr != nil {
			return pubErr
		}
	}

	trigs, err := c.selectTriggers(bc, rx.Triggers, targets)
	if err != nil {
		return err
	}
	return c.expandTriggers(traceID, flowKey, evID, bc, trigs, targets)
}

func (c *compiler) expandTriggers(
	traceID, flowKey, parentID, bc string,
	triggers []IdentRef,
	targets map[string]bool,
) error {
	for _, trigRef := range triggers {
		pol, err := c.lookupPolicy(bc, trigRef.Name)
		if err != nil {
			return err
		}
		if err := c.expandPolicyNode(traceID, flowKey, parentID, bc, pol, "", pol.Dispatches, pol.Calls, targets); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) expandPolicyNode(
	traceID, flowKey, parentID, bc string,
	pol *PolicyDecl,
	when string,
	dispatches []IdentRef,
	calls []CallRule,
	targets map[string]bool,
) error {
	var metadata map[string]any
	if when != "" {
		metadata = map[string]any{"when": when}
	}
	polID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          polID,
		ParentID:    parentID,
		TraceID:     traceID,
		FlowKey:     flowKey,
		BC:          bc,
		Kind:        choreo.KindPolicy,
		Name:        pol.Name,
		Outcome:     choreo.OutcomeSucceeded,
		Metadata:    metadata,
		Synthesized: c.synthesized,
	})
	for i := range calls {
		if err := c.emitCall(traceID, flowKey, polID, bc, pol.Name, &calls[i]); err != nil {
			return err
		}
	}
	for _, disp := range dispatches {
		if err := c.expandCommand(traceID, flowKey, polID, bc, disp.Name, "", "", false, choreo.OutcomeSucceeded, false, targets); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) selectReactions(bc string, rxs []*ReactionDecl, targets map[string]bool) ([]*ReactionDecl, error) {
	if len(rxs) <= 1 || len(targets) == 0 {
		return rxs, nil
	}
	var matched []*ReactionDecl
	for _, rx := range rxs {
		ok, err := c.reactionReachesTarget(bc, rx, targets, make(map[string]bool), make(map[string]bool))
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, rx)
		}
	}
	if len(matched) > 0 {
		return matched, nil
	}
	return rxs, nil
}

func filterGuardedRules[T any](rules []T, guardOf func(*T) string, matches func(*T) (bool, error)) ([]T, error) {
	hasGuarded := false
	matched := make([]bool, len(rules))
	matchCount := 0
	for i := range rules {
		if guardOf(&rules[i]) == "" {
			continue
		}
		hasGuarded = true
		ok, err := matches(&rules[i])
		if err != nil {
			return nil, err
		}
		if ok {
			matched[i] = true
			matchCount++
		}
	}
	if !hasGuarded {
		return rules, nil
	}
	out := make([]T, 0, len(rules))
	for i := range rules {
		if guardOf(&rules[i]) == "" || (matchCount > 0 && matched[i]) {
			out = append(out, rules[i])
		}
	}
	return out, nil
}

func (c *compiler) selectPolicyEvents(bc string, prs []policyEventRuleRef, targets map[string]bool) ([]policyEventRuleRef, error) {
	if len(prs) <= 1 || len(targets) == 0 {
		return prs, nil
	}
	return filterGuardedRules(prs, func(pr *policyEventRuleRef) string {
		return pr.rule.When
	}, func(pr *policyEventRuleRef) (bool, error) {
		if c.callsReachTarget(pr.rule.Calls, targets) {
			return true, nil
		}
		return c.dispatchesReachTarget(bc, pr.rule.Dispatches, targets, make(map[string]bool), make(map[string]bool))
	})
}

func (c *compiler) selectPublishes(pubs []PublishRule, targets map[string]bool) ([]PublishRule, error) {
	if len(pubs) <= 1 || len(targets) == 0 {
		return pubs, nil
	}
	var matched []PublishRule
	for i := range pubs {
		ok, err := c.publishTargetsReach(pubs[i:i+1], targets, make(map[string]bool), make(map[string]bool))
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, pubs[i])
		}
	}
	if len(matched) > 0 {
		return matched, nil
	}
	return pubs, nil
}

func (c *compiler) selectTriggers(bc string, triggers []IdentRef, targets map[string]bool) ([]IdentRef, error) {
	if len(triggers) <= 1 || len(targets) == 0 {
		return triggers, nil
	}
	var matched []IdentRef
	for _, trig := range triggers {
		ok, err := c.triggerTargetsReach(bc, []IdentRef{trig}, targets, make(map[string]bool), make(map[string]bool))
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, trig)
		}
	}
	if len(matched) > 0 {
		return matched, nil
	}
	return triggers, nil
}

func (c *compiler) selectSubscribers(subs []subscriberRef, targets map[string]bool) ([]subscriberRef, error) {
	if len(subs) <= 1 || len(targets) == 0 {
		return subs, nil
	}
	return filterGuardedRules(subs, func(sub *subscriberRef) string {
		return sub.rule.When
	}, func(sub *subscriberRef) (bool, error) {
		if c.callsReachTarget(sub.rule.Calls, targets) {
			return true, nil
		}
		return c.dispatchesReachTarget(sub.bc, sub.rule.Dispatches, targets, make(map[string]bool), make(map[string]bool))
	})
}

func (c *compiler) expandPublish(
	traceID, flowKey, evID, bc, evName string,
	pub *PublishRule,
	targets map[string]bool,
) error {
	ct := c.idx.contracts[pub.Contract.ID]
	if strings.TrimSpace(pub.ViaACL) == "" {
		return fmt.Errorf("choreo spec: publish of contract %q from event %s.%s requires explicit via ACL name", pub.Contract.ID, bc, evName)
	}
	aclName := pub.ViaACL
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
		Synthesized:  c.synthesized,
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
		Synthesized:  c.synthesized,
	})

	subs, err := c.selectSubscribers(c.idx.subscribers[pub.Contract.ID], targets)
	if err != nil {
		return err
	}
	for si := range subs {
		sub := &subs[si]
		if strings.TrimSpace(sub.rule.ViaACL) == "" {
			return fmt.Errorf("choreo spec: subscription to contract %q in policy %s.%s requires explicit via ACL name", pub.Contract.ID, sub.bc, sub.policy.Name)
		}
		inACL := sub.rule.ViaACL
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
			Synthesized:  c.synthesized,
		})

		if err := c.expandPolicyNode(traceID, flowKey, inID, sub.bc, sub.policy, sub.rule.When, sub.rule.Dispatches, sub.rule.Calls, targets); err != nil {
			return err
		}
	}
	return nil
}

func sortedContextNames(ws *Workspace) []string {
	names := make([]string, 0, len(ws.Contexts))
	for name := range ws.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
