# eventsalsa/choreo

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/choreo.svg)](https://pkg.go.dev/eventsalsa.dev/choreo)

`eventsalsa.dev/choreo` records test-time causal execution spans across bounded contexts, canonicalizes them into deterministic Event Storming graphs (`choreography-trace.json`), computes semantic diffs (`choreo/diff`) for pull requests, and renders self-contained interactive HTML maps (`choreo/viewer`).

The core `eventsalsa.dev/choreo` module uses only the Go standard library (plus embedded MIT-licensed Cytoscape and EPL-2.0-licensed ELK viewer assets in `choreo/viewer`) and never writes choreography metadata into production domain events or database tables.

## Packages

| Module / Package | Purpose |
| :--- | :--- |
| `eventsalsa.dev/choreo` | Thread-safe `Recorder`, `TraceState` context propagation, `KindProjection` (`inline`/`async`), `KindPolicy`, `KindExternal`, JSONL export, and `Canonicalize` |
| `eventsalsa.dev/choreo/spec` | `.choreo` DSL (`external`, `projection ... { on ... }`, `policy ... { on ... }`, `on <Event> { publishes ... }`, `@encrypt(erasable\|rotatable [, by: <field>])`), formatter, compiler, and live conformance verifier |
| `eventsalsa.dev/choreo/lint` | Static DDD, projector/policy isolation (`CHOREO004`/`CHOREO104`), field-encryption & erasure hygiene (`CHOREO003`/`CHOREO006`/`CHOREO105`), version-chain, and cycle linter |
| `eventsalsa.dev/choreo/lsp` | Pure-stdlib JSON-RPC 2.0 Language Server (`choreo lsp`) |
| `eventsalsa.dev/choreo/mcp` | Pure-stdlib Model Context Protocol stdio server (`choreo mcp`) with lint, fmt, grammar, and render tools/resources |
| `eventsalsa.dev/choreo/diff` | Semantic diffing between base and head `Snapshot`s (`Compare`, Markdown PR summaries, CI contract checks) |
| `eventsalsa.dev/choreo/viewer` | Interactive offline HTML Event Storming map & diff viewer (`RenderSnapshot`, `RenderDiff`, `RenderAppShell`) with distinct green Projector, lilac Policy, and pink External System stickies |
| `eventsalsa.dev/choreo/cmd/choreo` | CLI (`compile`, `render`, `diff`, `check`, `fmt`, `lint`, `verify`, `lsp`, `mcp`, `version`) for CI workflows and local inspection |
| [`eventsalsa.dev/choreo/trace`](./trace/) | Non-intrusive integration-test decorators for `cqrs`, `store`, `cqrs/persistence/postgres`, and `consumer` (`WrapReactor`, `WrapTxProjection`, `WrapInlineProjection`) |
| [`choreo/examples`](./examples/) | Runnable multi-bounded-context Ordering + Payments choreography example with Watermill hook and PostgreSQL |

## Quick Start

```bash
go get eventsalsa.dev/choreo
go get eventsalsa.dev/choreo/trace
```

Requires Go `1.27.4+`.

```go
rec, err := choreo.NewRecorder()
if err != nil {
	return err
}

// Attach trace.CommandMiddleware, WrapEventStore, WrapInlineProjection, WrapTxProjection, and WrapReactor (WithReactorAsRelay for relays or WithPolicyName for side-effect policies) in integration tests,
// and label scenarios directly on context before dispatching root commands:
ctx := choreo.WithFlowKey(context.Background(), "happy-order")
_ = cmdBus.Dispatch(ctx, placeOrderCmd)

// Optionally emit trace output when requested by the operator/CI (keeps HTML/diff out of tests):
if traceOut := os.Getenv("CHOREO_TRACE_OUT"); traceOut != "" {
	if err := rec.WriteSnapshotOrRaw(traceOut); err != nil {
		return err
	}
}
```

See the [component documentation](https://eventsalsa.dev/documentation/components/choreo/) and [choreo/examples](./examples/) for end-to-end setup, diffing in PRs, and transport hooks.

## CLI Installation

### Prebuilt Release Binaries

Download prebuilt static binaries and Debian packages from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `choreo/v*` tags:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `choreo_<version>_linux_amd64.tar.gz`, `choreo_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `choreo_<version>_linux_amd64.deb`, `choreo_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `choreo_<version>_darwin_arm64.tar.gz`, `choreo_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `choreo_<version>_windows_amd64.zip`, `choreo_<version>_windows_arm64.zip` |

Verify the archive against the release `checksums.txt`, extract the binary (`choreo` or `choreo.exe`), ensure it is executable on Linux/macOS, and move it onto your `PATH`:

```bash
# Example for Linux amd64 (replace OS/arch as needed; use `shasum -a 256 -c -` on macOS).
# Resolves the latest choreo/v* release automatically; or set VERSION explicitly to pin one.
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"choreo/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"choreo\/v([^"]+)".*/\1/')"
ARCHIVE="choreo_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" choreo
chmod +x choreo
sudo install -m 0755 choreo /usr/local/bin/choreo
choreo --version
```

On Debian / Ubuntu (`.deb`, installs `/usr/bin/choreo`):

```bash
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"choreo/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"choreo\/v([^"]+)".*/\1/')"
DEB="choreo_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
choreo --version
```

On Windows (PowerShell):

```powershell
$Version = (Invoke-RestMethod "https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100" |
  Where-Object { $_.tag_name -match '^choreo/v\d+\.\d+\.\d+$' } |
  Select-Object -First 1 -ExpandProperty tag_name) -replace '^choreo/v', ''
$Archive = "choreo_${Version}_windows_amd64.zip"
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${Version}/${Archive}" -OutFile $Archive
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${Version}/checksums.txt" -OutFile checksums.txt
Get-FileHash $Archive -Algorithm SHA256
Select-String $Archive checksums.txt
Expand-Archive -Path $Archive -DestinationPath .\choreo-bin
```

> **Zed Editor:** When `choreo` is not already on `PATH` (or `$GOPATH/bin` / `$HOME/go/bin`), the [`choreo/editors/zed`](./editors/zed/) extension automatically downloads the matching `choreo` archive from GitHub Releases.
>
> **Sublime Text, `bat` & `delta`:** See [`choreo/editors/sublime`](./editors/sublime/) to install `choreo.sublime-syntax` for `.choreo` highlighting in Sublime Text, `bat`, and `git-delta` CLI diffs.

### Install from Source

Requires Go `1.27.4+`:

```bash
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

## CLI Workflow

```bash
choreo fmt -check ./specs
choreo lint -strict ./specs
choreo compile -raw-dir ./tmp/raw -output head.json
choreo render -input head.json -output choreography-map.html
choreo diff -base base.json -head head.json -base-ref main -head-ref "$GITHUB_HEAD_REF" \
  -json-out diff.json -md-out diff.md -html-out diff.html
choreo check -diff diff.json -fail-on-removed-contracts
```

> **Two-step diff gate (`choreo diff` → `choreo check`):** `choreo check` accepts `-diff <diff.json>`, optional `-spec <path>`, `-fail-on-removed-contracts`, and `-fail-on-removed-nodes` — it does **not** accept `-base` or `-head`. Run `choreo diff -base <base> -head <head> -json-out diff.json` first, then validate the generated file with `choreo check -diff diff.json`.

### Field Encryption Attributes (`.choreo`)

Event and contract `fields {}` declarations support `@encrypt(erasable)` (GDPR crypto-shredding via `DestroyKeys`) and `@encrypt(rotatable)` (operational secret rotation via `RotateKey`/`RewrapKeys`), with an optional explicit DEK scope key field in the same `fields {}` block (`@encrypt(erasable, by: customer_id)`). `choreo lint` enforces valid non-encrypted `by:` target fields (`CHOREO003`), `frozen` event encryption immutability (`CHOREO006`), and warns when integration contracts declare `@encrypt(erasable)` across bounded contexts (`CHOREO105`).

## MCP Server (`choreo mcp`)

`choreo mcp` runs a pure-stdlib Model Context Protocol (MCP) server over newline-delimited JSON-RPC 2.0 stdio with no external hosting or dependencies.

- **Tools:** `choreo_lint` (multi-file inline or `-root`-scoped, optional baseline and `strict`), `choreo_fmt` (read-only in-memory formatting), `choreo_render` (validates, compiles, and renders a choreography map via `ui://choreo/viewer`, bounded `choreo://renders/<id>.html` `resource_link`, optional `output_path` inside `-root`, or opt-in `inline_html`), and `choreo_grammar`.
- **Resources:** `choreo://grammar` (`text/markdown`), `ui://choreo/viewer` (`text/html;profile=mcp-app`, bundled offline by default or `ui://choreo/viewer?cdn=1` with `-cdn-assets`), and retained `choreo://renders/<id>.html` artifacts (`text/html`).
- **Flags:**
  - `-root <dir>` *(repeatable)*: workspace root confined via `os.Root` for `path`, `base_path`, and `output_path`. **Recommended** for local stdio setups so agents can pass workspace paths directly instead of copying large `.choreo` files into inline `files` arguments. Omit for inline-only mode.
  - `-cdn-assets`: load Cytoscape and ELK from pinned jsDelivr URLs in `ui://choreo/viewer` (declared via `_meta.ui.csp.resourceDomains`) instead of bundling inline.

Example stdio MCP client configuration:

```json
{
  "mcpServers": {
    "eventsalsa-choreo": {
      "command": "choreo",
      "args": ["mcp", "-root", "/path/to/workspace"]
    }
  }
}
```
