---
name: editorial-prose-audit
description: Use this when drafting, reviewing, or tightening prose in eventsalsa documentation or site pages to eliminate AI-writing tells while protecting technical precision.
---

# Editorial Prose Audit

Post-draft editorial workflow for `docs/src/pages/` and `docs/src/content/docs/`. Grounded in Wikipedia's *Signs of AI writing*, `stop-slop`, and `anti-slop-writing`, adapted for Go and PostgreSQL documentation.

## Procedure

1. **Run the deterministic checker** from the repo root (or `docs/`):
   ```bash
   npm --prefix docs run lint:prose
   ```
   Fix all blocking **errors** first, then review advisory **warnings** line by line.

2. **Check the Protect List before editing:**
   - Never alter exact Go, SQL, CLI, `.choreo`, or config identifiers, code blocks, error sentinels, numerical bounds, or table schemas.
   - Preserve Starlight aside directives (`:::note`, `:::tip`, `:::caution`, `:::danger`), internal links, and intentional list-item `Label — description` separators.

3. **Apply the Strip List across prose paragraphs, headings, and card copy:**
   - **Openers:** Replace *"Imagine building..."* with a direct statement of the scenario or contract.
   - **Negative parallelisms:** Replace *"Review behavior, not just line diffs"* with *"Review behavior alongside line diffs"* or state the capability directly.
   - **Buzzwords & inflation:** Replace *"is leveraged in"*, *"drastically reducing"*, *"first-class citizen"*, *"under the hood"*, *"seamlessly"*, and *"the domain is king"* with concrete verbs and measurable behavior.
   - **Em-dash cadence:** Replace em-dashes used as generic glue with periods, commas, colons, or parentheses. Eliminate any sentence containing two or more em-dashes.
   - **Trailing participial clauses:** Turn `"...at head, ensuring that..."` into `"...at head so that..."` or two clear sentences.
   - **Final-state wording:** Rewrite *"no longer does X"* / *"previously did Y"* into what the code does today, unless explaining an active runtime invariant.

4. **Check sentence rhythm and clarity:**
   - Prefer short, active sentences with concrete actors (`Store.Append`, `Repository.Load`, `Daemon.Start`).
   - Do not flatten scannable lists or tables into walls of prose.
   - Do not inject casual banter or marketing adjectives.

5. **Re-run verification:**
   ```bash
   make docs-build
   ```
   Confirm `lint:prose` reports 0 errors, `docs` tests pass, and the Astro build succeeds.

## Before / After Examples

| Tell | Before | After |
| :--- | :--- | :--- |
| Cute opener | *Imagine building an order checkout service.* | *Consider an order checkout service.* |
| Negative parallelism | *Review pull requests by behavior, not just line diffs.* | *Review pull requests by domain behavior alongside line diffs.* |
| AI cliché + inflation | *`eventsalsa.dev/choreo` is leveraged in integration tests, drastically reducing PR review overload.* | *`eventsalsa.dev/choreo` records choreography traces from integration tests so you can diff flow changes against `main` during PR review.* |
| Em-dash chain | *For `eventsalsa.dev`, the domain is king—securing behavioral truth in a spec—that drives verification.* | *It keeps domain behavior in a single specification that guides both implementation and verification.* |
| Participial tack-on | *Reactors default to `WithStartFromHead()`, ensuring that adding a new reactor never fires historical emails.* | *Reactors default to `WithStartFromHead()`. Adding a new reactor skips historical emails, webhooks, and commands.* |
| Historical drift | *`store.Event` no longer carries a correlation ID.* | *`store.Event` carries `TraceID` and `CausationID` for causal tracking; business correlation belongs in event payloads.* |

## Escape Hatch

When a flagged phrase is genuinely required (for example, quoting an external term), place a targeted disable comment on the line immediately before it:

```markdown
<!-- prose-lint-disable-next-line no-ai-cliche -->
```

Keep escape hatches scoped to a single rule ID rather than disabling checks globally.
