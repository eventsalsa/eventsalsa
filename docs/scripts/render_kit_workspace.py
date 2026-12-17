#!/usr/bin/env python3
"""Procedural PyCairo renderer for eventsalsa.dev/kit Zed workspace preview.

Generates:
  - docs/src/assets/diagrams/kit-zed-workspace.png
"""

from __future__ import annotations

import math
from pathlib import Path
import cairo

WIDTH = 2400
HEIGHT = 1520
DEFAULT_OUT = (
    Path(__file__).resolve().parent.parent
    / "src"
    / "assets"
    / "diagrams"
    / "kit-zed-workspace.png"
)


def hex_rgba(h: str, alpha: float = 1.0) -> tuple[float, float, float, float]:
    h = h.lstrip("#")
    return (
        int(h[0:2], 16) / 255.0,
        int(h[2:4], 16) / 255.0,
        int(h[4:6], 16) / 255.0,
        alpha,
    )


def round_rect(ctx: cairo.Context, x: float, y: float, w: float, h: float, r: float) -> None:
    r = min(r, w / 2.0, h / 2.0)
    ctx.new_path()
    ctx.move_to(x + r, y)
    ctx.line_to(x + w - r, y)
    ctx.arc(x + w - r, y + r, r, -math.pi / 2.0, 0.0)
    ctx.line_to(x + w, y + h - r)
    ctx.arc(x + w - r, y + h - r, r, 0.0, math.pi / 2.0)
    ctx.line_to(x + r, y + h)
    ctx.arc(x + r, y + h - r, r, math.pi / 2.0, math.pi)
    ctx.line_to(x, y + r)
    ctx.arc(x + r, y + r, r, math.pi, 3.0 * math.pi / 2.0)
    ctx.close_path()


def draw_chevron(ctx: cairo.Context, x: float, y: float, expanded: bool, color: str) -> None:
    ctx.save()
    ctx.set_source_rgba(*hex_rgba(color))
    ctx.set_line_width(1.8)
    ctx.set_line_cap(cairo.LINE_CAP_ROUND)
    ctx.set_line_join(cairo.LINE_JOIN_ROUND)
    if expanded:
        ctx.move_to(x - 4.5, y - 2.5)
        ctx.line_to(x, y + 2.5)
        ctx.line_to(x + 4.5, y - 2.5)
    else:
        ctx.move_to(x - 2.5, y - 4.5)
        ctx.line_to(x + 2.5, y)
        ctx.line_to(x - 2.5, y + 4.5)
    ctx.stroke()
    ctx.restore()


def draw_cross_circle(ctx: cairo.Context, cx: float, cy: float, r: float, color: str) -> None:
    ctx.save()
    ctx.arc(cx, cy, r, 0, 2 * math.pi)
    ctx.set_source_rgba(*hex_rgba(color, 0.2))
    ctx.fill()
    ctx.arc(cx, cy, r, 0, 2 * math.pi)
    ctx.set_source_rgba(*hex_rgba(color))
    ctx.set_line_width(1.5)
    ctx.stroke()
    d = r * 0.42
    ctx.move_to(cx - d, cy - d)
    ctx.line_to(cx + d, cy + d)
    ctx.move_to(cx + d, cy - d)
    ctx.line_to(cx - d, cy + d)
    ctx.stroke()
    ctx.restore()


def draw_text(
    ctx: cairo.Context,
    text: str,
    x: float,
    y: float,
    color: str,
    size: float,
    family: str = "Fira Code",
    weight: cairo.FontWeight = cairo.FONT_WEIGHT_NORMAL,
    align: str = "left",
    alpha: float = 1.0,
) -> float:
    ctx.select_font_face(family, cairo.FONT_SLANT_NORMAL, weight)
    ctx.set_font_size(size)
    ext = ctx.text_extents(text)
    tx = x
    if align == "center":
        tx = x - (ext.width / 2.0 + ext.x_bearing)
    elif align == "right":
        tx = x - ext.x_advance
    ctx.set_source_rgba(*hex_rgba(color, alpha))
    ctx.move_to(tx, y)
    ctx.show_text(text)
    return ext.x_advance


def draw_spans(
    ctx: cairo.Context,
    x: float,
    y: float,
    size: float,
    spans: list[tuple[str, str]],
    family: str = "Fira Code",
) -> None:
    cur_x = x
    for text, color in spans:
        cur_x += draw_text(ctx, text, cur_x, y, color, size, family=family)


def render_workspace(out_path: Path) -> None:
    surface = cairo.ImageSurface(cairo.FORMAT_ARGB32, WIDTH, HEIGHT)
    ctx = cairo.Context(surface)

    bg_title = "#1b2027"
    bg_sidebar = "#171b21"
    bg_editor = "#1e232b"
    bg_tabs = "#191d24"
    bg_terminal = "#15191f"
    border = "#2a313c"

    c_text = "#dce3ee"
    c_muted = "#7d8898"
    c_dim = "#596272"
    c_kw = "#c678dd"
    c_type = "#e5c07b"
    c_fn = "#61afef"
    c_str = "#98c379"
    c_cyan = "#56b6c2"
    c_err = "#e06c75"
    c_accent = "#5dd4ff"
    c_green = "#34d399"

    ctx.set_source_rgba(*hex_rgba("#181c22"))
    ctx.rectangle(0, 0, WIDTH, HEIGHT)
    ctx.fill()

    # 1. Titlebar
    title_h = 66
    ctx.set_source_rgba(*hex_rgba(bg_title))
    ctx.rectangle(0, 0, WIDTH, title_h)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(0, title_h - 1, WIDTH, 1)
    ctx.fill()

    for idx, col in enumerate(("#ff5f56", "#ffbd2e", "#27c93f")):
        ctx.arc(38 + idx * 34, title_h / 2.0, 9.5, 0, 2 * math.pi)
        ctx.set_source_rgba(*hex_rgba(col))
        ctx.fill()

    title_x = 158.0
    title_x += draw_text(ctx, "eventsalsa  /  choreo  /  examples  /  ", title_x, 40, c_muted, 19.5, family="Inter")
    title_x += draw_text(ctx, "with-event-sourcing", title_x, 40, c_text, 19.5, family="Inter", weight=cairo.FONT_WEIGHT_BOLD)
    branch_x = title_x + 22.0
    round_rect(ctx, branch_x, 17, 176, 32, 8)
    ctx.set_source_rgba(*hex_rgba("#213447"))
    ctx.fill()
    draw_text(ctx, "git: feat/fulfillment", branch_x + 88, 39, c_accent, 15.0, family="Inter", weight=cairo.FONT_WEIGHT_BOLD, align="center")

    # Right header pills
    round_rect(ctx, WIDTH - 552, 16, 206, 34, 8)
    ctx.set_source_rgba(*hex_rgba("#1f3644"))
    ctx.fill()
    round_rect(ctx, WIDTH - 552, 16, 206, 34, 8)
    ctx.set_source_rgba(*hex_rgba(c_accent, 0.35))
    ctx.set_line_width(1.2)
    ctx.stroke()
    draw_text(ctx, "pack: recommended", WIDTH - 449, 39, c_accent, 15.5, family="Fira Code", weight=cairo.FONT_WEIGHT_BOLD, align="center")

    for px, label in ((WIDTH - 328, "choreo lsp"), (WIDTH - 166, "gopls")):
        pw = 148 if "choreo" in label else 132
        round_rect(ctx, px, 16, pw, 34, 8)
        ctx.set_source_rgba(*hex_rgba("#1f2730"))
        ctx.fill()
        ctx.arc(px + 20, 33, 5.5, 0, 2 * math.pi)
        ctx.set_source_rgba(*hex_rgba(c_green))
        ctx.fill()
        draw_text(ctx, label, px + 34, 39, c_text, 15.5, family="Fira Code")

    # Layout dimensions
    side_w = 400
    status_h = 46
    term_h = 330
    top_y = title_h
    mid_h = HEIGHT - title_h - term_h - status_h
    center_x = side_w
    center_w = 1040
    right_x = center_x + center_w
    right_w = WIDTH - right_x

    # 2. Left Sidebar
    ctx.set_source_rgba(*hex_rgba(bg_sidebar))
    ctx.rectangle(0, top_y, side_w, HEIGHT - title_h - status_h)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(side_w - 1, top_y, 1, HEIGHT - title_h - status_h)
    ctx.fill()

    draw_text(ctx, "PROJECT", 26, top_y + 40, c_muted, 15, family="Inter", weight=cairo.FONT_WEIGHT_BOLD)
    draw_text(ctx, "with-event-sourcing", side_w - 22, top_y + 40, c_dim, 15, family="Inter", align="right")

    round_rect(ctx, 14, top_y + 60, side_w - 28, 40, 8)
    ctx.set_source_rgba(*hex_rgba("#232a35"))
    ctx.fill()
    draw_text(ctx, "AGENTS.md", 54, top_y + 87, c_text, 17, family="Inter", weight=cairo.FONT_WEIGHT_BOLD)
    round_rect(ctx, side_w - 86, top_y + 66, 56, 28, 6)
    ctx.set_source_rgba(*hex_rgba("#1e3d52"))
    ctx.fill()
    draw_text(ctx, "kit", side_w - 58, top_y + 85, c_accent, 14, family="Fira Code", weight=cairo.FONT_WEIGHT_BOLD, align="center")

    # (indent, kind: None|'open'|'closed', label, color, badge)
    tree_items: list[tuple[int, str | None, str, str, str | None]] = [
        (0, "open", ".agents/", c_text, None),
        (1, "open", "skills/eventsalsa-ddd/", c_muted, None),
        (2, None, "SKILL.md", c_muted, None),
        (0, "open", "specs/", c_text, None),
        (1, None, "actors.choreo", c_muted, None),
        (1, "open", "ordering/", c_text, None),
        (2, None, "ordering.choreo", c_accent, "1"),
        (2, "open", "scenarios/", c_muted, None),
        (3, None, "cancellation.choreo", c_muted, None),
        (3, None, "fulfillment.choreo", c_muted, None),
        (1, "closed", "payments/", c_muted, None),
        (0, "open", "internal/", c_text, None),
        (1, "closed", "ordering/", c_muted, None),
        (1, "closed", "payments/", c_muted, None),
        (0, "closed", "bootstrap/", c_muted, None),
        (0, "closed", "http/", c_muted, None),
        (0, "closed", "integration_test/", c_muted, None),
        (0, None, "spec_conformance_test.go", c_text, None),
    ]
    ty = top_y + 132
    for indent, chevron, label, col, badge in tree_items:
        base_x = 32 + indent * 24
        if label == "ordering.choreo":
            round_rect(ctx, 14, ty - 25, side_w - 28, 36, 7)
            ctx.set_source_rgba(*hex_rgba("#272e3a"))
            ctx.fill()
        if chevron is not None:
            draw_chevron(ctx, base_x, ty - 6, chevron == "open", c_muted)
            text_x = base_x + 18
        elif label == "spec_conformance_test.go":
            draw_text(ctx, "go", base_x - 4, ty, c_cyan, 14.5, family="Fira Code", weight=cairo.FONT_WEIGHT_BOLD)
            text_x = base_x + 24
        else:
            text_x = base_x + 18
        draw_text(ctx, label, text_x, ty, col, 16.5, family="Inter")
        if badge:
            ctx.arc(side_w - 36, ty - 6, 12, 0, 2 * math.pi)
            ctx.set_source_rgba(*hex_rgba("#52262b"))
            ctx.fill()
            draw_text(ctx, badge, side_w - 36, ty, c_err, 14, family="Inter", weight=cairo.FONT_WEIGHT_BOLD, align="center")
        ty += 42

    # 3. Editor Panes
    for px, pw in ((center_x, center_w), (right_x, right_w)):
        ctx.set_source_rgba(*hex_rgba(bg_editor))
        ctx.rectangle(px, top_y, pw, mid_h)
        ctx.fill()
        ctx.set_source_rgba(*hex_rgba(bg_tabs))
        ctx.rectangle(px, top_y, pw, 54)
        ctx.fill()
        ctx.set_source_rgba(*hex_rgba(border))
        ctx.rectangle(px, top_y + 53, pw, 1)
        ctx.fill()
        ctx.set_source_rgba(*hex_rgba(bg_editor))
        ctx.rectangle(px, top_y + 54, pw, 42)
        ctx.fill()
        ctx.set_source_rgba(*hex_rgba(border))
        ctx.rectangle(px, top_y + 95, pw, 1)
        ctx.fill()

    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(right_x, top_y, 1, mid_h)
    ctx.fill()

    tabs = [
        (center_x, 190, "AGENTS.md", False, None),
        (center_x + 190, 326, "specs/ordering/ordering.choreo", True, "1"),
        (center_x + 516, 360, "specs/ordering/scenarios/fulfillment.choreo", False, None),
    ]
    for tx, tw, tlabel, active, err_count in tabs:
        if active:
            ctx.set_source_rgba(*hex_rgba(bg_editor))
            ctx.rectangle(tx, top_y, tw, 54)
            ctx.fill()
            ctx.set_source_rgba(*hex_rgba(c_accent))
            ctx.rectangle(tx, top_y, tw, 2.5)
            ctx.fill()
        ctx.set_source_rgba(*hex_rgba(border))
        ctx.rectangle(tx + tw - 1, top_y, 1, 54)
        ctx.fill()
        draw_text(ctx, tlabel, tx + 22, top_y + 34, c_text if active else c_muted, 15.5, family="Inter")
        if err_count:
            ctx.arc(tx + tw - 26, top_y + 28, 11, 0, 2 * math.pi)
            ctx.set_source_rgba(*hex_rgba("#52262b"))
            ctx.fill()
            draw_text(ctx, err_count, tx + tw - 26, top_y + 33, c_err, 13.5, family="Inter", weight=cairo.FONT_WEIGHT_BOLD, align="center")

    draw_spans(
        ctx,
        center_x + 26,
        top_y + 81,
        15,
        [
            ("specs  >  ordering  >  ", c_muted),
            ("ordering.choreo", c_text),
            ("  >  context ordering  >  ", c_muted),
            ("projection order_summaries", c_fn),
        ],
        family="Inter",
    )

    # Center code lines
    code_top = top_y + 128
    line_h = 29.0
    ln_x = center_x + 48
    code_x = center_x + 76

    choreo_lines: list[tuple[int, list[tuple[str, str]]]] = [
        (1, [("// Ordering bounded context specification matching with-event-sourcing.", c_dim)]),
        (2, [("context ", c_kw), ("ordering ", c_text), ("{", c_muted)]),
        (3, [("  aggregate ", c_kw), ("Order ", c_type), ("{", c_muted)]),
        (4, [("    snapshot every ", c_muted), ("3", c_type)]),
        (5, [("  }", c_muted)]),
        (6, []),
        (7, [("  projection ", c_kw), ("order_summaries ", c_fn), ("{", c_muted)]),
        (8, [("    on ", c_kw), ("OrderCreated", c_type), (", ", c_muted), ("OrderItemAdded", c_type), (", ", c_muted), ("OrderPlaced", c_type), (", ", c_muted), ("OrderConfirmed", c_type)]),
        (9, [("    publishes ", c_kw), ("ordering.integration.order_placed.v1", c_text)]),
        (-1, []),
        (-2, []),
        (-3, []),
        (-4, []),
        (10, [("  }", c_muted)]),
        (11, []),
        (12, [("  contract ", c_kw), ("ordering.integration.order_placed.v1", c_str)]),
        (13, []),
        (14, [("  event ", c_kw), ("OrderCreated ", c_type), ("v1 ", c_cyan), ("frozen ", c_kw), ("{ aggregate ", c_muted), ("Order ", c_type), ("}", c_muted)]),
        (15, [("  event ", c_kw), ("OrderItemAdded ", c_type), ("v1 ", c_cyan), ("frozen ", c_kw), ("{ aggregate ", c_muted), ("Order ", c_type), ("}", c_muted)]),
        (16, [("  event ", c_kw), ("OrderPlaced ", c_type), ("v1 ", c_cyan), ("frozen ", c_kw), ("{ aggregate ", c_muted), ("Order ", c_type), ("}", c_muted)]),
        (17, [("  event ", c_kw), ("OrderConfirmed ", c_type), ("v1 ", c_cyan), ("frozen ", c_kw), ("{ aggregate ", c_muted), ("Order ", c_type), ("}", c_muted)]),
        (18, []),
        (19, [("  command ", c_kw), ("PlaceOrder ", c_fn), ("public by ", c_kw), ("Customer", c_type), (", ", c_muted), ("SupportAgent ", c_type), ("{", c_muted)]),
        (20, [("    aggregate ", c_kw), ("Order", c_type)]),
        (21, [("    rejects ", c_kw), ('"empty order"', c_str), (", ", c_muted), ('"already placed"', c_str)]),
        (22, [("    emits ", c_kw), ("OrderPlaced", c_type)]),
        (23, [("  }", c_muted)]),
        (24, []),
        (25, [("  on ", c_kw), ("OrderPlaced ", c_type), ("{", c_muted)]),
        (26, [("    publishes ", c_kw), ("ordering.integration.order_placed.v1 ", c_str), ("via ", c_kw), ('"OrderPlaced Outbound ACL"', c_str)]),
        (27, [("  }", c_muted)]),
        (28, [("}", c_muted)]),
    ]

    cy = code_top
    for lineno, spans in choreo_lines:
        if lineno == -1:
            bx, by, bw, bh = code_x + 36, cy - 14, center_w - 150, line_h * 3.7
            ctx.set_source_rgba(*hex_rgba(c_err))
            ctx.set_line_width(2.2)
            ctx.move_to(code_x + 42, cy - 20)
            ctx.line_to(code_x + 585, cy - 20)
            ctx.stroke()

            round_rect(ctx, bx, by, bw, bh, 10)
            ctx.set_source_rgba(*hex_rgba("#2a1d22"))
            ctx.fill()
            round_rect(ctx, bx, by, bw, bh, 10)
            ctx.set_source_rgba(*hex_rgba(c_err, 0.7))
            ctx.set_line_width(1.4)
            ctx.stroke()
            ctx.set_source_rgba(*hex_rgba(c_err))
            ctx.rectangle(bx, by + 6, 4.5, bh - 12)
            ctx.fill()

            draw_text(ctx, "error [CHOREO004]", bx + 20, by + 28, c_err, 16.5, weight=cairo.FONT_WEIGHT_BOLD)
            draw_text(ctx, "choreo lsp · line 9:5", bx + bw - 20, by + 28, c_muted, 15.0, align="right")
            draw_text(
                ctx,
                'projection "order_summaries" cannot perform side-effecting publishes;',
                bx + 20,
                by + 59,
                c_text,
                14.5,
            )
            draw_text(
                ctx,
                "move this publish into a context-level on <Event> { publishes ... } block.",
                bx + 20,
                by + 84,
                c_muted,
                14.5,
            )
            cy += line_h
            continue
        if lineno < 0:
            cy += line_h
            continue

        if lineno == 9:
            ctx.set_source_rgba(*hex_rgba("#382328", 0.55))
            ctx.rectangle(center_x + 1, cy - 20, center_w - 2, line_h)
            ctx.fill()

        draw_text(ctx, str(lineno), ln_x, cy, c_err if lineno == 9 else c_dim, 15.5, align="right")
        if spans:
            draw_spans(ctx, code_x, cy, 17.0, spans)
        cy += line_h

    # Right Pane (AGENTS.md)
    ctx.set_source_rgba(*hex_rgba(bg_editor))
    ctx.rectangle(right_x + 1, top_y, 210, 54)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(c_accent))
    ctx.rectangle(right_x + 1, top_y, 210, 2.5)
    ctx.fill()
    draw_text(ctx, "AGENTS.md", right_x + 26, top_y + 34, c_text, 15.5, family="Inter", weight=cairo.FONT_WEIGHT_BOLD)
    draw_text(ctx, "managed by kit", right_x + right_w - 24, top_y + 34, c_dim, 15, family="Inter", align="right")

    draw_spans(
        ctx,
        right_x + 24,
        top_y + 81,
        15,
        [
            ("AGENTS.md  >  ", c_muted),
            ("eventsalsa-kit:begin .. end", c_text),
        ],
        family="Inter",
    )

    r_ln_x = right_x + 48
    r_code_x = right_x + 68
    agents_lines: list[tuple[str, list[tuple[str, str]]]] = [
        ("1", [("<!-- eventsalsa-kit:begin -->", c_dim)]),
        ("2", [("# Eventsalsa Architectural Rules", c_fn)]),
        ("3", []),
        ("4", [("## 1. Clean Architecture & Bounded Context Isolation", c_fn)]),
        ("5", []),
        ("6", [("- **Domain core:** Pure Go stdlib + optional Shared Kernel", c_text)]),
        ("7", [("  (`eventsalsa.dev/spectest` in `*_test.go` only).", c_muted)]),
        ("8", [("- **Outer adapters:** `<ctx>/infra` depends inward; edge", c_text)]),
        ("9", [("  handlers use `*/public` + wired buses; `choreo` test-only.", c_muted)]),
        ("13", []),
        ("14", [("## 2. Tactical CQRS & Transactional Consistency", c_fn)]),
        ("15", []),
        ("16", [("- `command.Bus` writes vs `query.Execute[R]` reads; single", c_text)]),
        ("17", [("  aggregate per tx; `eventsalsa check-events` on v1..vN.", c_muted)]),
        ("19", []),
        ("20", [("## 3. Baseline Verification Gates", c_fn)]),
        ("21", [("- `go test -race -count=1 ./...`, `go-arch-lint check`, `go generate`", c_text)]),
        ("24", [("<!-- eventsalsa-kit-addons: consumer,event-sourcing,spec-workflow,... -->", c_dim)]),
        ("25", []),
        ("26", [("## Active Eventsalsa Skills", c_fn)]),
        ("28", [("- **`eventsalsa-ddd`**: ", c_fn), ("Tactical Design -> Go implementation", c_text)]),
        ("30", [("- **`eventsalsa-event-sourcing`**: ", c_fn), ("store, eventmap-gen, snapshots", c_text)]),
        ("32", [("- **`eventsalsa-spec-workflow`**: ", c_fn), ("3-stage spec -> build -> oracle flow", c_text)]),
        ("54", [("<!-- eventsalsa-kit:end -->", c_dim)]),
        ("55", []),
        ("56", [("## Team Service Notes (Preserved on `eventsalsa sync`)", c_fn)]),
        ("57", [("Custom notes outside markers stay intact on upgrades.", c_text)]),
    ]
    ry = code_top
    for ln_str, spans in agents_lines:
        draw_text(ctx, ln_str, r_ln_x, ry, c_dim, 15.0, align="right")
        if spans:
            draw_spans(ctx, r_code_x, ry, 15.8, spans)
        ry += 32.5

    # 4. Bottom Terminal Area
    term_y = top_y + mid_h
    ctx.set_source_rgba(*hex_rgba(bg_terminal))
    ctx.rectangle(side_w, term_y, WIDTH - side_w, term_h)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(side_w, term_y, WIDTH - side_w, 1)
    ctx.fill()

    ctx.set_source_rgba(*hex_rgba(bg_tabs))
    ctx.rectangle(side_w, term_y, WIDTH - side_w, 46)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(side_w, term_y + 45, WIDTH - side_w, 1)
    ctx.fill()
    draw_text(ctx, "Terminal · zsh", side_w + 24, term_y + 29, c_text, 16, family="Inter", weight=cairo.FONT_WEIGHT_BOLD)
    draw_text(ctx, "Diagnostics (1)", side_w + 185, term_y + 29, c_muted, 16, family="Inter")
    draw_text(ctx, "choreo lsp", side_w + 340, term_y + 29, c_muted, 16, family="Inter")
    draw_text(ctx, "eventsalsa/choreo/examples/with-event-sourcing", WIDTH - 26, term_y + 29, c_dim, 15, family="Inter", align="right")

    tl_x = side_w + 28
    tr_x = side_w + 950
    ty = term_y + 80
    lh = 28.5

    left_term = [
        [("$ eventsalsa init -packs recommended", c_text)],
        [("  created   AGENTS.md", c_str)],
        [("  created   .agents/skills/eventsalsa-ddd/SKILL.md (+11 add-ons)", c_str)],
        [],
        [("$ go-arch-lint check", c_text)],
        [("  go-arch-lint: clean (0 violations)", c_green)],
        [],
        [("$ eventsalsa check-events -dir .", c_text)],
        [("  Event schema check passed (.)", c_green)],
    ]
    for i, spans in enumerate(left_term):
        if spans:
            draw_spans(ctx, tl_x, ty + i * lh, 16.5, spans)

    right_term = [
        [("$ choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json", c_text)],
        [("  Choreography verification passed (2 context(s), 99 trace node(s))", c_green)],
        [],
        [("$ go test -race -count=1 ./...", c_text)],
        [("  ok  eventsalsa.dev/choreo/examples/with-event-sourcing/domain      0.241s", c_green)],
        [("  ok  eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap   0.412s", c_green)],
        [("  ok  eventsalsa.dev/choreo/examples/with-event-sourcing             1.028s", c_green)],
    ]
    for i, spans in enumerate(right_term):
        if spans:
            draw_spans(ctx, tr_x, ty + i * lh, 16.5, spans)

    # 5. Bottom Status Bar
    sb_y = HEIGHT - status_h
    ctx.set_source_rgba(*hex_rgba(bg_title))
    ctx.rectangle(0, sb_y, WIDTH, status_h)
    ctx.fill()
    ctx.set_source_rgba(*hex_rgba(border))
    ctx.rectangle(0, sb_y, WIDTH, 1)
    ctx.fill()

    draw_cross_circle(ctx, 30, sb_y + 23, 8.5, c_err)
    draw_spans(
        ctx,
        46,
        sb_y + 29,
        15.5,
        [
            ("1 CHOREO004    ", c_err),
            ("● ", c_green),
            ("choreo lsp: active    ", c_text),
            ("go-arch-lint: clean", c_muted),
        ],
        family="Inter",
    )
    draw_text(ctx, "Ln 9, Col 5    Choreo    UTF-8", WIDTH - 26, sb_y + 29, c_muted, 15.5, family="Inter", align="right")

    out_path.parent.mkdir(parents=True, exist_ok=True)
    surface.write_to_png(str(out_path))
    kb = out_path.stat().st_size // 1024
    print(f"Wrote {out_path} ({kb} KB)")


if __name__ == "__main__":
    render_workspace(DEFAULT_OUT)
