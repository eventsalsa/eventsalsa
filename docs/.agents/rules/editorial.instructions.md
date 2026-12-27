---
applyTo: "src/content/docs/**/*.md,src/content/docs/**/*.mdx,src/pages/**/*.astro,README.md"
---

# Editorial Guardrail for Technical Docs

Technical prose in `eventsalsa` is direct, concrete, and precise. Grounded in Wikipedia's *Signs of AI writing*, `stop-slop`, and `anti-slop-writing`, layered with a strict technical-documentation protect list.

## Protect List (Preserve Exactly)

- Go, SQL, CLI, `.choreo`, config, and environment identifiers (backticked or in code blocks).
- Code blocks, command examples, DDL snippets, error sentinels, and numerical values/units.
- Scannable headings, Markdown tables, list-item `Label — description` separators, and Starlight asides (`:::note`, `:::tip`, `:::caution`, `:::danger`).
- Direct technical tone. Do not replace plain technical prose with casual banter, slang, or forced personality.

## Strip List (Remove or Rewrite)

- **Cute openers & analogies:** *"Imagine..."*, *"Picture this..."*, *"Think of it as..."*. Start with the concrete technical problem or behavior.
- **Negative parallelisms:** *"not just X, it's Y"*, *"not only A but also B"*, *"no X, just Y"*. State what the component *is* and *does* directly.
- **AI clichés & significance inflation:** *leveraged*, *drastically*, *seamless(ly)*, *first-class (citizen)*, *under the hood*, *at its core*, *it is worth noting*, *the domain is king*, *deep dive*, *holistic*, *streamline*, *empower*, *elevate*, *pivotal*, *testament to*, *game-changer*, *delve*, *tapestry*, *cutting-edge*, *battle-tested*, *effortless(ly)*, *supercharge*, *in other words*, *in practice,* *in today's*, *let's explore / walk through / dive*.
- **Em-dash chains & overuse:** Prefer periods, commas, colons, or parentheses. Never put two or more em-dashes in the same sentence. Keep prose em-dashes within `max(1, floor(wordCount / 300))` per file (excluding list-item `Label — description` separators).
- **Trailing participial tack-ons (advisory):** Avoid tacking `, ensuring...`, `, enabling...`, `, allowing...`, `, providing...` onto the end of sentences. Split into a short follow-up sentence or name the concrete mechanism.
- **Historical / non-final-state drift (advisory):** Describe only what the system *is* and *does* now (`AGENTS.md` §5). Avoid *no longer*, *previously*, *used to*, *formerly*, and *replaced the old* unless describing an active runtime invariant.
- **Forced rule-of-three padding & meta-chatter:** Drop decorative triplets and narration like *"In this section, we will..."*.

## Automated Checker & Escape Hatch

Run the deterministic checker before opening or updating a docs PR:

```bash
npm --prefix docs run lint:prose
```

`lint:prose` runs automatically in `make docs-build` and CI. Blocking errors fail the build; advisory warnings surface items for editorial review.

For a rare, genuine exception on a single line, add an inline comment immediately above it naming the exact rule ID:

```markdown
<!-- prose-lint-disable-next-line no-ai-cliche -->
```
