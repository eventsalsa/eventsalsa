---
name: eventsalsa-storming
summary: Event Storming workshop facilitation producing session-scoped .choreo specs and domain.md files
description: Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications inside event_storming/.
---

# Event Storming Workshop (`storming`)

Facilitates interactive Event Storming producing **two domain artifacts only**: validated `.choreo` specs and living `domain.md` files—keeping infrastructure choices out of the workshop. Always follow the tactical laws and syntax owned by `eventsalsa-tactical` (see its [`references/choreo-grammar.md`](../eventsalsa-tactical/references/choreo-grammar.md)) rather than inventing alternative grammar.

## 1. Session Workspace

Write outputs strictly inside a date-scoped workshop folder—**never** inside canonical `specs/`:

`event_storming/YYYY-MM-DD-<topic-slug>/` *(append `-2`, `-3` on same-day repeats)*

Inside the session folder, lay out `<ctx>/<ctx>.choreo` (with context-scoped `actor` and `external` blocks), `<ctx>/scenarios/<flow>.choreo`, `journeys/<saga>.choreo`, and `<ctx>/domain.md` (splitting large contexts by vertical capability linked from `domain.md`). Scope all formatting, linting, and rendering checks to **one session folder** so separate workshops never collide.

## 2. Tooling (`eventsalsa-choreo` MCP & CLI Fallback)

Keep warning-level lint non-blocking during discovery (`strict: false`), while keeping `actor`/`external` blocks inside `context { ... }` so parse checks succeed:

- **Prefer the `eventsalsa-choreo` MCP server when available:** `choreo_grammar` (syntax lookup), `choreo_fmt` (in-memory formatting—write formatted output back to disk), `choreo_lint` (`strict: false`), and **`choreo_render`** (interactive in-host visualization—proactively offer visual renders instead of making stakeholders read DSL). Pass inline `files` if the MCP server lacks `-root`.
- **CLI fallback:** `choreo fmt -w event_storming/<session>`, `choreo lint event_storming/<session>`, `choreo render -input event_storming/<session> -output <file>.html`, and `eventsalsa check-specs -specs event_storming/<session> -level loose`.

## 3. Facilitation Rules & Depth Levels

1. **No `.choreo` DSL in user chat:** Write `.choreo` strictly inside files and offer visual renders instead.
2. **Concise turns:** Short bullet points and focused questions.
3. **Session flags (combinable):** `narrow-scope` (one tight vertical slice); `tutor` (step-by-step jargon-free turns: Events → Actors & Commands → Aggregates → Policies → Boundaries).
4. **Progressive depth (default Level 1):**
   - *Level 1:* `context`, `command`, `actor`, `event` (`v1`), direct `policy`.
   - *Level 2:* Split bounded contexts, `external` systems + ACLs, `aggregate` ownership, `rejects`, `@encrypt(erasable|rotatable [, by: <field>])` (keep blind indexes in `infra.md`), read-only `projection`, `contract`, and `scenario` steps.
   - *Level 3:* `frozen` events (`v2 upcasts v1`), finalized `@encrypt` annotations, capability splits, and sensitivity/retention boundaries in `domain.md`.

## 4. Session `domain.md` Contents

Keep concise present-tense `<ctx>/domain.md` files (adding `journeys/<saga>.md` only for cross-context SLAs/compensation) without restating `.choreo` declarations. Cover only: (1) Business Rules, Value Constraints & Refusals (plain numbered lists `1.`, `2.`, `3.` with exact thresholds/formulas), (2) Read Consumers & SLAs, (3) non-obvious Ubiquitous Language terms only when not self-evident from `.choreo`, and (4) optional Open Decisions while paused in discovery. Omit `Non-Goals` and `Out of Scope` headings (strict `eventsalsa check-specs` rejects them via `SPEC002`).
