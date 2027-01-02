---
name: eventsalsa-configure
summary: Re-entrant Day-0 repository setup and Day-2 add-on bootstrapping
description: Configure and bootstrap repository structure, tooling, architecture boundary checks, add-on wiring, and a concise AGENTS.md Project Profile on Day-0 greenfield setup or Day-2 add-on additions before eventsalsa-sdd.
---

# Repository Configuration & Add-On Bootstrapping (`eventsalsa-configure`)

Re-entrant, idempotent Day-0/Day-2 workflow establishing repository structure, tooling pins, and add-on configuration before specification and implementation begin.

## Scope & Source of Truth

- **`eventsalsa-configure` owns** repository layout, pinned tooling, architecture boundary config, add-on starter config, the unmanaged `AGENTS.md` **Project Profile**, and minimal skeleton checks.
- **`eventsalsa-sdd` owns** specifications, implementation, and clean-room Oracle verification.
- **`specs/**/infra.md` records non-default operational and topology choices** (link to it from `AGENTS.md` instead of copying topology choices into `AGENTS.md`).
- **Hook precedence:** Active style hooks take precedence over add-on hooks. Layout add-ons may scope command execution paths for the repository layout.

## 1. Inspect First & Classify

Before asking questions or writing files, inspect the existing repository layout, build/package manifests, architecture lint rules, contract configs, task runners, CI workflows, migrations, entrypoints, `specs/`, `.eventsalsa` (installed style and add-ons), and any existing unmanaged **Project Profile** in `AGENTS.md`.

- **Day-0 (greenfield):** Core skeleton or tooling is missing.
- **Day-2 (delta):** Skeleton exists; a new add-on was added or environment tooling changed.

## 2. Ask Only Unresolved Choices

Never guess missing environment decisions or overwrite existing team choices. Pause and ask only for unresolved items:

- Repository layout and primary package/module path(s).
- Local dev environment and port constraints.
- Edge transport, structured logging, observability opt-in, and operational tooling choices.
- Codegen, migration, and lint tool pins relevant to the active style and enabled add-ons.
- Automation (task runner and CI workflow checks matching the repository's host platform).
- **Project-specific verification gates** (live E2E suites, containerized stacks, tagged suites) that Oracle verification must run alongside baseline gates.

## 3. Scaffold Minimal Skeleton or Day-2 Delta

- **Day-0 skeleton:** Create minimal package directories matching the chosen layout (keep `specs/` omitted or empty—never place placeholders like `specs/README.md` inside `specs/`, which fails `eventsalsa check-specs` in both strict and loose modes), architecture boundary rules, minimal entrypoint stub(s), and requested local dev / task runner / CI files. Ensure local task-runner and linter configurations share the exact same test-tag scope as CI so tagged suites are never silently skipped locally. Defer business logic, domain events, and concrete migrations to `eventsalsa-sdd`.
- **Day-2 delta:** Apply only missing configuration for newly enabled add-ons and leave existing config intact.

## 4. Maintain Unmanaged `AGENTS.md` Project Profile

Record a concise **Project Profile** outside `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` so `eventsalsa upgrade` and `eventsalsa sync` preserve it:

- Layout, module/package path(s), and migration/schema convention.
- Command shortcuts (task runner, codegen, migrations, local dev, boundary lint).
- **Project-specific verification gates** executed by Oracle verification alongside baseline gates.
- Active add-on wiring paths, edge/observability choices, and a link to `specs/infra.md` (and any `specs/<ctx>/infra.md`).

Keep the profile short; spawn a project-local skill only for recurring workflows that cannot fit concisely in `AGENTS.md`.

## 5. Skeleton Verification & Handoff

Run all applicable baseline checks for the active style and enabled add-ons before handing off. On greenfield or major tooling changes, run a quick mini-Oracle check confirming skeleton, boundaries, tool pins, CI, and Project Profile match confirmed choices. Hand off Day-0 repos to `eventsalsa-sdd`.

<!-- HOOK:configure -->
