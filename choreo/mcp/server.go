package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

const (
	serverName                = "eventsalsa-choreo"
	latestProtocolVersion     = "2025-11-25"
	uiExtensionID             = "io.modelcontextprotocol/ui"
	serverInstructions        = "Use choreo_render for in-host choreography visualization: it renders the interactive ui://choreo/viewer MCP App (distinct from standalone CLI browser HTML). Even when running choreo fmt/lint or eventsalsa check-specs in shell, prefer MCP choreo_render over CLI 'choreo render -output'. Pass 'path' when this server was started with -root <dir>; otherwise pass inline 'files: [{path, content}]'. Start the server with -root <workspace> to avoid pasting large .choreo files into tool arguments."
	antigravityUIExtensionID  = "com.google.antigravity/ui"
	antigravityEntryAuxPane   = "aux_pane"
	antigravityEntryGlobal    = "global"
	antigravityViewerTabTitle = "Choreography Map"
)

var supportedProtocolVersions = []string{
	latestProtocolVersion,
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// Config configures a stdio MCP Server instance.
type Config struct {
	Version   string
	Roots     []string
	CDNAssets bool
}

// Server serves choreo MCP tools and resources over newline-delimited JSON-RPC 2.0 streams.
type Server struct {
	in                 *bufio.Reader
	out                io.Writer
	roots              *RootSet
	renders            *RenderStore
	cfg                Config
	writeMu            sync.Mutex
	antigravityAuxPane bool
	antigravityGlobal  bool
}

// NewServer constructs a Server reading from in and writing to out.
// Call Close when finished to release any opened os.Root handles.
func NewServer(in io.Reader, out io.Writer, cfg Config) (*Server, error) {
	roots, err := OpenRootSet(cfg.Roots)
	if err != nil {
		return nil, err
	}
	return &Server{
		in:      bufio.NewReader(in),
		out:     out,
		roots:   roots,
		renders: NewRenderStore(),
		cfg:     cfg,
	}, nil
}

// Close releases all opened filesystem roots.
func (s *Server) Close() error {
	return s.roots.Close()
}

// Run processes MCP JSON-RPC 2.0 messages until EOF or context cancellation.
func (s *Server) Run(ctx context.Context) error {
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		raw, err := ReadMessage(s.in)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}

		var req RequestMessage
		if uErr := json.Unmarshal(raw, &req); uErr != nil {
			if sendErr := s.sendError(json.RawMessage("null"), errParse, fmt.Sprintf("parse error: %v", uErr)); sendErr != nil {
				return sendErr
			}
			continue
		}
		if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
			if isRequestID(req.ID) {
				if sendErr := s.sendError(req.ID, errInvalidRequest, "invalid JSON-RPC 2.0 request"); sendErr != nil {
					return sendErr
				}
			}
			continue
		}

		if handleErr := s.dispatch(&req); handleErr != nil {
			return handleErr
		}
	}
}

func (s *Server) dispatch(req *RequestMessage) error {
	if !isRequestID(req.ID) {
		return nil
	}
	res, rpcErr := s.handleRequest(req.Method, req.Params)
	if rpcErr != nil {
		return s.sendError(req.ID, rpcErr.Code, rpcErr.Message)
	}
	return s.sendResult(req.ID, res)
}

func (s *Server) handleRequest(method string, rawParams json.RawMessage) (any, *ResponseError) {
	switch method {
	case "initialize":
		return s.handleInitialize(rawParams)
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return ListToolsResult{Tools: s.toolDefinitions()}, nil
	case "tools/call":
		var params ToolCallParams
		if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			return nil, &ResponseError{Code: errInvalidParams, Message: "invalid tools/call parameters"}
		}
		return s.callTool(params.Name, params.Arguments)
	case "resources/list":
		return s.listResources(), nil
	case "resources/read":
		var params ReadResourceParams
		if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.URI) == "" {
			return nil, &ResponseError{Code: errInvalidParams, Message: "invalid resources/read parameters"}
		}
		return s.readResource(params.URI)
	default:
		return nil, &ResponseError{
			Code:    errMethodNotFound,
			Message: fmt.Sprintf("method %q not supported", method),
		}
	}
}

func (s *Server) handleInitialize(rawParams json.RawMessage) (InitializeResult, *ResponseError) {
	var params InitializeParams
	if len(rawParams) > 0 {
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return InitializeResult{}, &ResponseError{
				Code:    errInvalidParams,
				Message: fmt.Sprintf("invalid initialize parameters: %v", err),
			}
		}
	}
	proto := latestProtocolVersion
	if slices.Contains(supportedProtocolVersions, params.ProtocolVersion) {
		proto = params.ProtocolVersion
	}
	s.antigravityAuxPane, s.antigravityGlobal = detectAntigravityUIEntrypoints(params.Capabilities)
	ver := strings.TrimSpace(s.cfg.Version)
	if ver == "" {
		ver = "dev"
	}
	return InitializeResult{
		ProtocolVersion: proto,
		Instructions:    serverInstructions,
		ServerInfo: ServerInfo{
			Name:    serverName,
			Version: ver,
		},
		Capabilities: ServerCapabilities{
			Tools:     &ToolsCapability{},
			Resources: &ResourcesCapability{},
			Extensions: map[string]any{
				uiExtensionID: map[string]any{},
			},
		},
	}, nil
}

func (s *Server) sendResult(id json.RawMessage, result any) error {
	payload, err := json.Marshal(ResponseMessage{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
	if err != nil {
		return fmt.Errorf("marshal response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteMessage(s.out, payload)
}

func (s *Server) sendError(id json.RawMessage, code int, msg string) error {
	payload, err := json.Marshal(ResponseMessage{
		JSONRPC: "2.0",
		ID:      id,
		Error: &ResponseError{
			Code:    code,
			Message: msg,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal error response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteMessage(s.out, payload)
}

func (s *Server) supportsAntigravityUI() bool {
	return s.antigravityAuxPane || s.antigravityGlobal
}

// detectAntigravityUIEntrypoints inspects client initialize capabilities for
// com.google.antigravity/ui entrypoints (aux_pane, global). Malformed or
// unrecognized payloads safely fall back to pure SEP-1865 without failing initialize.
func detectAntigravityUIEntrypoints(capabilities map[string]any) (auxPane, global bool) {
	if len(capabilities) == 0 {
		return false, false
	}
	exts, ok := capabilities["extensions"].(map[string]any)
	if !ok {
		return false, false
	}
	rawAGY, ok := exts[antigravityUIExtensionID].(map[string]any)
	if !ok {
		return false, false
	}
	rawEntries, ok := rawAGY["entrypoints"].([]any)
	if !ok {
		return false, false
	}
	for _, item := range rawEntries {
		name, ok := item.(string)
		if !ok {
			continue
		}
		switch name {
		case antigravityEntryAuxPane:
			auxPane = true
		case antigravityEntryGlobal:
			global = true
		}
	}
	return auxPane, global
}

func isRequestID(raw json.RawMessage) bool {
	return len(raw) > 0 && string(raw) != "null"
}
