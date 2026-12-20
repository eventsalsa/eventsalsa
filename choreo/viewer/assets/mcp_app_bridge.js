(function () {
  if (!window.parent || window.parent === window) return;

  var initID = 1;
  var initialized = false;
  var themePinned = false;

  function postJSONRPC(msg) {
    window.parent.postMessage(msg, "*");
  }

  function mapHostTheme(theme) {
    if (theme === "light") return "stickies-light";
    if (theme === "dark") return "stickies-dark";
    return "";
  }

  function applyHostContext(ctx) {
    if (!ctx || themePinned) return;
    var mapped = mapHostTheme(ctx.theme);
    if (mapped && typeof window.__choreoViewerApplyTheme === "function") {
      window.__choreoViewerApplyTheme(mapped);
    }
  }

  function extractErrorText(result) {
    if (result && Array.isArray(result.content)) {
      for (var i = 0; i < result.content.length; i++) {
        var item = result.content[i];
        if (item && item.type === "text" && typeof item.text === "string" && item.text.trim() !== "") {
          return item.text;
        }
      }
    }
    return "Choreography spec could not be rendered.";
  }

  function handleToolResult(params) {
    var result = params && params.result ? params.result : params;
    if (!result) return;
    if (result.isError) {
      if (typeof window.__choreoViewerShowMessage === "function") {
        window.__choreoViewerShowMessage(extractErrorText(result));
      }
      return;
    }
    var sc = result.structuredContent;
    if (!sc || !sc.snapshot) return;
    if (sc.theme && sc.theme !== "system") {
      themePinned = true;
    }
    if (typeof window.__choreoViewerMount === "function") {
      window.__choreoViewerMount({
        mode: sc.mode || "map",
        theme: sc.theme || "",
        title: sc.title || "",
        snapshot: sc.snapshot
      });
    }
  }

  window.addEventListener("message", function (event) {
    if (event.source !== window.parent) return;
    var msg = event.data;
    if (!msg || typeof msg !== "object" || msg.jsonrpc !== "2.0") return;

    if (msg.id === initID && !initialized && msg.result) {
      initialized = true;
      applyHostContext(msg.result.hostContext);
      postJSONRPC({
        jsonrpc: "2.0",
        method: "ui/notifications/initialized",
        params: {}
      });
      return;
    }

    if (msg.method === "ui/notifications/tool-result") {
      handleToolResult(msg.params);
      return;
    }

    if (msg.method === "ui/notifications/host-context-changed") {
      applyHostContext(msg.params);
    }
  });

  postJSONRPC({
    jsonrpc: "2.0",
    id: initID,
    method: "ui/initialize",
    params: {
      protocolVersion: "2026-01-26",
      appInfo: {
        name: "choreo-viewer",
        version: "1.0.0"
      },
      capabilities: {}
    }
  });
})();
