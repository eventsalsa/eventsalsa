package choreo_test

import (
	"testing"

	"eventsalsa.dev/choreo"
)

func TestCanonicalize_DeterministicRejectedProbeOrder(t *testing.T) {
	t.Parallel()

	probeA := choreo.RawNode{
		ID:      "a",
		TraceID: "t1",
		FlowKey: "rejects",
		BC:      "ordering",
		Kind:    choreo.KindCommand,
		Name:    "PlaceOrder",
		Outcome: choreo.OutcomeRejected,
		Error:   "alpha rejected",
	}
	probeB := choreo.RawNode{
		ID:      "b",
		TraceID: "t2",
		FlowKey: "rejects",
		BC:      "ordering",
		Kind:    choreo.KindCommand,
		Name:    "PlaceOrder",
		Outcome: choreo.OutcomeRejected,
		Error:   "zeta rejected",
	}

	s1, err := choreo.Canonicalize([]choreo.RawNode{probeA, probeB})
	if err != nil {
		t.Fatalf("Canonicalize s1: %v", err)
	}
	s2, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeA})
	if err != nil {
		t.Fatalf("Canonicalize s2: %v", err)
	}
	if len(s1.Nodes) != 2 || len(s2.Nodes) != 2 {
		t.Fatalf("expected 2 rejected nodes in each snapshot, got %d / %d", len(s1.Nodes), len(s2.Nodes))
	}
	if s1.Nodes[0].Error != "alpha rejected" || s1.Nodes[1].Error != "zeta rejected" {
		t.Fatalf("expected sorted errors [alpha rejected, zeta rejected], got [%q, %q]", s1.Nodes[0].Error, s1.Nodes[1].Error)
	}
	if s1.Nodes[0].ID == s1.Nodes[1].ID {
		t.Fatalf("expected distinct canonical IDs for sibling rejected probes, both got %q", s1.Nodes[0].ID)
	}
	for i := range s1.Nodes {
		if s1.Nodes[i].ID != s2.Nodes[i].ID || s1.Nodes[i].Error != s2.Nodes[i].Error {
			t.Fatalf("nondeterministic rejected probe ordering at %d: %+v vs %+v", i, s1.Nodes[i], s2.Nodes[i])
		}
	}

	// Whitespace-padded error text sorts identically to trimmed text.
	probeAPadded := probeA
	probeAPadded.Error = "  alpha rejected  "
	sTrimmed, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeAPadded})
	if err != nil {
		t.Fatalf("Canonicalize sTrimmed: %v", err)
	}
	if len(sTrimmed.Nodes) != 2 || sTrimmed.Nodes[0].ID != s1.Nodes[0].ID || sTrimmed.Nodes[1].ID != s1.Nodes[1].ID {
		t.Fatalf("trimmed error sorting diverged: %+v vs %+v", sTrimmed.Nodes, s1.Nodes)
	}

	// Adding a third middle error inserts deterministically in sorted position.
	probeM := probeA
	probeM.ID = "m"
	probeM.TraceID = "t3"
	probeM.Error = "beta rejected"
	sThree, err := choreo.Canonicalize([]choreo.RawNode{probeB, probeM, probeA})
	if err != nil {
		t.Fatalf("Canonicalize sThree: %v", err)
	}
	wantThree := []string{"alpha rejected", "beta rejected", "zeta rejected"}
	if len(sThree.Nodes) != len(wantThree) {
		t.Fatalf("expected 3 rejected probes, got %d", len(sThree.Nodes))
	}
	for i, want := range wantThree {
		if sThree.Nodes[i].Error != want {
			t.Fatalf("three-probe order[%d] = %q, want %q", i, sThree.Nodes[i].Error, want)
		}
	}

	// Duplicate and empty errors survive deterministically without colliding.
	empty1 := probeA
	empty1.ID = "e1"
	empty1.TraceID = "te1"
	empty1.Error = ""
	dupA := probeA
	dupA.ID = "a2"
	dupA.TraceID = "ta2"
	sDup, err := choreo.Canonicalize([]choreo.RawNode{dupA, empty1, probeA})
	if err != nil {
		t.Fatalf("Canonicalize sDup: %v", err)
	}
	sDupRev, err := choreo.Canonicalize([]choreo.RawNode{empty1, probeA, dupA})
	if err != nil {
		t.Fatalf("Canonicalize sDupRev: %v", err)
	}
	if len(sDup.Nodes) != 3 || len(sDupRev.Nodes) != 3 {
		t.Fatalf("expected 3 nodes (empty + duplicate errors), got %d / %d", len(sDup.Nodes), len(sDupRev.Nodes))
	}
	// '|' (ASCII 124) sorts after lowercase letters, so non-empty errors precede empty ones deterministically.
	if sDup.Nodes[0].Error != "alpha rejected" || sDup.Nodes[1].Error != "alpha rejected" || sDup.Nodes[2].Error != "" {
		t.Fatalf("unexpected dup/empty order: %+v", sDup.Nodes)
	}
	for i := range sDup.Nodes {
		if sDup.Nodes[i].ID != sDupRev.Nodes[i].ID || sDup.Nodes[i].Error != sDupRev.Nodes[i].Error {
			t.Fatalf("dup/empty ordering differed under input reversal at %d: %+v vs %+v", i, sDup.Nodes[i], sDupRev.Nodes[i])
		}
	}
	if sDup.Nodes[0].ID == sDup.Nodes[1].ID || sDup.Nodes[1].ID == sDup.Nodes[2].ID {
		t.Fatalf("duplicate/empty rejected probes collided on ID: %+v", sDup.Nodes)
	}
}

func TestCanonicalize_IgnoresVolatileMetadataInRootSort(t *testing.T) {
	t.Parallel()

	makeRoots := func(cmdIDWithChild, cmdIDNoop string, reverse bool) []choreo.RawNode {
		succeeded := make([]choreo.RawNode, 0, 3)
		succeeded = append(succeeded,
			choreo.RawNode{
				ID:       "c-succ",
				TraceID:  "t-succ",
				FlowKey:  "duplicate-return-noop",
				Actor:    "Clerk",
				BC:       "loans",
				Kind:     choreo.KindCommand,
				Name:     "ReturnCopy",
				Outcome:  choreo.OutcomeSucceeded,
				Metadata: map[string]any{"commandId": cmdIDWithChild, "tier": "standard"},
			},
			choreo.RawNode{
				ID:       "e-succ",
				ParentID: "c-succ",
				TraceID:  "t-succ",
				FlowKey:  "duplicate-return-noop",
				BC:       "loans",
				Kind:     choreo.KindEvent,
				Name:     "CopyReturned",
				Outcome:  choreo.OutcomeSucceeded,
				Metadata: map[string]any{"eventId": "ev-" + cmdIDWithChild},
			},
		)
		noop := choreo.RawNode{
			ID:       "c-noop",
			TraceID:  "t-noop",
			FlowKey:  "duplicate-return-noop",
			Actor:    "Clerk",
			BC:       "loans",
			Kind:     choreo.KindCommand,
			Name:     "ReturnCopy",
			Outcome:  choreo.OutcomeSucceeded,
			Metadata: map[string]any{"commandId": cmdIDNoop, "tier": "standard"},
		}
		if reverse {
			return append([]choreo.RawNode{noop}, succeeded...)
		}
		return append(succeeded, noop)
	}

	s1, err := choreo.Canonicalize(makeRoots("zzzz-9999", "0000-1111", false))
	if err != nil {
		t.Fatalf("Canonicalize s1: %v", err)
	}
	s2, err := choreo.Canonicalize(makeRoots("1111-aaaa", "ffff-bbbb", true))
	if err != nil {
		t.Fatalf("Canonicalize s2: %v", err)
	}
	if len(s1.Nodes) != 3 || len(s2.Nodes) != 3 {
		t.Fatalf("expected 3 nodes in each snapshot, got %d / %d", len(s1.Nodes), len(s2.Nodes))
	}
	for i := range s1.Nodes {
		if s1.Nodes[i].ID != s2.Nodes[i].ID || s1.Nodes[i].Kind != s2.Nodes[i].Kind || s1.Nodes[i].Name != s2.Nodes[i].Name {
			t.Fatalf("canonical order/ID mismatch at %d: %+v vs %+v", i, s1.Nodes[i], s2.Nodes[i])
		}
	}

	// Volatile commandId and non-volatile tier remain materialized on node.Metadata.
	for _, n := range s1.Nodes {
		if n.Kind == choreo.KindCommand {
			if _, ok := n.Metadata["commandId"]; !ok {
				t.Fatalf("expected commandId preserved on node.Metadata, got %+v", n.Metadata)
			}
			if n.Metadata["tier"] != "standard" {
				t.Fatalf("expected non-volatile metadata preserved, got %+v", n.Metadata)
			}
		}
	}

	// Child structure takes precedence over non-volatile metadata, which still breaks ties when structure matches.
	withChildHighMeta := []choreo.RawNode{
		{
			ID: "r1", TraceID: "t1", FlowKey: "f", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy",
			Outcome:  choreo.OutcomeSucceeded,
			Metadata: map[string]any{"commandId": "z", "label": "zzz"},
		},
		{
			ID: "e1", ParentID: "r1", TraceID: "t1", FlowKey: "f", BC: "loans", Kind: choreo.KindEvent, Name: "CopyReturned",
			Outcome: choreo.OutcomeSucceeded,
		},
	}
	noChildLowMeta := choreo.RawNode{
		ID: "r2", TraceID: "t2", FlowKey: "f", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy",
		Outcome:  choreo.OutcomeSucceeded,
		Metadata: map[string]any{"commandId": "a", "label": "aaa"},
	}
	// '(' (40) sorts before '|' (124), so child-bearing root precedes childless root even with "zzz" > "aaa".
	sChildFirst, err := choreo.Canonicalize(append([]choreo.RawNode{noChildLowMeta}, withChildHighMeta...))
	if err != nil {
		t.Fatalf("Canonicalize sChildFirst: %v", err)
	}
	if sChildFirst.Nodes[0].Metadata["label"] != "zzz" {
		t.Fatalf("expected child-bearing root to sort before childless root with smaller metadata, got %+v", sChildFirst.Nodes)
	}

	// When both roots have no children, non-volatile metadata breaks the tie deterministically.
	tieA := choreo.RawNode{
		ID: "ta", TraceID: "t1", FlowKey: "f", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy",
		Outcome:  choreo.OutcomeSucceeded,
		Metadata: map[string]any{"commandId": "9999", "label": "alpha"},
	}
	tieB := choreo.RawNode{
		ID: "tb", TraceID: "t2", FlowKey: "f", BC: "loans", Kind: choreo.KindCommand, Name: "ReturnCopy",
		Outcome:  choreo.OutcomeSucceeded,
		Metadata: map[string]any{"commandId": "0001", "label": "zeta"},
	}
	sTie1, err := choreo.Canonicalize([]choreo.RawNode{tieB, tieA})
	if err != nil {
		t.Fatalf("Canonicalize sTie1: %v", err)
	}
	sTie2, err := choreo.Canonicalize([]choreo.RawNode{tieA, tieB})
	if err != nil {
		t.Fatalf("Canonicalize sTie2: %v", err)
	}
	if sTie1.Nodes[0].Metadata["label"] != "alpha" || sTie1.Nodes[1].Metadata["label"] != "zeta" ||
		sTie1.Nodes[0].ID != sTie2.Nodes[0].ID || sTie2.Nodes[0].Metadata["label"] != "alpha" {
		t.Fatalf("non-volatile metadata tiebreaker failed: %+v vs %+v", sTie1.Nodes, sTie2.Nodes)
	}
}

func TestIsVolatileMetadataKey(t *testing.T) {
	t.Parallel()

	for _, k := range []string{
		"commandId", "command_id", "eventId", "event_id", "streamID", "stream_id",
		"messageId", "message_id", "traceId", "trace_id", "causationId", "causation_id",
		"correlationId", "correlation_id", "_choreo_flow",
	} {
		if !choreo.IsVolatileMetadataKey(k) {
			t.Errorf("expected %q to be volatile", k)
		}
	}
	for _, k := range []string{"", "tier", "streamType", "eventVersion", "CommandId"} {
		if choreo.IsVolatileMetadataKey(k) {
			t.Errorf("expected %q not to be volatile", k)
		}
	}
}

func TestCanonicalize_IsolatesBlankTraceIDRoots(t *testing.T) {
	t.Parallel()

	t.Run("preserves unrelated empty and whitespace TraceID roots", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{
				ID:      "root-ok",
				TraceID: "",
				FlowKey: "create-order",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
			{
				ID:      "root-rej",
				TraceID: "",
				FlowKey: "create-order",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeRejected,
				Error:   "invalid item",
			},
			{
				ID:      "root-ws",
				TraceID: "   ",
				FlowKey: "create-order",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeRejected,
				Error:   "missing address",
			},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 3 || len(snap.Flows) != 3 {
			t.Fatalf("got %d nodes and %d flows, want 3 each: nodes=%+v flows=%+v", len(snap.Nodes), len(snap.Flows), snap.Nodes, snap.Flows)
		}
	})

	t.Run("isolates blank TraceID root whose ID matches another trace ID", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{
				ID:      "t1",
				TraceID: "",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeRejected,
				Error:   "standalone rejection",
			},
			{
				ID:      "r2",
				TraceID: "t1",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 2 || len(snap.Flows) != 2 {
			t.Fatalf("got %d nodes and %d flows, want 2 each: nodes=%+v flows=%+v", len(snap.Nodes), len(snap.Flows), snap.Nodes, snap.Flows)
		}
	})

	t.Run("groups roots sharing trimmed TraceID and collapses superseded rejection", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{
				ID:      "r-rej",
				TraceID: " t-shared ",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeRejected,
				Error:   "occ",
			},
			{
				ID:      "r-ok",
				TraceID: "t-shared",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "PlaceOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("got nodes %+v, want single succeeded node", snap.Nodes)
		}
	})

	t.Run("collapses blank TraceID rejected child retry under the same parent", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{
				ID:      "parent",
				TraceID: "",
				BC:      "ordering",
				Kind:    choreo.KindCommand,
				Name:    "ConfirmOrder",
				Outcome: choreo.OutcomeSucceeded,
			},
			{
				ID:       "child-rej",
				ParentID: "parent",
				TraceID:  "",
				BC:       "payments",
				Kind:     choreo.KindCommand,
				Name:     "ChargeCard",
				Outcome:  choreo.OutcomeRejected,
				Error:    "timeout",
			},
			{
				ID:       "child-ok",
				ParentID: "parent",
				TraceID:  "   ",
				BC:       "payments",
				Kind:     choreo.KindCommand,
				Name:     "ChargeCard",
				Outcome:  choreo.OutcomeSucceeded,
			},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 2 {
			t.Fatalf("got %d nodes, want 2 (parent + succeeded child): %+v", len(snap.Nodes), snap.Nodes)
		}
		for _, n := range snap.Nodes {
			if n.Outcome == choreo.OutcomeRejected {
				t.Fatalf("expected superseded blank-TraceID child retry to be pruned, got %+v", snap.Nodes)
			}
		}
	})
}

func TestCanonicalize_DeterministicAllRejectedRetryWinner(t *testing.T) {
	t.Parallel()

	t.Run("distinct errors produce identical winner regardless of input order", func(t *testing.T) {
		t.Parallel()

		rejA := choreo.RawNode{
			ID:       "rej-a",
			TraceID:  "t1",
			BC:       "payments",
			Kind:     choreo.KindCommand,
			Name:     "ChargeCard",
			Outcome:  choreo.OutcomeRejected,
			Error:    "err A",
			Metadata: map[string]any{"attempt": "A"},
		}
		rejB := choreo.RawNode{
			ID:       "rej-b",
			TraceID:  "t1",
			BC:       "payments",
			Kind:     choreo.KindCommand,
			Name:     "ChargeCard",
			Outcome:  choreo.OutcomeRejected,
			Error:    "err B",
			Metadata: map[string]any{"attempt": "B"},
		}

		s1, err := choreo.Canonicalize([]choreo.RawNode{rejA, rejB})
		if err != nil {
			t.Fatalf("Canonicalize s1: %v", err)
		}
		s2, err := choreo.Canonicalize([]choreo.RawNode{rejB, rejA})
		if err != nil {
			t.Fatalf("Canonicalize s2: %v", err)
		}
		if len(s1.Nodes) != 1 || len(s2.Nodes) != 1 {
			t.Fatalf("expected single surviving node, got %d / %d", len(s1.Nodes), len(s2.Nodes))
		}
		if s1.Nodes[0].Error != "err A" || s2.Nodes[0].Error != "err A" {
			t.Fatalf("expected deterministic winner %q, got %q / %q", "err A", s1.Nodes[0].Error, s2.Nodes[0].Error)
		}
		if s1.Nodes[0].Metadata["attempt"] != s2.Nodes[0].Metadata["attempt"] {
			t.Fatalf("winner attempt diverged: %+v vs %+v", s1.Nodes[0], s2.Nodes[0])
		}
	})

	t.Run("non-empty error beats empty error regardless of input order", func(t *testing.T) {
		t.Parallel()

		emptyErr := choreo.RawNode{
			ID:      "rej-empty",
			TraceID: "t1",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: choreo.OutcomeRejected,
			Error:   "   ",
		}
		withErr := choreo.RawNode{
			ID:      "rej-msg",
			TraceID: "t1",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: choreo.OutcomeRejected,
			Error:   "card declined",
		}

		for _, pair := range [][]choreo.RawNode{{emptyErr, withErr}, {withErr, emptyErr}} {
			snap, err := choreo.Canonicalize(pair)
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 1 || snap.Nodes[0].Error != "card declined" {
				t.Fatalf("got %+v, want single node with %q", snap.Nodes, "card declined")
			}
		}
	})

	t.Run("higher child count wins regardless of error order", func(t *testing.T) {
		t.Parallel()

		rejNoChild := choreo.RawNode{
			ID:      "rej-1",
			TraceID: "t1",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: choreo.OutcomeRejected,
			Error:   "alpha",
		}
		rejWithChild := choreo.RawNode{
			ID:      "rej-2",
			TraceID: "t1",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: choreo.OutcomeRejected,
			Error:   "zeta",
		}
		child := choreo.RawNode{
			ID:       "child-1",
			ParentID: "rej-2",
			TraceID:  "t1",
			BC:       "payments",
			Kind:     choreo.KindEvent,
			Name:     "ChargeFailed",
			Outcome:  choreo.OutcomeSucceeded,
		}

		for _, order := range [][]choreo.RawNode{
			{rejNoChild, rejWithChild, child},
			{child, rejWithChild, rejNoChild},
		} {
			snap, err := choreo.Canonicalize(order)
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 2 || snap.Nodes[0].Error != "zeta" {
				t.Fatalf("got %+v, want rej-2 (zeta) and its child", snap.Nodes)
			}
		}
	})

	t.Run("equal errors break ties by latest timestamp then ID across all permutations", func(t *testing.T) {
		t.Parallel()

		earlier := choreo.RawNode{
			ID:        "id-a",
			TraceID:   "t1",
			BC:        "payments",
			Kind:      choreo.KindCommand,
			Name:      "ChargeCard",
			Outcome:   choreo.OutcomeRejected,
			Error:     "gateway timeout",
			Timestamp: "2026-12-25T10:00:01Z",
			Metadata:  map[string]any{"attempt": "earlier"},
		}
		laterHighID := choreo.RawNode{
			ID:        "id-z",
			TraceID:   "t1",
			BC:        "payments",
			Kind:      choreo.KindCommand,
			Name:      "ChargeCard",
			Outcome:   choreo.OutcomeRejected,
			Error:     "gateway timeout",
			Timestamp: "2026-12-25T10:00:02Z",
			Metadata:  map[string]any{"attempt": "later-z"},
		}
		laterLowID := choreo.RawNode{
			ID:        "id-b",
			TraceID:   "t1",
			BC:        "payments",
			Kind:      choreo.KindCommand,
			Name:      "ChargeCard",
			Outcome:   choreo.OutcomeRejected,
			Error:     "gateway timeout",
			Timestamp: "2026-12-25T10:00:02.000000000Z",
			Metadata:  map[string]any{"attempt": "later-b"},
		}

		perms := [][]choreo.RawNode{
			{earlier, laterHighID, laterLowID},
			{earlier, laterLowID, laterHighID},
			{laterHighID, earlier, laterLowID},
			{laterHighID, laterLowID, earlier},
			{laterLowID, earlier, laterHighID},
			{laterLowID, laterHighID, earlier},
		}
		for i, perm := range perms {
			snap, err := choreo.Canonicalize(perm)
			if err != nil {
				t.Fatalf("perm %d Canonicalize: %v", i, err)
			}
			if len(snap.Nodes) != 1 || snap.Nodes[0].Metadata["attempt"] != "later-b" {
				t.Fatalf("perm %d got %+v, want later-b", i, snap.Nodes)
			}
		}
	})
}
