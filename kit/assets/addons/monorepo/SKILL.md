---
name: eventsalsa-monorepo
addon: monorepo
summary: Monolith-first monorepo layout (services/backend/, clients/, contracts/, specs/), blast-radius shared kernels, and trunk-based hotfixes
description: Structure monolith-first monorepos (specs/, services/backend/, contracts/, clients/, infra/, testing/) with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
---

# Monolith-First Monorepo Architecture (`eventsalsa-monorepo`)

Applies when organizing a Go modular monolith alongside client applications, shared API/integration contracts, infrastructure definitions, or thin generic utility services inside one repository.

## 1. Repository Layout

Keep top-level directories cleanly separated by concern:

```text
specs/                              # Single root choreography, domain.md, and optional infra.md bundle
contracts/                          # Shared versioned external schemas (openapi/<ctx>/vN, protos/<ctx>/vN)
services/
  backend/                          # Primary Go modular monolith (bounded contexts under internal/)
  <utility>/                        # Optional thin generic/edge services (avoid splitting domain microservices)
clients/                            # Frontend, mobile, or external consumer applications
infra/                              # Infrastructure as Code, deployment manifests, and local environment compose
testing/                            # Cross-surface harnesses (for example e2e/api/, e2e/clients/, e2e/performance/)
```

- **Backend monolith & boundaries (`services/backend/`):** Follow `eventsalsa-boundaries` inside bounded contexts and keep only `cmd/`, `migrations/`, `integration_test/`, `.go-arch-lint.yml`, and `go.mod` outside `internal/`:

```text
services/backend/internal/
  component/<ctx>/                  # Bounded contexts: domain/, public/, infra/
  delivery/                         # Driving adapters (e.g., http/rest/, cli/, webhooks/gRPC; auth & error mapping)
  bootstrap/                        # Composition root wiring buses, pools, and daemons
  shared/                           # Tiny stdlib-only immutable primitives
```

  Place `.go-arch-lint.yml` alongside `services/backend/go.mod` (mapping `delivery` to `internal/delivery/**` rather than exporting a module-root `http/` package) and run `go-arch-lint check --project-path services/backend` (or from `services/backend/`, using `workdir:` only when a single `go.mod` sits at repo root). Run `eventsalsa check-specs`, `eventsalsa check-events`, and `choreo lint/verify` from root across `specs/` and `services/backend/`.
- **Versioned contracts (`contracts/`):** Place cross-surface schemas under versioned component trees (`contracts/openapi/<component>/v1/`, `contracts/protos/<ctx>/{commands,queries,events}/v1/`), anchoring deterministic code generation (`//go:generate`) and generated Go stubs in the consuming or owning Go service packages (`<ctx>/public/{commands,queries,events}/v1/`, per `eventsalsa-openapi-ogen` and `eventsalsa-proto-buf`). Rely on `.proto` package versioning (`.v1`, `.v2`) without redundant `V1`/`V2` suffixes on message names, keep internal policy-only commands out of `public/commands/`, keep `public/errors.go` compact with coarse sentinels translated in `<ctx>/infra/cqrs` via `command.ErrorClassifierMiddleware`, and restrict `topics.go` (`public/topics.go` or `public/events/vN/topics.go`) strictly to published cross-BC integration contract topics.
- **Cross-surface testing (`testing/`):** Keep `testing/` open-ended for suites spanning multiple deployables (`api/`, `clients/`, `performance/`), using brief suite READMEs to explain prerequisites and harness scope rather than duplicating `services/backend/` unit or package-level integration tests.

## 2. Blast-Radius-Scoped Shared Kernel

Scope shared primitives strictly by blast radius so shared packages never grow into coupled entity dumps:

- **Within the monolith:** Keep tiny stdlib-only immutable primitives shared across bounded contexts inside `services/backend/internal/shared/`. Declare it under `components:` in `.go-arch-lint.yml` and omit it from `deps:` under root `allow.depOnAnyVendor: false` (never declare an empty `mayDependOn: []` entry in `deps:`, which `go-arch-lint` v3 rejects) so the compiler and linter block any project or vendor imports.
- **Across services or contracts:** Lift immutable primitives outward only to the narrowest scope justified by actual callers (`services/` or `contracts/`), keeping cross-context behavior behind versioned `*/public` contracts and Anti-Corruption Layers rather than shared aggregates, domain events, or persistence models.

## 3. Releases, Hotfixes & Containers

- **Manifest releases (`release-please`):** Track deployable components independently via `.release-please-manifest.json` and `release-please-config.json` (`separate-pull-requests: true`) scoped per component path (`services/backend`, `clients/<app>`, optional `services/<utility>`) rather than coupling unrelated changelogs or versions. Keep release configuration CI-provider-agnostic unless paired with a provider-specific add-on such as `eventsalsa-github-ci`.
- **Trunk-based hotfix path:** When production needs an urgent fix while `main` holds unverified work, cut or update maintenance branch `release-v<major>.<minor>` from the deployed production tag, land the `fix:` commit (via pull request if protected), merge the maintenance release PR to tag and publish that patch safely, and cherry-pick the fix back onto `main`.
- **Binaries & containers (`GoReleaser v2` / Docker):** Build static Linux binaries (`CGO_ENABLED=0`) per releasable Go component (invoking `GoReleaser v2` per released component rather than using Pro-only multi-prefix `monorepo:` config). **Ask the user for Docker and container deployment specifics** (registry host, image naming, authentication, signing, and push triggers) before authoring container build or publish pipelines.
