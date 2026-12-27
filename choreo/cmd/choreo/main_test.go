package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/lsp"
	"eventsalsa.dev/choreo/mcp"
	"eventsalsa.dev/choreo/spec"
)

func TestCLI_CompileRenderDiffCheckWorkflow(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	rawBaseDir := filepath.Join(tmp, "raw-base")
	rawHeadDir := filepath.Join(tmp, "raw-head")

	writeBase := func() {
		rec, recErr := choreo.NewRecorder()
		if recErr != nil {
			t.Fatalf("NewRecorder: %v", recErr)
		}
		ctx := choreo.WithFlowKey(context.Background(), "order-flow")
		rec.BoundedContext("ordering").RecordStep(ctx, &choreo.Step{
			StepID:       "b1",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Contract:     "ordering.legacy.v0",
			Name:         "LegacyOrderPlaced",
		})
		if err := rec.FlushRaw(rawBaseDir); err != nil {
			t.Fatalf("FlushRaw base: %v", err)
		}
	}

	writeHead := func() {
		rec, recErr := choreo.NewRecorder()
		if recErr != nil {
			t.Fatalf("NewRecorder: %v", recErr)
		}
		ctx := choreo.WithFlowKey(context.Background(), "order-flow")
		rec.BoundedContext("ordering").RecordStep(ctx, &choreo.Step{
			StepID:       "h1",
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryIntegrationEvent,
			Contract:     "ordering.integration.order_placed.v1",
			Name:         "OrderPlaced",
		})
		if err := rec.FlushRaw(rawHeadDir); err != nil {
			t.Fatalf("FlushRaw head: %v", err)
		}
	}

	writeBase()
	writeHead()

	baseJSON := filepath.Join(tmp, "base.json")
	headJSON := filepath.Join(tmp, "head.json")
	mapHTML := filepath.Join(tmp, "map.html")
	diffJSON := filepath.Join(tmp, "diff.json")
	diffHTML := filepath.Join(tmp, "diff.html")
	diffMD := filepath.Join(tmp, "pr.md")

	var out bytes.Buffer
	if err := run([]string{"compile", "-raw-dir", rawBaseDir, "-output", baseJSON}, &out); err != nil {
		t.Fatalf("compile base: %v", err)
	}
	if err := run([]string{"compile", "-raw-dir", rawHeadDir, "-output", headJSON}, &out); err != nil {
		t.Fatalf("compile head: %v", err)
	}
	if err := run([]string{"render", "-input", headJSON, "-output", mapHTML, "-bundle-assets=true"}, &out); err != nil {
		t.Fatalf("render: %v", err)
	}
	if err := run([]string{
		"diff",
		"-base", baseJSON,
		"-head", headJSON,
		"-base-ref", "main",
		"-head-ref", "feat/choreo",
		"-json-out", diffJSON,
		"-html-out", diffHTML,
		"-md-out", diffMD,
	}, &out); err != nil {
		t.Fatalf("diff: %v", err)
	}

	if err := run([]string{"check", "-diff", diffJSON, "-fail-on-removed-contracts"}, &out); err == nil {
		t.Fatal("expected check to fail on removed contract")
	}
	if err := run([]string{"check", "-diff", diffJSON}, &out); err != nil {
		t.Fatalf("expected relaxed check to pass, got: %v", err)
	}
	if !strings.Contains(out.String(), "Compiled") || !strings.Contains(out.String(), "Rendered choreography map") {
		t.Fatalf("unexpected CLI stdout:\n%s", out.String())
	}
}

func TestCLI_SpecFmtLintRenderDiffVerifyWorkflow(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specDir := filepath.Join(tmp, "specs")
	if err := os.MkdirAll(specDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	specFile := filepath.Join(specDir, "ordering.choreo")
	unformatted := `context ordering{projection order_summaries{table "ordering.order_summaries";on OrderPlaced}
contract ordering.integration.order_placed.v1
event OrderPlaced v1
command PlaceOrder{rejects "empty order";emits OrderPlaced}
actor Customer{dispatches PlaceOrder}
on OrderPlaced{publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"}
}
scenario "happy-order"{step ordering.PlaceOrder by Customer}
`
	if err := os.WriteFile(specFile, []byte(unformatted), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"fmt", "-check", specDir}, &out); err == nil {
		t.Fatal("expected fmt -check to fail on unformatted spec")
	}
	if err := run([]string{"fmt", "-w", specDir}, &out); err != nil {
		t.Fatalf("fmt -w: %v", err)
	}
	if err := run([]string{"fmt", "-check", specDir}, &out); err != nil {
		t.Fatalf("fmt -check after -w: %v", err)
	}
	if err := run([]string{"lint", "-strict", specDir}, &out); err != nil {
		t.Fatalf("lint -strict: %v\n%s", err, out.String())
	}

	previewHTML := filepath.Join(tmp, "spec-map.html")
	if err := run([]string{"render", "-input", specDir, "-output", previewHTML, "-theme", "stickies-light"}, &out); err != nil {
		t.Fatalf("render from spec dir: %v", err)
	}
	previewRaw, readErr := os.ReadFile(previewHTML)
	if readErr != nil || !strings.Contains(string(previewRaw), `data-theme="stickies-light"`) {
		t.Fatalf("expected stickies-light theme in rendered HTML %s", previewHTML)
	}
	diffHTML := filepath.Join(tmp, "spec-diff.html")
	if err := run([]string{"diff", "-base", specDir, "-head", specDir, "-html-out", diffHTML, "-theme", "system"}, &out); err != nil {
		t.Fatalf("diff specs: %v", err)
	}
	diffRaw, readDiffErr := os.ReadFile(diffHTML)
	if readDiffErr != nil || !strings.Contains(string(diffRaw), `data-theme-mode="system"`) {
		t.Fatalf("expected system theme mode in diff HTML %s", diffHTML)
	}
	if err := run([]string{"render", "-input", specDir, "-output", previewHTML, "-theme", "invalid-theme"}, &out); err == nil {
		t.Fatal("expected render to fail on invalid -theme value")
	}

	tracePathForVerify := filepath.Join(tmp, "compiled-spec-trace.json")
	if err := run([]string{"render", "-input", specDir, "-output", previewHTML, "-theme", "stickies-light"}, &out); err != nil {
		t.Fatalf("render from spec dir: %v", err)
	}
	specWS, _, err := spec.LoadPath(specDir)
	if err != nil {
		t.Fatalf("LoadPath specDir: %v", err)
	}
	specSnap, err := spec.CompileSnapshot(specWS)
	if err != nil {
		t.Fatalf("CompileSnapshot specDir: %v", err)
	}
	if err := choreo.WriteSnapshotFile(tracePathForVerify, specSnap); err != nil {
		t.Fatalf("WriteSnapshotFile tracePathForVerify: %v", err)
	}
	if err := run([]string{"verify", "-spec", specDir, "-trace", tracePathForVerify}, &out); err != nil {
		t.Fatalf("verify spec conformance: %v\n%s", err, out.String())
	}
}

func TestCLI_ExternalSystemsCompileVerifyDiffRenderE2E(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specDir := filepath.Join(tmp, "specs")
	if err := os.MkdirAll(specDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	specSrc := `context payments {
  aggregate Payment

  event ChargeRequested v1 {
    aggregate Payment
  }

  event PaymentCaptured v1 {
    aggregate Payment
  }

  command RequestCharge {
    aggregate Payment
    emits ChargeRequested
  }

  command HandleStripeWebhook {
    aggregate Payment
    emits PaymentCaptured
  }

  actor Customer {
    dispatches RequestCharge
  }

  external Stripe {
    dispatches HandleStripeWebhook via "Stripe Webhook ACL"
  }

  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
}

scenario "card-flow" {
  step payments.RequestCharge by Customer
  step payments.HandleStripeWebhook from Stripe
}
`
	specPath := filepath.Join(specDir, "payments.choreo")
	if err := os.WriteFile(specPath, []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"fmt", "-check", specPath}, &out); err != nil {
		t.Fatalf("fmt -check: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"lint", "-strict", specDir}, &out); err != nil {
		t.Fatalf("lint -strict: %v\n%s", err, out.String())
	}

	rawDir := filepath.Join(tmp, "raw")
	rec, recErr := choreo.NewRecorder()
	if recErr != nil {
		t.Fatalf("NewRecorder: %v", recErr)
	}
	pay := rec.BoundedContext("payments")
	ext := rec.BoundedContext("")

	// Flow 1: Customer -> RequestCharge -> ChargeRequested -> ChargePolicy -> Outbound ACL -> Stripe
	cCtx := choreo.WithFlowKey(t.Context(), "card-flow")
	err := pay.RunInStep(cCtx, &choreo.Step{
		Kind:  choreo.KindCommand,
		Name:  "RequestCharge",
		Actor: "Customer",
	}, func(ctx context.Context) error {
		eCtx, _ := pay.RecordStepCtx(ctx, &choreo.Step{Kind: choreo.KindEvent, Name: "ChargeRequested", Metadata: map[string]any{"eventVersion": 1}})
		pCtx, _ := pay.RecordStepCtx(eCtx, &choreo.Step{Kind: choreo.KindPolicy, Name: "ChargePolicy"})
		aCtx, _ := pay.RecordStepCtx(pCtx, &choreo.Step{
			Kind:         choreo.KindBoundary,
			BoundaryRole: choreo.BoundaryOutboundACL,
			Name:         "Stripe Charge ACL",
			External:     "Stripe",
		})
		return ext.RunInStep(aCtx, &choreo.Step{Kind: choreo.KindExternal, Name: "Stripe"}, func(context.Context) error {
			return nil
		})
	})
	if err != nil {
		t.Fatalf("record flow 1: %v", err)
	}

	// Flow 2: Stripe -> Inbound ACL -> HandleStripeWebhook -> PaymentCaptured
	wCtx := choreo.WithFlowKey(t.Context(), "card-flow")
	extCtx, _ := ext.RecordStepCtx(wCtx, &choreo.Step{Kind: choreo.KindExternal, Name: "Stripe"})
	inCtx, _ := pay.RecordStepCtx(extCtx, &choreo.Step{
		Kind:         choreo.KindBoundary,
		BoundaryRole: choreo.BoundaryInboundACL,
		Name:         "Stripe Webhook ACL",
		External:     "Stripe",
	})
	cmdCtx, _ := pay.RecordStepCtx(inCtx, &choreo.Step{
		Kind:     choreo.KindCommand,
		Name:     "HandleStripeWebhook",
		External: "Stripe",
	})
	_, _ = pay.RecordStepCtx(cmdCtx, &choreo.Step{Kind: choreo.KindEvent, Name: "PaymentCaptured", Metadata: map[string]any{"eventVersion": 1}})

	if flushErr := rec.FlushRaw(rawDir); flushErr != nil {
		t.Fatalf("FlushRaw: %v", flushErr)
	}

	tracePath := filepath.Join(tmp, "trace.json")
	out.Reset()
	if err := run([]string{"compile", "-raw-dir", rawDir, "-output", tracePath}, &out); err != nil {
		t.Fatalf("compile: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"verify", "-spec", specDir, "-trace", tracePath}, &out); err != nil {
		t.Fatalf("verify: %v\n%s", err, out.String())
	}

	diffJSON := filepath.Join(tmp, "diff.json")
	htmlOut := filepath.Join(tmp, "map.html")
	out.Reset()
	if err := run([]string{"diff", "-base", specDir, "-head", tracePath, "-json-out", diffJSON}, &out); err != nil {
		t.Fatalf("diff: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"check", "-diff", diffJSON, "-fail-on-removed-contracts"}, &out); err != nil {
		t.Fatalf("check: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"render", "-input", tracePath, "-output", htmlOut, "-bundle-assets=true"}, &out); err != nil {
		t.Fatalf("render: %v\n%s", err, out.String())
	}
	rendered, readErr := os.ReadFile(htmlOut)
	if readErr != nil || !strings.Contains(string(rendered), `data-legend-kind="external"`) {
		t.Fatalf("rendered HTML missing external legend/data")
	}
}

func TestCLI_CheckAllowsDeprecatedContractsWithSpec(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Legacy", Contract: "ordering.integration.legacy.v1", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize base: %v", err)
	}
	head, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize head: %v", err)
	}
	d, err := diff.Compare(base, head)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	diffPath := filepath.Join(tmp, "diff.json")
	if wErr := diff.WriteDiffFile(diffPath, d); wErr != nil {
		t.Fatalf("WriteDiffFile: %v", wErr)
	}

	specPath := filepath.Join(tmp, "ordering.choreo")
	if wErr := os.WriteFile(specPath, []byte(`
context ordering {
  contract ordering.integration.legacy.v1 deprecated
  command Place {}
}
`), 0o600); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}

	var out bytes.Buffer
	if err := run([]string{"check", "-diff", diffPath, "-fail-on-removed-contracts"}, &out); err == nil {
		t.Fatal("expected check without -spec to fail on removed contract")
	}
	out.Reset()
	if err := run([]string{"check", "-diff", diffPath, "-spec", specPath, "-fail-on-removed-contracts"}, &out); err != nil {
		t.Fatalf("expected check with -spec deprecated tombstone to pass, got %v", err)
	}
	out.Reset()
	if err := run([]string{"check", "-diff", diffPath, "-spec", specPath, "-fail-on-removed-nodes"}, &out); err == nil {
		t.Fatal("expected -fail-on-removed-nodes to still fail on removed deprecated contract node")
	}

	// Directory spec with multiple files: deprecated tombstone passes, active removal still fails.
	specDir := filepath.Join(tmp, "specs")
	if mkErr := os.MkdirAll(specDir, 0o750); mkErr != nil {
		t.Fatalf("mkdir specs: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(specDir, "ordering.choreo"), []byte(`
context ordering {
  contract ordering.integration.legacy.v1 deprecated
  contract ordering.integration.active.v1
  command Place {}
}
`), 0o600); wErr != nil {
		t.Fatalf("write ordering.choreo: %v", wErr)
	}
	if wErr := os.WriteFile(filepath.Join(specDir, "billing.choreo"), []byte(`
context billing {
  contract billing.integration.invoice.v1
}
`), 0o600); wErr != nil {
		t.Fatalf("write billing.choreo: %v", wErr)
	}
	out.Reset()
	if err := run([]string{"check", "-diff", diffPath, "-spec", specDir, "-fail-on-removed-contracts"}, &out); err != nil {
		t.Fatalf("expected check with -spec dir tombstone to pass, got %v", err)
	}

	baseActive, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "Place", Outcome: choreo.OutcomeSucceeded},
		{ID: "b1", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Legacy", Contract: "ordering.integration.legacy.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "b2", ParentID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "Active", Contract: "ordering.integration.active.v1", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize baseActive: %v", err)
	}
	dMixed, err := diff.Compare(baseActive, head)
	if err != nil {
		t.Fatalf("Compare mixed: %v", err)
	}
	mixedPath := filepath.Join(tmp, "diff-mixed.json")
	if wErr := diff.WriteDiffFile(mixedPath, dMixed); wErr != nil {
		t.Fatalf("WriteDiffFile mixed: %v", wErr)
	}
	out.Reset()
	mixedErr := run([]string{"check", "-diff", mixedPath, "-spec", specDir, "-fail-on-removed-contracts"}, &out)
	if mixedErr == nil {
		t.Fatal("expected check to fail when non-deprecated contract is removed alongside deprecated one")
	}
	if !strings.Contains(mixedErr.Error(), "ordering.integration.active.v1") || strings.Contains(mixedErr.Error(), "ordering.integration.legacy.v1") {
		t.Fatalf("expected error to name only active contract, got %v", mixedErr)
	}

	if err := run([]string{"check", "-diff", diffPath, "-spec", filepath.Join(tmp, "does-not-exist"), "-fail-on-removed-contracts"}, &out); err == nil {
		t.Fatal("expected check with missing -spec path to error")
	}

	badSpec := filepath.Join(tmp, "bad.choreo")
	if wErr := os.WriteFile(badSpec, []byte("context {"), 0o600); wErr != nil {
		t.Fatalf("write bad spec: %v", wErr)
	}
	if err := run([]string{"check", "-diff", diffPath, "-spec", badSpec, "-fail-on-removed-contracts"}, &out); err == nil {
		t.Fatal("expected check with invalid -spec to error")
	}
}

func TestCLI_CheckHelpAndDiffFlagHints(t *testing.T) {
	t.Parallel()

	var helpOut bytes.Buffer
	if err := run([]string{"check", "-h"}, &helpOut); err != nil {
		t.Fatalf("check -h: %v", err)
	}
	gotHelp := helpOut.String()
	for _, want := range []string{
		"Usage: choreo check -diff <diff.json> [-spec <path>] [flags]",
		"choreo diff -base <base> -head <head> -json-out diff.json",
		"choreo check -diff diff.json",
	} {
		if !strings.Contains(gotHelp, want) {
			t.Fatalf("check -h missing %q in:\n%s", want, gotHelp)
		}
	}

	for _, args := range [][]string{
		{"check", "-base", "base.json"},
		{"check", "--base=base.json"},
		{"check", "-head", "head.json"},
	} {
		var out bytes.Buffer
		err := run(args, &out)
		if err == nil {
			t.Fatalf("expected error for %v", args)
		}
		if !strings.Contains(err.Error(), "choreo diff -base <base> -head <head> -json-out diff.json") ||
			!strings.Contains(err.Error(), "choreo check -diff diff.json") {
			t.Fatalf("run(%v) error missing two-step hint: %v", args, err)
		}
	}

	var otherOut bytes.Buffer
	otherErr := run([]string{"check", "-baseline", "base.json"}, &otherOut)
	if otherErr == nil {
		t.Fatal("expected error for unknown -baseline flag")
	}
	if strings.Contains(otherErr.Error(), "hint:") {
		t.Fatalf("unexpected diff hint for unrelated flag -baseline: %v", otherErr)
	}
}

func TestCLI_LSPInitializeShutdownExit(t *testing.T) {
	t.Parallel()

	var stdinBuf bytes.Buffer
	writeRPC := func(payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal rpc: %v", err)
		}
		if wErr := lsp.WriteMessage(&stdinBuf, raw); wErr != nil {
			t.Fatalf("WriteMessage: %v", wErr)
		}
	}
	writeRPC(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	writeRPC(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"})
	writeRPC(map[string]any{"jsonrpc": "2.0", "method": "exit"})

	var stdoutBuf bytes.Buffer
	if err := runLSP(nil, &stdinBuf, &stdoutBuf); err != nil {
		t.Fatalf("runLSP failed: %v", err)
	}

	r := bufio.NewReader(&stdoutBuf)
	first, err := lsp.ReadMessage(r)
	if err != nil {
		t.Fatalf("ReadMessage init: %v", err)
	}
	if !strings.Contains(string(first), `"choreo-lsp"`) {
		t.Fatalf("expected serverInfo choreo-lsp in response, got %s", first)
	}
}

func TestCLI_VersionAndLDFlags(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{"version"},
		{"-version"},
		{"--version"},
	} {
		var out bytes.Buffer
		if err := run(args, &out); err != nil {
			t.Fatalf("run(%v): %v", args, err)
		}
		if !strings.HasPrefix(out.String(), "choreo version ") {
			t.Fatalf("run(%v) = %q, want prefix 'choreo version '", args, out.String())
		}
	}

	var helpOut bytes.Buffer
	if err := run([]string{"version", "-h"}, &helpOut); err != nil {
		t.Fatalf("version -h: %v", err)
	}
	if !strings.Contains(helpOut.String(), "Usage: choreo version") {
		t.Fatalf("unexpected version -h output: %q", helpOut.String())
	}

	var errOut bytes.Buffer
	if err := run([]string{"version", "extra"}, &errOut); err == nil {
		t.Fatal("expected error for unexpected positional arg to version")
	}

	got := formatVersion("0.0.8", "abc1234", "2026-12-15T16:30:00Z", &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.1"},
	})
	if got != "choreo version 0.0.8 (commit abc1234, built 2026-12-15T16:30:00Z)" {
		t.Fatalf("formatVersion explicit = %q", got)
	}

	fallback := formatVersion("dev", "", "", &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.9"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.time", Value: "2026-12-15T17:00:00Z"},
		},
	})
	if fallback != "choreo version 0.0.9 (commit deadbeef, built 2026-12-15T17:00:00Z)" {
		t.Fatalf("formatVersion fallback = %q", fallback)
	}

	devel := formatVersion("dev", "", "", &debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
	})
	if devel != "choreo version dev" {
		t.Fatalf("formatVersion devel = %q", devel)
	}

	if testing.Short() {
		return
	}
	bin := filepath.Join(t.TempDir(), "choreo")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	ldflags := "-s -w -X main.version=1.2.3 -X main.commit=cafebabe -X main.date=2026-12-15T18:00:00Z"
	buildCmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags", ldflags, "-o", bin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -ldflags: %v\n%s", err, out)
	}
	runCmd := exec.CommandContext(t.Context(), bin, "--version")
	out, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v\n%s", bin, err, out)
	}
	want := "choreo version 1.2.3 (commit cafebabe, built 2026-12-15T18:00:00Z)"
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("built binary --version = %q, want %q", strings.TrimSpace(string(out)), want)
	}
}

func TestCLI_AllSubcommandsSupportHelpFlag(t *testing.T) {
	t.Parallel()

	subcommands := []struct {
		name        string
		wantUsage   string
		wantFlagOpt string
	}{
		{name: "version", wantUsage: "Usage: choreo version"},
		{name: "lsp", wantUsage: "Usage: choreo lsp"},
		{name: "mcp", wantUsage: "Usage: choreo mcp", wantFlagOpt: "-cdn-assets"},
		{name: "compile", wantUsage: "Usage: choreo compile", wantFlagOpt: "-raw-dir"},
		{name: "render", wantUsage: "Usage: choreo render", wantFlagOpt: ".choreo spec path"},
		{name: "diff", wantUsage: "Usage: choreo diff", wantFlagOpt: ".choreo spec path"},
		{name: "check", wantUsage: "Usage: choreo check", wantFlagOpt: "-fail-on-removed-contracts"},
		{name: "fmt", wantUsage: "Usage: choreo fmt", wantFlagOpt: "-check"},
		{name: "lint", wantUsage: "Usage: choreo lint", wantFlagOpt: "-strict"},
		{name: "verify", wantUsage: "Usage: choreo verify", wantFlagOpt: "-trace"},
	}

	for _, tc := range subcommands {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if err := run([]string{tc.name, "-h"}, &out); err != nil {
				t.Fatalf("%s -h returned error: %v", tc.name, err)
			}
			got := out.String()
			if !strings.Contains(got, tc.wantUsage) {
				t.Fatalf("%s -h missing %q in %q", tc.name, tc.wantUsage, got)
			}
			if tc.wantFlagOpt != "" && !strings.Contains(got, tc.wantFlagOpt) {
				t.Fatalf("%s -h missing flag %q in:\n%s", tc.name, tc.wantFlagOpt, got)
			}
		})
	}
}

func TestCLI_EncryptSpecFmtAndLint(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	baseDir := filepath.Join(tmp, "base")
	headDir := filepath.Join(tmp, "head")
	for _, dir := range []string{baseDir, headDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	baseSrc := `context accounts {
  contract accounts.integration.account_created.v1 {
    fields {
      account_id: uuid
      api_token: string @encrypt(rotatable, by: account_id)
    }
  }

  event AccountCreated v1 frozen {
    fields {
      account_id: uuid
      email: string @encrypt(erasable, by: account_id)
    }
  }

  command CreateAccount {
    emits AccountCreated
  }

  actor Admin {
    dispatches CreateAccount
  }

  on AccountCreated {
    publishes accounts.integration.account_created.v1 via "AccountCreated Outbound ACL"
  }
}
`
	if err := os.WriteFile(filepath.Join(baseDir, "accounts.choreo"), []byte(baseSrc), 0o600); err != nil {
		t.Fatalf("write base spec: %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"fmt", "-check", baseDir}, &out); err != nil {
		t.Fatalf("fmt -check clean @encrypt spec: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run([]string{"lint", "-strict", "-base", baseDir, baseDir}, &out); err != nil {
		t.Fatalf("lint -strict clean @encrypt spec: %v\n%s", err, out.String())
	}

	// Contract with @encrypt(erasable) passes non-strict lint (CHOREO105 warning) and fails -strict.
	warnSrc := strings.Replace(baseSrc, "api_token: string @encrypt(rotatable, by: account_id)", "email: string @encrypt(erasable, by: account_id)", 1)
	if err := os.WriteFile(filepath.Join(headDir, "accounts.choreo"), []byte(warnSrc), 0o600); err != nil {
		t.Fatalf("write head spec: %v", err)
	}
	out.Reset()
	if err := run([]string{"lint", headDir}, &out); err != nil {
		t.Fatalf("expected non-strict lint to pass with CHOREO105 warning, got: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "CHOREO105") {
		t.Fatalf("expected CHOREO105 warning in lint stdout:\n%s", out.String())
	}
	out.Reset()
	if err := run([]string{"lint", "-strict", headDir}, &out); err == nil {
		t.Fatal("expected lint -strict to fail on CHOREO105 warning")
	}
}

func TestCLI_MCPStdioWorkflow(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specSrc := `context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`
	if err := os.WriteFile(filepath.Join(tmp, "ordering.choreo"), []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var in bytes.Buffer
	in.WriteString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{}}}` + "\n")
	in.WriteString(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	in.WriteString(`{"jsonrpc":"2.0","id":3,"method":"resources/list"}` + "\n")
	in.WriteString(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"choreo_lint","arguments":{"path":"ordering.choreo"}}}` + "\n")
	in.WriteString(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"choreo_render","arguments":{"path":"ordering.choreo","output_path":"out/map.html"}}}` + "\n")

	var out bytes.Buffer
	if err := runMCP([]string{"-root", tmp}, &in, &out); err != nil {
		t.Fatalf("runMCP: %v", err)
	}

	reader := bufio.NewReader(&out)
	count := 0
	for {
		line, err := mcp.ReadMessage(reader)
		if err != nil {
			break
		}
		var resp mcp.ResponseMessage
		if uErr := json.Unmarshal(line, &resp); uErr != nil {
			t.Fatalf("unmarshal mcp response: %v", uErr)
		}
		if resp.Error != nil {
			t.Fatalf("unexpected mcp error on response %d: %+v", count+1, resp.Error)
		}
		count++
	}
	if count != 5 {
		t.Fatalf("got %d mcp responses, want 5", count)
	}
	if _, err := os.Stat(filepath.Join(tmp, "out", "map.html")); err != nil {
		t.Fatalf("expected rendered HTML file: %v", err)
	}
}

func TestCLI_MCPSubprocessStdio(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping subprocess build in -short mode")
	}

	tmp := t.TempDir()
	specSrc := `context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    rejects "empty"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`
	if err := os.WriteFile(filepath.Join(tmp, "ordering.choreo"), []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	bin := filepath.Join(t.TempDir(), "choreo")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	buildCmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-s -w -X main.version=9.8.7", "-o", bin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	cmd := exec.CommandContext(t.Context(), bin, "mcp", "-root", tmp)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start: %v", err)
	}

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"choreo_lint","arguments":{"path":"ordering.choreo","strict":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"choreo_render","arguments":{"path":"ordering.choreo","output_path":"out/map.html"}}}`,
	}
	for _, req := range requests {
		if _, err := stdin.Write([]byte(req + "\n")); err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	}
	if err := stdin.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}

	var resps []mcp.ResponseMessage
	reader := bufio.NewReader(stdout)
	for {
		line, rErr := mcp.ReadMessage(reader)
		if rErr != nil {
			break
		}
		var resp mcp.ResponseMessage
		if uErr := json.Unmarshal(line, &resp); uErr != nil {
			t.Fatalf("non-JSON stdout line %q: %v", string(line), uErr)
		}
		resps = append(resps, resp)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("choreo mcp exited with error: %v (stderr=%q)", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}
	if len(resps) != 5 {
		t.Fatalf("got %d responses, want 5", len(resps))
	}

	initBytes, err := json.Marshal(resps[0].Result)
	if err != nil {
		t.Fatalf("marshal init result: %v", err)
	}
	var initRes mcp.InitializeResult
	if err := json.Unmarshal(initBytes, &initRes); err != nil {
		t.Fatalf("unmarshal init result: %v", err)
	}
	if initRes.ServerInfo.Name != "eventsalsa-choreo" || initRes.ServerInfo.Version != "9.8.7" {
		t.Fatalf("unexpected serverInfo: %+v", initRes.ServerInfo)
	}
	if _, err := os.Stat(filepath.Join(tmp, "out", "map.html")); err != nil {
		t.Fatalf("expected rendered map.html from subprocess: %v", err)
	}
}

func TestCLI_DiffAutoStructuralAndVerifyParity(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ordering.choreo")
	specSrc := `context ordering {
  projection order_summaries {
    delivery inline
    on OrderPlaced
  }
  event OrderPlaced v1
  command PlaceOrder {
    rejects "empty order"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}

scenario "happy" {
  step ordering.PlaceOrder by Customer
}

scenario "rejected-empty" {
  step ordering.PlaceOrder by Customer -> rejected
}
`
	if wErr := os.WriteFile(specPath, []byte(specSrc), 0o600); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}

	traceMatch, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "happy", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1, "streamVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "rejected-empty", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "ordering: order must contain at least one item"},
	})
	if err != nil {
		t.Fatalf("Canonicalize traceMatch: %v", err)
	}
	matchPath := filepath.Join(tmp, "match.json")
	if wErr := choreo.WriteSnapshotFile(matchPath, traceMatch); wErr != nil {
		t.Fatalf("WriteSnapshotFile match: %v", wErr)
	}

	// Spec vs trace automatically ignores metadata/mapping/error -> +0/-0/~0 and verify passes.
	var out bytes.Buffer
	if err := run([]string{"diff", "-base", specPath, "-head", matchPath}, &out); err != nil {
		t.Fatalf("choreo diff spec vs trace: %v", err)
	}
	if !strings.Contains(out.String(), "+0 / -0 / ~0 nodes, 0 touched flows") {
		t.Fatalf("expected zero spec-vs-trace diff, got %q", out.String())
	}
	out.Reset()
	if err := run([]string{"verify", "-spec", specPath, "-trace", matchPath}, &out); err != nil {
		t.Fatalf("choreo verify matching trace: %v", err)
	}

	// Reversed argument order (trace as -base, spec as -head) also auto-enables structural diff.
	out.Reset()
	if err := run([]string{"diff", "-base", matchPath, "-head", specPath}, &out); err != nil {
		t.Fatalf("choreo diff trace vs spec: %v", err)
	}
	if !strings.Contains(out.String(), "+0 / -0 / ~0 nodes, 0 touched flows") {
		t.Fatalf("expected zero reversed trace-vs-spec diff, got %q", out.String())
	}

	// Spec vs spec keeps full comparison (not structural mode).
	specMappedA := filepath.Join(tmp, "map_a.choreo")
	specMappedB := filepath.Join(tmp, "map_b.choreo")
	specTemplate := `context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  external Webhook { dispatches PlaceOrder via "In ACL" }
}
scenario "w" {
  step ordering.PlaceOrder from Webhook
}
`
	if wErr := os.WriteFile(specMappedA, []byte(specTemplate), 0o600); wErr != nil {
		t.Fatalf("write map_a: %v", wErr)
	}
	if wErr := os.WriteFile(specMappedB, []byte(strings.ReplaceAll(specTemplate, "via \"In ACL\"", "via \"Alt ACL\"")), 0o600); wErr != nil {
		t.Fatalf("write map_b: %v", wErr)
	}
	out.Reset()
	if err := run([]string{"diff", "-base", specMappedA, "-head", specMappedB}, &out); err != nil {
		t.Fatalf("choreo diff spec vs spec: %v", err)
	}
	if strings.Contains(out.String(), "+0 / -0 / ~0 nodes") {
		t.Fatalf("expected spec-vs-spec diff to report ACL rename, got %q", out.String())
	}

	// Trace vs trace still compares runtime metadata and error text.
	traceAlt, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "happy", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1, "streamVersion": 9}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.order_summaries", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "rejected-empty", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected, Error: "ordering: different error"},
	})
	if err != nil {
		t.Fatalf("Canonicalize traceAlt: %v", err)
	}
	altPath := filepath.Join(tmp, "alt.json")
	if wErr := choreo.WriteSnapshotFile(altPath, traceAlt); wErr != nil {
		t.Fatalf("WriteSnapshotFile alt: %v", wErr)
	}
	out.Reset()
	if err := run([]string{"diff", "-base", matchPath, "-head", altPath}, &out); err != nil {
		t.Fatalf("choreo diff trace vs trace: %v", err)
	}
	if !strings.Contains(out.String(), "~2 nodes") {
		t.Fatalf("expected trace-vs-trace diff to retain metadata/error diffs (~2 nodes), got %q", out.String())
	}

	// Verify catches structural projection readModel drift via parity diff even if node names match.
	traceDrift, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "happy", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "p1", ParentID: "e1", TraceID: "t1", FlowKey: "happy", BC: "ordering", Kind: choreo.KindProjection, Name: "order_summaries", ReadModel: "ordering.wrong_table", Operation: "upsert", Delivery: choreo.DeliveryInline, Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "rejected-empty", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeRejected},
	})
	if err != nil {
		t.Fatalf("Canonicalize traceDrift: %v", err)
	}
	driftPath := filepath.Join(tmp, "drift.json")
	if wErr := choreo.WriteSnapshotFile(driftPath, traceDrift); wErr != nil {
		t.Fatalf("WriteSnapshotFile drift: %v", wErr)
	}
	out.Reset()
	if err := run([]string{"verify", "-spec", specPath, "-trace", driftPath, "-json"}, &out); err == nil {
		t.Fatal("expected choreo verify -json to reject readModel drift via structural diff")
	}
	var rep struct {
		OK         bool `json:"ok"`
		Mismatches []struct {
			Kind string `json:"kind"`
		} `json:"mismatches"`
	}
	if jErr := json.Unmarshal(out.Bytes(), &rep); jErr != nil {
		t.Fatalf("verify -json output must be valid JSON, got %q: %v", out.String(), jErr)
	}
	if rep.OK || len(rep.Mismatches) == 0 || rep.Mismatches[0].Kind != "parity-mismatch" {
		t.Fatalf("expected ok=false with parity-mismatch in verify -json output, got %+v", rep)
	}

	// -allow-unexercised skips compiled parity diff when AST checks pass on partial trace.
	out.Reset()
	if err := run([]string{"verify", "-spec", specPath, "-trace", driftPath, "-allow-unexercised"}, &out); err != nil {
		t.Fatalf("expected -allow-unexercised to skip compiled parity check, got %v", err)
	}

	// verify rejects noop violation in live trace.
	noopSpec := filepath.Join(tmp, "noop.choreo")
	if wErr := os.WriteFile(noopSpec, []byte(`context ordering {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
}
scenario "h" {
  step ordering.PlaceOrder by Customer
}
scenario "n" {
  step ordering.PlaceOrder by Customer -> noop
}
`), 0o600); wErr != nil {
		t.Fatalf("write noop spec: %v", wErr)
	}
	noopBad, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "h", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "h", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
		{ID: "c2", TraceID: "t2", FlowKey: "n", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e2", ParentID: "c2", TraceID: "t2", FlowKey: "n", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize noopBad: %v", err)
	}
	noopBadPath := filepath.Join(tmp, "noop_bad.json")
	if wErr := choreo.WriteSnapshotFile(noopBadPath, noopBad); wErr != nil {
		t.Fatalf("WriteSnapshotFile noopBad: %v", wErr)
	}
	out.Reset()
	if err := run([]string{"verify", "-spec", noopSpec, "-trace", noopBadPath}, &out); err == nil || !strings.Contains(out.String(), "unexpected extra child evt:ordering:OrderPlaced") {
		t.Fatalf("expected choreo verify to report noop violation, err=%v out=%q", err, out.String())
	}
}

func TestCLI_RenderAggregateEnrichment(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ordering.choreo")
	specSrc := `context ordering {
  aggregate Order
  event OrderPlaced v1 { aggregate Order }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  actor Customer { dispatches PlaceOrder }
}
scenario "place" {
  step ordering.PlaceOrder by Customer
}
`
	if err := os.WriteFile(specPath, []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var out bytes.Buffer
	specHTML := filepath.Join(tmp, "from-spec.html")
	if err := run([]string{"render", "-input", specPath, "-output", specHTML}, &out); err != nil {
		t.Fatalf("render from spec: %v", err)
	}
	rawSpecHTML, err := os.ReadFile(specHTML)
	if err != nil || !strings.Contains(string(rawSpecHTML), `"ordering|PlaceOrder":"Order"`) || !strings.Contains(string(rawSpecHTML), `"ordering|OrderPlaced":"Order"`) {
		t.Fatalf("expected spec render to embed aggregate lookup, err=%v", err)
	}

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	tracePath := filepath.Join(tmp, "trace.json")
	if wErr := choreo.WriteSnapshotFile(tracePath, snap); wErr != nil {
		t.Fatalf("WriteSnapshotFile: %v", wErr)
	}

	// Trace rendered without -spec omits aggregates payload.
	plainTraceHTML := filepath.Join(tmp, "trace-plain.html")
	if rErr := run([]string{"render", "-input", tracePath, "-output", plainTraceHTML}, &out); rErr != nil {
		t.Fatalf("render plain trace: %v", rErr)
	}
	rawPlain, rErr := os.ReadFile(plainTraceHTML)
	if rErr != nil || strings.Contains(string(rawPlain), `"aggregates":`) {
		t.Fatalf("expected plain trace render to omit aggregates lookup, err=%v", rErr)
	}

	// Trace rendered with -spec embeds aggregates lookup.
	enrichedHTML := filepath.Join(tmp, "trace-enriched.html")
	if rErr := run([]string{"render", "-input", tracePath, "-spec", specPath, "-output", enrichedHTML}, &out); rErr != nil {
		t.Fatalf("render enriched trace: %v", rErr)
	}
	rawEnriched, rErr := os.ReadFile(enrichedHTML)
	if rErr != nil || !strings.Contains(string(rawEnriched), `"ordering|PlaceOrder":"Order"`) {
		t.Fatalf("expected enriched trace render to embed aggregates lookup, err=%v", rErr)
	}
}

func TestCLI_RejectsUnexpectedPositionalArgs(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	validSpec := filepath.Join(tmp, "valid.choreo")
	brokenSpec := filepath.Join(tmp, "broken.choreo")
	if err := os.WriteFile(validSpec, []byte(`context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    rejects "empty"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`), 0o600); err != nil {
		t.Fatalf("write validSpec: %v", err)
	}
	if err := os.WriteFile(brokenSpec, []byte("context {"), 0o600); err != nil {
		t.Fatalf("write brokenSpec: %v", err)
	}

	rawDir := filepath.Join(tmp, "raw")
	rec, recErr := choreo.NewRecorder()
	if recErr != nil {
		t.Fatalf("NewRecorder: %v", recErr)
	}
	rec.BoundedContext("ordering").RecordStep(t.Context(), &choreo.Step{
		StepID: "s1",
		Kind:   choreo.KindCommand,
		Name:   "PlaceOrder",
	})
	if err := rec.FlushRaw(rawDir); err != nil {
		t.Fatalf("FlushRaw: %v", err)
	}
	tracePath := filepath.Join(tmp, "trace.json")
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	if err := choreo.WriteSnapshotFile(tracePath, snap); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	diffPath := filepath.Join(tmp, "diff.json")
	d, err := diff.Compare(snap, snap)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if err := diff.WriteDiffFile(diffPath, d); err != nil {
		t.Fatalf("WriteDiffFile: %v", err)
	}

	cases := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{
			name:    "compile_extra_arg",
			args:    []string{"compile", "-raw-dir", rawDir, "-output", filepath.Join(tmp, "out.json"), "extra.json"},
			wantSub: "choreo compile: unexpected arguments [extra.json]",
		},
		{
			name:    "render_extra_arg",
			args:    []string{"render", "-input", tracePath, "-output", filepath.Join(tmp, "out.html"), "extra.json"},
			wantSub: "choreo render: unexpected arguments [extra.json]",
		},
		{
			name:    "diff_extra_arg",
			args:    []string{"diff", "-base", tracePath, "-head", tracePath, "extra.json"},
			wantSub: "choreo diff: unexpected arguments [extra.json]",
		},
		{
			name:    "check_positional_path",
			args:    []string{"check", "nonexistent.json"},
			wantSub: "choreo check: unexpected arguments [nonexistent.json] (use -diff <path>)",
		},
		{
			name:    "check_extra_arg_with_flag",
			args:    []string{"check", "-diff", diffPath, "extra.json"},
			wantSub: "choreo check: unexpected arguments [extra.json] (use -diff <path>)",
		},
		{
			name:    "lint_two_paths",
			args:    []string{"lint", validSpec, brokenSpec},
			wantSub: "choreo lint: unexpected arguments [" + brokenSpec + "]",
		},
		{
			name:    "lint_flag_after_path",
			args:    []string{"lint", validSpec, "-strict"},
			wantSub: "choreo lint: unexpected arguments [-strict]",
		},
		{
			name:    "verify_extra_arg",
			args:    []string{"verify", "-spec", validSpec, "-trace", tracePath, "extra.json"},
			wantSub: "choreo verify: unexpected arguments [extra.json]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := run(tc.args, &out)
			if err == nil {
				t.Fatalf("run(%v) succeeded, want error containing %q", tc.args, tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("run(%v) error = %q, want substring %q", tc.args, err.Error(), tc.wantSub)
			}
		})
	}
}

func TestCLI_VerifyBoundaryIntegrationEventNameMatchesByContract(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ordering.choreo")
	specSrc := `context ordering {
  contract ordering.integration.order_placed.v1 {
    name "Order Placed (Custom)"
  }

  event OrderPlaced v1
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

scenario "place-order" {
  step ordering.PlaceOrder by Customer
}
`
	if err := os.WriteFile(specPath, []byte(specSrc), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	live, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "c1", TraceID: "t1", FlowKey: "place-order", Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "e1", ParentID: "c1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded, Metadata: map[string]any{"eventVersion": 1}},
		{ID: "o1", ParentID: "e1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "OrderPlaced Outbound ACL", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
		{ID: "i1", ParentID: "o1", TraceID: "t1", FlowKey: "place-order", BC: "ordering", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryIntegrationEvent, Name: "ordering.integration.order_placed.v1", Contract: "ordering.integration.order_placed.v1", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize live: %v", err)
	}
	tracePath := filepath.Join(tmp, "trace.json")
	if err := choreo.WriteSnapshotFile(tracePath, live); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"verify", "-spec", specPath, "-trace", tracePath}, &out); err != nil {
		t.Fatalf("choreo verify failed when BoundaryIntegrationEvent.Name == Contract: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Choreography verification passed") {
		t.Fatalf("unexpected verify output:\n%s", out.String())
	}
}

func TestCLI_CompilePruneRetriesFlag(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	rawDir := filepath.Join(tmp, "raw")
	if err := os.MkdirAll(rawDir, 0o750); err != nil {
		t.Fatalf("mkdir raw: %v", err)
	}
	raw := []choreo.RawNode{
		{ID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "orders", Kind: choreo.KindEvent, Name: "OrderConfirmed", Outcome: choreo.OutcomeSucceeded},
	}
	for i := 1; i <= 3; i++ {
		suffix := string(rune('0' + i))
		ts := "2026-12-27T10:00:0" + suffix + "Z"
		raw = append(raw,
			choreo.RawNode{ID: "pol-" + suffix, ParentID: "evt-1", TraceID: "t1", FlowKey: "notify", BC: "notify", Kind: choreo.KindPolicy, Name: "CustomerNotificationPolicy", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
			choreo.RawNode{ID: "acl-" + suffix, ParentID: "pol-" + suffix, TraceID: "t1", FlowKey: "notify", BC: "notify", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "Notify ACL", External: "NotificationService", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
			choreo.RawNode{ID: "ext-" + suffix, ParentID: "acl-" + suffix, TraceID: "t1", FlowKey: "notify", BC: "", Kind: choreo.KindExternal, Name: "NotificationService", Outcome: choreo.OutcomeRejected, Error: "HTTP 500", Timestamp: ts},
		)
	}
	var buf bytes.Buffer
	for i := range raw {
		line, err := json.Marshal(raw[i])
		if err != nil {
			t.Fatalf("marshal raw[%d]: %v", i, err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(rawDir, "spans.jsonl"), buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	defaultOut := filepath.Join(tmp, "default.json")
	prunedOut := filepath.Join(tmp, "pruned.json")
	var stdout bytes.Buffer
	if err := run([]string{"compile", "-raw-dir", rawDir, "-output", defaultOut}, &stdout); err != nil {
		t.Fatalf("compile default: %v", err)
	}
	if err := run([]string{"compile", "-raw-dir", rawDir, "-prune-retries", "-output", prunedOut}, &stdout); err != nil {
		t.Fatalf("compile -prune-retries: %v", err)
	}

	defaultSnap, err := choreo.ReadSnapshotFile(defaultOut)
	if err != nil {
		t.Fatalf("ReadSnapshotFile default: %v", err)
	}
	prunedSnap, err := choreo.ReadSnapshotFile(prunedOut)
	if err != nil {
		t.Fatalf("ReadSnapshotFile pruned: %v", err)
	}
	if len(defaultSnap.Nodes) != 10 {
		t.Fatalf("default nodes = %d, want 10 (event + 3x 3-node subtrees)", len(defaultSnap.Nodes))
	}
	if len(prunedSnap.Nodes) != 4 {
		t.Fatalf("pruned nodes = %d, want 4 (event + 1 canonical 3-node subtree)", len(prunedSnap.Nodes))
	}
}
