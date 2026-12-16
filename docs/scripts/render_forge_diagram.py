#!/usr/bin/env python3
"""Procedural PyCairo renderer for eventsalsa.dev/forge principle diagrams.

Generates dual-theme PNG diagrams consumed by both the homepage Forge spotlight tile
and `documentation/components/forge`:
  - docs/src/assets/diagrams/forge-architecture.png
  - docs/src/assets/diagrams/forge-architecture-dark.png
"""

from __future__ import annotations

import math
from pathlib import Path

import cairo

W, H = 1080, 684
DEFAULT_OUT_DIR = Path(__file__).resolve().parent.parent / "src" / "assets" / "diagrams"

THEMES = {
    "light": {
        "bg": "#f5faff",
        "grid_dot": "#c2d2dc",
        "banner_bg": "#e7f3fa",
        "banner_border": "#7dc3e0",
        "banner_title": "#00668a",
        "banner_sub": "#3b4b54",
        "card_bg": "#ffffff",
        "card_border": "#cfdce5",
        "title": "#142026",
        "body": "#44535c",
        "arrow": "#4b6270",
        "oracle_arrow": "#0c8558",
        "oracle_pill_bg": "#e4f5ed",
        "oracle_pill_border": "#6bc29d",
        "oracle_text": "#0b6e49",
        "steps": [
            {"num_bg": "#ddf3fc", "num_fg": "#00668a", "accent": "#0082ad"},
            {"num_bg": "#e3f1ff", "num_fg": "#1a5fb4", "accent": "#2d74c7"},
            {"num_bg": "#eceaff", "num_fg": "#5b43c2", "accent": "#7056d6"},
            {"num_bg": "#e4f5ed", "num_fg": "#0b6e49", "accent": "#138f61"},
        ],
    },
    "dark": {
        "bg": "#0b1216",
        "grid_dot": "#26353d",
        "banner_bg": "#111f27",
        "banner_border": "#2a556a",
        "banner_title": "#78d6ff",
        "banner_sub": "#a9bac4",
        "card_bg": "#121c22",
        "card_border": "#273741",
        "title": "#eaf3f8",
        "body": "#9fb1bc",
        "arrow": "#7592a3",
        "oracle_arrow": "#34d399",
        "oracle_pill_bg": "#0e2922",
        "oracle_pill_border": "#1f6f54",
        "oracle_text": "#5eead4",
        "steps": [
            {"num_bg": "#0f2e3b", "num_fg": "#78d6ff", "accent": "#4cc4f0"},
            {"num_bg": "#132944", "num_fg": "#8cc8ff", "accent": "#5aa8f5"},
            {"num_bg": "#211d3d", "num_fg": "#c2b0ff", "accent": "#9882f2"},
            {"num_bg": "#0e2b22", "num_fg": "#5eead4", "accent": "#34d399"},
        ],
    },
}


def hex_rgba(h: str, alpha: float = 1.0) -> tuple[float, float, float, float]:
    h = h.lstrip("#")
    return (int(h[0:2], 16) / 255.0, int(h[2:4], 16) / 255.0, int(h[4:6], 16) / 255.0, alpha)


def round_rect(ctx: cairo.Context, x: float, y: float, w: float, h: float, r: float) -> None:
    ctx.new_sub_path()
    ctx.arc(x + w - r, y + r, r, -math.pi / 2.0, 0.0)
    ctx.arc(x + w - r, y + h - r, r, 0.0, math.pi / 2.0)
    ctx.arc(x + r, y + h - r, r, math.pi / 2.0, math.pi)
    ctx.arc(x + r, y + r, r, math.pi, 3.0 * math.pi / 2.0)
    ctx.close_path()


def set_font(ctx: cairo.Context, size: float, bold: bool = False, mono: bool = False) -> None:
    family = "JetBrains Mono" if mono else "DejaVu Sans"
    weight = cairo.FONT_WEIGHT_BOLD if bold else cairo.FONT_WEIGHT_NORMAL
    ctx.select_font_face(family, cairo.FONT_SLANT_NORMAL, weight)
    ctx.set_font_size(size)


def draw_wrapped(
    ctx: cairo.Context,
    lines: list[str],
    x: float,
    y: float,
    line_h: float,
    color: str,
) -> None:
    ctx.set_source_rgba(*hex_rgba(color))
    for i, line in enumerate(lines):
        ctx.move_to(x, y + i * line_h)
        ctx.show_text(line)


def draw_arrow(
    ctx: cairo.Context,
    p0: tuple[float, float],
    p1: tuple[float, float],
    color: str,
    width: float = 3.0,
    dashed: bool = False,
) -> None:
    ctx.save()
    ctx.set_source_rgba(*hex_rgba(color))
    ctx.set_line_width(width)
    ctx.set_line_cap(cairo.LINE_CAP_ROUND)
    if dashed:
        ctx.set_dash([8.0, 7.0])
    ctx.move_to(*p0)
    ctx.line_to(*p1)
    ctx.stroke()

    ctx.set_dash([])
    ang = math.atan2(p1[1] - p0[1], p1[0] - p0[0])
    hl = 11.5
    ctx.move_to(p1[0] - hl * math.cos(ang - 0.44), p1[1] - hl * math.sin(ang - 0.44))
    ctx.line_to(*p1)
    ctx.line_to(p1[0] - hl * math.cos(ang + 0.44), p1[1] - hl * math.sin(ang + 0.44))
    ctx.set_line_join(cairo.LINE_JOIN_ROUND)
    ctx.stroke()
    ctx.restore()


def render_diagram(mode: str, out_path: Path) -> None:
    th = THEMES[mode]
    surface = cairo.ImageSurface(cairo.FORMAT_ARGB32, W, H)
    ctx = cairo.Context(surface)
    ctx.set_antialias(cairo.Antialias.GRAY)

    # Background + subtle dot grid
    ctx.set_source_rgba(*hex_rgba(th["bg"]))
    ctx.paint()
    dr, dg, db, _ = hex_rgba(th["grid_dot"])
    ctx.set_source_rgba(dr, dg, db, 0.35)
    for gx in range(28, W, 32):
        for gy in range(28, H, 32):
            ctx.arc(gx, gy, 1.15, 0.0, 2.0 * math.pi)
            ctx.fill()

    # Top Forge guardrail canopy bar
    bx, by, bw, bh = 56.0, 34.0, W - 112.0, 76.0
    round_rect(ctx, bx, by, bw, bh, 16.0)
    ctx.set_source_rgba(*hex_rgba(th["banner_bg"]))
    ctx.fill_preserve()
    ctx.set_source_rgba(*hex_rgba(th["banner_border"]))
    ctx.set_line_width(2.0)
    ctx.stroke()

    set_font(ctx, 22.0, bold=True)
    ctx.set_source_rgba(*hex_rgba(th["banner_title"]))
    title_txt = "eventsalsa.dev/forge"
    t_ext = ctx.text_extents(title_txt)
    set_font(ctx, 19.0, bold=False)
    sub_txt = "  —  Rules, opt-in skills & architectural boundaries"
    s_ext = ctx.text_extents(sub_txt)
    start_x = W * 0.5 - (t_ext.width + s_ext.width) * 0.5

    set_font(ctx, 22.0, bold=True)
    ctx.set_source_rgba(*hex_rgba(th["banner_title"]))
    ctx.move_to(start_x, by + 46.0)
    ctx.show_text(title_txt)
    set_font(ctx, 19.0, bold=False)
    ctx.set_source_rgba(*hex_rgba(th["banner_sub"]))
    ctx.move_to(start_x + t_ext.width, by + 45.0)
    ctx.show_text(sub_txt)

    # 2x2 clockwise 4-step principle cards
    cards = [
        {
            "num": "1",
            "title": "Specify (.choreo)",
            "lines": [
                "Model domain flows, contracts &",
                "rules as the input specification.",
            ],
            "x": 56.0,
            "y": 148.0,
        },
        {
            "num": "2",
            "title": "Build (DDD & CQRS)",
            "lines": [
                "Agents & architects implement",
                "behavior within Forge guardrails.",
            ],
            "x": 584.0,
            "y": 148.0,
        },
        {
            "num": "3",
            "title": "Check & Integrate",
            "lines": [
                "Enforce boundaries, schemas & run",
                "integration tests emitting traces.",
            ],
            "x": 584.0,
            "y": 436.0,
        },
        {
            "num": "4",
            "title": "Verify & Diff",
            "lines": [
                "Validate traces back to .choreo",
                "& visually diff flows on PRs.",
            ],
            "x": 56.0,
            "y": 436.0,
        },
    ]
    cw, ch = 440.0, 192.0

    # Canopy guide arrows into Specify & Build
    draw_arrow(ctx, (804.0, by + bh), (804.0, 142.0), th["banner_border"], width=2.4, dashed=True)
    draw_arrow(ctx, (276.0, by + bh), (276.0, 142.0), th["banner_border"], width=2.4, dashed=True)

    # Draw cards
    for idx, c in enumerate(cards):
        st = th["steps"][idx]
        x, y = c["x"], c["y"]
        round_rect(ctx, x, y, cw, ch, 18.0)
        ctx.set_source_rgba(*hex_rgba(th["card_bg"]))
        ctx.fill_preserve()
        ctx.set_source_rgba(*hex_rgba(th["card_border"]))
        ctx.set_line_width(2.0)
        ctx.stroke()

        # Left accent bar
        ctx.save()
        round_rect(ctx, x, y, cw, ch, 18.0)
        ctx.clip()
        ctx.rectangle(x, y, 7.0, ch)
        ctx.set_source_rgba(*hex_rgba(st["accent"]))
        ctx.fill()
        ctx.restore()

        # Step badge circle
        bx_c, by_c = x + 46.0, y + 48.0
        ctx.arc(bx_c, by_c, 20.0, 0.0, 2.0 * math.pi)
        ctx.set_source_rgba(*hex_rgba(st["num_bg"]))
        ctx.fill()
        set_font(ctx, 20.0, bold=True)
        n_ext = ctx.text_extents(c["num"])
        ctx.set_source_rgba(*hex_rgba(st["num_fg"]))
        ctx.move_to(bx_c - n_ext.width * 0.5 - n_ext.x_bearing, by_c + 7.5)
        ctx.show_text(c["num"])

        # Step title
        set_font(ctx, 24.0, bold=True)
        ctx.set_source_rgba(*hex_rgba(th["title"]))
        ctx.move_to(x + 80.0, y + 56.0)
        ctx.show_text(c["title"])

        # Step body lines
        set_font(ctx, 19.5, bold=False)
        draw_wrapped(ctx, c["lines"], x + 32.0, y + 114.0, 30.0, th["body"])

    # Clockwise loop connectors:
    # 1 -> 2
    draw_arrow(ctx, (502.0, 244.0), (576.0, 244.0), th["arrow"], width=3.2)
    # 2 -> 3
    draw_arrow(ctx, (804.0, 346.0), (804.0, 428.0), th["arrow"], width=3.2)
    # 3 -> 4
    draw_arrow(ctx, (576.0, 532.0), (502.0, 532.0), th["arrow"], width=3.2)

    # 4 -> 1 closed feedback oracle loop highlighting .choreo's dual role
    draw_arrow(ctx, (276.0, 428.0), (276.0, 348.0), th["oracle_arrow"], width=3.4, dashed=True)
    pill_txt = "verified against .choreo"
    set_font(ctx, 16.5, bold=True)
    p_ext = ctx.text_extents(pill_txt)
    pw, ph = p_ext.width + 30.0, 32.0
    px, py = 276.0 - pw * 0.5, 374.0
    round_rect(ctx, px, py, pw, ph, 16.0)
    ctx.set_source_rgba(*hex_rgba(th["oracle_pill_bg"]))
    ctx.fill_preserve()
    ctx.set_source_rgba(*hex_rgba(th["oracle_pill_border"]))
    ctx.set_line_width(1.6)
    ctx.stroke()
    ctx.set_source_rgba(*hex_rgba(th["oracle_text"]))
    ctx.move_to(276.0 - p_ext.width * 0.5 - p_ext.x_bearing, py + 22.0)
    ctx.show_text(pill_txt)

    out_path.parent.mkdir(parents=True, exist_ok=True)
    surface.write_to_png(str(out_path))
    print(f"Wrote {out_path} ({out_path.stat().st_size // 1024} KB)")


def main() -> int:
    render_diagram("light", DEFAULT_OUT_DIR / "forge-architecture.png")
    render_diagram("dark", DEFAULT_OUT_DIR / "forge-architecture-dark.png")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
