package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"eventsalsa.dev/choreo/spec"
)

const (
	compKindKeyword   = 14
	compKindEvent     = 23
	compKindFunction  = 3
	compKindClass     = 7
	compKindStruct    = 22
	compKindInterface = 8
	compKindProperty  = 10
)

func (s *Server) handleRequest(method string, params json.RawMessage) (any, *ResponseError) {
	switch method {
	case "initialize":
		return s.handleInitialize(params)
	case "shutdown":
		s.mu.Lock()
		s.shutdown = true
		s.mu.Unlock()
		return nil, nil
	case "textDocument/definition":
		return s.handleDefinition(params)
	case "textDocument/references":
		return s.handleReferences(params)
	case "textDocument/hover":
		return s.handleHover(params)
	case "textDocument/documentSymbol":
		return s.handleDocumentSymbol(params)
	case "textDocument/completion":
		return s.handleCompletion(params)
	case "textDocument/formatting":
		return s.handleFormatting(params)
	case "textDocument/semanticTokens/full":
		return s.handleSemanticTokensFull(params)
	default:
		return nil, &ResponseError{Code: -32601, Message: fmt.Sprintf("method not found: %s", method)}
	}
}

func (s *Server) handleNotification(method string, params json.RawMessage) error {
	switch method {
	case "initialized":
		return s.reloadAndPublish()
	case "textDocument/didOpen":
		return s.onDidOpen(params)
	case "textDocument/didChange":
		return s.onDidChange(params)
	case "textDocument/didSave":
		return s.onDidSave(params)
	case "textDocument/didClose":
		return s.onDidClose(params)
	default:
		return nil
	}
}

func (s *Server) onDidOpen(params json.RawMessage) error {
	var p DidOpenTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didOpen params: %v", err))
	}
	path, err := PathFromURI(p.TextDocument.URI)
	if err != nil || path == "" {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didOpen URI %q: %v", p.TextDocument.URI, err))
	}
	norm := normalizeLSPPath(path)
	s.mu.Lock()
	s.openDocs[norm] = []byte(p.TextDocument.Text)
	s.activePath = norm
	needSpecCheck := s.rootDir == ""
	s.mu.Unlock()
	if needSpecCheck {
		isSpec, spErr := spec.IsSpecPath(filepath.Dir(norm))
		if spErr != nil {
			return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: check spec path %q: %v", filepath.Dir(norm), spErr))
		}
		if isSpec {
			s.mu.Lock()
			if s.rootDir == "" {
				s.rootDir = resolveScopeRoot("", norm)
				s.autoPinnedRoot = true
			}
			s.mu.Unlock()
		}
	}
	return s.reloadAndPublish()
}

func (s *Server) onDidChange(params json.RawMessage) error {
	var p DidChangeTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didChange params: %v", err))
	}
	path, err := PathFromURI(p.TextDocument.URI)
	if err != nil || path == "" {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didChange URI %q: %v", p.TextDocument.URI, err))
	}
	if len(p.ContentChanges) == 0 {
		return nil
	}
	latest := p.ContentChanges[len(p.ContentChanges)-1].Text
	norm := normalizeLSPPath(path)
	s.mu.Lock()
	s.openDocs[norm] = []byte(latest)
	s.activePath = norm
	s.mu.Unlock()
	return s.reloadAndPublish()
}

func (s *Server) onDidSave(params json.RawMessage) error {
	var p DidSaveTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didSave params: %v", err))
	}
	path, err := PathFromURI(p.TextDocument.URI)
	if err != nil || path == "" {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didSave URI %q: %v", p.TextDocument.URI, err))
	}
	norm := normalizeLSPPath(path)
	s.mu.Lock()
	if p.Text != "" {
		s.openDocs[norm] = []byte(p.Text)
	}
	s.activePath = norm
	s.mu.Unlock()
	return s.reloadAndPublish()
}

func (s *Server) onDidClose(params json.RawMessage) error {
	var p DidCloseTextDocumentParams
	if err := json.Unmarshal(params, &p); err != nil {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didClose params: %v", err))
	}
	path, err := PathFromURI(p.TextDocument.URI)
	if err != nil || path == "" {
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: invalid didClose URI %q: %v", p.TextDocument.URI, err))
	}
	norm := normalizeLSPPath(path)
	s.mu.Lock()
	delete(s.openDocs, norm)
	if s.activePath == norm || len(s.openDocs) == 0 {
		s.activePath = nextOpenDocPath(s.openDocs)
	}
	if len(s.openDocs) == 0 && s.autoPinnedRoot {
		s.rootDir = ""
		s.autoPinnedRoot = false
	}
	s.mu.Unlock()
	return s.reloadAndPublish()
}

func nextOpenDocPath(openDocs map[string][]byte) string {
	if len(openDocs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(openDocs))
	for k := range openDocs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys[0]
}

func (s *Server) handleInitialize(params json.RawMessage) (any, *ResponseError) {
	var p InitializeParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid initialize params: %v", err)}
		}
	}
	root := ""
	if p.RootURI != "" {
		parsed, err := PathFromURI(p.RootURI)
		if err != nil {
			return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid rootUri %q: %v", p.RootURI, err)}
		}
		root = parsed
	}
	if root == "" && strings.TrimSpace(p.RootPath) != "" {
		root = normalizeLSPPath(p.RootPath)
	}
	s.mu.Lock()
	s.rootDir = root
	s.autoPinnedRoot = false
	s.mu.Unlock()

	return InitializeResult{
		ServerInfo: &ServerInfo{Name: "choreo-lsp", Version: "0.1.0"},
		Capabilities: ServerCapabilities{
			TextDocumentSync: &TextDocumentSyncOptions{
				OpenClose: true,
				Change:    1,
				Save:      true,
			},
			CompletionProvider: &CompletionOptions{
				TriggerCharacters: []string{".", " ", "@", "(", ":"},
			},
			SemanticTokensProvider:     defaultSemanticTokensOptions(),
			HoverProvider:              true,
			DefinitionProvider:         true,
			ReferencesProvider:         true,
			DocumentSymbolProvider:     true,
			DocumentFormattingProvider: true,
		},
	}, nil
}

func (s *Server) handleDefinition(params json.RawMessage) (any, *ResponseError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid definition params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if dc.idx == nil {
		return []Location{}, nil
	}
	line, col, _ := PositionToSpec(dc.src, p.Position)
	ent := dc.idx.lookupAt(dc.path, line, col)
	if ent == nil || len(ent.defs) == 0 {
		return []Location{}, nil
	}
	locs, err := s.spansToLocations(ent.defs)
	if err != nil {
		return nil, &ResponseError{Code: -32603, Message: err.Error()}
	}
	return locs, nil
}

func (s *Server) handleReferences(params json.RawMessage) (any, *ResponseError) {
	var p ReferenceParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid references params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if dc.idx == nil {
		return []Location{}, nil
	}
	line, col, _ := PositionToSpec(dc.src, p.Position)
	ent := dc.idx.lookupAt(dc.path, line, col)
	if ent == nil {
		return []Location{}, nil
	}
	var spans []spec.Span
	if p.Context.IncludeDeclaration {
		spans = append(spans, ent.defs...)
	}
	spans = append(spans, ent.refs...)
	locs, err := s.spansToLocations(spans)
	if err != nil {
		return nil, &ResponseError{Code: -32603, Message: err.Error()}
	}
	return locs, nil
}

func (s *Server) handleHover(params json.RawMessage) (any, *ResponseError) {
	var p TextDocumentPositionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid hover params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if dc.idx == nil {
		return nil, nil
	}
	line, col, _ := PositionToSpec(dc.src, p.Position)
	if ent := dc.idx.lookupAt(dc.path, line, col); ent != nil && ent.hover != "" {
		return &Hover{
			Contents: MarkupContent{
				Kind:  "markdown",
				Value: ent.hover,
			},
		}, nil
	}
	if hover := hoverEncryptAt(dc.fileAST, line, col); hover != "" {
		return &Hover{
			Contents: MarkupContent{
				Kind:  "markdown",
				Value: hover,
			},
		}, nil
	}
	return nil, nil
}

func (s *Server) handleDocumentSymbol(params json.RawMessage) (any, *ResponseError) {
	var p DocumentSymbolParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid documentSymbol params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if dc.fileAST == nil {
		return []DocumentSymbol{}, nil
	}
	return docSymbolsForFile(dc.fileAST, dc.src), nil
}

func (s *Server) handleFormatting(params json.RawMessage) (any, *ResponseError) {
	var p DocumentFormattingParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid formatting params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if len(dc.src) == 0 {
		return []TextEdit{}, nil
	}
	formatted, fmtErr := spec.FormatSource(dc.path, dc.src)
	if fmtErr != nil || bytes.Equal(dc.src, formatted) {
		return []TextEdit{}, nil
	}
	return []TextEdit{
		{
			NewText: string(formatted),
			Range: Range{
				Start: Position{Line: 0, Character: 0},
				End:   endPositionOfBytes(dc.src),
			},
		},
	}, nil
}

func (s *Server) handleCompletion(params json.RawMessage) (any, *ResponseError) {
	var p CompletionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid completion params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	rawPrefix := linePrefixAt(dc.src, p.Position)
	curLine1 := p.Position.Line + 1
	var items []CompletionItem
	if encItems, ok := completeEncryptContext(rawPrefix, dc.fileAST, curLine1); ok {
		items = encItems
	} else if isFieldAttrPrefix(rawPrefix) {
		items = fieldAttrCompletions()
	} else {
		prefix := strings.TrimSpace(rawPrefix)
		curCtx, inScenario := activeScopeAtLine(dc.fileAST, curLine1)
		items = completeForPrefix(prefix, dc.ws, curCtx, inScenario)
	}
	return CompletionList{
		IsIncomplete: false,
		Items:        items,
	}, nil
}

func (s *Server) spansToLocations(spans []spec.Span) ([]Location, error) {
	out := make([]Location, 0, len(spans))
	for _, sp := range spans {
		if sp.File == "" || !isValidSpan(sp) {
			continue
		}
		norm := normalizeLSPPath(sp.File)
		src, err := s.documentSource(norm)
		if err != nil {
			return nil, fmt.Errorf("read document %s: %w", norm, err)
		}
		out = append(out, Location{
			URI:   URIForPath(norm),
			Range: SpanToRange(src, sp),
		})
	}
	return out, nil
}

func activeScopeAtLine(f *spec.File, line1 int) (ctxName string, inScenario bool) {
	if f == nil {
		return "", false
	}
	for _, ctx := range f.Contexts {
		if ctx.Span.Contains(line1, 1) || (ctx.Span.Start.Line <= line1 && ctx.Span.End.Line >= line1) {
			return ctx.Name, false
		}
	}
	for _, sc := range f.Scenarios {
		if sc.Span.Contains(line1, 1) || (sc.Span.Start.Line <= line1 && sc.Span.End.Line >= line1) {
			return "", true
		}
	}
	return "", false
}

func completeForPrefix(prefix string, ws *spec.Workspace, curCtx string, inScenario bool) []CompletionItem {
	switch {
	case strings.HasSuffix(prefix, "@"):
		return fieldAttrCompletions()
	case hasLineKeyword(prefix, "publishes"), hasLineKeyword(prefix, "on contract"):
		return completeContracts(ws)
	case hasLineKeyword(prefix, "projects"):
		return completeProjections(ws, curCtx)
	case hasLineKeyword(prefix, "triggers"):
		return completePolicies(ws, curCtx)
	case hasLineKeyword(prefix, "aggregate"):
		return completeAggregates(ws, curCtx)
	case hasLineKeyword(prefix, "by"):
		return completeActors(ws, completionContext(prefix, curCtx))
	case hasLineKeyword(prefix, "from"), hasLineKeyword(prefix, "calls"):
		return completeExternals(ws, completionContext(prefix, curCtx))
	case hasLineKeyword(prefix, "emits"), hasLineKeyword(prefix, "on "):
		return completeEvents(ws, curCtx, inScenario)
	case hasLineKeyword(prefix, "dispatches"), hasLineKeyword(prefix, "step "):
		return completeCommands(ws, curCtx, inScenario || hasLineKeyword(prefix, "step "))
	default:
		return defaultKeywordCompletions()
	}
}

func fieldAttrCompletions() []CompletionItem {
	return []CompletionItem{
		{Label: "encrypt", Detail: "Envelope-encrypted field (@encrypt(erasable|rotatable [, by: <field>]))", Kind: compKindProperty},
		{Label: "optional", Detail: "Optional event field (Go pointer or omitempty/omitzero)", Kind: compKindProperty},
		{Label: "nullable", Detail: "Nullable event field (Go pointer or omitempty/omitzero)", Kind: compKindProperty},
	}
}

func isFieldAttrPrefix(rawPrefix string) bool {
	at := strings.LastIndexByte(rawPrefix, '@')
	if at < 0 {
		return false
	}
	if at > 0 && rawPrefix[at-1] != ' ' && rawPrefix[at-1] != '\t' {
		return false
	}
	rest := rawPrefix[at+1:]
	for i := 0; i < len(rest); i++ {
		if !isSemIdentStart(rune(rest[i])) {
			return false
		}
	}
	return true
}

func completeEncryptContext(rawPrefix string, f *spec.File, line1 int) ([]CompletionItem, bool) {
	idx := strings.LastIndex(rawPrefix, "@encrypt(")
	if idx < 0 {
		return nil, false
	}
	inside := rawPrefix[idx+len("@encrypt("):]
	if strings.ContainsRune(inside, ')') {
		return nil, false
	}
	commaIdx := strings.IndexByte(inside, ',')
	if commaIdx < 0 {
		return []CompletionItem{
			{
				Label:  "erasable",
				Detail: "GDPR crypto-shredding via DestroyKeys (non-rotatable DEK)",
				Kind:   compKindKeyword,
			},
			{
				Label:  "rotatable",
				Detail: "Operational secret rotation via RotateKey / RewrapKeys",
				Kind:   compKindKeyword,
			},
		}, true
	}
	afterComma := inside[commaIdx+1:]
	if !strings.ContainsRune(afterComma, ':') {
		return []CompletionItem{
			{
				Label:      "by:",
				Detail:     "Explicit DEK scope key field in this fields block",
				InsertText: "by: ",
				Kind:       compKindKeyword,
			},
		}, true
	}
	return completeScopeFieldsAtLine(f, line1, currentFieldNameFromPrefix(rawPrefix)), true
}

func currentFieldNameFromPrefix(rawPrefix string) string {
	segment := rawPrefix
	if semi := strings.LastIndexByte(segment, ';'); semi >= 0 {
		segment = segment[semi+1:]
	}
	colon := strings.IndexByte(segment, ':')
	if colon <= 0 {
		return ""
	}
	parts := strings.Fields(segment[:colon])
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func completeScopeFieldsAtLine(f *spec.File, line1 int, curField string) []CompletionItem {
	fields := findFieldsBlockAtLine(f, line1)
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(fields))
	var items []CompletionItem
	for i := range fields {
		fd := &fields[i]
		if fd.Name == "" || fd.Name == curField || fd.Encrypt != nil || seen[fd.Name] {
			continue
		}
		seen[fd.Name] = true
		items = append(items, CompletionItem{
			Label:  fd.Name,
			Detail: "field (" + fd.Type + ")",
			Kind:   compKindProperty,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func findFieldsBlockAtLine(f *spec.File, line1 int) []spec.FieldDecl {
	if f == nil {
		return nil
	}
	for _, ctx := range f.Contexts {
		for _, ct := range ctx.Contracts {
			if spanLineRangeContains(ct.FieldsSpan, ct.Span, line1, ct.Fields) {
				return ct.Fields
			}
		}
		for _, ev := range ctx.Events {
			if spanLineRangeContains(ev.FieldsSpan, ev.Span, line1, ev.Fields) {
				return ev.Fields
			}
		}
	}
	return nil
}

func spanLineRangeContains(fieldsSpan, ownerSpan spec.Span, line1 int, fields []spec.FieldDecl) bool {
	if fieldsSpan.Start.Line > 0 {
		endLine := fieldsSpan.End.Line
		if endLine < fieldsSpan.Start.Line {
			endLine = ownerSpan.End.Line
		}
		if line1 >= fieldsSpan.Start.Line && (endLine == 0 || line1 <= endLine) {
			return true
		}
	}
	for i := range fields {
		if fields[i].Span.Start.Line == line1 {
			return true
		}
	}
	return false
}

func hasLineKeyword(prefix, kw string) bool {
	return prefix == strings.TrimSpace(kw) || strings.HasPrefix(prefix, strings.TrimSpace(kw)+" ") ||
		strings.Contains(" "+prefix, " "+kw)
}

func completeContracts(ws *spec.Workspace) []CompletionItem {
	if ws == nil {
		return nil
	}
	var items []CompletionItem
	for _, bc := range sortedContextKeys(ws) {
		for _, ct := range ws.Contexts[bc].Contracts {
			items = append(items, CompletionItem{
				Label:  ct.ID,
				Detail: "contract (" + bc + ")",
				Kind:   compKindInterface,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completeEvents(ws *spec.Workspace, curCtx string, qualified bool) []CompletionItem {
	if ws == nil {
		return nil
	}
	seen := make(map[string]bool)
	var items []CompletionItem
	for _, bc := range sortedContextKeys(ws) {
		if !qualified && curCtx != "" && bc != curCtx {
			continue
		}
		for _, ev := range ws.Contexts[bc].Events {
			label := ev.Name
			if qualified {
				label = bc + "." + ev.Name
			}
			if seen[label] {
				continue
			}
			seen[label] = true
			items = append(items, CompletionItem{
				Label:  label,
				Detail: fmt.Sprintf("event v%d (%s)", ev.Version, bc),
				Kind:   compKindEvent,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completeCommands(ws *spec.Workspace, curCtx string, qualified bool) []CompletionItem {
	if ws == nil {
		return nil
	}
	var items []CompletionItem
	for _, bc := range sortedContextKeys(ws) {
		if !qualified && curCtx != "" && bc != curCtx {
			continue
		}
		for _, cmd := range ws.Contexts[bc].Commands {
			label := cmd.Name
			if qualified {
				label = bc + "." + cmd.Name
			}
			items = append(items, CompletionItem{
				Label:  label,
				Detail: "command (" + bc + ")",
				Kind:   compKindFunction,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completeProjections(ws *spec.Workspace, curCtx string) []CompletionItem {
	if ws == nil || curCtx == "" || ws.Contexts[curCtx] == nil {
		return nil
	}
	projs := ws.Contexts[curCtx].Projections
	items := make([]CompletionItem, 0, len(projs))
	for _, pr := range projs {
		items = append(items, CompletionItem{
			Label:  pr.Name,
			Detail: "projection (" + pr.Table + ")",
			Kind:   compKindStruct,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completePolicies(ws *spec.Workspace, curCtx string) []CompletionItem {
	if ws == nil || curCtx == "" || ws.Contexts[curCtx] == nil {
		return nil
	}
	pols := ws.Contexts[curCtx].Policies
	items := make([]CompletionItem, 0, len(pols))
	for _, pol := range pols {
		items = append(items, CompletionItem{
			Label:  pol.Name,
			Detail: "policy (" + curCtx + ")",
			Kind:   compKindInterface,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completionContext(prefix, curCtx string) string {
	if curCtx != "" {
		return curCtx
	}
	if idx := strings.Index(prefix, "step "); idx >= 0 {
		rest := strings.TrimSpace(prefix[idx+len("step "):])
		if dot := strings.IndexByte(rest, '.'); dot > 0 {
			return rest[:dot]
		}
	}
	return ""
}

func completeActors(ws *spec.Workspace, curCtx string) []CompletionItem {
	if ws == nil {
		return nil
	}
	var names []string
	if curCtx != "" && ws.Contexts[curCtx] != nil {
		for _, act := range ws.Contexts[curCtx].Actors {
			names = append(names, act.Name)
		}
		return completeUniqueNamed(names, "actor ("+curCtx+")", compKindClass)
	}
	for _, bc := range sortedContextKeys(ws) {
		for _, act := range ws.Contexts[bc].Actors {
			names = append(names, act.Name)
		}
	}
	return completeUniqueNamed(names, "actor", compKindClass)
}

func completeExternals(ws *spec.Workspace, curCtx string) []CompletionItem {
	if ws == nil {
		return nil
	}
	var names []string
	if curCtx != "" && ws.Contexts[curCtx] != nil {
		for _, ext := range ws.Contexts[curCtx].Externals {
			names = append(names, ext.Name)
		}
		return completeUniqueNamed(names, "external ("+curCtx+")", compKindInterface)
	}
	for _, bc := range sortedContextKeys(ws) {
		for _, ext := range ws.Contexts[bc].Externals {
			names = append(names, ext.Name)
		}
	}
	return completeUniqueNamed(names, "external", compKindInterface)
}

func completeUniqueNamed(names []string, detail string, kind int) []CompletionItem {
	seen := make(map[string]bool, len(names))
	items := make([]CompletionItem, 0, len(names))
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		items = append(items, CompletionItem{
			Label:  name,
			Detail: detail,
			Kind:   kind,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func completeAggregates(ws *spec.Workspace, curCtx string) []CompletionItem {
	if ws == nil || curCtx == "" || ws.Contexts[curCtx] == nil {
		return nil
	}
	aggs := ws.Contexts[curCtx].Aggregates
	items := make([]CompletionItem, 0, len(aggs))
	for _, agg := range aggs {
		items = append(items, CompletionItem{
			Label:  agg.Name,
			Detail: "aggregate (" + curCtx + ")",
			Kind:   compKindClass,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return items
}

func defaultKeywordCompletions() []CompletionItem {
	keywords := []string{
		"actor", "external", "context", "aggregate", "projection",
		"contract", "event", "command", "on", "policy", "scenario", "step",
		"by", "from", "calls", "frozen", "deprecated", "upcasts", "snapshot", "every",
		"partition", "table", "delivery", "inline", "async",
		"operation", "name", "rejects", "emits", "projects", "publishes",
		"triggers", "dispatches", "via", "when", "noop", "rejected", "fields",
	}
	items := make([]CompletionItem, len(keywords))
	for i, kw := range keywords {
		items[i] = CompletionItem{Label: kw, Kind: compKindKeyword}
	}
	return items
}
