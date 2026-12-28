package viewer

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"
)

//go:embed assets/mcp_app_bridge.js
var mcpAppBridgeJS string

const (
	// AppMIMEType is the SEP-1865 MCP Apps HTML resource MIME type.
	AppMIMEType = "text/html;profile=mcp-app"
	// AppResourceURI identifies the interactive MCP Apps choreography viewer shell.
	AppResourceURI = "ui://choreo/viewer"
	// CDNOrigin is the external asset origin used when BundleAssets is false.
	CDNOrigin = "https://cdn.jsdelivr.net"
)

// RenderAppShell renders an interactive HTML viewer shell hydrated over MCP Apps postMessage notifications.
func RenderAppShell(opts Options) ([]byte, error) {
	theme, err := NormalizeTheme(opts.Theme)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "Choreography Map — eventsalsa/choreo"
	}
	themeMode, initialTheme, colorScheme := resolveThemeAttrs(theme)
	bridge := "<script>\n" + mcpAppBridgeJS + "\n</script>"

	var out bytes.Buffer
	err = pageTmpl.Execute(&out, viewData{
		Title:        title,
		Subtitle:     "Awaiting choreography snapshot",
		InitialTheme: initialTheme,
		ThemeMode:    themeMode,
		ColorScheme:  colorScheme,
		// #nosec G203 -- static JSON null literal for deferred postMessage hydration
		//nolint:gosec // G203: static JSON null literal for deferred postMessage hydration
		PayloadJSON: template.JS("null"),
		// #nosec G203 -- embedded MIT/EPL-2.0 library JS or static pinned CDN script tags
		//nolint:gosec // G203: embedded MIT/EPL-2.0 library JS or static pinned CDN script tags
		VendorScripts: template.HTML(buildVendorScripts(opts.BundleAssets)),
		// #nosec G203 -- embedded first-party MCP Apps postMessage bridge script
		//nolint:gosec // G203: embedded first-party MCP Apps postMessage bridge script
		AppBridgeJS: template.HTML(bridge),
	})
	if err != nil {
		return nil, fmt.Errorf("execute viewer app shell template: %w", err)
	}
	return out.Bytes(), nil
}
