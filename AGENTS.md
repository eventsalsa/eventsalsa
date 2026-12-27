# Agent Guidelines for eventsalsa

This document defines the architecture, conventions, cross-module development workflow, and verification requirements for contributors and AI agents working in the `eventsalsa` monorepo (`github.com/eventsalsa/eventsalsa`, Go vanity domain `eventsalsa.dev`).

---

## 1. Repository Layout & Modules

| Path | Go Module / Role | Release Please Component |
| :--- | :--- | :--- |
| `store/` | `eventsalsa.dev/store` — PostgreSQL event store, migrations, `eventmap-gen` | `store` |
| `store/examples/` | `eventsalsa.dev/store/examples` — Internal runnable examples (non-published) | *(excluded)* |
| `snapshot/` | `eventsalsa.dev/snapshot` — Generic stream snapshotting, codecs, upcasters | `snapshot` |
| `snapshot/examples/` | `eventsalsa.dev/snapshot/examples` — Internal runnable examples (non-published) | *(excluded)* |
| `consumer/` | `eventsalsa.dev/consumer` — Distributed async consumer daemon & MVCC visibility-horizon checkpointing | `consumer` |
| `consumer/examples/` | `eventsalsa.dev/consumer/examples` — Internal runnable examples (non-published) | *(excluded)* |
| `encryption/` | `eventsalsa.dev/encryption` — KMS-native envelope encryption, AAD binding, keystore | `encryption` |
| `encryption/kek/awskms/` | `eventsalsa.dev/encryption/kek/awskms` — AWS KMS KEK `Wrapper` / `Rewrapper` | `encryption/kek/awskms` |
| `encryption/kek/gcpkms/` | `eventsalsa.dev/encryption/kek/gcpkms` — Google Cloud KMS KEK `Wrapper` | `encryption/kek/gcpkms` |
| `encryption/examples/` | `eventsalsa.dev/encryption/examples` — Internal runnable examples (non-published) | *(excluded)* |
| `cqrs/` | `eventsalsa.dev/cqrs` — Transport-free `cqrs/command` (`Bus.Dispatch`), `cqrs/query` (`Execute`), `ObservabilityMiddleware`, and retry | `cqrs` |
| `cqrs/persistence/` | `eventsalsa.dev/cqrs/persistence` — DB-agnostic `Decider`, `StateRepository`, `EventRepository`, `Adapter`, and generic `NewCommandHandler` | *(after `cqrs` v0.0.1)* |
| `cqrs/persistence/postgres/` | `eventsalsa.dev/cqrs/persistence/postgres` — PostgreSQL `pgx/v5` tx scoping, `eventsalsa/store` `EventRepository`, inline projections, and causal event helpers | *(after `cqrs/persistence`)* |
| `cqrs/examples/` | `eventsalsa.dev/cqrs/examples` — Internal runnable examples (non-published) | *(excluded)* |
| `spectest/` | `eventsalsa.dev/spectest` — Zero-dependency `Given / When / Then` BDD test harness for pure `initial`, `evolve`, and `decide` functions | `spectest` |
| `choreo/` | `eventsalsa.dev/choreo` — Pure-stdlib Event Storming trace recorder, canonicalizer, `.choreo` spec/lint/LSP, `diff`, interactive `viewer`, and `cmd/choreo` CLI | `choreo` |
| `choreo/trace/` | `eventsalsa.dev/choreo/trace` — Non-intrusive test decorators for `cqrs`, `store`, `cqrs/persistence/postgres`, and `consumer` | *(after `choreo` v0.0.1)* |
| `choreo/examples/` | `eventsalsa.dev/choreo/examples` — Internal runnable Ordering <-> Payments choreography example (non-published) | *(excluded)* |
| `kit/` | `eventsalsa.dev/kit` — Pure-stdlib architecture rules, agent workflow skills installer (`eventsalsa init`/`sync`/`list`) and event schema/parity verifier (`eventsalsa check-events`) | `kit` |
| `docs/` | Astro + Starlight site deployed to `https://eventsalsa.dev` via Cloudflare Workers (`?go-get=1` handler in `docs/worker/index.ts`) | *(excluded)* |

Module-specific guidelines and historical plans remain inside `<component>/AGENTS.md` and `<component>/.agents/`.

---

## 2. Cross-Module Development (`go.work`) & Topological Release Order

1. **No `replace` directives in published modules**: Published library `go.mod` files (`store`, `snapshot`, `consumer`, `encryption`, `encryption/kek/awskms`, `encryption/kek/gcpkms`, `cqrs`, `cqrs/persistence`, `cqrs/persistence/postgres`, `spectest`, `choreo`, `choreo/trace`, `kit`) must **never** carry relative `replace` directives. Only `store/examples/go.mod`, `snapshot/examples/go.mod`, `consumer/examples/go.mod`, `encryption/examples/go.mod`, `cqrs/examples/go.mod`, and `choreo/examples/go.mod` use local `replace` directives (`=> ../`).
2. **Local & PR development via root `go.work`**: The committed root `go.work` links all monorepo Go modules so edits in upstream modules are immediately exercised by downstream dependents and examples without temporary `replace` edits, while keeping published modules standalone.
3. **Topological Release Please workflow**:
   - When a change spans a dependency (`store` or `encryption`) and a downstream module (`consumer`, `snapshot`, `encryption/kek/awskms`, `encryption/kek/gcpkms`), **merge the leaf module's Release Please PR first** so GitHub creates its `<module>/vX.Y.Z` tag.
   - Then run `GOWORK=off go get <dep>@vX.Y.Z && GOWORK=off go mod tidy` inside the downstream module(s), push the dependency bump commit to `main`, and merge the downstream Release Please PR(s).
   - Release Please PRs run an automated `GOWORK=off` standalone check in CI so a dependent module cannot be released against a stale `go.mod` requirement.

---

## 3. Git Workflow & Commit Conventions

1. **Branching**: Do not work directly on `main` for normal feature/fix tasks; open a conventional branch (`feat/...`, `fix/...`, `chore/...`, `refactor/...`, `docs/...`, `test/...`).
2. **Conventional Commits**: Format subject lines as `<type>(<scope>): <summary>` or `<type>: <summary>`. Scope with the component name (`store`, `snapshot`, `consumer`, `encryption`, `cqrs`, `docs`, `repo`) so Release Please scopes changelogs cleanly. Use `feat(kit):` or `fix(kit):` (not `refactor(kit):`) when changing shipped embedded assets such as `kit/assets/**` so Release Please cuts a new `kit` release binary.
3. **Multiline Commit Bodies**: Every commit must include a descriptive body after a blank line. Never embed literal `\n` characters inside a single `-m` string; pass multiple `-m` flags (`git commit -m "subject" -m "body paragraph"`).

---

## 4. Verification Gates

Before finishing any code change, run the full monorepo validation suite (or the affected component check plus downstream dependents):

```bash
# Full monorepo validation (fmt-check, vet, golangci-lint, -race unit tests,
# integration tests, gosec, govulncheck, docs build)
make check

# Targeted module check
make check-store
make check-snapshot
make check-consumer
make check-encryption
make check-cqrs
make check-spectest
make check-choreo
make check-kit
```

Always check formatting (`gofmt -w -s .`; `make fmt` intentionally omits `goimports` because Go 1.27 generic methods such as `spectest.Spec.When[C any]` in `spectest/` are not supported by `goimports`), `golangci-lint` against the root `.golangci.yml`, race-enabled unit tests (`-race`), integration tests (`testcontainers-go` for PostgreSQL-backed modules; in-process suite for `cqrs`), `gosec`, and `govulncheck`. For `docs/` changes, verify `make docs-build` (`(cd docs && ./node_modules/.bin/tsc -p tsconfig.worker.json)` and `npm --prefix docs run build`).

**Test Matrix Gate (Completion Precondition)**: Every code, schema, skill, or specification change touching behavioral, parser, compiler, verifier, persistence, or guardrail logic must pass a Test Matrix precondition before a PR is opened or updated:
- **Define required coverage up front**: Enumerate the required cases across happy paths, failure/rejection paths, edge/boundary cases, regression checks, and unwrapped-vs-wrapped parity or concurrency where applicable.
- **Check the suite against the matrix as a blocking gate**: Audit the implementation and tests against every enumerated row so each case maps to a concrete automated test (`<package>.<TestFunction>` or subtest). Any uncovered or weakly asserted row is a blocking gap that must be closed with a test before proceeding.
- **Attach verified evidence**: Include the passing `## Test Matrix` table (`| Case | Type | Verification | Result |`) in the walkthrough and PR description as evidence that every precondition row passed rather than relying on command summaries alone.

---

## 5. Writing & Authoring Conventions

- **Describe final state only**: In code, comments, docs, skills, specs, and tests, describe only what the system *is* and *does* now. Never mention rejected ideas, brainstormed alternatives, "no longer X", "does not do Y (from earlier discussion)", or historical migration chatter unless it is an active runtime invariant a reader could actually violate.
- **Keep technical prose free of AI-writing tells**: Avoid cute openers (*"Imagine..."*), negative parallelisms (*"not just X, it's Y"*), AI clichés (*leveraged*, *drastically*, *seamlessly*, *first-class citizen*, *under the hood*, *it is worth*), em-dash chains/overuse, and meta-chatter while preserving exact identifiers, code blocks, numerical precision, and scannable tables/headings. Follow `docs/.agents/rules/editorial.instructions.md` and `docs/.agents/skills/editorial-prose-audit/SKILL.md`, and run `npm --prefix docs run lint:prose` (enforced by `make docs-build` and CI).

---

## 6. Pre-1.0.0 Breaking-Change Policy

Every module on a `0.x` or `0.0.x` release series welcomes clean, direct breaking changes until it reaches `1.0.0`:

- **No compatibility scaffolding**: Do not introduce or keep backwards-compatibility shims, deprecated aliases, thin legacy wrappers, legacy fallbacks, or defensive compatibility paths for pre-`1.0.0` APIs, schemas, CLI flags, or configuration formats.
- **Direct updates**: When changing a contract, delete the superseded surface and update all callers, tests, examples, and documentation directly to the new contract in the same change (or follow the topological release order in §2 across published module boundaries).
- **Upgrade notes (`UPGRADING.md`)**: For `0.x` components (`0.1+`, not `0.0.x`), document breaking changes and migration steps in `<component>/UPGRADING.md`. Components on `0.0.x` do not maintain `UPGRADING.md`.

---

## 7. Determinism & Strictness (No Deceptive Fallbacks)

1. **Fail loudly on invariant violations**: Surface errors, `nil` or missing required inputs, ambiguous bindings, conflicting declarations, and contract mismatches immediately at the boundary where they occur instead of masking them.
2. **No deceptive defensive fallbacks**: Do not introduce silent repair, implicit coercion, default synthesis, ambient-state rescue, last-write-wins overwrites, zero-match fallbacks, or silent no-ops on live misuse. Enforce invariants explicitly and fail when they are violated.
3. **Strict test-wrapper parity**: Test decorators and tracing wrappers must observe and record production behavior without repairing missing production wiring, altering return values or errors, or synthesizing spans or outcomes that bypass real production adapters.
