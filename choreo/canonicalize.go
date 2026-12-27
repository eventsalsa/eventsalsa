package choreo

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type compileConfig struct {
	scrubKeys              map[string]bool
	canonicalTimestamp     string
	maxCausalDepth         int
	liveTimestamps         bool
	pruneSupersededRetries bool
}

// CompileOption configures Canonicalize behavior.
type CompileOption func(*compileConfig) error

// WithLiveTimestamps preserves recorded wall-clock timestamps on Snapshot instead of
// normalizing them to DefaultCanonicalTimestamp.
func WithLiveTimestamps() CompileOption {
	return func(cfg *compileConfig) error {
		cfg.liveTimestamps = true
		return nil
	}
}

// WithCanonicalTimestamp overrides DefaultCanonicalTimestamp when normalizing timestamps.
func WithCanonicalTimestamp(ts string) CompileOption {
	return func(cfg *compileConfig) error {
		if strings.TrimSpace(ts) == "" {
			return errors.New("choreo: canonical timestamp cannot be empty")
		}
		cfg.canonicalTimestamp = ts
		return nil
	}
}

// WithMaxCausalDepth overrides DefaultMaxCausalDepth for cycle and recursion defense.
func WithMaxCausalDepth(depth int) CompileOption {
	return func(cfg *compileConfig) error {
		if depth <= 0 {
			return fmt.Errorf("choreo: max causal depth must be positive (got %d)", depth)
		}
		cfg.maxCausalDepth = depth
		return nil
	}
}

// WithScrubKeys strips volatile metadata keys from compiled Snapshot nodes.
func WithScrubKeys(keys ...string) CompileOption {
	return func(cfg *compileConfig) error {
		if len(keys) == 0 {
			return errors.New("choreo: scrub keys cannot be empty")
		}
		for _, k := range keys {
			trimmed := strings.TrimSpace(k)
			if trimmed == "" {
				return errors.New("choreo: scrub key cannot be empty")
			}
			cfg.scrubKeys[trimmed] = true
		}
		return nil
	}
}

// WithPruneSupersededRetries collapses rejected retry attempts and all-rejected retry subtrees
// that are superseded by a succeeded sibling or by another all-rejected sibling with the same
// normalized error and subtree signature. Attempts with any succeeded descendant are never
// pruned. By default, Canonicalize preserves all recorded attempts.
func WithPruneSupersededRetries() CompileOption {
	return func(cfg *compileConfig) error {
		cfg.pruneSupersededRetries = true
		return nil
	}
}

func defaultCompileConfig(opts []CompileOption) (compileConfig, error) {
	cfg := compileConfig{
		scrubKeys: map[string]bool{
			"messageId":    true,
			"message_id":   true,
			"_choreo_flow": true,
		},
		canonicalTimestamp: DefaultCanonicalTimestamp,
		maxCausalDepth:     DefaultMaxCausalDepth,
	}
	for i, opt := range opts {
		if opt == nil {
			return compileConfig{}, fmt.Errorf("choreo: compile option at index %d cannot be nil", i)
		}
		if err := opt(&cfg); err != nil {
			return compileConfig{}, err
		}
	}
	return cfg, nil
}

// Canonicalize transforms unordered, multi-process RawNode execution spans into a deterministic,
// git-diffable Snapshot with stable trace aliases and collision-free canonical IDs.
func Canonicalize(raw []RawNode, opts ...CompileOption) (*Snapshot, error) {
	cfg, err := defaultCompileConfig(opts)
	if err != nil {
		return nil, err
	}

	normalized, err := normalizeRawNodes(raw)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		ts := cfg.canonicalTimestamp
		return &Snapshot{
			Nodes:       []Node{},
			Edges:       []Edge{},
			Flows:       []Flow{},
			Version:     SnapshotVersion,
			GeneratedAt: ts,
		}, nil
	}

	outcomes, err := resolveNodeOutcomes(normalized)
	if err != nil {
		return nil, err
	}

	filtered := normalized
	if cfg.pruneSupersededRetries {
		filtered, err = pruneSupersededRetries(normalized, outcomes, &cfg)
		if err != nil {
			return nil, err
		}
	}
	groups, err := buildTraceForests(filtered, &cfg)
	if err != nil {
		return nil, err
	}

	sort.Slice(groups, func(i, j int) bool {
		return groups[i].sortKey < groups[j].sortKey
	})

	usedIDs := make(map[string]int)
	var nodes []Node
	var edges []Edge
	var flows []Flow

	for idx, g := range groups {
		traceAlias := fmt.Sprintf("trace-%d", idx+1)
		gNodes, gEdges, gFlow, matErr := materializeTraceGroup(g, traceAlias, usedIDs, outcomes, &cfg)
		if matErr != nil {
			return nil, matErr
		}
		nodes = append(nodes, gNodes...)
		edges = append(edges, gEdges...)
		flows = append(flows, gFlow)
	}

	sort.Slice(edges, func(i, j int) bool {
		if edges[i].TraceID != edges[j].TraceID {
			return edges[i].TraceID < edges[j].TraceID
		}
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	generatedAt := cfg.canonicalTimestamp
	if cfg.liveTimestamps && len(nodes) > 0 {
		generatedAt = nodes[len(nodes)-1].Timestamp
	}

	return &Snapshot{
		Nodes:       nodes,
		Edges:       edges,
		Flows:       flows,
		Version:     SnapshotVersion,
		GeneratedAt: generatedAt,
	}, nil
}

func normalizeRawNodes(raw []RawNode) ([]*RawNode, error) {
	byID := make(map[string]*RawNode, len(raw))
	order := make([]string, 0, len(raw))

	for i := range raw {
		if strings.TrimSpace(raw[i].ID) == "" {
			return nil, fmt.Errorf(
				"choreo: raw node at index %d (%s/%s/%s) has empty ID",
				i, raw[i].BC, raw[i].Kind, raw[i].Name,
			)
		}
		cp := cloneRawNode(&raw[i])
		if existing, ok := byID[cp.ID]; ok {
			if err := validateDuplicateRawNodeUpdate(existing, &cp); err != nil {
				return nil, err
			}
			*existing = cp
			continue
		}
		byID[cp.ID] = &cp
		order = append(order, cp.ID)
	}

	out := make([]*RawNode, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

func validateDuplicateRawNodeUpdate(existing, next *RawNode) error {
	if existing.BC != next.BC ||
		existing.Kind != next.Kind ||
		existing.Name != next.Name ||
		existing.TraceID != next.TraceID {
		return fmt.Errorf(
			"choreo: conflicting duplicate node ID %q identity: existing (%s/%s/%s trace=%s) vs new (%s/%s/%s trace=%s)",
			next.ID,
			existing.BC, existing.Kind, existing.Name, existing.TraceID,
			next.BC, next.Kind, next.Name, next.TraceID,
		)
	}
	if existing.Outcome != "" || strings.TrimSpace(existing.Error) != "" {
		return fmt.Errorf(
			"choreo: conflicting duplicate node ID %q: cannot overwrite settled node (outcome=%q error=%q) with (outcome=%q error=%q)",
			next.ID, existing.Outcome, existing.Error, next.Outcome, next.Error,
		)
	}
	return nil
}

func resolveParentID(n *RawNode, byID map[string]*RawNode) (string, error) {
	if n.ParentID == "" {
		return "", nil
	}
	if n.ParentID == n.ID {
		return "", fmt.Errorf("choreo: node %q (%s/%s/%s) references itself as parent", n.ID, n.BC, n.Kind, n.Name)
	}
	if _, ok := byID[n.ParentID]; !ok {
		return "", fmt.Errorf("choreo: node %q (%s/%s/%s) references missing parent %q", n.ID, n.BC, n.Kind, n.Name, n.ParentID)
	}
	return n.ParentID, nil
}

type traceKey struct {
	traceID string
	rootID  string
}

func resolveTraceKey(n *RawNode, parentID string) traceKey {
	if tid := strings.TrimSpace(n.TraceID); tid != "" {
		return traceKey{traceID: tid}
	}
	if parentID == "" {
		return traceKey{rootID: n.ID}
	}
	return traceKey{}
}

type retryGroupKey struct {
	traceKey     traceKey
	parentID     string
	flowKey      string
	actor        string
	bc           string
	kind         NodeKind
	name         string
	contract     string
	external     string
	boundaryRole BoundaryRole
	readModel    string
	operation    string
	delivery     string
}

type retryPruner struct {
	byID       map[string]*RawNode
	parentOf   map[string]string
	childrenOf map[string][]string
	outcomes   map[string]Outcome
	depthMemo  map[string]int
	allRejMemo map[string]bool
	sigMemo    map[string]string
	superseded map[string]bool
	childCount map[string]int
}

type rejectedChildSig struct {
	Segment      string `json:"s"`
	Actor        string `json:"a,omitempty"`
	External     string `json:"x,omitempty"`
	BoundaryRole string `json:"b,omitempty"`
	ReadModel    string `json:"r,omitempty"`
	Operation    string `json:"op,omitempty"`
	Delivery     string `json:"d,omitempty"`
	Outcome      string `json:"o"`
	Error        string `json:"e"`
	Child        string `json:"c,omitempty"`
}

type rejectedNodeSig struct {
	Error    string             `json:"e"`
	Children []rejectedChildSig `json:"c,omitempty"`
}

type retryPartitionKey struct {
	err string
	sig string
}

type retryGroupEntry struct {
	key   retryGroupKey
	group []*RawNode
	depth int
}

func pruneSupersededRetries(nodes []*RawNode, outcomes map[string]Outcome, cfg *compileConfig) ([]*RawNode, error) {
	pruner, err := newRetryPruner(nodes, outcomes, cfg.maxCausalDepth)
	if err != nil {
		return nil, err
	}

	entries := pruner.collectSortedGroups(nodes)
	for i := range entries {
		if entries[i].key.parentID != "" && pruner.superseded[entries[i].key.parentID] {
			continue
		}
		if markErr := pruner.markSupersededInGroup(entries[i].group); markErr != nil {
			return nil, markErr
		}
	}

	if len(pruner.superseded) == 0 {
		return nodes, nil
	}

	out := make([]*RawNode, 0, len(nodes))
	for _, n := range nodes {
		if pruner.superseded[n.ID] {
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

func newRetryPruner(nodes []*RawNode, outcomes map[string]Outcome, maxDepth int) (*retryPruner, error) {
	byID := make(map[string]*RawNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}

	parentOf := make(map[string]string, len(nodes))
	childrenOf := make(map[string][]string, len(nodes))
	childCount := make(map[string]int, len(nodes))
	for _, n := range nodes {
		p, err := resolveParentID(n, byID)
		if err != nil {
			return nil, err
		}
		parentOf[n.ID] = p
		if p != "" {
			childrenOf[p] = append(childrenOf[p], n.ID)
			childCount[p]++
		}
	}

	if err := validateNoCycles(nodes, parentOf, maxDepth); err != nil {
		return nil, err
	}

	return &retryPruner{
		byID:       byID,
		parentOf:   parentOf,
		childrenOf: childrenOf,
		outcomes:   outcomes,
		depthMemo:  make(map[string]int, len(nodes)),
		allRejMemo: make(map[string]bool, len(nodes)),
		sigMemo:    make(map[string]string, len(nodes)),
		superseded: make(map[string]bool),
		childCount: childCount,
	}, nil
}

func (p *retryPruner) collectSortedGroups(nodes []*RawNode) []retryGroupEntry {
	grouped := make(map[retryGroupKey][]*RawNode)
	for _, n := range nodes {
		pid := p.parentOf[n.ID]
		key := retryGroupKey{
			traceKey:     resolveTraceKey(n, pid),
			parentID:     pid,
			flowKey:      n.FlowKey,
			actor:        strings.TrimSpace(n.Actor),
			bc:           n.BC,
			kind:         n.Kind,
			name:         n.Name,
			contract:     n.Contract,
			external:     strings.TrimSpace(n.External),
			boundaryRole: n.BoundaryRole,
			readModel:    n.ReadModel,
			operation:    n.Operation,
			delivery:     n.Delivery,
		}
		grouped[key] = append(grouped[key], n)
	}

	entries := make([]retryGroupEntry, 0, len(grouped))
	for key, group := range grouped {
		if len(group) < 2 {
			continue
		}
		entries = append(entries, retryGroupEntry{
			key:   key,
			depth: p.depthOf(group[0].ID),
			group: group,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].depth != entries[j].depth {
			return entries[i].depth < entries[j].depth
		}
		return entries[i].key.parentID < entries[j].key.parentID
	})
	return entries
}

func (p *retryPruner) depthOf(id string) int {
	if d, ok := p.depthMemo[id]; ok {
		return d
	}
	pid := p.parentOf[id]
	d := 0
	if pid != "" {
		d = p.depthOf(pid) + 1
	}
	p.depthMemo[id] = d
	return d
}

func (p *retryPruner) isAllRejectedSubtree(id string) bool {
	if v, ok := p.allRejMemo[id]; ok {
		return v
	}
	if p.outcomes[id] != OutcomeRejected {
		p.allRejMemo[id] = false
		return false
	}
	for _, cid := range p.childrenOf[id] {
		if !p.isAllRejectedSubtree(cid) {
			p.allRejMemo[id] = false
			return false
		}
	}
	p.allRejMemo[id] = true
	return true
}

func (p *retryPruner) rejectedSubtreeSig(id string) (string, error) {
	if s, ok := p.sigMemo[id]; ok {
		return s, nil
	}
	children := p.childrenOf[id]
	childSigs := make([]rejectedChildSig, 0, len(children))
	for _, cid := range children {
		child := p.byID[cid]
		subSig, err := p.rejectedSubtreeSig(cid)
		if err != nil {
			return "", err
		}
		childSigs = append(childSigs, rejectedChildSig{
			Segment:      nodeSegment(child),
			Actor:        strings.TrimSpace(child.Actor),
			External:     strings.TrimSpace(child.External),
			BoundaryRole: string(child.BoundaryRole),
			ReadModel:    child.ReadModel,
			Operation:    child.Operation,
			Delivery:     child.Delivery,
			Outcome:      string(p.outcomes[cid]),
			Error:        strings.TrimSpace(child.Error),
			Child:        subSig,
		})
	}
	sort.Slice(childSigs, func(i, j int) bool {
		return compareRejectedChildSig(&childSigs[i], &childSigs[j]) < 0
	})
	raw, err := json.Marshal(rejectedNodeSig{
		Error:    strings.TrimSpace(p.byID[id].Error),
		Children: childSigs,
	})
	if err != nil {
		return "", fmt.Errorf("choreo: marshal rejected subtree signature for node %q: %w", id, err)
	}
	sig := string(raw)
	p.sigMemo[id] = sig
	return sig, nil
}

func compareRejectedChildSig(a, b *rejectedChildSig) int {
	for _, pair := range [][2]string{
		{a.Segment, b.Segment},
		{a.Outcome, b.Outcome},
		{a.Error, b.Error},
		{a.BoundaryRole, b.BoundaryRole},
		{a.Actor, b.Actor},
		{a.External, b.External},
		{a.ReadModel, b.ReadModel},
		{a.Operation, b.Operation},
		{a.Delivery, b.Delivery},
		{a.Child, b.Child},
	} {
		if cmp := strings.Compare(pair[0], pair[1]); cmp != 0 {
			return cmp
		}
	}
	return 0
}

func (p *retryPruner) markSubtreeSuperseded(id string) {
	if p.superseded[id] {
		return
	}
	p.superseded[id] = true
	for _, cid := range p.childrenOf[id] {
		p.markSubtreeSuperseded(cid)
	}
}

func (p *retryPruner) markSupersededInGroup(group []*RawNode) error {
	if hasSucceededAttempt(group, p.outcomes) {
		for _, candidate := range group {
			if p.isAllRejectedSubtree(candidate.ID) {
				p.markSubtreeSuperseded(candidate.ID)
			}
		}
		return nil
	}

	// All attempts rejected: collapse duplicate all-rejected subtrees sharing normalized error
	// and structural signature while keeping distinct errors, distinct shapes, and any failed
	// attempt with a succeeded descendant.
	partialErrs := make(map[string]bool)
	byPart := make(map[retryPartitionKey][]*RawNode, len(group))
	for _, n := range group {
		errKey := strings.TrimSpace(n.Error)
		if !p.isAllRejectedSubtree(n.ID) {
			partialErrs[errKey] = true
			continue
		}
		sig, err := p.rejectedSubtreeSig(n.ID)
		if err != nil {
			return err
		}
		pk := retryPartitionKey{err: errKey, sig: sig}
		byPart[pk] = append(byPart[pk], n)
	}
	for _, n := range group {
		if p.childCount[n.ID] == 0 && partialErrs[strings.TrimSpace(n.Error)] {
			p.superseded[n.ID] = true
		}
	}
	for _, part := range byPart {
		if len(part) < 2 {
			continue
		}
		winner := pickRetryWinner(part, p.childCount)
		if winner == nil {
			continue
		}
		for _, candidate := range part {
			if candidate.ID != winner.ID {
				p.markSubtreeSuperseded(candidate.ID)
			}
		}
	}
	return nil
}

func hasSucceededAttempt(group []*RawNode, outcomes map[string]Outcome) bool {
	for _, n := range group {
		if outcomes[n.ID] != OutcomeRejected {
			return true
		}
	}
	return false
}

// pickRetryWinner selects one rejected attempt deterministically independent of input order.
func pickRetryWinner(group []*RawNode, childCount map[string]int) *RawNode {
	if len(group) == 0 {
		return nil
	}
	best := group[0]
	for _, n := range group[1:] {
		if compareRejectedRetry(n, best, childCount) < 0 {
			best = n
		}
	}
	return best
}

func compareRejectedRetry(a, b *RawNode, childCount map[string]int) int {
	if ca, cb := childCount[a.ID], childCount[b.ID]; ca != cb {
		if ca > cb {
			return -1
		}
		return 1
	}
	ea, eb := strings.TrimSpace(a.Error), strings.TrimSpace(b.Error)
	if (ea != "") != (eb != "") {
		if ea != "" {
			return -1
		}
		return 1
	}
	if ea != eb {
		return strings.Compare(ea, eb)
	}
	if cmp := compareRetryTimestampDesc(a.Timestamp, b.Timestamp); cmp != 0 {
		return cmp
	}
	if a.Error != b.Error {
		return strings.Compare(a.Error, b.Error)
	}
	return strings.Compare(a.ID, b.ID)
}

func compareRetryTimestampDesc(a, b string) int {
	ta, okA := parseRetryTimestamp(a)
	tb, okB := parseRetryTimestamp(b)
	if okA != okB {
		if okA {
			return -1
		}
		return 1
	}
	if okA {
		return tb.Compare(ta)
	}
	sa, sb := strings.TrimSpace(a), strings.TrimSpace(b)
	return strings.Compare(sb, sa)
}

func parseRetryTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

type forestNode struct {
	raw      *RawNode
	sig      string
	children []*forestNode
}

type traceGroup struct {
	sortKey string
	roots   []*forestNode
}

func buildTraceForests(nodes []*RawNode, cfg *compileConfig) ([]traceGroup, error) {
	byID := make(map[string]*RawNode, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}

	fNodes := make(map[string]*forestNode, len(nodes))
	for _, n := range nodes {
		fNodes[n.ID] = &forestNode{raw: n}
	}

	parentIDs := make(map[string]string, len(nodes))
	var rootList []*forestNode
	for _, n := range nodes {
		fn := fNodes[n.ID]
		pid, err := resolveParentID(n, byID)
		if err != nil {
			return nil, err
		}
		parentIDs[n.ID] = pid
		if pid == "" {
			rootList = append(rootList, fn)
			continue
		}
		parentFn := fNodes[pid]
		parentFn.children = append(parentFn.children, fn)
	}

	if err := validateNoCycles(nodes, parentIDs, cfg.maxCausalDepth); err != nil {
		return nil, err
	}

	for _, r := range rootList {
		if err := sortForestSubtree(r, cfg); err != nil {
			return nil, err
		}
	}

	if len(rootList) == 0 && len(nodes) > 0 {
		return nil, fmt.Errorf("choreo: cycle detected across %d raw spans", len(nodes))
	}

	grouped := make(map[traceKey][]*forestNode)
	var traceOrder []traceKey
	for _, r := range rootList {
		tk := resolveTraceKey(r.raw, "")
		if _, exists := grouped[tk]; !exists {
			traceOrder = append(traceOrder, tk)
		}
		grouped[tk] = append(grouped[tk], r)
	}

	groups := make([]traceGroup, 0, len(grouped))
	for _, tk := range traceOrder {
		roots := grouped[tk]
		sort.Slice(roots, func(i, j int) bool {
			return roots[i].sig < roots[j].sig
		})
		var sigParts []string
		for _, r := range roots {
			sigParts = append(sigParts, r.sig)
		}
		groups = append(groups, traceGroup{
			sortKey: strings.Join(sigParts, "|"),
			roots:   roots,
		})
	}
	return groups, nil
}

func validateNoCycles(nodes []*RawNode, parentIDs map[string]string, maxDepth int) error {
	for _, n := range nodes {
		seen := make(map[string]bool)
		curr := n.ID
		depth := 0
		for curr != "" {
			if seen[curr] {
				return fmt.Errorf("choreo: causal cycle detected at node %q", curr)
			}
			if depth > maxDepth {
				return fmt.Errorf("choreo: causal depth exceeds %d at node %q", maxDepth, n.ID)
			}
			seen[curr] = true
			curr = parentIDs[curr]
			depth++
		}
	}
	return nil
}

func sortForestSubtree(fn *forestNode, cfg *compileConfig) error {
	for _, child := range fn.children {
		if err := sortForestSubtree(child, cfg); err != nil {
			return err
		}
	}
	sort.Slice(fn.children, func(i, j int) bool {
		return fn.children[i].sig < fn.children[j].sig
	})

	var sb strings.Builder
	sb.WriteString(nodeSegment(fn.raw))
	sb.WriteByte('|')
	sb.WriteString(strings.TrimSpace(fn.raw.Actor))
	sb.WriteByte('|')
	sb.WriteString(strings.TrimSpace(fn.raw.External))
	sb.WriteByte('|')
	sb.WriteString(string(fn.raw.Outcome))
	sb.WriteByte('|')
	sb.WriteString(strings.TrimSpace(fn.raw.Error))
	sb.WriteByte('|')
	sb.WriteString(fn.raw.Mapping)
	sb.WriteByte('|')
	sb.WriteString(string(fn.raw.BoundaryRole))
	sb.WriteByte('|')
	sb.WriteString(fn.raw.ReadModel)
	sb.WriteByte('|')
	sb.WriteString(fn.raw.Operation)
	sb.WriteByte('|')
	sb.WriteString(fn.raw.Delivery)
	if len(fn.children) > 0 {
		sb.WriteByte('(')
		for idx, child := range fn.children {
			if idx > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(child.sig)
		}
		sb.WriteByte(')')
	}
	if meta := signatureMetadata(fn.raw.Metadata, cfg.scrubKeys); len(meta) > 0 {
		rawMeta, err := json.Marshal(meta)
		if err != nil {
			return fmt.Errorf("choreo: marshal signature metadata for node %q: %w", fn.raw.ID, err)
		}
		sb.WriteByte('|')
		sb.Write(rawMeta)
	}
	fn.sig = sb.String()
	return nil
}

type walkedNode struct {
	children []walkedNode
	node     Node
}

func materializeTraceGroup(
	g traceGroup,
	traceAlias string,
	usedIDs map[string]int,
	outcomes map[string]Outcome,
	cfg *compileConfig,
) ([]Node, []Edge, Flow, error) {
	walkedRoots := make([]walkedNode, 0, len(g.roots))
	var nodes []Node
	var edges []Edge

	for _, r := range g.roots {
		w, err := walkForestNode(r, "", "", traceAlias, false, usedIDs, outcomes, cfg)
		if err != nil {
			return nil, nil, Flow{}, err
		}
		walkedRoots = append(walkedRoots, w)
		collectWalked(&w, &nodes, &edges)
	}

	flow := buildFlowSummary(walkedRoots, traceAlias, len(nodes))
	return nodes, edges, flow, nil
}

func walkForestNode(
	fn *forestNode,
	actualParentID string,
	keyBaseParent string,
	traceAlias string,
	hasDomainAncestor bool,
	usedIDs map[string]int,
	outcomes map[string]Outcome,
	cfg *compileConfig,
) (walkedNode, error) {
	raw := fn.raw
	isEntryCmd := !hasDomainAncestor && raw.Kind == KindCommand

	// Ingress Boundary Invariance: entry commands anchored directly or via an inbound
	// boundary keep canonical IDs rooted cleanly while retaining visual parentId links.
	effectiveBase := keyBaseParent
	if isEntryCmd {
		effectiveBase = ""
	}

	finalID := allocateCanonicalID(raw, effectiveBase, usedIDs)
	node, err := materializeNode(raw, finalID, actualParentID, traceAlias, outcomes[raw.ID], cfg)
	if err != nil {
		return walkedNode{}, err
	}

	nextHasDomain := hasDomainAncestor || isDomainStepKind(raw.Kind)

	children := make([]walkedNode, 0, len(fn.children))
	for _, child := range fn.children {
		walkedChild, childErr := walkForestNode(
			child,
			finalID,
			finalID,
			traceAlias,
			nextHasDomain,
			usedIDs,
			outcomes,
			cfg,
		)
		if childErr != nil {
			return walkedNode{}, childErr
		}
		children = append(children, walkedChild)
	}

	return walkedNode{node: node, children: children}, nil
}

func allocateCanonicalID(raw *RawNode, effectiveBase string, usedIDs map[string]int) string {
	baseSeg := nodeSegment(raw)
	candidate := baseSeg
	if effectiveBase != "" {
		candidate = effectiveBase + "/" + baseSeg
	}
	usedIDs[candidate]++
	if count := usedIDs[candidate]; count > 1 {
		return fmt.Sprintf("%s#%d", candidate, count)
	}
	return candidate
}

func materializeNode(
	raw *RawNode,
	id string,
	parentID string,
	traceAlias string,
	outcome Outcome,
	cfg *compileConfig,
) (Node, error) {
	ts, err := resolveCanonicalTimestamp(raw.Timestamp, cfg)
	if err != nil {
		return Node{}, fmt.Errorf("choreo: node %q (%s/%s/%s): %w", raw.ID, raw.BC, raw.Kind, raw.Name, err)
	}
	return Node{
		Metadata:     scrubMetadata(raw.Metadata, cfg.scrubKeys),
		ID:           id,
		ParentID:     parentID,
		TraceID:      traceAlias,
		FlowKey:      raw.FlowKey,
		Actor:        strings.TrimSpace(raw.Actor),
		External:     strings.TrimSpace(raw.External),
		BC:           raw.BC,
		Kind:         raw.Kind,
		Name:         raw.Name,
		Timestamp:    ts,
		Contract:     raw.Contract,
		Mapping:      raw.Mapping,
		BoundaryRole: raw.BoundaryRole,
		ReadModel:    raw.ReadModel,
		Operation:    raw.Operation,
		Delivery:     raw.Delivery,
		Outcome:      outcome,
		Error:        raw.Error,
		Actors:       NormalizeActors(raw.Actors...),
		Externals:    NormalizeExternals(raw.Externals...),
		Synthesized:  raw.Synthesized,
	}, nil
}

func resolveCanonicalTimestamp(rawTS string, cfg *compileConfig) (string, error) {
	if cfg.liveTimestamps {
		if strings.TrimSpace(rawTS) == "" {
			return "", errors.New("timestamp cannot be empty when WithLiveTimestamps is enabled")
		}
		return rawTS, nil
	}
	return cfg.canonicalTimestamp, nil
}

func resolveNodeOutcomes(nodes []*RawNode) (map[string]Outcome, error) {
	outcomes := make(map[string]Outcome, len(nodes))
	for _, n := range nodes {
		outcome, err := resolveNodeOutcome(n)
		if err != nil {
			return nil, err
		}
		outcomes[n.ID] = outcome
	}
	return outcomes, nil
}

func resolveNodeOutcome(raw *RawNode) (Outcome, error) {
	switch raw.Outcome {
	case OutcomeSucceeded, OutcomeRejected:
		return raw.Outcome, nil
	case "":
		if strings.TrimSpace(raw.Error) != "" {
			return OutcomeRejected, nil
		}
		return "", fmt.Errorf("choreo: unsettled node %q (%s/%s/%s) has empty outcome and error", raw.ID, raw.BC, raw.Kind, raw.Name)
	default:
		return "", fmt.Errorf("choreo: node %q (%s/%s/%s) has unknown outcome %q", raw.ID, raw.BC, raw.Kind, raw.Name, raw.Outcome)
	}
}

func isDomainStepKind(kind NodeKind) bool {
	return kind == KindCommand || kind == KindEvent || kind == KindPolicy
}

func collectWalked(w *walkedNode, nodes *[]Node, edges *[]Edge) {
	*nodes = append(*nodes, w.node)
	if w.node.ParentID != "" {
		*edges = append(*edges, Edge{
			From:    w.node.ParentID,
			To:      w.node.ID,
			TraceID: w.node.TraceID,
		})
	}
	for i := range w.children {
		collectWalked(&w.children[i], nodes, edges)
	}
}

func buildFlowSummary(roots []walkedNode, traceAlias string, nodeCount int) Flow {
	anchorPath := chooseFlowAnchorRoot(roots)
	var anchorRoot *walkedNode
	anchor := &Node{}
	if len(anchorPath) > 0 {
		anchorRoot = anchorPath[0]
		anchor = &anchorPath[len(anchorPath)-1].node
	}
	flowKey := ""
	for i := len(anchorPath) - 1; i >= 0; i-- {
		if anchorPath[i].node.FlowKey != "" {
			flowKey = anchorPath[i].node.FlowKey
			break
		}
	}

	outcome := anchor.Outcome
	errMsg := anchor.Error
	if outcome != OutcomeRejected {
		if rejNode := findPreDomainRejection(anchorRoot); rejNode != nil {
			outcome = OutcomeRejected
			errMsg = rejNode.Error
		}
	}

	return Flow{
		TraceID:      traceAlias,
		AnchorNodeID: anchor.ID,
		FlowKey:      flowKey,
		Actor:        anchor.Actor,
		External:     anchor.External,
		BC:           anchor.BC,
		Kind:         anchor.Kind,
		Name:         anchor.Name,
		Outcome:      outcome,
		Error:        errMsg,
		NodeCount:    nodeCount,
		Synthesized:  anchor.Synthesized || anySynthesized(roots),
	}
}

func anySynthesized(roots []walkedNode) bool {
	for i := range roots {
		if hasSynthesizedNode(&roots[i]) {
			return true
		}
	}
	return false
}

func hasSynthesizedNode(w *walkedNode) bool {
	if w == nil {
		return false
	}
	if w.node.Synthesized {
		return true
	}
	for i := range w.children {
		if hasSynthesizedNode(&w.children[i]) {
			return true
		}
	}
	return false
}

func chooseFlowAnchorRoot(roots []walkedNode) []*walkedNode {
	if len(roots) == 0 {
		return nil
	}

	type queueEntry struct {
		path []*walkedNode
	}

	queue := make([]queueEntry, 0, len(roots))
	for i := range roots {
		if roots[i].node.Kind == KindCommand {
			return []*walkedNode{&roots[i]}
		}
		if roots[i].node.Kind == KindBoundary || roots[i].node.Kind == KindExternal {
			queue = append(queue, queueEntry{path: []*walkedNode{&roots[i]}})
		}
	}

	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		curr := item.path[len(item.path)-1]
		for i := range curr.children {
			child := &curr.children[i]
			if child.node.Kind == KindCommand || child.node.Kind == KindBoundary || child.node.Kind == KindExternal {
				next := make([]*walkedNode, len(item.path)+1)
				copy(next, item.path)
				next[len(item.path)] = child
				if child.node.Kind == KindCommand {
					return next
				}
				queue = append(queue, queueEntry{path: next})
			}
		}
	}

	return []*walkedNode{&roots[0]}
}

func findPreDomainRejection(root *walkedNode) *Node {
	if root == nil {
		return nil
	}
	queue := []*walkedNode{root}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.node.Outcome == OutcomeRejected &&
			(curr.node.Kind == KindBoundary || curr.node.Kind == KindExternal || curr.node.Kind == KindCommand) {
			return &curr.node
		}
		if curr.node.Kind == KindBoundary || curr.node.Kind == KindExternal {
			for i := range curr.children {
				queue = append(queue, &curr.children[i])
			}
		}
	}
	return nil
}

func nodeSegment(n *RawNode) string {
	boundaryTarget := n.Contract
	if boundaryTarget == "" && n.External != "" {
		boundaryTarget = "ext:" + n.External
	}
	return strings.Join([]string{
		escapeSegmentField(n.BC),
		escapeSegmentField(string(n.Kind)),
		escapeSegmentField(n.Name),
		escapeSegmentField(n.FlowKey),
		escapeSegmentField(boundaryTarget),
	}, ":")
}

func escapeSegmentField(s string) string {
	if s == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '%', '/', ':', '#', ' ':
			fmt.Fprintf(&sb, "%%%02X", c)
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func signatureMetadata(in map[string]any, scrubKeys map[string]bool) map[string]any {
	if len(in) == 0 {
		return nil
	}
	var out map[string]any
	for k, v := range in {
		if scrubKeys[k] || IsVolatileMetadataKey(k) {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(in))
		}
		out[k] = v
	}
	return out
}

func scrubMetadata(in map[string]any, scrubKeys map[string]bool) map[string]any {
	if len(in) == 0 {
		return nil
	}
	var out map[string]any
	for k, v := range in {
		if scrubKeys[k] {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(in))
		}
		out[k] = v
	}
	return out
}
