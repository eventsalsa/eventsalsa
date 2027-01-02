---
name: eventsalsa-ux
summary: Optional client UI/UX spec separation (DESIGN.md visual system + ux.md behavioral flows under specs/_ux/)
description: Organize optional client visual design systems (DESIGN.md) and behavioral UX specs (ux.md) cleanly under specs/_ux/ (or clients/<client>/) without coupling to backend domain.md or infra.md.
---

# Client UI/UX Specifications (`ux`)

Optional convention separating visual design systems, behavioral UX flows, domain rules, and infrastructure concerns.

| Artifact | Scope |
| :--- | :--- |
| `DESIGN.md` | Visual design system tokens and aesthetics (colors, typography, spacing, components, WCAG guidelines). |
| `ux.md` | Behavioral UX layer (screens, navigation, command/query/read-model bindings, loading/empty/error/eventual-consistency states). |
| API specs / contracts + infra.md | Backend driving specifications and contracts (e.g., `specs/_openapi/`, Protobuf, MCP) and operational overrides (auth edge, timeouts, rate limits). |

Keep `DESIGN.md` visual-only—place screens, navigation, and async flows in `ux.md` rather than mixing them into `DESIGN.md`, `domain.md`, or `infra.md`.

## Recommended Layout (All Files Optional)

When colocating UX specs inside `specs/`, use `specs/_ux/` (top-level `specs/_*/` directories are ignored by `eventsalsa check-specs` as non-BC spec namespaces so they never collide with bounded contexts such as `ui`, `web`, or `clients`):

```text
specs/_ux/
├── DESIGN.md              # optional: shared/single-client visual design system
├── ux.md                  # optional: single-client screens, flows & async states
└── <client>/              # optional: multi-client split (e.g., web/, mobile/, cli/)
    ├── DESIGN.md
    └── ux.md
```

Repositories already keeping `DESIGN.md` / `ux.md` at repo root or under `clients/<client>/` can continue doing so. Reference authored API specs/contracts and public commands/queries from `ux.md` (especially pending/optimistic/retry states for async workflows).
