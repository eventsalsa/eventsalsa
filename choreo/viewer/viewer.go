// Package viewer renders deterministic Choreography snapshots and semantic diffs into standalone
// interactive Cytoscape + Dagre Event Storming HTML artifacts.
package viewer

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
)

//go:embed assets/viewer.html
var viewerHTML string

//go:embed assets/cytoscape.min.js
var cytoscapeJS string

//go:embed assets/dagre.min.js
var dagreJS string

//go:embed assets/cytoscape-dagre.js
var cytoscapeDagreJS string

const (
	// ThemeSystem follows the OS prefers-color-scheme setting (default).
	ThemeSystem = "system"
	// ThemeStickiesDark renders physical Event Storming stickies over a dark board.
	ThemeStickiesDark = "stickies-dark"
	// ThemeStickiesLight renders physical Event Storming stickies over a light whiteboard.
	ThemeStickiesLight = "stickies-light"
)

const (
	cdnCytoscape      = "https://cdn.jsdelivr.net/npm/cytoscape@3.30.4/dist/cytoscape.min.js"
	cdnDagre          = "https://cdn.jsdelivr.net/npm/dagre@0.8.5/dist/dagre.min.js"
	cdnCytoscapeDagre = "https://cdn.jsdelivr.net/npm/cytoscape-dagre@2.5.0/cytoscape-dagre.js"
)

var pageTmpl = template.Must(template.New("choreo-viewer").Parse(viewerHTML))

// Options controls standalone HTML rendering behavior.
type Options struct {
	Aggregates   *AggregateLookup
	Title        string
	Theme        string
	BundleAssets bool
}

// NormalizeTheme validates and normalizes a viewer theme name or alias.
// Empty input returns "" so callers can apply the default system theme.
func NormalizeTheme(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case ThemeSystem, "auto", "default":
		return ThemeSystem, nil
	case ThemeStickiesDark, "dark-stickies", "dark":
		return ThemeStickiesDark, nil
	case ThemeStickiesLight, "light-stickies", "whiteboard", "light":
		return ThemeStickiesLight, nil
	default:
		return "", fmt.Errorf("choreo/viewer: unknown theme %q (want %s, %s, or %s)", raw, ThemeSystem, ThemeStickiesDark, ThemeStickiesLight)
	}
}

type viewData struct {
	Title         string
	ModeLabel     string
	Subtitle      string
	InitialTheme  string
	ThemeMode     string
	ColorScheme   string
	PayloadJSON   template.JS //nolint:gosec // G203: serialized strictly via encoding/json HTML escaping
	VendorScripts template.HTML
	AppBridgeJS   template.HTML
}

// Payload is the canonical viewer payload shared by standalone HTML rendering
// and MCP Apps structuredContent hydration.
type Payload struct {
	Snapshot   *choreo.Snapshot       `json:"snapshot,omitempty"`
	Diff       *diff.ChoreographyDiff `json:"diff,omitempty"`
	Aggregates *AggregateLookup       `json:"aggregates,omitempty"`
	Mode       string                 `json:"mode"`
	Theme      string                 `json:"theme,omitempty"`
}

// BuildSnapshotPayload constructs the canonical map-mode Payload for snap and opts.
// Standalone HTML rendering and MCP choreo_render share this builder so metadata
// (including aggregate ownership) cannot drift between CLI and MCP.
func BuildSnapshotPayload(snap *choreo.Snapshot, opts Options) (Payload, error) {
	if snap == nil {
		return Payload{}, errors.New("choreo/viewer: snapshot cannot be nil")
	}
	theme, err := NormalizeTheme(opts.Theme)
	if err != nil {
		return Payload{}, err
	}
	var agg *AggregateLookup
	if !opts.Aggregates.isEmpty() {
		agg = opts.Aggregates
	}
	return Payload{
		Mode:       "map",
		Theme:      theme,
		Snapshot:   snap,
		Aggregates: agg,
	}, nil
}

// RenderSnapshot renders snap into an interactive single-file Event Storming HTML document.
func RenderSnapshot(snap *choreo.Snapshot, opts Options) ([]byte, error) {
	payload, err := BuildSnapshotPayload(snap, opts)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "Choreography Map — eventsalsa/choreo"
	}
	bcs := make(map[string]struct{})
	for i := range snap.Nodes {
		if bc := strings.TrimSpace(snap.Nodes[i].BC); bc != "" {
			bcs[bc] = struct{}{}
		}
	}
	sub := fmt.Sprintf("%d entry intention flows · %d bounded contexts", len(snap.Flows), len(bcs))
	return executeTemplate(title, "", sub, payload, opts.BundleAssets)
}

// RenderDiff renders d into an interactive single-file PR diff Event Storming HTML document.
func RenderDiff(d *diff.ChoreographyDiff, opts Options) ([]byte, error) {
	if d == nil {
		return nil, errors.New("choreo/viewer: diff cannot be nil")
	}
	theme, err := NormalizeTheme(opts.Theme)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "Choreography Diff — eventsalsa/choreo"
	}
	sub := fmt.Sprintf("+%d added · ~%d changed · -%d removed", d.Summary.AddedNodes, d.Summary.ChangedNodes, d.Summary.RemovedNodes)
	if d.BaseRef != "" || d.HeadRef != "" {
		sub = fmt.Sprintf("%s -> %s · %s", fallback(d.BaseRef, "base"), fallback(d.HeadRef, "head"), sub)
	}
	return executeTemplate(title, "Diff", sub, Payload{
		Mode:  "diff",
		Theme: theme,
		Diff:  d,
	}, opts.BundleAssets)
}

// RenderSnapshotFile writes a rendered HTML choreography map for snap to outPath.
func RenderSnapshotFile(outPath string, snap *choreo.Snapshot, opts Options) error {
	htmlBytes, err := RenderSnapshot(snap, opts)
	if err != nil {
		return err
	}
	return writeViewerFile(outPath, htmlBytes)
}

// RenderDiffFile writes a rendered HTML choreography diff viewer for d to outPath.
func RenderDiffFile(outPath string, d *diff.ChoreographyDiff, opts Options) error {
	htmlBytes, err := RenderDiff(d, opts)
	if err != nil {
		return err
	}
	return writeViewerFile(outPath, htmlBytes)
}

func buildVendorScripts(bundle bool) string {
	var scripts strings.Builder
	if bundle {
		scripts.WriteString("<script>\n")
		scripts.WriteString(cytoscapeJS)
		scripts.WriteString("\n</script>\n<script>\n")
		scripts.WriteString(dagreJS)
		scripts.WriteString("\n</script>\n<script>\n")
		scripts.WriteString(cytoscapeDagreJS)
		scripts.WriteString("\n</script>")
		return scripts.String()
	}
	fmt.Fprintf(&scripts, "<script src=%q></script>\n", cdnCytoscape)
	fmt.Fprintf(&scripts, "<script src=%q></script>\n", cdnDagre)
	fmt.Fprintf(&scripts, "<script src=%q></script>", cdnCytoscapeDagre)
	return scripts.String()
}

func resolveThemeAttrs(theme string) (themeMode, initialTheme, colorScheme string) {
	themeMode = theme
	if themeMode == "" {
		themeMode = ThemeSystem
	}
	initialTheme = themeMode
	colorScheme = "light dark"
	switch themeMode {
	case ThemeStickiesDark:
		colorScheme = "dark"
	case ThemeStickiesLight:
		colorScheme = "light"
	default:
		initialTheme = ThemeStickiesDark
	}
	return themeMode, initialTheme, colorScheme
}

func executeTemplate(title, modeLabel, subtitle string, payload Payload, bundle bool) ([]byte, error) {
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal viewer payload: %w", err)
	}
	themeMode, initialTheme, colorScheme := resolveThemeAttrs(payload.Theme)

	var out bytes.Buffer
	err = pageTmpl.Execute(&out, viewData{
		Title:        title,
		ModeLabel:    modeLabel,
		Subtitle:     subtitle,
		InitialTheme: initialTheme,
		ThemeMode:    themeMode,
		ColorScheme:  colorScheme,
		// #nosec G203 -- encoding/json escapes HTML metacharacters safely for JSON script blocks
		//nolint:gosec // G203: encoding/json escapes <, >, & safely for JSON script blocks
		PayloadJSON: template.JS(rawJSON),
		// #nosec G203 -- embedded MIT library JS or static pinned CDN script tags
		//nolint:gosec // G203: embedded MIT library JS or static pinned CDN script tags
		VendorScripts: template.HTML(buildVendorScripts(bundle)),
	})
	if err != nil {
		return nil, fmt.Errorf("execute viewer template: %w", err)
	}
	return out.Bytes(), nil
}

func writeViewerFile(path string, data []byte) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("choreo/viewer: output path cannot be empty")
	}
	clean := filepath.Clean(path)
	// #nosec G703 -- caller-supplied HTML output path
	//nolint:gosec // G703: caller-supplied HTML output path
	if mkErr := os.MkdirAll(filepath.Dir(clean), 0o750); mkErr != nil {
		return fmt.Errorf("create viewer output dir: %w", mkErr)
	}
	// #nosec G304,G703 -- caller-supplied HTML output path
	//nolint:gosec // G304,G703: caller-supplied HTML output path
	return os.WriteFile(clean, data, 0o600)
}

func fallback(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
