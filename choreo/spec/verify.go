package spec

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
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

	model, err := buildVerifyModel(ws)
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
	mismatches = append(mismatches, verifyLiveNodes(ws, live, model, liveByID, hasIncoming, seenNodes, seenContracts, seenCmdActors)...)

	seenEdges, seenRuleEdges, edgeMismatches := verifyLiveEdges(live, validEdges, model, liveByID, hasIncoming)
	mismatches = append(mismatches, edgeMismatches...)

	if !cfg.AllowUnexercised {
		mismatches = append(mismatches, checkMissingDeclared(model, seenNodes, seenContracts, seenEdges, seenRuleEdges, seenCmdActors)...)
	}

	mismatches = append(mismatches, checkScenarios(ws, live)...)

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
	hasIncoming, seenNodes, seenContracts map[string]bool,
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
		if n.Outcome == choreo.OutcomeRejected && !isAllowedRejectionNode(n, liveByID, hasIncoming) {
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
	projKeys          []string
	policies          map[string]*PolicyDecl
	outboundACLs      map[string]bool
	pubContracts      map[string]bool
	inboundACLs       map[string]bool
	allowedEdges      map[string]bool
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

func buildVerifyModel(ws *Workspace) (*verifyModel, error) {
	idx, err := buildIndex(ws)
	if err != nil {
		return nil, err
	}
	m := &verifyModel{
		cmds:            make(map[string]*CommandDecl),
		cmdActors:       make(map[string][]string),
		cmdExternals:    make(map[string][]string),
		dispatchedCmds:  make(map[string]bool),
		activeEvents:    make(map[string]bool),
		externals:       make(map[string]bool),
		seenExpExt:      make(map[string]bool),
		projs:           make(map[string]*ProjectionDecl),
		policies:        make(map[string]*PolicyDecl),
		outboundACLs:    make(map[string]bool),
		pubContracts:    make(map[string]bool),
		inboundACLs:     make(map[string]bool),
		allowedEdges:    make(map[string]bool),
		policyRuleEdges: make(map[policyRuleEdge]bool),
	}

	for _, bc := range sortedContextNames(ws) {
		mc := ws.Contexts[bc]
		for _, ext := range mc.Externals {
			m.externals[ext.Name] = true
		}
		addContextExpectations(m, idx, bc, mc)
	}
	m.projKeys = make([]string, 0, len(m.projs))
	for k := range m.projs {
		m.projKeys = append(m.projKeys, k)
	}
	sort.Strings(m.projKeys)
	return m, nil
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
	if seen[key] {
		return
	}
	seen[key] = true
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
		m.addExpectedContract(m.outboundACLs, outK, bc, "outbound-acl "+pub.Contract.ID)
		m.addExpectedContract(m.pubContracts, ieK, bc, "integration-event "+pub.Contract.ID)
		m.addEdge(sourceKey, outK)
		m.addEdge(outK, ieK)
	}
}

func (m *verifyModel) addEdge(fromKey, toKey string) {
	ek := fromKey + " -> " + toKey
	if !m.allowedEdges[ek] {
		m.allowedEdges[ek] = true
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
	if k, ok := m.findProjection(n.BC, func(pr *ProjectionDecl) bool { return pr.Name == n.Name }); ok {
		return k, true
	}
	if k, ok := m.findProjection(n.BC, func(pr *ProjectionDecl) bool { return n.Name == pr.Context+"."+pr.Name }); ok {
		return k, true
	}
	if n.ReadModel != "" {
		if k, count := m.matchUniqueProjection(n.BC, func(pr *ProjectionDecl) bool { return pr.Name == n.ReadModel }); count > 0 {
			return k, count == 1
		}
		if k, count := m.matchUniqueProjection(n.BC, func(pr *ProjectionDecl) bool { return pr.Table == n.ReadModel }); count > 0 {
			return k, count == 1
		}
	}
	k, count := m.matchUniqueProjection(n.BC, func(pr *ProjectionDecl) bool { return strings.ReplaceAll(pr.Table, ".", "_") == n.Name })
	return k, count == 1
}

func (m *verifyModel) findProjection(bc string, match func(*ProjectionDecl) bool) (string, bool) {
	for _, k := range m.projKeys {
		pr := m.projs[k]
		if pr.Context == bc && match(pr) {
			return k, true
		}
	}
	return "", false
}

func (m *verifyModel) matchUniqueProjection(bc string, match func(*ProjectionDecl) bool) (matchedKey string, count int) {
	for _, k := range m.projKeys {
		pr := m.projs[k]
		if pr.Context == bc && match(pr) {
			matchedKey = k
			count++
		}
	}
	if count != 1 {
		return "", count
	}
	return matchedKey, 1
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
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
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

func checkScenarios(ws *Workspace, live *choreo.Snapshot) []Mismatch {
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
		}
	}

	nodesByTrace := make(map[string][]*choreo.Node)
	liveByID := make(map[string]*choreo.Node, len(live.Nodes))
	for i := range live.Nodes {
		n := &live.Nodes[i]
		if strings.TrimSpace(n.ID) != "" {
			if _, exists := liveByID[n.ID]; !exists {
				liveByID[n.ID] = n
			}
		}
		nodesByTrace[n.TraceID] = append(nodesByTrace[n.TraceID], n)
	}

	for _, sc := range ws.Scenarios {
		for _, fl := range sc.Flows {
			out = append(out, checkScenarioFlow(sc, fl, live, liveByID, nodesByTrace)...)
		}
	}
	return out
}

func checkScenarioFlow(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	live *choreo.Snapshot,
	liveByID map[string]*choreo.Node,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	flowKey := sc.FlowKey
	var matchedFlows []choreo.Flow
	for i := range live.Flows {
		lf := &live.Flows[i]
		if lf.FlowKey == flowKey && lf.BC == fl.Context && lf.Name == fl.Command.Name {
			matchedFlows = append(matchedFlows, *lf)
		}
	}
	if len(matchedFlows) == 0 {
		return []Mismatch{{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q flow %s.%s", flowKey, fl.Context, fl.Command.Name),
			Detail:  "expected scenario flow not found in live snapshot",
		}}
	}

	var matchingTraces []choreo.Flow
	for i := range matchedFlows {
		if matchedFlows[i].Outcome == fl.Outcome {
			matchingTraces = append(matchingTraces, matchedFlows[i])
		}
	}
	if len(matchingTraces) == 0 {
		return []Mismatch{{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q flow %s.%s", flowKey, fl.Context, fl.Command.Name),
			Detail:  fmt.Sprintf("expected outcome %q, got %q", fl.Outcome, matchedFlows[0].Outcome),
		}}
	}

	matchingTraces, actorMM := filterScenarioActorTraces(flowKey, fl, matchingTraces, liveByID)
	if actorMM != nil {
		return []Mismatch{*actorMM}
	}
	matchingTraces, extMM := filterScenarioExternalTraces(flowKey, fl, matchingTraces, liveByID)
	if extMM != nil {
		return []Mismatch{*extMM}
	}

	out := checkUnexpectedFlowOutcomes(sc, fl, matchedFlows, liveByID)
	return append(out, checkScenarioFlowExpectations(sc, fl, matchingTraces, liveByID, nodesByTrace)...)
}

func checkUnexpectedFlowOutcomes(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchedFlows []choreo.Flow,
	liveByID map[string]*choreo.Node,
) []Mismatch {
	var out []Mismatch
	for i := range matchedFlows {
		tr := &matchedFlows[i]
		if tr.Outcome == fl.Outcome {
			continue
		}
		if !traceMatchesScenarioInitiator(tr, fl, liveByID) {
			continue
		}
		if scenarioDeclaresFlowOutcome(sc, fl.Context, fl.Command.Name, tr, liveByID) {
			continue
		}
		out = append(out, Mismatch{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q flow %s.%s", sc.FlowKey, fl.Context, fl.Command.Name),
			Detail:  fmt.Sprintf("unexpected trace %q with outcome %q not declared in scenario", tr.TraceID, tr.Outcome),
		})
	}
	return out
}

func scenarioDeclaresFlowOutcome(
	sc *ScenarioDecl,
	bc, cmdName string,
	tr *choreo.Flow,
	liveByID map[string]*choreo.Node,
) bool {
	if sc == nil {
		return false
	}
	for _, other := range sc.Flows {
		if other.Context != bc || other.Command.Name != cmdName || other.Outcome != tr.Outcome {
			continue
		}
		if traceMatchesScenarioInitiator(tr, other, liveByID) {
			return true
		}
	}
	return false
}

func traceMatchesScenarioInitiator(tr *choreo.Flow, fl *ScenarioFlow, liveByID map[string]*choreo.Node) bool {
	if fl.Actor.Name != "" && !traceFlowHasActor(tr, liveByID, fl.Actor.Name) {
		return false
	}
	if fl.External.Name != "" && !traceFlowHasExternal(tr, liveByID, fl.External.Name) {
		return false
	}
	return true
}

func checkScenarioFlowExpectations(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	liveByID map[string]*choreo.Node,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	flowKey := sc.FlowKey
	if fl.Noop {
		return checkNoopFlowTraces(sc, fl, matchingTraces, liveByID, nodesByTrace)
	}
	if fl.Outcome == choreo.OutcomeRejected {
		return checkRejectedFlowTraces(sc, fl, matchingTraces, nodesByTrace)
	}
	var out []Mismatch
	out = append(out, checkSucceededFlowRejections(sc, fl, matchingTraces, nodesByTrace)...)
	for i := range matchingTraces {
		if traceSatisfiesFlowExpectations(&matchingTraces[i], fl, nodesByTrace) {
			return out
		}
	}
	var missing []Mismatch
	for i := range fl.Reaches {
		reqEv := &fl.Reaches[i]
		if !traceGroupHasEvent(matchingTraces, nodesByTrace, reqEv.Context, reqEv.Name) {
			missing = append(missing, Mismatch{
				Kind:    "scenario-mismatch",
				BC:      reqEv.Context,
				Element: fmt.Sprintf("scenario %q reaches %s.%s", flowKey, reqEv.Context, reqEv.Name),
				Detail:  "required reached event missing from scenario trace",
			})
		}
	}
	for _, reqPub := range fl.Publishes {
		if !traceGroupHasContract(matchingTraces, nodesByTrace, reqPub.ID) {
			missing = append(missing, Mismatch{
				Kind:    "scenario-mismatch",
				Element: fmt.Sprintf("scenario %q publishes %s", flowKey, reqPub.ID),
				Detail:  "required published integration contract missing from scenario trace",
			})
		}
	}
	for _, reqExt := range fl.Calls {
		if !traceGroupHasExternal(matchingTraces, nodesByTrace, reqExt.Name) {
			missing = append(missing, Mismatch{
				Kind:    "scenario-mismatch",
				Element: fmt.Sprintf("scenario %q calls %s", flowKey, reqExt.Name),
				Detail:  "required external system call missing from scenario trace",
			})
		}
	}
	if len(missing) > 0 {
		return append(out, missing...)
	}
	out = append(out, Mismatch{
		Kind:    "scenario-mismatch",
		BC:      fl.Context,
		Element: fmt.Sprintf("scenario %q flow %s.%s", flowKey, fl.Context, fl.Command.Name),
		Detail:  "no single scenario trace satisfied all declared reaches, publishes, and calls expectations",
	})
	return out
}

func traceSatisfiesFlowExpectations(
	tr *choreo.Flow,
	fl *ScenarioFlow,
	nodesByTrace map[string][]*choreo.Node,
) bool {
	single := []choreo.Flow{*tr}
	for i := range fl.Reaches {
		reqEv := &fl.Reaches[i]
		if !traceGroupHasEvent(single, nodesByTrace, reqEv.Context, reqEv.Name) {
			return false
		}
	}
	for _, reqPub := range fl.Publishes {
		if !traceGroupHasContract(single, nodesByTrace, reqPub.ID) {
			return false
		}
	}
	for _, reqExt := range fl.Calls {
		if !traceGroupHasExternal(single, nodesByTrace, reqExt.Name) {
			return false
		}
	}
	return true
}

func scenarioSucceededSiblings(sc *ScenarioDecl, fl *ScenarioFlow) (declaredNoop int, succeededSiblings []*ScenarioFlow) {
	if sc == nil {
		return 1, nil
	}
	for _, other := range sc.Flows {
		if other.Context != fl.Context || other.Command.Name != fl.Command.Name {
			continue
		}
		if other.Noop {
			if other.Actor.Name == fl.Actor.Name && other.External.Name == fl.External.Name {
				declaredNoop++
			}
		} else if other.Outcome == choreo.OutcomeSucceeded && scenarioInitiatorsMatch(fl, other) {
			succeededSiblings = append(succeededSiblings, other)
		}
	}
	return declaredNoop, succeededSiblings
}

func traceCoveredBySucceededSibling(tr *choreo.Flow, siblings []*ScenarioFlow, liveByID map[string]*choreo.Node) bool {
	for _, sib := range siblings {
		if traceMatchesScenarioInitiator(tr, sib, liveByID) {
			return true
		}
	}
	return false
}

func scenarioInitiatorsMatch(a, b *ScenarioFlow) bool {
	if (a.Actor.Name == "" && a.External.Name == "") ||
		(b.Actor.Name == "" && b.External.Name == "") {
		return true
	}
	return a.Actor.Name == b.Actor.Name && a.External.Name == b.External.Name
}

func findDownstreamViolation(trace *choreo.Flow, nodesByTrace map[string][]*choreo.Node) *choreo.Node {
	nodes := nodesByTrace[trace.TraceID]
	byID := make(map[string]*choreo.Node, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}
	for _, n := range nodes {
		if isNoopViolatingNode(n, trace.AnchorNodeID, byID) {
			return n
		}
	}
	return nil
}

func checkRejectedFlowTraces(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	for i := range matchingTraces {
		if n := findDownstreamViolation(&matchingTraces[i], nodesByTrace); n != nil {
			return []Mismatch{{
				Kind:    "scenario-mismatch",
				BC:      n.BC,
				Element: fmt.Sprintf("scenario %q rejected %s.%s", sc.FlowKey, fl.Context, fl.Command.Name),
				Detail:  fmt.Sprintf("rejected flow emitted %s %q", n.Kind, n.Name),
			}}
		}
	}
	return nil
}

func checkNoopFlowTraces(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	liveByID map[string]*choreo.Node,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	flowKey := sc.FlowKey
	declaredNoop, succeededSiblings := scenarioSucceededSiblings(sc, fl)
	cleanCount := 0
	var firstUnexcused *Mismatch
	for i := range matchingTraces {
		tr := &matchingTraces[i]
		n := findDownstreamViolation(tr, nodesByTrace)
		if n == nil {
			cleanCount++
			continue
		}
		if traceCoveredBySucceededSibling(tr, succeededSiblings, liveByID) {
			continue
		}
		if firstUnexcused == nil {
			firstUnexcused = &Mismatch{
				Kind:    "scenario-mismatch",
				BC:      n.BC,
				Element: fmt.Sprintf("scenario %q noop %s.%s", flowKey, fl.Context, fl.Command.Name),
				Detail:  fmt.Sprintf("noop flow emitted %s %q", n.Kind, n.Name),
			}
		}
	}
	if firstUnexcused != nil {
		return []Mismatch{*firstUnexcused}
	}
	if cleanCount < declaredNoop {
		return []Mismatch{{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q noop %s.%s", flowKey, fl.Context, fl.Command.Name),
			Detail:  fmt.Sprintf("expected %d clean noop trace(s), found %d", declaredNoop, cleanCount),
		}}
	}
	return nil
}

func isNoopViolatingNode(n *choreo.Node, anchorID string, byID map[string]*choreo.Node) bool {
	if isDescendantOf(n, anchorID, byID) {
		return true
	}
	if n.Kind == choreo.KindEvent || n.Kind == choreo.KindProjection || n.Kind == choreo.KindPolicy {
		return true
	}
	if n.Kind == choreo.KindExternal && !isInboundExternalRoot(n, anchorID, byID) {
		return true
	}
	if n.BoundaryRole == choreo.BoundaryOutboundACL || n.BoundaryRole == choreo.BoundaryIntegrationEvent {
		return true
	}
	return n.Kind == choreo.KindCommand && n.ID != anchorID
}

func isInboundExternalRoot(n *choreo.Node, anchorID string, byID map[string]*choreo.Node) bool {
	if anchorID == "" || n.Kind != choreo.KindExternal || n.ParentID != "" {
		return false
	}
	anchor, ok := byID[anchorID]
	if !ok {
		return false
	}
	seen := map[string]bool{anchor.ID: true}
	currID := anchor.ParentID
	for currID != "" {
		if currID == n.ID {
			return true
		}
		if seen[currID] {
			return false
		}
		seen[currID] = true
		parent, exists := byID[currID]
		if !exists || !isExternalInboundACL(parent) {
			return false
		}
		currID = parent.ParentID
	}
	return false
}

func isDescendantOf(n *choreo.Node, anchorID string, byID map[string]*choreo.Node) bool {
	if anchorID == "" || n.ID == anchorID {
		return false
	}
	seen := make(map[string]bool)
	curr := n.ParentID
	for curr != "" {
		if curr == anchorID {
			return true
		}
		if seen[curr] {
			return false
		}
		seen[curr] = true
		parent, ok := byID[curr]
		if !ok {
			return false
		}
		curr = parent.ParentID
	}
	return false
}

func checkSucceededFlowRejections(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	var out []Mismatch
	for i := range matchingTraces {
		for _, n := range nodesByTrace[matchingTraces[i].TraceID] {
			if n.Outcome != choreo.OutcomeRejected {
				continue
			}
			detail := fmt.Sprintf("succeeded flow contains rejected %s %q", n.Kind, n.Name)
			if n.Error != "" {
				detail = fmt.Sprintf("%s: %s", detail, n.Error)
			}
			out = append(out, Mismatch{
				Kind:    "scenario-mismatch",
				BC:      n.BC,
				Element: fmt.Sprintf("scenario %q flow %s.%s", sc.FlowKey, fl.Context, fl.Command.Name),
				Detail:  detail,
			})
		}
	}
	return out
}

func traceGroupHasExternal(
	flows []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
	extName string,
) bool {
	for i := range flows {
		fl := &flows[i]
		nodes := nodesByTrace[fl.TraceID]
		byID := make(map[string]*choreo.Node, len(nodes))
		for _, n := range nodes {
			byID[n.ID] = n
		}
		for _, n := range nodes {
			if n.Kind != choreo.KindExternal || n.Name != extName || n.Outcome == choreo.OutcomeRejected {
				continue
			}
			if !isDescendantOf(n, fl.AnchorNodeID, byID) {
				continue
			}
			parent, ok := byID[n.ParentID]
			if !ok || parent.Kind != choreo.KindBoundary || parent.BoundaryRole != choreo.BoundaryOutboundACL || parent.Outcome == choreo.OutcomeRejected {
				continue
			}
			return true
		}
	}
	return false
}

func traceGroupHasEvent(
	flows []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
	bc, name string,
) bool {
	for i := range flows {
		for _, n := range nodesByTrace[flows[i].TraceID] {
			if n.Kind == choreo.KindEvent && n.BC == bc && n.Name == name && n.Outcome != choreo.OutcomeRejected {
				return true
			}
		}
	}
	return false
}

func traceGroupHasContract(
	flows []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
	contractID string,
) bool {
	for i := range flows {
		for _, n := range nodesByTrace[flows[i].TraceID] {
			if n.Kind == choreo.KindBoundary &&
				n.BoundaryRole == choreo.BoundaryIntegrationEvent &&
				n.Contract == contractID &&
				n.Outcome != choreo.OutcomeRejected {
				return true
			}
		}
	}
	return false
}

func checkCommandInitiators(
	cmdActors, cmdExternals []string,
	n *choreo.Node,
	liveByID map[string]*choreo.Node,
) *Mismatch {
	if len(cmdActors) == 0 && len(cmdExternals) == 0 {
		return nil
	}
	liveActors := n.EffectiveActors()
	liveExternals := effectiveCommandExternals(n, liveByID)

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

func effectiveCommandExternals(n *choreo.Node, liveByID map[string]*choreo.Node) []string {
	if n == nil {
		return nil
	}
	out := n.EffectiveExternals()
	if len(out) > 0 || n.ParentID == "" {
		return out
	}
	seen := map[string]bool{n.ID: true}
	currID := n.ParentID
	for currID != "" {
		if seen[currID] {
			return nil
		}
		seen[currID] = true
		parent, ok := liveByID[currID]
		if !ok {
			return nil
		}
		switch {
		case isExternalInboundACL(parent):
			if strings.TrimSpace(parent.External) != "" {
				return choreo.NormalizeExternals(parent.External)
			}
			currID = parent.ParentID
		case parent.Kind == choreo.KindExternal && strings.TrimSpace(parent.Name) != "":
			return choreo.NormalizeExternals(parent.Name)
		default:
			return nil
		}
	}
	return nil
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

func filterScenarioActorTraces(
	flowKey string,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	liveByID map[string]*choreo.Node,
) ([]choreo.Flow, *Mismatch) {
	if fl.Actor.Name == "" {
		return matchingTraces, nil
	}
	var actorTraces []choreo.Flow
	for i := range matchingTraces {
		if traceFlowHasActor(&matchingTraces[i], liveByID, fl.Actor.Name) {
			actorTraces = append(actorTraces, matchingTraces[i])
		}
	}
	if len(actorTraces) == 0 {
		return nil, &Mismatch{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q flow %s.%s by %s", flowKey, fl.Context, fl.Command.Name, fl.Actor.Name),
			Detail:  fmt.Sprintf("expected scenario execution initiated by actor %q", fl.Actor.Name),
		}
	}
	return actorTraces, nil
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

func filterScenarioExternalTraces(
	flowKey string,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	liveByID map[string]*choreo.Node,
) ([]choreo.Flow, *Mismatch) {
	if fl.External.Name == "" {
		return matchingTraces, nil
	}
	var matched []choreo.Flow
	for i := range matchingTraces {
		if traceFlowHasExternal(&matchingTraces[i], liveByID, fl.External.Name) {
			matched = append(matched, matchingTraces[i])
		}
	}
	if len(matched) == 0 {
		return nil, &Mismatch{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q flow %s.%s from %s", flowKey, fl.Context, fl.Command.Name, fl.External.Name),
			Detail:  fmt.Sprintf("expected scenario execution initiated from external system %q", fl.External.Name),
		}
	}
	return matched, nil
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
	for _, ext := range effectiveCommandExternals(anchor, liveByID) {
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
		return items[i].Element < items[j].Element
	})
}
