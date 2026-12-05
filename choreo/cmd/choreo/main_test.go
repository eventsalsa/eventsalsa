package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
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
