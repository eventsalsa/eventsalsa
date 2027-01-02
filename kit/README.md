# eventsalsa/kit

`eventsalsa.dev/kit` installs cryptographically verified eventsalsa styles (such as `timba`) and independently versioned add-ons into `AGENTS.md` and `.agents/skills/`, pins them in `.eventsalsa` with SHA-256 digests, and provides a `specs/` bundle linter (`eventsalsa check-specs`) alongside a domain event compatibility & `.choreo` spec parity linter (`eventsalsa check-events`).

## Installation

### Prebuilt Release Binaries

Download prebuilt static binaries and Debian packages from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `kit/v*` tags:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.tar.gz`, `eventsalsa_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.deb`, `eventsalsa_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `eventsalsa_<version>_darwin_arm64.tar.gz`, `eventsalsa_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `eventsalsa_<version>_windows_amd64.zip`, `eventsalsa_<version>_windows_arm64.zip` |

Verify the archive against the release `checksums.txt`, extract the binary (`eventsalsa` or `eventsalsa.exe`), ensure it is executable on Linux/macOS, and move it onto your `PATH`:

```bash
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"kit/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"kit\/v([^"]+)".*/\1/')"
ARCHIVE="eventsalsa_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" eventsalsa
chmod +x eventsalsa
sudo install -m 0755 eventsalsa /usr/local/bin/eventsalsa
eventsalsa --version
```

### Install from Source

Requires Go `1.27.4+` (zero third-party dependencies):

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
```

## Quick Start

```bash
# Install the timba style (rules + 16 baseline skills + 3 CLI-managed workflow skills) with Claude Code symlinks
eventsalsa init -style timba -targets claude

# Include optional add-ons during init (or pin exact versions)
eventsalsa init -style timba -addons storming,openapi-ogen
eventsalsa init -style timba@0.0.1 -addons guided-review@0.0.1

# Local development mode (unsigned, skips network)
eventsalsa init -style ./styles/timba -addons ./addons/fx

# Add, remove, sync, and upgrade add-ons independently
eventsalsa add guided-review
eventsalsa remove guided-review
eventsalsa sync                     # Re-render managed files strictly from .eventsalsa (fail-closed SHA-256 check)
eventsalsa sync -dry-run            # Preview sync actions without modifying disk
eventsalsa upgrade
eventsalsa upgrade -style timba@1   # Switch style or jump major version

# Query the live style and add-on catalogs
eventsalsa list
eventsalsa list -json

# Enforce specs/ bundle structure and Markdown hygiene (strict default, or loose for prototypes)
eventsalsa check-specs -dir .
eventsalsa check-specs -dir . -level loose

# Enforce domain event compatibility, .choreo spec parity, and encryption codec parity (EVENT001-EVENT006)
eventsalsa check-events -dir .
eventsalsa check-events -dir . -against main
eventsalsa check-events -dir . -against main -discovery eventmap-gen
```

## Security & `.eventsalsa` Lockfile

- Every official style and add-on release publishes `manifest.json`, detached Ed25519 `manifest.json.sig`, and `<name>-<version>.tar.gz` on GitHub Releases.
- `eventsalsa` enforces HTTPS (TLS 1.2+), a hardcoded host allowlist (`eventsalsa.dev`, `github.com`, `release-assets.githubusercontent.com`, `objects.githubusercontent.com`), bounded downloads, and an embedded Ed25519 trust root (`2026-01`).
- Downloaded bundles are atomically cached in `<UserCacheDir>/eventsalsa/<styles|addons>/<name>/<version>/` and re-verified on every cache hit (fail-closed on tampering or corruption).
- Exact pins (`name@0.0.1`) bypass `eventsalsa.dev` completely and download directly from GitHub Releases.
- `.eventsalsa` (`schema_version: 1`) records exact versions, SHA-256 digests, and targets so teams and CI reproduce identical agent instructions.

## Enforced Event Schema Rules (`eventsalsa check-events`)

`eventsalsa check-events` recursively resolves and compares same-package, cross-package intra-module, `go.work` workspace, and `replace`-mapped Value Object structs, generic types, embedded structs, containers, scalar type aliases/definitions, and custom `encoding/json` / `encoding.TextMarshaler` methods without running `go list` or accessing the network.

To suppress a wire-compatible custom marshaler addition or removal, add `//eventcheck:ignore=custom-marshaler` on the marshaler method or type declaration (with optional trailing rationale).

| Code | Rule | Check |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` or referenced Value Object |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible field type, `json:",string"`, or custom `MarshalJSON`/`MarshalText` changes on existing `(module, StructName, vN)` fields or referenced Value Objects |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs or referenced Value Objects (including custom `UnmarshalJSON`/`UnmarshalText` transitions) in favor of `v(N+1)/<event>.go` + upcaster |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event` declarations against Go structs, wire fields, types (including cross-package scalar aliases), and optionality |
| `EVENT006` | `encryption-codec-parity` | Verifies `@encrypt(erasable \| rotatable [, by: <field>])` fields match `eventmap-gen -custom` directives and generated `CustomCodecs` fields |

## Enforced `specs/` Bundle Rules (`eventsalsa check-specs`)

Top-level underscore-prefixed directories (`specs/_*/`, excluding bare `specs/_/`) are skipped as non-BC pass-through namespaces for add-on or auxiliary specs, while relative links from `specs/<ctx>/domain.md` into those directories remain validated against missing targets and escaping symlinks.

| Code | Rule | Check |
| :--- | :--- | :--- |
| `SPEC001` | `disallowed-spec-path` | Rejects Markdown files outside the `specs/` allowlist (both levels) and `.choreo` files outside the canonical tree (`strict`) |
| `SPEC002` | `open-decisions-present` | Rejects any committed `Open Decisions` heading in `specs/**/*.md` before build handoff (`strict`) |
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `journeys/*.md` without matching `.choreo` (`strict`) |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`) |
| `SPEC006` | `non-living-spec-heading` | Rejects non-living-spec headings in `specs/**/*.md` (`strict`) |
