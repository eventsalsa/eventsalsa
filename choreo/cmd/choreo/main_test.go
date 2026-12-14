package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/lsp"
)

func TestCLI_CompileRenderDiffCheckWorkflow(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	rawBaseDir := filepath.Join(tmp, "raw-base")
	rawHeadDir := filepath.Join(tmp, "raw-head")

	writeBase := func() {
		rec := choreo.NewRecorder()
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
		rec := choreo.NewRecorder()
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
command PlaceOrder public{rejects "empty order";emits OrderPlaced}
reactor OrderRelay{on OrderPlaced{publishes ordering.integration.order_placed.v1}}
}
scenario "happy-order"{flow ordering.PlaceOrder->succeeded{reaches ordering.OrderPlaced}}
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
	if err := run([]string{"render", "-input", specDir, "-output", previewHTML}, &out); err != nil {
		t.Fatalf("render from spec dir: %v", err)
	}
	diffHTML := filepath.Join(tmp, "spec-diff.html")
	if err := run([]string{"diff", "-base", specDir, "-head", specDir, "-html-out", diffHTML}, &out); err != nil {
		t.Fatalf("diff specs: %v", err)
	}

	exampleSpecs := filepath.Join("..", "..", "examples", "with-event-sourcing", "specs")
	exampleTrace := filepath.Join("..", "..", "examples", "with-event-sourcing", "artifacts", "choreography-trace.json")
	if err := run([]string{"verify", "-spec", exampleSpecs, "-trace", exampleTrace}, &out); err != nil {
		t.Fatalf("verify example conformance: %v\n%s", err, out.String())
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
