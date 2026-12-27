package choreo_test

import (
	"math"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/spec"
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

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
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

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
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

	t.Run("preserves distinct errors deterministically regardless of input order", func(t *testing.T) {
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

		s1, err := choreo.Canonicalize([]choreo.RawNode{rejA, rejB}, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize s1: %v", err)
		}
		s2, err := choreo.Canonicalize([]choreo.RawNode{rejB, rejA}, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize s2: %v", err)
		}
		if len(s1.Nodes) != 2 || len(s2.Nodes) != 2 {
			t.Fatalf("expected both distinct errors preserved, got %d / %d", len(s1.Nodes), len(s2.Nodes))
		}
		for i := range s1.Nodes {
			if s1.Nodes[i].Error != s2.Nodes[i].Error || s1.Nodes[i].Metadata["attempt"] != s2.Nodes[i].Metadata["attempt"] {
				t.Fatalf("distinct error ordering diverged at %d: %+v vs %+v", i, s1.Nodes[i], s2.Nodes[i])
			}
		}
		if s1.Nodes[0].Error != "err A" || s1.Nodes[1].Error != "err B" {
			t.Fatalf("expected [err A, err B], got [%q, %q]", s1.Nodes[0].Error, s1.Nodes[1].Error)
		}
	})

	t.Run("preserves blank and non-empty distinct errors separately", func(t *testing.T) {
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
			snap, err := choreo.Canonicalize(pair, choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 2 {
				t.Fatalf("got %d nodes (%+v), want both blank and non-empty errors preserved", len(snap.Nodes), snap.Nodes)
			}
			if snap.Nodes[0].Error != "card declined" || snap.Nodes[1].Error != "   " {
				t.Fatalf("unexpected order: %+v", snap.Nodes)
			}
		}
	})

	t.Run("preserves child-bearing failed attempt even with duplicate error", func(t *testing.T) {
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
			Error:   "alpha",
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
			snap, err := choreo.Canonicalize(order, choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 2 || snap.Nodes[0].Error != "alpha" || snap.Nodes[1].Name != "ChargeFailed" {
				t.Fatalf("got %+v, want rej-2 and its child ChargeFailed", snap.Nodes)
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
			snap, err := choreo.Canonicalize(perm, choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("perm %d Canonicalize: %v", i, err)
			}
			if len(snap.Nodes) != 1 || snap.Nodes[0].Metadata["attempt"] != "later-b" {
				t.Fatalf("perm %d got %+v, want later-b", i, snap.Nodes)
			}
		}
	})
}

func TestCanonicalize_RetryPruningOptInAndGroupRules(t *testing.T) {
	t.Parallel()

	t.Run("default preserves failed attempts alongside succeeded attempts", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "r-fail", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeRejected, Error: "occ"},
			{ID: "r-ok", TraceID: "t1", FlowKey: "f", BC: "ordering", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeSucceeded},
		}

		defaultSnap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize default: %v", err)
		}
		if len(defaultSnap.Nodes) != 2 {
			t.Fatalf("default nodes = %d, want 2: %+v", len(defaultSnap.Nodes), defaultSnap.Nodes)
		}

		prunedSnap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize pruned: %v", err)
		}
		if len(prunedSnap.Nodes) != 1 || prunedSnap.Nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("pruned nodes = %+v, want single succeeded node", prunedSnap.Nodes)
		}
	})

	t.Run("separates retry groups by FlowKey Actor BoundaryRole ReadModel Operation and Delivery", func(t *testing.T) {
		t.Parallel()

		base := choreo.RawNode{
			ID:           "ok",
			TraceID:      "t1",
			FlowKey:      "flow-a",
			Actor:        "Customer",
			BC:           "payments",
			Kind:         choreo.KindBoundary,
			Name:         "Charge",
			Contract:     "payments.charge.v1",
			External:     "Stripe",
			BoundaryRole: choreo.BoundaryOutboundACL,
			ReadModel:    "payments.charges",
			Operation:    "upsert",
			Delivery:     choreo.DeliveryAsync,
			Outcome:      choreo.OutcomeSucceeded,
		}

		cases := []struct {
			name   string
			mutate func(*choreo.RawNode)
		}{
			{name: "FlowKey", mutate: func(n *choreo.RawNode) { n.FlowKey = "flow-b" }},
			{name: "Actor", mutate: func(n *choreo.RawNode) { n.Actor = "SupportAgent" }},
			{name: "BoundaryRole", mutate: func(n *choreo.RawNode) { n.BoundaryRole = choreo.BoundaryInboundACL }},
			{name: "ReadModel", mutate: func(n *choreo.RawNode) { n.ReadModel = "payments.ledger" }},
			{name: "Operation", mutate: func(n *choreo.RawNode) { n.Operation = "delete" }},
			{name: "Delivery", mutate: func(n *choreo.RawNode) { n.Delivery = choreo.DeliveryInline }},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				other := base
				other.ID = "rej"
				other.Outcome = choreo.OutcomeRejected
				other.Error = "timeout"
				tc.mutate(&other)

				snap, err := choreo.Canonicalize([]choreo.RawNode{other, base}, choreo.WithPruneSupersededRetries())
				if err != nil {
					t.Fatalf("Canonicalize: %v", err)
				}
				if len(snap.Nodes) != 2 {
					t.Fatalf("expected distinct %s values to stay separate, got %+v", tc.name, snap.Nodes)
				}
			})
		}

		// Trimmed Actor and External values still share the same retry group.
		paddedRej := base
		paddedRej.ID = "rej-padded"
		paddedRej.Actor = "  Customer  "
		paddedRej.External = "  Stripe  "
		paddedRej.Outcome = choreo.OutcomeRejected
		paddedRej.Error = "timeout"
		snap, err := choreo.Canonicalize([]choreo.RawNode{paddedRej, base}, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize trimmed match: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("expected trimmed Actor/External to match retry group, got %+v", snap.Nodes)
		}
	})

	t.Run("treats empty outcome with non-empty error as rejected", func(t *testing.T) {
		t.Parallel()

		implicitRej := choreo.RawNode{
			ID:      "rej-implicit",
			TraceID: "t1",
			FlowKey: "f",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: "",
			Error:   "boom",
		}
		succeeded := choreo.RawNode{
			ID:      "ok",
			TraceID: "t1",
			FlowKey: "f",
			BC:      "payments",
			Kind:    choreo.KindCommand,
			Name:    "ChargeCard",
			Outcome: choreo.OutcomeSucceeded,
		}

		snap, err := choreo.Canonicalize([]choreo.RawNode{implicitRej, succeeded}, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize vs succeeded: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("expected implicit rejection to be pruned by succeeded sibling, got %+v", snap.Nodes)
		}

		explicitRej := implicitRej
		explicitRej.ID = "rej-explicit"
		explicitRej.Outcome = choreo.OutcomeRejected
		explicitRej.Error = "  boom  "
		snapAllRej, err := choreo.Canonicalize([]choreo.RawNode{implicitRej, explicitRej}, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize all rejected: %v", err)
		}
		if len(snapAllRej.Nodes) != 1 || snapAllRej.Nodes[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("expected implicit and explicit duplicate rejections to collapse to 1, got %+v", snapAllRej.Nodes)
		}
	})

	t.Run("preserves both child-bearing failed attempts even with identical errors", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "rej-1", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "occ"},
			{ID: "rej-1-child", ParentID: "rej-1", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindEvent, Name: "AttemptOneFailed", Outcome: choreo.OutcomeSucceeded},
			{ID: "rej-2", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "occ"},
			{ID: "rej-2-child", ParentID: "rej-2", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindEvent, Name: "AttemptTwoFailed", Outcome: choreo.OutcomeSucceeded},
		}

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 4 {
			t.Fatalf("got %d nodes, want all 4 (both child-bearing failed attempts and their children): %+v", len(snap.Nodes), snap.Nodes)
		}
	})

	t.Run("collapses identical errors and preserves distinct errors in all-rejected group", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "occ-1", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "occ", Timestamp: "2026-12-25T10:00:01Z"},
			{ID: "occ-2", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "  occ  ", Timestamp: "2026-12-25T10:00:02Z"},
			{ID: "occ-3", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "occ", Timestamp: "2026-12-25T10:00:03Z"},
			{ID: "declined", TraceID: "t1", FlowKey: "f", BC: "payments", Kind: choreo.KindCommand, Name: "ChargeCard", Outcome: choreo.OutcomeRejected, Error: "card declined", Timestamp: "2026-12-25T10:00:01Z"},
		}

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 2 {
			t.Fatalf("got %d nodes (%+v), want 2 (1 collapsed occ + card declined)", len(snap.Nodes), snap.Nodes)
		}
		if snap.Nodes[0].Error != "card declined" || snap.Nodes[1].Error != "occ" {
			t.Fatalf("unexpected surviving errors: [%q, %q]", snap.Nodes[0].Error, snap.Nodes[1].Error)
		}
	})
}

func TestCanonicalize_DuplicateAndAnonymousIDs(t *testing.T) {
	t.Parallel()

	t.Run("allows unsettled span to settle when identity fields match", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "step-1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder"},
			{ID: "step-1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("got nodes %+v, want 1 settled succeeded node", snap.Nodes)
		}
	})

	t.Run("allows unsettled span with whitespace-only error to settle", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "step-1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Error: "   "},
			{ID: "step-1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "declined"},
		}

		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeRejected || snap.Nodes[0].Error != "declined" {
			t.Fatalf("got nodes %+v, want 1 settled rejected node", snap.Nodes)
		}
	})

	t.Run("rejects duplicate ID with differing identity fields", func(t *testing.T) {
		t.Parallel()

		base := choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder"}
		cases := []struct {
			name   string
			mutate func(*choreo.RawNode)
		}{
			{name: "BC", mutate: func(n *choreo.RawNode) { n.BC = "payments" }},
			{name: "Kind", mutate: func(n *choreo.RawNode) { n.Kind = choreo.KindEvent }},
			{name: "Name", mutate: func(n *choreo.RawNode) { n.Name = "CancelOrder" }},
			{name: "TraceID", mutate: func(n *choreo.RawNode) { n.TraceID = "t2" }},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				other := base
				other.Outcome = choreo.OutcomeSucceeded
				tc.mutate(&other)

				if _, err := choreo.Canonicalize([]choreo.RawNode{base, other}); err == nil {
					t.Fatalf("expected error for duplicate ID with differing %s", tc.name)
				}
			})
		}
	})

	t.Run("rejects overwriting settled node", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name  string
			first choreo.RawNode
			next  choreo.RawNode
		}{
			{
				name:  "rejected overwritten with succeeded",
				first: choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "declined"},
				next:  choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
			{
				name:  "error-only rejected overwritten with succeeded",
				first: choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Error: "boom"},
				next:  choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
			{
				name:  "succeeded overwritten with succeeded",
				first: choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
				next:  choreo.RawNode{ID: "dup", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				if _, err := choreo.Canonicalize([]choreo.RawNode{tc.first, tc.next}); err == nil {
					t.Fatalf("expected error when overwriting settled node (%s)", tc.name)
				}
			})
		}
	})

	t.Run("rejects blank RawNode ID with index and identity context", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name string
			raw  []choreo.RawNode
			want string
		}{
			{
				name: "empty ID",
				raw: []choreo.RawNode{
					{ID: "n1", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "Ok", Outcome: choreo.OutcomeSucceeded},
					{ID: "", TraceID: "t1", BC: "payments", Kind: choreo.KindEvent, Name: "MissingID", Outcome: choreo.OutcomeSucceeded},
				},
				want: "index 1 (payments/event/MissingID)",
			},
			{
				name: "whitespace ID",
				raw: []choreo.RawNode{
					{ID: "   \t ", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "BlankID", Outcome: choreo.OutcomeSucceeded},
				},
				want: "index 0 (ordering/command/BlankID)",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				_, err := choreo.Canonicalize(tc.raw)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Canonicalize error = %v, want substring %q", err, tc.want)
				}
			})
		}
	})
}

func TestCanonicalize_StrictOutcomeResolution(t *testing.T) {
	t.Parallel()

	t.Run("rejects unsettled empty outcome with empty error", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "unsettled", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder"},
		}
		if _, err := choreo.Canonicalize(raw); err == nil {
			t.Fatal("expected error for unsettled empty outcome")
		}
	})

	t.Run("rejects unsettled empty outcome with whitespace-only error", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "ws-err", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Error: "  \t\n "},
		}
		if _, err := choreo.Canonicalize(raw); err == nil {
			t.Fatal("expected error for unsettled node with whitespace-only error")
		}
	})

	t.Run("rejects unknown outcome string", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "bad-outcome", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.Outcome("failed")},
		}
		if _, err := choreo.Canonicalize(raw); err == nil {
			t.Fatal("expected error for unknown outcome string")
		}
	})

	t.Run("resolves empty outcome with non-empty trimmed error as rejected", func(t *testing.T) {
		t.Parallel()

		raw := []choreo.RawNode{
			{ID: "implicit-rej", TraceID: "t1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Error: "boom"},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 1 || snap.Nodes[0].Outcome != choreo.OutcomeRejected {
			t.Fatalf("got nodes %+v, want single rejected node", snap.Nodes)
		}
	})
}

func TestCanonicalize_UnmarshalableMetadata(t *testing.T) {
	t.Parallel()

	t.Run("fails on unmarshalable non-volatile metadata", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			val  any
		}{
			{name: "func", val: func() {}},
			{name: "nan", val: math.NaN()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				raw := []choreo.RawNode{{
					ID:       "n1",
					TraceID:  "t1",
					BC:       "ordering",
					Kind:     choreo.KindCommand,
					Name:     "PlaceOrder",
					Outcome:  choreo.OutcomeSucceeded,
					Metadata: map[string]any{"bad": tc.val},
				}}
				if _, err := choreo.Canonicalize(raw); err == nil {
					t.Fatalf("expected Canonicalize error for unmarshalable %s metadata", tc.name)
				}
			})
		}
	})

	t.Run("skips unmarshalable scrubbed and volatile metadata keys", func(t *testing.T) {
		t.Parallel()
		raw := []choreo.RawNode{{
			ID:      "n1",
			TraceID: "t1",
			BC:      "ordering",
			Kind:    choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
			Metadata: map[string]any{
				"messageId":     func() {},
				"custom":        math.NaN(),
				"correlationId": func() {},
				"keep":          "ok",
			},
		}}
		if _, err := choreo.Canonicalize(raw, choreo.WithScrubKeys("custom")); err != nil {
			t.Fatalf("expected scrubbed/volatile unmarshalable metadata to be skipped, got %v", err)
		}
	})
}

func TestCanonicalize_FlowKeyFollowsAnchorChainOnly(t *testing.T) {
	t.Parallel()

	t.Run("ignores sibling root flowKey", func(t *testing.T) {
		t.Parallel()
		raw := []choreo.RawNode{
			{ID: "ext-root", TraceID: "t1", FlowKey: "sibling-root-flow", BC: "payments", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
			{ID: "cmd-root", TraceID: "t1", FlowKey: "", BC: "orders", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 || snap.Flows[0].Name != "PlaceOrder" || snap.Flows[0].FlowKey != "" {
			t.Fatalf("Flows = %+v, want PlaceOrder with empty flowKey", snap.Flows)
		}
	})

	t.Run("ignores sibling branch flowKey under same root", func(t *testing.T) {
		t.Parallel()
		raw := []choreo.RawNode{
			{ID: "root", TraceID: "t1", FlowKey: "", BC: "payments", Kind: choreo.KindExternal, Name: "Gateway", Outcome: choreo.OutcomeSucceeded},
			{ID: "sib", ParentID: "root", TraceID: "t1", FlowKey: "sibling-branch-flow", BC: "payments", Kind: choreo.KindEvent, Name: "WebhookLogged", Outcome: choreo.OutcomeSucceeded},
			{ID: "cmd", ParentID: "root", TraceID: "t1", FlowKey: "", BC: "orders", Kind: choreo.KindCommand, Name: "ConfirmPayment", Outcome: choreo.OutcomeSucceeded},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 || snap.Flows[0].Name != "ConfirmPayment" || snap.Flows[0].FlowKey != "" {
			t.Fatalf("Flows = %+v, want ConfirmPayment with empty flowKey", snap.Flows)
		}
	})

	t.Run("picks nearest non-empty flowKey on anchor chain", func(t *testing.T) {
		t.Parallel()
		raw := []choreo.RawNode{
			{ID: "root", TraceID: "t1", FlowKey: "root-flow", BC: "payments", Kind: choreo.KindExternal, Name: "Gateway", Outcome: choreo.OutcomeSucceeded},
			{ID: "acl", ParentID: "root", TraceID: "t1", FlowKey: "acl-flow", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "InboundACL", External: "Gateway", Outcome: choreo.OutcomeSucceeded},
			{ID: "cmd", ParentID: "acl", TraceID: "t1", FlowKey: "", BC: "orders", Kind: choreo.KindCommand, Name: "ConfirmPayment", Outcome: choreo.OutcomeSucceeded},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 || snap.Flows[0].Name != "ConfirmPayment" || snap.Flows[0].FlowKey != "acl-flow" {
			t.Fatalf("Flows = %+v, want ConfirmPayment with flowKey %q", snap.Flows, "acl-flow")
		}
	})

	t.Run("inherits root flowKey when intermediate boundary and anchor are empty", func(t *testing.T) {
		t.Parallel()
		raw := []choreo.RawNode{
			{ID: "root", TraceID: "t1", FlowKey: "root-flow", BC: "payments", Kind: choreo.KindExternal, Name: "Gateway", Outcome: choreo.OutcomeSucceeded},
			{ID: "acl", ParentID: "root", TraceID: "t1", FlowKey: "", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "InboundACL", External: "Gateway", Outcome: choreo.OutcomeSucceeded},
			{ID: "cmd", ParentID: "acl", TraceID: "t1", FlowKey: "", BC: "orders", Kind: choreo.KindCommand, Name: "ConfirmPayment", Outcome: choreo.OutcomeSucceeded},
		}
		snap, err := choreo.Canonicalize(raw)
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Flows) != 1 || snap.Flows[0].Name != "ConfirmPayment" || snap.Flows[0].FlowKey != "root-flow" {
			t.Fatalf("Flows = %+v, want ConfirmPayment with flowKey %q", snap.Flows, "root-flow")
		}
	})
}

func makeNotificationRetrySubtree(idPrefix, parentID, traceID, flowKey, errMsg, external, ts string) []choreo.RawNode {
	return []choreo.RawNode{
		{
			ID: idPrefix + "-pol", ParentID: parentID, TraceID: traceID, FlowKey: flowKey,
			BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy",
			Outcome: choreo.OutcomeRejected, Error: errMsg, Timestamp: ts,
		},
		{
			ID: idPrefix + "-acl", ParentID: idPrefix + "-pol", TraceID: traceID, FlowKey: flowKey,
			BC: "notifications", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL,
			Name: "Notification Outbound ACL", External: external,
			Outcome: choreo.OutcomeRejected, Error: errMsg, Timestamp: ts,
		},
		{
			ID: idPrefix + "-ext", ParentID: idPrefix + "-acl", TraceID: traceID, FlowKey: flowKey,
			BC: "", Kind: choreo.KindExternal, Name: external,
			Outcome: choreo.OutcomeRejected, Error: errMsg, Timestamp: ts,
		},
	}
}

func TestCanonicalize_PruneSupersededRetrySubtrees(t *testing.T) {
	t.Parallel()

	t.Run("4 exhausted identical retry subtrees collapse deterministically across permutations", func(t *testing.T) {
		t.Parallel()

		root := choreo.RawNode{
			ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders",
			Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded,
		}
		a1 := makeNotificationRetrySubtree("a1", "evt-1", "t1", "notify", "HTTP 500", "NotificationService", "2026-12-27T10:00:01Z")
		a2 := makeNotificationRetrySubtree("a2", "evt-1", "t1", "notify", "HTTP 500", "NotificationService", "2026-12-27T10:00:02Z")
		a3 := makeNotificationRetrySubtree("a3", "evt-1", "t1", "notify", "  HTTP 500  ", "NotificationService", "2026-12-27T10:00:03Z")
		a4 := makeNotificationRetrySubtree("a4", "evt-1", "t1", "notify", "HTTP 500", "NotificationService", "2026-12-27T10:00:04Z")

		build := func(order [][]choreo.RawNode) []choreo.RawNode {
			out := []choreo.RawNode{root}
			for _, sub := range order {
				out = append(out, sub...)
			}
			return out
		}

		orders := [][][]choreo.RawNode{
			{a1, a2, a3, a4},
			{a4, a3, a2, a1},
			{a2, a4, a1, a3},
			{a3, a1, a4, a2},
		}

		var ref *choreo.Snapshot
		for i, order := range orders {
			snap, err := choreo.Canonicalize(build(order), choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("order %d Canonicalize: %v", i, err)
			}
			// Root event + 1 canonical 3-node subtree.
			if len(snap.Nodes) != 4 {
				t.Fatalf("order %d got %d nodes, want 4: %+v", i, len(snap.Nodes), snap.Nodes)
			}
			if ref == nil {
				ref = snap
				continue
			}
			for j := range ref.Nodes {
				if snap.Nodes[j].ID != ref.Nodes[j].ID || snap.Nodes[j].Outcome != ref.Nodes[j].Outcome {
					t.Fatalf("order %d diverged at node %d: %+v vs %+v", i, j, snap.Nodes[j], ref.Nodes[j])
				}
			}
		}
	})

	t.Run("transient failed subtree plus succeeded sibling prunes entire failed subtree", func(t *testing.T) {
		t.Parallel()

		raw := make([]choreo.RawNode, 0, 7)
		raw = append(raw, choreo.RawNode{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded})
		raw = append(raw, makeNotificationRetrySubtree("fail", "evt-1", "t1", "notify", "HTTP 503", "NotificationService", "2026-12-27T10:00:01Z")...)
		raw = append(raw,
			choreo.RawNode{ID: "ok-pol", ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeSucceeded, Timestamp: "2026-12-27T10:00:02Z"},
			choreo.RawNode{ID: "ok-acl", ParentID: "ok-pol", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Notification Outbound ACL", External: "NotificationService", Outcome: choreo.OutcomeSucceeded, Timestamp: "2026-12-27T10:00:02Z"},
			choreo.RawNode{ID: "ok-ext", ParentID: "ok-acl", TraceID: "t1", FlowKey: "notify", BC: "", Kind: choreo.KindExternal, Name: "NotificationService", Outcome: choreo.OutcomeSucceeded, Timestamp: "2026-12-27T10:00:02Z"},
		)

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 4 {
			t.Fatalf("got %d nodes, want 4 (event + succeeded subtree): %+v", len(snap.Nodes), snap.Nodes)
		}
		for _, n := range snap.Nodes {
			if n.Outcome == choreo.OutcomeRejected {
				t.Fatalf("expected failed subtree to be pruned, got rejected node %+v", n)
			}
		}
	})

	t.Run("partial side-effect safety never prunes failed attempt with succeeded descendant", func(t *testing.T) {
		t.Parallel()

		t.Run("sibling succeeded", func(t *testing.T) {
			t.Parallel()
			raw := []choreo.RawNode{
				{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded},
				{ID: "p1", ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeRejected, Error: "partial"},
				{ID: "p1-ok", ParentID: "p1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindEvent, Name: "AuditRecorded", Outcome: choreo.OutcomeSucceeded},
				{ID: "p2", ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeSucceeded},
			}
			snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 4 {
				t.Fatalf("expected partial side-effect attempt preserved (4 nodes), got %d: %+v", len(snap.Nodes), snap.Nodes)
			}
		})

		t.Run("sibling failed", func(t *testing.T) {
			t.Parallel()
			raw := []choreo.RawNode{
				{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded},
				{ID: "p1", ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeRejected, Error: "partial"},
				{ID: "p1-ok", ParentID: "p1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindEvent, Name: "AuditRecorded", Outcome: choreo.OutcomeSucceeded},
				{ID: "p2", ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeRejected, Error: "partial"},
				{ID: "p2-ok", ParentID: "p2", TraceID: "t1", FlowKey: "notify", BC: "notifications", Kind: choreo.KindEvent, Name: "AuditRecorded", Outcome: choreo.OutcomeSucceeded},
			}
			snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
			if err != nil {
				t.Fatalf("Canonicalize: %v", err)
			}
			if len(snap.Nodes) != 5 {
				t.Fatalf("expected both partial side-effect attempts preserved (5 nodes), got %d: %+v", len(snap.Nodes), snap.Nodes)
			}
		})
	})

	t.Run("distinct-error rejected subtrees keep both", func(t *testing.T) {
		t.Parallel()

		raw := make([]choreo.RawNode, 0, 7)
		raw = append(raw, choreo.RawNode{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded})
		raw = append(raw, makeNotificationRetrySubtree("e500", "evt-1", "t1", "notify", "HTTP 500", "NotificationService", "2026-12-27T10:00:01Z")...)
		raw = append(raw, makeNotificationRetrySubtree("e429", "evt-1", "t1", "notify", "HTTP 429", "NotificationService", "2026-12-27T10:00:02Z")...)

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 7 {
			t.Fatalf("got %d nodes, want 7 (event + both distinct-error subtrees): %+v", len(snap.Nodes), snap.Nodes)
		}
	})

	t.Run("distinct-shape rejected subtrees with same error keep both", func(t *testing.T) {
		t.Parallel()

		raw := make([]choreo.RawNode, 0, 7)
		raw = append(raw, choreo.RawNode{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded})
		raw = append(raw, makeNotificationRetrySubtree("sg", "evt-1", "t1", "notify", "timeout", "SendGrid", "2026-12-27T10:00:01Z")...)
		raw = append(raw, makeNotificationRetrySubtree("pm", "evt-1", "t1", "notify", "timeout", "Postmark", "2026-12-27T10:00:02Z")...)

		snap, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize: %v", err)
		}
		if len(snap.Nodes) != 7 {
			t.Fatalf("got %d nodes, want 7 (event + both distinct-shape subtrees): %+v", len(snap.Nodes), snap.Nodes)
		}
	})

	t.Run("end-to-end spec Verify and structural diff pass for 4x retried failed policy subtree", func(t *testing.T) {
		t.Parallel()

		specSrc := `context orders {
  event OrderConfirmed v1
  command ConfirmOrder {
    emits OrderConfirmed
  }
  actor Customer {
    dispatches ConfirmOrder
  }
  external NotificationService {}
  policy CustomerNotificationPolicy {
    on OrderConfirmed {
      calls NotificationService via "Notification Outbound ACL"
    }
  }
}

scenario "notify-exhausted" {
  step orders.ConfirmOrder by Customer {
    orders.CustomerNotificationPolicy -> rejected
    orders.NotificationService -> rejected
  }
}
`
		f, diags := spec.ParseFile("orders.choreo", []byte(specSrc))
		for i := range diags {
			if diags[i].Severity == spec.SeverityError {
				t.Fatalf("spec error: %s", diags[i].String())
			}
		}
		ws := spec.MergeFiles(".", f)
		compiled, err := spec.CompileSnapshot(ws)
		if err != nil {
			t.Fatalf("CompileSnapshot: %v", err)
		}

		raw := []choreo.RawNode{
			{ID: "cmd-1", TraceID: "t1", FlowKey: "notify-exhausted", Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "ConfirmOrder", Outcome: choreo.OutcomeSucceeded},
			{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "notify-exhausted", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		}
		for i := 1; i <= 4; i++ {
			suffix := string(rune('0' + i))
			ts := "2026-12-27T10:00:0" + suffix + "Z"
			raw = append(raw,
				choreo.RawNode{ID: "pol-" + suffix, ParentID: "evt-1", TraceID: "t1", FlowKey: "notify-exhausted", BC: "orders", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
				choreo.RawNode{ID: "acl-" + suffix, ParentID: "pol-" + suffix, TraceID: "t1", FlowKey: "notify-exhausted", BC: "orders", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Notification Outbound ACL", External: "NotificationService", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
				choreo.RawNode{ID: "ext-" + suffix, ParentID: "acl-" + suffix, TraceID: "t1", FlowKey: "notify-exhausted", BC: "", Kind: choreo.KindExternal, Name: "NotificationService", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
			)
		}

		live, err := choreo.Canonicalize(raw, choreo.WithPruneSupersededRetries())
		if err != nil {
			t.Fatalf("Canonicalize live: %v", err)
		}
		report, err := spec.Verify(ws, live, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("spec.Verify error: %v", err)
		}
		if !report.OK {
			t.Fatalf("spec.Verify failed: %+v", report.Mismatches)
		}
		d, err := diff.Compare(compiled, live, diff.WithStructural())
		if err != nil {
			t.Fatalf("diff.Compare: %v", err)
		}
		s := d.Summary
		if s.AddedNodes != 0 || s.RemovedNodes != 0 || s.ChangedNodes != 0 || s.AddedEdges != 0 || s.RemovedEdges != 0 {
			t.Fatalf("expected empty structural diff (+0/-0/~0), got summary=%+v nodes=%+v", s, d.Nodes)
		}
	})
}
