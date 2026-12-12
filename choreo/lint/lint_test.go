package lint_test

import (
	"testing"

	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

func parseWorkspace(t *testing.T, files map[string]string) *spec.Workspace {
	t.Helper()
	parsed := make([]*spec.File, 0, len(files))
	for name, src := range files {
		f, diags := spec.ParseFile(name, []byte(src))
		if len(diags) > 0 {
			t.Fatalf("unexpected parse diagnostics in %s: %+v", name, diags)
		}
		parsed = append(parsed, f)
	}
	return spec.MergeFiles("", parsed...)
}

func hasCode(diags []spec.Diagnostic, code string) bool {
	for i := range diags {
		if diags[i].Code == code {
			return true
		}
	}
	return false
}

func TestAnalyze_CleanWorkspaceAndRules(t *testing.T) {
	t.Parallel()

	ws := parseWorkspace(t, map[string]string{
		"ordering.choreo": `
context ordering {
  aggregate Order {
    snapshot every 3
    partition monthly
    crypto_shred customer_id
  }
  projection order_summaries
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      customer_id: string @pii
    }
  }
  event OrderPlaced v2 upcasts v1 {
    aggregate Order
  }
  command PlaceOrder public {
    aggregate Order
    rejects "empty order"
    emits OrderPlaced
  }
  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1
  }
}
`,
		"payments.choreo": `
context payments {
  command CollectPayment {
    emits PaymentCaptured
  }
  event PaymentCaptured v1
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 {
      dispatches CollectPayment
    }
  }
}
`,
	})
	diags := lint.Analyze(ws, lint.Config{})
	if len(diags) != 0 {
		t.Fatalf("expected clean lint, got %+v", diags)
	}
}

func TestAnalyze_DetectsAllDiagnosticCodes(t *testing.T) {
	t.Parallel()

	t.Run("duplicates_missing_refs_cross_bc_cycles_warnings", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"bad.choreo": `
context ordering {
  aggregate Order
  aggregate Order
  contract ordering.unused.v1 deprecated
  contract ordering.old.v1 deprecated
  event SecretCaptured v1 {
    aggregate Order
    fields {
      email: string @pii @blind_index
    }
  }
  event BadVer v2 upcasts v1
  event ChainEv v1
  event ChainEv v2
  event CycleEv v1
  command NoOp
  command LoopCmd {
    emits CycleEv, OtherEv
  }
  on CycleEv {
    triggers LoopPolicy
    publishes ordering.old.v1
  }
  policy LoopPolicy {
    dispatches LoopCmd
  }
}
context payments {
  event OtherEv v1
  policy P {
    on contract ordering.old.v1 {
      dispatches CollectPayment
    }
  }
  command CollectPayment {
    emits OtherEv
  }
}
`,
		})
		diags := lint.Analyze(ws, lint.Config{})
		for _, want := range []string{
			"CHOREO002",
			"CHOREO004",
			"CHOREO005",
			"CHOREO007",
			"CHOREO101",
			"CHOREO102",
			"CHOREO103",
		} {
			if !hasCode(diags, want) {
				t.Fatalf("expected diagnostic code %s, got %+v", want, diags)
			}
		}
	})

	t.Run("unresolved_reference", func(t *testing.T) {
		t.Parallel()
		ws := parseWorkspace(t, map[string]string{
			"missing.choreo": `
context a {
  command Do {
    aggregate MissingAgg
    emits MissingEv
  }
}
`,
		})
		diags := lint.Analyze(ws, lint.Config{})
		if !hasCode(diags, "CHOREO003") {
			t.Fatalf("expected CHOREO003, got %+v", diags)
		}
	})

	t.Run("frozen_event_and_contract_removal_against_base", func(t *testing.T) {
		t.Parallel()
		base := parseWorkspace(t, map[string]string{
			"base.choreo": `
context ordering {
  contract ordering.order_placed.v1
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
      total: int64
    }
  }
}
`,
		})
		head := parseWorkspace(t, map[string]string{
			"head.choreo": `
context ordering {
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
    }
  }
}
`,
		})
		diags := lint.Analyze(head, lint.Config{BaseWorkspace: base})
		if !hasCode(diags, "CHOREO006") {
			t.Fatalf("expected CHOREO006 on frozen field/contract mutation, got %+v", diags)
		}
	})
}
