package diff

import (
	"errors"
	"fmt"
	"strings"

	"eventsalsa.dev/choreo"
)

func validateDiff(d *ChoreographyDiff) error {
	if d == nil {
		return errors.New("diff cannot be nil")
	}
	if strings.TrimSpace(d.Version) != choreo.SnapshotVersion {
		return fmt.Errorf("unsupported version %q (want %q)", d.Version, choreo.SnapshotVersion)
	}
	if d.Nodes == nil {
		return errors.New("nodes cannot be nil")
	}
	if d.Edges == nil {
		return errors.New("edges cannot be nil")
	}
	if d.Flows == nil {
		return errors.New("flows cannot be nil")
	}
	if err := validateDiffNodes(d.Nodes); err != nil {
		return err
	}
	if err := validateDiffEdges(d.Edges); err != nil {
		return err
	}
	if err := validateDiffFlows(d.Flows); err != nil {
		return err
	}
	return validateDiffSummary(d)
}

func validateDiffNodes(nodes []DiffNode) error {
	seenIDs := make(map[string]struct{}, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		id := strings.TrimSpace(n.ID)
		if id == "" {
			return fmt.Errorf("nodes[%d]: id cannot be empty", i)
		}
		if _, dup := seenIDs[id]; dup {
			return fmt.Errorf("nodes[%d]: duplicate id %q", i, id)
		}
		seenIDs[id] = struct{}{}
		if err := validateDiffNodeFields(i, id, n); err != nil {
			return err
		}
	}
	return nil
}

func validateDiffNodeFields(i int, id string, n *DiffNode) error {
	if strings.TrimSpace(n.TraceID) == "" {
		return fmt.Errorf("nodes[%d] (%q): traceId cannot be empty", i, id)
	}
	if strings.TrimSpace(n.Name) == "" {
		return fmt.Errorf("nodes[%d] (%q): name cannot be empty", i, id)
	}
	if !isValidNodeKind(n.Kind) {
		return fmt.Errorf("nodes[%d] (%q): invalid kind %q", i, id, n.Kind)
	}
	if !isValidOutcome(n.Outcome) {
		return fmt.Errorf("nodes[%d] (%q): invalid outcome %q", i, id, n.Outcome)
	}
	if !isValidDiffStatus(n.Status) {
		return fmt.Errorf("nodes[%d] (%q): invalid status %q", i, id, n.Status)
	}
	return validateChangedFields(i, id, n.Status, n.ChangedFields)
}

func validateChangedFields(i int, id string, status Status, changes []FieldChange) error {
	if status == StatusChanged && len(changes) == 0 {
		return fmt.Errorf("nodes[%d] (%q): changed status requires non-empty changedFields", i, id)
	}
	if status != StatusChanged && len(changes) > 0 {
		return fmt.Errorf("nodes[%d] (%q): status %q must not carry changedFields", i, id, status)
	}
	for j, ch := range changes {
		if strings.TrimSpace(ch.Field) == "" {
			return fmt.Errorf("nodes[%d] (%q): changedFields[%d].field cannot be empty", i, id, j)
		}
	}
	return nil
}

func validateDiffEdges(edges []DiffEdge) error {
	for i := range edges {
		e := &edges[i]
		if strings.TrimSpace(e.From) == "" {
			return fmt.Errorf("edges[%d]: from cannot be empty", i)
		}
		if strings.TrimSpace(e.To) == "" {
			return fmt.Errorf("edges[%d]: to cannot be empty", i)
		}
		if strings.TrimSpace(e.TraceID) == "" {
			return fmt.Errorf("edges[%d]: traceId cannot be empty", i)
		}
		if !isValidDiffStatus(e.Status) {
			return fmt.Errorf("edges[%d]: invalid status %q", i, e.Status)
		}
	}
	return nil
}

func validateDiffFlows(flows []DiffFlow) error {
	for i := range flows {
		f := &flows[i]
		if err := validateSingleDiffFlow(i, f); err != nil {
			return err
		}
	}
	return nil
}

func validateSingleDiffFlow(i int, f *DiffFlow) error {
	if strings.TrimSpace(f.TraceID) == "" {
		return fmt.Errorf("flows[%d]: traceId cannot be empty", i)
	}
	if strings.TrimSpace(f.AnchorNodeID) == "" {
		return fmt.Errorf("flows[%d]: anchorNodeId cannot be empty", i)
	}
	if strings.TrimSpace(f.Name) == "" {
		return fmt.Errorf("flows[%d]: name cannot be empty", i)
	}
	if !isValidNodeKind(f.Kind) {
		return fmt.Errorf("flows[%d]: invalid kind %q", i, f.Kind)
	}
	if !isValidOutcome(f.Outcome) {
		return fmt.Errorf("flows[%d]: invalid outcome %q", i, f.Outcome)
	}
	if !isValidDiffStatus(f.Status) {
		return fmt.Errorf("flows[%d]: invalid status %q", i, f.Status)
	}
	if f.Added < 0 || f.Removed < 0 || f.Changed < 0 || f.Unchanged < 0 {
		return fmt.Errorf("flows[%d]: counts must be non-negative (added=%d removed=%d changed=%d unchanged=%d)", i, f.Added, f.Removed, f.Changed, f.Unchanged)
	}
	return nil
}

func validateDiffSummary(d *ChoreographyDiff) error {
	if err := validateSummaryNonNegative(d.Summary); err != nil {
		return err
	}
	want := computeSummary(d.Nodes, d.Edges, d.Flows)
	if d.Summary != want {
		return fmt.Errorf("summary mismatch: got %+v, want %+v", d.Summary, want)
	}
	return nil
}

func validateSummaryNonNegative(s Summary) error {
	fields := []struct {
		name string
		val  int
	}{
		{"addedNodes", s.AddedNodes},
		{"removedNodes", s.RemovedNodes},
		{"changedNodes", s.ChangedNodes},
		{"unchangedNodes", s.UnchangedNodes},
		{"addedEdges", s.AddedEdges},
		{"removedEdges", s.RemovedEdges},
		{"changedContracts", s.ChangedContracts},
		{"removedContracts", s.RemovedContracts},
		{"touchedFlows", s.TouchedFlows},
	}
	for _, f := range fields {
		if f.val < 0 {
			return fmt.Errorf("summary.%s cannot be negative (got %d)", f.name, f.val)
		}
	}
	return nil
}

func computeSummary(nodes []DiffNode, edges []DiffEdge, flows []DiffFlow) Summary {
	var sum Summary
	for i := range nodes {
		switch nodes[i].Status {
		case StatusAdded:
			sum.AddedNodes++
		case StatusRemoved:
			sum.RemovedNodes++
		case StatusChanged:
			sum.ChangedNodes++
		case StatusUnchanged:
			sum.UnchangedNodes++
		}
	}
	for i := range edges {
		switch edges[i].Status {
		case StatusAdded:
			sum.AddedEdges++
		case StatusRemoved:
			sum.RemovedEdges++
		case StatusChanged, StatusUnchanged:
		}
	}
	for i := range flows {
		if flows[i].Status != StatusUnchanged {
			sum.TouchedFlows++
		}
	}
	sum.ChangedContracts, sum.RemovedContracts = recomputeContractCounts(nodes)
	return sum
}

func recomputeContractCounts(nodes []DiffNode) (changedContracts, removedContracts int) {
	baseContracts, headContracts := collectDiffContractSets(nodes)
	seenChanged := make(map[string]bool)
	seenRemoved := make(map[string]bool)
	for i := range nodes {
		n := &nodes[i]
		switch n.Status {
		case StatusAdded:
			if isContractNode(&n.Node) && !baseContracts[contractIdentity(&n.Node)] {
				markOnce(seenChanged, uniqueContractKey(&n.Node), &changedContracts)
			}
		case StatusRemoved:
			if isContractNode(&n.Node) && !headContracts[contractIdentity(&n.Node)] {
				cid := uniqueContractKey(&n.Node)
				markOnce(seenRemoved, cid, &removedContracts)
				markOnce(seenChanged, cid, &changedContracts)
			}
		case StatusChanged:
			if hasContractFieldChange(n.ChangedFields) {
				markOnce(seenChanged, uniqueContractKey(&n.Node), &changedContracts)
			}
		case StatusUnchanged:
		}
	}
	return changedContracts, removedContracts
}

func collectDiffContractSets(nodes []DiffNode) (baseContracts, headContracts map[string]bool) {
	baseContracts = make(map[string]bool)
	headContracts = make(map[string]bool)
	for i := range nodes {
		n := &nodes[i]
		switch n.Status {
		case StatusAdded:
			if isContractNode(&n.Node) {
				headContracts[contractIdentity(&n.Node)] = true
			}
		case StatusRemoved:
			if isContractNode(&n.Node) {
				baseContracts[contractIdentity(&n.Node)] = true
			}
		case StatusUnchanged:
			if isContractNode(&n.Node) {
				id := contractIdentity(&n.Node)
				baseContracts[id] = true
				headContracts[id] = true
			}
		case StatusChanged:
			if isContractNode(&n.Node) {
				headContracts[contractIdentity(&n.Node)] = true
			}
			before := reconstructBaseNode(&n.Node, n.ChangedFields)
			if isContractNode(&before) {
				baseContracts[contractIdentity(&before)] = true
			}
		}
	}
	return baseContracts, headContracts
}

func reconstructBaseNode(head *choreo.Node, changes []FieldChange) choreo.Node {
	before := *head
	for _, c := range changes {
		switch c.Field {
		case "bc":
			before.BC = c.Before
		case "kind":
			before.Kind = choreo.NodeKind(c.Before)
		case "boundaryRole":
			before.BoundaryRole = choreo.BoundaryRole(c.Before)
		case "contract":
			before.Contract = c.Before
		}
	}
	return before
}

func isValidDiffStatus(status Status) bool {
	switch status {
	case StatusAdded, StatusRemoved, StatusChanged, StatusUnchanged:
		return true
	default:
		return false
	}
}

func isValidNodeKind(kind choreo.NodeKind) bool {
	switch kind {
	case choreo.KindCommand, choreo.KindEvent, choreo.KindPolicy, choreo.KindProjection, choreo.KindExternal, choreo.KindBoundary:
		return true
	default:
		return false
	}
}

func isValidOutcome(outcome choreo.Outcome) bool {
	return outcome == choreo.OutcomeSucceeded || outcome == choreo.OutcomeRejected
}
