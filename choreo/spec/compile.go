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

type reactorRuleRef struct {
	reactor *ReactorDecl
	rule    ReactorRuleDecl
}

type specIndex struct {
	cmds            map[string]map[string]*CommandDecl
	projs           map[string]map[string]*ProjectionDecl
	projSubscribers map[string]map[string][]*ProjectionDecl
	reactions       map[string]map[string][]*ReactionDecl
	reactors        map[string]map[string][]reactorRuleRef
	policies        map[string]map[string]*PolicyDecl
	contracts       map[string]*ContractDecl
	subscribers     map[string][]subscriberRef
}

func buildIndex(ws *Workspace) *specIndex {
	idx := &specIndex{
		cmds:            make(map[string]map[string]*CommandDecl, len(ws.Contexts)),
		projs:           make(map[string]map[string]*ProjectionDecl, len(ws.Contexts)),
		projSubscribers: make(map[string]map[string][]*ProjectionDecl, len(ws.Contexts)),
		reactions:       make(map[string]map[string][]*ReactionDecl, len(ws.Contexts)),
		reactors:        make(map[string]map[string][]reactorRuleRef, len(ws.Contexts)),
		policies:        make(map[string]map[string]*PolicyDecl, len(ws.Contexts)),
		contracts:       make(map[string]*ContractDecl),
		subscribers:     make(map[string][]subscriberRef),
	}
	for bc, mc := range ws.Contexts {
		idx.cmds[bc] = make(map[string]*CommandDecl, len(mc.Commands))
		for _, c := range mc.Commands {
			idx.cmds[bc][c.Name] = c
		}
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
		idx.reactors[bc] = make(map[string][]reactorRuleRef)
		for _, r := range mc.Reactors {
			for i := range r.Rules {
				rule := r.Rules[i]
				idx.reactors[bc][rule.Event.Name] = append(idx.reactors[bc][rule.Event.Name], reactorRuleRef{
					reactor: r,
					rule:    rule,
				})
			}
		}
		idx.policies[bc] = make(map[string]*PolicyDecl, len(mc.Policies))
		for _, pol := range mc.Policies {
			idx.policies[bc][pol.Name] = pol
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

	coveredPublic := make(map[string]bool)
	for _, sc := range ws.Scenarios {
		for _, fl := range sc.Flows {
			key := fl.Context + "." + fl.Command.Name
			coveredPublic[key] = true
			c.emitScenarioFlow(sc.FlowKey, fl)
		}
	}

	bcNames := sortedContextNames(ws)
	for _, bc := range bcNames {
		mc := ws.Contexts[bc]
		cmds := append([]*CommandDecl(nil), mc.Commands...)
		sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
		for _, cmd := range cmds {
			if !cmd.Public {
				continue
			}
			key := bc + "." + cmd.Name
			if len(ws.Scenarios) > 0 && coveredPublic[key] {
				continue
			}
			fl := &ScenarioFlow{
				Context: bc,
				Command: QualifiedRef{Context: bc, Name: cmd.Name},
				Outcome: choreo.OutcomeSucceeded,
			}
			c.emitScenarioFlow("", fl)
		}
	}

	return choreo.Canonicalize(c.raw, opts...)
}

type compiler struct {
	ws       *Workspace
	idx      *specIndex
	raw      []choreo.RawNode
	traceSeq int
	stepSeq  int
}

func (c *compiler) nextStepID() string {
	c.stepSeq++
	return fmt.Sprintf("spec-step-%d", c.stepSeq)
}

func (c *compiler) emitScenarioFlow(flowKey string, fl *ScenarioFlow) {
	c.traceSeq++
	traceID := fmt.Sprintf("spec-trace-%d", c.traceSeq)

	targets := make(map[string]bool, len(fl.Reaches)+len(fl.Publishes))
	for i := range fl.Reaches {
		targets["event:"+fl.Reaches[i].Context+"."+fl.Reaches[i].Name] = true
	}
	for _, p := range fl.Publishes {
		targets["contract:"+p.ID] = true
	}

	c.expandCommand(traceID, flowKey, "", fl.Context, fl.Command.Name, fl.Actor.Name, true, fl.Outcome, targets, 0)
}

func (c *compiler) expandCommand(
	traceID, flowKey, parentID, bc, cmdName, flowActor string,
	isPublic bool,
	outcome choreo.Outcome,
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

	var singleActor string
	var multiActors []string
	if isPublic {
		switch {
		case flowActor != "":
			singleActor = flowActor
		case len(cmd.Actors) == 1:
			singleActor = cmd.Actors[0].Name
		case len(cmd.Actors) > 1:
			names := make([]string, len(cmd.Actors))
			for i, a := range cmd.Actors {
				names[i] = a.Name
			}
			multiActors = choreo.NormalizeActors(names...)
		}
	}

	cmdID := c.nextStepID()
	node := choreo.RawNode{
		ID:            cmdID,
		ParentID:      parentID,
		TraceID:       traceID,
		FlowKey:       flowKey,
		Actor:         singleActor,
		BC:            bc,
		Kind:          choreo.KindCommand,
		Name:          cmd.Name,
		Outcome:       outcome,
		Actors:        multiActors,
		PublicCommand: isPublic,
	}
	if outcome == choreo.OutcomeRejected && len(cmd.Rejects) > 0 {
		node.Error = cmd.Rejects[0]
	}
	c.raw = append(c.raw, node)
	if outcome == choreo.OutcomeRejected {
		return
	}

	selectedEmits := c.selectEmittedEvents(bc, cmd.Emits, targets)
	for _, evRef := range selectedEmits {
		c.expandEvent(traceID, flowKey, cmdID, bc, evRef.Name, targets, depth+1)
	}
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
	reactors := c.idx.reactors[curBC][curEvent]
	for i := range reactors {
		if c.reactorRuleReachesTarget(curBC, &reactors[i].rule, targets, visited, depth) {
			return true
		}
	}
	return false
}

func (c *compiler) reactorRuleReachesTarget(
	curBC string,
	rule *ReactorRuleDecl,
	targets, visited map[string]bool,
	depth int,
) bool {
	if c.publishTargetsReach(rule.Publishes, targets, visited, depth) {
		return true
	}
	if c.triggerTargetsReach(curBC, rule.Triggers, targets, visited, depth) {
		return true
	}
	return c.dispatchesReachTarget(curBC, rule.Dispatches, targets, visited, depth)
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
			if c.dispatchesReachTarget(subs[si].bc, subs[si].rule.Dispatches, targets, visited, depth) {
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
			if c.dispatchesReachTarget(curBC, pol.Dispatches, targets, visited, depth) {
				return true
			}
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

	for _, proj := range c.idx.projSubscribers[bc][evName] {
		c.emitProjectionNode(traceID, flowKey, evID, bc, proj.Name, proj)
	}
	for _, rx := range c.idx.reactions[bc][evName] {
		c.expandReaction(traceID, flowKey, evID, bc, evName, rx, targets, depth)
	}
	for i := range c.idx.reactors[bc][evName] {
		rr := &c.idx.reactors[bc][evName][i]
		c.expandReactorRule(traceID, flowKey, evID, bc, evName, rr.reactor, &rr.rule, targets, depth)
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

func (c *compiler) expandReactorRule(
	traceID, flowKey, evID, bc, evName string,
	r *ReactorDecl,
	rule *ReactorRuleDecl,
	targets map[string]bool,
	depth int,
) {
	reactorID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:       reactorID,
		ParentID: evID,
		TraceID:  traceID,
		FlowKey:  flowKey,
		BC:       bc,
		Kind:     choreo.KindReactor,
		Name:     r.Name,
		Outcome:  choreo.OutcomeSucceeded,
	})

	for i := range rule.Publishes {
		c.expandPublish(traceID, flowKey, reactorID, bc, evName, &rule.Publishes[i], targets, depth)
	}
	c.expandTriggers(traceID, flowKey, reactorID, bc, rule.Triggers, targets, depth)
	for _, disp := range rule.Dispatches {
		c.expandCommand(traceID, flowKey, reactorID, bc, disp.Name, "", false, choreo.OutcomeSucceeded, targets, depth+1)
	}
}

func (c *compiler) expandReaction(
	traceID, flowKey, evID, bc, evName string,
	rx *ReactionDecl,
	targets map[string]bool,
	depth int,
) {
	for _, projRef := range rx.Projects {
		c.emitProjectionNode(traceID, flowKey, evID, bc, projRef.Name, c.idx.projs[bc][projRef.Name])
	}

	for i := range rx.Publishes {
		c.expandPublish(traceID, flowKey, evID, bc, evName, &rx.Publishes[i], targets, depth)
	}

	c.expandTriggers(traceID, flowKey, evID, bc, rx.Triggers, targets, depth)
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
		})
		for _, disp := range pol.Dispatches {
			c.expandCommand(traceID, flowKey, polID, bc, disp.Name, "", false, choreo.OutcomeSucceeded, targets, depth+1)
		}
	}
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

	subs := c.idx.subscribers[pub.Contract.ID]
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

		polID := c.nextStepID()
		c.raw = append(c.raw, choreo.RawNode{
			ID:       polID,
			ParentID: inID,
			TraceID:  traceID,
			FlowKey:  flowKey,
			BC:       sub.bc,
			Kind:     choreo.KindPolicy,
			Name:     sub.policy.Name,
			Outcome:  choreo.OutcomeSucceeded,
		})

		for _, disp := range sub.rule.Dispatches {
			c.expandCommand(traceID, flowKey, polID, sub.bc, disp.Name, "", false, choreo.OutcomeSucceeded, targets, depth+1)
		}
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
