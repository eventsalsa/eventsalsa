---
name: eventsalsa-refactoring
description: Refactor stacked or bloated Go files and misplaced <ctx>/infra subpackages incrementally into cohesive single-concept files and canonical subpackages on touched code.
---

# Incremental Cohesive Refactoring (`eventsalsa-refactoring`)

Maintenance playbook for keeping evolving Go services cleanly decomposed without sprawling diffs. Target dependency rules, canonical `<ctx>/infra/` subpackages, and the one-concept-per-file cohesion law live in `eventsalsa-boundaries`.

## 1. When to Trigger

1. **Boy-scout rule on touched files:** When adding or editing an independent unit (handler, projection, reactor, subscriber, policy, adapter, or gateway) inside a file that already mixes unrelated units, split that file into focused single-concept files in the same change.
2. **Bloat backstop:** When a touched non-generated file grows past a clear cohesion threshold (e.g., ~200 lines or >= 3 unrelated behavioral units), refactor it before finishing.

Leave tiny cohesive files (`errors.go`, wiring-only `register.go`), generated files (governed by `//go:generate`), and untouched legacy files alone so diffs stay reviewable.

## 2. Smells to Watch For

- **Technical-taxonomy catch-alls:** `commands.go`, `queries.go`, `handlers.go`, `projections.go`, bloated `bootstrap/` wiring files, or omnibus `integration_test/` suites mixing unrelated capabilities.
- **Misplaced `<ctx>/infra/` units:** Logic sitting inside `infra/persistence/` (breaking one-way hygiene), broker handlers inside `infra/reactors/` (instead of `subscribers/`), outbound clients outside `infra/gateways/`, or inbound webhooks inside `<ctx>/infra/` (instead of `delivery/`).
- **Comment bloat on touched files:** Trim restated architectural doctrine, negative-space notes about unrelated omitted siblings, and review-history/tutorial prose alongside cohesion splits (preserving concise declaration docs, genuine local invariants, safety warnings, and line-scoped suppression rationales).

## 3. Behavior-Preserving Extraction Recipe

1. Move one behavioral unit per file into its canonical layer/subpackage (matching `eventsalsa-boundaries`), preserving exported identifiers unless relocating across packages requires caller updates.
2. Keep composition/registration files limited to wiring references.
3. Mirror splits in unit tests and keep `integration_test/` flat, business-purpose named, and entrypoint-prefixed (see `eventsalsa-testing`).
4. Prove zero behavior change immediately: `gofmt -l .`, `go vet ./...`, `go test -race -count=1 ./...`, `go-arch-lint check`, and configured integration suites.
