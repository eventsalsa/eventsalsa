(function () {
  if (!window.parent || window.parent === window) return;

  var initID = 1;
  var initialized = false;
  var themePinned = false;
  var defaultHeight = 680;
  var lastWidth = 0;
  var lastHeight = 0;

  if (typeof document !== "undefined" && document.body && document.body.classList) {
    document.body.classList.add("is-mcp-app");
  }

  function postJSONRPC(msg) {
    window.parent.postMessage(msg, "*");
  }

  function hasRequestID(msg) {
    return msg.id !== undefined && msg.id !== null;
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

  function reportSize(minHeight) {
    var docEl = typeof document !== "undefined" ? document.documentElement : null;
    var width = 0;
    var height = minHeight || defaultHeight;
    if (docEl) {
      if (docEl.scrollWidth > 0) width = Math.ceil(docEl.scrollWidth);
      if (docEl.scrollHeight > height) height = Math.ceil(docEl.scrollHeight);
    }
    if (window.innerWidth > 0 && width === 0) {
      width = Math.ceil(window.innerWidth);
    }
    if (width === lastWidth && height === lastHeight) return;
    lastWidth = width;
    lastHeight = height;

    var params = { height: height };
    if (width > 0) params.width = width;
    postJSONRPC({
      jsonrpc: "2.0",
      method: "ui/notifications/size-changed",
      params: params
    });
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

  function showMessage(text) {
    if (typeof window.__choreoViewerShowMessage === "function") {
      window.__choreoViewerShowMessage(text);
    }
  }

  function handleToolResult(params) {
    var result = params && params.result ? params.result : params;
    if (!result) return;
    if (result.isError) {
      showMessage(extractErrorText(result));
      reportSize(defaultHeight);
      return;
    }
    var sc = result.structuredContent;
    if (!sc) return;
    var isDiffPayload = sc.mode === "diff";
    if (isDiffPayload ? !sc.diff : !sc.snapshot) return;
    var nextTheme = typeof sc.theme === "string" ? sc.theme.trim() : "";
    themePinned = nextTheme !== "" && nextTheme !== "system";
    if (typeof window.__choreoViewerMount === "function") {
      var payload = {
        mode: sc.mode || "map",
        theme: sc.theme || "",
        title: sc.title || ""
      };
      if (isDiffPayload) {
        payload.diff = sc.diff;
      } else {
        payload.snapshot = sc.snapshot;
      }
      if (sc.aggregates && typeof sc.aggregates === "object" && !Array.isArray(sc.aggregates)) {
        payload.aggregates = sc.aggregates;
      }
      window.__choreoViewerMount(payload);
    }
    reportSize(defaultHeight);
  }

  window.addEventListener("message", function (event) {
    if (event.source !== window.parent) return;
    var msg = event.data;
    if (!msg || typeof msg !== "object" || msg.jsonrpc !== "2.0") return;

    if (msg.method === "ping" && hasRequestID(msg)) {
      postJSONRPC({
        jsonrpc: "2.0",
        id: msg.id,
        result: {}
      });
      return;
    }

    if (msg.method === "ui/resource-teardown" && hasRequestID(msg)) {
      if (typeof window.__choreoViewerTeardown === "function") {
        window.__choreoViewerTeardown();
      }
      postJSONRPC({
        jsonrpc: "2.0",
        id: msg.id,
        result: {}
      });
      return;
    }

    if (msg.id === initID && !initialized) {
      if (msg.error) {
        var errMsg = typeof msg.error.message === "string" && msg.error.message.trim() !== ""
          ? msg.error.message
          : "UI initialization failed.";
        showMessage("Choreography viewer failed to initialize: " + errMsg);
        return;
      }
      if (msg.result) {
        initialized = true;
        applyHostContext(msg.result.hostContext);
        postJSONRPC({
          jsonrpc: "2.0",
          method: "ui/notifications/initialized",
          params: {}
        });
        reportSize(defaultHeight);
      }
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
      appCapabilities: {}
    }
  });
})();
