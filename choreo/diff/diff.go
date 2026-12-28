// Package diff computes semantic structural diffs between baseline and head Choreography
// snapshots, generates GitHub Pull Request Markdown summaries, and enforces CI contract gates.
package diff

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"eventsalsa.dev/choreo"
)

// Status classifies an element in a semantic choreography diff.
type Status string

const (
	// StatusUnchanged indicates identical structure and semantic fields across base and head.
	StatusUnchanged Status = "unchanged"
	// StatusAdded indicates an element introduced in head.
	StatusAdded Status = "added"
	// StatusRemoved indicates an element present in base that disappeared in head.
	StatusRemoved Status = "removed"
	// StatusChanged indicates an element present in both snapshots whose semantic fields differ.
	StatusChanged Status = "changed"
)

// FieldChange captures a before/after diff on one semantic attribute of a node.
type FieldChange struct {
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// DiffNode carries the canonical node payload annotated with diff Status and field changes.
type DiffNode struct { //nolint:revive,govet // DiffNode clarity; fieldalignment: embedded schema order
	choreo.Node
	ChangedFields []FieldChange `json:"changedFields,omitempty"`
	Status        Status        `json:"status"`
}

// DiffEdge carries a directed edge annotated with Status.
type DiffEdge struct { //nolint:revive // exported DiffEdge name is clearer across choreo/diff callers
	choreo.Edge
	Status Status `json:"status"`
}

// DiffFlow summarizes change counts within one root workflow or scenario.
type DiffFlow struct { //nolint:revive // exported DiffFlow name is clearer across choreo/diff callers
	TraceID      string          `json:"traceId"`
	AnchorNodeID string          `json:"anchorNodeId"`
	FlowKey      string          `json:"flowKey,omitempty"`
	Actor        string          `json:"actor,omitempty"`
	External     string          `json:"external,omitempty"`
	BC           string          `json:"bc"`
	Kind         choreo.NodeKind `json:"kind"`
	Name         string          `json:"name"`
	Outcome      choreo.Outcome  `json:"outcome"`
	Status       Status          `json:"status"`
	Added        int             `json:"added"`
	Removed      int             `json:"removed"`
	Changed      int             `json:"changed"`
	Unchanged    int             `json:"unchanged"`
	Synthesized  bool            `json:"synthesized,omitempty"`
}

// Summary aggregates snapshot-wide diff totals.
type Summary struct {
	AddedNodes       int `json:"addedNodes"`
	RemovedNodes     int `json:"removedNodes"`
	ChangedNodes     int `json:"changedNodes"`
	UnchangedNodes   int `json:"unchangedNodes"`
	AddedEdges       int `json:"addedEdges"`
	RemovedEdges     int `json:"removedEdges"`
	ChangedContracts int `json:"changedContracts"`
	RemovedContracts int `json:"removedContracts"`
	TouchedFlows     int `json:"touchedFlows"`
}

// ChoreographyDiff holds the full semantic comparison between base and head snapshots.
type ChoreographyDiff struct {
	Version     string     `json:"version"`
	BaseRef     string     `json:"baseRef,omitempty"`
	HeadRef     string     `json:"headRef,omitempty"`
	GeneratedAt string     `json:"generatedAt"`
	Nodes       []DiffNode `json:"nodes"`
	Edges       []DiffEdge `json:"edges"`
	Flows       []DiffFlow `json:"flows"`
	Summary     Summary    `json:"summary"`
}

type compareConfig struct {
	baseRef    string
	headRef    string
	structural bool
}

// CompareOption configures Compare options.
type CompareOption func(*compareConfig)

// WithRefs labels baseRef and headRef on the resulting ChoreographyDiff.
func WithRefs(baseRef, headRef string) CompareOption {
	return func(cfg *compareConfig) {
		cfg.baseRef = strings.TrimSpace(baseRef)
		cfg.headRef = strings.TrimSpace(headRef)
	}
}

// WithStructural skips runtime-only enrichment fields (metadata, mapping prose, and raw error
// text) when comparing a compiled .choreo specification against a live trace snapshot.
func WithStructural() CompareOption {
	return func(cfg *compareConfig) {
		cfg.structural = true
	}
}

// Compare computes the semantic graph diff between base and head snapshots, retaining all
// node kinds (including boundary and projection nodes) for interactive inspection.
func Compare(base, head *choreo.Snapshot, opts ...CompareOption) (*ChoreographyDiff, error) {
	if base == nil {
		base = &choreo.Snapshot{Version: choreo.SnapshotVersion, GeneratedAt: choreo.DefaultCanonicalTimestamp}
	}
	if head == nil {
		return nil, errors.New("choreo/diff: head snapshot cannot be nil")
	}
	var cfg compareConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	diffNodes, summary, baseToHeadID, err := diffNodesMap(base.Nodes, head.Nodes, cfg.structural)
	if err != nil {
		return nil, err
	}
	diffEdges, addedEdges, removedEdges := diffEdgesMap(base.Edges, head.Edges, baseToHeadID)
	summary.AddedEdges = addedEdges
	summary.RemovedEdges = removedEdges

	diffFlows, touched, err := diffFlowsList(base.Flows, head.Flows, diffNodes, baseToHeadID)
	if err != nil {
		return nil, err
	}
	summary.TouchedFlows = touched

	genAt := head.GeneratedAt
	if genAt == "" {
		genAt = choreo.DefaultCanonicalTimestamp
	}

	return &ChoreographyDiff{
		Nodes:       diffNodes,
		Edges:       diffEdges,
		Flows:       diffFlows,
		Version:     choreo.SnapshotVersion,
		BaseRef:     cfg.baseRef,
		HeadRef:     cfg.headRef,
		GeneratedAt: genAt,
		Summary:     summary,
	}, nil
}

func indexNodesByID(nodes []choreo.Node) map[string]choreo.Node {
	byID := make(map[string]choreo.Node, len(nodes))
	for i := range nodes {
		byID[nodes[i].ID] = nodes[i]
	}
	return byID
}

func collectSortedNodeIDs(baseNodes, headNodes []choreo.Node) []string {
	seen := make(map[string]struct{}, len(baseNodes)+len(headNodes))
	allIDs := make([]string, 0, len(baseNodes)+len(headNodes))
	for i := range headNodes {
		id := headNodes[i].ID
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			allIDs = append(allIDs, id)
		}
	}
	for i := range baseNodes {
		id := baseNodes[i].ID
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			allIDs = append(allIDs, id)
		}
	}
	sort.Strings(allIDs)
	return allIDs
}

type contractDiffTracker struct {
	headContracts map[string]bool
	baseContracts map[string]bool
	seenChanged   map[string]bool
	seenRemoved   map[string]bool
}

func newContractDiffTracker(baseNodes, headNodes []choreo.Node) *contractDiffTracker {
	return &contractDiffTracker{
		headContracts: activeContractSet(headNodes),
		baseContracts: activeContractSet(baseNodes),
		seenChanged:   make(map[string]bool),
		seenRemoved:   make(map[string]bool),
	}
}

func markOnce(seen map[string]bool, key string, count *int) {
	if !seen[key] {
		seen[key] = true
		*count++
	}
}

func (t *contractDiffTracker) recordAdded(hNode *choreo.Node, sum *Summary) DiffNode {
	sum.AddedNodes++
	if isContractNode(hNode) && !t.baseContracts[contractIdentity(hNode)] {
		markOnce(t.seenChanged, uniqueContractKey(hNode), &sum.ChangedContracts)
	}
	return DiffNode{Node: *hNode, Status: StatusAdded}
}

func (t *contractDiffTracker) recordRemoved(bNode *choreo.Node, sum *Summary) DiffNode {
	sum.RemovedNodes++
	if isContractNode(bNode) && !t.headContracts[contractIdentity(bNode)] {
		cid := uniqueContractKey(bNode)
		markOnce(t.seenRemoved, cid, &sum.RemovedContracts)
		markOnce(t.seenChanged, cid, &sum.ChangedContracts)
	}
	return DiffNode{Node: *bNode, Status: StatusRemoved}
}

func (t *contractDiffTracker) recordMatched(bNode, hNode *choreo.Node, structural bool, sum *Summary) (DiffNode, error) {
	changes, err := compareNodeFields(bNode, hNode, structural)
	if err != nil {
		return DiffNode{}, err
	}
	st := StatusUnchanged
	if len(changes) > 0 {
		st = StatusChanged
		sum.ChangedNodes++
		if hasContractFieldChange(changes) {
			markOnce(t.seenChanged, uniqueContractKey(hNode), &sum.ChangedContracts)
		}
	} else {
		sum.UnchangedNodes++
	}
	return DiffNode{
		Node:          *hNode,
		Status:        st,
		ChangedFields: changes,
	}, nil
}

func diffNodesMap(baseNodes, headNodes []choreo.Node, structural bool) ([]DiffNode, Summary, map[string]string, error) {
	baseByID := indexNodesByID(baseNodes)
	headByID := indexNodesByID(headNodes)
	allIDs := collectSortedNodeIDs(baseNodes, headNodes)

	unmatchedBase, unmatchedHead := collectUnmatchedNodeIDs(allIDs, baseByID, headByID)
	var baseToHead, headToBase map[string]string
	if structural {
		baseToHead, headToBase = matchStructuralBoundaryNames(unmatchedBase, unmatchedHead, baseByID, headByID)
		if len(baseToHead) > 0 {
			unmatchedBase = filterOutMatched(unmatchedBase, baseToHead)
			unmatchedHead = filterOutMatched(unmatchedHead, headToBase)
		}
	}
	lineageB2H, lineageH2B := matchContractVersionLineage(unmatchedBase, unmatchedHead, baseByID, headByID)
	baseToHead = mergeStringMaps(baseToHead, lineageB2H)
	headToBase = mergeStringMaps(headToBase, lineageH2B)

	var sum Summary
	tracker := newContractDiffTracker(baseNodes, headNodes)
	out := make([]DiffNode, 0, len(allIDs)-len(baseToHead))
	for _, id := range allIDs {
		if _, remapped := baseToHead[id]; remapped {
			continue
		}
		bNode, inBase := baseByID[id]
		hNode, inHead := headByID[id]

		switch {
		case inBase && inHead:
			dn, err := tracker.recordMatched(&bNode, &hNode, structural, &sum)
			if err != nil {
				return nil, Summary{}, nil, err
			}
			out = append(out, dn)
		case inHead:
			if bID, paired := headToBase[id]; paired {
				matchedBase := baseByID[bID]
				dn, err := tracker.recordMatched(&matchedBase, &hNode, structural, &sum)
				if err != nil {
					return nil, Summary{}, nil, err
				}
				out = append(out, dn)
				continue
			}
			out = append(out, tracker.recordAdded(&hNode, &sum))
		default:
			out = append(out, tracker.recordRemoved(&bNode, &sum))
		}
	}
	return out, sum, baseToHead, nil
}

func collectUnmatchedNodeIDs(
	allIDs []string,
	baseByID, headByID map[string]choreo.Node,
) (unmatchedBase, unmatchedHead []string) {
	for _, id := range allIDs {
		_, inBase := baseByID[id]
		_, inHead := headByID[id]
		switch {
		case inBase && !inHead:
			unmatchedBase = append(unmatchedBase, id)
		case !inBase && inHead:
			unmatchedHead = append(unmatchedHead, id)
		}
	}
	return unmatchedBase, unmatchedHead
}

func filterOutMatched(ids []string, matched map[string]string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := matched[id]; !ok {
			out = append(out, id)
		}
	}
	return out
}

func mergeStringMaps(dst, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// matchStructuralBoundaryNames pairs unmatched base and head node IDs whose only difference is
// the display Name field on BoundaryIntegrationEvent segments with a non-empty Contract ID.
// Both ancestor segments and the node's own trailing segment are normalized by replacing
// fields[2] (Name) with fields[4] (Contract), preserving any "#N" disambiguation suffix and
// refusing ambiguous non-1:1 matches.
func matchStructuralBoundaryNames(
	unmatchedBase, unmatchedHead []string,
	baseByID, headByID map[string]choreo.Node,
) (baseToHead, headToBase map[string]string) {
	return pairUniqueByKey(unmatchedBase, unmatchedHead, baseByID, headByID, structuralBoundaryNameKey)
}

func structuralBoundaryNameKey(id string, nodes map[string]choreo.Node) (string, bool) {
	origSegments := strings.Split(id, "/")
	segments := slices.Clone(origSegments)
	changed := false
	for i, seg := range origSegments {
		segPath := strings.Join(origSegments[:i+1], "/")
		if norm, ok := normalizeStructuralBoundarySegment(seg, segPath, nodes); ok {
			segments[i] = norm
			changed = true
		}
	}
	if !changed {
		return "", false
	}
	return strings.Join(segments, "/"), true
}

func normalizeStructuralBoundarySegment(seg, segPath string, nodes map[string]choreo.Node) (string, bool) {
	node, ok := nodes[segPath]
	if !ok || !isIntegrationEventBoundary(&node) {
		return seg, false
	}
	body, suffix, hasSuffix := strings.Cut(seg, "#")
	fields := strings.Split(body, ":")
	if len(fields) != 5 || fields[1] != string(choreo.KindBoundary) || fields[4] == "" {
		return seg, false
	}
	fields[2] = fields[4]
	rebuilt := strings.Join(fields, ":")
	if hasSuffix {
		return rebuilt + "#" + suffix, true
	}
	return rebuilt, true
}

func isIntegrationEventBoundary(n *choreo.Node) bool {
	return n.Kind == choreo.KindBoundary &&
		n.BoundaryRole == choreo.BoundaryIntegrationEvent &&
		strings.TrimSpace(n.Contract) != ""
}

// matchContractVersionLineage pairs remaining unmatched base and head node IDs whose ancestor
// path differs solely by contract version suffixes (".v<digits>" -> ".v*"), and optionally
// trailing version labels ("v<digits>" -> "v*") in IntegrationEvent boundary Names, refusing
// ambiguous duplicates where a lineage key does not map 1:1.
func matchContractVersionLineage(
	unmatchedBase, unmatchedHead []string,
	baseByID, headByID map[string]choreo.Node,
) (baseToHead, headToBase map[string]string) {
	return pairUniqueByKey(unmatchedBase, unmatchedHead, baseByID, headByID, contractVersionLineageKey)
}

func pairUniqueByKey(
	unmatchedBase, unmatchedHead []string,
	baseByID, headByID map[string]choreo.Node,
	keyFn func(id string, nodes map[string]choreo.Node) (string, bool),
) (baseToHead, headToBase map[string]string) {
	baseByKey := make(map[string][]string)
	for _, id := range unmatchedBase {
		if key, ok := keyFn(id, baseByID); ok {
			baseByKey[key] = append(baseByKey[key], id)
		}
	}
	if len(baseByKey) == 0 {
		return nil, nil
	}
	headByKey := make(map[string][]string)
	for _, id := range unmatchedHead {
		if key, ok := keyFn(id, headByID); ok {
			headByKey[key] = append(headByKey[key], id)
		}
	}
	for key, bIDs := range baseByKey {
		hIDs := headByKey[key]
		if len(bIDs) != 1 || len(hIDs) != 1 {
			continue
		}
		if baseToHead == nil {
			baseToHead = make(map[string]string)
			headToBase = make(map[string]string)
		}
		baseToHead[bIDs[0]] = hIDs[0]
		headToBase[hIDs[0]] = bIDs[0]
	}
	return baseToHead, headToBase
}

// contractVersionLineageKey normalizes contract version suffixes (".v<digits>" -> ".v*")
// strictly inside ancestor segments of a canonical node ID, and trailing version labels
// ("v<digits>" -> "v*") on IntegrationEvent boundary names. The trailing own segment is
// never normalized so evolved contract boundary nodes remain removed/added.
func contractVersionLineageKey(id string, nodes map[string]choreo.Node) (string, bool) {
	slashIdx := strings.LastIndexByte(id, '/')
	if slashIdx <= 0 {
		return "", false
	}
	origAncestors := strings.Split(id[:slashIdx], "/")
	ancestors := slices.Clone(origAncestors)
	changed := false
	for i, seg := range origAncestors {
		ancPath := strings.Join(origAncestors[:i+1], "/")
		if norm, ok := normalizeAncestorContractSegment(seg, ancPath, nodes); ok {
			ancestors[i] = norm
			changed = true
		}
	}
	if !changed {
		return "", false
	}
	return strings.Join(ancestors, "/") + id[slashIdx:], true
}

func normalizeAncestorContractSegment(seg, ancPath string, nodes map[string]choreo.Node) (string, bool) {
	body, suffix, hasSuffix := strings.Cut(seg, "#")
	fields := strings.Split(body, ":")
	if len(fields) != 5 {
		return seg, false
	}
	normTarget, ok := normalizeContractVersion(fields[4])
	if !ok {
		return seg, false
	}
	fields[4] = normTarget
	if allowNameVersionNorm(fields, ancPath, nodes) {
		if normName, nameOK := normalizeContractNameVersion(fields[2]); nameOK {
			fields[2] = normName
		}
	}
	rebuilt := strings.Join(fields, ":")
	if hasSuffix {
		return rebuilt + "#" + suffix, true
	}
	return rebuilt, true
}

func allowNameVersionNorm(fields []string, ancPath string, nodes map[string]choreo.Node) bool {
	if fields[1] != string(choreo.KindBoundary) {
		return false
	}
	ancNode, ok := nodes[ancPath]
	if !ok {
		return false
	}
	return ancNode.Kind == choreo.KindBoundary && ancNode.BoundaryRole == choreo.BoundaryIntegrationEvent
}

// normalizeContractNameVersion normalizes a trailing version token ("v<digits>") in an
// escaped boundary name field when it stands alone or immediately follows "%20", " ", or ".".
func normalizeContractNameVersion(name string) (string, bool) {
	if name == "" {
		return name, false
	}
	idx := strings.LastIndexByte(name, 'v')
	if idx < 0 || !isASCIIDigits(name[idx+1:]) {
		return name, false
	}
	if idx > 0 {
		prefix := name[:idx]
		if !strings.HasSuffix(prefix, "%20") &&
			!strings.HasSuffix(prefix, " ") &&
			!strings.HasSuffix(prefix, ".") {
			return name, false
		}
	}
	return name[:idx+1] + "*", true
}

func normalizeContractVersion(target string) (string, bool) {
	if target == "" || strings.HasPrefix(target, "ext%3A") || strings.HasPrefix(target, "ext:") {
		return target, false
	}
	idx := strings.LastIndex(target, ".v")
	if idx <= 0 || !isASCIIDigits(target[idx+2:]) {
		return target, false
	}
	return target[:idx+2] + "*", true
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareNodeFields(b, h *choreo.Node, structural bool) ([]FieldChange, error) {
	var changes []FieldChange
	appendField := func(name, bv, hv string) {
		if bv != hv {
			changes = append(changes, FieldChange{Field: name, Before: bv, After: hv})
		}
	}
	appendField("bc", b.BC, h.BC)
	appendField("kind", string(b.Kind), string(h.Kind))
	if !structural || !isIntegrationEventBoundary(b) || !isIntegrationEventBoundary(h) {
		appendField("name", b.Name, h.Name)
	}
	appendField("contract", b.Contract, h.Contract)
	appendField("boundaryRole", string(b.BoundaryRole), string(h.BoundaryRole))
	appendField("readModel", b.ReadModel, h.ReadModel)
	appendField("operation", b.Operation, h.Operation)
	appendField("delivery", b.Delivery, h.Delivery)
	appendField("outcome", string(b.Outcome), string(h.Outcome))

	changes = appendNamedListDiff(changes, "actor", "actors", len(b.Actors) > 0 || len(h.Actors) > 0, b.EffectiveActors(), h.EffectiveActors())
	changes = appendNamedListDiff(changes, "external", "externals", len(b.Externals) > 0 || len(h.Externals) > 0, b.EffectiveExternals(), h.EffectiveExternals())

	if structural {
		return changes, nil
	}

	appendField("mapping", b.Mapping, h.Mapping)
	appendField("error", b.Error, h.Error)

	baseMeta := normalizedDiffMetadata(b.Metadata)
	headMeta := normalizedDiffMetadata(h.Metadata)
	if !reflect.DeepEqual(baseMeta, headMeta) {
		before, err := marshalCompact(baseMeta)
		if err != nil {
			return nil, fmt.Errorf("choreo/diff: marshal base metadata for node %q: %w", b.ID, err)
		}
		after, err := marshalCompact(headMeta)
		if err != nil {
			return nil, fmt.Errorf("choreo/diff: marshal head metadata for node %q: %w", h.ID, err)
		}
		changes = append(changes, FieldChange{
			Field:  "metadata",
			Before: before,
			After:  after,
		})
	}
	return changes, nil
}

func appendNamedListDiff(
	changes []FieldChange,
	singular, plural string,
	forcePlural bool,
	before, after []string,
) []FieldChange {
	if slices.Equal(before, after) {
		return changes
	}
	field := singular
	if len(before) > 1 || len(after) > 1 || forcePlural {
		field = plural
	}
	return append(changes, FieldChange{
		Field:  field,
		Before: strings.Join(before, ", "),
		After:  strings.Join(after, ", "),
	})
}

func normalizedDiffMetadata(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	var out map[string]any
	for k, v := range in {
		if choreo.IsVolatileMetadataKey(k) {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(in))
		}
		out[k] = v
	}
	return out
}

func activeContractSet(nodes []choreo.Node) map[string]bool {
	out := make(map[string]bool)
	for i := range nodes {
		if isContractNode(&nodes[i]) {
			out[contractIdentity(&nodes[i])] = true
		}
	}
	return out
}

func uniqueContractKey(n *choreo.Node) string {
	if cid := strings.TrimSpace(n.Contract); cid != "" {
		return cid
	}
	return contractIdentity(n)
}

func contractIdentity(n *choreo.Node) string {
	return n.BC + "|" + string(n.BoundaryRole) + "|" + strings.TrimSpace(n.Contract)
}

func marshalCompact(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func isContractNode(n *choreo.Node) bool {
	if n.Kind == choreo.KindBoundary {
		return n.BoundaryRole == choreo.BoundaryIntegrationEvent || strings.TrimSpace(n.Contract) != ""
	}
	return strings.TrimSpace(n.Contract) != ""
}

func hasContractFieldChange(changes []FieldChange) bool {
	for _, c := range changes {
		if c.Field == "contract" || c.Field == "mapping" || c.Field == "boundaryRole" {
			return true
		}
	}
	return false
}

type edgeKey struct {
	from string
	to   string
}

func remapNodeID(id string, baseToHeadID map[string]string) string {
	if mapped, ok := baseToHeadID[id]; ok {
		return mapped
	}
	return id
}

func diffEdgesMap(
	baseEdges, headEdges []choreo.Edge,
	baseToHeadID map[string]string,
) (edges []DiffEdge, added, removed int) {
	baseMap := make(map[edgeKey]choreo.Edge, len(baseEdges))
	for i := range baseEdges {
		e := baseEdges[i]
		e.From = remapNodeID(e.From, baseToHeadID)
		e.To = remapNodeID(e.To, baseToHeadID)
		baseMap[edgeKey{from: e.From, to: e.To}] = e
	}
	headMap := make(map[edgeKey]choreo.Edge, len(headEdges))
	for i := range headEdges {
		headMap[edgeKey{from: headEdges[i].From, to: headEdges[i].To}] = headEdges[i]
	}

	keysMap := make(map[edgeKey]struct{}, len(baseMap)+len(headMap))
	for k := range headMap {
		keysMap[k] = struct{}{}
	}
	for k := range baseMap {
		keysMap[k] = struct{}{}
	}

	keys := make([]edgeKey, 0, len(keysMap))
	for k := range keysMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].from != keys[j].from {
			return keys[i].from < keys[j].from
		}
		return keys[i].to < keys[j].to
	})

	out := make([]DiffEdge, 0, len(keys))
	for _, k := range keys {
		bEdge, inBase := baseMap[k]
		hEdge, inHead := headMap[k]
		switch {
		case !inBase && inHead:
			added++
			out = append(out, DiffEdge{Edge: hEdge, Status: StatusAdded})
		case inBase && !inHead:
			removed++
			out = append(out, DiffEdge{Edge: bEdge, Status: StatusRemoved})
		default:
			out = append(out, DiffEdge{Edge: hEdge, Status: StatusUnchanged})
		}
	}
	return out, added, removed
}

func diffFlowsList(
	baseFlows, headFlows []choreo.Flow,
	diffNodes []DiffNode,
	baseToHeadID map[string]string,
) (flows []DiffFlow, touched int, err error) {
	remappedBase := make([]choreo.Flow, len(baseFlows))
	for i := range baseFlows {
		f := baseFlows[i]
		f.AnchorNodeID = remapNodeID(f.AnchorNodeID, baseToHeadID)
		remappedBase[i] = f
	}
	baseByKey := indexFlowsByIdentity(remappedBase)
	headByKey := indexFlowsByIdentity(headFlows)
	flowStats, err := collectFlowStatusCounts(remappedBase, headFlows, diffNodes)
	if err != nil {
		return nil, 0, err
	}
	allKeys := collectSortedFlowKeys(baseByKey, headByKey)

	out := make([]DiffFlow, 0, len(allKeys))
	for _, k := range allKeys {
		df := buildDiffFlowEntry(k, baseByKey, headByKey, flowStats)
		if df.Status != StatusUnchanged {
			touched++
		}
		out = append(out, df)
	}
	return out, touched, nil
}

func indexFlowsByIdentity(flows []choreo.Flow) map[string]choreo.Flow {
	out := make(map[string]choreo.Flow, len(flows))
	for i := range flows {
		out[flowIdentity(&flows[i])] = flows[i]
	}
	return out
}

func indexFlowTraces(side string, flows []choreo.Flow) (map[string]string, error) {
	out := make(map[string]string, len(flows))
	for i := range flows {
		tid := strings.TrimSpace(flows[i].TraceID)
		if tid == "" {
			return nil, fmt.Errorf("choreo/diff: %s flow[%d] (%s/%s) has empty traceId", side, i, flows[i].BC, flows[i].Name)
		}
		if _, dup := out[tid]; dup {
			return nil, fmt.Errorf("choreo/diff: duplicate %s flow traceId %q", side, tid)
		}
		out[tid] = flowIdentity(&flows[i])
	}
	return out, nil
}

func collectFlowStatusCounts(
	baseFlows, headFlows []choreo.Flow,
	diffNodes []DiffNode,
) (map[string][4]int, error) {
	baseTraceToKey, err := indexFlowTraces("base", baseFlows)
	if err != nil {
		return nil, err
	}
	headTraceToKey, err := indexFlowTraces("head", headFlows)
	if err != nil {
		return nil, err
	}

	stats := make(map[string][4]int) // [added, removed, changed, unchanged]
	for i := range diffNodes {
		n := &diffNodes[i]
		tid := strings.TrimSpace(n.TraceID)
		var key string
		var ok bool
		if n.Status == StatusRemoved {
			key, ok = baseTraceToKey[tid]
			if !ok {
				return nil, fmt.Errorf("choreo/diff: removed node %q references unknown base flow traceId %q", n.ID, n.TraceID)
			}
		} else {
			key, ok = headTraceToKey[tid]
			if !ok {
				return nil, fmt.Errorf("choreo/diff: node %q (status=%q) references unknown head flow traceId %q", n.ID, n.Status, n.TraceID)
			}
		}
		st := stats[key]
		switch n.Status {
		case StatusAdded:
			st[0]++
		case StatusRemoved:
			st[1]++
		case StatusChanged:
			st[2]++
		case StatusUnchanged:
			st[3]++
		default:
			return nil, fmt.Errorf("choreo/diff: node %q has unknown diff status %q", n.ID, n.Status)
		}
		stats[key] = st
	}
	return stats, nil
}

func collectSortedFlowKeys(a, b map[string]choreo.Flow) []string {
	merged := make(map[string]struct{}, len(a)+len(b))
	for k := range b {
		merged[k] = struct{}{}
	}
	for k := range a {
		merged[k] = struct{}{}
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func buildDiffFlowEntry(
	k string,
	baseByKey, headByKey map[string]choreo.Flow,
	flowStats map[string][4]int,
) DiffFlow {
	bf, inBase := baseByKey[k]
	hf, inHead := headByKey[k]
	active := hf
	if !inHead {
		active = bf
	}
	counts := flowStats[k]
	status := resolveFlowDiffStatus(inBase, inHead, bf.Outcome, hf.Outcome, counts)

	return DiffFlow{
		TraceID:      active.TraceID,
		AnchorNodeID: active.AnchorNodeID,
		FlowKey:      active.FlowKey,
		Actor:        active.Actor,
		External:     active.External,
		BC:           active.BC,
		Kind:         active.Kind,
		Name:         active.Name,
		Outcome:      active.Outcome,
		Status:       status,
		Added:        counts[0],
		Removed:      counts[1],
		Changed:      counts[2],
		Unchanged:    counts[3],
		Synthesized:  active.Synthesized,
	}
}

func resolveFlowDiffStatus(
	inBase, inHead bool,
	baseOutcome, headOutcome choreo.Outcome,
	counts [4]int,
) Status {
	switch {
	case !inBase && inHead:
		return StatusAdded
	case inBase && !inHead:
		return StatusRemoved
	case counts[0] > 0 || counts[1] > 0 || counts[2] > 0 || baseOutcome != headOutcome:
		return StatusChanged
	default:
		return StatusUnchanged
	}
}

func flowIdentity(f *choreo.Flow) string {
	return f.FlowKey + "|" + f.AnchorNodeID
}

// CheckConfig controls policy validation performed by Check.
type CheckConfig struct {
	DeprecatedContracts    map[string]bool
	FailOnRemovedContracts bool
	FailOnRemovedNodes     bool
}

// Check evaluates policy gates against d and returns a descriptive error on violation.
func Check(d *ChoreographyDiff, cfg CheckConfig) error {
	if d == nil {
		return errors.New("choreo/diff: diff cannot be nil")
	}
	if cfg.FailOnRemovedContracts {
		if removed := findRemovedContracts(d.Nodes, cfg.DeprecatedContracts); len(removed) > 0 {
			return fmt.Errorf("choreo check failed: %d removed contract(s): %s", len(removed), strings.Join(removed, ", "))
		}
	}
	if cfg.FailOnRemovedNodes && d.Summary.RemovedNodes > 0 {
		return fmt.Errorf("choreo check failed: %d node(s) removed", d.Summary.RemovedNodes)
	}
	return nil
}

func findRemovedContracts(nodes []DiffNode, deprecated map[string]bool) []string {
	activeContracts := make(map[string]bool)
	for i := range nodes {
		n := &nodes[i]
		if n.Status != StatusRemoved && isContractNode(&n.Node) {
			activeContracts[contractIdentity(&n.Node)] = true
		}
	}
	var removed []string
	seenRemoved := make(map[string]bool)
	for i := range nodes {
		n := &nodes[i]
		if n.Status != StatusRemoved || !isContractNode(&n.Node) {
			continue
		}
		if cid := strings.TrimSpace(n.Contract); cid != "" && deprecated[cid] {
			continue
		}
		id := contractIdentity(&n.Node)
		if activeContracts[id] || seenRemoved[id] {
			continue
		}
		seenRemoved[id] = true
		removed = append(removed, fmt.Sprintf("%s %s (%s)", n.BC, n.Name, n.Contract))
	}
	sort.Strings(removed)
	return removed
}

// WriteDiffFile writes d as formatted JSON to path.
func WriteDiffFile(path string, d *ChoreographyDiff) error {
	if d == nil {
		return errors.New("choreo/diff: diff cannot be nil")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("choreo/diff: output path cannot be empty")
	}
	clean := filepath.Clean(path)
	// #nosec G703 -- caller-supplied diff artifact output path
	//nolint:gosec // G703: caller-supplied diff artifact output path
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return fmt.Errorf("create diff dir: %w", mkErr)
	}
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal diff: %w", err)
	}
	raw = append(raw, '\n')
	// #nosec G304,G703 -- caller-supplied diff artifact path
	//nolint:gosec // G304,G703: caller-supplied diff artifact path
	return os.WriteFile(clean, raw, 0o600)
}

// ReadDiffFile decodes and validates a ChoreographyDiff JSON file from path.
func ReadDiffFile(path string) (*ChoreographyDiff, error) {
	// #nosec G304 -- caller-supplied diff artifact path
	//nolint:gosec // G304: caller-supplied diff artifact path
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read diff %s: %w", path, err)
	}
	var d ChoreographyDiff
	if unmErr := json.Unmarshal(raw, &d); unmErr != nil {
		return nil, fmt.Errorf("decode diff %s: %w", path, unmErr)
	}
	if valErr := validateDiff(&d); valErr != nil {
		return nil, fmt.Errorf("invalid diff %s: %w", path, valErr)
	}
	return &d, nil
}
