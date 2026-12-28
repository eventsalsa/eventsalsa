# Eventsalsa Architectural Rules

Core architectural guardrails for `eventsalsa` Go services.

## 1. Tactical Definition vs. Implementation Interpretation

- **Tactical definition (`specs/`):** Define what the system is and does in `.choreo` specifications and living `domain.md` rules using bounded contexts, aggregates, commands, events, policies, projections, published contracts, actors, external systems, scenarios, and field sensitivity (`@encrypt`)—decoupled from persistence, transport, and messaging mechanics.
- **Implementation interpretation:** Baseline skills, enabled add-ons, and optional `specs/**/infra.md` overrides define how each tactical element maps to Go packages, storage, messaging, encryption, and delivery edges.

## 2. Universal Architectural Invariants

- **Bounded-context autonomy:** A bounded context's domain core depends solely on itself, the Go standard library (plus `eventsalsa.dev/spectest` in tests), and an optional minimal Shared Kernel of immutable value primitives. Outer adapters depend inward on their own domain/public packages and peer `*/public` contracts via Anti-Corruption Layers (ACLs)—never on another context's domain or infrastructure. Delivery entrypoints depend solely on `*/public` contracts and wired buses (never `<ctx>/domain` or `<ctx>/infra`). Isolate third-party clients in outer adapters with transports injected from the composition root (`bootstrap`), which wires components without owning business rules or transport routes.
- **Single-aggregate atomicity & write/read separation:** Dispatch at most one command intent per request; each command mutates at most one aggregate per database transaction (alongside optional same-transaction inline projections). Serve presentation and reporting reads through `query.Bus`, never through write paths, and never base write invariants on `query.Bus` or async read models (use single-aggregate state, async policies/compensations, or same-transaction DB constraints/reservation/lookup tables for genuine set invariants). Coordinate multi-aggregate work asynchronously through committed events triggering pure domain policies that dispatch independent follow-up commands.
- **Explicit transactions & bus contracts:** Pass transactions explicitly; never hide them in `context.Context`. Express business refusals as exported domain sentinel errors distinct from infrastructure faults. Command pipelines enforce observability, block nested commands, classify refusals centrally, and retry transient infrastructure faults only (never business refusals); query pipelines block execution inside active command scopes. Match exact concrete types across buses.
- **Determinism & strictness (no deceptive fallbacks):** Fail loudly on invariant violations, missing required inputs, ambiguous bindings, conflicting declarations, and contract mismatches at the boundary where they occur. Never introduce silent repair, implicit coercion, default synthesis, ambient-state rescue, last-write-wins overwrites, zero-match fallbacks, or silent no-ops on live misuse. Test decorators and tracing wrappers must observe production behavior strictly without repairing missing production wiring, altering return values or errors, or synthesizing spans or outcomes that bypass real production adapters.
- **Trust boundaries at external edges:** Authenticate and authorize callers (and verify external ingress credentials/signatures) before command dispatch. Keep internal errors explicit for domain logic and observability, map untrusted edge failures to uniform non-disclosing external responses, and decouple transport acknowledgements from domain outcomes.
- **Immutable versioned schemas & contracts:** Version public contracts and persisted domain events side-by-side (`v1`, `v2`, ...) rather than mutating released schemas in place. Own database schemas in versioned SQL migrations rather than runtime auto-DDL.
- **Test-only behavioral tracing:** Keep choreography tracing (`eventsalsa.dev/choreo`) strictly in test packages (`*_test.go`), wrapping real production adapters.
- **Concise, signal-only comments:** Keep doc and inline comments across code, contracts, migrations, and tests focused on what a declaration is plus non-obvious *local* invariants, caller obligations, safety traps, or line-scoped suppression rationales. Do not restate kit-wide architectural rules, document unrelated omitted sibling symbols (put structural omissions and rationale in `specs/`), or write review-history/tutorial prose (put change narratives in commits/PRs).

## 3. Baseline Verification Gates

1. `gofmt -l .` is empty, `go vet ./...` passes, and `go test -race -count=1 ./...` passes.
2. `go-arch-lint check` passes when `.go-arch-lint.yml` is configured, along with any configured local lint and security checks.
3. `eventsalsa check-specs -dir .` passes when `specs/` exists, and `eventsalsa check-events -dir . [-against main]` passes when domain events exist.
4. When `specs/` contains `.choreo` specs: `choreo lint -strict`, live trace capture (`CHOREO_TRACE_OUT`) from wrapped real production adapters, `choreo verify`, and `choreo diff -base ./specs -head <trace>` pass with `+0 / -0 / ~0`.
5. Deterministic Go codegen is anchored in committed, idempotent `//go:generate` directives using module-pinned tools (`go generate ./...` stays clean); one-off migration scaffolds run manually.
6. For spec-driven work (greenfield builds, spec changes, and retirements), follow `eventsalsa-sdd` end-to-end and never declare work complete until every stage and verification gate it requires has passed.
