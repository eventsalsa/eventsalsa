package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func initWithCapabilities(caps map[string]any) string {
	b, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": latestProtocolVersion,
			"capabilities":    caps,
			"clientInfo":      map[string]any{"name": "test-client", "version": "1.0"},
		},
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func findRenderTool(t *testing.T, resp ResponseMessage) Tool {
	t.Helper()
	raw := mustMarshalJSON(t, resp.Result)
	var listRes ListToolsResult
	if err := json.Unmarshal([]byte(raw), &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	for _, tool := range listRes.Tools {
		if tool.Name == "choreo_render" {
			return tool
		}
	}
	t.Fatal("choreo_render tool not found")
	return Tool{}
}

func TestAntigravityUI_CapabilityNegotiation(t *testing.T) {
	t.Parallel()

	t.Run("non-antigravity host emits pure SEP-1865 metadata and rejects empty args", func(t *testing.T) {
		t.Parallel()
		resps := runSession(t, Config{},
			initWithCapabilities(map[string]any{
				"extensions": map[string]any{
					uiExtensionID: map[string]any{},
				},
			}),
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
			callReq(t, 3, "choreo_render", map[string]any{}),
		)
		tool := findRenderTool(t, resps[1])
		if _, ok := tool.Meta["ui"]; !ok {
			t.Fatalf("expected standard _meta.ui, got %+v", tool.Meta)
		}
		if _, ok := tool.Meta[antigravityUIExtensionID]; ok {
			t.Fatalf("unexpected Antigravity metadata for non-Antigravity host: %+v", tool.Meta)
		}
		callRes := decodeToolResult(t, resps[2])
		if !callRes.IsError {
			t.Fatalf("expected error on empty choreo_render args for non-Antigravity host, got %+v", callRes)
		}
	})

	t.Run("malformed antigravity extension falls back cleanly without failing initialize", func(t *testing.T) {
		t.Parallel()
		resps := runSession(t, Config{},
			initWithCapabilities(map[string]any{
				"extensions": map[string]any{
					antigravityUIExtensionID: "not-an-object",
				},
			}),
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		)
		if resps[0].Error != nil {
			t.Fatalf("initialize must succeed on malformed extension: %+v", resps[0].Error)
		}
		tool := findRenderTool(t, resps[1])
		if _, ok := tool.Meta[antigravityUIExtensionID]; ok {
			t.Fatalf("unexpected Antigravity metadata on malformed capability: %+v", tool.Meta)
		}
	})

	t.Run("antigravity host advertising aux_pane, global, and file emits only aux_pane and global on choreo_render", func(t *testing.T) {
		t.Parallel()
		resps := runSession(t, Config{},
			initWithCapabilities(map[string]any{
				"extensions": map[string]any{
					uiExtensionID: map[string]any{},
					antigravityUIExtensionID: map[string]any{
						"entrypoints": []string{"aux_pane", "global", "file"},
					},
				},
			}),
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		)
		tool := findRenderTool(t, resps[1])
		if _, ok := tool.Meta["ui"]; !ok {
			t.Fatalf("expected standard _meta.ui alongside Antigravity extension: %+v", tool.Meta)
		}
		agyRaw := mustMarshalJSON(t, tool.Meta[antigravityUIExtensionID])
		var agy struct {
			Entrypoints []map[string]string `json:"entrypoints"`
		}
		if err := json.Unmarshal([]byte(agyRaw), &agy); err != nil {
			t.Fatalf("unmarshal antigravity meta %s: %v", agyRaw, err)
		}
		if len(agy.Entrypoints) != 2 {
			t.Fatalf("expected 2 entrypoints (aux_pane, global), got %+v", agy.Entrypoints)
		}
		if agy.Entrypoints[0]["type"] != "aux_pane" || agy.Entrypoints[1]["type"] != "global" {
			t.Fatalf("unexpected entrypoints: %+v", agy.Entrypoints)
		}
	})

	t.Run("antigravity host advertising only aux_pane emits only aux_pane", func(t *testing.T) {
		t.Parallel()
		resps := runSession(t, Config{},
			initWithCapabilities(map[string]any{
				"extensions": map[string]any{
					antigravityUIExtensionID: map[string]any{
						"entrypoints": []string{"aux_pane"},
					},
				},
			}),
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		)
		tool := findRenderTool(t, resps[1])
		agyRaw := mustMarshalJSON(t, tool.Meta[antigravityUIExtensionID])
		if !strings.Contains(agyRaw, `"aux_pane"`) || strings.Contains(agyRaw, `"global"`) {
			t.Fatalf("expected only aux_pane entrypoint, got %s", agyRaw)
		}
	})
}

func TestAntigravityUI_EmptyArgsLaunch(t *testing.T) {
	t.Parallel()

	agyInit := initWithCapabilities(map[string]any{
		"extensions": map[string]any{
			uiExtensionID: map[string]any{},
			antigravityUIExtensionID: map[string]any{
				"entrypoints": []string{"aux_pane", "global"},
			},
		},
	})

	resps := runSession(t, Config{},
		agyInit,
		callReq(t, 2, "choreo_render", map[string]any{}),
		callReq(t, 3, "choreo_render", map[string]any{
			"title": "First Map",
			"files": []InlineFile{{Path: "ordering.choreo", Content: validSpecFile}},
		}),
		callReq(t, 4, "choreo_render", map[string]any{}),
	)

	// Before any render: non-error empty-state prompt.
	emptyRes := decodeToolResult(t, resps[1])
	if emptyRes.IsError {
		t.Fatalf("expected non-error empty state before first render, got %+v", emptyRes)
	}
	if len(emptyRes.Content) == 0 || !strings.Contains(emptyRes.Content[0].Text, "No choreography map") {
		t.Fatalf("unexpected empty-state text: %+v", emptyRes.Content)
	}

	// Real render populates latest snapshot.
	renderRes := decodeToolResult(t, resps[2])
	if renderRes.IsError {
		t.Fatalf("expected render success, got %+v", renderRes)
	}

	// Manual {} launch after render returns cached latest Snapshot + resource_link.
	latestRes := decodeToolResult(t, resps[3])
	if latestRes.IsError {
		t.Fatalf("expected cached latest render success, got %+v", latestRes)
	}
	if len(latestRes.Content) < 2 || latestRes.Content[1].Type != "resource_link" {
		t.Fatalf("expected text + resource_link on cached latest render, got %+v", latestRes.Content)
	}
	scRaw := mustMarshalJSON(t, latestRes.StructuredContent)
	var sc renderResult
	if err := json.Unmarshal([]byte(scRaw), &sc); err != nil {
		t.Fatalf("unmarshal latest structuredContent: %v", err)
	}
	if !sc.OK || sc.Title != "First Map" || sc.Snapshot == nil {
		t.Fatalf("unexpected cached latest renderResult: %+v", sc)
	}
	if sc.Aggregates == nil ||
		sc.Aggregates.Commands["ordering|PlaceOrder"] != "Order" ||
		sc.Aggregates.Events["ordering|OrderPlaced"] != "Order" {
		t.Fatalf("expected cached latest renderResult to preserve aggregates, got: %+v", sc.Aggregates)
	}
}
