# eventsalsa/forge

`eventsalsa.dev/forge` installs a universal `AGENTS.md` + `.agents/skills/` baseline separating tactical DDD/CQRS definitions from runtime implementation interpretations (with optional `-targets claude` compatibility symlinks, opt-in stack `-addons`, and curated `-packs`) alongside a layout-agnostic domain event compatibility & `.choreo` spec parity linter (`forge check-events`).

## Installation

### Prebuilt Release Binaries

Download prebuilt static binaries and Debian packages from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `forge/v*` tags:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `forge_<version>_linux_amd64.tar.gz`, `forge_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `forge_<version>_linux_amd64.deb`, `forge_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `forge_<version>_darwin_arm64.tar.gz`, `forge_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `forge_<version>_windows_amd64.zip`, `forge_<version>_windows_arm64.zip` |

Verify the archive against the release `checksums.txt`, extract the binary (`forge` or `forge.exe`), ensure it is executable on Linux/macOS, and move it onto your `PATH`:

```bash
# Example (Linux amd64 — replace version and OS/arch as needed; use `shasum -a 256 -c -` on macOS)
VERSION="0.0.3"
ARCHIVE="forge_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" forge
chmod +x forge
sudo install -m 0755 forge /usr/local/bin/forge
forge --version
```

On Debian / Ubuntu (`.deb`, installs `/usr/bin/forge`):

```bash
VERSION="0.0.3"
DEB="forge_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
forge --version
```

On Windows (PowerShell):

```powershell
$Version = "0.0.2"
$Archive = "forge_${Version}_windows_amd64.zip"
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${Version}/${Archive}" -OutFile $Archive
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${Version}/checksums.txt" -OutFile checksums.txt
Get-FileHash $Archive -Algorithm SHA256
Select-String $Archive checksums.txt
Expand-Archive -Path $Archive -DestinationPath .\forge-bin
```

### Install from Source

Requires Go `1.27.4+`:

```bash
go install eventsalsa.dev/forge/cmd/forge@latest
```

## Quick Start

```bash
# Install the universal AGENTS.md + .agents/skills/ baseline (Clean Architecture, DDD/CQRS, domain modeling)
forge init

# Optionally add Claude Code compatibility symlinks (CLAUDE.md -> AGENTS.md, .claude/skills/* -> ../../.agents/skills/*)
forge init -targets claude

# Opt into a curated stack pack (cqrs-postgres, event-sourcing, or ai-factory) + extra add-ons
forge init -packs ai-factory -addons openapi-ogen

# Refresh installed baseline, symlinks, and previously enabled packs/add-ons without overwriting custom prose
forge sync

# Inspect compatibility targets, core skills, curated packs, and optional add-ons
forge list

# Enforce Clean Architecture boundaries using go-arch-lint across any folder layout
go-arch-lint check

# Enforce domain event compatibility and .choreo spec parity (EVENT001-EVENT005)
forge check-events -dir .
forge check-events -dir . -against main
forge check-events -dir . -against main -discovery eventmap-gen
```

## Core Base & Curated Packs (`-packs` / `-addons`)

Base rules define Clean Architecture, bounded-context isolation, tactical CQRS (`command.Bus` vs `query.Bus`), single-aggregate transactions, immutable versioned contracts/events, and when to choose Event Sourcing (`Decider` + `store`) vs. State-Based persistence (`StateRepository` + SQL outbox). Core skills (`eventsalsa-domain`, `eventsalsa-cqrs`) map those tactical concepts to Go implementations; stack-specific tooling and integrations stay opt-in:

- **Curated Packs (`-packs`):**
  - `cqrs-postgres`: `go-arch-lint`, `postgres`, `testcontainers`
  - `event-sourcing`: `consumer`, `event-sourcing`, `go-arch-lint`, `postgres`, `testcontainers`, `watermill`
  - `ai-factory`: `choreo`, `consumer`, `encryption`, `event-sourcing`, `github-ci`, `go-arch-lint`, `postgres`, `proto-buf`, `testcontainers`, `watermill`
- **Individual Add-Ons (`-addons`):**
  - **Components:** `postgres`, `event-sourcing`, `consumer`, `watermill`, `encryption`, `choreo`
  - **Ecosystem & CI:** `proto-buf`, `testcontainers`, `go-arch-lint`, `github-ci`
  - **Standalone (outside curated packs):** `fx`, `openapi-ogen`, `pr-workflows`, `storming`

## Enforced Event Schema Rules (`forge check-events`)

`forge check-events` supports `-discovery auto` (default) and `-discovery eventmap-gen`:

- **`auto` (default):** Unions sniffed `eventmap-gen` targets (`//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports) with `**/domain/events` directories (retaining un-migrated `domain/events` in mixed repositories), falling back to non-`public` `**/events` only when neither exists.
- **`eventmap-gen`:** Uses strictly sniffed `eventmap-gen` directives and generated codec imports with zero folder-name guessing (returns zero events cleanly when no `eventmap-gen` targets exist).

| Code | Rule | Check |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible field type or `json:",string"` changes on existing `(module, StructName, vN)` fields |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, `omitempty`/`omitzero` changes, field renames) in favor of `v(N+1)/<event>.go` + upcaster |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event` declarations (`-specs`, auto-detecting `.choreo` specs under `-dir`) against Go structs, wire fields, types, and optionality |
