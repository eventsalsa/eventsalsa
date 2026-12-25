package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/viewer"
)

const validSpecFile = `context ordering {
  aggregate Order {
    snapshot every 3
  }
  projection order_summaries {
    on OrderPlaced
  }
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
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
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

scenario "happy-order" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced
    publishes ordering.integration.order_placed.v1
  }
}
`

func runSession(t *testing.T, cfg Config, requests ...string) []ResponseMessage {
	t.Helper()
	var in bytes.Buffer
	for _, req := range requests {
		in.WriteString(req)
		in.WriteByte('\n')
	}
	var out bytes.Buffer
	srv, err := NewServer(&in, &out, cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()
	if runErr := srv.Run(context.Background()); runErr != nil {
		t.Fatalf("Server.Run: %v", runErr)
	}

	var responses []ResponseMessage
	reader := bufio.NewReader(&out)
	for {
		line, rErr := ReadMessage(reader)
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			t.Fatalf("ReadMessage: %v", rErr)
		}
		var resp ResponseMessage
		if uErr := json.Unmarshal(line, &resp); uErr != nil {
			t.Fatalf("unmarshal response %q: %v", string(line), uErr)
		}
		responses = append(responses, resp)
	}
	return responses
}

func mustMarshalJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(data)
}

func callReq(t *testing.T, id int, tool string, args any) string {
	t.Helper()
	return mustMarshalJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
}

func decodeToolResult(t *testing.T, resp ResponseMessage) ToolCallResult {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var out ToolCallResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal ToolCallResult: %v", err)
	}
	return out
}

func TestTransport_LargeMessageAndBlankLines(t *testing.T) {
	t.Parallel()

	big := strings.Repeat("a", 128<<10) // > 64 KiB bufio.Scanner default limit
	wire := "\n\r\n" + big + "\r\n\n"
	r := bufio.NewReader(strings.NewReader(wire))
	got, err := ReadMessage(r)
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(got) != big {
		t.Fatalf("ReadMessage length = %d, want %d", len(got), len(big))
	}
	if _, eofErr := ReadMessage(r); eofErr != io.EOF {
		t.Fatalf("expected io.EOF, got %v", eofErr)
	}

	var buf bytes.Buffer
	if wErr := WriteMessage(&buf, got); wErr != nil {
		t.Fatalf("WriteMessage: %v", wErr)
	}
	if !bytes.HasSuffix(buf.Bytes(), []byte{'\n'}) {
		t.Fatal("WriteMessage missing trailing newline")
	}
}

func TestServer_LifecycleAndErrors(t *testing.T) {
	t.Parallel()

	resps := runSession(t, Config{Version: "1.2.3"},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0.1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"unknown/method"}`,
		`{not-json`,
	)
	if len(resps) != 5 {
		t.Fatalf("got %d responses, want 5", len(resps))
	}

	rawInit := mustMarshalJSON(t, resps[0].Result)
	var initRes InitializeResult
	if err := json.Unmarshal([]byte(rawInit), &initRes); err != nil {
		t.Fatalf("unmarshal init result: %v", err)
	}
	if initRes.ProtocolVersion != "2025-06-18" || initRes.ServerInfo.Name != "eventsalsa-choreo" || initRes.ServerInfo.Version != "1.2.3" {
		t.Fatalf("unexpected init result: %+v", initRes)
	}
	if initRes.Capabilities.Tools == nil || initRes.Capabilities.Resources == nil {
		t.Fatalf("expected tools and resources capabilities: %+v", initRes.Capabilities)
	}
	if _, ok := initRes.Capabilities.Extensions[uiExtensionID]; !ok {
		t.Fatalf("expected %s extension in capabilities: %+v", uiExtensionID, initRes.Capabilities.Extensions)
	}
	if !strings.Contains(initRes.Instructions, "choreo_render") || !strings.Contains(initRes.Instructions, "ui://choreo/viewer") || !strings.Contains(initRes.Instructions, "-root") {
		t.Fatalf("expected MCP instructions mentioning choreo_render, ui://choreo/viewer, and -root, got %q", initRes.Instructions)
	}

	rawTools := mustMarshalJSON(t, resps[2].Result)
	var listRes ListToolsResult
	if err := json.Unmarshal([]byte(rawTools), &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listRes.Tools) != 4 {
		t.Fatalf("got %d tools, want 4", len(listRes.Tools))
	}
	for _, tool := range listRes.Tools {
		if tool.Name == "choreo_render" {
			if !strings.Contains(tool.Description, "ui://choreo/viewer") || !strings.Contains(tool.Description, "choreo render -output") {
				t.Fatalf("choreo_render description missing MCP App / CLI guidance: %q", tool.Description)
			}
		}
	}
	if resps[3].Error == nil || resps[3].Error.Code != errMethodNotFound {
		t.Fatalf("expected method not found, got %+v", resps[3].Error)
	}
	if resps[4].Error == nil || resps[4].Error.Code != errParse {
		t.Fatalf("expected parse error, got %+v", resps[4].Error)
	}
}

func TestServer_LintFmtAndGrammar(t *testing.T) {
	t.Parallel()

	unformatted := `context ordering{contract ordering.integration.order_placed.v1
event OrderPlaced v1
command PlaceOrder{rejects "empty";emits OrderPlaced}
on OrderPlaced{publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"}
}
`
	warningSpec := `context ordering {
  event OrderPlaced v1
  command PlaceOrder {
    rejects "empty"
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  external UnusedExternal
}
`
	baseSpec := `context ordering {
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
    }
  }
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`
	mutatedSpec := `context ordering {
  event OrderPlaced v1 frozen {
    fields {
      order_id: string
      total: int
    }
  }
  command PlaceOrder {
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
}
`
	resps := runSession(t, Config{},
		callReq(t, 1, "choreo_lint", map[string]any{
			"files": []InlineFile{{Path: "specs/ordering.choreo", Content: validSpecFile}},
		}),
		callReq(t, 2, "choreo_lint", map[string]any{
			"files":  []InlineFile{{Path: "specs/warn.choreo", Content: warningSpec}},
			"strict": false,
		}),
		callReq(t, 3, "choreo_lint", map[string]any{
			"files":  []InlineFile{{Path: "specs/warn.choreo", Content: warningSpec}},
			"strict": true,
		}),
		callReq(t, 4, "choreo_lint", map[string]any{
			"files":      []InlineFile{{Path: "specs/head.choreo", Content: mutatedSpec}},
			"base_files": []InlineFile{{Path: "specs/base.choreo", Content: baseSpec}},
		}),
		callReq(t, 5, "choreo_fmt", map[string]any{
			"files": []InlineFile{{Path: "specs/raw.choreo", Content: unformatted}},
		}),
		callReq(t, 6, "choreo_grammar", map[string]any{}),
		`{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"choreo://grammar"}}`,
		callReq(t, 8, "choreo_lint", map[string]any{"path": "specs/ordering.choreo"}),
	)

	if okRes := decodeToolResult(t, resps[0]); okRes.IsError {
		t.Fatalf("expected valid spec to pass lint, got: %+v", okRes)
	}
	if warnLoose := decodeToolResult(t, resps[1]); warnLoose.IsError {
		t.Fatalf("expected warning-only spec to pass non-strict lint, got: %+v", warnLoose)
	}
	if warnStrict := decodeToolResult(t, resps[2]); !warnStrict.IsError {
		t.Fatalf("expected warning-only spec to fail strict lint, got: %+v", warnStrict)
	}
	if frozenRes := decodeToolResult(t, resps[3]); !frozenRes.IsError || !strings.Contains(frozenRes.Content[0].Text, "CHOREO006") {
		t.Fatalf("expected CHOREO006 on mutated frozen event, got: %+v", frozenRes)
	}

	fmtRes := decodeToolResult(t, resps[4])
	if fmtRes.IsError {
		t.Fatalf("unexpected fmt error: %+v", fmtRes)
	}
	fmtJSON := mustMarshalJSON(t, fmtRes.StructuredContent)
	var parsedFmt fmtResult
	if err := json.Unmarshal([]byte(fmtJSON), &parsedFmt); err != nil {
		t.Fatalf("unmarshal fmtResult: %v", err)
	}
	if !parsedFmt.Changed || len(parsedFmt.Files) != 1 || !strings.Contains(parsedFmt.Files[0].Formatted, "context ordering {") {
		t.Fatalf("unexpected fmtResult: %+v", parsedFmt)
	}

	gramTool := decodeToolResult(t, resps[5])
	rawGramRes := mustMarshalJSON(t, resps[6].Result)
	var gramRes ReadResourceResult
	if err := json.Unmarshal([]byte(rawGramRes), &gramRes); err != nil {
		t.Fatalf("unmarshal grammar resource: %v", err)
	}
	if gramTool.Content[0].Text != spec.GrammarReference() || gramRes.Contents[0].Text != spec.GrammarReference() {
		t.Fatal("choreo_grammar tool and choreo://grammar resource must match spec.GrammarReference()")
	}

	if noRootRes := decodeToolResult(t, resps[7]); !noRootRes.IsError || !strings.Contains(noRootRes.Content[0].Text, "disabled") {
		t.Fatalf("expected path access error without -root, got: %+v", noRootRes)
	}
}

func TestServer_RenderAndViewerShell(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specDir := filepath.Join(tmp, "specs")
	if err := os.MkdirAll(specDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(specDir, "ordering.choreo"), []byte(validSpecFile), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var in bytes.Buffer
	var out bytes.Buffer
	srv, err := NewServer(&in, &out, Config{Roots: []string{tmp}})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Render default (bundled) inline spec.
	renderRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"files": []InlineFile{{Path: "specs/ordering.choreo", Content: validSpecFile}},
		"title": "Ordering Map",
		"theme": "stickies-light",
	})))
	if rpcErr != nil || renderRes.IsError {
		t.Fatalf("handleRender failed: res=%+v err=%+v", renderRes, rpcErr)
	}
	if len(renderRes.Content) != 2 || renderRes.Content[1].Type != "resource_link" {
		t.Fatalf("expected text summary + resource_link (no raw HTML in text), got: %+v", renderRes.Content)
	}
	renderURI := renderRes.Content[1].URI
	storedRes, readErr := srv.readResource(renderURI)
	if readErr != nil || len(storedRes.Contents) != 1 || !strings.Contains(storedRes.Contents[0].Text, "Ordering Map") {
		t.Fatalf("readResource(%s) failed: %+v err=%+v", renderURI, storedRes, readErr)
	}

	// Render with bundle_assets: false and inline_html: true.
	cdnRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"files":         []InlineFile{{Path: "specs/ordering.choreo", Content: validSpecFile}},
		"bundle_assets": false,
		"inline_html":   true,
	})))
	if rpcErr != nil || cdnRes.IsError || len(cdnRes.Content) != 3 || cdnRes.Content[2].Type != "resource" {
		t.Fatalf("expected inline html resource on opt-in, got: %+v err=%+v", cdnRes, rpcErr)
	}
	if !strings.Contains(cdnRes.Content[2].Resource.Text, viewer.CDNOrigin) {
		t.Fatal("expected jsDelivr CDN URL when bundle_assets=false")
	}

	// Render from root path and write to output_path inside root.
	fileRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"path":        "specs",
		"output_path": "out/map.html",
	})))
	if rpcErr != nil || fileRes.IsError {
		t.Fatalf("expected root render+write to succeed, got: %+v err=%+v", fileRes, rpcErr)
	}
	if _, statErr := os.Stat(filepath.Join(tmp, "out", "map.html")); statErr != nil {
		t.Fatalf("expected rendered HTML file on disk: %v", statErr)
	}

	// Render invalid spec returns structured diagnostics instead of HTML.
	badRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"files": []InlineFile{{Path: "specs/bad.choreo", Content: "context broken { command X { emits MissingEvent } }"}},
	})))
	if rpcErr != nil || !badRes.IsError || !strings.Contains(badRes.Content[0].Text, "CHOREO003") {
		t.Fatalf("expected CHOREO003 error on invalid spec render, got: %+v err=%+v", badRes, rpcErr)
	}
}

func TestServer_RenderAggregatesParityWithCLI(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specDir := filepath.Join(tmp, "specs")
	if err := os.MkdirAll(specDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	specPath := filepath.Join(specDir, "ordering.choreo")
	if err := os.WriteFile(specPath, []byte(validSpecFile), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	// Build expected CLI payload using the exact same spec + viewer helpers.
	ws, diags, err := spec.LoadPath(specPath)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%v", err, diags)
	}
	cliSnap, err := spec.CompilePreviewSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}
	cliOpts := viewer.Options{
		Theme:      viewer.ThemeStickiesDark,
		Aggregates: viewer.NewAggregateLookup(spec.AggregateOwnership(ws)),
	}
	cliPayload, err := viewer.BuildSnapshotPayload(cliSnap, cliOpts)
	if err != nil {
		t.Fatalf("BuildSnapshotPayload: %v", err)
	}
	wantPayloadJSON := mustMarshalJSON(t, cliPayload)

	var in, out bytes.Buffer
	srv, err := NewServer(&in, &out, Config{Roots: []string{tmp}})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// 1. Inline files mode delivers full viewer.Payload (including aggregates) in structuredContent
	//    and embeds the identical payload in the stored HTML resource.
	inlineRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"files": []InlineFile{{Path: "specs/ordering.choreo", Content: validSpecFile}},
		"theme": viewer.ThemeStickiesDark,
	})))
	if rpcErr != nil || inlineRes.IsError {
		t.Fatalf("inline handleRender failed: res=%+v err=%+v", inlineRes, rpcErr)
	}
	var inlineSC renderResult
	if uErr := json.Unmarshal([]byte(mustMarshalJSON(t, inlineRes.StructuredContent)), &inlineSC); uErr != nil {
		t.Fatalf("unmarshal inline structuredContent: %v", uErr)
	}
	if got := mustMarshalJSON(t, inlineSC.Payload); got != wantPayloadJSON {
		t.Fatalf("inline MCP payload drifted from CLI payload:\ngot:  %s\nwant: %s", got, wantPayloadJSON)
	}
	if inlineSC.Aggregates == nil ||
		inlineSC.Aggregates.Commands[viewer.AggregateKey("ordering", "PlaceOrder")] != "Order" ||
		inlineSC.Aggregates.Events[viewer.AggregateKey("ordering", "OrderPlaced")] != "Order" {
		t.Fatalf("missing expected aggregate mappings in inline structuredContent: %+v", inlineSC.Aggregates)
	}
	stored, readErr := srv.readResource(inlineRes.Content[1].URI)
	if readErr != nil || len(stored.Contents) != 1 || !strings.Contains(stored.Contents[0].Text, wantPayloadJSON) {
		t.Fatalf("stored HTML resource missing exact CLI payload, err=%v", readErr)
	}

	// 2. -root path mode produces the exact same structuredContent payload and HTML output_path.
	pathRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"path":        "specs",
		"theme":       viewer.ThemeStickiesDark,
		"output_path": "out/map.html",
	})))
	if rpcErr != nil || pathRes.IsError {
		t.Fatalf("path handleRender failed: res=%+v err=%+v", pathRes, rpcErr)
	}
	var pathSC renderResult
	if uErr := json.Unmarshal([]byte(mustMarshalJSON(t, pathRes.StructuredContent)), &pathSC); uErr != nil {
		t.Fatalf("unmarshal path structuredContent: %v", uErr)
	}
	if got := mustMarshalJSON(t, pathSC.Payload); got != wantPayloadJSON {
		t.Fatalf("path MCP payload drifted from CLI payload:\ngot:  %s\nwant: %s", got, wantPayloadJSON)
	}
	diskHTML, rErr := os.ReadFile(filepath.Join(tmp, "out", "map.html"))
	if rErr != nil || !strings.Contains(string(diskHTML), wantPayloadJSON) {
		t.Fatalf("output_path HTML missing exact CLI payload, err=%v", rErr)
	}

	// 3. Spec without declared aggregates omits "aggregates" from structuredContent JSON, matching CLI.
	noAggSpec := `context billing {
  event Charged v1
  command Charge {
    emits Charged
  }
  actor System {
    dispatches Charge
  }
}
`
	noAggRes, rpcErr := srv.handleRender(json.RawMessage(mustMarshalJSON(t, map[string]any{
		"files": []InlineFile{{Path: "specs/billing.choreo", Content: noAggSpec}},
	})))
	if rpcErr != nil || noAggRes.IsError {
		t.Fatalf("no-agg handleRender failed: res=%+v err=%+v", noAggRes, rpcErr)
	}
	noAggJSON := mustMarshalJSON(t, noAggRes.StructuredContent)
	if strings.Contains(noAggJSON, `"aggregates"`) {
		t.Fatalf("expected structuredContent without aggregates to omit key, got: %s", noAggJSON)
	}
}

func TestServer_RootConfinementAndViewerResources(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	outside := t.TempDir()
	specDir := filepath.Join(tmp, "specs")
	if err := os.MkdirAll(specDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(specDir, "ordering.choreo"), []byte(validSpecFile), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	escapeLink := filepath.Join(tmp, "escape.choreo")
	outsideFile := filepath.Join(outside, "outside.choreo")
	if err := os.WriteFile(outsideFile, []byte(validSpecFile), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	rs, err := OpenRootSet([]string{tmp})
	if err != nil {
		t.Fatalf("OpenRootSet: %v", err)
	}
	defer func() { _ = rs.Close() }()

	if _, err := rs.LoadSpecPath("../escape.choreo"); err == nil {
		t.Fatal("expected traversal read to be rejected")
	}
	if _, err := rs.LoadSpecPath(outsideFile); err == nil {
		t.Fatal("expected outside absolute read to be rejected")
	}
	if _, err := rs.LoadSpecPath("escape.choreo"); err == nil {
		t.Fatal("expected symlink escape read to be rejected")
	}
	if _, err := rs.WriteFile("../evil.html", []byte("x")); err == nil {
		t.Fatal("expected traversal write to be rejected")
	}
	if _, err := rs.WriteFile(filepath.Join(outside, "evil.html"), []byte("x")); err == nil {
		t.Fatal("expected outside absolute write to be rejected")
	}
	written, err := rs.WriteFile("out/map.html", []byte("<html>ok</html>"))
	if err != nil {
		t.Fatalf("WriteFile inside root: %v", err)
	}
	if !strings.HasPrefix(written, tmp) {
		t.Fatalf("written path %q outside root %q", written, tmp)
	}

	// Bundled MCP Apps viewer shell vs CDN mode.
	bundledResps := runSession(t, Config{CDNAssets: false},
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"ui://choreo/viewer"}}`,
	)
	rawBundled := mustMarshalJSON(t, bundledResps[0].Result)
	var bundled ReadResourceResult
	if err := json.Unmarshal([]byte(rawBundled), &bundled); err != nil {
		t.Fatalf("unmarshal bundled viewer: %v", err)
	}
	if bundled.Contents[0].MIMEType != viewer.AppMIMEType {
		t.Fatalf("unexpected MIME type: %s", bundled.Contents[0].MIMEType)
	}
	if strings.Contains(bundled.Contents[0].Text, viewer.CDNOrigin) {
		t.Fatal("bundled viewer shell should not reference CDN origin")
	}
	if !strings.Contains(bundled.Contents[0].Text, "ui/initialize") {
		t.Fatal("expected MCP Apps bridge inside viewer shell")
	}
	if len(bundled.Contents[0].Meta) != 0 {
		t.Fatalf("expected empty _meta on bundled viewer shell, got: %+v", bundled.Contents[0].Meta)
	}

	cdnResps := runSession(t, Config{CDNAssets: true},
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"ui://choreo/viewer?cdn=1"}}`,
	)
	rawCDN := mustMarshalJSON(t, cdnResps[0].Result)
	var cdn ReadResourceResult
	if err := json.Unmarshal([]byte(rawCDN), &cdn); err != nil {
		t.Fatalf("unmarshal cdn viewer: %v", err)
	}
	if !strings.Contains(cdn.Contents[0].Text, viewer.CDNOrigin) {
		t.Fatal("expected CDN origin in --cdn-assets viewer shell")
	}
	metaRaw := mustMarshalJSON(t, cdn.Contents[0].Meta)
	if !strings.Contains(metaRaw, viewer.CDNOrigin) {
		t.Fatalf("expected %s in _meta.ui.csp.resourceDomains, got: %s", viewer.CDNOrigin, metaRaw)
	}
}

func TestRenderStore_DedupeAndEviction(t *testing.T) {
	t.Parallel()

	store := NewRenderStore()
	u1, _, ok1 := store.Put([]byte("same"), "Title")
	u2, _, ok2 := store.Put([]byte("same"), "Title")
	if !ok1 || !ok2 || u1 != u2 {
		t.Fatalf("expected deduplicated URI, got %q and %q", u1, u2)
	}
	for i := range maxStoredRenders + 2 {
		store.Put([]byte(fmt.Sprintf("doc-%d", i)), "T")
	}
	if len(store.List()) != maxStoredRenders {
		t.Fatalf("expected %d retained renders, got %d", maxStoredRenders, len(store.List()))
	}
	if _, exists := store.Get(u1); exists {
		t.Fatal("expected oldest render to be evicted")
	}
}
