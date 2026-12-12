package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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
}

func newLSPClient(t *testing.T, r *bufio.Reader, w io.Writer) *lspClient {
	t.Helper()
	c := &lspClient{
		t:      t,
		w:      w,
		respCh: make(chan rpcEnvelope, 32),
		diagCh: make(chan lsp.PublishDiagnosticsParams, 64),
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
			if env.Method == "textDocument/publishDiagnostics" {
				var dp lsp.PublishDiagnosticsParams
				if json.Unmarshal(env.Params, &dp) == nil {
					c.diagCh <- dp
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

func TestLSP_LifecycleDiagnosticsNavigationCompletionFormatting(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	orderingPath := filepath.Join(tmp, "ordering.choreo")
	paymentsPath := filepath.Join(tmp, "payments.choreo")

	orderingSrc := `context ordering {
  aggregate Order {
    snapshot every 3
    crypto_shred customer_id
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
	if !initRes.Capabilities.DefinitionProvider || !initRes.Capabilities.DocumentFormattingProvider {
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
		Position:     lsp.Position{Line: 11, Character: 15},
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
		Position:     lsp.Position{Line: 22, Character: 12},
	})
	var hv lsp.Hover
	if err := json.Unmarshal(hoverResp.Result, &hv); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	if !strings.Contains(hv.Contents.Value, "PlaceOrder") || !strings.Contains(hv.Contents.Value, "public") {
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
