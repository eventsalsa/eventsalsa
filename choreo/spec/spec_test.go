package spec_test

import (
	"bytes"
	"context"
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
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
    fields {
      order_id: string
      customer_id: string
    }
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
      customer_id: string
    }
  }

  command PlaceOrder {
    aggregate Order
    rejects "empty order"
    emits OrderPlaced
  }

  actor Customer {
    dispatches PlaceOrder
  }

  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

scenario "happy-order" {
  step ordering.PlaceOrder by Customer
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
	if isSpec, err := spec.IsSpecPath(dir); err != nil || isSpec {
		t.Fatalf("IsSpecPath should be (false, nil) before writing .choreo files, got (%t, %v)", isSpec, err)
	}
	specPath := filepath.Join(colocated, "ordering.choreo")
	if wErr := os.WriteFile(specPath, formatted, 0o600); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}
	if dirOK, dirErr := spec.IsSpecPath(dir); dirErr != nil || !dirOK {
		t.Fatalf("IsSpecPath(%q) = (%t, %v), want (true, nil)", dir, dirOK, dirErr)
	}
	if fileOK, fileErr := spec.IsSpecPath(specPath); fileErr != nil || !fileOK {
		t.Fatalf("IsSpecPath(%q) = (%t, %v), want (true, nil)", specPath, fileOK, fileErr)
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
  command PlaceOrder {
    rejects "empty order"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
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
  step ordering.PlaceOrder by Customer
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

	// BC-prefixed / ReadModel-only projection names fail exact matching.
	prefixed := *liveSnap
	prefixed.Nodes = append([]choreo.Node(nil), liveSnap.Nodes...)
	for i := range prefixed.Nodes {
		if prefixed.Nodes[i].Kind == choreo.KindProjection && prefixed.Nodes[i].Name == "order_summaries" {
			prefixed.Nodes[i].Name = "ordering.order_summaries"
			prefixed.Nodes[i].ReadModel = "order_summaries"
		}
	}
	prefixedRep, err := spec.Verify(ws, &prefixed, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("Verify prefixed projection: %v", err)
	}
	if prefixedRep.OK {
		t.Fatal("expected BC-prefixed / ReadModel-only projection name to fail exact matching")
	}
	var sawPrefixedUndeclared, sawMissingOrderSummaries bool
	for _, mm := range prefixedRep.Mismatches {
		if mm.Kind == "undeclared-node" && mm.Element == "ordering:projection:ordering.order_summaries" {
			sawPrefixedUndeclared = true
		}
		if mm.Kind == "missing-node" && mm.Element == "projection order_summaries" {
			sawMissingOrderSummaries = true
		}
	}
	if !sawPrefixedUndeclared || !sawMissingOrderSummaries {
		t.Fatalf("expected undeclared-node for ordering.order_summaries and missing-node for projection order_summaries, got %+v", prefixedRep.Mismatches)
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
      id: string @optional
    }
  }
}
scenario "s" {
  step b.Cmd by User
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
context ordering {
  event OrderPlaced v1
  event OrderCanceled v1

  command PlaceOrder {
    emits OrderPlaced
  }

  command CancelOrder {
    emits OrderCanceled
  }

  actor Customer {
    dispatches PlaceOrder, CancelOrder
  }

  actor SupportAgent {
    dispatches CancelOrder
  }
}

scenario "customer-place" {
  step ordering.PlaceOrder by Customer
}

scenario "agent-cancel" {
  step ordering.CancelOrder by SupportAgent
}

scenario "customer-cancel" {
  step ordering.CancelOrder by Customer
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
	if !strings.Contains(string(first), "dispatches PlaceOrder, CancelOrder") {
		t.Fatalf("formatted output dropped actor dispatches:\n%s", first)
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

func TestLoader_RejectsEmptyPaths(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "sample.choreo")
	if err := os.WriteFile(specPath, []byte("context ordering {}\n"), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	t.Chdir(dir)

	if ok, isErr := spec.IsSpecPath("."); isErr != nil || !ok {
		t.Fatalf("IsSpecPath(\".\") = (%t, %v), want (true, nil) when current directory contains a .choreo file", ok, isErr)
	}
	paths, rootDir, err := spec.DiscoverFiles(".")
	if err != nil || len(paths) != 1 || rootDir != "." {
		t.Fatalf("DiscoverFiles(\".\") = (%v, %q, %v), want 1 file rooted at \".\"", paths, rootDir, err)
	}

	missing := filepath.Join(dir, "does-not-exist")
	if ok, isErr := spec.IsSpecPath(missing); isErr != nil || ok {
		t.Fatalf("IsSpecPath(%q) = (%t, %v), want (false, nil)", missing, ok, isErr)
	}

	for _, target := range []string{"", " ", "\t\n"} {
		if ok, isErr := spec.IsSpecPath(target); isErr != nil || ok {
			t.Fatalf("IsSpecPath(%q) = (%t, %v), want (false, nil)", target, ok, isErr)
		}
		gotPaths, gotRoot, discErr := spec.DiscoverFiles(target)
		if discErr == nil || !strings.Contains(discErr.Error(), "empty target path") || len(gotPaths) != 0 || gotRoot != "" {
			t.Fatalf("DiscoverFiles(%q) = (%v, %q, %v), want empty target path error", target, gotPaths, gotRoot, discErr)
		}
		if _, _, loadErr := spec.LoadPath(target); loadErr == nil {
			t.Fatalf("LoadPath(%q) error = nil, want error", target)
		}
	}
}

func TestFields_CollectionOptionalTypesBlockCommentsAndFormat(t *testing.T) {
	t.Parallel()

	src := `/* Top-level multi-line
 * block comment before context
 */
context ordering {
  aggregate Order

  /* Contract block comment */
  contract ordering.integration.order_placed.v1 {
    fields {
      order_id: uuid
      customer_id: string
      email_token: string
      tags: [] string
      uuids: []uuid
      codes: list< int64 >
      items: array<string>
      note: string ?
      occurred_at: timestamp?
      promo: optional< string >
      opt_slice: optional< []string >
      nested: list< optional< string > >
      slice_opt: []string?
      list_opt_elem: list<string?>
      list_opt_wrap: list<string>?
      matrix: [][]string
      nickname: string @optional
      deleted_at: timestamp @nullable
      combined: optional<string> @optional @nullable
    }
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: uuid
      customer_id: string
      tags: []string
      codes: list<int64>
      items: array<string>
      note: string?
      promo: optional<string>
      opt_slice: optional<[]string>
      nested: list<optional<string>>
      slice_opt: []string?
      nickname: string @optional
      deleted_at: timestamp @nullable
    }
  }

  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}

scenario "place-order" {
  step ordering.PlaceOrder by Customer
}
`

	first, err := spec.FormatSource("fields.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource first pass: %v", err)
	}
	second, err := spec.FormatSource("fields.choreo", first)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("FormatSource not idempotent:\nfirst:\n%s\n---\nsecond:\n%s", first, second)
	}

	formattedStr := string(first)
	for _, want := range []string{
		"/* Top-level multi-line\n * block comment before context\n */",
		"  /* Contract block comment */",
		"tags: []string",
		"codes: list<int64>",
		"items: array<string>",
		"note: string?",
		"occurred_at: timestamp?",
		"promo: optional<string>",
		"opt_slice: optional<[]string>",
		"nested: list<optional<string>>",
		"slice_opt: []string?",
		"list_opt_elem: list<string?>",
		"list_opt_wrap: list<string>?",
		"matrix: [][]string",
		"nickname: string @optional",
		"deleted_at: timestamp @nullable",
		"combined: optional<string> @optional @nullable",
	} {
		if !strings.Contains(formattedStr, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, formattedStr)
		}
	}

	f, diags := spec.ParseFile("fields.choreo", first)
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	if len(f.Contexts) != 1 || len(f.Contexts[0].Contracts) != 1 || len(f.Contexts[0].Events) != 1 {
		t.Fatalf("unexpected AST structure: %+v", f.Contexts)
	}

	ctFields := f.Contexts[0].Contracts[0].Fields
	byName := make(map[string]spec.FieldDecl, len(ctFields))
	for i := range ctFields {
		byName[ctFields[i].Name] = ctFields[i]
	}

	wantTypes := map[string]string{
		"order_id":      "uuid",
		"customer_id":   "string",
		"email_token":   "string",
		"tags":          "[]string",
		"uuids":         "[]uuid",
		"codes":         "list<int64>",
		"items":         "array<string>",
		"note":          "string?",
		"occurred_at":   "timestamp?",
		"promo":         "optional<string>",
		"opt_slice":     "optional<[]string>",
		"nested":        "list<optional<string>>",
		"slice_opt":     "[]string?",
		"list_opt_elem": "list<string?>",
		"list_opt_wrap": "list<string>?",
		"matrix":        "[][]string",
		"nickname":      "string",
		"deleted_at":    "timestamp",
		"combined":      "optional<string>",
	}
	for name, wantType := range wantTypes {
		fd, ok := byName[name]
		if !ok {
			t.Fatalf("missing parsed field %q", name)
		}
		if fd.Type != wantType {
			t.Fatalf("field %q type = %q, want %q", name, fd.Type, wantType)
		}
	}

	if !byName["nickname"].Optional || byName["nickname"].Nullable {
		t.Fatalf("nickname flags mismatch: %+v", byName["nickname"])
	}
	if !byName["deleted_at"].Nullable || byName["deleted_at"].Optional {
		t.Fatalf("deleted_at flags mismatch: %+v", byName["deleted_at"])
	}
	comb := byName["combined"]
	if !comb.Optional || !comb.Nullable {
		t.Fatalf("combined flags mismatch: %+v", comb)
	}

	ws := spec.MergeFiles("", f)
	snap, compErr := spec.CompileSnapshot(ws)
	if compErr != nil {
		t.Fatalf("CompileSnapshot: %v", compErr)
	}
	rep, verErr := spec.Verify(ws, snap, spec.VerifyConfig{})
	if verErr != nil || !rep.OK {
		t.Fatalf("Verify failed: err=%v rep=%+v", verErr, rep)
	}
}

func TestFields_MalformedTypesBlockCommentsAndSpanAccuracy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "empty_slice",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: []\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "sized_or_nonempty_brackets",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: [string]\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "empty_list_generic",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: list<>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "empty_array_generic",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: array<>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "empty_optional_generic",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: optional<>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "unclosed_generic",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: list<string\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "unclosed_nested_generic",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: list<optional<string>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "extra_closing_angle",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: list<string>>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "bare_wrapper_keyword",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: optional\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "unsupported_generic_wrapper",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: map<string>\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "double_question",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: string??\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "trailing_tokens",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: list<string> extra\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "go_pointer_rejected",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: *string\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "go_dotted_type_rejected",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: time.Time\n      good: string\n    }\n  }\n}\n",
		},
		{
			name: "postfix_slice_rejected",
			src:  "context a {\n  event E v1 {\n    fields {\n      bad: string[]\n      good: string\n    }\n  }\n}\n",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, diags := spec.ParseFile(tc.name+".choreo", []byte(tc.src))
			if len(diags) == 0 {
				t.Fatalf("expected CHOREO001 diagnostic for %s, got none", tc.name)
			}
			for i := range diags {
				if diags[i].Code != "CHOREO001" {
					t.Fatalf("expected CHOREO001, got %+v", diags[i])
				}
			}
			// Recovery should still parse the subsequent valid `good: string` field.
			if len(f.Contexts) != 1 || len(f.Contexts[0].Events) != 1 {
				t.Fatalf("expected event recovery in %s, got %+v", tc.name, f.Contexts)
			}
			fields := f.Contexts[0].Events[0].Fields
			foundGood := false
			for i := range fields {
				if fields[i].Name == "good" && fields[i].Type == "string" {
					foundGood = true
				}
			}
			if !foundGood {
				t.Fatalf("expected recovery of good: string in %s, got fields %+v (diags=%+v)", tc.name, fields, diags)
			}
		})
	}

	// Verify line/column tracking across multi-line block comments and unterminated block comment error.
	withComment := "/* line 1\n   line 2 */\ncontext ordering {\n  /* mid */ unknown_top\n}\n"
	_, commentDiags := spec.ParseFile("comment_span.choreo", []byte(withComment))
	if len(commentDiags) != 1 {
		t.Fatalf("expected 1 diagnostic after block comments, got %+v", commentDiags)
	}
	sp := commentDiags[0].Span
	if sp.Start.Line != 4 || sp.Start.Column != 13 {
		t.Fatalf("unexpected span after block comments: got %d:%d, want 4:13", sp.Start.Line, sp.Start.Column)
	}

	_, unterminatedDiags := spec.ParseFile("unterminated.choreo", []byte("context a {}\n/* never closed\n"))
	if len(unterminatedDiags) != 1 || unterminatedDiags[0].Code != "CHOREO001" {
		t.Fatalf("expected CHOREO001 for unterminated block comment, got %+v", unterminatedDiags)
	}
}

func TestParseFile_RejectsRemovedEncryptionSyntax(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name: "crypto_shred",
			src: `context ordering {
  aggregate Order {
    crypto_shred customer_id
    snapshot every 5
  }
}
`,
			wantSub: "crypto_shred",
		},
		{
			name: "pii_attribute",
			src: `context ordering {
  event OrderPlaced v1 {
    fields {
      customer_id: string @pii
    }
  }
}
`,
			wantSub: "@pii",
		},
		{
			name: "blind_index_attribute",
			src: `context ordering {
  event OrderPlaced v1 {
    fields {
      email_hash: string @blind_index
    }
  }
}
`,
			wantSub: "@blind_index",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, diags := spec.ParseFile(tc.name+".choreo", []byte(tc.src))
			if f == nil {
				t.Fatal("ParseFile returned nil file")
			}
			if len(diags) != 1 {
				t.Fatalf("expected 1 diagnostic for removed %s syntax, got %+v", tc.name, diags)
			}
			if diags[0].Code != "CHOREO001" ||
				!strings.Contains(diags[0].Message, tc.wantSub) ||
				!strings.Contains(diags[0].Message, "@encrypt(erasable)") ||
				!strings.Contains(diags[0].Message, "@encrypt(rotatable)") {
				t.Fatalf("unexpected diagnostic for %s: %+v", tc.name, diags[0])
			}
		})
	}
}

func TestSpec_ExternalSystemsParseFormatCompileVerify(t *testing.T) {
	t.Parallel()

	src := `// Gateway actor and external provider
context payments {
  aggregate Payment

  event ChargeRequested v1 {
    aggregate Payment
  }

  event PaymentCaptured v1 {
    aggregate Payment
  }

  command InitiateCharge {
    aggregate Payment
    emits ChargeRequested
  }

  command HandleWebhook {
    aggregate Payment
    emits PaymentCaptured
  }

  actor Customer {
    dispatches InitiateCharge
  }

  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }

  policy PaymentGatewayPolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "card-payment" {
  step payments.InitiateCharge by Customer

  step payments.HandleWebhook from Stripe
}
`
	f, diags := spec.ParseFile("payments.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	fmt1, err := spec.FormatSource("payments.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource #1: %v", err)
	}
	fmt2, err := spec.FormatSource("payments.choreo", fmt1)
	if err != nil {
		t.Fatalf("FormatSource #2: %v", err)
	}
	if !bytes.Equal(fmt1, fmt2) {
		t.Fatalf("FormatSource not idempotent:\n--- #1 ---\n%s\n--- #2 ---\n%s", fmt1, fmt2)
	}
	if !strings.Contains(string(fmt1), "external Stripe") || !strings.Contains(string(fmt1), "// Gateway actor and external provider") {
		t.Fatalf("formatted spec dropped comment or external decl:\n%s", fmt1)
	}

	ws := spec.MergeFiles("", f)
	compiled, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	var sawExtNode, sawOutACL, sawInACL bool
	for _, n := range compiled.Nodes {
		switch n.Kind {
		case choreo.KindExternal:
			if n.Name == "Stripe" {
				sawExtNode = true
				if n.BC != "" || n.Contract != "" {
					t.Fatalf("unexpected compiled external node: %+v", n)
				}
			}
		case choreo.KindBoundary:
			if n.BoundaryRole == choreo.BoundaryOutboundACL && n.Name == "Stripe Charge ACL" {
				sawOutACL = true
				if n.Contract != "" || n.External != "Stripe" {
					t.Fatalf("unexpected outbound ACL: %+v", n)
				}
			}
			if n.BoundaryRole == choreo.BoundaryInboundACL && n.Name == "Stripe Webhook ACL" {
				sawInACL = true
				if n.Contract != "" || n.External != "Stripe" {
					t.Fatalf("unexpected inbound ACL: %+v", n)
				}
			}
		case choreo.KindCommand, choreo.KindEvent, choreo.KindPolicy, choreo.KindProjection:
		}
	}
	if !sawExtNode || !sawOutACL || !sawInACL {
		t.Fatalf("missing compiled external nodes (ext=%v out=%v in=%v)", sawExtNode, sawOutACL, sawInACL)
	}

	live := recordExternalPaymentsLiveSnapshot(t, false, false, "")
	report, err := spec.Verify(ws, live, spec.VerifyConfig{})
	if err != nil {
		t.Fatalf("spec.Verify: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected spec.Verify to pass, got mismatches: %+v", report.Mismatches)
	}
}

func TestSpec_ExternalSystemsVerifyMismatches(t *testing.T) {
	t.Parallel()

	src := `context payments {
  aggregate Payment
  event ChargeRequested v1 {
    aggregate Payment
  }
  event PaymentCaptured v1 {
    aggregate Payment
  }
  command InitiateCharge {
    aggregate Payment
    emits ChargeRequested
  }
  command HandleWebhook {
    aggregate Payment
    emits PaymentCaptured
  }
  actor Customer {
    dispatches InitiateCharge
  }
  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
  policy PaymentGatewayPolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "card-payment" {
  step payments.InitiateCharge by Customer
  step payments.HandleWebhook from Stripe
}
`
	f, diags := spec.ParseFile("payments.choreo", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("parse: %+v", diags)
	}
	ws := spec.MergeFiles("", f)

	t.Run("missing_external_call", func(t *testing.T) {
		t.Parallel()
		live := recordExternalPaymentsLiveSnapshot(t, true, false, "")
		report, err := spec.Verify(ws, live, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("spec.Verify: %v", err)
		}
		if report.OK {
			t.Fatal("expected Verify failure when outbound external call is missing")
		}
		var sawScenarioMismatch bool
		for _, m := range report.Mismatches {
			if m.Kind == "scenario-mismatch" && strings.Contains(m.Detail, "bnd:payments:outbound-acl:ext:Stripe") {
				sawScenarioMismatch = true
			}
		}
		if !sawScenarioMismatch {
			t.Fatalf("expected scenario-mismatch for missing outbound Stripe call, got %+v", report.Mismatches)
		}
	})

	t.Run("wrong_inbound_external_source", func(t *testing.T) {
		t.Parallel()
		live := recordExternalPaymentsLiveSnapshot(t, false, false, "Adyen")
		report, err := spec.Verify(ws, live, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("spec.Verify: %v", err)
		}
		if report.OK {
			t.Fatal("expected Verify failure for wrong inbound external source")
		}
		var sawExtMismatch bool
		for _, m := range report.Mismatches {
			if m.Kind == "external-mismatch" {
				sawExtMismatch = true
			}
		}
		if !sawExtMismatch {
			t.Fatalf("expected external-mismatch mismatch, got %+v", report.Mismatches)
		}
	})

	t.Run("direct_command_to_external_bypassing_policy", func(t *testing.T) {
		t.Parallel()
		live := recordExternalPaymentsLiveSnapshot(t, false, true, "")
		report, err := spec.Verify(ws, live, spec.VerifyConfig{})
		if err != nil {
			t.Fatalf("spec.Verify: %v", err)
		}
		if report.OK {
			t.Fatal("expected Verify failure when command calls external directly")
		}
		var sawUndeclaredEdge bool
		for _, m := range report.Mismatches {
			if m.Kind == "undeclared-edge" {
				sawUndeclaredEdge = true
			}
		}
		if !sawUndeclaredEdge {
			t.Fatalf("expected undeclared-edge mismatch, got %+v", report.Mismatches)
		}
	})
}

func recordExternalPaymentsLiveSnapshot(
	t *testing.T,
	skipOutboundExternal bool,
	directCommandCall bool,
	overrideInboundExternal string,
) *choreo.Snapshot {
	t.Helper()

	rec, recErr := choreo.NewRecorder()

	if recErr != nil {

		t.Fatalf("NewRecorder: %v", recErr)

	}
	bc := rec.BoundedContext("payments")
	ext := rec.BoundedContext("")

	ctxOut := choreo.WithFlowKey(context.Background(), "card-payment")
	if err := bc.RunInStep(ctxOut, &choreo.Step{
		Kind:  choreo.KindCommand,
		Name:  "InitiateCharge",
		Actor: "Customer",
	}, func(cmdCtx context.Context) error {
		if directCommandCall {
			ext.RecordStep(cmdCtx, &choreo.Step{
				Kind:     choreo.KindExternal,
				Name:     "Stripe",
				External: "Stripe",
			})
		}
		evCtx, _ := bc.RecordStepCtx(cmdCtx, &choreo.Step{
			Kind: choreo.KindEvent,
			Name: "ChargeRequested",
			Metadata: map[string]any{
				"eventVersion": 1,
			},
		})
		polCtx, _ := bc.RecordStepCtx(evCtx, &choreo.Step{
			Kind: choreo.KindPolicy,
			Name: "PaymentGatewayPolicy",
		})
		if !skipOutboundExternal {
			aclCtx, _ := bc.RecordStepCtx(polCtx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         "Stripe Charge ACL",
				External:     "Stripe",
			})
			ext.RecordStep(aclCtx, &choreo.Step{
				Kind:     choreo.KindExternal,
				Name:     "Stripe",
				External: "Stripe",
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("InitiateCharge RunInStep: %v", err)
	}

	inboundExt := "Stripe"
	if overrideInboundExternal != "" {
		inboundExt = overrideInboundExternal
	}
	ctxIn := choreo.WithFlowKey(context.Background(), "card-payment")
	if err := ext.RunInStep(ctxIn, &choreo.Step{
		Kind:     choreo.KindExternal,
		Name:     "Stripe",
		External: "Stripe",
	}, func(extCtx context.Context) error {
		inACL, _ := bc.RecordStepCtx(extCtx, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryInboundACL,
			Name:         "Stripe Webhook ACL",
			External:     inboundExt,
		})
		cmdCtx, _ := bc.RecordStepCtx(inACL, &choreo.Step{
			Kind:     choreo.KindCommand,
			Name:     "HandleWebhook",
			External: inboundExt,
		})
		bc.RecordStep(cmdCtx, &choreo.Step{
			Kind: choreo.KindEvent,
			Name: "PaymentCaptured",
			Metadata: map[string]any{
				"eventVersion": 1,
			},
		})
		return nil
	}); err != nil {
		t.Fatalf("HandleWebhook RunInStep: %v", err)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("rec.Compile: %v", err)
	}
	return snap
}

func TestFields_EncryptParseFormatAndAST(t *testing.T) {
	t.Parallel()

	src := `context accounts {
  contract accounts.integration.account_created.v1 {
    fields {
      account_id: uuid
      tenant_id: string
      api_token: string @optional @encrypt( rotatable , by : tenant_id )
      recovery_codes: []string? @nullable @encrypt(rotatable)
    }
  }

  event AccountCreated v1 frozen {
    fields {
      account_id: uuid
      email: string @encrypt(erasable)
      phone: string? @optional @encrypt( erasable , by : account_id ) @nullable
      webhook_secret: optional<string> @encrypt(rotatable)
    }
  }
}
`

	first, err := spec.FormatSource("encrypt.choreo", []byte(src))
	if err != nil {
		t.Fatalf("FormatSource first pass: %v", err)
	}
	second, err := spec.FormatSource("encrypt.choreo", first)
	if err != nil {
		t.Fatalf("FormatSource second pass: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("FormatSource not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	formatted := string(first)
	for _, want := range []string{
		"api_token: string @encrypt(rotatable, by: tenant_id) @optional",
		"recovery_codes: []string? @encrypt(rotatable) @nullable",
		"email: string @encrypt(erasable)",
		"phone: string? @encrypt(erasable, by: account_id) @optional @nullable",
		"webhook_secret: optional<string> @encrypt(rotatable)",
	} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, formatted)
		}
	}

	f, diags := spec.ParseFile("encrypt.choreo", first)
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %+v", diags)
	}
	ctFields := f.Contexts[0].Contracts[0].Fields
	if len(ctFields) != 4 {
		t.Fatalf("expected 4 contract fields, got %d", len(ctFields))
	}
	apiTok := ctFields[2]
	if apiTok.Encrypt == nil || apiTok.Encrypt.Lifecycle != spec.EncryptRotatable || apiTok.Encrypt.ByField != "tenant_id" || !apiTok.Optional {
		t.Fatalf("unexpected api_token encrypt AST: %+v", apiTok)
	}
	if apiTok.Encrypt.Span.Start.Line == 0 || apiTok.Encrypt.LifecycleSpan.Start.Line == 0 || apiTok.Encrypt.ByFieldSpan.Start.Line == 0 {
		t.Fatalf("expected populated spans on EncryptSpec: %+v", apiTok.Encrypt)
	}

	evFields := f.Contexts[0].Events[0].Fields
	if len(evFields) != 4 {
		t.Fatalf("expected 4 event fields, got %d", len(evFields))
	}
	email := evFields[1]
	if email.Encrypt == nil || email.Encrypt.Lifecycle != spec.EncryptErasable || email.Encrypt.ByField != "" {
		t.Fatalf("unexpected email encrypt AST: %+v", email)
	}
	if email.Encrypt.ByFieldSpan.Start.Line != 0 {
		t.Fatalf("expected zero ByFieldSpan when by: is omitted, got %+v", email.Encrypt.ByFieldSpan)
	}
	phone := evFields[2]
	if phone.Encrypt == nil || phone.Encrypt.Lifecycle != spec.EncryptErasable || phone.Encrypt.ByField != "account_id" || !phone.Optional || !phone.Nullable {
		t.Fatalf("unexpected phone encrypt AST: %+v", phone)
	}
}

func TestFields_EncryptSyntaxErrorsAndRecovery(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		line    string
		wantSub string
	}{
		{name: "bare_encrypt", line: "email: string @encrypt", wantSub: "@encrypt(erasable)"},
		{name: "bare_encrypt_before_optional", line: "email: string @encrypt @optional", wantSub: "@encrypt(erasable)"},
		{name: "bare_encrypt_trailing_ident", line: "email: string @encrypt erasable", wantSub: "@encrypt(erasable)"},
		{name: "empty_parens", line: "email: string @encrypt()", wantSub: "@encrypt(erasable)"},
		{name: "unknown_lifecycle", line: "email: string @encrypt(pii)", wantSub: "unknown @encrypt lifecycle"},
		{name: "non_ident_lifecycle", line: "email: string @encrypt(123)", wantSub: "expected @encrypt lifecycle"},
		{name: "missing_lifecycle_by_first", line: "email: string @encrypt(by: customer_id)", wantSub: "unknown @encrypt lifecycle"},
		{name: "trailing_comma", line: "email: string @encrypt(erasable,)", wantSub: "by: <field>"},
		{name: "wrong_clause_key", line: "email: string @encrypt(erasable, key: customer_id)", wantSub: "by: <field>"},
		{name: "missing_colon", line: "email: string @encrypt(erasable, by customer_id)", wantSub: "':'"},
		{name: "missing_field_name", line: "email: string @encrypt(erasable, by:)", wantSub: "field name"},
		{name: "non_ident_field_name", line: "email: string @encrypt(erasable, by: 123)", wantSub: "field name"},
		{name: "missing_comma", line: "email: string @encrypt(erasable by: customer_id)", wantSub: "expected ',' or ')'"},
		{name: "extra_clause_after_by", line: "email: string @encrypt(erasable, by: customer_id, extra)", wantSub: "expected ')'"},
		{name: "unterminated_paren", line: "email: string @encrypt(erasable", wantSub: "unterminated @encrypt"},
		{name: "unterminated_after_comma", line: "email: string @encrypt(erasable,", wantSub: "unterminated @encrypt"},
		{name: "unterminated_after_by_colon", line: "email: string @encrypt(erasable, by:", wantSub: "field name"},
		{name: "duplicate_encrypt", line: "email: string @encrypt(erasable) @encrypt(rotatable)", wantSub: "duplicate @encrypt"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := "context a {\n  event E v1 {\n    fields {\n      " + tc.line + "\n      good: string\n    }\n  }\n}\n"
			f, diags := spec.ParseFile(tc.name+".choreo", []byte(src))
			if len(diags) == 0 {
				t.Fatalf("expected CHOREO001 diagnostic for %q, got none", tc.line)
			}
			var matched bool
			for i := range diags {
				if diags[i].Code != "CHOREO001" {
					t.Fatalf("expected CHOREO001, got %+v", diags[i])
				}
				if strings.Contains(diags[i].Message, tc.wantSub) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("diagnostics %+v did not contain %q", diags, tc.wantSub)
			}
			if len(f.Contexts) != 1 || len(f.Contexts[0].Events) != 1 {
				t.Fatalf("expected event recovery for %s, got %+v", tc.name, f.Contexts)
			}
			fields := f.Contexts[0].Events[0].Fields
			var foundGood bool
			for i := range fields {
				if fields[i].Name == "good" && fields[i].Type == "string" {
					foundGood = true
				}
			}
			if !foundGood {
				t.Fatalf("expected recovery of good: string in %s, got fields %+v", tc.name, fields)
			}
		})
	}
}

func TestParseFile_RejectsRemovedTriggerAndPublicSyntax(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name:    "top_level_actor",
			src:     "actor Customer\ncontext ordering {}\n",
			wantSub: "top-level actor declarations have been removed",
		},
		{
			name:    "top_level_external",
			src:     "external Stripe\ncontext payments {}\n",
			wantSub: "top-level external declarations have been removed",
		},
		{
			name:    "command_public_modifier",
			src:     "context ordering { command PlaceOrder public {} }\n",
			wantSub: "'public' has been removed",
		},
		{
			name:    "command_by_modifier",
			src:     "context ordering { command PlaceOrder by Customer {} }\n",
			wantSub: "'by' has been removed",
		},
		{
			name:    "command_from_modifier",
			src:     "context ordering { command Hook from Stripe via \"ACL\" {} }\n",
			wantSub: "'from' has been removed",
		},
		{
			name:    "command_public_property",
			src:     "context ordering { command PlaceOrder { public } }\n",
			wantSub: "'public' has been removed",
		},
		{
			name:    "actor_dispatches_via",
			src:     "context ordering { actor Customer { dispatches PlaceOrder via \"ACL\" } }\n",
			wantSub: "actor dispatches cannot declare 'via'",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, diags := spec.ParseFile(tc.name+".choreo", []byte(tc.src))
			if f == nil || len(diags) != 1 {
				t.Fatalf("expected exactly 1 CHOREO001 diagnostic for %s, got %+v", tc.name, diags)
			}
			if diags[0].Code != "CHOREO001" || !strings.Contains(diags[0].Message, tc.wantSub) {
				t.Fatalf("unexpected diagnostic for %s: %+v (want %q)", tc.name, diags[0], tc.wantSub)
			}
		})
	}
}

func TestIsSpecPathAndLoadOverlay_PropagatesWalkErrors(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permission checks are bypassed as root")
	}

	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o750); err != nil {
		t.Fatalf("mkdir locked: %v", err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatalf("chmod locked: %v", err)
	}
	t.Cleanup(func() {
		if chErr := os.Chmod(locked, 0o750); chErr != nil {
			t.Errorf("restore permissions on %s: %v", locked, chErr)
		}
	})

	if ok, err := spec.IsSpecPath(root); err == nil || ok {
		t.Fatalf("IsSpecPath(%q) = (%t, %v), want (false, walk error)", root, ok, err)
	}
	if _, _, err := spec.LoadOverlay(root, nil); err == nil {
		t.Fatalf("LoadOverlay(%q) error = nil, want walk error", root)
	}

	missing := filepath.Join(root, "does-not-exist")
	if ok, err := spec.IsSpecPath(missing); err != nil || ok {
		t.Fatalf("IsSpecPath(%q) = (%t, %v), want (false, nil)", missing, ok, err)
	}
	ws, diags, err := spec.LoadOverlay(missing, nil)
	if err != nil || ws == nil || len(diags) != 0 {
		t.Fatalf("LoadOverlay(%q) = (%v, %v, %v), want empty workspace with nil error", missing, ws, diags, err)
	}
}
