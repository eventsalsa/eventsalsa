package viewer_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/viewer"
)

func buildTestSnapshot(t *testing.T) *choreo.Snapshot {
	t.Helper()
	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "cmd-1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
		{ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place", BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	return snap
}

func TestRenderSnapshot_BundledAndCDN(t *testing.T) {
	t.Parallel()

	snap := buildTestSnapshot(t)

	bundled, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot bundled: %v", err)
	}
	bundledStr := string(bundled)
	for _, want := range []string{
		"cytoscape",
		"elk.layered",
		"buildElkGraph",
		"applyElkResult",
		"resetRoutedEdges",
		"attachBoundaryStickyListeners",
		"Direction: LR",
		`let rankDir = "LR"`,
		`"curve-style": "round-taxi"`,
		`"curve-style": "round-segments"`,
		`id="flowFooter"`,
		`id="toggleSnapGrid"`,
		`id="toggleFlowGrouping"`,
		"buildUniqueRootDataset",
		`id="themeToggle"`,
		`data-theme-option="system"`,
	} {
		if !strings.Contains(bundledStr, want) {
			t.Fatalf("bundled viewer output missing %q", want)
		}
	}
	for _, forbidden := range []string{
		"cdn.jsdelivr.net",
		"dagre.min.js",
		"cytoscape-dagre",
		"separateOverlappingBcBoxes",
		"positionFloatingIntegrationEvents",
		"snapAclsToBoundaries",
	} {
		if strings.Contains(bundledStr, forbidden) {
			t.Fatalf("bundled viewer output must not contain %q", forbidden)
		}
	}

	cdn, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: false})
	if err != nil {
		t.Fatalf("RenderSnapshot CDN: %v", err)
	}
	cdnStr := string(cdn)
	if !strings.Contains(cdnStr, "cdn.jsdelivr.net/npm/cytoscape@3.30.4/dist/cytoscape.min.js") {
		t.Fatal("non-bundled viewer must emit pinned Cytoscape CDN URL")
	}
	if !strings.Contains(cdnStr, "cdn.jsdelivr.net/npm/elkjs@0.12.2/lib/elk.bundled.js") {
		t.Fatal("non-bundled viewer must emit pinned ELK CDN URL")
	}
	if strings.Contains(cdnStr, "dagre") {
		t.Fatal("non-bundled viewer must not reference dagre")
	}

	notices, err := os.ReadFile(filepath.Join("assets", "THIRD_PARTY_NOTICES.txt"))
	if err != nil {
		t.Fatalf("read THIRD_PARTY_NOTICES.txt: %v", err)
	}
	noticesStr := string(notices)
	for _, want := range []string{
		"cytoscape@3.30.4:",
		"elkjs@0.12.2:",
		"https://github.com/kieler/elkjs",
		"Eclipse Public License 2.0 (EPL-2.0)",
		"Eclipse Public License - v 2.0",
	} {
		if !strings.Contains(noticesStr, want) {
			t.Fatalf("THIRD_PARTY_NOTICES.txt missing %q", want)
		}
	}
	for _, forbidden := range []string{"dagre@0.8.5", "cytoscape-dagre@2.5.0"} {
		if strings.Contains(noticesStr, forbidden) {
			t.Fatalf("THIRD_PARTY_NOTICES.txt must not contain %q", forbidden)
		}
	}

	d, err := diff.Compare(snap, snap, diff.WithRefs("main", "feat/test"))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	outPath := filepath.Join(t.TempDir(), "diff.html")
	if writeErr := viewer.RenderDiffFile(outPath, d, viewer.Options{BundleAssets: true}); writeErr != nil {
		t.Fatalf("RenderDiffFile: %v", writeErr)
	}
	raw, readErr := os.ReadFile(outPath)
	if readErr != nil || !strings.Contains(string(raw), `"mode":"diff"`) {
		t.Fatalf("expected valid diff HTML payload in %s", outPath)
	}
}

func TestRenderActors_SnapshotAndDiff(t *testing.T) {
	t.Parallel()

	singleSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "cancel",
			BC: "ordering", Kind: choreo.KindCommand, Name: "CancelOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize single-actor: %v", err)
	}

	singleHTML, err := viewer.RenderSnapshot(singleSnap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot single-actor: %v", err)
	}
	singleStr := string(singleHTML)
	for _, want := range []string{
		`"actor":"Customer"`,
		`"data:image/svg+xml`,
		`buildStickyNodeSvg`,
		`stickFigureSvgElements`,
		`deriveCommandActorsForRender`,
		`visualKind: "actor"`,
		`getActors`,
		`id="toggleActors"`,
		`data-legend-kind="actor"`,
		`.actor-pill`,
		`return "intent"`,
		`node[rawKind = "boundary"].hovered, node[rawKind = "boundary"].highlighted`,
		`>ACL</text>`,
	} {
		if !strings.Contains(singleStr, want) {
			t.Fatalf("single-actor rendered HTML missing %q", want)
		}
	}
	if strings.Contains(singleStr, `buildActorStickyIcon`) || strings.Contains(singleStr, `toggleActorStickies`) || strings.Contains(singleStr, `blueprint`) {
		t.Fatal("rendered HTML must not contain legacy glued actor sticky overlay or deprecated blueprint theme")
	}

	multiSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "run-customer",
			Actor: "Customer", BC: "ordering", Kind: choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "run-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "run-support",
			Actor: "SupportAgent", BC: "ordering", Kind: choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "evt-2", ParentID: "cmd-2", TraceID: "t2", FlowKey: "run-support",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "cmd-3", TraceID: "t3", FlowKey: "audit-multi",
			Actors: []string{"Admin", "Partner"}, BC: "audit", Kind: choreo.KindCommand,
			Name:    "ExportAudit",
			Outcome: choreo.OutcomeSucceeded,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize multi-actor: %v", err)
	}

	multiHTML, err := viewer.RenderSnapshot(multiSnap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot multi-actor: %v", err)
	}
	multiStr := string(multiHTML)
	for _, want := range []string{
		`"actor":"Customer"`,
		`"actor":"SupportAgent"`,
		`"actors":["Admin","Partner"]`,
		`buildUniqueRootDataset`,
		`"data:image/svg+xml`,
	} {
		if !strings.Contains(multiStr, want) {
			t.Fatalf("multi-actor rendered HTML missing %q", want)
		}
	}

	headSnap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			Actors: []string{"Admin", "Customer"}, BC: "ordering", Kind: choreo.KindCommand,
			Name:    "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "place-customer",
			BC: "ordering", Kind: choreo.KindEvent, Name: "OrderPlaced",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "cmd-2", TraceID: "t2", FlowKey: "cancel",
			Actor: "SupportAgent", BC: "ordering", Kind: choreo.KindCommand,
			Name:    "CancelOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize head-actor: %v", err)
	}

	actorDiff, err := diff.Compare(singleSnap, headSnap, diff.WithRefs("main", "feat/actors"))
	if err != nil {
		t.Fatalf("Compare actor diff: %v", err)
	}
	diffHTML, err := viewer.RenderDiff(actorDiff, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderDiff actor diff: %v", err)
	}
	diffStr := string(diffHTML)
	for _, want := range []string{
		`"mode":"diff"`,
		`"data:image/svg+xml`,
		`"actors":["Admin","Customer"]`,
		`"actor":"SupportAgent"`,
		`"before":"Customer"`,
		`"after":"Admin, Customer"`,
		`deriveCommandActorsForRender`,
		`stickFigureSvgElements`,
	} {
		if !strings.Contains(diffStr, want) {
			t.Fatalf("actor diff rendered HTML missing %q", want)
		}
	}
}

func TestRenderThemes_PresetsAndValidation(t *testing.T) {
	t.Parallel()

	snap := buildTestSnapshot(t)
	d, err := diff.Compare(snap, snap, diff.WithRefs("main", "feat/themes"))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}

	cases := []struct {
		inputTheme  string
		wantTheme   string
		wantMode    string
		wantScheme  string
		wantPayload string
	}{
		{inputTheme: "", wantTheme: viewer.ThemeStickiesDark, wantMode: viewer.ThemeSystem, wantScheme: "light dark"},
		{inputTheme: "default", wantTheme: viewer.ThemeStickiesDark, wantMode: viewer.ThemeSystem, wantScheme: "light dark", wantPayload: `"theme":"system"`},
		{inputTheme: viewer.ThemeSystem, wantTheme: viewer.ThemeStickiesDark, wantMode: viewer.ThemeSystem, wantScheme: "light dark", wantPayload: `"theme":"system"`},
		{inputTheme: "dark", wantTheme: viewer.ThemeStickiesDark, wantMode: viewer.ThemeStickiesDark, wantScheme: "dark", wantPayload: `"theme":"stickies-dark"`},
		{inputTheme: viewer.ThemeStickiesDark, wantTheme: viewer.ThemeStickiesDark, wantMode: viewer.ThemeStickiesDark, wantScheme: "dark", wantPayload: `"theme":"stickies-dark"`},
		{inputTheme: "whiteboard", wantTheme: viewer.ThemeStickiesLight, wantMode: viewer.ThemeStickiesLight, wantScheme: "light", wantPayload: `"theme":"stickies-light"`},
		{inputTheme: viewer.ThemeStickiesLight, wantTheme: viewer.ThemeStickiesLight, wantMode: viewer.ThemeStickiesLight, wantScheme: "light", wantPayload: `"theme":"stickies-light"`},
	}

	for _, tc := range cases {
		htmlBytes, rErr := viewer.RenderSnapshot(snap, viewer.Options{
			Theme:        tc.inputTheme,
			BundleAssets: true,
		})
		if rErr != nil {
			t.Fatalf("RenderSnapshot(theme=%q): %v", tc.inputTheme, rErr)
		}
		s := string(htmlBytes)
		if !strings.Contains(s, `data-theme="`+tc.wantTheme+`"`) {
			t.Fatalf("theme %q: missing data-theme=%q", tc.inputTheme, tc.wantTheme)
		}
		if !strings.Contains(s, `data-theme-mode="`+tc.wantMode+`"`) {
			t.Fatalf("theme %q: missing data-theme-mode=%q", tc.inputTheme, tc.wantMode)
		}
		if !strings.Contains(s, `<meta name="color-scheme" content="`+tc.wantScheme+`"`) {
			t.Fatalf("theme %q: missing color-scheme=%q", tc.inputTheme, tc.wantScheme)
		}
		if tc.wantPayload != "" && !strings.Contains(s, tc.wantPayload) {
			t.Fatalf("theme %q: missing JSON payload %s", tc.inputTheme, tc.wantPayload)
		}
		for _, marker := range []string{`buildStickyNodeSvg`, `tinyStickyArtSvg`, `id="themeToggle"`, `data-theme-option="system"`, `stickies-light`, `stickies-dark`} {
			if !strings.Contains(s, marker) {
				t.Fatalf("theme %q: missing marker %q", tc.inputTheme, marker)
			}
		}
		if strings.Contains(s, `id="themeSelect"`) {
			t.Fatalf("theme %q: unexpected legacy themeSelect dropdown", tc.inputTheme)
		}

		diffHTML, dErr := viewer.RenderDiff(d, viewer.Options{
			Theme:        tc.inputTheme,
			BundleAssets: true,
		})
		if dErr != nil {
			t.Fatalf("RenderDiff(theme=%q): %v", tc.inputTheme, dErr)
		}
		if !strings.Contains(string(diffHTML), `data-theme-mode="`+tc.wantMode+`"`) {
			t.Fatalf("diff theme %q: missing data-theme-mode=%q", tc.inputTheme, tc.wantMode)
		}
	}

	if _, badErr := viewer.NormalizeTheme("blueprint"); badErr == nil {
		t.Fatal("expected NormalizeTheme to reject deprecated blueprint theme")
	}
	if _, badErr := viewer.NormalizeTheme("neon-pink"); badErr == nil {
		t.Fatal("expected NormalizeTheme to reject unknown theme")
	}
	if _, badErr := viewer.RenderSnapshot(snap, viewer.Options{Theme: "neon-pink"}); badErr == nil {
		t.Fatal("expected RenderSnapshot to reject unknown theme")
	}
	if _, badErr := viewer.RenderDiff(d, viewer.Options{Theme: "neon-pink"}); badErr == nil {
		t.Fatal("expected RenderDiff to reject unknown theme")
	}
}

func TestRenderProjectorsAndPolicies_SnapshotAndInspectorBadges(t *testing.T) {
	t.Parallel()

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindCommand, Name: "PlaceOrder",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "evt-1", ParentID: "cmd-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindEvent, Name: "OrderPlaced",
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "proj-inline", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindProjection, Name: "OrderSummary", ReadModel: "ordering.order_summaries",
			Operation: "upsert", Delivery: choreo.DeliveryInline,
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "proj-async", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindProjection, Name: "OrderAnalytics", ReadModel: "ordering.order_analytics",
			Operation: "upsert", Delivery: choreo.DeliveryAsync,
			Outcome: choreo.OutcomeSucceeded,
		},
		{
			ID: "pol-email", ParentID: "evt-1", TraceID: "t1", FlowKey: "order", BC: "ordering",
			Kind: choreo.KindPolicy, Name: "EmailNotificationPolicy",
			Outcome: choreo.OutcomeSucceeded,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}

	rendered, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	html := string(rendered)
	for _, want := range []string{
		`data-legend-kind="policy"`,
		`node[visualKind = "policy"]`,
		`#cf8fff`,
		`#974fd9`,
		`delivery === "async"`,
		`Read Model · Inline`,
		`Read Model · Async`,
		`getWhenGuard`,
		`node[rawKind = "policy"][whenGuard != ""].hovered`,
		`whenLabel: nodeWhen ? "when: " + nodeWhen : ""`,
		`'<div class="k">When</div><div class="v">' + escapeHtml(nodeWhen) + '</div>'`,
		`"kind":"policy"`,
		`"delivery":"inline"`,
		`"delivery":"async"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("viewer HTML missing %q", want)
		}
	}
	if strings.Contains(html, `return guard ? "triggers\n[" + guard + "]" : "triggers"`) {
		t.Fatalf("viewer HTML must not render when guard inline on edge label")
	}
	if strings.Contains(html, `data-legend-kind="reactor"`) || strings.Contains(html, `node[visualKind = "reactor"]`) {
		t.Fatal("viewer HTML must not render legacy reactor legend or node styles")
	}
	if strings.Contains(html, "replaySafe") {
		t.Fatal("viewer HTML must not contain removed replaySafe property")
	}
}

func TestRenderExternalSystems_PinkStickiesAndFlowPills(t *testing.T) {
	t.Parallel()

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "ext-in", TraceID: "t1", FlowKey: "webhook", Kind: choreo.KindExternal, Name: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "acl-in", ParentID: "ext-in", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryInboundACL, Name: "Stripe Webhook ACL", External: "Stripe", Outcome: choreo.OutcomeSucceeded},
		{ID: "cmd-in", ParentID: "acl-in", TraceID: "t1", FlowKey: "webhook", External: "Stripe", BC: "payments", Kind: choreo.KindCommand, Name: "HandleStripeWebhook", Outcome: choreo.OutcomeSucceeded},
		{ID: "evt-in", ParentID: "cmd-in", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindEvent, Name: "PaymentCaptured", Outcome: choreo.OutcomeSucceeded},
		{ID: "pol-in", ParentID: "evt-in", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindPolicy, Name: "NotifyPolicy", Outcome: choreo.OutcomeSucceeded},
		{ID: "acl-out", ParentID: "pol-in", TraceID: "t1", FlowKey: "webhook", BC: "payments", Kind: choreo.KindBoundary, BoundaryRole: choreo.BoundaryOutboundACL, Name: "SendGrid Email ACL", External: "SendGrid", Outcome: choreo.OutcomeSucceeded},
		{ID: "ext-out", ParentID: "acl-out", TraceID: "t1", FlowKey: "webhook", Kind: choreo.KindExternal, Name: "SendGrid", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}

	rendered, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	html := string(rendered)
	for _, want := range []string{
		`data-legend-kind="external"`,
		`#ff85b3`,
		`node[visualKind = "projection"], node[visualKind = "external"]`,
		`External System`,
		`.external-pill`,
		`"kind":"external"`,
		`"name":"Stripe"`,
		`"name":"SendGrid"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("viewer HTML missing external system marker %q", want)
		}
	}
}

func TestRenderAppShell_BundledAndCDN(t *testing.T) {
	t.Parallel()

	bundled, err := viewer.RenderAppShell(viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderAppShell bundled: %v", err)
	}
	bundledHTML := string(bundled)
	if !strings.Contains(bundledHTML, "ui/initialize") || !strings.Contains(bundledHTML, "ui/notifications/tool-result") {
		t.Fatal("expected MCP Apps bridge inside bundled shell")
	}
	if !strings.Contains(bundledHTML, "let payload = null;") {
		t.Fatal("expected null initial payload in app shell")
	}
	if strings.Contains(bundledHTML, viewer.CDNOrigin) {
		t.Fatal("bundled shell must not reference external CDN origin")
	}
	for _, marker := range []string{
		`<body class="show-legend">`,
		"body.show-legend #legend-bar",
		"body.show-flows aside.flow-browser",
		"body.show-inspector aside.inspector",
		"body.is-mcp-app #legend-bar",
		"compactFlowsBtn",
		"compactLegendBtn",
		"compactInspectorBtn",
	} {
		if !strings.Contains(bundledHTML, marker) {
			t.Fatalf("expected compact MCP Apps layout marker %q in app shell", marker)
		}
	}

	cdn, err := viewer.RenderAppShell(viewer.Options{BundleAssets: false, Theme: viewer.ThemeStickiesLight})
	if err != nil {
		t.Fatalf("RenderAppShell cdn: %v", err)
	}
	cdnHTML := string(cdn)
	if !strings.Contains(cdnHTML, viewer.CDNOrigin) {
		t.Fatal("expected CDN origin in non-bundled shell")
	}
	if !strings.Contains(cdnHTML, `data-theme="stickies-light"`) {
		t.Fatal("expected explicit light theme in shell")
	}

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{ID: "cmd1", TraceID: "t1", FlowKey: "f1", BC: "ordering", Kind: choreo.KindCommand, Name: "PlaceOrder", Outcome: choreo.OutcomeSucceeded},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}
	standalone, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	if strings.Contains(string(standalone), "ui/initialize") {
		t.Fatal("standalone RenderSnapshot must not inject MCP Apps bridge script")
	}
}

func TestMCPAppBridge_RuntimeBehavior(t *testing.T) {
	t.Parallel()

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS bridge runtime test")
	}

	bridgePath, err := filepath.Abs(filepath.Join("assets", "mcp_app_bridge.js"))
	if err != nil {
		t.Fatalf("abs bridge path: %v", err)
	}
	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(process.argv[2], "utf8");

function makeHarness(sameWindow) {
  const sent = [];
  const listeners = {};
  const bodyClasses = new Set();
  const calls = { mounts: [], messages: [], themes: [], teardowns: 0 };
  const parent = { postMessage: (msg) => sent.push(msg) };
  const doc = {
    body: { classList: { add: (c) => bodyClasses.add(c) } },
    documentElement: { scrollWidth: 960, scrollHeight: 150 },
  };
  const win = {
    parent: null,
    innerWidth: 960,
    addEventListener: (type, fn) => { (listeners[type] = listeners[type] || []).push(fn); },
    __choreoViewerMount: (p) => calls.mounts.push(p),
    __choreoViewerShowMessage: (m) => calls.messages.push(m),
    __choreoViewerApplyTheme: (t) => calls.themes.push(t),
    __choreoViewerTeardown: () => { calls.teardowns += 1; },
  };
  win.parent = sameWindow ? win : parent;
  vm.runInNewContext(src, { window: win, document: doc });
  const dispatch = (data, source = parent) => {
    for (const fn of listeners.message || []) fn({ data, source });
  };
  const plain = (v) => JSON.parse(JSON.stringify(v));
  return { sent, calls, bodyClasses, dispatch, parent, plain };
}

// Standalone window (parent === window): no messages emitted, no embedded class added.
const standalone = makeHarness(true);
assert.strictEqual(standalone.sent.length, 0);
assert.strictEqual(standalone.bodyClasses.has("is-mcp-app"), false);

// Init error surfaces message and does not send initialized.
const errHarness = makeHarness(false);
errHarness.dispatch({ jsonrpc: "2.0", id: 1, error: { code: -32602, message: "missing appCapabilities" } });
assert.strictEqual(errHarness.sent.length, 1);
assert.strictEqual(errHarness.calls.messages.length, 1);
assert.ok(errHarness.calls.messages[0].includes("missing appCapabilities"));

// Embedded iframe happy/fail flows.
const h = makeHarness(false);
assert.strictEqual(h.bodyClasses.has("is-mcp-app"), true);
assert.strictEqual(h.sent.length, 1);
assert.strictEqual(h.sent[0].method, "ui/initialize");
assert.strictEqual(h.sent[0].params.protocolVersion, "2026-01-26");
assert.deepStrictEqual(h.plain(h.sent[0].params.appCapabilities), {});
assert.strictEqual("capabilities" in h.sent[0].params, false);

// Ignore untrusted source and non-2.0 messages.
h.dispatch({ jsonrpc: "2.0", id: 1, result: { hostContext: { theme: "dark" } } }, {});
h.dispatch({ jsonrpc: "1.0", id: 1, result: { hostContext: { theme: "dark" } } });
assert.strictEqual(h.sent.length, 1);
assert.strictEqual(h.calls.themes.length, 0);

// Complete handshake, apply host light theme, and emit size-changed.
h.dispatch({ jsonrpc: "2.0", id: 1, result: { hostContext: { theme: "light" } } });
assert.strictEqual(h.sent.length, 3);
assert.strictEqual(h.sent[1].method, "ui/notifications/initialized");
assert.strictEqual(h.sent[2].method, "ui/notifications/size-changed");
assert.deepStrictEqual(h.plain(h.sent[2].params), { width: 960, height: 680 });
assert.deepStrictEqual(h.plain(h.calls.themes), ["stickies-light"]);

// Respond to ping requests.
h.dispatch({ jsonrpc: "2.0", id: 99, method: "ping" });
assert.deepStrictEqual(h.plain(h.sent[3]), { jsonrpc: "2.0", id: 99, result: {} });

// Host theme change works while theme is unpinned.
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "dark" } });
assert.deepStrictEqual(h.plain(h.calls.themes), ["stickies-light", "stickies-dark"]);

// tool-result with direct structuredContent mounts snapshot, forwards aggregates, and pins explicit theme.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: {
    structuredContent: {
      mode: "map",
      theme: "stickies-light",
      title: "Map 1",
      snapshot: { nodes: [1] },
      aggregates: {
        commands: { "ordering|PlaceOrder": "Order" },
        events: { "ordering|OrderPlaced": "Order" }
      }
    }
  }
});
assert.strictEqual(h.calls.mounts.length, 1);
assert.strictEqual(h.calls.mounts[0].title, "Map 1");
assert.deepStrictEqual(h.plain(h.calls.mounts[0].aggregates), {
  commands: { "ordering|PlaceOrder": "Order" },
  events: { "ordering|OrderPlaced": "Order" }
});
// Identical size should not spam duplicate size-changed notifications.
assert.strictEqual(h.sent.length, 4);

// Host theme change is ignored after explicit theme pin.
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "dark" } });
assert.strictEqual(h.calls.themes.length, 2);

// Nested params.result.structuredContent mounts a second snapshot cleanly, omits absent aggregates,
// and resets themePinned when theme is omitted.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { result: { structuredContent: { snapshot: { nodes: [2] } } } }
});
assert.strictEqual(h.calls.mounts.length, 2);
assert.deepStrictEqual(h.plain(h.calls.mounts[1].snapshot), { nodes: [2] });
assert.strictEqual("aggregates" in h.calls.mounts[1], false);
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "dark" } });
assert.strictEqual(h.calls.themes.length, 3);

// Explicit theme pins again; diff payload with theme: "system" mounts diff and unpins theme.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { mode: "map", theme: "stickies-dark", snapshot: { nodes: [20] } } }
});
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "light" } });
assert.strictEqual(h.calls.themes.length, 3);

h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { mode: "diff", theme: "system", title: "Diff 1", diff: { nodes: [21] } } }
});
const diffMount = h.calls.mounts[h.calls.mounts.length - 1];
assert.strictEqual(diffMount.mode, "diff");
assert.strictEqual(diffMount.title, "Diff 1");
assert.deepStrictEqual(h.plain(diffMount.diff), { nodes: [21] });
assert.strictEqual("snapshot" in diffMount, false);
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "light" } });
assert.strictEqual(h.calls.themes.length, 4);
assert.strictEqual(h.calls.themes[3], "stickies-light");

// Diff mode without diff field is ignored, even when snapshot is present.
const mountCountBeforeBadDiff = h.calls.mounts.length;
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/tool-result", params: { structuredContent: { mode: "diff" } } });
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/tool-result", params: { structuredContent: { mode: "diff", snapshot: { nodes: [22] } } } });
assert.strictEqual(h.calls.mounts.length, mountCountBeforeBadDiff);

// Explicit empty theme string resets themePinned as well.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { mode: "map", theme: "stickies-light", snapshot: { nodes: [23] } } }
});
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "dark" } });
assert.strictEqual(h.calls.themes.length, 4);
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { mode: "map", theme: "", snapshot: { nodes: [24] } } }
});
h.dispatch({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: { theme: "dark" } });
assert.strictEqual(h.calls.themes.length, 5);
assert.strictEqual(h.calls.themes[4], "stickies-dark");

const prevMounts = h.calls.mounts.length;

// Nested params.result.structuredContent forwards aggregates and ignores non-object values.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: {
    result: {
      structuredContent: {
        snapshot: { nodes: [3] },
        aggregates: { events: { "billing|Charged": "Invoice" } }
      }
    }
  }
});
assert.strictEqual(h.calls.mounts.length, prevMounts + 1);
assert.deepStrictEqual(h.plain(h.calls.mounts[prevMounts].aggregates), {
  events: { "billing|Charged": "Invoice" }
});
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { snapshot: { nodes: [4] }, aggregates: ["invalid"] } }
});
assert.strictEqual(h.calls.mounts.length, prevMounts + 2);
assert.strictEqual("aggregates" in h.calls.mounts[prevMounts + 1], false);
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { structuredContent: { snapshot: { nodes: [5] }, aggregates: null } }
});
assert.strictEqual(h.calls.mounts.length, prevMounts + 3);
assert.strictEqual("aggregates" in h.calls.mounts[prevMounts + 2], false);

// isError extracts text content and falls back when content is empty.
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { isError: true, content: [{ type: "text", text: "lint failed" }] }
});
h.dispatch({
  jsonrpc: "2.0",
  method: "ui/notifications/tool-result",
  params: { isError: true }
});
assert.deepStrictEqual(h.plain(h.calls.messages), ["lint failed", "Choreography spec could not be rendered."]);

// ui/resource-teardown calls teardown hook and acknowledges.
h.dispatch({ jsonrpc: "2.0", id: 100, method: "ui/resource-teardown", params: {} });
assert.strictEqual(h.calls.teardowns, 1);
assert.deepStrictEqual(h.plain(h.sent[4]), { jsonrpc: "2.0", id: 100, result: {} });
`
	tmpScript := filepath.Join(t.TempDir(), "test_bridge.js")
	if err := os.WriteFile(tmpScript, []byte(harness), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	cmd := exec.CommandContext(t.Context(), nodeBin, tmpScript, bridgePath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node bridge runtime test failed: %v\n%s", err, out)
	}
}

func TestRenderAggregates_BadgesAndStickies(t *testing.T) {
	t.Parallel()

	snap := buildTestSnapshot(t)

	// Without Options.Aggregates, payload omits "aggregates".
	plainHTML, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot plain: %v", err)
	}
	if strings.Contains(string(plainHTML), `"aggregates":`) {
		t.Fatal("expected payload to omit aggregates when Options.Aggregates is nil")
	}

	// With Options.Aggregates, payload embeds lookup and UI defaults toggle OFF.
	aggHTML, err := viewer.RenderSnapshot(snap, viewer.Options{
		BundleAssets: true,
		Aggregates: &viewer.AggregateLookup{
			Commands: map[string]string{viewer.AggregateKey("ordering", "PlaceOrder"): "Order"},
			Events:   map[string]string{viewer.AggregateKey("ordering", "OrderPlaced"): "Order"},
		},
	})
	if err != nil {
		t.Fatalf("RenderSnapshot with aggregates: %v", err)
	}
	html := string(aggHTML)
	for _, want := range []string{
		`"aggregates":{"commands":{"ordering|PlaceOrder":"Order"},"events":{"ordering|OrderPlaced":"Order"}}`,
		`id="toggleAggregates"`,
		`data-legend-kind="aggregate"`,
		`aria-pressed="false"`,
		`aggregate: false`,
		`aggregateBadgeSvg`,
		`resolveNodeAggregates`,
		`splitEdgeKeys`,
		`data-legend-glyph="aggregate"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("rendered HTML missing %q", want)
		}
	}

	nodeBin, lookErr := exec.LookPath("node")
	if lookErr != nil {
		t.Skip("node not installed; skipping viewer JS syntax and aggregate resolver runtime check")
	}

	const scriptStartMarker = "<script>\n(function () {\n  let payload ="
	scriptStart := strings.Index(html, scriptStartMarker)
	if scriptStart < 0 {
		t.Fatal("could not locate inline viewer script block")
	}
	jsBody := html[scriptStart+len("<script>\n"):]
	scriptEnd := strings.Index(jsBody, "</script>")
	if scriptEnd < 0 {
		t.Fatal("could not locate closing </script> tag")
	}
	jsBody = jsBody[:scriptEnd]

	// Syntax check full inline viewer script.
	syntaxPath := filepath.Join(t.TempDir(), "viewer_check.js")
	if wErr := os.WriteFile(syntaxPath, []byte(jsBody), 0o600); wErr != nil {
		t.Fatalf("write syntax check file: %v", wErr)
	}
	if out, cErr := exec.CommandContext(t.Context(), nodeBin, "--check", syntaxPath).CombinedOutput(); cErr != nil {
		t.Fatalf("viewer.html inline JS syntax error: %v\n%s", cErr, out)
	}

	// Unit-test resolveNodeAggregates directly against spec, streamType, aggregate metadata, and ambiguity.
	fnStart := strings.Index(jsBody, "function resolveNodeAggregates(")
	fnEnd := strings.Index(jsBody, "function diffPrefix(")
	if fnStart < 0 || fnEnd <= fnStart {
		t.Fatal("could not extract resolveNodeAggregates from viewer.html")
	}
	resolverSrc := jsBody[fnStart:fnEnd]
	harness := `
const assert = require("assert");
let payload = {
  aggregates: {
    commands: { "ordering|PlaceOrder": "Order" },
    events: { "ordering|OrderPlaced": "Order" }
  }
};
` + resolverSrc + `
// 1. Spec lookup.
let map = resolveNodeAggregates([
  { id: "c1", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "e1", bc: "ordering", kind: "event", name: "OrderPlaced" }
], [{ from: "c1", to: "e1" }]);
assert.strictEqual(map.get("c1"), "Order");
assert.strictEqual(map.get("e1"), "Order");

// 2. Trace-only fallback via streamType and metadata.aggregate + command inheritance.
payload = {};
map = resolveNodeAggregates([
  { id: "c1", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "e1", bc: "ordering", kind: "event", name: "OrderPlaced", metadata: { streamType: "OrderStream" } },
  { id: "c2", bc: "billing", kind: "command", name: "Charge" },
  { id: "e2", bc: "billing", kind: "event", name: "Charged", metadata: { aggregate: "Invoice" } },
  // Ambiguous command emitting events for two distinct aggregates must not guess.
  { id: "c3", bc: "mixed", kind: "command", name: "DoBoth" },
  { id: "e3a", bc: "mixed", kind: "event", name: "EA", metadata: { streamType: "AggA" } },
  { id: "e3b", bc: "mixed", kind: "event", name: "EB", metadata: { streamType: "AggB" } }
], [
  { from: "c1", to: "e1" },
  { from: "c2", to: "e2" },
  { from: "c3", to: "e3a" },
  { from: "c3", to: "e3b" }
]);
assert.strictEqual(map.get("e1"), "OrderStream");
assert.strictEqual(map.get("c1"), "OrderStream");
assert.strictEqual(map.get("e2"), "Invoice");
assert.strictEqual(map.get("c2"), "Invoice");
assert.strictEqual(map.get("c3"), undefined);
`
	tmpHarness := filepath.Join(t.TempDir(), "test_agg.js")
	if wErr := os.WriteFile(tmpHarness, []byte(harness), 0o600); wErr != nil {
		t.Fatalf("write resolver harness: %v", wErr)
	}
	if out, rErr := exec.CommandContext(t.Context(), nodeBin, tmpHarness).CombinedOutput(); rErr != nil {
		t.Fatalf("resolveNodeAggregates JS test failed: %v\n%s", rErr, out)
	}
}

func TestBuildSnapshotPayload_AndNewAggregateLookup(t *testing.T) {
	t.Parallel()

	if agg := viewer.NewAggregateLookup(nil, nil); agg != nil {
		t.Fatalf("expected nil lookup for nil maps, got %+v", agg)
	}
	if agg := viewer.NewAggregateLookup(map[string]string{}, map[string]string{}); agg != nil {
		t.Fatalf("expected nil lookup for empty maps, got %+v", agg)
	}

	snap := buildTestSnapshot(t)
	if _, err := viewer.BuildSnapshotPayload(nil, viewer.Options{}); err == nil {
		t.Fatal("expected error for nil snapshot")
	}
	if _, err := viewer.BuildSnapshotPayload(snap, viewer.Options{Theme: "invalid"}); err == nil {
		t.Fatal("expected error for invalid theme")
	}

	agg := viewer.NewAggregateLookup(
		map[string]string{viewer.AggregateKey("ordering", "PlaceOrder"): "Order"},
		map[string]string{viewer.AggregateKey("ordering", "OrderPlaced"): "Order"},
	)
	opts := viewer.Options{Theme: "dark", Aggregates: agg}
	payload, err := viewer.BuildSnapshotPayload(snap, opts)
	if err != nil {
		t.Fatalf("BuildSnapshotPayload: %v", err)
	}
	if payload.Mode != "map" || payload.Theme != viewer.ThemeStickiesDark || payload.Aggregates != agg {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	rendered, err := viewer.RenderSnapshot(snap, opts)
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	if !strings.Contains(string(rendered), string(rawPayload)) {
		t.Fatalf("RenderSnapshot HTML does not embed exact BuildSnapshotPayload JSON")
	}

	emptyPayload, err := viewer.BuildSnapshotPayload(snap, viewer.Options{
		Aggregates: &viewer.AggregateLookup{},
	})
	if err != nil {
		t.Fatalf("BuildSnapshotPayload empty agg: %v", err)
	}
	if emptyPayload.Aggregates != nil {
		t.Fatalf("expected empty AggregateLookup to be normalized to nil, got %+v", emptyPayload.Aggregates)
	}
}

func TestViewer_WhenCollapseAndInspectorLifecycle(t *testing.T) {
	t.Parallel()

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping viewer JS lifecycle test")
	}

	shell, err := viewer.RenderAppShell(viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderAppShell: %v", err)
	}
	html := string(shell)
	const scriptStartMarker = "<script>\n(function () {\n  let payload ="
	scriptStart := strings.Index(html, scriptStartMarker)
	if scriptStart < 0 {
		t.Fatal("could not locate inline viewer script block")
	}
	jsBody := html[scriptStart+len("<script>\n"):]
	scriptEnd := strings.Index(jsBody, "</script>")
	if scriptEnd < 0 {
		t.Fatal("could not locate closing </script> tag")
	}
	jsBody = jsBody[:scriptEnd]

	// 1. Unit-test buildUniqueRootDataset metadata.when merging without mutating raw nodes.
	fnStart := strings.Index(jsBody, "function getWhenGuard(")
	fnEnd := strings.Index(jsBody, "function getEdgeLabel(")
	collapseStart := strings.Index(jsBody, "function mergeDiffStatuses(")
	collapseEnd := strings.Index(jsBody, "function getActiveDataset(")
	if fnStart < 0 || fnEnd <= fnStart || collapseStart < 0 || collapseEnd <= collapseStart {
		t.Fatal("could not extract buildUniqueRootDataset helpers from viewer.html")
	}
	collapseHarness := `
const assert = require("assert");
const isDiff = false;
const getBoundaryRole = (n) => (n && (n.boundaryRole || (n.metadata && n.metadata.boundaryRole))) || "";
const getContract = (n) => (n && (n.contract || (n.metadata && n.metadata.contract))) || "";
const getExternalTarget = (n) => (n && (n.external || (n.metadata && n.metadata.external))) || "";
const getActors = (n) => {
  const out = [];
  if (n && n.actor) out.push(n.actor);
  if (n && Array.isArray(n.actors)) out.push(...n.actors);
  return Array.from(new Set(out));
};
const getExternals = (n) => (n && n.external ? [n.external] : []);
` + jsBody[fnStart:fnEnd] + "\n" + jsBody[collapseStart:collapseEnd] + `

const trace1Meta = {};
const trace2Meta = { when: "order.total > 100" };
let rawNodes = [
  { id: "c1", traceId: "t1", flowKey: "f1", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "p1", parentId: "c1", traceId: "t1", flowKey: "f1", bc: "ordering", kind: "policy", name: "FraudCheck", metadata: trace1Meta },
  { id: "c2", traceId: "t2", flowKey: "f2", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "p2", parentId: "c2", traceId: "t2", flowKey: "f2", bc: "ordering", kind: "policy", name: "FraudCheck", metadata: trace2Meta }
];
let rawEdges = [
  { from: "c1", to: "p1" },
  { from: "c2", to: "p2" }
];
let rawFlows = [
  { traceId: "t1", anchorNodeId: "c1", flowKey: "f1", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { traceId: "t2", anchorNodeId: "c2", flowKey: "f2", bc: "ordering", kind: "command", name: "PlaceOrder" }
];

let ds = buildUniqueRootDataset();
let policies = ds.nodes.filter((n) => n.kind === "policy" && n.name === "FraudCheck");
assert.strictEqual(policies.length, 1);
assert.strictEqual(getWhenGuard(policies[0]), "order.total > 100");
assert.strictEqual(policies[0].metadata.when, "order.total > 100");
assert.strictEqual(trace1Meta.when, undefined, "raw trace 1 metadata must not be mutated");

// Preserve other keys in first.metadata alongside merged when guard.
const noteMeta = { note: "audit" };
rawNodes[1] = { ...rawNodes[1], metadata: noteMeta };
ds = buildUniqueRootDataset();
policies = ds.nodes.filter((n) => n.kind === "policy" && n.name === "FraudCheck");
assert.deepStrictEqual(policies[0].metadata, { note: "audit", when: "order.total > 100" });
assert.strictEqual(noteMeta.when, undefined);

// Distinct non-empty guards merge deterministically.
rawNodes[1] = { ...rawNodes[1], metadata: { when: "copy is intact" } };
rawNodes[3] = { ...rawNodes[3], metadata: { when: "copy is damaged" } };
ds = buildUniqueRootDataset();
policies = ds.nodes.filter((n) => n.kind === "policy" && n.name === "FraudCheck");
assert.strictEqual(policies[0].metadata.when, "copy is damaged; copy is intact");

// Unguarded policies do not fabricate metadata or when.
rawNodes = [
  { id: "c1", traceId: "t1", flowKey: "f1", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "p1", parentId: "c1", traceId: "t1", flowKey: "f1", bc: "ordering", kind: "policy", name: "Audit" },
  { id: "c2", traceId: "t2", flowKey: "f2", bc: "ordering", kind: "command", name: "PlaceOrder" },
  { id: "p2", parentId: "c2", traceId: "t2", flowKey: "f2", bc: "ordering", kind: "policy", name: "Audit", metadata: {} }
];
ds = buildUniqueRootDataset();
policies = ds.nodes.filter((n) => n.kind === "policy" && n.name === "Audit");
assert.strictEqual(policies.length, 1);
assert.strictEqual("metadata" in policies[0], false);
assert.strictEqual(getWhenGuard(policies[0]), "");
`
	collapsePath := filepath.Join(t.TempDir(), "test_collapse.js")
	if wErr := os.WriteFile(collapsePath, []byte(collapseHarness), 0o600); wErr != nil {
		t.Fatalf("write collapse harness: %v", wErr)
	}
	if out, rErr := exec.CommandContext(t.Context(), nodeBin, collapsePath).CombinedOutput(); rErr != nil {
		t.Fatalf("buildUniqueRootDataset JS test failed: %v\n%s", rErr, out)
	}

	// 2. Test full viewer script inspector cleanup and null-cy click guard.
	inspectorHarness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(process.argv[2], "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, force) => {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (force) set.add(c); else set.delete(c);
      return !!force;
    },
    contains: (c) => set.has(c),
  };
}

function makeEl(id = "") {
  let innerHTML = "";
  const listeners = {};
  const attrs = {};
  return {
    id,
    value: "",
    textContent: "",
    style: {},
    classList: makeClassList(),
    children: [],
    set innerHTML(v) {
      innerHTML = String(v);
      if (id === "inspector") {
        // Track whether inspector-title is present after innerHTML updates.
        if (innerHTML.includes('id="inspector-title"')) {
          elements["inspector-title"] = inspectorTitleEl;
        } else {
          delete elements["inspector-title"];
        }
        // Simulate [data-focus-id] neighbor list items when rendered.
        if (innerHTML.includes('data-focus-id=')) {
          neighborLi = makeEl("neighbor-li");
          neighborLi.setAttribute("data-focus-id", "e1");
          lastStaleNeighborLi = neighborLi;
        } else {
          neighborLi = null;
        }
      }
    },
    get innerHTML() { return innerHTML; },
    appendChild(child) { this.children.push(child); },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k] || null; },
    addEventListener(t, fn) { (listeners[t] = listeners[t] || []).push(fn); },
    click() { (listeners.click || []).forEach((fn) => fn({ currentTarget: this, target: this })); },
    querySelectorAll(sel) {
      if (id === "inspector" && sel === "[data-focus-id]" && neighborLi) return [neighborLi];
      return [];
    },
  };
}

const inspectorTitleEl = makeEl("inspector-title");
const elements = {};
let neighborLi = null;
let lastStaleNeighborLi = null;
[
  "mode-badge", "subtitle", "diff-legend-chips", "flow-heading",
  "toggleFlowMode", "toggleTouchedOnly", "flow-subtitle", "inspector-title",
  "toggleDir", "toggleSnapGrid", "toggleFlowGrouping", "fitBtn", "resetBtn",
  "exportPngBtn", "search-box", "flowList", "flowFooter", "cy", "inspector"
].forEach((id) => { elements[id] = id === "inspector-title" ? inspectorTitleEl : makeEl(id); });

let tapHandlers = {};
let destroyCount = 0;
function makeFakeNode(data) {
  const self = {
    length: 1,
    data: (k) => (k === undefined ? data : data[k]),
    incomers: () => ({ length: 0, forEach: () => {} }),
    outgoers: () => {
      const target = {
        data: () => ({ id: "e1", visualKind: "event", label: "Event\nOrderPlaced", raw: { name: "OrderPlaced" } }),
      };
      return { length: 1, forEach: (fn) => fn(target) };
    },
    predecessors: () => ({ union: () => self }),
    successors: () => ({ union: () => self }),
    parents: () => ({}),
    union: () => self,
    addClass: () => {},
    removeClass: () => {},
  };
  return self;
}

const fakeNode = makeFakeNode({
  id: "c1", visualKind: "command", rawKind: "command", bc: "ordering",
  label: "Command\nPlaceOrder", raw: { id: "c1", kind: "command", name: "PlaceOrder", bc: "ordering" }
});

const doc = {
  title: "",
  body: { classList: makeClassList() },
  documentElement: { setAttribute: () => {}, getAttribute: () => null },
  getElementById: (id) => elements[id] || null,
  querySelector: () => makeEl("meta"),
  querySelectorAll: () => [],
  createElement: (tag) => makeEl(tag),
};

const win = {
  addEventListener: () => {},
  cytoscape: () => {
    tapHandlers = {};
    const cyInst = {
      on: (ev, sel, fn) => {
        if (typeof sel === "function") { tapHandlers[ev] = sel; return; }
        tapHandlers[ev + ":" + sel] = fn;
      },
      elements: () => ({ removeClass: () => {}, not: () => ({ addClass: () => {} }), addClass: () => {} }),
      nodes: () => ({ forEach: () => {}, toArray: () => [], length: 0 }),
      edges: () => ({ forEach: () => {}, toArray: () => [], length: 0 }),
      layout: () => ({ on: () => {}, run: () => {} }),
      fit: () => {},
      resize: () => {},
      style: () => {},
      getElementById: () => ({ length: 0 }),
      destroy: () => { destroyCount += 1; },
    };
    return cyInst;
  },
};
win.cytoscape.use = () => {};

const ctx = { window: win, document: doc, console, setTimeout, clearTimeout, localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} }, btoa: (s) => Buffer.from(s).toString("base64") };
vm.runInNewContext(src, ctx);

const snapPayload = {
  mode: "map",
  snapshot: {
    nodes: [{ id: "c1", traceId: "t1", flowKey: "f1", bc: "ordering", kind: "command", name: "PlaceOrder" }],
    edges: [],
    flows: [{ traceId: "t1", anchorNodeId: "c1", flowKey: "f1", bc: "ordering", kind: "command", name: "PlaceOrder" }],
  }
};

function selectNode() {
  assert.strictEqual(typeof tapHandlers["tap:node"], "function");
  tapHandlers["tap:node"]({ target: fakeNode });
  assert.strictEqual(doc.body.classList.contains("show-inspector"), true);
  assert.ok(elements.inspector.innerHTML.includes('data-focus-id="e1"'));
  assert.ok(lastStaleNeighborLi);
}

// Teardown clears #inspector, hides drawer, destroys cy, and guards stale click.
win.__choreoViewerMount(snapPayload);
selectNode();
const staleAfterTeardown = lastStaleNeighborLi;
win.__choreoViewerTeardown();
assert.strictEqual(doc.body.classList.contains("show-inspector"), false);
assert.strictEqual(elements.inspector.innerHTML.includes("data-focus-id"), false);
assert.ok(elements["inspector-title"]);
assert.doesNotThrow(() => staleAfterTeardown.click());

// showMessage / empty state clears #inspector, hides drawer, and guards stale click.
win.__choreoViewerMount(snapPayload);
selectNode();
const staleAfterEmpty = lastStaleNeighborLi;
win.__choreoViewerShowMessage("boom");
assert.strictEqual(doc.body.classList.contains("show-inspector"), false);
assert.strictEqual(elements.inspector.innerHTML.includes("data-focus-id"), false);
assert.ok(elements["inspector-title"]);
assert.doesNotThrow(() => staleAfterEmpty.click());

// Remounting a diff payload resets #inspector without throwing on missing #inspector-title.
win.__choreoViewerMount(snapPayload);
selectNode();
win.__choreoViewerMount({ mode: "diff", diff: { nodes: [], edges: [], flows: [] } });
assert.strictEqual(doc.body.classList.contains("show-inspector"), false);
assert.strictEqual(elements.inspector.innerHTML.includes("data-focus-id"), false);
assert.strictEqual(elements["inspector-title"].textContent, "Diff Inspector");

// Mounting null payload also clears #inspector cleanly.
selectNode();
win.__choreoViewerMount(null);
assert.strictEqual(doc.body.classList.contains("show-inspector"), false);
assert.strictEqual(elements.inspector.innerHTML.includes("data-focus-id"), false);
assert.ok(elements["inspector-title"]);
assert.ok(destroyCount >= 2);
`
	inspectorScriptPath := filepath.Join(t.TempDir(), "viewer_inline.js")
	if wErr := os.WriteFile(inspectorScriptPath, []byte(jsBody), 0o600); wErr != nil {
		t.Fatalf("write inline viewer script: %v", wErr)
	}
	inspectorHarnessPath := filepath.Join(t.TempDir(), "test_inspector.js")
	if wErr := os.WriteFile(inspectorHarnessPath, []byte(inspectorHarness), 0o600); wErr != nil {
		t.Fatalf("write inspector harness: %v", wErr)
	}
	if out, rErr := exec.CommandContext(t.Context(), nodeBin, inspectorHarnessPath, inspectorScriptPath).CombinedOutput(); rErr != nil {
		t.Fatalf("inspector lifecycle JS test failed: %v\n%s", rErr, out)
	}
}

func TestRenderSynthesized_UncoveredStylingAndInspector(t *testing.T) {
	t.Parallel()

	snap, err := choreo.Canonicalize([]choreo.RawNode{
		{
			ID: "cmd-declared", TraceID: "t1", FlowKey: "declared",
			Actor: "Customer", BC: "orders", Kind: choreo.KindCommand, Name: "CancelOrder",
			Outcome: choreo.OutcomeRejected, Error: "cannot cancel",
		},
		{
			ID: "cmd-synth", TraceID: "t2", FlowKey: "",
			External: "Stripe", BC: "orders", Kind: choreo.KindCommand, Name: "CancelOrder",
			Outcome: choreo.OutcomeSucceeded, Synthesized: true,
		},
		{
			ID: "evt-synth", ParentID: "cmd-synth", TraceID: "t2", FlowKey: "",
			BC: "orders", Kind: choreo.KindEvent, Name: "OrderCanceled",
			Outcome: choreo.OutcomeSucceeded, Synthesized: true,
		},
	})
	if err != nil {
		t.Fatalf("Canonicalize: %v", err)
	}

	payload, err := viewer.BuildSnapshotPayload(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("BuildSnapshotPayload: %v", err)
	}
	var sawSynthFlow bool
	for _, f := range payload.Snapshot.Flows {
		if f.FlowKey == "" && f.Synthesized {
			sawSynthFlow = true
		}
	}
	if !sawSynthFlow {
		t.Fatalf("expected synthesized flow in viewer payload, got %+v", payload.Snapshot.Flows)
	}

	rendered, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderSnapshot: %v", err)
	}
	html := string(rendered)
	for _, want := range []string{
		`"synthesized":true`,
		`opacity="0.74"`,
		`stroke-dasharray="6 4"`,
		`edge[?synthesized]`,
		`.flow-uncovered`,
		`--uncovered-bg:`,
		`no scenario`,
		`No scenario covers this path yet`,
		`list.every((x) => !!x.synthesized)`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("rendered viewer HTML missing %q", want)
		}
	}

	d, err := diff.Compare(snap, snap, diff.WithRefs("base", "head"))
	if err != nil {
		t.Fatalf("diff.Compare: %v", err)
	}
	var sawSynthDiffFlow bool
	for _, f := range d.Flows {
		if f.FlowKey == "" && f.Synthesized {
			sawSynthDiffFlow = true
		}
	}
	if !sawSynthDiffFlow {
		t.Fatalf("expected DiffFlow.Synthesized=true in diff output, got %+v", d.Flows)
	}
	diffHTML, err := viewer.RenderDiff(d, viewer.Options{BundleAssets: true})
	if err != nil {
		t.Fatalf("RenderDiff: %v", err)
	}
	if !strings.Contains(string(diffHTML), `"synthesized":true`) {
		t.Fatal("diff HTML missing synthesized:true")
	}
}
