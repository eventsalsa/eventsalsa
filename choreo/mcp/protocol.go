// Package mcp implements a pure-stdlib Model Context Protocol (MCP) server for .choreo
// validation, formatting, grammar discovery, and interactive choreography rendering over stdio.
package mcp

import "encoding/json"

// JSON-RPC 2.0 and MCP error codes.
const (
	errParse            = -32700
	errInvalidRequest   = -32600
	errMethodNotFound   = -32601
	errInvalidParams    = -32602
	errInternal         = -32603
	errResourceNotFound = -32002
)

// RequestMessage represents an incoming JSON-RPC 2.0 request or notification.
type RequestMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	ID      json.RawMessage `json:"id,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// ResponseMessage represents an outgoing JSON-RPC 2.0 response payload.
type ResponseMessage struct {
	Result  any             `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
}

// ResponseError describes a JSON-RPC 2.0 error object.
type ResponseError struct {
	Data    any    `json:"data,omitempty"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

// ClientInfo identifies the connecting MCP client during initialize.
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// InitializeParams holds parameters for the MCP initialize request.
type InitializeParams struct {
	Capabilities    map[string]any `json:"capabilities,omitempty"`
	ClientInfo      *ClientInfo    `json:"clientInfo,omitempty"`
	ProtocolVersion string         `json:"protocolVersion"`
}

// ServerInfo identifies this MCP server during initialize.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// ToolsCapability advertises MCP tools support.
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// ResourcesCapability advertises MCP resources support.
type ResourcesCapability struct {
	Subscribe   bool `json:"subscribe,omitempty"`
	ListChanged bool `json:"listChanged,omitempty"`
}

// ServerCapabilities declares MCP capabilities exposed by this server.
type ServerCapabilities struct {
	Tools      *ToolsCapability     `json:"tools,omitempty"`
	Resources  *ResourcesCapability `json:"resources,omitempty"`
	Extensions map[string]any       `json:"extensions,omitempty"`
}

// InitializeResult is returned from the MCP initialize request.
type InitializeResult struct {
	ServerInfo      ServerInfo         `json:"serverInfo"`
	Capabilities    ServerCapabilities `json:"capabilities"`
	ProtocolVersion string             `json:"protocolVersion"`
	Instructions    string             `json:"instructions,omitempty"`
}

// ToolAnnotations provides safety hints for MCP tools.
type ToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// UICSP declares Content Security Policy allowances for SEP-1865 MCP Apps views.
type UICSP struct {
	ResourceDomains []string `json:"resourceDomains,omitempty"`
	ConnectDomains  []string `json:"connectDomains,omitempty"`
}

// UIMeta configures SEP-1865 MCP Apps metadata under _meta.ui.
type UIMeta struct {
	CSP         *UICSP `json:"csp,omitempty"`
	ResourceURI string `json:"resourceUri,omitempty"`
}

// Tool describes one callable MCP tool.
type Tool struct {
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
	Meta        map[string]any   `json:"_meta,omitempty"`
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
}

// ListToolsResult is returned from tools/list.
type ListToolsResult struct {
	Tools []Tool `json:"tools"`
}

// ToolCallParams holds parameters for tools/call.
type ToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// ResourceContents holds text or binary contents for an MCP resource.
type ResourceContents struct {
	Meta     map[string]any `json:"_meta,omitempty"`
	URI      string         `json:"uri"`
	MIMEType string         `json:"mimeType,omitempty"`
	Text     string         `json:"text,omitempty"`
}

// ContentItem represents one element of a tool call content array.
type ContentItem struct {
	Resource *ResourceContents `json:"resource,omitempty"`
	Size     *int64            `json:"size,omitempty"`
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	URI      string            `json:"uri,omitempty"`
	Name     string            `json:"name,omitempty"`
	MIMEType string            `json:"mimeType,omitempty"`
}

// ToolCallResult is returned from tools/call.
type ToolCallResult struct {
	StructuredContent any           `json:"structuredContent,omitempty"`
	Content           []ContentItem `json:"content"`
	IsError           bool          `json:"isError,omitempty"`
}

// Resource describes one readable MCP resource.
type Resource struct {
	Meta        map[string]any `json:"_meta,omitempty"`
	Size        *int64         `json:"size,omitempty"`
	URI         string         `json:"uri"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	MIMEType    string         `json:"mimeType,omitempty"`
}

// ListResourcesResult is returned from resources/list.
type ListResourcesResult struct {
	Resources []Resource `json:"resources"`
}

// ReadResourceParams holds parameters for resources/read.
type ReadResourceParams struct {
	URI string `json:"uri"`
}

// ReadResourceResult is returned from resources/read.
type ReadResourceResult struct {
	Contents []ResourceContents `json:"contents"`
}
