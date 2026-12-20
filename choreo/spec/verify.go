package spec

import (
	"errors"
	"fmt"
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

	model := buildVerifyModel(ws)
	hasIncoming := make(map[string]bool, len(live.Edges))
	for _, e := range live.Edges {
		hasIncoming[e.To] = true
	}
	liveByID := make(map[string]*choreo.Node, len(live.Nodes))
	seenNodes := make(map[string]bool)
	seenContracts := make(map[string]bool)
	mismatches := verifyLiveNodes(ws, live, model, liveByID, hasIncoming, seenNodes, seenContracts)

	seenEdges, edgeMismatches := verifyLiveEdges(live, model, liveByID, hasIncoming)
	mismatches = append(mismatches, edgeMismatches...)

	if !cfg.AllowUnexercised {
		mismatches = append(mismatches, checkMissingDeclared(model, seenNodes, seenContracts, seenEdges)...)
	}

	mismatches = append(mismatches, checkScenarios(ws, live, model)...)

	sortMismatches(mismatches)
	return &VerifyReport{
		OK:         len(mismatches) == 0,
		Mismatches: mismatches,
	}, nil
}

func verifyLiveNodes(
	ws *Workspace,
	live *choreo.Snapshot,
	model *verifyModel,
	liveByID map[string]*choreo.Node,
	hasIncoming, seenNodes, seenContracts map[string]bool,
) []Mismatch {
	for i := range live.Nodes {
		n := &live.Nodes[i]
		liveByID[n.ID] = n
	}
	var mismatches []Mismatch
	for i := range live.Nodes {
		n := &live.Nodes[i]
		key, ok := model.matchLiveNode(n, hasIncoming)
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
		if n.Kind == choreo.KindCommand && n.PublicCommand {
			if mm := checkCommandInitiators(model.cmds[key], n, liveByID); mm != nil {
				mismatches = append(mismatches, *mm)
			}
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

func verifyLiveEdges(
	live *choreo.Snapshot,
	model *verifyModel,
	liveByID map[string]*choreo.Node,
	hasIncoming map[string]bool,
) (map[string]bool, []Mismatch) {
	seenEdges := make(map[string]bool)
	var mismatches []Mismatch
	for _, e := range live.Edges {
		u, uOK := liveByID[e.From]
		v, vOK := liveByID[e.To]
		if !uOK || !vOK {
			continue
		}
		uKey, uKnown := model.matchLiveNode(u, hasIncoming)
		vKey, vKnown := model.matchLiveNode(v, hasIncoming)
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
		seenEdges[edgeKey] = true
	}
	return seenEdges, mismatches
}

type verifyModel struct {
	cmds           map[string]*CommandDecl
	dispatchedCmds map[string]bool
	activeEvents   map[string]bool
	externals      map[string]bool
	seenExpExt     map[string]bool
	projs          map[string]*ProjectionDecl
	policies       map[string]*PolicyDecl
	outboundACLs   map[string]bool
	pubContracts   map[string]bool
	inboundACLs    map[string]bool
	allowedEdges   map[string]bool
	expectedKeys   []expectedNode
	expectedCons   []expectedContract
	expectedEdge   []string
}

type expectedNode struct {
	key     string
	bc      string
	element string
}

type expectedContract struct {
	key     string
	bc      string
	element string
}

func buildVerifyModel(ws *Workspace) *verifyModel {
	idx := buildIndex(ws)
	m := &verifyModel{
		cmds:           make(map[string]*CommandDecl),
		dispatchedCmds: make(map[string]bool),
		activeEvents:   make(map[string]bool),
		externals:      make(map[string]bool, len(ws.Externals)),
		seenExpExt:     make(map[string]bool),
		projs:          make(map[string]*ProjectionDecl),
		policies:       make(map[string]*PolicyDecl),
		outboundACLs:   make(map[string]bool),
		pubContracts:   make(map[string]bool),
		inboundACLs:    make(map[string]bool),
		allowedEdges:   make(map[string]bool),
	}
	for _, ext := range ws.Externals {
		m.externals[ext.Name] = true
	}

	for bc, mc := range ws.Contexts {
		addContextExpectations(m, idx, bc, mc)
	}
	return m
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
		for i := range cmd.ExternalSources {
			extName := cmd.ExternalSources[i].External.Name
			ek := m.ensureExpectedExternal(extName)
			inK := boundaryKey(bc, choreo.BoundaryInboundACL, "", extName)
			if !m.inboundACLs[inK] {
				m.inboundACLs[inK] = true
				m.expectedCons = append(m.expectedCons, expectedContract{
					key:     inK,
					bc:      bc,
					element: "inbound-external-acl " + extName,
				})
			}
			m.addEdge(ek, inK)
			m.addEdge(inK, k)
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
		m.addPolicyDispatches(bc, pk, pol.Dispatches)
		m.addPolicyCalls(bc, pk, pol.Calls)
		for eri := range pol.EventRules {
			er := &pol.EventRules[eri]
			ek := m.ensureActiveEvent(bc, er.Event.Name)
			m.addEdge(ek, pk)
			m.addPolicyDispatches(bc, pk, er.Dispatches)
			m.addPolicyCalls(bc, pk, er.Calls)
		}
		for cri := range pol.ContractRules {
			cr := &pol.ContractRules[cri]
			inK := boundaryKey(bc, choreo.BoundaryInboundACL, cr.Contract.ID, "")
			m.inboundACLs[inK] = true
			m.expectedCons = append(m.expectedCons, expectedContract{
				key:     inK,
				bc:      bc,
				element: "inbound-acl " + cr.Contract.ID,
			})
			if ct, ok := idx.contracts[cr.Contract.ID]; ok {
				ieK := boundaryKey(ct.Context, choreo.BoundaryIntegrationEvent, cr.Contract.ID, "")
				m.addEdge(ieK, inK)
			}
			m.addEdge(inK, pk)
			m.addPolicyDispatches(bc, pk, cr.Dispatches)
			m.addPolicyCalls(bc, pk, cr.Calls)
		}
	}
}

func (m *verifyModel) addPolicyCalls(bc, pk string, calls []CallRule) {
	for i := range calls {
		extName := calls[i].External.Name
		ek := m.ensureExpectedExternal(extName)
		outK := boundaryKey(bc, choreo.BoundaryOutboundACL, "", extName)
		if !m.outboundACLs[outK] {
			m.outboundACLs[outK] = true
			m.expectedCons = append(m.expectedCons, expectedContract{
				key:     outK,
				bc:      bc,
				element: "outbound-external-acl " + extName,
			})
		}
		m.addEdge(pk, outK)
		m.addEdge(outK, ek)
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

func (m *verifyModel) addPolicyDispatches(bc, pk string, dispatches []IdentRef) {
	for _, disp := range dispatches {
		ck := cmdKey(bc, disp.Name)
		m.dispatchedCmds[ck] = true
		m.addEdge(pk, ck)
	}
}

func (m *verifyModel) addReactionExpectations(bc string, reactions []*ReactionDecl) {
	for _, rx := range reactions {
		ek := m.ensureActiveEvent(bc, rx.Event.Name)
		for _, projRef := range rx.Projects {
			m.addEdge(ek, projKey(bc, projRef.Name))
		}
		m.addPublishExpectations(bc, ek, rx.Publishes)
		for _, trig := range rx.Triggers {
			m.addEdge(ek, policyKey(bc, trig.Name))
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

func (m *verifyModel) addPublishExpectations(bc, sourceKey string, publishes []PublishRule) {
	for pi := range publishes {
		pub := &publishes[pi]
		outK := boundaryKey(bc, choreo.BoundaryOutboundACL, pub.Contract.ID, "")
		ieK := boundaryKey(bc, choreo.BoundaryIntegrationEvent, pub.Contract.ID, "")
		m.outboundACLs[outK] = true
		m.pubContracts[ieK] = true
		m.expectedCons = append(m.expectedCons,
			expectedContract{key: outK, bc: bc, element: "outbound-acl " + pub.Contract.ID},
			expectedContract{key: ieK, bc: bc, element: "integration-event " + pub.Contract.ID},
		)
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

func (m *verifyModel) matchLiveNode(n *choreo.Node, hasIncoming map[string]bool) (string, bool) {
	switch n.Kind {
	case choreo.KindCommand:
		return m.matchCommandNode(n, hasIncoming)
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

func (m *verifyModel) matchCommandNode(n *choreo.Node, hasIncoming map[string]bool) (string, bool) {
	k := cmdKey(n.BC, n.Name)
	cmd, ok := m.cmds[k]
	if !ok {
		return "", false
	}
	if n.PublicCommand {
		return k, cmd.Public
	}
	if !cmd.Public {
		return k, true
	}
	// A public command may only execute internally (PublicCommand=false) when
	// a declared policy dispatches it downstream of a causal parent.
	hasParent := n.ParentID != "" || hasIncoming[n.ID]
	return k, m.dispatchedCmds[k] && hasParent
}

func (m *verifyModel) matchProjectionNode(n *choreo.Node) (string, bool) {
	for k, pr := range m.projs {
		if pr.Context != n.BC {
			continue
		}
		if pr.Name == n.Name ||
			n.Name == pr.Context+"."+pr.Name ||
			(n.ReadModel != "" && (pr.Table == n.ReadModel || pr.Name == n.ReadModel)) ||
			strings.ReplaceAll(pr.Table, ".", "_") == n.Name {
			return k, true
		}
	}
	return "", false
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
	if n.Metadata == nil {
		return nil
	}
	rawVer, exists := n.Metadata["eventVersion"]
	if !exists {
		return nil
	}
	ver, ok := toInt(rawVer)
	if !ok {
		return nil
	}
	mc, exists := ws.Contexts[n.BC]
	if !exists {
		return nil
	}
	var declaredAny bool
	for _, ev := range mc.Events {
		if ev.Name == n.Name {
			declaredAny = true
			if ev.Version == ver {
				return nil
			}
		}
	}
	if !declaredAny {
		return nil
	}
	return &Mismatch{
		Kind:    "version-mismatch",
		BC:      n.BC,
		Element: fmt.Sprintf("event %s v%d", n.Name, ver),
		Detail:  fmt.Sprintf("live trace emitted version v%d which is not declared in context %q", ver, n.BC),
	}
}

func checkProjectionDelivery(pr *ProjectionDecl, n *choreo.Node) *Mismatch {
	if pr == nil || pr.Delivery == "" || n.Delivery == "" || pr.Delivery == n.Delivery {
		return nil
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
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
	default:
		return 0, false
	}
}

func checkMissingDeclared(
	model *verifyModel,
	seenNodes, seenContracts, seenEdges map[string]bool,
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
	return out
}

func checkScenarios(ws *Workspace, live *choreo.Snapshot, _ *verifyModel) []Mismatch {
	var out []Mismatch
	nodesByTrace := make(map[string][]*choreo.Node)
	for i := range live.Nodes {
		n := &live.Nodes[i]
		nodesByTrace[n.TraceID] = append(nodesByTrace[n.TraceID], n)
	}

	for _, sc := range ws.Scenarios {
		for _, fl := range sc.Flows {
			out = append(out, checkScenarioFlow(sc, fl, live, nodesByTrace)...)
		}
	}
	return out
}

func checkScenarioFlow(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	live *choreo.Snapshot,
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

	matchingTraces, actorMM := filterScenarioActorTraces(flowKey, fl, matchingTraces, nodesByTrace)
	if actorMM != nil {
		return []Mismatch{*actorMM}
	}
	matchingTraces, extMM := filterScenarioExternalTraces(flowKey, fl, matchingTraces, nodesByTrace)
	if extMM != nil {
		return []Mismatch{*extMM}
	}

	return checkScenarioFlowExpectations(sc, fl, matchingTraces, nodesByTrace)
}

func checkScenarioFlowExpectations(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	flowKey := sc.FlowKey
	if fl.Noop {
		return checkNoopFlowTraces(sc, fl, matchingTraces, nodesByTrace)
	}
	var out []Mismatch
	for i := range fl.Reaches {
		reqEv := &fl.Reaches[i]
		if !traceGroupHasEvent(matchingTraces, nodesByTrace, reqEv.Context, reqEv.Name) {
			out = append(out, Mismatch{
				Kind:    "scenario-mismatch",
				BC:      reqEv.Context,
				Element: fmt.Sprintf("scenario %q reaches %s.%s", flowKey, reqEv.Context, reqEv.Name),
				Detail:  "required reached event missing from scenario trace",
			})
		}
	}
	for _, reqPub := range fl.Publishes {
		if !traceGroupHasContract(matchingTraces, nodesByTrace, reqPub.ID) {
			out = append(out, Mismatch{
				Kind:    "scenario-mismatch",
				Element: fmt.Sprintf("scenario %q publishes %s", flowKey, reqPub.ID),
				Detail:  "required published integration contract missing from scenario trace",
			})
		}
	}
	for _, reqExt := range fl.Calls {
		if !traceGroupHasExternal(matchingTraces, nodesByTrace, reqExt.Name) {
			out = append(out, Mismatch{
				Kind:    "scenario-mismatch",
				Element: fmt.Sprintf("scenario %q calls %s", flowKey, reqExt.Name),
				Detail:  "required external system call missing from scenario trace",
			})
		}
	}
	return out
}

func countScenarioSiblingFlows(sc *ScenarioDecl, fl *ScenarioFlow) (declaredNoop int, hasSucceeded bool) {
	if sc == nil {
		return 1, false
	}
	for _, other := range sc.Flows {
		if other.Context != fl.Context ||
			other.Command.Name != fl.Command.Name ||
			other.Actor.Name != fl.Actor.Name ||
			other.External.Name != fl.External.Name {
			continue
		}
		if other.Noop {
			declaredNoop++
		} else if other.Outcome == choreo.OutcomeSucceeded {
			hasSucceeded = true
		}
	}
	return declaredNoop, hasSucceeded
}

func checkNoopFlowTraces(
	sc *ScenarioDecl,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
) []Mismatch {
	flowKey := sc.FlowKey
	declaredNoop, hasSucceededSibling := countScenarioSiblingFlows(sc, fl)
	cleanCount := 0
	var firstViolation *Mismatch
	for i := range matchingTraces {
		anchor := matchingTraces[i].AnchorNodeID
		nodes := nodesByTrace[matchingTraces[i].TraceID]
		byID := make(map[string]*choreo.Node, len(nodes))
		for _, n := range nodes {
			byID[n.ID] = n
		}
		var violated bool
		for _, n := range nodes {
			if isNoopViolatingNode(n, anchor, byID) {
				if firstViolation == nil {
					firstViolation = &Mismatch{
						Kind:    "scenario-mismatch",
						BC:      n.BC,
						Element: fmt.Sprintf("scenario %q noop %s.%s", flowKey, fl.Context, fl.Command.Name),
						Detail:  fmt.Sprintf("noop flow emitted %s %q", n.Kind, n.Name),
					}
				}
				violated = true
				break
			}
		}
		if !violated {
			cleanCount++
		}
	}
	if hasSucceededSibling {
		if cleanCount >= declaredNoop {
			return nil
		}
		return []Mismatch{{
			Kind:    "scenario-mismatch",
			BC:      fl.Context,
			Element: fmt.Sprintf("scenario %q noop %s.%s", flowKey, fl.Context, fl.Command.Name),
			Detail:  fmt.Sprintf("expected %d clean noop trace(s), found %d", declaredNoop, cleanCount),
		}}
	}
	if firstViolation != nil {
		return []Mismatch{*firstViolation}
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
	if n.BoundaryRole == choreo.BoundaryOutboundACL || n.BoundaryRole == choreo.BoundaryIntegrationEvent {
		return true
	}
	return n.Kind == choreo.KindCommand && n.ID != anchorID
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

func traceGroupHasExternal(
	flows []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
	extName string,
) bool {
	for i := range flows {
		for _, n := range nodesByTrace[flows[i].TraceID] {
			if n.Kind == choreo.KindExternal && n.Name == extName {
				return true
			}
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
			if n.Kind == choreo.KindEvent && n.BC == bc && n.Name == name {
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
				n.Contract == contractID {
				return true
			}
		}
	}
	return false
}

func checkCommandInitiators(cmd *CommandDecl, n *choreo.Node, liveByID map[string]*choreo.Node) *Mismatch {
	if cmd == nil || (len(cmd.Actors) == 0 && len(cmd.ExternalSources) == 0) {
		return nil
	}
	liveActors := n.EffectiveActors()
	liveExternals := effectiveCommandExternals(n, liveByID)

	if len(cmd.Actors) > 0 && (len(liveActors) > 0 || len(cmd.ExternalSources) == 0) {
		allowed := make(map[string]bool, len(cmd.Actors))
		allowedNames := make([]string, 0, len(cmd.Actors))
		for _, a := range cmd.Actors {
			allowed[a.Name] = true
			allowedNames = append(allowedNames, a.Name)
		}
		if mm := validateInitiatorList("actor-mismatch", "initiating actor", n, liveActors, allowed, allowedNames); mm != nil {
			return mm
		}
	}
	if len(cmd.ExternalSources) > 0 && (len(liveExternals) > 0 || len(cmd.Actors) == 0) {
		allowed := make(map[string]bool, len(cmd.ExternalSources))
		allowedNames := make([]string, 0, len(cmd.ExternalSources))
		for i := range cmd.ExternalSources {
			name := cmd.ExternalSources[i].External.Name
			allowed[name] = true
			allowedNames = append(allowedNames, name)
		}
		if mm := validateInitiatorList("external-mismatch", "initiating external system", n, liveExternals, allowed, allowedNames); mm != nil {
			return mm
		}
	}
	return nil
}

func effectiveCommandExternals(n *choreo.Node, liveByID map[string]*choreo.Node) []string {
	out := n.EffectiveExternals()
	if len(out) > 0 || n.ParentID == "" {
		return out
	}
	if parent, ok := liveByID[n.ParentID]; ok {
		switch {
		case parent.Kind == choreo.KindBoundary && parent.BoundaryRole == choreo.BoundaryInboundACL && parent.External != "":
			return choreo.NormalizeExternals(parent.External)
		case parent.Kind == choreo.KindExternal && parent.Name != "":
			return choreo.NormalizeExternals(parent.Name)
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
				"public command %s.%s requires an %s (declared: %s), but live trace recorded none",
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
					"public command %s.%s executed under undeclared %s %q (declared: %s)",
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
	nodesByTrace map[string][]*choreo.Node,
) ([]choreo.Flow, *Mismatch) {
	if fl.Actor.Name == "" {
		return matchingTraces, nil
	}
	var actorTraces []choreo.Flow
	for i := range matchingTraces {
		if traceFlowHasActor(&matchingTraces[i], nodesByTrace, fl.Actor.Name) {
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

func traceFlowHasActor(fl *choreo.Flow, nodesByTrace map[string][]*choreo.Node, actor string) bool {
	if fl.Actor == actor {
		return true
	}
	for _, n := range nodesByTrace[fl.TraceID] {
		if n.ID == fl.AnchorNodeID || (n.Kind == choreo.KindCommand && n.PublicCommand) {
			for _, a := range n.EffectiveActors() {
				if a == actor {
					return true
				}
			}
		}
	}
	return false
}

func filterScenarioExternalTraces(
	flowKey string,
	fl *ScenarioFlow,
	matchingTraces []choreo.Flow,
	nodesByTrace map[string][]*choreo.Node,
) ([]choreo.Flow, *Mismatch) {
	if fl.External.Name == "" {
		return matchingTraces, nil
	}
	var matched []choreo.Flow
	for i := range matchingTraces {
		if traceFlowHasExternal(&matchingTraces[i], nodesByTrace, fl.External.Name) {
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

func traceFlowHasExternal(fl *choreo.Flow, nodesByTrace map[string][]*choreo.Node, extName string) bool {
	if fl.External == extName {
		return true
	}
	for _, n := range nodesByTrace[fl.TraceID] {
		if n.ID == fl.AnchorNodeID || (n.Kind == choreo.KindCommand && n.PublicCommand) {
			for _, ext := range n.EffectiveExternals() {
				if ext == extName {
					return true
				}
			}
		}
		if n.Kind == choreo.KindExternal && n.Name == extName {
			for _, other := range nodesByTrace[fl.TraceID] {
				if other.ParentID == n.ID && other.Kind == choreo.KindBoundary && other.BoundaryRole == choreo.BoundaryInboundACL {
					return true
				}
			}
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
