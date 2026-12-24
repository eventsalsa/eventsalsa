---
name: eventsalsa-ux
addon: ux
summary: Optional client UI/UX spec separation (DESIGN.md visual system + ux.md behavioral flows under specs/_ux/)
description: Organize optional client visual design systems (DESIGN.md) and behavioral UX specs (ux.md) cleanly under specs/_ux/ (or clients/<client>/) without coupling to backend domain.md or infra.md.
---

# Client UI/UX Specifications (`eventsalsa-ux`)

Optional convention for organizing frontend and client UI/UX specifications alongside an `eventsalsa` backend while keeping visual design systems, behavioral UX flows, domain rules, and infrastructure concerns separated.

## Responsibility Split

| Artifact | Scope |
| :--- | :--- |
| `DESIGN.md` *(standard format)* | Visual design system tokens and aesthetics: colors, typography, spacing/layout, elevation, shapes, component styling, and visual/WCAG Do's & Don'ts (compatible with tools such as Google Stitch). |
| `ux.md` | Behavioral UX layer: screens/routes, navigation hierarchy, which commands/queries/read models each view uses, loading/empty/error/eventual-consistency states, and CLI/MCP interaction ergonomics. |
| `contracts/` + `infra.md` | Backend driving adapter contracts (OpenAPI, Protobuf, MCP schemas) and operational overrides (auth edge, webhook signatures, timeouts, rate limits). |

Keep `DESIGN.md` strictly focused on visual tokens and aesthetics—place screens, navigation, and async/command/query flows in `ux.md` rather than mixing them into `DESIGN.md`, `domain.md`, or `infra.md`.

## Recommended Layout (All Files Optional)

When keeping client/UX specs inside `specs/`, place them under the underscore-prefixed `specs/_ux/` directory so they never collide with bounded context names such as `ui`, `web`, or `clients`. `eventsalsa check-specs` treats `specs/_ux/` as a reserved pass-through directory and imposes no layout or content rules on it:

```text
specs/_ux/
├── DESIGN.md              # optional: shared/single-client visual design system
├── ux.md                  # optional: single-client screens, flows, command/query bindings, async states
└── <client>/              # optional: multi-client layout (e.g., web/, mobile/, cli/)
    ├── DESIGN.md          # optional: client-specific visual design system or overrides
    └── ux.md              # optional: client-specific behavioral UX spec
```

Every file and subfolder is optional—include only what the project uses. Repositories that already keep `DESIGN.md` and `ux.md` at the repo root or co-located under `clients/<client>/` can continue doing so directly.

## Working With Spec Agents

- When a specification pass surfaces client UI or UX decisions, capture them under `specs/_ux/` (or the repo's existing `clients/<client>/` path) rather than appending screen layouts or visual rules to `specs/<ctx>/domain.md` or `specs/**/infra.md`.
- Keep backend contracts aligned by referencing `contracts/` and public commands/queries from `ux.md` (especially optimistic/pending/retry states for asynchronous workflows).
