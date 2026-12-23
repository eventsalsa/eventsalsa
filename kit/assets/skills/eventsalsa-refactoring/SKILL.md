---
name: eventsalsa-refactoring
description: Refactor stacked or bloated Go files and misplaced <ctx>/infra/ subpackages into cohesive single-concept files and canonical subpackages on touched code.
---

# Cohesive Refactoring & Package Placement (`eventsalsa-refactoring`)

Living playbook for keeping evolving Go services cleanly decomposed as features accumulate. Complements `eventsalsa-boundaries` (static import rules and canonical layout) by turning structural drift caught during edits or Oracle reviews into small, behavior-preserving refactors.

## 1. When to Trigger (Two-Part Rule)

Apply this playbook whenever modifying existing code:

1. **Boy-scout rule on touched files:** When adding or modifying an independent unit (command handler, query handler, projection, reactor, subscriber, policy, adapter, or gateway) in a file that already holds unrelated ones, split that file into focused single-concept files in the same change.
2. **Bloat / cohesion backstop:** When a touched non-generated file grows past a clear cohesion threshold (e.g., ~200 lines or >= 3 unrelated behavioral units), flag and refactor it before completion.

### What to Leave Alone

- Tiny cohesive files such as `errors.go`, wiring-only `register.go`, and tightly coupled value-object helpers that change together.
- Generated files (`*.pb.go`, `*_gen.go`, `ogenapi/`), which stay governed by their committed `//go:generate` directives rather than hand-splitting.
- Untouched legacy files outside the scope of the current change—refactor incrementally as you touch them to keep diffs reviewable.

## 2. Common Stacking Smells

The examples below illustrate common patterns (e.g., not an exhaustive ban list):

- **Catch-all handler/adapter files:** Mixing multiple commands, queries, projections, or adapters in one file (e.g., `commands.go`, `queries.go`, `handlers.go`, `projections.go`, `adapters.go`, or multi-handler entity groupings like `order_handlers.go` / `invoice_queries.go`).
- **Bloated `bootstrap/` wiring files:** Combining database pools, buses, routers, consumers, and context modules in one file instead of splitting each concern.
- **Omnibus `integration_test/` suites:** Combining unrelated endpoint groups or capabilities in one test file rather than keeping a thin shared `TestMain`/fixture file alongside focused capability or resource suite files.

*Why it matters:* Stacking snowballs across iterations—each new change naturally appends to the file that already holds its neighbors. That obscures bounded responsibilities, amplifies merge conflicts across parallel work, hides unintended coupling, and makes later refactoring riskier.

## 3. Subpackage Placement Smells

Check whether touched code lives in its canonical layer and `<ctx>/infra/` subpackage (see `eventsalsa-boundaries`):

- **Logic inside `infra/persistence/`:** Placing projections, reactors, subscribers, or command/query handlers inside `infra/persistence/` (e.g., `infra/persistence/projections.go` or `infra/persistence/queries.go`) instead of their canonical sibling subpackages (`infra/projections/`, `infra/reactors/`, `infra/subscribers/`, `infra/cqrs/`).
- **Broker handlers or outbox encoders inside `infra/reactors/`:** `infra/reactors/` is strictly for `eventsalsa/consumer` `Reactor`/`TxReactor` implementations (used in event-sourced services). Broker/Watermill `*message.Message` inbound handlers—both cross-BC Inbound ACLs and intra-BC policy handlers—belong in `infra/subscribers/` (one handler per file), and Watermill outbox encoders/publishers belong in `infra/messaging/`. Pure state-based services without `eventsalsa/consumer` omit `infra/reactors/` entirely.
- **Misplaced outbound clients:** Placing outbound third-party HTTP, gRPC, or SDK clients outside `infra/gateways/`.
- **Misplaced inbound webhooks:** Placing inbound external webhooks inside `<ctx>/infra/` instead of driving `delivery/` adapters (where signature verification, auth, and `*/public` error mapping live).

*Why it matters:* `infra/persistence/` serves as a one-way foundation for stores, snapshot adapters, `StateRepository`, `eventmap-gen`, schema/migrations, DB codecs, and crypto helpers. Keeping it free of `cqrs/`, `projections/`, `reactors/`, `subscribers/`, or `messaging/` imports prevents hidden side effects, avoids dependency cycles, and lets outer adapters compose cleanly via `bootstrap/`.

## 4. Safe Refactoring Recipe (Behavior-Preserving)

1. **Move one unit per file inside its canonical subpackage:** Extract each independent behavioral unit into its own focused file (e.g., `<action>_handler.go`, `<query>_query.go`, `<name>_projection.go`, `<name>_reactor.go`, `<name>_subscriber.go`, `<client>_gateway.go`). Keep exported identifiers and signatures stable unless relocating across subpackages requires updating callers.
2. **Keep `register.go` strictly to wiring references:** Leave constructor calls, bus/router registration, and middleware assembly in `register.go`; move query SQL, decoding, and domain translation logic into the owning unit's file.
3. **Update companion tests alongside moved units:** Mirror file splits for unit tests when moving across subpackages, and keep integration suites flat under `integration_test/` organized by API resource or capability.
4. **Prove zero behavior change:** Run the verification suite immediately after moving files:
   - `test -z "$(gofmt -l .)"`
   - `go vet ./...`
   - `go test -race -count=1 ./...`
   - `go-arch-lint check` (when `.go-arch-lint.yml` is configured)
   - Integration tests (e.g., `go test -p 1 -race -count=1 -tags=integration ./...`) when configured
