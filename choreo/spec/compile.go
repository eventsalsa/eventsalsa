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

type cmdExternalSource struct {
	name   string
	viaACL string
}

type specIndex struct {
	cmds            map[string]map[string]*CommandDecl
	events          map[string]map[string]bool
	actors          map[string]map[string]*ActorDecl
	externals       map[string]map[string]*ExternalDecl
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

type compiler struct {
	ws          *Workspace
	idx         *specIndex
	raw         []choreo.RawNode
	traceSeq    int
	stepSeq     int
	synthesized bool
}

type stepExec struct {
	cmdRules      map[string]*StepRule
	cmdUsed       map[string]bool
	policyRej     map[string]*StepRule
	policyRejUse  map[string]bool
	policyWhen    map[string]map[string]bool
	whenUsed      map[string]map[string]bool
	eventWhen     map[string]map[string]bool
	eventWhenUsed map[string]map[string]bool
	extRej        map[string]*StepRule
	extRejUsed    map[string]bool
	visiting      map[string]bool
	traceID       string
	flowKey       string
	synthesized   bool
}

func newStepExec(traceID, flowKey string, synthesized bool) *stepExec {
	return &stepExec{
		traceID:       traceID,
		flowKey:       flowKey,
		synthesized:   synthesized,
		cmdRules:      make(map[string]*StepRule),
		cmdUsed:       make(map[string]bool),
		policyRej:     make(map[string]*StepRule),
		policyRejUse:  make(map[string]bool),
		policyWhen:    make(map[string]map[string]bool),
		whenUsed:      make(map[string]map[string]bool),
		eventWhen:     make(map[string]map[string]bool),
		eventWhenUsed: make(map[string]map[string]bool),
		extRej:        make(map[string]*StepRule),
		extRejUsed:    make(map[string]bool),
		visiting:      make(map[string]bool),
	}
}

func buildIndex(ws *Workspace) (*specIndex, error) {
	idx := &specIndex{
		cmds:            make(map[string]map[string]*CommandDecl, len(ws.Contexts)),
		events:          make(map[string]map[string]bool, len(ws.Contexts)),
		actors:          make(map[string]map[string]*ActorDecl, len(ws.Contexts)),
		externals:       make(map[string]map[string]*ExternalDecl, len(ws.Contexts)),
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
	idx.events[bc] = make(map[string]bool, len(mc.Events))
	for _, ev := range mc.Events {
		idx.events[bc][ev.Name] = true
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
	if err := indexActors(idx, bc, mc.Actors); err != nil {
		return err
	}
	return indexExternals(idx, bc, mc.Externals)
}

func indexActors(idx *specIndex, bc string, actors []*ActorDecl) error {
	idx.actors[bc] = make(map[string]*ActorDecl, len(actors))
	actorSets := make(map[string]map[string]bool)
	for _, act := range actors {
		if _, exists := idx.actors[bc][act.Name]; !exists {
			idx.actors[bc][act.Name] = act
		}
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
	return nil
}

func indexExternals(idx *specIndex, bc string, externals []*ExternalDecl) error {
	idx.externals[bc] = make(map[string]*ExternalDecl, len(externals))
	extMaps := make(map[string]map[string]cmdExternalSource)
	for _, ext := range externals {
		if _, exists := idx.externals[bc][ext.Name]; !exists {
			idx.externals[bc][ext.Name] = ext
		}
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
	initiatorActor initiatorKind = iota + 1
	initiatorExternal
)

type entryKey struct {
	bc   string
	cmd  string
	name string
	kind initiatorKind
}

func markCoveredEntry(covered map[entryKey]bool, st *ScenarioStep) {
	if st.Actor.Name != "" {
		covered[entryKey{bc: st.Context, cmd: st.Command.Name, kind: initiatorActor, name: st.Actor.Name}] = true
	}
	if st.External.Name != "" {
		covered[entryKey{bc: st.Context, cmd: st.Command.Name, kind: initiatorExternal, name: st.External.Name}] = true
	}
}

func (c *compiler) synthesizeUncoveredEntries(
	bc, cmdName string,
	actors []string,
	exts []cmdExternalSource,
	covered map[entryKey]bool,
) error {
	for _, actor := range actors {
		if covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorActor, name: actor}] {
			continue
		}
		st := &ScenarioStep{
			Context: bc,
			Command: QualifiedRef{Context: bc, Name: cmdName},
			Actor:   IdentRef{Name: actor},
			Outcome: choreo.OutcomeSucceeded,
		}
		if err := c.emitScenarioStep("", st, true); err != nil {
			return err
		}
	}
	for i := range exts {
		if covered[entryKey{bc: bc, cmd: cmdName, kind: initiatorExternal, name: exts[i].name}] {
			continue
		}
		st := &ScenarioStep{
			Context:  bc,
			Command:  QualifiedRef{Context: bc, Name: cmdName},
			External: IdentRef{Name: exts[i].name},
			Outcome:  choreo.OutcomeSucceeded,
		}
		if err := c.emitScenarioStep("", st, true); err != nil {
			return err
		}
	}
	return nil
}

// CompileSnapshot compiles only declared scenarios in ws into a canonical deterministic choreo.Snapshot.
func CompileSnapshot(ws *Workspace, opts ...choreo.CompileOption) (*choreo.Snapshot, error) {
	return compileWorkspace(ws, false, opts...)
}

// CompilePreviewSnapshot compiles all declared scenarios in ws and synthesizes one distinct
// Synthesized: true flow per uncovered declared actor and external dispatch. Inside synthesized
// preview flows, all declared multi-emit events and guarded policy rules expand.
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
		ws:  ws,
		idx: idx,
	}

	coveredEntry := make(map[entryKey]bool)
	for _, sc := range ws.Scenarios {
		for _, st := range sc.Steps {
			markCoveredEntry(coveredEntry, st)
			if err := c.emitScenarioStep(sc.FlowKey, st, false); err != nil {
				return nil, err
			}
		}
	}

	if includeUncovered {
		for _, bc := range sortedContextNames(ws) {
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

func compileStepSnapshot(ws *Workspace, idx *specIndex, flowKey string, st *ScenarioStep) (*choreo.Snapshot, error) {
	c := &compiler{
		ws:  ws,
		idx: idx,
	}
	if err := c.emitScenarioStep(flowKey, st, false); err != nil {
		return nil, err
	}
	return choreo.Canonicalize(c.raw)
}

func (c *compiler) nextStepID() string {
	c.stepSeq++
	return fmt.Sprintf("spec-step-%d", c.stepSeq)
}

func (c *compiler) emitScenarioStep(flowKey string, st *ScenarioStep, synthesized bool) error {
	prevSynthesized := c.synthesized
	c.synthesized = synthesized
	defer func() { c.synthesized = prevSynthesized }()

	c.traceSeq++
	traceID := fmt.Sprintf("spec-trace-%d", c.traceSeq)
	se := newStepExec(traceID, flowKey, synthesized)

	cmd, err := c.lookupCommand(st.Context, st.Command.Name)
	if err != nil {
		return err
	}
	if !synthesized {
		if err := c.validateEntryStep(flowKey, st, cmd); err != nil {
			return err
		}
		if err := c.populateStepRules(flowKey, st, se); err != nil {
			return err
		}
	}

	if err := c.expandEntryCommand(se, st, cmd); err != nil {
		return err
	}
	if !synthesized {
		return validateUnusedRules(flowKey, st, se)
	}
	return nil
}

func (c *compiler) validateEntryStep(flowKey string, st *ScenarioStep, cmd *CommandDecl) error {
	hasActor := st.Actor.Name != ""
	hasExt := st.External.Name != ""
	if hasActor == hasExt {
		return fmt.Errorf("choreo spec: scenario %q step %s.%s must declare exactly one initiator ('by <Actor>' or 'from <External>')", flowKey, st.Context, st.Command.Name)
	}
	if st.Noop || st.Outcome == choreo.OutcomeRejected {
		if st.HasBody || len(st.Rules) > 0 || len(st.Emits) > 0 {
			return fmt.Errorf("choreo spec: scenario %q step %s.%s with rejected/noop outcome cannot declare emits or rules", flowKey, st.Context, st.Command.Name)
		}
		return nil
	}
	if st.HasBody && len(st.Rules) == 0 {
		return fmt.Errorf("choreo spec: scenario %q step %s.%s must not have an empty body block", flowKey, st.Context, st.Command.Name)
	}
	if len(st.Emits) > 0 {
		return validateSelectedEmits(flowKey, st.Context, cmd, st.Emits)
	}
	if len(cmd.Emits) > 1 {
		names := identRefNames(cmd.Emits)
		return fmt.Errorf("choreo spec: scenario %q step %s.%s emits %d events (%s); specify '-> <Event>'", flowKey, st.Context, st.Command.Name, len(cmd.Emits), strings.Join(names, ", "))
	}
	return nil
}

func validateSelectedEmits(flowKey, bc string, cmd *CommandDecl, selected []IdentRef) error {
	allowed := make(map[string]bool, len(cmd.Emits))
	for _, ev := range cmd.Emits {
		allowed[ev.Name] = true
	}
	seen := make(map[string]bool, len(selected))
	for _, ev := range selected {
		if seen[ev.Name] {
			return fmt.Errorf("choreo spec: duplicate emitted event %q for %s.%s in scenario %q", ev.Name, bc, cmd.Name, flowKey)
		}
		seen[ev.Name] = true
		if !allowed[ev.Name] {
			return fmt.Errorf("choreo spec: command %s.%s does not emit %q (scenario %q)", bc, cmd.Name, ev.Name, flowKey)
		}
	}
	return nil
}

func (c *compiler) populateStepRules(flowKey string, st *ScenarioStep, se *stepExec) error {
	entryKey := st.Context + "." + st.Command.Name
	for i := range st.Rules {
		r := &st.Rules[i]
		targetKey := r.Target.Context + "." + r.Target.Name
		if targetKey == entryKey {
			return fmt.Errorf("choreo spec: scenario %q step %s cannot repeat entry command inside its own rule block", flowKey, entryKey)
		}
		if _, ok := c.idx.cmds[r.Target.Context]; !ok {
			return fmt.Errorf("choreo spec: undeclared context %q in scenario %q", r.Target.Context, flowKey)
		}
		if err := c.registerStepRule(flowKey, targetKey, r, se); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) registerStepRule(flowKey, targetKey string, r *StepRule, se *stepExec) error {
	cmd := c.idx.cmds[r.Target.Context][r.Target.Name]
	pol := c.idx.policies[r.Target.Context][r.Target.Name]
	ext := c.idx.externals[r.Target.Context][r.Target.Name]
	hasEvent := c.idx.events[r.Target.Context][r.Target.Name]
	reactions := c.idx.reactions[r.Target.Context][r.Target.Name]

	if r.Kind == StepRuleWhen {
		switch {
		case pol != nil && policyHasGuard(pol, r.When):
			return c.registerPolicyRule(flowKey, targetKey, pol, r, se)
		case hasEvent && eventHasPublishGuard(reactions, r.When):
			return registerEventRule(flowKey, targetKey, reactions, r, se)
		case pol != nil:
			return c.registerPolicyRule(flowKey, targetKey, pol, r, se)
		case hasEvent:
			return registerEventRule(flowKey, targetKey, reactions, r, se)
		case cmd != nil:
			return c.registerCommandRule(flowKey, targetKey, cmd, r, se)
		case ext != nil:
			return registerExternalRule(flowKey, targetKey, r, se)
		default:
			return fmt.Errorf("choreo spec: undeclared step rule target %s in scenario %q", targetKey, flowKey)
		}
	}

	switch {
	case cmd != nil:
		return c.registerCommandRule(flowKey, targetKey, cmd, r, se)
	case pol != nil:
		return c.registerPolicyRule(flowKey, targetKey, pol, r, se)
	case ext != nil:
		return registerExternalRule(flowKey, targetKey, r, se)
	case hasEvent:
		return registerEventRule(flowKey, targetKey, reactions, r, se)
	default:
		return fmt.Errorf("choreo spec: undeclared step rule target %s in scenario %q", targetKey, flowKey)
	}
}

func (c *compiler) registerCommandRule(flowKey, targetKey string, cmd *CommandDecl, r *StepRule, se *stepExec) error {
	if r.Kind == StepRuleWhen {
		return fmt.Errorf("choreo spec: command %s cannot use 'when' rule in scenario %q", targetKey, flowKey)
	}
	if _, dup := se.cmdRules[targetKey]; dup {
		return fmt.Errorf("choreo spec: duplicate rule for command %s in scenario %q", targetKey, flowKey)
	}
	if r.Kind == StepRuleEmits {
		if err := validateSelectedEmits(flowKey, r.Target.Context, cmd, r.Emits); err != nil {
			return err
		}
	}
	se.cmdRules[targetKey] = r
	return nil
}

func (c *compiler) registerPolicyRule(flowKey, targetKey string, pol *PolicyDecl, r *StepRule, se *stepExec) error {
	switch r.Kind {
	case StepRuleWhen:
		if strings.TrimSpace(r.When) == "" {
			return fmt.Errorf("choreo spec: policy %s 'when' guard must not be empty in scenario %q", targetKey, flowKey)
		}
		if !policyHasGuard(pol, r.When) {
			return fmt.Errorf("choreo spec: policy %s has no rule with guard %q (scenario %q)", targetKey, r.When, flowKey)
		}
		if se.policyWhen[targetKey] == nil {
			se.policyWhen[targetKey] = make(map[string]bool)
		}
		if se.policyWhen[targetKey][r.When] {
			return fmt.Errorf("choreo spec: duplicate 'when %q' rule for policy %s in scenario %q", r.When, targetKey, flowKey)
		}
		se.policyWhen[targetKey][r.When] = true
		return nil
	case StepRuleRejected:
		if _, dup := se.policyRej[targetKey]; dup {
			return fmt.Errorf("choreo spec: duplicate rejected rule for policy %s in scenario %q", targetKey, flowKey)
		}
		se.policyRej[targetKey] = r
		return nil
	default:
		return fmt.Errorf("choreo spec: policy %s only supports '-> rejected' or 'when \"...\"' in scenario %q", targetKey, flowKey)
	}
}

func registerExternalRule(flowKey, targetKey string, r *StepRule, se *stepExec) error {
	if r.Kind != StepRuleRejected {
		return fmt.Errorf("choreo spec: external %s only supports '-> rejected' in scenario %q", targetKey, flowKey)
	}
	if _, dup := se.extRej[targetKey]; dup {
		return fmt.Errorf("choreo spec: duplicate rejected rule for external %s in scenario %q", targetKey, flowKey)
	}
	se.extRej[targetKey] = r
	return nil
}

func registerEventRule(flowKey, targetKey string, reactions []*ReactionDecl, r *StepRule, se *stepExec) error {
	if r.Kind != StepRuleWhen {
		return fmt.Errorf("choreo spec: event %s only supports 'when \"...\"' in scenario %q", targetKey, flowKey)
	}
	if strings.TrimSpace(r.When) == "" {
		return fmt.Errorf("choreo spec: event %s 'when' guard must not be empty in scenario %q", targetKey, flowKey)
	}
	if !eventHasPublishGuard(reactions, r.When) {
		return fmt.Errorf("choreo spec: event %s has no publish rule with guard %q (scenario %q)", targetKey, r.When, flowKey)
	}
	if se.eventWhen[targetKey] == nil {
		se.eventWhen[targetKey] = make(map[string]bool)
	}
	if se.eventWhen[targetKey][r.When] {
		return fmt.Errorf("choreo spec: duplicate 'when %q' rule for event %s in scenario %q", r.When, targetKey, flowKey)
	}
	se.eventWhen[targetKey][r.When] = true
	return nil
}

func eventHasPublishGuard(reactions []*ReactionDecl, guard string) bool {
	for _, rx := range reactions {
		for i := range rx.Publishes {
			if rx.Publishes[i].When == guard {
				return true
			}
		}
	}
	return false
}

func policyHasGuard(pol *PolicyDecl, guard string) bool {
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

func validateUnusedRules(flowKey string, st *ScenarioStep, se *stepExec) error {
	entry := st.Context + "." + st.Command.Name
	for _, k := range sortedBoolKeysMap(se.cmdRules) {
		if !se.cmdUsed[k] {
			return fmt.Errorf("choreo spec: unused step rule for command %s in scenario %q step %s", k, flowKey, entry)
		}
	}
	for _, k := range sortedBoolKeysMap(se.policyRej) {
		if !se.policyRejUse[k] {
			return fmt.Errorf("choreo spec: unused step rule for policy %s -> rejected in scenario %q step %s", k, flowKey, entry)
		}
	}
	for _, k := range sortedBoolKeysMap(se.extRej) {
		if !se.extRejUsed[k] {
			return fmt.Errorf("choreo spec: unused step rule for external %s -> rejected in scenario %q step %s", k, flowKey, entry)
		}
	}
	for _, k := range sortedBoolKeysMap(se.policyWhen) {
		for _, g := range sortedBoolKeysMap(se.policyWhen[k]) {
			if se.whenUsed[k] == nil || !se.whenUsed[k][g] {
				return fmt.Errorf("choreo spec: unused step rule for policy %s when %q in scenario %q step %s", k, g, flowKey, entry)
			}
		}
	}
	for _, k := range sortedBoolKeysMap(se.eventWhen) {
		for _, g := range sortedBoolKeysMap(se.eventWhen[k]) {
			if se.eventWhenUsed[k] == nil || !se.eventWhenUsed[k][g] {
				return fmt.Errorf("choreo spec: unused step rule for event %s when %q in scenario %q step %s", k, g, flowKey, entry)
			}
		}
	}
	return nil
}

func sortedBoolKeysMap[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (c *compiler) expandEntryCommand(se *stepExec, st *ScenarioStep, cmd *CommandDecl) error {
	visitKey := st.Context + "." + cmd.Name
	if se.visiting[visitKey] {
		return fmt.Errorf("choreo spec: causal cycle detected at command %s", visitKey)
	}
	se.visiting[visitKey] = true
	defer delete(se.visiting, visitKey)

	parentID, actor, external, err := c.resolveEntryInitiation(se, st, cmd)
	if err != nil {
		return err
	}

	cmdID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          cmdID,
		ParentID:    parentID,
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
		Actor:       actor,
		External:    external,
		BC:          st.Context,
		Kind:        choreo.KindCommand,
		Name:        cmd.Name,
		Outcome:     st.Outcome,
		Synthesized: c.synthesized,
	})
	if st.Noop || st.Outcome == choreo.OutcomeRejected {
		return nil
	}
	emits := cmd.Emits
	if len(st.Emits) > 0 {
		emits = st.Emits
	}
	for _, evRef := range emits {
		if err := c.expandEvent(se, cmdID, st.Context, evRef.Name); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) resolveEntryInitiation(se *stepExec, st *ScenarioStep, cmd *CommandDecl) (parentID, actor, external string, err error) {
	key := st.Context + "." + cmd.Name
	if st.Actor.Name != "" {
		if !containsString(c.idx.cmdActors[key], st.Actor.Name) {
			return "", "", "", fmt.Errorf("choreo spec: actor %q does not dispatch %s in scenario %q", st.Actor.Name, key, se.flowKey)
		}
		return "", st.Actor.Name, "", nil
	}
	if st.External.Name != "" {
		var extSrc *cmdExternalSource
		exts := c.idx.cmdExternals[key]
		for i := range exts {
			if exts[i].name == st.External.Name {
				extSrc = &exts[i]
				break
			}
		}
		if extSrc == nil {
			return "", "", "", fmt.Errorf("choreo spec: external %q does not dispatch %s in scenario %q", st.External.Name, key, se.flowKey)
		}
		if strings.TrimSpace(extSrc.viaACL) == "" {
			return "", "", "", fmt.Errorf("choreo spec: external %q dispatching %s requires explicit via ACL name", extSrc.name, key)
		}
		extNodeID := c.nextStepID()
		inID := c.nextStepID()
		c.raw = append(c.raw,
			choreo.RawNode{
				ID:          extNodeID,
				TraceID:     se.traceID,
				FlowKey:     se.flowKey,
				BC:          "",
				Kind:        choreo.KindExternal,
				Name:        extSrc.name,
				Outcome:     choreo.OutcomeSucceeded,
				Synthesized: c.synthesized,
			},
			choreo.RawNode{
				ID:           inID,
				ParentID:     extNodeID,
				TraceID:      se.traceID,
				FlowKey:      se.flowKey,
				BC:           st.Context,
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryInboundACL,
				Name:         extSrc.viaACL,
				External:     extSrc.name,
				Mapping:      fmt.Sprintf("%s -> %s", extSrc.name, key),
				Outcome:      choreo.OutcomeSucceeded,
				Synthesized:  c.synthesized,
			},
		)
		return inID, "", extSrc.name, nil
	}
	return "", "", "", fmt.Errorf("choreo spec: scenario %q step %s requires an initiator", se.flowKey, key)
}

func (c *compiler) expandDownstreamCommand(se *stepExec, parentID, bc, cmdName string) error {
	cmd, err := c.lookupCommand(bc, cmdName)
	if err != nil {
		return err
	}
	visitKey := bc + "." + cmdName
	if se.visiting[visitKey] {
		return fmt.Errorf("choreo spec: causal cycle detected at command %s", visitKey)
	}
	se.visiting[visitKey] = true
	defer delete(se.visiting, visitKey)

	outcome := choreo.OutcomeSucceeded
	emits := cmd.Emits
	if !se.synthesized {
		if r, ok := se.cmdRules[visitKey]; ok {
			se.cmdUsed[visitKey] = true
			switch r.Kind {
			case StepRuleRejected:
				return c.appendCommandNode(se, parentID, bc, cmd.Name, choreo.OutcomeRejected)
			case StepRuleNoop:
				return c.appendCommandNode(se, parentID, bc, cmd.Name, choreo.OutcomeSucceeded)
			case StepRuleEmits:
				emits = r.Emits
			case StepRuleWhen:
				return fmt.Errorf("choreo spec: command %s cannot use 'when' rule in scenario %q", visitKey, se.flowKey)
			}
		} else if len(cmd.Emits) > 1 {
			names := identRefNames(cmd.Emits)
			return fmt.Errorf("choreo spec: downstream command %s emits %d events (%s); add rule '%s -> <Event>' in scenario %q", visitKey, len(cmd.Emits), strings.Join(names, ", "), visitKey, se.flowKey)
		}
	}

	cmdID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          cmdID,
		ParentID:    parentID,
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
		BC:          bc,
		Kind:        choreo.KindCommand,
		Name:        cmd.Name,
		Outcome:     outcome,
		Synthesized: c.synthesized,
	})
	for _, evRef := range emits {
		if err := c.expandEvent(se, cmdID, bc, evRef.Name); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) appendCommandNode(se *stepExec, parentID, bc, name string, outcome choreo.Outcome) error {
	c.raw = append(c.raw, choreo.RawNode{
		ID:          c.nextStepID(),
		ParentID:    parentID,
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
		BC:          bc,
		Kind:        choreo.KindCommand,
		Name:        name,
		Outcome:     outcome,
		Synthesized: c.synthesized,
	})
	return nil
}

func (c *compiler) expandEvent(se *stepExec, cmdID, bc, evName string) error {
	evID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          evID,
		ParentID:    cmdID,
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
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
		if err := c.emitProjectionNode(se, evID, bc, proj.Name, proj); err != nil {
			return err
		}
	}
	for _, rx := range c.idx.reactions[bc][evName] {
		if err := c.emitReactionProjections(se, evID, bc, rx, emittedProjs); err != nil {
			return err
		}
	}
	for _, rx := range c.idx.reactions[bc][evName] {
		if err := c.expandReaction(se, evID, bc, evName, rx); err != nil {
			return err
		}
	}
	for i := range c.idx.policyEvents[bc][evName] {
		pr := &c.idx.policyEvents[bc][evName][i]
		polKey := bc + "." + pr.policy.Name
		if !c.shouldFireGuard(se, polKey, pr.rule.When) {
			continue
		}
		if err := c.expandPolicyNode(se, evID, bc, pr.policy, pr.rule.When, pr.rule.Dispatches, pr.rule.Calls); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) shouldFireGuard(se *stepExec, polKey, when string) bool {
	return shouldFireGuardIn(se, se.policyWhen, se.whenUsed, polKey, when)
}

func shouldFireGuardIn(se *stepExec, active, used map[string]map[string]bool, key, when string) bool {
	if when == "" || se.synthesized {
		return true
	}
	if !active[key][when] {
		return false
	}
	if used[key] == nil {
		used[key] = make(map[string]bool)
	}
	used[key][when] = true
	return true
}

func (c *compiler) emitProjectionNode(se *stepExec, evID, bc, name string, proj *ProjectionDecl) error {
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
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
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

func (c *compiler) emitReactionProjections(se *stepExec, evID, bc string, rx *ReactionDecl, emittedProjs map[string]bool) error {
	for _, projRef := range rx.Projects {
		if emittedProjs[projRef.Name] {
			continue
		}
		emittedProjs[projRef.Name] = true
		if err := c.emitProjectionNode(se, evID, bc, projRef.Name, c.idx.projs[bc][projRef.Name]); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) expandReaction(se *stepExec, evID, bc, evName string, rx *ReactionDecl) error {
	for i := range rx.Publishes {
		if err := c.expandPublish(se, evID, bc, evName, &rx.Publishes[i]); err != nil {
			return err
		}
	}
	for _, trigRef := range rx.Triggers {
		pol, err := c.lookupPolicy(bc, trigRef.Name)
		if err != nil {
			return err
		}
		if err := c.expandPolicyNode(se, evID, bc, pol, "", pol.Dispatches, pol.Calls); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) expandPolicyNode(
	se *stepExec,
	parentID, bc string,
	pol *PolicyDecl,
	when string,
	dispatches []IdentRef,
	calls []CallRule,
) error {
	polKey := bc + "." + pol.Name
	var metadata map[string]any
	if when != "" {
		metadata = map[string]any{"when": when}
	}
	_, polRejected := se.policyRej[polKey]
	if se.synthesized {
		polRejected = false
	}
	polOutcome := choreo.OutcomeSucceeded
	if polRejected {
		se.policyRejUse[polKey] = true
		polOutcome = choreo.OutcomeRejected
	}

	polID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:          polID,
		ParentID:    parentID,
		TraceID:     se.traceID,
		FlowKey:     se.flowKey,
		BC:          bc,
		Kind:        choreo.KindPolicy,
		Name:        pol.Name,
		Outcome:     polOutcome,
		Metadata:    metadata,
		Synthesized: c.synthesized,
	})

	if err := c.expandPolicyCalls(se, polID, bc, pol.Name, calls, polRejected); err != nil {
		return err
	}
	return c.expandPolicyDispatches(se, polID, bc, dispatches, polRejected)
}

func (c *compiler) expandPolicyCalls(se *stepExec, polID, bc, polName string, calls []CallRule, polRejected bool) error {
	for i := range calls {
		extKey := bc + "." + calls[i].External.Name
		_, extRejected := se.extRej[extKey]
		if se.synthesized {
			extRejected = false
		}
		if polRejected && !extRejected {
			continue
		}
		callOutcome := choreo.OutcomeSucceeded
		if extRejected {
			se.extRejUsed[extKey] = true
			callOutcome = choreo.OutcomeRejected
		}
		if err := c.emitCall(se, polID, bc, polName, &calls[i], callOutcome); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) expandPolicyDispatches(se *stepExec, polID, bc string, dispatches []IdentRef, polRejected bool) error {
	for _, disp := range dispatches {
		dispKey := bc + "." + disp.Name
		if polRejected {
			if r := se.cmdRules[dispKey]; r != nil && r.Kind == StepRuleRejected {
				se.cmdUsed[dispKey] = true
				if err := c.appendCommandNode(se, polID, bc, disp.Name, choreo.OutcomeRejected); err != nil {
					return err
				}
			}
			continue
		}
		if err := c.expandDownstreamCommand(se, polID, bc, disp.Name); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) emitCall(se *stepExec, polID, bc, polName string, cr *CallRule, outcome choreo.Outcome) error {
	if strings.TrimSpace(cr.ViaACL) == "" {
		return fmt.Errorf("choreo spec: call to external %q from policy %s.%s requires explicit via ACL name", cr.External.Name, bc, polName)
	}
	outID := c.nextStepID()
	c.raw = append(c.raw,
		choreo.RawNode{
			ID:           outID,
			ParentID:     polID,
			TraceID:      se.traceID,
			FlowKey:      se.flowKey,
			BC:           bc,
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryOutboundACL,
			Name:         cr.ViaACL,
			External:     cr.External.Name,
			Mapping:      fmt.Sprintf("%s.%s -> %s", bc, polName, cr.External.Name),
			Outcome:      outcome,
			Synthesized:  c.synthesized,
		},
		choreo.RawNode{
			ID:          c.nextStepID(),
			ParentID:    outID,
			TraceID:     se.traceID,
			FlowKey:     se.flowKey,
			BC:          "",
			Kind:        choreo.KindExternal,
			Name:        cr.External.Name,
			Outcome:     outcome,
			Synthesized: c.synthesized,
		},
	)
	return nil
}

func (c *compiler) expandPublish(se *stepExec, evID, bc, evName string, pub *PublishRule) error {
	evKey := bc + "." + evName
	if !shouldFireGuardIn(se, se.eventWhen, se.eventWhenUsed, evKey, pub.When) {
		return nil
	}
	ct := c.idx.contracts[pub.Contract.ID]
	if ct == nil {
		return fmt.Errorf("choreo spec: undeclared contract %q published from event %s.%s", pub.Contract.ID, bc, evName)
	}
	if strings.TrimSpace(pub.ViaACL) == "" {
		return fmt.Errorf("choreo spec: publish of contract %q from event %s.%s requires explicit via ACL name", pub.Contract.ID, bc, evName)
	}
	display := ct.DisplayName
	if display == "" {
		display = defaultContractDisplayName(pub.Contract.ID)
	}

	var metadata map[string]any
	if pub.When != "" {
		metadata = map[string]any{"when": pub.When}
	}

	outID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:           outID,
		ParentID:     evID,
		TraceID:      se.traceID,
		FlowKey:      se.flowKey,
		BC:           bc,
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryOutboundACL,
		Name:         pub.ViaACL,
		Contract:     pub.Contract.ID,
		Mapping:      fmt.Sprintf("domain.%s -> %s", evName, pub.Contract.ID),
		Outcome:      choreo.OutcomeSucceeded,
		Metadata:     metadata,
		Synthesized:  c.synthesized,
	})

	ieID := c.nextStepID()
	c.raw = append(c.raw, choreo.RawNode{
		ID:           ieID,
		ParentID:     outID,
		TraceID:      se.traceID,
		FlowKey:      se.flowKey,
		BC:           bc,
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryIntegrationEvent,
		Name:         display,
		Contract:     pub.Contract.ID,
		Mapping:      "Published integration contract",
		Outcome:      choreo.OutcomeSucceeded,
		Synthesized:  c.synthesized,
	})

	for si := range c.idx.subscribers[pub.Contract.ID] {
		sub := &c.idx.subscribers[pub.Contract.ID][si]
		polKey := sub.bc + "." + sub.policy.Name
		if !c.shouldFireGuard(se, polKey, sub.rule.When) {
			continue
		}
		if strings.TrimSpace(sub.rule.ViaACL) == "" {
			return fmt.Errorf("choreo spec: subscription to contract %q in policy %s.%s requires explicit via ACL name", pub.Contract.ID, sub.bc, sub.policy.Name)
		}
		inID := c.nextStepID()
		c.raw = append(c.raw, choreo.RawNode{
			ID:           inID,
			ParentID:     ieID,
			TraceID:      se.traceID,
			FlowKey:      se.flowKey,
			BC:           sub.bc,
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Name:         sub.rule.ViaACL,
			Contract:     pub.Contract.ID,
			Outcome:      choreo.OutcomeSucceeded,
			Synthesized:  c.synthesized,
		})
		if err := c.expandPolicyNode(se, inID, sub.bc, sub.policy, sub.rule.When, sub.rule.Dispatches, sub.rule.Calls); err != nil {
			return err
		}
	}
	return nil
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

func sortedContextNames(ws *Workspace) []string {
	names := make([]string, 0, len(ws.Contexts))
	for name := range ws.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func identRefNames(refs []IdentRef) []string {
	names := make([]string, len(refs))
	for i := range refs {
		names[i] = refs[i].Name
	}
	return names
}
