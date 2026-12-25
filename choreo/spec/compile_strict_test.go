package spec_test

import (
	"fmt"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func buildDeepChainSpec(steps int) string {
	var sb strings.Builder
	sb.WriteString("context chain {\n")
	for i := range steps {
		fmt.Fprintf(&sb, "  event E%d v1\n", i)
		fmt.Fprintf(&sb, "  command C%d { emits E%d }\n", i, i)
	}
	sb.WriteString("  actor Starter { dispatches C0 }\n")
	for i := range steps - 1 {
		fmt.Fprintf(&sb, "  policy P%d {\n    on E%d { dispatches C%d }\n  }\n", i, i, i+1)
	}
	sb.WriteString("}\n")
	fmt.Fprintf(&sb, "scenario \"deep\" {\n  flow chain.C0 by Starter -> succeeded {\n    reaches chain.E%d\n  }\n}\n", steps-1)
	return sb.String()
}

func TestCompileSnapshot_CycleDetectedRegardlessOfMaxCausalDepth(t *testing.T) {
	t.Parallel()

	src := `
context loop {
  event CycleEvent v1
  command StartCycle { emits CycleEvent }
  actor Clerk { dispatches StartCycle }
  command CycleCmd { emits CycleEvent }
  policy CyclePolicy {
    on CycleEvent { dispatches CycleCmd }
  }
}
scenario "cycle" {
  flow loop.StartCycle by Clerk -> succeeded {
    reaches loop.CycleEvent
  }
}
`
	ws := loadWorkspaceFromSource(t, "cycle_max_depth.choreo", src)
	_, err := spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(200))
	if err == nil || !strings.Contains(err.Error(), "causal cycle detected") {
		t.Fatalf("expected causal cycle error with WithMaxCausalDepth(200), got %v", err)
	}
}

func TestCompileSnapshot_HonorsCustomMaxCausalDepthOnAcyclicGraph(t *testing.T) {
	t.Parallel()

	// 25 steps emit 25 commands + 25 events + 24 policies = 74 nodes (depth 73 > DefaultMaxCausalDepth 64).
	ws := loadWorkspaceFromSource(t, "deep_chain.choreo", buildDeepChainSpec(25))

	_, err := spec.CompileSnapshot(ws)
	if err == nil || !strings.Contains(err.Error(), "causal depth exceeds 64") {
		t.Fatalf("expected default depth overflow at 64, got %v", err)
	}

	if _, err := spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(200)); err != nil {
		t.Fatalf("expected WithMaxCausalDepth(200) to allow acyclic depth 73, got %v", err)
	}

	_, err = spec.CompileSnapshot(ws, choreo.WithMaxCausalDepth(10))
	if err == nil || !strings.Contains(err.Error(), "causal depth exceeds 10") {
		t.Fatalf("expected WithMaxCausalDepth(10) overflow, got %v", err)
	}
}

func TestCompileSnapshot_FailsOnMissingSymbols(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "undeclared context in scenario flow",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-ctx" {
  flow ghost.PlaceOrder -> succeeded
}
`,
			wantErr: "undeclared context \"ghost\"",
		},
		{
			name: "undeclared command in scenario flow",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-cmd" {
  flow orders.MissingCmd -> succeeded
}
`,
			wantErr: "undeclared command orders.MissingCmd",
		},
		{
			name: "undeclared command in policy dispatch",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  policy BadPolicy {
    on OrderPlaced { dispatches MissingCmd }
  }
}
scenario "bad-policy-cmd" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared command orders.MissingCmd",
		},
		{
			name: "undeclared policy in reaction trigger",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    triggers GhostPolicy
  }
}
scenario "bad-trigger" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared policy orders.GhostPolicy",
		},
		{
			name: "undeclared external when command has no externals",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
}
scenario "bad-ext-empty" {
  flow orders.PlaceOrder from GhostExt -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared external \"GhostExt\" for command orders.PlaceOrder",
		},
		{
			name: "undeclared external when command has other externals",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  external Stripe { dispatches PlaceOrder via "Stripe ACL" }
}
scenario "bad-ext-mismatch" {
  flow orders.PlaceOrder from Adyen -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared external \"Adyen\" for command orders.PlaceOrder",
		},
		{
			name: "undeclared projection in reaction",
			src: `
context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    projects GhostView
  }
}
scenario "bad-proj" {
  flow orders.PlaceOrder by Customer -> succeeded {
    reaches orders.OrderPlaced
  }
}
`,
			wantErr: "undeclared projection orders.GhostView",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := loadWorkspaceFromSource(t, "missing.choreo", tc.src)
			_, err := spec.CompileSnapshot(ws)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("CompileSnapshot err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
