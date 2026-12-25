// Package lsp implements a pure-stdlib JSON-RPC 2.0 Language Server for .choreo Event Storming specifications.
package lsp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"eventsalsa.dev/choreo/spec"
)

// RequestMessage represents an incoming JSON-RPC 2.0 request or notification.
type RequestMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	ID      json.RawMessage `json:"id,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// ResponseMessage represents a JSON-RPC 2.0 response payload.
type ResponseMessage struct {
	Result  any             `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
}

// ResponseError describes a JSON-RPC 2.0 error object.
type ResponseError struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

// NotificationMessage represents an outgoing server-to-client JSON-RPC 2.0 notification.
type NotificationMessage struct {
	Params  any    `json:"params"`
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
}

// Position identifies a zero-based line and UTF-16 character offset inside a document.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range spans a half-open [Start, End) region in a document.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location identifies a Range inside a document URI.
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

// Diagnostic represents a compiler or linter finding pushed via textDocument/publishDiagnostics.
type Diagnostic struct {
	Code     string `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
}

// LSP window/showMessage severity constants.
const (
	MessageTypeError   = 1
	MessageTypeWarning = 2
)

// ShowMessageParams holds parameters for window/showMessage notifications.
type ShowMessageParams struct {
	Message string `json:"message"`
	Type    int    `json:"type"`
}

// PublishDiagnosticsParams holds parameters for textDocument/publishDiagnostics.
type PublishDiagnosticsParams struct {
	URI         string       `json:"uri"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// InitializeParams carries workspace roots submitted by the LSP client.
type InitializeParams struct {
	RootURI  string `json:"rootUri"`
	RootPath string `json:"rootPath"`
}

// ServerInfo describes the Choreo language server binary metadata.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// TextDocumentSyncOptions configures full-document synchronization with open/close/save hooks.
type TextDocumentSyncOptions struct {
	Change    int  `json:"change"`
	OpenClose bool `json:"openClose"`
	Save      bool `json:"save"`
}

// CompletionOptions configures server completion triggers.
type CompletionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
	ResolveProvider   bool     `json:"resolveProvider,omitempty"`
}

// ServerCapabilities declares supported LSP features.
type ServerCapabilities struct {
	TextDocumentSync           *TextDocumentSyncOptions `json:"textDocumentSync,omitempty"`
	CompletionProvider         *CompletionOptions       `json:"completionProvider,omitempty"`
	SemanticTokensProvider     *SemanticTokensOptions   `json:"semanticTokensProvider,omitempty"`
	HoverProvider              bool                     `json:"hoverProvider,omitempty"`
	DefinitionProvider         bool                     `json:"definitionProvider,omitempty"`
	ReferencesProvider         bool                     `json:"referencesProvider,omitempty"`
	DocumentSymbolProvider     bool                     `json:"documentSymbolProvider,omitempty"`
	DocumentFormattingProvider bool                     `json:"documentFormattingProvider,omitempty"`
}

// SemanticTokensLegend defines the ordered token type and modifier tables advertised during initialize.
type SemanticTokensLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// SemanticTokensOptions configures full-document semantic token highlighting.
type SemanticTokensOptions struct {
	Legend SemanticTokensLegend `json:"legend"`
	Full   bool                 `json:"full"`
}

// SemanticTokensParams carries textDocument/semanticTokens/full request parameters.
type SemanticTokensParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// SemanticTokens returns delta-encoded 5-tuple LSP semantic token integers.
type SemanticTokens struct {
	Data []uint32 `json:"data"`
}

// InitializeResult returns server capabilities and metadata to the client.
type InitializeResult struct {
	ServerInfo   *ServerInfo        `json:"serverInfo,omitempty"`
	Capabilities ServerCapabilities `json:"capabilities"`
}

// TextDocumentItem mirrors LSP TextDocumentItem on didOpen.
type TextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Text       string `json:"text"`
	Version    int    `json:"version"`
}

// VersionedTextDocumentIdentifier identifies a versioned open document.
type VersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

// TextDocumentIdentifier identifies a document by URI.
type TextDocumentIdentifier struct {
	URI string `json:"uri"`
}

// DidOpenTextDocumentParams carries textDocument/didOpen parameters.
type DidOpenTextDocumentParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

// TextDocumentContentChangeEvent carries full-sync updated document text.
type TextDocumentContentChangeEvent struct {
	Text string `json:"text"`
}

// DidChangeTextDocumentParams carries textDocument/didChange parameters.
type DidChangeTextDocumentParams struct {
	ContentChanges []TextDocumentContentChangeEvent `json:"contentChanges"`
	TextDocument   VersionedTextDocumentIdentifier  `json:"textDocument"`
}

// DidSaveTextDocumentParams carries textDocument/didSave parameters.
type DidSaveTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Text         string                 `json:"text,omitempty"`
}

// DidCloseTextDocumentParams carries textDocument/didClose parameters.
type DidCloseTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// TextDocumentPositionParams carries document URI and cursor Position.
type TextDocumentPositionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

// ReferenceContext controls whether declarations appear in textDocument/references results.
type ReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

// ReferenceParams carries textDocument/references parameters.
type ReferenceParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
	Context      ReferenceContext       `json:"context"`
}

// MarkupContent holds plaintext or Markdown hover documentation.
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Hover returns formatted symbol documentation at the cursor position.
type Hover struct {
	Contents MarkupContent `json:"contents"`
}

// DocumentSymbolParams requests outline symbols for a document.
type DocumentSymbolParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DocumentSymbol describes a hierarchical declaration inside a .choreo file.
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Children       []DocumentSymbol `json:"children,omitempty"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Kind           int              `json:"kind"`
}

// CompletionContext provides client trigger metadata for completions.
type CompletionContext struct {
	TriggerCharacter string `json:"triggerCharacter,omitempty"`
	TriggerKind      int    `json:"triggerKind"`
}

// CompletionParams carries textDocument/completion request data.
type CompletionParams struct {
	Context      *CompletionContext     `json:"context,omitempty"`
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

// CompletionItem describes a single autocomplete suggestion.
type CompletionItem struct {
	Label      string `json:"label"`
	Detail     string `json:"detail,omitempty"`
	InsertText string `json:"insertText,omitempty"`
	Kind       int    `json:"kind"`
}

// CompletionList wraps completion candidates returned to the editor.
type CompletionList struct {
	Items        []CompletionItem `json:"items"`
	IsIncomplete bool             `json:"isIncomplete"`
}

// DocumentFormattingParams carries textDocument/formatting request parameters.
type DocumentFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// TextEdit describes a replacement range inside a document.
type TextEdit struct {
	NewText string `json:"newText"`
	Range   Range  `json:"range"`
}

// URIForPath converts a local filesystem path into a canonical file:// URI.
func URIForPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := url.URL{Scheme: "file", Path: slashed}
	return u.String()
}

// PathFromURI parses a file:// URI or plain filesystem path into a normalized absolute path.
func PathFromURI(rawURI string) (string, error) {
	trimmed := strings.TrimSpace(rawURI)
	if trimmed == "" {
		return "", nil
	}
	if !strings.Contains(trimmed, "://") {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return filepath.Clean(trimmed), nil
		}
		return abs, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid document URI %q: %w", rawURI, err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("unsupported URI scheme %q", u.Scheme)
	}
	p := filepath.FromSlash(u.Path)
	abs, absErr := filepath.Abs(p)
	if absErr != nil {
		return filepath.Clean(p), nil
	}
	return abs, nil
}

// SpanToRange converts a 1-based spec.Span into a 0-based UTF-16 LSP Range using src when available.
func SpanToRange(src []byte, sp spec.Span) Range {
	start := specPosToLSP(src, sp.Start)
	end := specPosToLSP(src, sp.End)
	if end.Line < start.Line || (end.Line == start.Line && end.Character < start.Character) {
		end = start
	}
	return Range{Start: start, End: end}
}

func specPosToLSP(src []byte, p spec.Position) Position {
	if p.Line <= 0 {
		return Position{}
	}
	line0 := p.Line - 1
	targetCol := max(p.Column-1, 0)
	if len(src) == 0 {
		return Position{Line: line0, Character: targetCol}
	}

	offset := lineStartOffset(src, p.Line)
	utf16Units := 0
	for i := 0; i < targetCol && offset < len(src); i++ {
		r, w := utf8.DecodeRune(src[offset:])
		if r == '\n' {
			break
		}
		utf16Units += max(utf16.RuneLen(r), 1)
		offset += w
	}
	return Position{Line: line0, Character: utf16Units}
}

// PositionToSpec converts a 0-based UTF-16 LSP Position to 1-based line, rune column, and byte offset.
func PositionToSpec(src []byte, pos Position) (line, col, offset int) {
	line = max(pos.Line+1, 1)
	if len(src) == 0 {
		return line, max(pos.Character+1, 1), 0
	}

	offset = lineStartOffset(src, line)
	col = 1
	units := 0
	for units < pos.Character && offset < len(src) {
		r, w := utf8.DecodeRune(src[offset:])
		if r == '\n' {
			break
		}
		rw := max(utf16.RuneLen(r), 1)
		if units+rw > pos.Character {
			break
		}
		units += rw
		offset += w
		col++
	}
	return line, col, offset
}

func lineStartOffset(src []byte, targetLine1 int) int {
	if targetLine1 <= 1 {
		return 0
	}
	cur := 1
	for i, b := range src {
		if b == '\n' {
			cur++
			if cur == targetLine1 {
				return i + 1
			}
		}
	}
	return len(src)
}

func endPositionOfBytes(src []byte) Position {
	line := 0
	lastStart := 0
	for i, b := range src {
		if b == '\n' {
			line++
			lastStart = i + 1
		}
	}
	units := 0
	for _, r := range string(src[lastStart:]) {
		units += max(utf16.RuneLen(r), 1)
	}
	return Position{Line: line, Character: units}
}

func linePrefixAt(src []byte, pos Position) string {
	_, _, off := PositionToSpec(src, pos)
	lineStart := lineStartOffset(src, max(pos.Line+1, 1))
	if off < lineStart {
		return ""
	}
	return string(src[lineStart:off])
}
