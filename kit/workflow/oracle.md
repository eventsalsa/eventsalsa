---
name: eventsalsa-oracle
summary: Clean-room two-session verification (blind probes, symbolic gates, Spec Closure, semantic audit)
description: Run independent two-session clean-room verification (symbolic gates, Spec Closure traceability, blind acceptance probes, semantic fidelity, and whole-system infra.md drift audits) isolated from builders.
---

# Clean-Room Oracle Verification (`eventsalsa-oracle`)

Independent verification stage treating `.choreo` specs, living `domain.md` rules, optional `infra.md` overrides, and any frozen Gate 1 external API contracts as the behavioral and operational source of truth.

## Execution Model

- **Two fresh isolated read-only sessions per round:**
  - **Session A (Blind Acceptance Probes):** Restricted strictly to `AGENTS.md` (including its **Project Profile**), `.agents/`, `specs/`, frozen external API contracts, public contracts, delivery entrypoints, and runtime/test wiring—never read internal domain or infrastructure implementation packages.
  - **Session B (Symbolic Gates, Spec Closure & Semantic Fidelity):** Full repository visibility. Read each referenced owner skill when verifying delegated rules rather than checking from memory.
- **Precedence rule:** Active style hooks take precedence over add-on hooks. Layout add-ons may scope command execution paths for the repository layout. Run every project-specific verification gate declared in the unmanaged `AGENTS.md` **Project Profile**.
- Run sequentially or with isolated ephemeral service names and ports so probes never collide. Both sessions must return **`PASS`**; never reuse an Oracle session across fix rounds.
- **Read-only workspace hygiene:** Never edit repository source files during an Oracle pass. Check codegen drift strictly on an isolated temporary copy, and tear down any ephemeral services started during probing.

## Session A — Blind Acceptance Probes

Against a clean cold-start runtime stack exercising Project Profile live/E2E gates and wired public/broker entrypoints, verify behavioral contracts—not just happy paths:

- Happy flows, boundary payloads, invalid/missing auth and role separation, optimistic concurrency conflicts under parallel requests, and duplicate delivery idempotency.
- Outward error opacity across untrusted edges (bad credentials/signatures, unknown resources, malformed inputs, infrastructure faults return uniform, non-disclosing responses).
- **Verification scope (never skip Session A):**
  - *Greenfield (Round 1):* Exercise full-scope blind probes across every public and broker boundary.
  - *Evolution (Day-2) & Round 2+ re-verification (prior Session A `PASS`):* Always run the full cold-start E2E suite against the current build for baseline regression coverage, then concentrate fresh ad-hoc blind probes on added or modified surfaces, backward-compatibility/upcast boundaries, new or modified confidentiality and DLQ paths, and representative baseline probes whenever shared edge plumbing (auth, error mapping, broker envelopes, KMS) changed—do not re-author a full greenfield probe script over untouched baseline endpoints.
  - *Round 2+ after prior Session A `FAIL`:* Run the full cold-start E2E suite plus adversarial probes covering every failed behavioral area and its blast-radius neighbors.
  - *Anti-bias check:* Independently inspect `specs/`, frozen external API contracts, `public/`, and `delivery/` (staying strictly outside internal domain and infrastructure packages) and expand probes automatically whenever broader public or delivery changes appear than described in the handoff.

Report any defect exposed across public or broker boundaries as **`FAIL`** even if developer tests pass.

<!-- HOOK:gate3-probe -->

## Session B — Symbolic Gates, Spec Closure & Clean-Room Semantic Fidelity

Confirm zero failures across every applicable symbolic gate, every `AGENTS.md` **Project Profile** verification gate, Spec Closure traceability (`domain.md`, `.choreo`, scenarios, journeys, and `infra.md`), and semantic fidelity against the active style and enabled add-ons.

- **Verification scope (never skip Session B):** Always run 100% of deterministic symbolic gates and **Project Profile** checks across the repository and verify whole-system `infra.md` coherence on every round. On Day-2 evolutions or Round 2+ re-verification, derive the manual code-audit surface independently from `git diff` and `choreo diff` (focusing deep code reading on the touched Spec Closure, fix delta, and prior defects rather than re-reading unrelated untouched baseline contexts line by line).

<!-- HOOK:gate3-audit -->

## Verdict Output

Emit a strict **`PASS`** or **`FAIL`** verdict listing exact file paths, scenario names, or `domain.md` / `infra.md` rules for every gap.
