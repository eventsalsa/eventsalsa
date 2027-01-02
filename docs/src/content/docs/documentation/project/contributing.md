---
title: Contributing
description: How to contribute Go modules, signed architecture styles, optional add-ons, and documentation to eventsalsa.
---

`eventsalsa` is developed as a consolidated monorepo at [github.com/eventsalsa/eventsalsa](https://github.com/eventsalsa/eventsalsa). Start by opening an issue to align on scope before submitting large changes, and keep pull requests focused on one logical change.

## Commit conventions and releases

Commits follow the Conventional Commits format (`feat(scope): ...`, `fix(scope): ...`, `docs(scope): ...`). Use `feat` or `fix` whenever you change released Go modules, `styles/**`, or `addons/**` so `release-please` bumps the affected package versions automatically. Every style and add-on versions independently under `styles/<name>/vX.Y.Z` and `addons/<name>/vX.Y.Z`, and GitHub Actions signs released tarballs with Ed25519 in a branch-restricted `release` environment.

## Contributing a style

A **style** defines a coherent, opinionated architectural baseline for a repository (for example, `timba` targets Go modular monoliths built with DDD, CQRS, and Event Sourcing). Propose a new style when a distinct architecture profile warrants its own rules and baseline skill set.

### Directory layout

Create a new directory under `styles/<name>/` (lowercase kebab-case):

```text
styles/<name>/
├── bundle.json
├── version.txt
├── rules/
│   └── eventsalsa.md
├── workflow/            # optional stage hooks compiled into CLI-managed skills
│   ├── configure.md
│   ├── gate1.md
│   ├── gate2.md
│   ├── gate3-probe.md
│   └── gate3-audit.md
└── skills/
    └── <skill-name>/
        ├── SKILL.md
        └── references/
            └── <topic>.md
```

- `bundle.json`: strict JSON metadata with `schema_version: 1`, `kind: "style"`, `name` matching the directory name, and a concise `description`.
- `version.txt`: initial bare semver (`0.0.1`, no leading `v`).
- `rules/eventsalsa.md`: required non-empty rule document fenced into target repositories' `AGENTS.md`.
- `workflow/*.md` (optional): flat, non-empty UTF-8 Markdown stage hooks strictly allowlisted to `configure.md`, `gate1.md`, `gate2.md`, `gate3-probe.md`, and `gate3-audit.md`. The `eventsalsa` CLI compiles them into the canonical `eventsalsa-configure`, `eventsalsa-sdd`, and `eventsalsa-oracle` skills (active style hooks take precedence over add-on hooks).
- `skills/<skill-name>/SKILL.md`: YAML frontmatter with `name` matching the directory name and a quoted `description` (quote values containing colons). The names `eventsalsa-configure`, `eventsalsa-sdd`, and `eventsalsa-oracle` are reserved for CLI-managed canonical workflow skills. Keep `SKILL.md` conceptual and place concrete examples in `references/*.md`. Every file in `references/` must be linked from `SKILL.md`, and every relative link must resolve.

### Registering and testing a style locally

1. Register `styles/<name>` in `release-please-config.json` with `"release-type": "simple"`, `"initial-version": "0.0.1"`, and `"versioning": "always-bump-patch"`.
2. Run the bundle validator from `kit/`:

   ```bash
   cd kit
   go run ./cmd/eventsalsa-bundle validate -styles ../styles -addons ../addons
   ```

3. Test installation against a throwaway repository using local path mode (unsigned, skips network):

   ```bash
   eventsalsa init -dir /tmp/test-repo -style ./styles/<name> -targets claude
   ```

## Contributing an add-on

An **add-on** delivers one focused, optional workflow or stack capability that works cleanly alongside any style. Keep add-ons narrow and avoid duplicating rules or baseline skills owned by a style.

### Directory layout

Create a new directory under `addons/<name>/` (lowercase kebab-case):

```text
addons/<name>/
├── bundle.json
├── version.txt
├── workflow/            # optional stage hooks (same allowlist as styles)
│   └── <stage>.md
└── skills/
    └── eventsalsa-<name>/
        ├── SKILL.md
        └── references/
            └── <topic>.md
```

- `bundle.json`: strict JSON metadata with `schema_version: 1`, `kind: "addon"`, `name` matching the directory name, and a concise `description`.
- `version.txt`: initial bare semver (`0.0.1`, no leading `v`).
- `workflow/*.md` (optional): flat, non-empty UTF-8 Markdown stage hooks from the allowlist (`configure.md`, `gate1.md`, `gate2.md`, `gate3-probe.md`, `gate3-audit.md`) compiled beneath the active style's hooks in alphabetical add-on order.
- `skills/`: at least one skill directory with valid YAML frontmatter and linked `references/*.md` files. Reserved canonical workflow names (`eventsalsa-configure`, `eventsalsa-sdd`, `eventsalsa-oracle`) are rejected. Add-ons normally omit `rules/`.

### Registering and testing an add-on locally

1. Register `addons/<name>` in `release-please-config.json` with `"release-type": "simple"`, `"initial-version": "0.0.1"`, and `"versioning": "always-bump-patch"`.
2. Validate all bundles from `kit/` and test installing the add-on locally on top of an initialized style:

   ```bash
   cd kit
   go run ./cmd/eventsalsa-bundle validate -styles ../styles -addons ../addons
   eventsalsa add -dir /tmp/test-repo ./addons/<name>
   ```

## Local verification gates

Run the checks relevant to the directories you change before opening a pull request:

- **Bundles (`styles/`, `addons/`):** `go run ./cmd/eventsalsa-bundle validate -styles ../styles -addons ../addons` (from `kit/`).
- **Go modules:** `gofmt -l .`, `go vet ./...`, `go test -race -count=1 ./...`, `golangci-lint run --config=../.golangci.yml ./...`, and `gosec ./...`.
- **Docs (`docs/`):** `./node_modules/.bin/astro sync`, `./node_modules/.bin/tsc --noEmit`, `./node_modules/.bin/tsc -p tsconfig.worker.json`, `npm test`, `npm run lint:prose`, and `npm run build`.
