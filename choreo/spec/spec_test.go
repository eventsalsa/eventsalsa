package spec_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/spec"
)

func TestParseFormatAndFlexibleLayouts(t *testing.T) {
	t.Parallel()

	sample := `// Top comment
context ordering {
  aggregate Order {
    snapshot every 3
    partition monthly
    crypto_shred customer_id
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
    fields {
      order_id: string
      customer_id: string @pii
    }
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
      customer_id: string @pii
    }
  }

  command PlaceOrder public {
    aggregate Order
    rejects "empty order"
    emits OrderPlaced
  }

  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

scenario "happy-order" {
  flow ordering.PlaceOrder -> succeeded {
    reaches ordering.OrderPlaced
    publishes ordering.integration.order_placed.v1
  }
}
`

	formatted, err := spec.FormatSource("sample.choreo", []byte(sample))
	if err != nil {
		t.Fatalf("FormatSource first pass: %v", err)
	}
	second, err := spec.FormatSource("sample.choreo", formatted)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(formatted, second) {
		t.Fatalf("FormatSource not idempotent:\nfirst:\n%s\nsecond:\n%s", formatted, second)
	}

	dir := t.TempDir()
	colocated := filepath.Join(dir, "internal", "ordering")
	if mkErr := os.MkdirAll(colocated, 0o750); mkErr != nil {
		t.Fatalf("mkdir: %v", mkErr)
	}
	if spec.IsSpecPath(dir) {
		t.Fatalf("IsSpecPath should be false before writing .choreo files")
	}
	specPath := filepath.Join(colocated, "ordering.choreo")
	if wErr := os.WriteFile(specPath, formatted, 0o600); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}
	if !spec.IsSpecPath(dir) || !spec.IsSpecPath(specPath) {
		t.Fatal("IsSpecPath should detect both directory and file")
	}

	ws, diags, loadErr := spec.LoadPath(dir)
	if loadErr != nil || len(diags) > 0 {
		t.Fatalf("LoadPath failed: err=%v diags=%+v", loadErr, diags)
	}
	if len(ws.Contexts) != 1 || ws.Contexts["ordering"] == nil {
		t.Fatalf("expected merged ordering context, got %+v", ws.Contexts)
	}
	snap, compErr := spec.CompileSnapshot(ws)
	if compErr != nil {
		t.Fatalf("CompileSnapshot: %v", compErr)
	}
	if len(snap.Nodes) < 5 || len(snap.Flows) != 1 {
		t.Fatalf("unexpected snapshot compiled from spec: nodes=%d flows=%d", len(snap.Nodes), len(snap.Flows))
	}
}

func TestParseFile_ErrorRecovery(t *testing.T) {
	t.Parallel()

	bad := `
context ordering {
  command Broken {
    unknown_field 123
  }
  event StillParsed v1
}
`
	f, diags := spec.ParseFile("bad.choreo", []byte(bad))
	if len(diags) == 0 {
		t.Fatal("expected parse diagnostic for unknown_field")
	}
	if len(f.Contexts) != 1 || len(f.Contexts[0].Events) != 1 || f.Contexts[0].Events[0].Name != "StillParsed" {
		t.Fatalf("expected recovery to parse StillParsed event, got %+v", f.Contexts)
	}
}

func TestVerify_ConformanceAndDriftDetection(t *testing.T) {
	t.Parallel()

	src := `
context ordering {
  projection order_summaries {
    table "ordering.order_summaries"
  }
  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }
  event OrderPlaced v1
  command PlaceOrder public {
    rejects "empty order"
    emits OrderPlaced
  }
  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

context payments {
  command CollectPayment {
    emits PaymentCaptured
  }
  event PaymentCaptured v1
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches CollectPayment
    }
  }
}

scenario "happy-order" {
  flow ordering.PlaceOrder -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured
    publishes ordering.integration.order_placed.v1
  }
}
`
	f, diags := spec.ParseFile("sys.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("parse errors: %+v", diags)
	}
	ws := spec.MergeFiles("", f)
	liveSnap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	report, err := spec.Verify(ws, liveSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK || len(report.Mismatches) != 0 {
		t.Fatalf("expected clean conformance, got %+v", report)
	}

	// Inject an undeclared node and an unknown event version into live snapshot.
	drifted := *liveSnap
	drifted.Nodes = append([]choreo.Node(nil), liveSnap.Nodes...)
	drifted.Nodes = append(drifted.Nodes, choreo.Node{
		ID:      "extra-1",
		TraceID: "trace-1",
		FlowKey: "happy-order",
		BC:      "ordering",
		Kind:    choreo.KindCommand,
		Name:    "SecretBackdoor",
	})
	for i := range drifted.Nodes {
		if drifted.Nodes[i].Kind == choreo.KindEvent && drifted.Nodes[i].Name == "OrderPlaced" {
			drifted.Nodes[i].Metadata = map[string]any{"eventVersion": 99}
		}
	}

	driftReport, err := spec.Verify(ws, &drifted, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify drift: %v", err)
	}
	if driftReport.OK {
		t.Fatal("expected Verify to report drift")
	}
	var sawUndeclared, sawVersion bool
	for _, mm := range driftReport.Mismatches {
		if mm.Kind == "undeclared-node" && strings.Contains(mm.Element, "SecretBackdoor") {
			sawUndeclared = true
		}
		if mm.Kind == "version-mismatch" {
			sawVersion = true
		}
	}
	if !sawUndeclared || !sawVersion {
		t.Fatalf("expected undeclared-node and version-mismatch, got %+v", driftReport.Mismatches)
	}
}

func TestParseFile_MalformedAndAdversarialInputsTerminateFast(t *testing.T) {
	t.Parallel()

	inputs := []struct {
		name string
		src  string
	}{
		{
			name: "fields_without_brace",
			src: `context a {
  event Ev v1 {
    fields 123
    aggregate Agg
  }
  contract a.ct.v1 {
    fields "oops"
  }
}`,
		},
		{
			name: "unterminated_context_before_next_context_and_scenario",
			src: `context a {
  command Cmd {
    rejects "err"
  }
context b {
  event Y v1 {
    fields {
      id: string @pii
    }
  }
}
scenario "s" {
  flow b.Cmd -> succeeded
}`,
		},
		{
			name: "stray_tokens_and_unterminated_fields",
			src: `context { } }}} @@@ ---
context c {
  event E v1 {
    fields {
      : string
      x :
      y: int @unknown
`,
		},
	}

	for _, tc := range inputs {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, diags := spec.ParseFile(tc.name+".choreo", []byte(tc.src))
			if f == nil {
				t.Fatal("ParseFile returned nil file")
			}
			if len(diags) == 0 || len(diags) > 256 {
				t.Fatalf("expected bounded non-empty diagnostics, got %d", len(diags))
			}
		})
	}
}

func TestActors_ParseFormatCompileAndVerify(t *testing.T) {
	t.Parallel()

	src := `// Domain roles
actor Customer
actor SupportAgent

context ordering {
  event OrderPlaced v1
  event OrderCanceled v1

  command PlaceOrder public by Customer {
    emits OrderPlaced
  }

  command CancelOrder public by Customer, SupportAgent {
    emits OrderCanceled
  }
}

scenario "customer-place" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
  }
}

scenario "agent-cancel" {
  flow ordering.CancelOrder by SupportAgent -> succeeded {
    reaches ordering.OrderCanceled
  }
}
`

	first, err := spec.FormatSource("actors.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource first pass: %v", err)
	}
	second, err := spec.FormatSource("actors.choreo", first)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("FormatSource with actors not idempotent:\n%s\n---\n%s", first, second)
	}
	if !strings.Contains(string(first), "command CancelOrder public by Customer, SupportAgent") {
		t.Fatalf("formatted output dropped command actors:\n%s", first)
	}

	f, diags := spec.ParseFile("actors.choreo", first)
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diags: %+v", diags)
	}
	ws := spec.MergeFiles("", f)

	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	report, err := spec.Verify(ws, compiled, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify compiled: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected compiled snapshot to conform cleanly, got %+v", report.Mismatches)
	}

	// Missing live actor (simulating bypassed edge auth) must fail Verify.
	missingActorSnap := *compiled
	missingActorSnap.Nodes = append([]choreo.Node(nil), compiled.Nodes...)
	missingActorSnap.Flows = append([]choreo.Flow(nil), compiled.Flows...)
	for i := range missingActorSnap.Nodes {
		if missingActorSnap.Nodes[i].Name == "PlaceOrder" {
			missingActorSnap.Nodes[i].Actor = ""
			missingActorSnap.Nodes[i].Actors = nil
		}
	}
	for i := range missingActorSnap.Flows {
		if missingActorSnap.Flows[i].Name == "PlaceOrder" {
			missingActorSnap.Flows[i].Actor = ""
		}
	}
	badReport, err := spec.Verify(ws, &missingActorSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify missing actor: %v", err)
	}
	if badReport.OK {
		t.Fatal("expected Verify failure when required command actor is missing")
	}

	// Wrong actor must fail both actor-mismatch and scenario-mismatch.
	wrongActorSnap := *compiled
	wrongActorSnap.Nodes = append([]choreo.Node(nil), compiled.Nodes...)
	wrongActorSnap.Flows = append([]choreo.Flow(nil), compiled.Flows...)
	for i := range wrongActorSnap.Nodes {
		if wrongActorSnap.Nodes[i].Name == "PlaceOrder" {
			wrongActorSnap.Nodes[i].Actor = "SupportAgent"
		}
	}
	for i := range wrongActorSnap.Flows {
		if wrongActorSnap.Flows[i].Name == "PlaceOrder" {
			wrongActorSnap.Flows[i].Actor = "SupportAgent"
		}
	}
	wrongReport, err := spec.Verify(ws, &wrongActorSnap, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify wrong actor: %v", err)
	}
	if wrongReport.OK {
		t.Fatal("expected Verify failure for undeclared/mismatched actor")
	}
}

func TestDiscoverFiles_SkipsZedGrammarsAndNestedGitRepos(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	realSpec := filepath.Join(root, "examples", "app", "specs", "payments", "payments.choreo")
	if err := os.MkdirAll(filepath.Dir(realSpec), 0o750); err != nil {
		t.Fatalf("mkdir real specs: %v", err)
	}
	content := []byte("context payments {\n  aggregate Payment\n}\n")
	if err := os.WriteFile(realSpec, content, 0o600); err != nil {
		t.Fatalf("write real spec: %v", err)
	}

	// Simulate Zed dev-extension grammar cache (extension.toml + grammars/choreo/.git clone).
	zedExtDir := filepath.Join(root, "editors", "zed")
	clonedSpec := filepath.Join(zedExtDir, "grammars", "choreo", "examples", "app", "specs", "payments.choreo")
	if err := os.MkdirAll(filepath.Dir(clonedSpec), 0o750); err != nil {
		t.Fatalf("mkdir zed clone: %v", err)
	}
	if err := os.WriteFile(filepath.Join(zedExtDir, "extension.toml"), []byte("id = \"test\"\n"), 0o600); err != nil {
		t.Fatalf("write extension.toml: %v", err)
	}
	if err := os.WriteFile(clonedSpec, content, 0o600); err != nil {
		t.Fatalf("write cloned spec: %v", err)
	}

	// Also simulate a nested standalone git checkout outside extension.toml.
	nestedRepoSpec := filepath.Join(root, "scratch", "other-repo", "specs", "payments.choreo")
	if err := os.MkdirAll(filepath.Join(root, "scratch", "other-repo", ".git"), 0o750); err != nil {
		t.Fatalf("mkdir nested .git: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(nestedRepoSpec), 0o750); err != nil {
		t.Fatalf("mkdir nested specs: %v", err)
	}
	if err := os.WriteFile(nestedRepoSpec, content, 0o600); err != nil {
		t.Fatalf("write nested spec: %v", err)
	}

	paths, _, err := spec.DiscoverFiles(root)
	if err != nil {
		t.Fatalf("DiscoverFiles(%s): %v", root, err)
	}
	if len(paths) != 1 || paths[0] != realSpec {
		t.Fatalf("expected only [%s], got %v", realSpec, paths)
	}
}
