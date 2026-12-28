package spec

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"eventsalsa.dev/choreo"
)

// VerifyConfig configures conformance checks between a .choreo Workspace and a live Snapshot.
type VerifyConfig struct {
	AllowUnexercised bool
}

// Mismatch describes one structural divergence between the specification and live execution.
type Mismatch struct {
	Kind    string `json:"kind"`
	BC      string `json:"bc,omitempty"`
	Element string `json:"element"`
	Detail  string `json:"detail"`
}

// VerifyReport aggregates conformance results across nodes, edges, versions, and scenarios.
type VerifyReport struct {
	Mismatches []Mismatch `json:"mismatches,omitempty"`
	OK         bool       `json:"ok"`
}

// Verify checks live against ws and reports undeclared behavior, missing flows, version drift, and scenario errors.
func Verify(ws *Workspace, live *choreo.Snapshot, cfg VerifyConfig) (*VerifyReport, error) {
	if ws == nil {
		return nil, errors.New("choreo spec: workspace cannot be nil")
	}
	if live == nil {
		return nil, errors.New("choreo spec: live snapshot cannot be nil")
	}

	model, idx, err := buildVerifyModel(ws)
	if err != nil {
		return nil, err
	}

	compiledSteps, allowedRejByFlow, err := compileScenarioSteps(ws, idx, model)
	if err != nil {
		return nil, err
	}

	var mismatches []Mismatch
	if strings.TrimSpace(live.Version) != choreo.SnapshotVersion {
		mismatches = append(mismatches, Mismatch{
			Kind:    "version-mismatch",
			Element: "snapshot",
			Detail:  fmt.Sprintf("snapshot version %q does not match expected %q", live.Version, choreo.SnapshotVersion),
		})
	}

	liveByID, idMismatches := indexLiveNodes(live.Nodes)
	mismatches = append(mismatches, idMismatches...)
	hasIncoming, validEdges, integrityMismatches := validateSnapshotIntegrity(live, liveByID)
	mismatches = append(mismatches, integrityMismatches...)

	seenNodes := make(map[string]bool)
	seenContracts := make(map[string]bool)
	seenCmdActors := make(map[string]map[string]bool)
	mismatches = append(mismatches, verifyLiveNodes(ws, live, model, liveByID, hasIncoming, allowedRejByFlow, seenNodes, seenContracts, seenCmdActors)...)

	seenEdges, seenRuleEdges, edgeMismatches := verifyLiveEdges(live, validEdges, model, liveByID, hasIncoming)
	mismatches = append(mismatches, edgeMismatches...)

	if !cfg.AllowUnexercised {
		mismatches = append(mismatches, checkMissingDeclared(model, seenNodes, seenContracts, seenEdges, seenRuleEdges, seenCmdActors)...)
	}

	mismatches = append(mismatches, checkScenarios(ws, model, compiledSteps, live)...)

	sortMismatches(mismatches)
	return &VerifyReport{
		OK:         len(mismatches) == 0,
		Mismatches: mismatches,
	}, nil
}

func indexLiveNodes(nodes []choreo.Node) (map[string]*choreo.Node, []Mismatch) {
	liveByID := make(map[string]*choreo.Node, len(nodes))
	var mismatches []Mismatch
	for i := range nodes {
		n := &nodes[i]
		if strings.TrimSpace(n.ID) == "" {
			mismatches = append(mismatches, Mismatch{
				Kind:    "invalid-node-id",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  "live node has an empty ID",
			})
			continue
		}
		if _, exists := liveByID[n.ID]; exists {
			mismatches = append(mismatches, Mismatch{
				Kind:    "duplicate-node-id",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  fmt.Sprintf("duplicate live node ID %q in snapshot", n.ID),
			})
			continue
		}
		liveByID[n.ID] = n
	}
	return liveByID, mismatches
}

type edgePair struct {
	from string
	to   string
}

func validateSnapshotIntegrity(
	live *choreo.Snapshot,
	liveByID map[string]*choreo.Node,
) (hasIncoming map[string]bool, validEdges []choreo.Edge, mismatches []Mismatch) {
	hasIncoming = make(map[string]bool, len(live.Edges))
	edgePresent := make(map[edgePair]bool, len(live.Edges))
	validEdges = make([]choreo.Edge, 0, len(live.Edges))

	for _, e := range live.Edges {
		u, uOK := liveByID[e.From]
		v, vOK := liveByID[e.To]
		if !uOK || !vOK {
			bc := ""
			if uOK {
				bc = u.BC
			} else if vOK {
				bc = v.BC
			}
			mismatches = append(mismatches, Mismatch{
				Kind:    "dangling-edge",
				BC:      bc,
				Element: fmt.Sprintf("%s -> %s", e.From, e.To),
				Detail:  fmt.Sprintf("edge endpoint missing from snapshot (from=%q exists=%t, to=%q exists=%t)", e.From, uOK, e.To, vOK),
			})
			continue
		}
		if u.TraceID != v.TraceID || (e.TraceID != "" && (e.TraceID != u.TraceID || e.TraceID != v.TraceID)) {
			mismatches = append(mismatches, Mismatch{
				Kind:    "cross-trace-edge",
				BC:      u.BC,
				Element: formatNodeElement(u) + " -> " + formatNodeElement(v),
				Detail: fmt.Sprintf(
					"edge trace mismatch (edge.traceID=%q, from.traceID=%q, to.traceID=%q)",
					e.TraceID, u.TraceID, v.TraceID,
				),
			})
			continue
		}
		hasIncoming[e.To] = true
		edgePresent[edgePair{from: e.From, to: e.To}] = true
		validEdges = append(validEdges, e)

		if v.ParentID != u.ID {
			mismatches = append(mismatches, Mismatch{
				Kind:    "parent-edge-mismatch",
				BC:      v.BC,
				Element: formatNodeElement(v),
				Detail:  fmt.Sprintf("incoming edge from %q disagrees with node parentID %q", u.ID, v.ParentID),
			})
		}
	}

	mismatches = append(mismatches, validateNodeParents(live.Nodes, liveByID, edgePresent)...)
	return hasIncoming, validEdges, mismatches
}

func validateNodeParents(
	nodes []choreo.Node,
	liveByID map[string]*choreo.Node,
	edgePresent map[edgePair]bool,
) []Mismatch {
	var mismatches []Mismatch
	for i := range nodes {
		n := &nodes[i]
		if n.ParentID == "" {
			continue
		}
		parent, ok := liveByID[n.ParentID]
		if !ok {
			mismatches = append(mismatches, Mismatch{
				Kind:    "parent-edge-mismatch",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  fmt.Sprintf("node parentID %q does not exist in snapshot", n.ParentID),
			})
			continue
		}
		if parent.TraceID != n.TraceID {
			mismatches = append(mismatches, Mismatch{
				Kind:    "cross-trace-edge",
				BC:      n.BC,
				Element: formatNodeElement(parent) + " -> " + formatNodeElement(n),
				Detail:  fmt.Sprintf("node parentID %q belongs to trace %q, node belongs to trace %q", n.ParentID, parent.TraceID, n.TraceID),
			})
			continue
		}
		if !edgePresent[edgePair{from: n.ParentID, to: n.ID}] {
			mismatches = append(mismatches, Mismatch{
				Kind:    "parent-edge-mismatch",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  fmt.Sprintf("node parentID %q has no matching edge in snapshot", n.ParentID),
			})
		}
	}
	return mismatches
}

func verifyLiveNodes(
	ws *Workspace,
	live *choreo.Snapshot,
	model *verifyModel,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
	allowedRejByFlow map[string]map[string]bool,
	seenNodes, seenContracts map[string]bool,
	seenCmdActors map[string]map[string]bool,
) []Mismatch {
	var mismatches []Mismatch
	for i := range live.Nodes {
		n := &live.Nodes[i]
		key, ok := model.matchLiveNode(n, liveByID, hasIncoming)
		if !ok {
			mismatches = append(mismatches, Mismatch{
				Kind:    "undeclared-node",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  "live node is not declared in .choreo specification",
			})
			continue
		}
		seenNodes[key] = true
		if n.Outcome == choreo.OutcomeRejected &&
			!isAllowedRejectionNode(n, liveByID, hasIncoming) &&
			!allowedRejByFlow[n.FlowKey][key] {
			detail := fmt.Sprintf("non-entry %s %q rejected in live trace", n.Kind, n.Name)
			if n.Error != "" {
				detail = fmt.Sprintf("%s: %s", detail, n.Error)
			}
			mismatches = append(mismatches, Mismatch{
				Kind:    "unexpected-rejection",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  detail,
			})
		}
		if n.Kind == choreo.KindCommand {
			mismatches = append(mismatches, verifyCommandNodeInitiators(model, key, n, liveByID, hasIncoming, seenCmdActors)...)
		}
		if n.Kind == choreo.KindBoundary && boundaryTarget(n) != "" {
			seenContracts[boundaryKey(n.BC, n.BoundaryRole, n.Contract, n.External)] = true
		}
		if n.Kind == choreo.KindEvent {
			if mm := checkEventVersion(ws, n); mm != nil {
				mismatches = append(mismatches, *mm)
			}
		}
		if n.Kind == choreo.KindProjection {
			if mm := checkProjectionDelivery(model.projs[key], n); mm != nil {
				mismatches = append(mismatches, *mm)
			}
		}
	}
	return mismatches
}

func verifyCommandNodeInitiators(
	model *verifyModel,
	key string,
	n *choreo.Node,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
	seenCmdActors map[string]map[string]bool,
) []Mismatch {
	if isEntryCommand(n, liveByID, hasIncoming) {
		for _, actor := range n.EffectiveActors() {
			if seenCmdActors[key] == nil {
				seenCmdActors[key] = make(map[string]bool)
			}
			seenCmdActors[key][actor] = true
		}
		if mm := checkCommandInitiators(model.cmdActors[key], model.cmdExternals[key], n, liveByID); mm != nil {
			return []Mismatch{*mm}
		}
		return nil
	}
	var mismatches []Mismatch
	if actors := n.EffectiveActors(); len(actors) > 0 {
		mismatches = append(mismatches, Mismatch{
			Kind:    "actor-mismatch",
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail:  fmt.Sprintf("downstream command %s.%s must not carry initiating actors (%s)", n.BC, n.Name, strings.Join(actors, ", ")),
		})
	}
	if externals := n.EffectiveExternals(); len(externals) > 0 {
		mismatches = append(mismatches, Mismatch{
			Kind:    "external-mismatch",
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail:  fmt.Sprintf("downstream command %s.%s must not carry initiating external systems (%s)", n.BC, n.Name, strings.Join(externals, ", ")),
		})
	}
	return mismatches
}

func verifyLiveEdges(
	live *choreo.Snapshot,
	validEdges []choreo.Edge,
	model *verifyModel,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
) (seenEdges map[string]bool, seenRuleEdges map[policyRuleEdge]bool, mismatches []Mismatch) {
	policySources := collectPolicySources(live, validEdges, model, liveByID, hasIncoming)
	seenEdges = make(map[string]bool)
	seenRuleEdges = make(map[policyRuleEdge]bool)
	for i := range live.Nodes {
		n := &live.Nodes[i]
		if n.Kind != choreo.KindPolicy {
			continue
		}
		if _, ok := model.matchLiveNode(n, liveByID, hasIncoming); !ok {
			continue
		}
		if len(policySources[n.ID]) == 0 {
			mismatches = append(mismatches, Mismatch{
				Kind:    "missing-causal-source",
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail:  fmt.Sprintf("policy %q has no valid declared triggering source", n.Name),
			})
		}
	}
	for _, e := range validEdges {
		u := liveByID[e.From]
		v := liveByID[e.To]
		uKey, uKnown := model.matchLiveNode(u, liveByID, hasIncoming)
		vKey, vKnown := model.matchLiveNode(v, liveByID, hasIncoming)
		if !uKnown || !vKnown {
			continue
		}
		edgeKey := uKey + " -> " + vKey
		if !model.allowedEdges[edgeKey] {
			mismatches = append(mismatches, Mismatch{
				Kind:    "undeclared-edge",
				BC:      u.BC,
				Element: formatNodeElement(u) + " -> " + formatNodeElement(v),
				Detail:  "causal transition is not permitted by .choreo specification",
			})
			continue
		}
		if u.Kind == choreo.KindPolicy {
			sources := policySources[u.ID]
			matched, ok := model.matchPolicyRuleEdges(sources, uKey, vKey)
			if !ok {
				detail := fmt.Sprintf("causal transition is not permitted by policy %q without a valid triggering source", u.Name)
				if len(sources) > 0 {
					detail = fmt.Sprintf("causal transition is not permitted by policy %q rule for %s", u.Name, strings.Join(sources, ", "))
				}
				mismatches = append(mismatches, Mismatch{
					Kind:    "undeclared-edge",
					BC:      u.BC,
					Element: formatNodeElement(u) + " -> " + formatNodeElement(v),
					Detail:  detail,
				})
				continue
			}
			for _, re := range matched {
				seenRuleEdges[re] = true
			}
		}
		seenEdges[edgeKey] = true
	}
	return seenEdges, seenRuleEdges, mismatches
}

func collectPolicySources(
	live *choreo.Snapshot,
	validEdges []choreo.Edge,
	model *verifyModel,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
) map[string][]string {
	sources := make(map[string][]string)
	seen := make(map[string]map[string]bool)
	addSource := func(polNodeID, srcKey string) {
		if seen[polNodeID] == nil {
			seen[polNodeID] = make(map[string]bool)
		}
		if seen[polNodeID][srcKey] {
			return
		}
		seen[polNodeID][srcKey] = true
		sources[polNodeID] = append(sources[polNodeID], srcKey)
	}
	for i := range live.Nodes {
		n := &live.Nodes[i]
		if n.Kind != choreo.KindPolicy || n.ParentID == "" {
			continue
		}
		parent, ok := liveByID[n.ParentID]
		if !ok || parent.TraceID != n.TraceID {
			continue
		}
		polKey := policyKey(n.BC, n.Name)
		if srcKey, srcOK := model.matchLiveNode(parent, liveByID, hasIncoming); srcOK && model.allowedEdges[srcKey+" -> "+polKey] {
			addSource(n.ID, srcKey)
		}
	}
	for _, e := range validEdges {
		u := liveByID[e.From]
		v := liveByID[e.To]
		if v.Kind != choreo.KindPolicy {
			continue
		}
		polKey := policyKey(v.BC, v.Name)
		if srcKey, srcOK := model.matchLiveNode(u, liveByID, hasIncoming); srcOK && model.allowedEdges[srcKey+" -> "+polKey] {
			addSource(v.ID, srcKey)
		}
	}
	return sources
}

type policyRuleEdge struct {
	source string
	policy string
	target string
}

type verifyModel struct {
	cmds              map[string]*CommandDecl
	cmdActors         map[string][]string
	cmdExternals      map[string][]string
	dispatchedCmds    map[string]bool
	activeEvents      map[string]bool
	externals         map[string]bool
	seenExpExt        map[string]bool
	projs             map[string]*ProjectionDecl
	policies          map[string]*PolicyDecl
	outboundACLs      map[string]bool
	pubContracts      map[string]bool
	inboundACLs       map[string]bool
	allowedEdges      map[string]bool
	expectedConsSeen  map[string]bool
	expectedEdgeSeen  map[string]bool
	policyRuleEdges   map[policyRuleEdge]bool
	expectedKeys      []expectedNode
	expectedActors    []expectedActor
	expectedCons      []expectedContract
	expectedEdge      []string
	expectedRuleEdges []policyRuleEdge
}

type expectedNode struct {
	key     string
	bc      string
	element string
}

type expectedActor struct {
	cmdKey  string
	bc      string
	cmdName string
	actor   string
}

type expectedContract struct {
	key     string
	bc      string
	element string
}

func buildVerifyModel(ws *Workspace) (*verifyModel, *specIndex, error) {
	idx, err := buildIndex(ws)
	if err != nil {
		return nil, nil, err
	}
	m := &verifyModel{
		cmds:             make(map[string]*CommandDecl),
		cmdActors:        make(map[string][]string),
		cmdExternals:     make(map[string][]string),
		dispatchedCmds:   make(map[string]bool),
		activeEvents:     make(map[string]bool),
		externals:        make(map[string]bool),
		seenExpExt:       make(map[string]bool),
		projs:            make(map[string]*ProjectionDecl),
		policies:         make(map[string]*PolicyDecl),
		outboundACLs:     make(map[string]bool),
		pubContracts:     make(map[string]bool),
		inboundACLs:      make(map[string]bool),
		allowedEdges:     make(map[string]bool),
		expectedConsSeen: make(map[string]bool),
		expectedEdgeSeen: make(map[string]bool),
		policyRuleEdges:  make(map[policyRuleEdge]bool),
	}

	for _, bc := range sortedContextNames(ws) {
		mc := ws.Contexts[bc]
		for _, ext := range mc.Externals {
			m.externals[ext.Name] = true
		}
		addContextExpectations(m, idx, bc, mc)
	}
	return m, idx, nil
}

func addContextExpectations(m *verifyModel, idx *specIndex, bc string, mc *MergedContext) {
	for _, cmd := range mc.Commands {
		k := cmdKey(bc, cmd.Name)
		m.cmds[k] = cmd
		m.expectedKeys = append(m.expectedKeys, expectedNode{key: k, bc: bc, element: "command " + cmd.Name})
		for _, evRef := range cmd.Emits {
			ek := m.ensureActiveEvent(bc, evRef.Name)
			m.addEdge(k, ek)
		}
		idxKey := bc + "." + cmd.Name
		if actors := idx.cmdActors[idxKey]; len(actors) > 0 {
			m.cmdActors[k] = actors
			for _, actor := range actors {
				m.expectedActors = append(m.expectedActors, expectedActor{
					cmdKey:  k,
					bc:      bc,
					cmdName: cmd.Name,
					actor:   actor,
				})
			}
		}
		if exts := idx.cmdExternals[idxKey]; len(exts) > 0 {
			names := make([]string, len(exts))
			for i := range exts {
				extName := exts[i].name
				names[i] = extName
				ek := m.ensureExpectedExternal(extName)
				inK := boundaryKey(bc, choreo.BoundaryInboundACL, "", extName)
				m.addExpectedContract(m.inboundACLs, inK, bc, "inbound-external-acl "+extName)
				m.addEdge(ek, inK)
				m.addEdge(inK, k)
			}
			m.cmdExternals[k] = names
		}
	}

	for _, pr := range mc.Projections {
		pk := projKey(bc, pr.Name)
		m.projs[pk] = pr
		m.expectedKeys = append(m.expectedKeys, expectedNode{key: pk, bc: bc, element: "projection " + pr.Name})
		for _, evRef := range pr.On {
			ek := m.ensureActiveEvent(bc, evRef.Name)
			m.addEdge(ek, pk)
		}
	}

	m.addPolicyExpectations(idx, bc, mc.Policies)
	m.addReactionExpectations(bc, mc.Reactions)
}

func (m *verifyModel) addPolicyExpectations(idx *specIndex, bc string, policies []*PolicyDecl) {
	for _, pol := range policies {
		pk := policyKey(bc, pol.Name)
		m.policies[pk] = pol
		m.expectedKeys = append(m.expectedKeys, expectedNode{key: pk, bc: bc, element: "policy " + pol.Name})
		m.addPolicyDispatches(bc, "", pk, pol.Dispatches)
		m.addPolicyCalls(bc, "", pk, pol.Calls)
		for eri := range pol.EventRules {
			er := &pol.EventRules[eri]
			ek := m.ensureActiveEvent(bc, er.Event.Name)
			m.addEdge(ek, pk)
			m.addPolicyDispatches(bc, ek, pk, er.Dispatches)
			m.addPolicyCalls(bc, ek, pk, er.Calls)
		}
		for cri := range pol.ContractRules {
			cr := &pol.ContractRules[cri]
			inK := boundaryKey(bc, choreo.BoundaryInboundACL, cr.Contract.ID, "")
			m.addExpectedContract(m.inboundACLs, inK, bc, "inbound-acl "+cr.Contract.ID)
			if ct, ok := idx.contracts[cr.Contract.ID]; ok {
				ieK := boundaryKey(ct.Context, choreo.BoundaryIntegrationEvent, cr.Contract.ID, "")
				m.addEdge(ieK, inK)
			}
			m.addEdge(inK, pk)
			m.addPolicyDispatches(bc, inK, pk, cr.Dispatches)
			m.addPolicyCalls(bc, inK, pk, cr.Calls)
		}
	}
}

func (m *verifyModel) addPolicyCalls(bc, sourceKey, pk string, calls []CallRule) {
	for i := range calls {
		extName := calls[i].External.Name
		ek := m.ensureExpectedExternal(extName)
		outK := boundaryKey(bc, choreo.BoundaryOutboundACL, "", extName)
		m.addExpectedContract(m.outboundACLs, outK, bc, "outbound-external-acl "+extName)
		m.addEdge(pk, outK)
		m.addEdge(outK, ek)
		if sourceKey != "" {
			m.addPolicyRuleEdge(sourceKey, pk, outK)
		}
	}
}

func (m *verifyModel) ensureExpectedExternal(name string) string {
	ek := extKey(name)
	if !m.seenExpExt[ek] {
		m.seenExpExt[ek] = true
		m.externals[name] = true
		m.expectedKeys = append(m.expectedKeys, expectedNode{key: ek, element: "external " + name})
	}
	return ek
}

func (m *verifyModel) addPolicyDispatches(bc, sourceKey, pk string, dispatches []IdentRef) {
	for _, disp := range dispatches {
		ck := cmdKey(bc, disp.Name)
		m.dispatchedCmds[ck] = true
		m.addEdge(pk, ck)
		if sourceKey != "" {
			m.addPolicyRuleEdge(sourceKey, pk, ck)
		}
	}
}

func (m *verifyModel) addPolicyRuleEdge(sourceKey, pk, targetKey string) {
	re := policyRuleEdge{source: sourceKey, policy: pk, target: targetKey}
	if !m.policyRuleEdges[re] {
		m.policyRuleEdges[re] = true
		m.expectedRuleEdges = append(m.expectedRuleEdges, re)
	}
}

func (m *verifyModel) matchPolicyRuleEdges(sources []string, pk, targetKey string) ([]policyRuleEdge, bool) {
	if len(sources) == 0 {
		return nil, false
	}
	var matched []policyRuleEdge
	for _, srcKey := range sources {
		re := policyRuleEdge{source: srcKey, policy: pk, target: targetKey}
		if m.policyRuleEdges[re] {
			matched = append(matched, re)
		}
	}
	return matched, len(matched) > 0
}

func (m *verifyModel) addReactionExpectations(bc string, reactions []*ReactionDecl) {
	for _, rx := range reactions {
		ek := m.ensureActiveEvent(bc, rx.Event.Name)
		for _, projRef := range rx.Projects {
			m.addEdge(ek, projKey(bc, projRef.Name))
		}
		m.addPublishExpectations(bc, ek, rx.Publishes)
		for _, trig := range rx.Triggers {
			pk := policyKey(bc, trig.Name)
			m.addEdge(ek, pk)
			if pol, ok := m.policies[pk]; ok {
				m.addPolicyDispatches(bc, ek, pk, pol.Dispatches)
				m.addPolicyCalls(bc, ek, pk, pol.Calls)
			}
		}
	}
}

func (m *verifyModel) ensureActiveEvent(bc, evName string) string {
	ek := eventKey(bc, evName)
	if !m.activeEvents[ek] {
		m.activeEvents[ek] = true
		m.expectedKeys = append(m.expectedKeys, expectedNode{key: ek, bc: bc, element: "event " + evName})
	}
	return ek
}

func (m *verifyModel) addExpectedContract(seen map[string]bool, key, bc, element string) {
	seen[key] = true
	if m.expectedConsSeen[key] {
		return
	}
	m.expectedConsSeen[key] = true
	m.expectedCons = append(m.expectedCons, expectedContract{
		key:     key,
		bc:      bc,
		element: element,
	})
}

func (m *verifyModel) addPublishExpectations(bc, sourceKey string, publishes []PublishRule) {
	for pi := range publishes {
		pub := &publishes[pi]
		outK := boundaryKey(bc, choreo.BoundaryOutboundACL, pub.Contract.ID, "")
		ieK := boundaryKey(bc, choreo.BoundaryIntegrationEvent, pub.Contract.ID, "")
		if pub.When != "" {
			// Guarded publishes may be legitimately omitted by live traces,
			// so allow them when emitted without requiring them as missing contracts/edges.
			m.outboundACLs[outK] = true
			m.pubContracts[ieK] = true
			m.allowedEdges[sourceKey+" -> "+outK] = true
			m.allowedEdges[outK+" -> "+ieK] = true
			continue
		}
		m.addExpectedContract(m.outboundACLs, outK, bc, "outbound-acl "+pub.Contract.ID)
		m.addExpectedContract(m.pubContracts, ieK, bc, "integration-event "+pub.Contract.ID)
		m.addEdge(sourceKey, outK)
		m.addEdge(outK, ieK)
	}
}

func (m *verifyModel) addEdge(fromKey, toKey string) {
	ek := fromKey + " -> " + toKey
	m.allowedEdges[ek] = true
	if !m.expectedEdgeSeen[ek] {
		m.expectedEdgeSeen[ek] = true
		m.expectedEdge = append(m.expectedEdge, ek)
	}
}

func (m *verifyModel) matchLiveNode(
	n *choreo.Node,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
) (string, bool) {
	switch n.Kind {
	case choreo.KindCommand:
		return m.matchCommandNode(n, liveByID, hasIncoming)
	case choreo.KindEvent:
		k := eventKey(n.BC, n.Name)
		return k, m.activeEvents[k]
	case choreo.KindPolicy:
		k := policyKey(n.BC, n.Name)
		_, ok := m.policies[k]
		return k, ok
	case choreo.KindProjection:
		return m.matchProjectionNode(n)
	case choreo.KindExternal:
		if !m.externals[n.Name] {
			return "", false
		}
		return extKey(n.Name), true
	case choreo.KindBoundary:
		return m.matchBoundaryNode(n)
	default:
		return "", false
	}
}

func isEntryCommand(n *choreo.Node, liveByID map[string]*choreo.Node, hasIncoming map[string]bool) bool {
	if n == nil || n.Kind != choreo.KindCommand {
		return false
	}
	if n.ParentID == "" {
		return !hasIncoming[n.ID]
	}
	seen := map[string]bool{n.ID: true}
	currID := n.ParentID
	for currID != "" {
		if seen[currID] {
			return false
		}
		seen[currID] = true
		parent, ok := liveByID[currID]
		if !ok {
			return false
		}
		if parent.Kind != choreo.KindExternal && !isExternalInboundACL(parent) {
			return false
		}
		if parent.ParentID == "" && parent.Kind == choreo.KindBoundary && strings.TrimSpace(parent.External) == "" {
			return false
		}
		currID = parent.ParentID
	}
	return true
}

func isExternalInboundACL(n *choreo.Node) bool {
	return n.Kind == choreo.KindBoundary &&
		n.BoundaryRole == choreo.BoundaryInboundACL &&
		strings.TrimSpace(n.Contract) == ""
}

func isAllowedRejectionNode(n *choreo.Node, liveByID map[string]*choreo.Node, hasIncoming map[string]bool) bool {
	if n == nil {
		return false
	}
	if n.Kind == choreo.KindCommand {
		return isEntryCommand(n, liveByID, hasIncoming)
	}
	if n.Kind != choreo.KindExternal && !isExternalInboundACL(n) {
		return false
	}
	seen := map[string]bool{n.ID: true}
	currID := n.ParentID
	for currID != "" {
		if seen[currID] {
			return false
		}
		seen[currID] = true
		parent, ok := liveByID[currID]
		if !ok {
			return false
		}
		if parent.Kind != choreo.KindExternal && !isExternalInboundACL(parent) {
			return false
		}
		currID = parent.ParentID
	}
	return true
}

func (m *verifyModel) matchCommandNode(
	n *choreo.Node,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
) (string, bool) {
	k := cmdKey(n.BC, n.Name)
	if _, ok := m.cmds[k]; !ok {
		return "", false
	}
	if isEntryCommand(n, liveByID, hasIncoming) {
		return k, len(m.cmdActors[k]) > 0 || len(m.cmdExternals[k]) > 0
	}
	// A downstream command is valid only when a declared policy dispatches it under a causal parent.
	hasParent := n.ParentID != "" || hasIncoming[n.ID]
	return k, m.dispatchedCmds[k] && hasParent
}

func (m *verifyModel) matchProjectionNode(n *choreo.Node) (string, bool) {
	k := projKey(n.BC, n.Name)
	_, ok := m.projs[k]
	return k, ok
}

func (m *verifyModel) matchBoundaryNode(n *choreo.Node) (string, bool) {
	k := boundaryKey(n.BC, n.BoundaryRole, n.Contract, n.External)
	switch n.BoundaryRole {
	case choreo.BoundaryOutboundACL:
		return k, m.outboundACLs[k]
	case choreo.BoundaryIntegrationEvent:
		return k, m.pubContracts[k]
	case choreo.BoundaryInboundACL:
		return k, m.inboundACLs[k]
	default:
		return "", false
	}
}

func checkEventVersion(ws *Workspace, n *choreo.Node) *Mismatch {
	mc, exists := ws.Contexts[n.BC]
	if !exists {
		return nil
	}
	var declaredAny bool
	for _, ev := range mc.Events {
		if ev.Name == n.Name {
			declaredAny = true
			break
		}
	}
	if !declaredAny {
		return nil
	}
	if n.Metadata == nil {
		return &Mismatch{
			Kind:    "version-mismatch",
			BC:      n.BC,
			Element: "event " + n.Name,
			Detail:  fmt.Sprintf("live trace omitted eventVersion metadata for declared event %q in context %q", n.Name, n.BC),
		}
	}
	rawVer, exists := n.Metadata["eventVersion"]
	if !exists {
		return &Mismatch{
			Kind:    "version-mismatch",
			BC:      n.BC,
			Element: "event " + n.Name,
			Detail:  fmt.Sprintf("live trace omitted eventVersion metadata for declared event %q in context %q", n.Name, n.BC),
		}
	}
	ver, ok := toInt(rawVer)
	if !ok {
		return &Mismatch{
			Kind:    "version-mismatch",
			BC:      n.BC,
			Element: fmt.Sprintf("event %s (%v)", n.Name, rawVer),
			Detail:  fmt.Sprintf("live trace emitted invalid eventVersion %v which is not an integer declared in context %q", rawVer, n.BC),
		}
	}
	for _, ev := range mc.Events {
		if ev.Name == n.Name && ev.Version == ver {
			return nil
		}
	}
	return &Mismatch{
		Kind:    "version-mismatch",
		BC:      n.BC,
		Element: fmt.Sprintf("event %s v%d", n.Name, ver),
		Detail:  fmt.Sprintf("live trace emitted version v%d which is not declared in context %q", ver, n.BC),
	}
}

func checkProjectionDelivery(pr *ProjectionDecl, n *choreo.Node) *Mismatch {
	if pr == nil || pr.Delivery == "" || pr.Delivery == n.Delivery {
		return nil
	}
	if n.Delivery == "" {
		return &Mismatch{
			Kind:    "delivery-mismatch",
			BC:      n.BC,
			Element: "projection " + pr.Name,
			Detail:  fmt.Sprintf("spec declares delivery %q, but live trace omitted delivery", pr.Delivery),
		}
	}
	return &Mismatch{
		Kind:    "delivery-mismatch",
		BC:      n.BC,
		Element: "projection " + pr.Name,
		Detail:  fmt.Sprintf("spec declares delivery %q, but live trace recorded %q", pr.Delivery, n.Delivery),
	}
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int8:
		return int(x), true
	case int16:
		return int(x), true
	case int32:
		return int(x), true
	case int64:
		if x < math.MinInt || x > math.MaxInt {
			return 0, false
		}
		return int(x), true
	case uint:
		return uintToInt(uint64(x))
	case uint8:
		return int(x), true
	case uint16:
		return int(x), true
	case uint32:
		return uintToInt(uint64(x))
	case uint64:
		return uintToInt(x)
	case float64:
		return floatToInt(x)
	default:
		return 0, false
	}
}

func uintToInt(x uint64) (int, bool) {
	if x > math.MaxInt {
		return 0, false
	}
	return int(x), true
}

func floatToInt(x float64) (int, bool) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
		return 0, false
	}
	// math.MinInt is an exact power of two (-2^(IntSize-1)), so both bounds
	// are represented exactly in float64 without rounding up past math.MaxInt.
	minF := float64(math.MinInt)
	if x < minF || x >= -minF {
		return 0, false
	}
	return int(x), true
}

func checkMissingDeclared(
	model *verifyModel,
	seenNodes, seenContracts, seenEdges map[string]bool,
	seenRuleEdges map[policyRuleEdge]bool,
	seenCmdActors map[string]map[string]bool,
) []Mismatch {
	var out []Mismatch
	for _, item := range model.expectedKeys {
		if !seenNodes[item.key] {
			out = append(out, Mismatch{
				Kind:    "missing-node",
				BC:      item.bc,
				Element: item.element,
				Detail:  "declared element was not observed in live trace snapshot",
			})
		}
	}
	for _, ea := range model.expectedActors {
		if !seenCmdActors[ea.cmdKey][ea.actor] {
			out = append(out, Mismatch{
				Kind:    "missing-actor",
				BC:      ea.bc,
				Element: fmt.Sprintf("actor %s -> %s", ea.actor, ea.cmdName),
				Detail:  fmt.Sprintf("declared actor dispatch %s -> %s.%s was not observed in live trace snapshot", ea.actor, ea.bc, ea.cmdName),
			})
		}
	}
	for _, con := range model.expectedCons {
		if !seenContracts[con.key] {
			out = append(out, Mismatch{
				Kind:    "missing-contract",
				BC:      con.bc,
				Element: con.element,
				Detail:  "declared integration boundary was not observed in live trace snapshot",
			})
		}
	}
	for _, edge := range model.expectedEdge {
		if !seenEdges[edge] {
			out = append(out, Mismatch{
				Kind:    "missing-edge",
				Element: edge,
				Detail:  "declared causal transition was not observed in live trace snapshot",
			})
		}
	}
	for _, re := range model.expectedRuleEdges {
		if !seenEdges[re.policy+" -> "+re.target] || seenRuleEdges[re] {
			continue
		}
		out = append(out, Mismatch{
			Kind:    "missing-edge",
			Element: fmt.Sprintf("%s (from %s) -> %s", re.policy, re.source, re.target),
			Detail:  "declared policy rule transition was not observed in live trace snapshot",
		})
	}
	return out
}

type compiledStep struct {
	step *ScenarioStep
	snap *choreo.Snapshot
	tree *traceTree
}

type traceTree struct {
	byID        map[string]*choreo.Node
	hasIncoming map[string]bool
	children    map[string][]*choreo.Node
	roots       []*choreo.Node
}

func buildTraceTree(nodes []*choreo.Node) *traceTree {
	t := &traceTree{
		byID:        make(map[string]*choreo.Node, len(nodes)),
		hasIncoming: make(map[string]bool, len(nodes)),
		children:    make(map[string][]*choreo.Node, len(nodes)),
	}
	for _, n := range nodes {
		if n == nil || strings.TrimSpace(n.ID) == "" {
			continue
		}
		t.byID[n.ID] = n
	}
	for _, n := range nodes {
		if n == nil || strings.TrimSpace(n.ID) == "" {
			continue
		}
		if n.ParentID == "" {
			t.roots = append(t.roots, n)
			continue
		}
		if _, ok := t.byID[n.ParentID]; !ok {
			t.roots = append(t.roots, n)
			continue
		}
		t.hasIncoming[n.ID] = true
		t.children[n.ParentID] = append(t.children[n.ParentID], n)
	}
	return t
}

func snapshotNodePtrs(nodes []choreo.Node) []*choreo.Node {
	ptrs := make([]*choreo.Node, len(nodes))
	for i := range nodes {
		ptrs[i] = &nodes[i]
	}
	return ptrs
}

func compileScenarioSteps(
	ws *Workspace,
	idx *specIndex,
	model *verifyModel,
) (byFlow map[string][]*compiledStep, allowedRej map[string]map[string]bool, err error) {
	byFlow = make(map[string][]*compiledStep, len(ws.Scenarios))
	allowedRej = make(map[string]map[string]bool)
	for _, sc := range ws.Scenarios {
		steps := make([]*compiledStep, 0, len(sc.Steps))
		for _, st := range sc.Steps {
			snap, compErr := compileStepSnapshot(ws, idx, sc.FlowKey, st)
			if compErr != nil {
				return nil, nil, compErr
			}
			tree := buildTraceTree(snapshotNodePtrs(snap.Nodes))
			for i := range snap.Nodes {
				n := &snap.Nodes[i]
				if n.Outcome != choreo.OutcomeRejected {
					continue
				}
				if key, ok := model.matchLiveNode(n, tree.byID, tree.hasIncoming); ok {
					if allowedRej[sc.FlowKey] == nil {
						allowedRej[sc.FlowKey] = make(map[string]bool)
					}
					allowedRej[sc.FlowKey][key] = true
				}
			}
			steps = append(steps, &compiledStep{step: st, snap: snap, tree: tree})
		}
		byFlow[sc.FlowKey] = steps
	}
	return byFlow, allowedRej, nil
}

func checkScenarios(
	ws *Workspace,
	model *verifyModel,
	compiledSteps map[string][]*compiledStep,
	live *choreo.Snapshot,
) []Mismatch {
	var out []Mismatch
	if len(ws.Scenarios) == 0 {
		out = append(out, Mismatch{
			Kind:    "missing-scenario",
			Element: "workspace",
			Detail:  "specification declares no scenarios to verify",
		})
	}

	declaredScenarios := make(map[string]bool, len(ws.Scenarios))
	for _, sc := range ws.Scenarios {
		declaredScenarios[sc.FlowKey] = true
	}
	flowsByKey := make(map[string][]choreo.Flow)
	for i := range live.Flows {
		lf := &live.Flows[i]
		if strings.TrimSpace(lf.FlowKey) == "" {
			out = append(out, Mismatch{
				Kind:    "undeclared-flow",
				BC:      lf.BC,
				Element: fmt.Sprintf("trace %q %s.%s", lf.TraceID, lf.BC, lf.Name),
				Detail:  "live flow has an empty flowKey",
			})
			continue
		}
		if !declaredScenarios[lf.FlowKey] {
			out = append(out, Mismatch{
				Kind:    "undeclared-flow",
				BC:      lf.BC,
				Element: fmt.Sprintf("flow %q %s.%s", lf.FlowKey, lf.BC, lf.Name),
				Detail:  fmt.Sprintf("live flow key %q is not declared in specification scenarios", lf.FlowKey),
			})
			continue
		}
		flowsByKey[lf.FlowKey] = append(flowsByKey[lf.FlowKey], *lf)
	}

	nodesByTrace := make(map[string][]*choreo.Node)
	liveByID := make(map[string]*choreo.Node, len(live.Nodes))
	for i := range live.Nodes {
		n := &live.Nodes[i]
		if strings.TrimSpace(n.ID) != "" {
			if _, exists := liveByID[n.ID]; exists {
				continue
			}
			liveByID[n.ID] = n
		}
		nodesByTrace[n.TraceID] = append(nodesByTrace[n.TraceID], n)
	}

	for _, sc := range ws.Scenarios {
		out = append(out, matchScenarioSteps(model, sc, compiledSteps[sc.FlowKey], flowsByKey[sc.FlowKey], liveByID, nodesByTrace)...)
	}
	return out
}

func matchScenarioSteps(
	model *verifyModel,
	sc *ScenarioDecl,
	steps []*compiledStep,
	traces []choreo.Flow,
	liveByID map[string]*choreo.Node,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	adj := make([][]int, len(steps))
	bestStepScore := make([]int, len(steps))
	bestStepReason := make([]string, len(steps))
	bestTraceScore := make([]int, len(traces))
	bestTraceReason := make([]string, len(traces))

	for si, cs := range steps {
		for ti := range traces {
			ok, score, reason := compareStepAndTrace(model, cs, &traces[ti], liveByID, nodesByTrace[traces[ti].TraceID])
			if ok {
				adj[si] = append(adj[si], ti)
				continue
			}
			if score > bestStepScore[si] || bestStepReason[si] == "" {
				bestStepScore[si] = score
				bestStepReason[si] = reason
			}
			if score > bestTraceScore[ti] || bestTraceReason[ti] == "" {
				bestTraceScore[ti] = score
				bestTraceReason[ti] = reason
			}
		}
	}

	matchStepToTrace, matchTraceToStep := maxBipartiteMatch(len(steps), len(traces), adj)

	var out []Mismatch
	for si, cs := range steps {
		if matchStepToTrace[si] >= 0 {
			continue
		}
		detail := bestStepReason[si]
		if detail == "" {
			detail = "expected scenario step not found in live snapshot"
		}
		out = append(out, Mismatch{
			Kind:    "scenario-mismatch",
			BC:      cs.step.Context,
			Element: formatStepElement(sc.FlowKey, cs.step),
			Detail:  detail,
		})
	}
	for ti := range traces {
		if matchTraceToStep[ti] >= 0 {
			continue
		}
		tr := &traces[ti]
		detail := fmt.Sprintf("unexpected live trace %q (%s.%s) did not match any declared step in scenario %q", tr.TraceID, tr.BC, tr.Name, sc.FlowKey)
		if bestTraceReason[ti] != "" && bestTraceScore[ti] >= 2 {
			detail = fmt.Sprintf("%s: %s", detail, bestTraceReason[ti])
		}
		out = append(out, Mismatch{
			Kind:    "scenario-mismatch",
			BC:      tr.BC,
			Element: fmt.Sprintf("scenario %q trace %s %s.%s", sc.FlowKey, tr.TraceID, tr.BC, tr.Name),
			Detail:  detail,
		})
	}
	return out
}

func maxBipartiteMatch(nLeft, nRight int, adj [][]int) (matchLeft, matchRight []int) {
	matchLeft = make([]int, nLeft)
	for i := range matchLeft {
		matchLeft[i] = -1
	}
	matchRight = make([]int, nRight)
	for i := range matchRight {
		matchRight[i] = -1
	}
	var dfs func(u int, visited []bool) bool
	dfs = func(u int, visited []bool) bool {
		for _, v := range adj[u] {
			if visited[v] {
				continue
			}
			visited[v] = true
			if matchRight[v] < 0 || dfs(matchRight[v], visited) {
				matchLeft[u] = v
				matchRight[v] = u
				return true
			}
		}
		return false
	}
	for u := range nLeft {
		visited := make([]bool, nRight)
		dfs(u, visited)
	}
	return matchLeft, matchRight
}

func compareStepAndTrace(
	model *verifyModel,
	cs *compiledStep,
	tr *choreo.Flow,
	liveByID map[string]*choreo.Node,
	liveNodes []*choreo.Node,
) (ok bool, score int, reason string) {
	st := cs.step
	if tr.BC != st.Context || tr.Name != st.Command.Name {
		return false, 0, fmt.Sprintf("expected step %s.%s, got %s.%s", st.Context, st.Command.Name, tr.BC, tr.Name)
	}
	score = 1
	if st.Actor.Name != "" && !traceFlowHasActor(tr, liveByID, st.Actor.Name) {
		return false, score, fmt.Sprintf("expected initiating actor %q", st.Actor.Name)
	}
	if st.External.Name != "" && !traceFlowHasExternal(tr, liveByID, st.External.Name) {
		return false, score, fmt.Sprintf("expected initiating external system %q", st.External.Name)
	}
	score = 2
	if tr.Outcome != st.Outcome {
		return false, score, fmt.Sprintf("expected outcome %q, got %q", st.Outcome, tr.Outcome)
	}
	liveTree := buildTraceTree(liveNodes)
	allowPreDomainRej := st.Outcome == choreo.OutcomeRejected && st.External.Name != ""
	if ok, reason = matchNodeLists(model, cs.tree, cs.tree.roots, liveTree, liveTree.roots, allowPreDomainRej); !ok {
		return false, score, reason
	}
	return true, 3, ""
}

func outcomesMatchForStep(expNode, liveNode *choreo.Node, allowPreDomainRej bool) bool {
	if expNode.Outcome == liveNode.Outcome {
		return true
	}
	if allowPreDomainRej && liveNode.Outcome == choreo.OutcomeRejected &&
		(isExternalInboundACL(liveNode) || (liveNode.Kind == choreo.KindExternal && liveNode.ParentID == "")) {
		return true
	}
	return false
}

func matchSubtrees(
	model *verifyModel,
	expTree *traceTree,
	expNode *choreo.Node,
	liveTree *traceTree,
	liveNode *choreo.Node,
	allowPreDomainRej bool,
) (matched bool, reason string) {
	expKey, expOK := model.matchLiveNode(expNode, expTree.byID, expTree.hasIncoming)
	liveKey, liveOK := model.matchLiveNode(liveNode, liveTree.byID, liveTree.hasIncoming)
	if !expOK || !liveOK {
		return false, fmt.Sprintf("node %s could not be matched semantically", formatNodeElement(liveNode))
	}
	if expKey != liveKey {
		return false, fmt.Sprintf("expected node %s, got %s", expKey, liveKey)
	}
	if !outcomesMatchForStep(expNode, liveNode, allowPreDomainRej) {
		return false, fmt.Sprintf("node %s outcome mismatch: expected %q, got %q", expKey, expNode.Outcome, liveNode.Outcome)
	}
	return matchNodeLists(model, expTree, expTree.children[expNode.ID], liveTree, liveTree.children[liveNode.ID], allowPreDomainRej)
}

func matchNodeLists(
	model *verifyModel,
	expTree *traceTree,
	expNodes []*choreo.Node,
	liveTree *traceTree,
	liveNodes []*choreo.Node,
	allowPreDomainRej bool,
) (matched bool, reason string) {
	if len(expNodes) != len(liveNodes) {
		return false, describeNodeListDiff(model, expTree, expNodes, liveTree, liveNodes)
	}
	if len(expNodes) == 0 {
		return true, ""
	}
	adj := make([][]int, len(expNodes))
	sameKeyReason := ""
	firstReason := ""
	for i, en := range expNodes {
		ek, ekOK := model.matchLiveNode(en, expTree.byID, expTree.hasIncoming)
		for j, ln := range liveNodes {
			ok, reason := matchSubtrees(model, expTree, en, liveTree, ln, allowPreDomainRej)
			if ok {
				adj[i] = append(adj[i], j)
				continue
			}
			if firstReason == "" {
				firstReason = reason
			}
			if sameKeyReason == "" && ekOK {
				if lk, lkOK := model.matchLiveNode(ln, liveTree.byID, liveTree.hasIncoming); lkOK && ek == lk {
					sameKeyReason = reason
				}
			}
		}
	}
	matchLeft, _ := maxBipartiteMatch(len(expNodes), len(liveNodes), adj)
	for i, m := range matchLeft {
		if m >= 0 {
			continue
		}
		if sameKeyReason != "" {
			return false, sameKeyReason
		}
		if firstReason != "" {
			return false, firstReason
		}
		return false, fmt.Sprintf("missing expected node %s", formatNodeElement(expNodes[i]))
	}
	return true, ""
}

func describeNodeListDiff(
	model *verifyModel,
	expTree *traceTree,
	expNodes []*choreo.Node,
	liveTree *traceTree,
	liveNodes []*choreo.Node,
) string {
	type nodeSig struct {
		key     string
		outcome choreo.Outcome
	}
	expCounts := make(map[nodeSig]int, len(expNodes))
	for _, en := range expNodes {
		k, _ := model.matchLiveNode(en, expTree.byID, expTree.hasIncoming)
		expCounts[nodeSig{key: k, outcome: en.Outcome}]++
	}
	liveCounts := make(map[nodeSig]int, len(liveNodes))
	for _, ln := range liveNodes {
		k, _ := model.matchLiveNode(ln, liveTree.byID, liveTree.hasIncoming)
		liveCounts[nodeSig{key: k, outcome: ln.Outcome}]++
	}
	compareNodeSig := func(a, b nodeSig) int {
		if a.key != b.key {
			return strings.Compare(a.key, b.key)
		}
		return strings.Compare(string(a.outcome), string(b.outcome))
	}
	var missing []nodeSig
	for sig, ec := range expCounts {
		if liveCounts[sig] < ec {
			missing = append(missing, sig)
		}
	}
	if len(missing) > 0 {
		slices.SortFunc(missing, compareNodeSig)
		return fmt.Sprintf("missing expected child %s (outcome=%s)", missing[0].key, missing[0].outcome)
	}
	var extra []nodeSig
	for sig, lc := range liveCounts {
		if expCounts[sig] < lc {
			extra = append(extra, sig)
		}
	}
	if len(extra) > 0 {
		slices.SortFunc(extra, compareNodeSig)
		return fmt.Sprintf("unexpected extra child %s (outcome=%s)", extra[0].key, extra[0].outcome)
	}
	return fmt.Sprintf("expected %d child node(s), got %d", len(expNodes), len(liveNodes))
}

func formatStepElement(flowKey string, st *ScenarioStep) string {
	init := "by " + st.Actor.Name
	if st.External.Name != "" {
		init = "from " + st.External.Name
	}
	return fmt.Sprintf("scenario %q step %s.%s %s", flowKey, st.Context, st.Command.Name, init)
}

func checkCommandInitiators(
	cmdActors, cmdExternals []string,
	n *choreo.Node,
	liveByID map[string]*choreo.Node,
) *Mismatch {
	liveExternals := effectiveCommandExternals(n)
	if mm := checkInboundACLExternalMatch(n, liveExternals, liveByID); mm != nil {
		return mm
	}
	if len(cmdActors) == 0 && len(cmdExternals) == 0 {
		return nil
	}
	liveActors := n.EffectiveActors()

	if len(cmdActors) > 0 && len(cmdExternals) > 0 && len(liveActors) == 0 && len(liveExternals) == 0 {
		return &Mismatch{
			Kind:    "actor-mismatch",
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail: fmt.Sprintf(
				"entry command %s.%s requires an initiating actor (%s) or external system (%s), but live trace recorded none",
				n.BC, n.Name, strings.Join(cmdActors, ", "), strings.Join(cmdExternals, ", "),
			),
		}
	}
	if mm := checkInitiatorGroup("actor-mismatch", "initiating actor", n, cmdActors, liveActors, len(cmdExternals) == 0); mm != nil {
		return mm
	}
	return checkInitiatorGroup("external-mismatch", "initiating external system", n, cmdExternals, liveExternals, len(cmdActors) == 0)
}

func checkInboundACLExternalMatch(
	n *choreo.Node,
	liveExternals []string,
	liveByID map[string]*choreo.Node,
) *Mismatch {
	if n == nil || n.ParentID == "" {
		return nil
	}
	parent, ok := liveByID[n.ParentID]
	if !ok || !isExternalInboundACL(parent) {
		return nil
	}
	parentExternals := parent.EffectiveExternals()
	if len(liveExternals) == 0 {
		return &Mismatch{
			Kind:    "external-mismatch",
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail: fmt.Sprintf(
				"entry command %s.%s under inbound ACL %q requires initiating external system (%s), but live trace recorded none",
				n.BC, n.Name, parent.Name, strings.Join(parentExternals, ", "),
			),
		}
	}
	if !slices.Equal(liveExternals, parentExternals) {
		return &Mismatch{
			Kind:    "external-mismatch",
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail: fmt.Sprintf(
				"entry command %s.%s initiating external system (%s) does not match parent inbound ACL %q (%s)",
				n.BC, n.Name, strings.Join(liveExternals, ", "), parent.Name, strings.Join(parentExternals, ", "),
			),
		}
	}
	return nil
}

func checkInitiatorGroup(
	mismatchKind, roleLabel string,
	n *choreo.Node,
	declared, live []string,
	required bool,
) *Mismatch {
	if len(declared) == 0 || (len(live) == 0 && !required) {
		return nil
	}
	allowed := make(map[string]bool, len(declared))
	for _, item := range declared {
		allowed[item] = true
	}
	return validateInitiatorList(mismatchKind, roleLabel, n, live, allowed, declared)
}

func effectiveCommandExternals(n *choreo.Node) []string {
	if n == nil {
		return nil
	}
	return n.EffectiveExternals()
}

func validateInitiatorList(
	mismatchKind, roleLabel string,
	n *choreo.Node,
	live []string,
	allowed map[string]bool,
	allowedNames []string,
) *Mismatch {
	if len(live) == 0 {
		return &Mismatch{
			Kind:    mismatchKind,
			BC:      n.BC,
			Element: formatNodeElement(n),
			Detail: fmt.Sprintf(
				"entry command %s.%s requires an %s (declared: %s), but live trace recorded none",
				n.BC, n.Name, roleLabel, strings.Join(allowedNames, ", "),
			),
		}
	}
	for _, item := range live {
		if !allowed[item] {
			return &Mismatch{
				Kind:    mismatchKind,
				BC:      n.BC,
				Element: formatNodeElement(n),
				Detail: fmt.Sprintf(
					"entry command %s.%s executed under undeclared %s %q (declared: %s)",
					n.BC, n.Name, roleLabel, item, strings.Join(allowedNames, ", "),
				),
			}
		}
	}
	return nil
}

func traceFlowHasActor(
	fl *choreo.Flow,
	liveByID map[string]*choreo.Node,
	actor string,
) bool {
	anchor, ok := liveByID[fl.AnchorNodeID]
	if !ok {
		return false
	}
	if fl.Actor != "" && fl.Actor != actor {
		return false
	}
	for _, a := range anchor.EffectiveActors() {
		if a == actor {
			return true
		}
	}
	return false
}

func traceFlowHasExternal(
	fl *choreo.Flow,
	liveByID map[string]*choreo.Node,
	extName string,
) bool {
	anchor, ok := liveByID[fl.AnchorNodeID]
	if !ok {
		return false
	}
	if fl.External != "" && fl.External != extName {
		return false
	}
	liveExternals := effectiveCommandExternals(anchor)
	if checkInboundACLExternalMatch(anchor, liveExternals, liveByID) != nil {
		return false
	}
	for _, ext := range liveExternals {
		if ext == extName {
			return true
		}
	}
	return false
}

func cmdKey(bc, name string) string {
	return fmt.Sprintf("cmd:%s:%s", bc, name)
}

func eventKey(bc, name string) string {
	return fmt.Sprintf("evt:%s:%s", bc, name)
}

func projKey(bc, name string) string {
	return fmt.Sprintf("proj:%s:%s", bc, name)
}

func policyKey(bc, name string) string {
	return fmt.Sprintf("pol:%s:%s", bc, name)
}

func extKey(name string) string {
	return fmt.Sprintf("ext:%s", name)
}

func boundaryKey(bc string, role choreo.BoundaryRole, contract, external string) string {
	return fmt.Sprintf("bnd:%s:%s:%s", bc, role, boundaryTargetValue(contract, external))
}

func boundaryTargetValue(contract, external string) string {
	if strings.TrimSpace(contract) != "" {
		return contract
	}
	if strings.TrimSpace(external) != "" {
		return "ext:" + external
	}
	return ""
}

func boundaryTarget(n *choreo.Node) string {
	return boundaryTargetValue(n.Contract, n.External)
}

func formatNodeElement(n *choreo.Node) string {
	if t := boundaryTarget(n); t != "" {
		return fmt.Sprintf("%s:%s(%s)", n.BC, n.Name, t)
	}
	return fmt.Sprintf("%s:%s:%s", n.BC, n.Kind, n.Name)
}

func sortMismatches(items []Mismatch) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		if items[i].BC != items[j].BC {
			return items[i].BC < items[j].BC
		}
		if items[i].Element != items[j].Element {
			return items[i].Element < items[j].Element
		}
		return items[i].Detail < items[j].Detail
	})
}
