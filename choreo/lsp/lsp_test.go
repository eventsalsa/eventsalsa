package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"eventsalsa.dev/choreo/lsp"
)

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type lspClient struct {
	t      *testing.T
	w      io.Writer
	respCh chan rpcEnvelope
	diagCh chan lsp.PublishDiagnosticsParams
	msgCh  chan lsp.ShowMessageParams
}

func newLSPClient(t *testing.T, r *bufio.Reader, w io.Writer) *lspClient {
	t.Helper()
	c := &lspClient{
		t:      t,
		w:      w,
		respCh: make(chan rpcEnvelope, 32),
		diagCh: make(chan lsp.PublishDiagnosticsParams, 64),
		msgCh:  make(chan lsp.ShowMessageParams, 64),
	}
	go func() {
		for {
			raw, err := lsp.ReadMessage(r)
			if err != nil {
				return
			}
			var env rpcEnvelope
			if uErr := json.Unmarshal(raw, &env); uErr != nil {
				continue
			}
			switch env.Method {
			case "textDocument/publishDiagnostics":
				var dp lsp.PublishDiagnosticsParams
				if json.Unmarshal(env.Params, &dp) == nil {
					c.diagCh <- dp
				}
				continue
			case "window/showMessage":
				var mp lsp.ShowMessageParams
				if json.Unmarshal(env.Params, &mp) == nil {
					c.msgCh <- mp
				}
				continue
			}
			if len(env.ID) > 0 {
				c.respCh <- env
			}
		}
	}()
	return c
}

func (c *lspClient) notify(method string, params any) {
	c.t.Helper()
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatalf("marshal %s: %v", method, err)
	}
	if err := lsp.WriteMessage(c.w, raw); err != nil {
		c.t.Fatalf("WriteMessage %s: %v", method, err)
	}
}

func (c *lspClient) call(id int, method string, params any) rpcEnvelope {
	c.t.Helper()
	msg := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatalf("marshal %s: %v", method, err)
	}
	if err := lsp.WriteMessage(c.w, raw); err != nil {
		c.t.Fatalf("WriteMessage %s: %v", method, err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case env := <-c.respCh:
			var gotID int
			if json.Unmarshal(env.ID, &gotID) == nil && gotID == id {
				return env
			}
		case <-deadline:
			c.t.Fatalf("timed out waiting for RPC response id=%d (%s)", id, method)
		}
	}
}

func (c *lspClient) drainDiags() []lsp.PublishDiagnosticsParams {
	var out []lsp.PublishDiagnosticsParams
	for {
		select {
		case d := <-c.diagCh:
			out = append(out, d)
		default:
			return out
		}
	}
}

func (c *lspClient) drainMessages() []lsp.ShowMessageParams {
	var out []lsp.ShowMessageParams
	for {
		select {
		case m := <-c.msgCh:
			out = append(out, m)
		default:
			return out
		}
	}
}

func TestLSP_LifecycleDiagnosticsNavigationCompletionFormatting(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	orderingPath := filepath.Join(tmp, "ordering.choreo")
	paymentsPath := filepath.Join(tmp, "payments.choreo")

	orderingSrc := `context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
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
`
	paymentsBadSrc := `context payments {
  command CollectPayment {
    emits PaymentCaptured
  }
  event PaymentCaptured v1
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 via "OrderPlaced Inbound ACL" {
      dispatches CollectPayment
    }
    on contract ordering.integration.missing.v1 {
      dispatches CollectPayment
    }
  }
}
`
	if err := os.WriteFile(orderingPath, []byte(orderingSrc), 0o600); err != nil {
		t.Fatalf("write ordering.choreo: %v", err)
	}
	if err := os.WriteFile(paymentsPath, []byte(paymentsBadSrc), 0o600); err != nil {
		t.Fatalf("write payments.choreo: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)

	// 1. initialize
	initResp := client.call(1, "initialize", lsp.InitializeParams{
		RootURI: lsp.URIForPath(tmp),
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize result: %v", err)
	}
	if !initRes.Capabilities.DefinitionProvider || !initRes.Capabilities.DocumentFormattingProvider ||
		initRes.Capabilities.SemanticTokensProvider == nil || !initRes.Capabilities.SemanticTokensProvider.Full {
		t.Fatalf("missing expected server capabilities: %+v", initRes.Capabilities)
	}

	// 2. initialized + didOpen broken payments buffer -> expect CHOREO003 diagnostic
	client.notify("initialized", map[string]any{})
	client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        lsp.URIForPath(paymentsPath),
			LanguageID: "choreo",
			Version:    1,
			Text:       paymentsBadSrc,
		},
	})

	symResp := client.call(2, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(orderingPath)},
	})
	var docSyms []lsp.DocumentSymbol
	if err := json.Unmarshal(symResp.Result, &docSyms); err != nil {
		t.Fatalf("unmarshal symbols: %v", err)
	}
	if len(docSyms) != 1 || docSyms[0].Name != "ordering" || len(docSyms[0].Children) == 0 {
		t.Fatalf("unexpected document symbols: %+v", docSyms)
	}

	diags := client.drainDiags()
	var foundMissingContract bool
	for _, pub := range diags {
		if pub.URI != lsp.URIForPath(paymentsPath) {
			continue
		}
		for _, d := range pub.Diagnostics {
			if d.Code == "CHOREO003" && strings.Contains(d.Message, "ordering.integration.missing.v1") {
				foundMissingContract = true
			}
		}
	}
	if !foundMissingContract {
		t.Fatalf("expected CHOREO003 for missing contract, got %+v", diags)
	}

	// 3. didChange fixing payments.choreo -> diagnostics clear
	paymentsCleanSrc := `context payments{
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
`
	client.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
		TextDocument: lsp.VersionedTextDocumentIdentifier{
			URI:     lsp.URIForPath(paymentsPath),
			Version: 2,
		},
		ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: paymentsCleanSrc}},
	})

	// 4. Cross-file go-to-definition from payments.choreo line 6 (`on contract ordering.integration.order_placed.v1`)
	defResp := client.call(3, "textDocument/definition", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(paymentsPath)},
		Position:     lsp.Position{Line: 6, Character: 20},
	})
	var defs []lsp.Location
	if err := json.Unmarshal(defResp.Result, &defs); err != nil {
		t.Fatalf("unmarshal definition: %v", err)
	}
	if len(defs) != 1 || defs[0].URI != lsp.URIForPath(orderingPath) {
		t.Fatalf("expected cross-file definition in %s, got %+v", orderingPath, defs)
	}
	var cleared bool
	for _, pub := range client.drainDiags() {
		if pub.URI == lsp.URIForPath(paymentsPath) && len(pub.Diagnostics) == 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected clean didChange to clear payments diagnostics")
	}

	// 5. References from ordering.choreo contract declaration
	refResp := client.call(4, "textDocument/references", lsp.ReferenceParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(orderingPath)},
		Position:     lsp.Position{Line: 10, Character: 15},
		Context:      lsp.ReferenceContext{IncludeDeclaration: true},
	})
	var refs []lsp.Location
	if err := json.Unmarshal(refResp.Result, &refs); err != nil {
		t.Fatalf("unmarshal references: %v", err)
	}
	if len(refs) < 3 {
		t.Fatalf("expected >= 3 contract locations (decl + pub + sub), got %+v", refs)
	}

	// 6. Hover over PlaceOrder in ordering.choreo
	hoverResp := client.call(5, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(orderingPath)},
		Position:     lsp.Position{Line: 21, Character: 12},
	})
	var hv lsp.Hover
	if err := json.Unmarshal(hoverResp.Result, &hv); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	if !strings.Contains(hv.Contents.Value, "PlaceOrder") || !strings.Contains(hv.Contents.Value, "Customer") {
		t.Fatalf("unexpected hover card: %q", hv.Contents.Value)
	}

	// 7. Completion after `publishes ` inside payments.choreo
	paymentsCompSrc := strings.Replace(paymentsCleanSrc, "}", "  on PaymentCaptured {\n    publishes \n  }\n}", 1)
	compLine := strings.Count(strings.Split(paymentsCompSrc, "publishes ")[0], "\n")
	client.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
		TextDocument: lsp.VersionedTextDocumentIdentifier{
			URI:     lsp.URIForPath(paymentsPath),
			Version: 3,
		},
		ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: paymentsCompSrc}},
	})
	compResp := client.call(6, "textDocument/completion", lsp.CompletionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(paymentsPath)},
		Position:     lsp.Position{Line: compLine, Character: len("    publishes ")},
	})
	var compList lsp.CompletionList
	if err := json.Unmarshal(compResp.Result, &compList); err != nil {
		t.Fatalf("unmarshal completion: %v", err)
	}
	var sawOrderContract bool
	for _, it := range compList.Items {
		if it.Label == "ordering.integration.order_placed.v1" {
			sawOrderContract = true
		}
	}
	if !sawOrderContract {
		t.Fatalf("expected contract completion item, got %+v", compList.Items)
	}

	// 8. Formatting unformatted paymentsCleanSrc
	client.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
		TextDocument: lsp.VersionedTextDocumentIdentifier{
			URI:     lsp.URIForPath(paymentsPath),
			Version: 4,
		},
		ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: paymentsCleanSrc}},
	})
	fmtResp := client.call(7, "textDocument/formatting", lsp.DocumentFormattingParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(paymentsPath)},
	})
	var edits []lsp.TextEdit
	if err := json.Unmarshal(fmtResp.Result, &edits); err != nil {
		t.Fatalf("unmarshal formatting: %v", err)
	}
	if len(edits) != 1 || !strings.Contains(edits[0].NewText, "context payments {") {
		t.Fatalf("expected canonical formatting edit, got %+v", edits)
	}

	// 9. shutdown + exit
	shutResp := client.call(8, "shutdown", nil)
	if shutResp.Error != nil {
		t.Fatalf("shutdown error: %+v", shutResp.Error)
	}
	client.notify("exit", nil)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Server.Run returned error after clean shutdown/exit: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server exit")
	}
}

type decodedSemToken struct {
	line    int
	col     int
	length  int
	tokType string
	mods    []string
	text    string
}

func decodeSemTokens(src string, legend lsp.SemanticTokensLegend, data []uint32) []decodedSemToken {
	lines := strings.Split(src, "\n")
	var out []decodedSemToken
	var curLine, curCol uint32
	for i := 0; i+4 < len(data); i += 5 {
		dLine, dCol, length, tIdx, modBits := data[i], data[i+1], data[i+2], data[i+3], data[i+4]
		if dLine > 0 {
			curLine += dLine
			curCol = dCol
		} else {
			curCol += dCol
		}
		tokType := ""
		if int(tIdx) < len(legend.TokenTypes) {
			tokType = legend.TokenTypes[tIdx]
		}
		var mods []string
		for bit, name := range legend.TokenModifiers {
			if modBits&(1<<uint(bit)) != 0 {
				mods = append(mods, name)
			}
		}
		text := ""
		if int(curLine) < len(lines) {
			line := lines[curLine]
			if int(curCol+length) <= len(line) {
				text = line[curCol : curCol+length]
			}
		}
		out = append(out, decodedSemToken{
			line:    int(curLine),
			col:     int(curCol),
			length:  int(length),
			tokType: tokType,
			mods:    mods,
			text:    text,
		})
	}
	return out
}

func TestLSP_SemanticTokensFrozenDeprecatedAndAttrs(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	orderingPath := filepath.Join(tmp, "ordering.choreo")
	paymentsPath := filepath.Join(tmp, "payments.choreo")
	scenariosPath := filepath.Join(tmp, "scenarios.choreo")

	orderingSrc := `context ordering {
  aggregate Order
  contract ordering.integration.order_placed.v1 deprecated {
    name "OrderPlaced v1"
  }
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      customer_email: string @optional
    }
  }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}
`
	paymentsSrc := `context payments {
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
`
	scenariosSrc := `scenario "happy" {
  step ordering.PlaceOrder by Customer -> OrderPlaced
}
`
	for p, s := range map[string]string{
		orderingPath:  orderingSrc,
		paymentsPath:  paymentsSrc,
		scenariosPath: scenariosSrc,
	} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	if initRes.Capabilities.SemanticTokensProvider == nil {
		t.Fatal("expected SemanticTokensProvider")
	}
	legend := initRes.Capabilities.SemanticTokensProvider.Legend

	client.notify("initialized", map[string]any{})

	assertHasToken := func(toks []decodedSemToken, text, wantType, wantMod string) {
		t.Helper()
		for _, tk := range toks {
			if tk.text != text || tk.tokType != wantType {
				continue
			}
			if wantMod == "" {
				return
			}
			for _, m := range tk.mods {
				if m == wantMod {
					return
				}
			}
		}
		t.Fatalf("missing token %q type=%s mod=%s in %+v", text, wantType, wantMod, toks)
	}

	// Ordering tokens: frozen event, deprecated contract, optional field + decorator
	ordTokResp := client.call(2, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(orderingPath)},
	})
	var ordSem lsp.SemanticTokens
	if err := json.Unmarshal(ordTokResp.Result, &ordSem); err != nil {
		t.Fatalf("unmarshal ordering tokens: %v", err)
	}
	ordToks := decodeSemTokens(orderingSrc, legend, ordSem.Data)
	assertHasToken(ordToks, "Customer", "type", "declaration")
	assertHasToken(ordToks, "ordering.integration.order_placed.v1", "interface", "deprecated")
	assertHasToken(ordToks, "OrderPlaced", "event", "readonly")
	assertHasToken(ordToks, "customer_email", "property", "")
	assertHasToken(ordToks, "@optional", "decorator", "")

	// Cross-file deprecated contract modifier in payments.choreo
	payTokResp := client.call(3, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(paymentsPath)},
	})
	var paySem lsp.SemanticTokens
	if err := json.Unmarshal(payTokResp.Result, &paySem); err != nil {
		t.Fatalf("unmarshal payments tokens: %v", err)
	}
	payToks := decodeSemTokens(paymentsSrc, legend, paySem.Data)
	assertHasToken(payToks, "ordering.integration.order_placed.v1", "interface", "deprecated")

	// Qualified namespace + frozen event + deprecated contract in scenarios.choreo
	scTokResp := client.call(4, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(scenariosPath)},
	})
	var scSem lsp.SemanticTokens
	if err := json.Unmarshal(scTokResp.Result, &scSem); err != nil {
		t.Fatalf("unmarshal scenario tokens: %v", err)
	}
	scToks := decodeSemTokens(scenariosSrc, legend, scSem.Data)
	assertHasToken(scToks, "Customer", "type", "")
	assertHasToken(scToks, "OrderPlaced", "event", "readonly")

	// Hover on actor Customer shows Dispatches list.
	actorHoverResp := client.call(6, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(scenariosPath)},
		Position:     lsp.Position{Line: 1, Character: 32},
	})
	var actorHover lsp.Hover
	if err := json.Unmarshal(actorHoverResp.Result, &actorHover); err != nil {
		t.Fatalf("unmarshal actor hover: %v", err)
	}
	if !strings.Contains(actorHover.Contents.Value, "Customer") || !strings.Contains(actorHover.Contents.Value, "PlaceOrder") {
		t.Fatalf("expected actor hover referencing PlaceOrder, got %+v", actorHover)
	}

	// Completion after `by ` in scenario suggests declared actors for ordering.
	byCompResp := client.call(7, "textDocument/completion", lsp.CompletionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(scenariosPath)},
		Position:     lsp.Position{Line: 1, Character: 30},
	})
	var byList lsp.CompletionList
	if err := json.Unmarshal(byCompResp.Result, &byList); err != nil {
		t.Fatalf("unmarshal by completions: %v", err)
	}
	var foundCustComp bool
	for _, it := range byList.Items {
		if it.Label == "Customer" {
			foundCustComp = true
		}
	}
	if !foundCustComp {
		t.Fatalf("expected Customer in 'by ' completion items, got %+v", byList.Items)
	}

	_ = client.call(8, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_ProjectorsAndPoliciesSymbolsHoverTokensAndRefs(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ordering.choreo")
	src := `context ordering {
  aggregate Order
  contract ordering.integration.order_placed.v1
  event OrderPlaced v1 frozen {
    aggregate Order
  }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
  actor Customer {
    dispatches PlaceOrder
  }
  command NotifyCustomer {
    aggregate Order
  }
  projection OrderSummary {
    table "ordering.order_summaries"
    delivery async
    on OrderPlaced
  }
  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
  policy NotificationPolicy {
    on OrderPlaced {
      dispatches NotifyCustomer
    }
  }
}
`
	if err := os.WriteFile(specPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", specPath, err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	legend := initRes.Capabilities.SemanticTokensProvider.Legend
	client.notify("initialized", map[string]any{})

	// Document symbols should include OrderSummary (projection async) and NotificationPolicy (policy).
	symResp := client.call(2, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
	})
	var syms []lsp.DocumentSymbol
	if err := json.Unmarshal(symResp.Result, &syms); err != nil {
		t.Fatalf("unmarshal symbols: %v", err)
	}
	var sawProj, sawPolicy bool
	for _, s := range syms {
		for _, ch := range s.Children {
			if ch.Name == "OrderSummary" && strings.Contains(ch.Detail, "async") {
				sawProj = true
			}
			if ch.Name == "NotificationPolicy" && ch.Detail == "policy" {
				sawPolicy = true
			}
		}
	}
	if !sawProj || !sawPolicy {
		t.Fatalf("expected projection (async) and policy symbols, got %+v", syms)
	}

	// Hover on NotificationPolicy name (line 24, col 10 -> "  policy NotificationPolicy {").
	polHoverResp := client.call(3, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
		Position:     lsp.Position{Line: 24, Character: 10},
	})
	var polHover lsp.Hover
	if err := json.Unmarshal(polHoverResp.Result, &polHover); err != nil {
		t.Fatalf("unmarshal policy hover: %v", err)
	}
	if !strings.Contains(polHover.Contents.Value, "**policy**") ||
		!strings.Contains(polHover.Contents.Value, "OrderPlaced") {
		t.Fatalf("unexpected policy hover: %+v", polHover)
	}

	// Semantic tokens mark NotificationPolicy as declaration type and frozen OrderPlaced in projection, reaction, and policy.
	tokResp := client.call(4, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
	})
	var sem lsp.SemanticTokens
	if err := json.Unmarshal(tokResp.Result, &sem); err != nil {
		t.Fatalf("unmarshal tokens: %v", err)
	}
	toks := decodeSemTokens(src, legend, sem.Data)
	var sawPolicyTok, sawProjEventTok, sawPolicyEventTok bool
	for _, tk := range toks {
		if tk.text == "NotificationPolicy" && tk.tokType == "type" && slices.Contains(tk.mods, "declaration") {
			sawPolicyTok = true
		}
		if tk.text == "OrderPlaced" && tk.line == 19 && tk.tokType == "event" && slices.Contains(tk.mods, "readonly") {
			sawProjEventTok = true
		}
		if tk.text == "OrderPlaced" && tk.line == 25 && tk.tokType == "event" && slices.Contains(tk.mods, "readonly") {
			sawPolicyEventTok = true
		}
	}
	if !sawPolicyTok || !sawProjEventTok || !sawPolicyEventTok {
		t.Fatalf("missing semantic tokens (policy=%v, projEvent=%v, policyEvent=%v) in %+v", sawPolicyTok, sawProjEventTok, sawPolicyEventTok, toks)
	}

	// References on OrderPlaced declaration (line 3, col 9) include projection.on (line 19), on (line 21), and policy.on (line 25).
	refResp := client.call(5, "textDocument/references", lsp.ReferenceParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
		Position:     lsp.Position{Line: 3, Character: 9},
	})
	var refs []lsp.Location
	if err := json.Unmarshal(refResp.Result, &refs); err != nil {
		t.Fatalf("unmarshal refs: %v", err)
	}
	refLines := make([]int, 0, len(refs))
	for _, rf := range refs {
		refLines = append(refLines, rf.Range.Start.Line)
	}
	if !slices.Contains(refLines, 19) || !slices.Contains(refLines, 21) || !slices.Contains(refLines, 25) {
		t.Fatalf("expected OrderPlaced refs at projection (19), reaction (21), and policy (25), got lines %v", refLines)
	}

	_ = client.call(6, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_ScopesMonorepoServicesAndSkipsDuplicates(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	svcAPath := filepath.Join(repo, "services", "alpha", "specs", "payments", "payments.choreo")
	svcBPath := filepath.Join(repo, "services", "beta", "specs", "payments.choreo")
	if err := os.MkdirAll(filepath.Dir(svcAPath), 0o750); err != nil {
		t.Fatalf("mkdir svcA: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(svcBPath), 0o750); err != nil {
		t.Fatalf("mkdir svcB: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/mono\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	specBody := "context payments {\n  aggregate Payment\n}\n"
	if err := os.WriteFile(svcAPath, []byte(specBody), 0o600); err != nil {
		t.Fatalf("write svcA: %v", err)
	}
	if err := os.WriteFile(svcBPath, []byte(specBody), 0o600); err != nil {
		t.Fatalf("write svcB: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	_ = client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(repo)})
	client.notify("initialized", map[string]any{})
	time.Sleep(80 * time.Millisecond)
	_ = client.drainDiags()

	// Opening service alpha's payments.choreo must scope to services/alpha/specs and emit 0 duplicate diagnostics,
	// even when service beta's identically named payments.choreo is also opened or present in the same monorepo.
	client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:     lsp.URIForPath(svcAPath),
			Version: 1,
			Text:    specBody,
		},
	})
	client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:     lsp.URIForPath(svcBPath),
			Version: 1,
			Text:    specBody,
		},
	})

	time.Sleep(100 * time.Millisecond)
	diags := client.drainDiags()
	for _, dp := range diags {
		if len(dp.Diagnostics) > 0 {
			t.Fatalf("expected 0 duplicate diagnostics for %s, got %+v", dp.URI, dp.Diagnostics)
		}
	}

	// Hovering aggregate Payment inside alpha works cleanly even when beta is also open.
	hoverResp := client.call(2, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(svcAPath)},
		Position:     lsp.Position{Line: 1, Character: 13},
	})
	var hv lsp.Hover
	if err := json.Unmarshal(hoverResp.Result, &hv); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	if !strings.Contains(hv.Contents.Value, "Payment") {
		t.Fatalf("expected Payment hover inside scoped alpha workspace, got %+v", hv)
	}

	_ = client.call(3, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_SemanticTokensCollectionOptionalAttributesAndHover(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ordering.choreo")
	src := `/* Ordering context */
context ordering {
  aggregate Order
  contract ordering.integration.order_placed.v1 {
    fields {
      /* 😀 */ tags: []string
      codes: list<int64>
      items: array<string>
      note: string?
      promo: optional<[]string>
      nested: list<optional<string>>
      nick: string @optional
      deleted_at: timestamp @nullable // @optional
      a: string; b: list<int64> @optional
    }
  }
  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      customer_email: string @optional
      tags: []uuid
      note: optional<string> @nullable
    }
  }
  command PlaceOrder {
    aggregate Order
    emits OrderPlaced
  }
}
`
	if err := os.WriteFile(specPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", specPath, err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	legend := initRes.Capabilities.SemanticTokensProvider.Legend
	client.notify("initialized", map[string]any{})

	tokResp := client.call(2, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
	})
	var sem lsp.SemanticTokens
	if err := json.Unmarshal(tokResp.Result, &sem); err != nil {
		t.Fatalf("unmarshal tokens: %v", err)
	}

	// Decode using UTF-16 code units accurately for lines with emoji.
	var decoded []decodedSemToken
	lines := strings.Split(src, "\n")
	var curLine, curCol uint32
	for i := 0; i+4 < len(sem.Data); i += 5 {
		dLine, dCol, length, tIdx, modBits := sem.Data[i], sem.Data[i+1], sem.Data[i+2], sem.Data[i+3], sem.Data[i+4]
		if dLine > 0 {
			curLine += dLine
			curCol = dCol
		} else {
			curCol += dCol
		}
		tokType := legend.TokenTypes[tIdx]
		var mods []string
		for bit, name := range legend.TokenModifiers {
			if modBits&(1<<uint(bit)) != 0 {
				mods = append(mods, name)
			}
		}
		// Convert UTF-16 offset/length back to string.
		u16 := 0
		var textBuf strings.Builder
		for _, r := range lines[curLine] {
			rw := 1
			if r > 0xFFFF {
				rw = 2
			}
			if u16 >= int(curCol) && u16 < int(curCol+length) {
				textBuf.WriteRune(r)
			}
			u16 += rw
		}
		decoded = append(decoded, decodedSemToken{
			line:    int(curLine),
			col:     int(curCol),
			length:  int(length),
			tokType: tokType,
			mods:    mods,
			text:    textBuf.String(),
		})
	}

	hasTok := func(line int, text, tokType string) bool {
		for _, tk := range decoded {
			if tk.line == line && tk.text == text && tk.tokType == tokType {
				return true
			}
		}
		return false
	}

	if !hasTok(5, "tags", "property") || !hasTok(5, "string", "type") {
		t.Fatalf("expected UTF-16 aligned tags/string tokens on line 5, got %+v", decoded)
	}
	if !hasTok(6, "list", "type") || !hasTok(6, "int64", "type") {
		t.Fatalf("expected list/int64 tokens on line 6, got %+v", decoded)
	}
	if !hasTok(7, "array", "type") || !hasTok(7, "string", "type") {
		t.Fatalf("expected array/string tokens on line 7, got %+v", decoded)
	}
	if !hasTok(8, "string", "type") {
		t.Fatalf("expected string token for string? on line 8, got %+v", decoded)
	}
	if !hasTok(9, "optional", "type") || !hasTok(9, "string", "type") {
		t.Fatalf("expected optional/string tokens on line 9, got %+v", decoded)
	}
	if !hasTok(10, "list", "type") || !hasTok(10, "optional", "type") || !hasTok(10, "string", "type") {
		t.Fatalf("expected nested list/optional/string tokens on line 10, got %+v", decoded)
	}
	if !hasTok(11, "@optional", "decorator") {
		t.Fatalf("expected @optional decorator token on line 11, got %+v", decoded)
	}
	if !hasTok(12, "timestamp", "type") || !hasTok(12, "@nullable", "decorator") || hasTok(12, "@optional", "decorator") {
		t.Fatalf("expected @nullable without comment @optional on line 12, got %+v", decoded)
	}
	if !hasTok(13, "a", "property") || !hasTok(13, "string", "type") ||
		!hasTok(13, "b", "property") || !hasTok(13, "list", "type") ||
		!hasTok(13, "int64", "type") || !hasTok(13, "@optional", "decorator") {
		t.Fatalf("expected clean tokens for two fields on line 13, got %+v", decoded)
	}

	// Hover on OrderPlaced shows collection/optional field summaries.
	hoverResp := client.call(3, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
		Position:     lsp.Position{Line: 16, Character: 10},
	})
	var hv lsp.Hover
	if err := json.Unmarshal(hoverResp.Result, &hv); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	for _, want := range []string{"customer_email: string", "@optional", "tags: []uuid", "note: optional<string>", "@nullable"} {
		if !strings.Contains(hv.Contents.Value, want) {
			t.Fatalf("expected %q in event hover, got:\n%s", want, hv.Contents.Value)
		}
	}

	// `@` completion includes optional and nullable.
	compResp := client.call(4, "textDocument/completion", lsp.CompletionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
		Position:     lsp.Position{Line: 19, Character: len("      customer_email: string @")},
	})
	var compList lsp.CompletionList
	if err := json.Unmarshal(compResp.Result, &compList); err != nil {
		t.Fatalf("unmarshal completion: %v", err)
	}
	compLabels := make(map[string]bool, len(compList.Items))
	for _, it := range compList.Items {
		compLabels[it.Label] = true
	}
	for _, want := range []string{"optional", "nullable"} {
		if !compLabels[want] {
			t.Fatalf("missing @%s completion in %+v", want, compList.Items)
		}
	}

	_ = client.call(5, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_ExternalSystemsNavigationHoverAndCompletions(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "external.choreo")
	src := `context payments {
  aggregate Account
  event ChargeRequested v1
  event PaymentCaptured v1
  command HandleWebhook {
    aggregate Account
    emits PaymentCaptured
  }
  external Stripe {
    dispatches HandleWebhook via "Stripe Webhook ACL"
  }
  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Charge ACL"
    }
  }
  // from 
  // calls 
}

scenario "webhook" {
  step payments.HandleWebhook from Stripe {
    payments.Stripe -> rejected
  }
}
`
	if err := os.WriteFile(specPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})
	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	_ = client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	client.notify("initialized", map[string]any{})

	uri := lsp.URIForPath(specPath)

	// Definition on `calls Stripe` line 13 (`      calls Stripe via "Stripe Charge ACL"`).
	defResp := client.call(2, "textDocument/definition", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 13, Character: 14},
	})
	var locs []lsp.Location
	if err := json.Unmarshal(defResp.Result, &locs); err != nil {
		t.Fatalf("unmarshal definition: %v", err)
	}
	if len(locs) != 1 || locs[0].Range.Start.Line != 8 {
		t.Fatalf("expected definition pointing to line 8 external Stripe, got %+v", locs)
	}

	// Hover on `Stripe` line 8 shows Called by and Dispatches summaries.
	hovResp := client.call(3, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 8, Character: 13},
	})
	var hv lsp.Hover
	if err := json.Unmarshal(hovResp.Result, &hv); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	if !strings.Contains(hv.Contents.Value, "Called by: ChargePolicy") ||
		!strings.Contains(hv.Contents.Value, "Dispatches: HandleWebhook") {
		t.Fatalf("unexpected external hover:\n%s", hv.Contents.Value)
	}

	// References include declaration + policy calls + scenario from/calls.
	refResp := client.call(4, "textDocument/references", lsp.ReferenceParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 8, Character: 13},
		Context:      lsp.ReferenceContext{IncludeDeclaration: true},
	})
	var refs []lsp.Location
	if err := json.Unmarshal(refResp.Result, &refs); err != nil {
		t.Fatalf("unmarshal references: %v", err)
	}
	if len(refs) < 4 {
		t.Fatalf("expected >=4 references across external decl, calls, and scenario, got %+v", refs)
	}

	// Completion after `from ` and `calls ` includes Stripe.
	for id, line := range map[int]int{5: 16, 6: 17} {
		compResp := client.call(id, "textDocument/completion", lsp.CompletionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: uri},
			Position:     lsp.Position{Line: line, Character: 10},
		})
		var cl lsp.CompletionList
		if err := json.Unmarshal(compResp.Result, &cl); err != nil {
			t.Fatalf("unmarshal completion: %v", err)
		}
		var found bool
		for _, it := range cl.Items {
			if it.Label == "Stripe" && strings.HasPrefix(it.Detail, "external") {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing Stripe external completion on line %d: %+v", line, cl.Items)
		}
	}

	_ = client.call(7, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_EncryptSemanticTokensCompletionsHoverNavAndFormatting(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "accounts.choreo")
	src := `context accounts {
  aggregate Account

  contract accounts.integration.account_created.v1 {
    fields {
      account_id: uuid
      tenant_id: string
      api_token: string @optional @encrypt( rotatable , by : tenant_id )
    }
  }

  event AccountCreated v1 frozen {
    aggregate Account
    fields {
      /* 😀 */ erasable: string
      customer_id: string
      email: string @encrypt(erasable, by: customer_id) @optional
      secret_ref: string @encrypt(rotatable, by: erasable)
      masked: string @encrypt(erasable)
    }
  }

  command CreateAccount {
    aggregate Account
    emits AccountCreated
  }

  on AccountCreated {
    publishes accounts.integration.account_created.v1 via "AccountCreated Outbound ACL"
  }
}
`
	if err := os.WriteFile(specPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", specPath, err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})
	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	legend := initRes.Capabilities.SemanticTokensProvider.Legend
	client.notify("initialized", map[string]any{})
	uri := lsp.URIForPath(specPath)

	// 1. Semantic tokens for @encrypt, lifecycle tokens, by keyword, and by: <field> property.
	tokResp := client.call(2, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})
	var sem lsp.SemanticTokens
	if err := json.Unmarshal(tokResp.Result, &sem); err != nil {
		t.Fatalf("unmarshal tokens: %v", err)
	}
	toks := decodeSemTokens(src, legend, sem.Data)
	hasTok := func(line int, text, tokType, wantMod string) bool {
		for _, tk := range toks {
			if tk.line == line && tk.text == text && tk.tokType == tokType &&
				(wantMod == "" || slices.Contains(tk.mods, wantMod)) {
				return true
			}
		}
		return false
	}
	// Line 16: `      email: string @encrypt(erasable, by: customer_id) @optional`
	if !hasTok(16, "@encrypt", "decorator", "modification") ||
		!hasTok(16, "erasable", "enumMember", "") ||
		!hasTok(16, "by", "keyword", "") ||
		!hasTok(16, "customer_id", "property", "") ||
		!hasTok(16, "@optional", "decorator", "") {
		t.Fatalf("missing expected semantic tokens on line 16: %+v", toks)
	}
	// Line 17: `      secret_ref: string @encrypt(rotatable, by: erasable)` (target field named erasable -> property!)
	if !hasTok(17, "rotatable", "enumMember", "") ||
		!hasTok(17, "by", "keyword", "") ||
		!hasTok(17, "erasable", "property", "") {
		t.Fatalf("expected rotatable enumMember and erasable property on line 17: %+v", toks)
	}

	// 2. Event hover includes @encrypt traits; hover on @encrypt and lifecycle returns docs.
	evHoverResp := client.call(3, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 11, Character: 10},
	})
	var evHover lsp.Hover
	if err := json.Unmarshal(evHoverResp.Result, &evHover); err != nil {
		t.Fatalf("unmarshal event hover: %v", err)
	}
	for _, want := range []string{"@encrypt(erasable, by: customer_id)", "@encrypt(rotatable, by: erasable)", "@encrypt(erasable)"} {
		if !strings.Contains(evHover.Contents.Value, want) {
			t.Fatalf("expected %q in event hover, got:\n%s", want, evHover.Contents.Value)
		}
	}

	encHoverResp := client.call(4, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 16, Character: 21}, // on @encrypt
	})
	var encHover lsp.Hover
	if err := json.Unmarshal(encHoverResp.Result, &encHover); err != nil {
		t.Fatalf("unmarshal encrypt hover: %v", err)
	}
	if !strings.Contains(encHover.Contents.Value, "DestroyKeys") || !strings.Contains(encHover.Contents.Value, "customer_id") {
		t.Fatalf("unexpected @encrypt hover: %+v", encHover)
	}

	lcHoverResp := client.call(5, "textDocument/hover", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 17, Character: 36}, // on rotatable
	})
	var lcHover lsp.Hover
	if err := json.Unmarshal(lcHoverResp.Result, &lcHover); err != nil {
		t.Fatalf("unmarshal lifecycle hover: %v", err)
	}
	if !strings.Contains(lcHover.Contents.Value, "rotatable") || !strings.Contains(lcHover.Contents.Value, "RotateKey") {
		t.Fatalf("unexpected lifecycle hover: %+v", lcHover)
	}

	// 3. Go-to-definition and references on `by: customer_id` (line 16, col 43 -> line 15 `customer_id`).
	defResp := client.call(6, "textDocument/definition", lsp.TextDocumentPositionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 16, Character: 43},
	})
	var defs []lsp.Location
	if err := json.Unmarshal(defResp.Result, &defs); err != nil {
		t.Fatalf("unmarshal field definition: %v", err)
	}
	if len(defs) != 1 || defs[0].Range.Start.Line != 15 {
		t.Fatalf("expected definition pointing to line 15 customer_id, got %+v", defs)
	}

	refResp := client.call(7, "textDocument/references", lsp.ReferenceParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: 15, Character: 8},
		Context:      lsp.ReferenceContext{IncludeDeclaration: true},
	})
	var refs []lsp.Location
	if err := json.Unmarshal(refResp.Result, &refs); err != nil {
		t.Fatalf("unmarshal field references: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("expected 2 locations (def line 15 + ref line 16) for customer_id, got %+v", refs)
	}

	// 4. Formatting normalizes `@optional @encrypt( rotatable , by : tenant_id )` -> `@encrypt(rotatable, by: tenant_id) @optional`.
	fmtResp := client.call(8, "textDocument/formatting", lsp.DocumentFormattingParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})
	var edits []lsp.TextEdit
	if err := json.Unmarshal(fmtResp.Result, &edits); err != nil {
		t.Fatalf("unmarshal formatting: %v", err)
	}
	if len(edits) != 1 || !strings.Contains(edits[0].NewText, "api_token: string @encrypt(rotatable, by: tenant_id) @optional") {
		t.Fatalf("expected canonical @encrypt formatting edit, got %+v", edits)
	}

	// 5. Completions for @, @encrypt(, @encrypt(erasable, , and @encrypt(erasable, by:
	editAndComplete := func(id, version int, newText string, line, char int) []string {
		t.Helper()
		client.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
			TextDocument: lsp.VersionedTextDocumentIdentifier{URI: uri, Version: version},
			ContentChanges: []lsp.TextDocumentContentChangeEvent{{
				Text: newText,
			}},
		})
		resp := client.call(id, "textDocument/completion", lsp.CompletionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: uri},
			Position:     lsp.Position{Line: line, Character: char},
		})
		var cl lsp.CompletionList
		if err := json.Unmarshal(resp.Result, &cl); err != nil {
			t.Fatalf("unmarshal completion id=%d: %v", id, err)
		}
		labels := make([]string, 0, len(cl.Items))
		for _, it := range cl.Items {
			labels = append(labels, it.Label)
		}
		return labels
	}

	atSrc := strings.Replace(src, "masked: string @encrypt(erasable)", "masked: string @", 1)
	atLabels := editAndComplete(9, 2, atSrc, 18, len("      masked: string @"))
	for _, want := range []string{"encrypt", "optional", "nullable"} {
		if !slices.Contains(atLabels, want) {
			t.Fatalf("expected @%s completion, got %v", want, atLabels)
		}
	}

	lcSrc := strings.Replace(src, "masked: string @encrypt(erasable)", "masked: string @encrypt(", 1)
	lcLabels := editAndComplete(10, 3, lcSrc, 18, len("      masked: string @encrypt("))
	for _, want := range []string{"erasable", "rotatable"} {
		if !slices.Contains(lcLabels, want) {
			t.Fatalf("expected %s lifecycle completion, got %v", want, lcLabels)
		}
	}

	commaSrc := strings.Replace(src, "masked: string @encrypt(erasable)", "masked: string @encrypt(erasable, ", 1)
	commaLabels := editAndComplete(11, 4, commaSrc, 18, len("      masked: string @encrypt(erasable, "))
	if !slices.Contains(commaLabels, "by:") {
		t.Fatalf("expected by: completion after comma (not actors), got %v", commaLabels)
	}

	bySrc := strings.Replace(src, "masked: string @encrypt(erasable)", "masked: string @encrypt(erasable, by: ", 1)
	byLabels := editAndComplete(12, 5, bySrc, 18, len("      masked: string @encrypt(erasable, by: "))
	if !slices.Contains(byLabels, "customer_id") || !slices.Contains(byLabels, "erasable") {
		t.Fatalf("expected unencrypted sibling fields in by: completion, got %v", byLabels)
	}
	if slices.Contains(byLabels, "email") || slices.Contains(byLabels, "masked") || slices.Contains(byLabels, "secret_ref") {
		t.Fatalf("did not expect self or already-encrypted fields in by: completion, got %v", byLabels)
	}

	_ = client.call(13, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_FormattingEmptiedOpenBuffer(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "billing.choreo")
	onDiskSrc := "context billing{  event InvoiceIssued v1\n}\n"
	if err := os.WriteFile(specPath, []byte(onDiskSrc), 0o600); err != nil {
		t.Fatalf("write %s: %v", specPath, err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	client.notify("initialized", map[string]any{})

	uri := lsp.URIForPath(specPath)
	client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        uri,
			LanguageID: "choreo",
			Version:    1,
			Text:       onDiskSrc,
		},
	})
	client.notify("textDocument/didChange", lsp.DidChangeTextDocumentParams{
		TextDocument: lsp.VersionedTextDocumentIdentifier{
			URI:     uri,
			Version: 2,
		},
		ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: ""}},
	})

	fmtEmptyResp := client.call(2, "textDocument/formatting", lsp.DocumentFormattingParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})
	if fmtEmptyResp.Error != nil {
		t.Fatalf("formatting error for emptied open buffer: %+v", fmtEmptyResp.Error)
	}
	var emptyEdits []lsp.TextEdit
	if err := json.Unmarshal(fmtEmptyResp.Result, &emptyEdits); err != nil {
		t.Fatalf("unmarshal formatting result: %v", err)
	}
	if len(emptyEdits) != 0 {
		t.Fatalf("expected no formatting edits for emptied open buffer, got %+v", emptyEdits)
	}

	client.notify("textDocument/didClose", lsp.DidCloseTextDocumentParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})

	fmtDiskResp := client.call(3, "textDocument/formatting", lsp.DocumentFormattingParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})
	if fmtDiskResp.Error != nil {
		t.Fatalf("formatting error after didClose: %+v", fmtDiskResp.Error)
	}
	var diskEdits []lsp.TextEdit
	if err := json.Unmarshal(fmtDiskResp.Result, &diskEdits); err != nil {
		t.Fatalf("unmarshal formatting result after didClose: %v", err)
	}
	if len(diskEdits) != 1 || !strings.Contains(diskEdits[0].NewText, "context billing {") {
		t.Fatalf("expected formatting edit from on-disk file after didClose, got %+v", diskEdits)
	}

	_ = client.call(4, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func startTestLSPServer(t *testing.T) (*lspClient, io.Writer, <-chan error) {
	t.Helper()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
	}()

	return newLSPClient(t, bufio.NewReader(outR), inW), inW, done
}

func waitForDiag(t *testing.T, client *lspClient, uri string, match func([]lsp.Diagnostic) bool) lsp.PublishDiagnosticsParams {
	t.Helper()

	deadline := time.After(3 * time.Second)
	for {
		select {
		case pub := <-client.diagCh:
			if pub.URI == uri && match(pub.Diagnostics) {
				return pub
			}
		case <-deadline:
			t.Fatalf("timed out waiting for publishDiagnostics for %s", uri)
		}
	}
}

func TestLSP_MalformedJSONReturnsParseErrorAndUnknownNotificationIgnored(t *testing.T) {
	t.Parallel()

	client, inW, done := startTestLSPServer(t)

	// Send malformed JSON frame and verify JSON-RPC -32700 with id: null.
	if err := lsp.WriteMessage(inW, []byte("{bad")); err != nil {
		t.Fatalf("write malformed payload: %v", err)
	}
	var badEnv rpcEnvelope
	select {
	case badEnv = <-client.respCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for -32700 parse error on malformed JSON")
	}
	if badEnv.JSONRPC != "2.0" || string(badEnv.ID) != "null" || badEnv.Error == nil || badEnv.Error.Code != -32700 {
		t.Fatalf("expected JSON-RPC -32700 error with id: null, got %+v (id=%q)", badEnv, string(badEnv.ID))
	}

	// Valid JSON with wrong field type fails RequestMessage unmarshaling and also emits -32700 with id: null.
	if err := lsp.WriteMessage(inW, []byte(`{"jsonrpc":"2.0","id":7,"method":123}`)); err != nil {
		t.Fatalf("write invalid-type payload: %v", err)
	}
	var typeErrEnv rpcEnvelope
	select {
	case typeErrEnv = <-client.respCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for -32700 parse error on invalid method type")
	}
	if typeErrEnv.JSONRPC != "2.0" || string(typeErrEnv.ID) != "null" || typeErrEnv.Error == nil || typeErrEnv.Error.Code != -32700 {
		t.Fatalf("expected JSON-RPC -32700 error with id: null, got %+v (id=%q)", typeErrEnv, string(typeErrEnv.ID))
	}

	// Unknown notifications emit no response.
	client.notify("$/unknownNotification", map[string]any{"x": 1})
	shutResp := client.call(1, "shutdown", nil)
	if shutResp.Error != nil {
		t.Fatalf("shutdown error: %+v", shutResp.Error)
	}
	select {
	case extra := <-client.respCh:
		t.Fatalf("unexpected response message %+v", extra)
	default:
	}

	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_DidCloseLastDocWithoutRootURIClearsDiagnosticsAndState(t *testing.T) {
	t.Parallel()

	t.Run("unsaved", func(t *testing.T) {
		t.Parallel()

		client, _, done := startTestLSPServer(t)
		initResp := client.call(1, "initialize", lsp.InitializeParams{})
		if initResp.Error != nil {
			t.Fatalf("initialize error: %+v", initResp.Error)
		}
		client.notify("initialized", map[string]any{})

		uri := lsp.URIForPath(filepath.Join(t.TempDir(), "unsaved.choreo"))
		brokenSrc := "context ordering {\n  command PlaceOrder {\n    emits MissingEvent\n  }\n}\n"
		client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
			TextDocument: lsp.TextDocumentItem{
				URI:        uri,
				LanguageID: "choreo",
				Version:    1,
				Text:       brokenSrc,
			},
		})
		waitForDiag(t, client, uri, func(diags []lsp.Diagnostic) bool {
			return len(diags) > 0
		})

		client.notify("textDocument/didClose", lsp.DidCloseTextDocumentParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		})
		cleared := waitForDiag(t, client, uri, func(diags []lsp.Diagnostic) bool {
			return diags != nil && len(diags) == 0
		})
		if len(cleared.Diagnostics) != 0 {
			t.Fatalf("expected empty diagnostics on close, got %+v", cleared)
		}

		symResp := client.call(2, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		})
		if symResp.Error != nil {
			t.Fatalf("documentSymbol error after close: %+v", symResp.Error)
		}
		var syms []lsp.DocumentSymbol
		if err := json.Unmarshal(symResp.Result, &syms); err != nil {
			t.Fatalf("unmarshal documentSymbol result: %v", err)
		}
		if len(syms) != 0 {
			t.Fatalf("expected cleared symbol state after close, got %+v", syms)
		}

		_ = client.call(3, "shutdown", nil)
		for _, pub := range client.drainDiags() {
			if len(pub.Diagnostics) > 0 {
				t.Fatalf("unexpected non-empty diagnostics after close: %+v", pub)
			}
		}
		client.notify("exit", nil)
		if err := <-done; err != nil {
			t.Fatalf("Server.Run exit: %v", err)
		}
	})

	t.Run("on-disk", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		brokenPath := filepath.Join(dir, "ordering.choreo")
		brokenSrc := "context ordering {\n  command PlaceOrder {\n    emits MissingEvent\n  }\n}\n"
		if err := os.WriteFile(brokenPath, []byte(brokenSrc), 0o600); err != nil {
			t.Fatalf("write ordering.choreo: %v", err)
		}
		siblingPath := filepath.Join(dir, "payments.choreo")
		siblingSrc := "context payments {\n  command CollectPayment {\n    emits MissingPaymentEvent\n  }\n}\n"
		if err := os.WriteFile(siblingPath, []byte(siblingSrc), 0o600); err != nil {
			t.Fatalf("write payments.choreo: %v", err)
		}

		client, _, done := startTestLSPServer(t)
		initResp := client.call(1, "initialize", lsp.InitializeParams{})
		if initResp.Error != nil {
			t.Fatalf("initialize error: %+v", initResp.Error)
		}
		client.notify("initialized", map[string]any{})

		brokenURI := lsp.URIForPath(brokenPath)
		siblingURI := lsp.URIForPath(siblingPath)
		client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
			TextDocument: lsp.TextDocumentItem{
				URI:        brokenURI,
				LanguageID: "choreo",
				Version:    1,
				Text:       brokenSrc,
			},
		})
		waitForDiag(t, client, brokenURI, func(diags []lsp.Diagnostic) bool {
			return len(diags) > 0
		})
		waitForDiag(t, client, siblingURI, func(diags []lsp.Diagnostic) bool {
			return len(diags) > 0
		})

		client.notify("textDocument/didClose", lsp.DidCloseTextDocumentParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: brokenURI},
		})
		_ = client.call(2, "shutdown", nil)

		cleared := make(map[string]bool)
		for _, pub := range client.drainDiags() {
			if len(pub.Diagnostics) > 0 {
				t.Fatalf("unexpected non-empty diagnostics after closing last on-disk doc: %+v", pub)
			}
			if pub.Diagnostics != nil {
				cleared[pub.URI] = true
			}
		}
		if !cleared[brokenURI] || !cleared[siblingURI] {
			t.Fatalf("expected clearing publishDiagnostics for %s and %s, got %+v", brokenURI, siblingURI, cleared)
		}

		client.notify("exit", nil)
		if err := <-done; err != nil {
			t.Fatalf("Server.Run exit: %v", err)
		}
	})

	t.Run("multiple-on-disk-keeps-root-until-last-closed", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		orderingPath := filepath.Join(dir, "ordering.choreo")
		orderingSrc := "context ordering {\n  contract ordering.integration.order_placed.v1\n}\n"
		paymentsPath := filepath.Join(dir, "payments.choreo")
		paymentsSrc := `context payments {
  event PaymentCaptured v1
  command CollectPayment {
    emits PaymentCaptured
  }
  policy CollectionPolicy {
    on contract ordering.integration.order_placed.v1 {
      dispatches CollectPayment
    }
  }
}
`
		if err := os.WriteFile(orderingPath, []byte(orderingSrc), 0o600); err != nil {
			t.Fatalf("write ordering.choreo: %v", err)
		}
		if err := os.WriteFile(paymentsPath, []byte(paymentsSrc), 0o600); err != nil {
			t.Fatalf("write payments.choreo: %v", err)
		}

		client, _, done := startTestLSPServer(t)
		_ = client.call(1, "initialize", lsp.InitializeParams{})
		client.notify("initialized", map[string]any{})

		orderingURI := lsp.URIForPath(orderingPath)
		paymentsURI := lsp.URIForPath(paymentsPath)
		client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
			TextDocument: lsp.TextDocumentItem{URI: orderingURI, LanguageID: "choreo", Version: 1, Text: orderingSrc},
		})
		client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
			TextDocument: lsp.TextDocumentItem{URI: paymentsURI, LanguageID: "choreo", Version: 1, Text: paymentsSrc},
		})

		// Closing the first document keeps the auto-pinned workspace active for the remaining open document.
		client.notify("textDocument/didClose", lsp.DidCloseTextDocumentParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: orderingURI},
		})
		defResp := client.call(2, "textDocument/definition", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: paymentsURI},
			Position:     lsp.Position{Line: 6, Character: 20},
		})
		var defs []lsp.Location
		if err := json.Unmarshal(defResp.Result, &defs); err != nil {
			t.Fatalf("unmarshal definition: %v", err)
		}
		if len(defs) != 1 || defs[0].URI != orderingURI {
			t.Fatalf("expected cross-file definition in %s while sibling remains open, got %+v", orderingURI, defs)
		}
		_ = client.drainDiags()

		// Closing the last document clears all published diagnostics.
		client.notify("textDocument/didClose", lsp.DidCloseTextDocumentParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: paymentsURI},
		})
		_ = client.call(3, "shutdown", nil)

		cleared := make(map[string]bool)
		for _, pub := range client.drainDiags() {
			if len(pub.Diagnostics) > 0 {
				t.Fatalf("unexpected non-empty diagnostics after closing last doc: %+v", pub)
			}
			if pub.Diagnostics != nil {
				cleared[pub.URI] = true
			}
		}
		if !cleared[orderingURI] || !cleared[paymentsURI] {
			t.Fatalf("expected clearing publishDiagnostics for %s and %s, got %+v", orderingURI, paymentsURI, cleared)
		}

		client.notify("exit", nil)
		if err := <-done; err != nil {
			t.Fatalf("Server.Run exit: %v", err)
		}
	})
}

func TestPositionToSpec_UTF16SurrogatePairs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		src        string
		pos        lsp.Position
		wantLine   int
		wantCol    int
		wantOffset int
	}{
		{name: "emoji start", src: "😀x", pos: lsp.Position{Line: 0, Character: 0}, wantLine: 1, wantCol: 1, wantOffset: 0},
		{name: "emoji mid-surrogate clamps to start", src: "😀x", pos: lsp.Position{Line: 0, Character: 1}, wantLine: 1, wantCol: 1, wantOffset: 0},
		{name: "after emoji", src: "😀x", pos: lsp.Position{Line: 0, Character: 2}, wantLine: 1, wantCol: 2, wantOffset: 4},
		{name: "after ascii following emoji", src: "😀x", pos: lsp.Position{Line: 0, Character: 3}, wantLine: 1, wantCol: 3, wantOffset: 5},
		{name: "past end of line", src: "😀x", pos: lsp.Position{Line: 0, Character: 10}, wantLine: 1, wantCol: 3, wantOffset: 5},
		{name: "prefix ascii then emoji start", src: "a😀b", pos: lsp.Position{Line: 0, Character: 1}, wantLine: 1, wantCol: 2, wantOffset: 1},
		{name: "prefix ascii then emoji mid-surrogate", src: "a😀b", pos: lsp.Position{Line: 0, Character: 2}, wantLine: 1, wantCol: 2, wantOffset: 1},
		{name: "prefix ascii then after emoji", src: "a😀b", pos: lsp.Position{Line: 0, Character: 3}, wantLine: 1, wantCol: 3, wantOffset: 5},
		{name: "consecutive emojis mid second", src: "😀😀", pos: lsp.Position{Line: 0, Character: 3}, wantLine: 1, wantCol: 2, wantOffset: 4},
		{name: "second line mid-surrogate", src: "line0\n😀x", pos: lsp.Position{Line: 1, Character: 1}, wantLine: 2, wantCol: 1, wantOffset: 6},
		{name: "second line after emoji", src: "line0\n😀x", pos: lsp.Position{Line: 1, Character: 2}, wantLine: 2, wantCol: 2, wantOffset: 10},
		{name: "empty source", src: "", pos: lsp.Position{Line: 2, Character: 4}, wantLine: 3, wantCol: 5, wantOffset: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			line, col, off := lsp.PositionToSpec([]byte(tc.src), tc.pos)
			if line != tc.wantLine || col != tc.wantCol || off != tc.wantOffset {
				t.Fatalf("PositionToSpec(%q, %+v) = (%d, %d, %d), want (%d, %d, %d)",
					tc.src, tc.pos, line, col, off, tc.wantLine, tc.wantCol, tc.wantOffset)
			}
		})
	}
}

func TestLSP_ShowMessageOnLoadError(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	goodPath := filepath.Join(tmp, "good.choreo")
	badPath := filepath.Join(tmp, "huge.choreo")
	goodSrc := `context orders {
  event OrderPlaced v1
  command PlaceOrder { emits OrderPlaced }
  actor Customer { dispatches PlaceOrder }
  on OrderPlaced {
    publishes orders.integration.missing.v1 via "Orders ACL"
  }
}
`
	if err := os.WriteFile(goodPath, []byte(goodSrc), 0o600); err != nil {
		t.Fatalf("write good.choreo: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	_ = client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	client.notify("initialized", map[string]any{})
	client.notify("textDocument/didOpen", lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        lsp.URIForPath(goodPath),
			LanguageID: "choreo",
			Version:    1,
			Text:       goodSrc,
		},
	})
	_ = client.call(2, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(goodPath)},
	})
	_ = client.drainDiags()
	_ = client.drainMessages()

	// Introduce an oversized .choreo file so spec.LoadOverlay fails deterministically.
	huge := make([]byte, (4<<20)+1)
	for i := range huge {
		huge[i] = ' '
	}
	if err := os.WriteFile(badPath, huge, 0o600); err != nil {
		t.Fatalf("write huge.choreo: %v", err)
	}

	client.notify("textDocument/didSave", lsp.DidSaveTextDocumentParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(goodPath)},
	})

	// Server.Run must remain alive and clear stale diagnostics + emit window/showMessage error.
	symResp := client.call(3, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(goodPath)},
	})
	if symResp.Error != nil {
		t.Fatalf("expected server to stay alive after load error, got %+v", symResp.Error)
	}

	var cleared bool
	for _, pub := range client.drainDiags() {
		if pub.URI == lsp.URIForPath(goodPath) && len(pub.Diagnostics) == 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected load error to clear previously published diagnostics")
	}

	var gotErrMsg bool
	for _, msg := range client.drainMessages() {
		if msg.Type == lsp.MessageTypeError && strings.Contains(msg.Message, "failed to load workspace") {
			gotErrMsg = true
		}
	}
	if !gotErrMsg {
		t.Fatal("expected window/showMessage error notification on LoadOverlay failure")
	}

	_ = client.call(4, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_RequestSurfacesReadError(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	dirAsFile := filepath.Join(tmp, "dir.choreo")
	if err := os.Mkdir(dirAsFile, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	_ = client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})

	resp := client.call(2, "textDocument/documentSymbol", lsp.DocumentSymbolParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(dirAsFile)},
	})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "directory") {
		t.Fatalf("expected RPC error for unreadable directory document, got %+v", resp)
	}

	_ = client.call(3, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}

func TestLSP_PublishWhenStepRuleTokensAndDefinition(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "ledger.choreo")
	src := `context ledger {
  actor Accountant
  contract ledger.integration.journal_entry_posted.v1
  event JournalEntryPosted v1 frozen
  event Audited v1
  command PostJournalEntry { emits JournalEntryPosted }
  command Audit { emits Audited }
  actor Accountant { dispatches PostJournalEntry }
  on JournalEntryPosted {
    publishes ledger.integration.journal_entry_posted.v1 via "JournalEntryPosted Outbound ACL" when "entry_type != reversal"
  }
  policy JournalEntryPosted {
    on JournalEntryPosted when "audit-flag" {
      dispatches Audit
    }
  }
}

scenario "manual" {
  step ledger.PostJournalEntry by Accountant {
    ledger.JournalEntryPosted when "entry_type != reversal"
    ledger.JournalEntryPosted when "audit-flag"
  }
}
`
	if err := os.WriteFile(specPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		_ = inR.Close()
		_ = outW.Close()
	})

	srv := lsp.NewServer(inR, outW)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	client := newLSPClient(t, bufio.NewReader(outR), inW)
	initResp := client.call(1, "initialize", lsp.InitializeParams{RootURI: lsp.URIForPath(tmp)})
	var initRes lsp.InitializeResult
	if err := json.Unmarshal(initResp.Result, &initRes); err != nil {
		t.Fatalf("unmarshal initialize: %v", err)
	}
	legend := initRes.Capabilities.SemanticTokensProvider.Legend
	client.notify("initialized", map[string]any{})

	tokResp := client.call(2, "textDocument/semanticTokens/full", lsp.SemanticTokensParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
	})
	var sem lsp.SemanticTokens
	if err := json.Unmarshal(tokResp.Result, &sem); err != nil {
		t.Fatalf("unmarshal tokens: %v", err)
	}
	toks := decodeSemTokens(src, legend, sem.Data)
	var sawEventRuleTok, sawPolicyRuleTok bool
	for _, tk := range toks {
		if tk.line == 20 && tk.text == "JournalEntryPosted" && tk.tokType == "event" && slices.Contains(tk.mods, "readonly") {
			sawEventRuleTok = true
		}
		if tk.line == 21 && tk.text == "JournalEntryPosted" && tk.tokType == "type" {
			sawPolicyRuleTok = true
		}
	}
	if !sawEventRuleTok || !sawPolicyRuleTok {
		t.Fatalf("expected event(readonly) on line 20 and policy(type) on line 21 (got event=%t policy=%t): %+v", sawEventRuleTok, sawPolicyRuleTok, toks)
	}

	defLine := func(line int) int {
		t.Helper()
		resp := client.call(3+line, "textDocument/definition", lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: lsp.URIForPath(specPath)},
			Position:     lsp.Position{Line: line, Character: 15},
		})
		var locs []lsp.Location
		if err := json.Unmarshal(resp.Result, &locs); err != nil {
			t.Fatalf("unmarshal def line %d: %v", line, err)
		}
		if len(locs) == 0 {
			t.Fatalf("expected definition location for line %d", line)
		}
		return locs[0].Range.Start.Line
	}
	if got := defLine(20); got != 3 {
		t.Fatalf("event when guard def line = %d, want 3 (event decl)", got)
	}
	if got := defLine(21); got != 11 {
		t.Fatalf("policy when guard def line = %d, want 11 (policy decl)", got)
	}

	_ = client.call(99, "shutdown", nil)
	client.notify("exit", nil)
	if err := <-done; err != nil {
		t.Fatalf("Server.Run exit: %v", err)
	}
}
