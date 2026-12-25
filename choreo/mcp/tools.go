package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
	"eventsalsa.dev/choreo/viewer"
)

// InlineFile provides a virtual .choreo file path and its UTF-8 source text.
type InlineFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type lintArgs struct {
	Path      string       `json:"path"`
	BasePath  string       `json:"base_path"`
	Files     []InlineFile `json:"files"`
	BaseFiles []InlineFile `json:"base_files"`
	Strict    bool         `json:"strict"`
}

type fmtArgs struct {
	Path  string       `json:"path"`
	Files []InlineFile `json:"files"`
}

type renderArgs struct {
	BundleAssets *bool        `json:"bundle_assets"`
	Path         string       `json:"path"`
	Theme        string       `json:"theme"`
	Title        string       `json:"title"`
	OutputPath   string       `json:"output_path"`
	Files        []InlineFile `json:"files"`
	InlineHTML   bool         `json:"inline_html"`
}

type diagnosticDTO struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Message  string `json:"message"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	EndLine  int    `json:"end_line"`
	EndCol   int    `json:"end_col"`
}

type lintResult struct {
	Diagnostics  []diagnosticDTO `json:"diagnostics"`
	Contexts     int             `json:"contexts"`
	Scenarios    int             `json:"scenarios"`
	ErrorCount   int             `json:"error_count"`
	WarningCount int             `json:"warning_count"`
	OK           bool            `json:"ok"`
	Strict       bool            `json:"strict"`
}

type fmtFileResult struct {
	Path      string `json:"path"`
	Formatted string `json:"formatted"`
	Changed   bool   `json:"changed"`
}

type fmtResult struct {
	Files   []fmtFileResult `json:"files"`
	Changed bool            `json:"changed"`
}

type renderSummary struct {
	BoundedContexts []string `json:"bounded_contexts"`
	Contexts        int      `json:"contexts"`
	Flows           int      `json:"flows"`
	Nodes           int      `json:"nodes"`
	Edges           int      `json:"edges"`
	Contracts       int      `json:"contracts"`
}

type renderResult struct {
	viewer.Payload
	OutputPath   string        `json:"output_path,omitempty"`
	Title        string        `json:"title,omitempty"`
	Summary      renderSummary `json:"summary"`
	Bytes        int           `json:"bytes"`
	BundleAssets bool          `json:"bundle_assets"`
	OK           bool          `json:"ok"`
}

func boolPtr(v bool) *bool {
	return &v
}

func fileInputProperties() map[string]any {
	return map[string]any{
		"files": map[string]any{
			"type":        "array",
			"description": "Inline .choreo files ({path, content}) parsed in memory without touching disk.",
			"items": map[string]any{
				"type":     "object",
				"required": []string{"path", "content"},
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "Virtual file path used in diagnostics."},
					"content": map[string]any{"type": "string", "description": "Raw .choreo file contents."},
				},
			},
		},
		"path": map[string]any{
			"type":        "string",
			"description": "File or directory path inside a configured -root directory.",
		},
	}
}

func (s *Server) toolDefinitions() []Tool {
	lintProps := fileInputProperties()
	lintProps["base_files"] = map[string]any{
		"type":        "array",
		"description": "Optional baseline inline .choreo files for compatibility checks.",
		"items": map[string]any{
			"type":     "object",
			"required": []string{"path", "content"},
			"properties": map[string]any{
				"path":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			},
		},
	}
	lintProps["base_path"] = map[string]any{
		"type":        "string",
		"description": "Optional baseline file or directory path inside a configured -root directory.",
	}
	lintProps["strict"] = map[string]any{
		"type":        "boolean",
		"description": "Treat warnings as errors.",
	}

	renderProps := fileInputProperties()
	renderProps["theme"] = map[string]any{
		"type":        "string",
		"description": "Initial viewer theme (system, stickies-dark, or stickies-light).",
		"enum":        []string{viewer.ThemeSystem, viewer.ThemeStickiesDark, viewer.ThemeStickiesLight},
	}
	renderProps["title"] = map[string]any{
		"type":        "string",
		"description": "Custom HTML title.",
	}
	renderProps["bundle_assets"] = map[string]any{
		"type":        "boolean",
		"description": "Inline Cytoscape and Dagre JS for self-contained offline HTML; false uses pinned jsDelivr URLs.",
	}
	renderProps["output_path"] = map[string]any{
		"type":        "string",
		"description": "Optional HTML output path inside a configured -root directory.",
	}
	renderProps["inline_html"] = map[string]any{
		"type":        "boolean",
		"description": "Embed full HTML in the tool result content array (disabled by default to avoid large context payloads).",
	}

	renderUI := map[string]any{
		"ui": UIMeta{
			ResourceURI: s.viewerResourceURI(),
		},
	}
	if s.supportsAntigravityUI() {
		entrypoints := make([]map[string]string, 0, 2)
		if s.antigravityAuxPane {
			entrypoints = append(entrypoints, map[string]string{
				"type":  antigravityEntryAuxPane,
				"title": antigravityViewerTabTitle,
			})
		}
		if s.antigravityGlobal {
			entrypoints = append(entrypoints, map[string]string{
				"type":  antigravityEntryGlobal,
				"title": antigravityViewerTabTitle,
			})
		}
		renderUI[antigravityUIExtensionID] = map[string]any{
			"entrypoints": entrypoints,
		}
	}

	return []Tool{
		{
			Name:        "choreo_lint",
			Title:       "Lint .choreo Specifications",
			Description: "Parse and semantically lint one or more .choreo files, with optional baseline compatibility checks and strict warning mode.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           lintProps,
				"additionalProperties": false,
			},
			Annotations: &ToolAnnotations{
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
				OpenWorldHint:   boolPtr(false),
			},
		},
		{
			Name:        "choreo_fmt",
			Title:       "Format .choreo Specifications",
			Description: "Canonically format one or more .choreo files in memory without modifying files on disk.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           fileInputProperties(),
				"additionalProperties": false,
			},
			Annotations: &ToolAnnotations{
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
				OpenWorldHint:   boolPtr(false),
			},
		},
		{
			Name:        "choreo_render",
			Title:       "Render Choreography Map",
			Description: "Validate and compile .choreo specifications into a choreography snapshot and interactive MCP App viewer (ui://choreo/viewer, distinct from standalone CLI browser HTML). Use this instead of CLI 'choreo render -output' for in-chat/in-host visualization, passing 'path' when -root is configured or inline 'files' when -root is unset.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           renderProps,
				"additionalProperties": false,
			},
			Annotations: &ToolAnnotations{
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
				OpenWorldHint:   boolPtr(false),
			},
			Meta: renderUI,
		},
		{
			Name:        "choreo_grammar",
			Title:       ".choreo Grammar Reference",
			Description: "Return the concise built-in .choreo DSL syntax and diagnostic code reference.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
			Annotations: &ToolAnnotations{
				ReadOnlyHint:    boolPtr(true),
				DestructiveHint: boolPtr(false),
				IdempotentHint:  boolPtr(true),
				OpenWorldHint:   boolPtr(false),
			},
		},
	}
}

func (s *Server) callTool(name string, rawArgs json.RawMessage) (ToolCallResult, *ResponseError) {
	switch name {
	case "choreo_lint":
		return s.handleLint(rawArgs)
	case "choreo_fmt":
		return s.handleFmt(rawArgs)
	case "choreo_render":
		return s.handleRender(rawArgs)
	case "choreo_grammar":
		return ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: spec.GrammarReference()}},
		}, nil
	default:
		return ToolCallResult{}, &ResponseError{
			Code:    errInvalidParams,
			Message: fmt.Sprintf("unknown tool %q", name),
		}
	}
}

func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var args T
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return args, err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return args, errors.New("unexpected trailing JSON input")
	}
	return args, nil
}

func (s *Server) handleLint(rawArgs json.RawMessage) (ToolCallResult, *ResponseError) {
	args, err := decodeArgs[lintArgs](rawArgs)
	if err != nil {
		return ToolCallResult{}, &ResponseError{Code: errInvalidParams, Message: fmt.Sprintf("invalid choreo_lint arguments: %v", err)}
	}
	files, err := s.resolveInputFiles(args.Files, args.Path)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	baseWS, err := s.loadOptionalBase(args.BaseFiles, args.BasePath)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	ws, diags, err := parseAndLint(files, baseWS)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	res := buildLintResult(ws, diags, args.Strict)
	summary := fmt.Sprintf(
		"choreo lint %s: %d error(s), %d warning(s) across %d context(s), %d scenario(s).",
		passFailWord(res.OK), res.ErrorCount, res.WarningCount, res.Contexts, res.Scenarios,
	)
	if !res.OK && len(diags) > 0 {
		summary += "\n" + formatDiagnosticsBrief(diags)
	}
	return ToolCallResult{
		Content:           []ContentItem{{Type: "text", Text: summary}},
		StructuredContent: res,
		IsError:           !res.OK,
	}, nil
}

func (s *Server) handleFmt(rawArgs json.RawMessage) (ToolCallResult, *ResponseError) {
	args, err := decodeArgs[fmtArgs](rawArgs)
	if err != nil {
		return ToolCallResult{}, &ResponseError{Code: errInvalidParams, Message: fmt.Sprintf("invalid choreo_fmt arguments: %v", err)}
	}
	files, err := s.resolveInputFiles(args.Files, args.Path)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	out := fmtResult{Files: make([]fmtFileResult, 0, len(files))}
	for _, f := range files {
		formatted, fErr := spec.FormatSource(f.Path, []byte(f.Content))
		if fErr != nil {
			return toolErrorResult(fmt.Sprintf("format %s: %v", f.Path, fErr)), nil
		}
		changed := string(formatted) != f.Content
		if changed {
			out.Changed = true
		}
		out.Files = append(out.Files, fmtFileResult{
			Path:      f.Path,
			Formatted: string(formatted),
			Changed:   changed,
		})
	}
	msg := fmt.Sprintf("Formatted %d file(s) (changed: %t).", len(out.Files), out.Changed)
	return ToolCallResult{
		Content:           []ContentItem{{Type: "text", Text: msg}},
		StructuredContent: out,
	}, nil
}

func (s *Server) handleRender(rawArgs json.RawMessage) (ToolCallResult, *ResponseError) {
	args, err := decodeArgs[renderArgs](rawArgs)
	if err != nil {
		return ToolCallResult{}, &ResponseError{Code: errInvalidParams, Message: fmt.Sprintf("invalid choreo_render arguments: %v", err)}
	}
	if s.isEmptyAntigravityLaunch(&args) {
		return s.handleLatestRender(), nil
	}
	files, err := s.resolveInputFiles(args.Files, args.Path)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	bundle := !s.cfg.CDNAssets
	if args.BundleAssets != nil {
		bundle = *args.BundleAssets
	}
	theme, err := viewer.NormalizeTheme(args.Theme)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	ws, diags, err := parseAndLint(files, nil)
	if err != nil {
		return toolErrorResult(err.Error()), nil
	}
	if hasErrors(diags, false) {
		res := buildLintResult(ws, diags, false)
		return ToolCallResult{
			Content:           []ContentItem{{Type: "text", Text: "choreo render failed validation:\n" + formatDiagnosticsBrief(diags)}},
			StructuredContent: res,
			IsError:           true,
		}, nil
	}
	snap, err := spec.CompilePreviewSnapshot(ws)
	if err != nil {
		return toolErrorResult(fmt.Sprintf("compile snapshot: %v", err)), nil
	}
	opts := viewer.Options{
		Title:        args.Title,
		Theme:        theme,
		BundleAssets: bundle,
		Aggregates:   viewer.NewAggregateLookup(spec.AggregateOwnership(ws)),
	}
	payload, err := viewer.BuildSnapshotPayload(snap, opts)
	if err != nil {
		return toolErrorResult(fmt.Sprintf("build viewer payload: %v", err)), nil
	}
	htmlBytes, err := viewer.RenderSnapshot(snap, opts)
	if err != nil {
		return toolErrorResult(fmt.Sprintf("render html: %v", err)), nil
	}
	return s.buildRenderResponse(&args, bundle, payload, htmlBytes)
}

func (s *Server) buildRenderResponse(
	args *renderArgs,
	bundle bool,
	payload viewer.Payload,
	htmlBytes []byte,
) (ToolCallResult, *ResponseError) {
	summary := summarizeSnapshot(payload.Snapshot)
	res := renderResult{
		Payload:      payload,
		OK:           true,
		Title:        strings.TrimSpace(args.Title),
		BundleAssets: bundle,
		Bytes:        len(htmlBytes),
		Summary:      summary,
	}
	text := fmt.Sprintf(
		"Rendered choreography map (%d context(s), %d flow(s), %d node(s), %d edge(s), %d contract(s), %d bytes HTML).",
		summary.Contexts, summary.Flows, summary.Nodes, summary.Edges, summary.Contracts, len(htmlBytes),
	)
	content := []ContentItem{{Type: "text", Text: text}}

	if strings.TrimSpace(args.OutputPath) != "" {
		written, err := s.roots.WriteFile(args.OutputPath, htmlBytes)
		if err != nil {
			return toolErrorResult(err.Error()), nil
		}
		res.OutputPath = written
		content[0].Text += fmt.Sprintf(" Saved to %s.", written)
		return ToolCallResult{Content: content, StructuredContent: res}, nil
	}

	uri, name, stored := s.renders.putWithResult(htmlBytes, res.Title, &res)
	if stored {
		sz := int64(len(htmlBytes))
		content = append(content, ContentItem{
			Type:     "resource_link",
			URI:      uri,
			Name:     name,
			MIMEType: "text/html",
			Size:     &sz,
		})
	} else {
		content[0].Text += " Exceeds retention limit; not stored as a resource."
	}
	if args.InlineHTML {
		if stored {
			content = append(content, ContentItem{
				Type: "resource",
				Resource: &ResourceContents{
					URI:      uri,
					MIMEType: "text/html",
					Text:     string(htmlBytes),
				},
			})
		} else {
			content = append(content, ContentItem{
				Type: "text",
				Text: string(htmlBytes),
			})
		}
	}
	return ToolCallResult{
		Content:           content,
		StructuredContent: res,
	}, nil
}

func (s *Server) isEmptyAntigravityLaunch(args *renderArgs) bool {
	if !s.supportsAntigravityUI() {
		return false
	}
	return len(args.Files) == 0 &&
		strings.TrimSpace(args.Path) == "" &&
		strings.TrimSpace(args.OutputPath) == "" &&
		!args.InlineHTML
}

func (s *Server) handleLatestRender() ToolCallResult {
	res, uri, name, ok := s.renders.latest()
	if !ok {
		return ToolCallResult{
			Content: []ContentItem{{
				Type: "text",
				Text: "No choreography map has been rendered yet. Ask the agent to call choreo_render with a .choreo spec path or inline files.",
			}},
		}
	}
	text := fmt.Sprintf(
		"Showing latest rendered choreography map (%d context(s), %d flow(s), %d node(s), %d edge(s), %d contract(s), %d bytes HTML).",
		res.Summary.Contexts, res.Summary.Flows, res.Summary.Nodes, res.Summary.Edges, res.Summary.Contracts, res.Bytes,
	)
	content := []ContentItem{{Type: "text", Text: text}}
	if uri != "" && name != "" {
		sz := int64(res.Bytes)
		content = append(content, ContentItem{
			Type:     "resource_link",
			URI:      uri,
			Name:     name,
			MIMEType: "text/html",
			Size:     &sz,
		})
	}
	return ToolCallResult{
		Content:           content,
		StructuredContent: res,
	}
}

func (s *Server) resolveInputFiles(inline []InlineFile, rawPath string) ([]InlineFile, error) {
	hasInline := len(inline) > 0
	hasPath := strings.TrimSpace(rawPath) != ""
	switch {
	case hasInline && hasPath:
		return nil, errors.New("provide either 'files' or 'path', not both")
	case !hasInline && !hasPath:
		return nil, errors.New("provide either 'files' or 'path'")
	case hasPath:
		return s.roots.LoadSpecPath(rawPath)
	default:
		return validateInlineFiles(inline)
	}
}

func (s *Server) loadOptionalBase(baseFiles []InlineFile, basePath string) (*spec.Workspace, error) {
	hasInline := len(baseFiles) > 0
	hasPath := strings.TrimSpace(basePath) != ""
	if !hasInline && !hasPath {
		return nil, nil
	}
	if hasInline && hasPath {
		return nil, errors.New("provide either 'base_files' or 'base_path', not both")
	}
	var files []InlineFile
	var err error
	if hasPath {
		files, err = s.roots.LoadSpecPath(basePath)
	} else {
		files, err = validateInlineFiles(baseFiles)
	}
	if err != nil {
		return nil, err
	}
	ws, parseDiags := parseWorkspace(files)
	if hasErrors(parseDiags, false) {
		return nil, fmt.Errorf("baseline spec has parse errors: %s", parseDiags[0].String())
	}
	return ws, nil
}

func validateInlineFiles(files []InlineFile) ([]InlineFile, error) {
	if len(files) > maxInlineFiles {
		return nil, fmt.Errorf("too many inline files (%d > %d)", len(files), maxInlineFiles)
	}
	seen := make(map[string]bool, len(files))
	out := make([]InlineFile, 0, len(files))
	total := 0
	for _, f := range files {
		trimmed := strings.TrimSpace(f.Path)
		if trimmed == "" {
			return nil, errors.New("inline file path cannot be empty")
		}
		name := path.Clean(filepath.ToSlash(trimmed))
		if name == "." || name == ".." || strings.HasPrefix(name, "../") {
			return nil, fmt.Errorf("invalid inline file path %q", trimmed)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate inline file path %q", name)
		}
		seen[name] = true
		if len(f.Content) > maxSpecFileBytes {
			return nil, fmt.Errorf("inline file %q exceeds maximum allowed size (%d bytes)", name, maxSpecFileBytes)
		}
		total += len(f.Content)
		if total > maxTotalInlineBytes {
			return nil, fmt.Errorf("combined inline files exceed maximum %d bytes", maxTotalInlineBytes)
		}
		out = append(out, InlineFile{Path: name, Content: f.Content})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func parseWorkspace(files []InlineFile) (*spec.Workspace, []spec.Diagnostic) {
	parsed := make([]*spec.File, 0, len(files))
	var diags []spec.Diagnostic
	for _, f := range files {
		pf, pDiags := spec.ParseFile(f.Path, []byte(f.Content))
		parsed = append(parsed, pf)
		diags = append(diags, pDiags...)
	}
	return spec.MergeFiles("", parsed...), diags
}

func parseAndLint(files []InlineFile, baseWS *spec.Workspace) (*spec.Workspace, []spec.Diagnostic, error) {
	ws, parseDiags := parseWorkspace(files)
	all := make([]spec.Diagnostic, 0, len(parseDiags))
	all = append(all, parseDiags...)
	lintDiags, err := lint.Analyze(ws, lint.Config{BaseWorkspace: baseWS})
	if err != nil {
		return nil, nil, err
	}
	all = append(all, lintDiags...)
	return ws, all, nil
}

func buildLintResult(ws *spec.Workspace, diags []spec.Diagnostic, strict bool) lintResult {
	dtos := make([]diagnosticDTO, 0, len(diags))
	errCount := 0
	warnCount := 0
	for i := range diags {
		d := &diags[i]
		switch d.Severity {
		case spec.SeverityError:
			errCount++
		case spec.SeverityWarning:
			warnCount++
		default:
		}
		dtos = append(dtos, diagnosticDTO{
			Code:     d.Code,
			Severity: string(d.Severity),
			File:     d.Span.File,
			Line:     d.Span.Start.Line,
			Col:      d.Span.Start.Column,
			EndLine:  d.Span.End.Line,
			EndCol:   d.Span.End.Column,
			Message:  d.Message,
		})
	}
	contexts := 0
	scenarios := 0
	if ws != nil {
		contexts = len(ws.Contexts)
		scenarios = len(ws.Scenarios)
	}
	ok := errCount == 0 && (!strict || warnCount == 0)
	return lintResult{
		OK:           ok,
		Strict:       strict,
		Contexts:     contexts,
		Scenarios:    scenarios,
		ErrorCount:   errCount,
		WarningCount: warnCount,
		Diagnostics:  dtos,
	}
}

func hasErrors(diags []spec.Diagnostic, strict bool) bool {
	for i := range diags {
		if diags[i].Severity == spec.SeverityError || (strict && diags[i].Severity == spec.SeverityWarning) {
			return true
		}
	}
	return false
}

func formatDiagnosticsBrief(diags []spec.Diagnostic) string {
	const maxShown = 25
	var b strings.Builder
	limit := min(len(diags), maxShown)
	for i := range limit {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(diags[i].String())
	}
	if len(diags) > maxShown {
		fmt.Fprintf(&b, "\n... and %d more diagnostic(s)", len(diags)-maxShown)
	}
	return b.String()
}

func summarizeSnapshot(snap *choreo.Snapshot) renderSummary {
	bcSet := make(map[string]struct{})
	contracts := make(map[string]struct{})
	for i := range snap.Nodes {
		if bc := strings.TrimSpace(snap.Nodes[i].BC); bc != "" {
			bcSet[bc] = struct{}{}
		}
		if ct := strings.TrimSpace(snap.Nodes[i].Contract); ct != "" {
			contracts[ct] = struct{}{}
		}
	}
	bcs := make([]string, 0, len(bcSet))
	for bc := range bcSet {
		bcs = append(bcs, bc)
	}
	sort.Strings(bcs)
	return renderSummary{
		BoundedContexts: bcs,
		Contexts:        len(bcs),
		Flows:           len(snap.Flows),
		Nodes:           len(snap.Nodes),
		Edges:           len(snap.Edges),
		Contracts:       len(contracts),
	}
}

func toolErrorResult(msg string) ToolCallResult {
	return ToolCallResult{
		Content: []ContentItem{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func passFailWord(ok bool) string {
	if ok {
		return "passed"
	}
	return "failed"
}
