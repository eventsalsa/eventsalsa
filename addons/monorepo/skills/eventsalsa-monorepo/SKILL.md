---
name: eventsalsa-monorepo
summary: Monolith-first monorepo layout (specs/, services/backend/, clients/, infra/, testing/) and scoped shared kernels
description: Structure monolith-first monorepos with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
---

# Monolith-First Monorepo Architecture (`monorepo`)

Repository-layout interpretation for pairing a Go modular monolith with client apps, infrastructure manifests, and cross-surface testing suites in one repository.

## 1. Repository Layout

```text
specs/                              # Single root choreography, domain.md, optional infra.md, and add-on specs/_*/ namespaces
services/
  backend/                          # Primary Go modular monolith (cmd/, contracts/, internal/component/<ctx>/{domain,public,infra}, migrations/, integration_test/)
  <utility>/                        # Optional thin generic/edge services (avoid splitting domain microservices)
clients/                            # Frontend, mobile, or external consumer apps
infra/                              # Infrastructure as Code, deployment manifests, local compose
testing/                            # Cross-surface suites (e.g., e2e/api/, e2e/clients/, e2e/performance/)
```

- **Backend monolith (`services/backend/`):** Follow `eventsalsa-boundaries`, keeping only `cmd/`, `contracts/`, `migrations/`, `integration_test/`, `.go-arch-lint.yml`, and `go.mod` outside `internal/` (`internal/component/<ctx>/`, `internal/delivery/`, `internal/bootstrap/`, `internal/shared/`). Run `go-arch-lint check --project-path services/backend`, and run `eventsalsa check-specs`, `eventsalsa check-events`, and `choreo` gates from repo root.
- **Contracts (`services/backend/contracts/`):** Keep service wire schemas (such as Protobuf definitions under `services/backend/contracts/protos/<ctx>/...` per `eventsalsa-proto-buf`) at the backend service root so paths stay identical to single-service repositories; lift a shared schema out only when multiple independent deployables genuinely share it. Declarative cross-surface API specs (such as OpenAPI under `specs/_openapi/` via `openapi-ogen`) live in root `specs/`. Anchor `//go:generate` and generated stubs in the owning Go module packages.
- **Cross-surface tests (`testing/`):** Keep cross-deployable suites separate from package-level unit and integration tests under `services/backend/`.

## 2. Blast-Radius Shared Kernel

Scope shared primitives strictly to the narrowest blast radius:

- Inside the monolith: keep tiny stdlib-only immutable primitives in `services/backend/internal/shared/` (omitted from `deps:` in `.go-arch-lint.yml` so zero project or vendor imports are allowed).
- Across services: lift immutable primitives only when justified by actual callers; keep cross-context behavior behind versioned `*/public` contracts and ACLs rather than shared aggregates, events, or persistence models.

## 3. Releases, Hotfixes & Containers

- **Independent manifest releases:** Track deployable components separately in release manifests (`services/backend`, `clients/<app>`, optional utilities) rather than coupling unrelated changelogs or versions.
- **Trunk-based hotfixes:** Branch urgent fixes from the deployed production tag (`release-v<major>.<minor>`), release the patch from there, and cherry-pick back onto `main`.
- **Containers:** Build static binaries per releasable Go component. Ask the user for container registry, image naming, auth, signing, and push triggers before authoring publish pipelines.
