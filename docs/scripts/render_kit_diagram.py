#!/usr/bin/env python3
"""Procedural PyCairo renderer for eventsalsa.dev/kit transparent principle diagrams.

Generates dual-theme RGBA PNG diagrams (transparent canvas, orbital 4-step loop)
consumed by both the homepage Kit spotlight row and `documentation/components/kit`:
  - docs/src/assets/diagrams/kit-architecture.png
  - docs/src/assets/diagrams/kit-architecture-dark.png
"""

from __future__ import annotations

import math
from pathlib import Path

import cairo

W, H = 900, 356
SCALE = 2
CX, CY = 450.0, 178.0
RING_R = 134.0
ORB_R = 30.0
HALO_R = 37.0
DEFAULT_OUT_DIR = Path(__file__).resolve().parent.parent / "src" / "assets" / "diagrams"

THEMES = {
    "light": {
        "title": "#0e1a20",
        "body": "#40515a",
        "hub_ring": "#8cb5c9",
        "hub_fill": (0.0, 0.51, 0.68, 0.07),
        "hub_title": "#00668a",
        "hub_sub": "#0b6e49",
        "hub_meta": "#4d616b",
        "arrow": "#4c6a7a",
        "oracle_arrow": "#0c8558",
        "steps": [
            {"fill": (0.0, 0.51, 0.68, 0.13), "stroke": "#0082ad", "halo": (0.0, 0.51, 0.68, 0.22), "num": "#00668a"},
            {"fill": (0.18, 0.45, 0.78, 0.13), "stroke": "#2d74c7", "halo": (0.18, 0.45, 0.78, 0.22), "num": "#1a5fb4"},
            {"fill": (0.44, 0.34, 0.84, 0.13), "stroke": "#7056d6", "halo": (0.44, 0.34, 0.84, 0.22), "num": "#5b43c2"},
            {"fill": (0.07, 0.56, 0.38, 0.13), "stroke": "#138f61", "halo": (0.07, 0.56, 0.38, 0.22), "num": "#0b6e49"},
        ],
    },
    "dark": {
        "title": "#eaf3f8",
        "body": "#a4b6c1",
        "hub_ring": "#3a5f72",
        "hub_fill": (0.36, 0.83, 1.0, 0.07),
        "hub_title": "#78d6ff",
        "hub_sub": "#34d399",
        "hub_meta": "#9bb0bc",
        "arrow": "#7597aa",
        "oracle_arrow": "#34d399",
        "steps": [
            {"fill": (0.30, 0.77, 0.94, 0.17), "stroke": "#4cc4f0", "halo": (0.30, 0.77, 0.94, 0.22), "num": "#8be0ff"},
            {"fill": (0.35, 0.66, 0.96, 0.17), "stroke": "#5aa8f5", "halo": (0.35, 0.66, 0.96, 0.22), "num": "#9ed0ff"},
            {"fill": (0.60, 0.51, 0.95, 0.17), "stroke": "#9882f2", "halo": (0.60, 0.51, 0.95, 0.22), "num": "#c8baff"},
            {"fill": (0.20, 0.83, 0.60, 0.17), "stroke": "#34d399", "halo": (0.20, 0.83, 0.60, 0.22), "num": "#6ee7b7"},
        ],
    },
}


def hex_rgba(h: str, alpha: float = 1.0) -> tuple[float, float, float, float]:
    h = h.lstrip("#")
    return (int(h[0:2], 16) / 255.0, int(h[2:4], 16) / 255.0, int(h[4:6], 16) / 255.0, alpha)


def set_font(ctx: cairo.Context, size: float, bold: bool = False, mono: bool = False) -> None:
    family = "JetBrains Mono" if mono else "DejaVu Sans"
    weight = cairo.FONT_WEIGHT_BOLD if bold else cairo.FONT_WEIGHT_NORMAL
    ctx.select_font_face(family, cairo.FONT_SLANT_NORMAL, weight)
    ctx.set_font_size(size)


def draw_text(
    ctx: cairo.Context,
    text: str,
    x: float,
    y: float,
    align: str,
    color: tuple[float, float, float, float],
) -> None:
    ext = ctx.text_extents(text)
    if align == "right":
        tx = x - ext.width - ext.x_bearing
    elif align == "center":
        tx = x - ext.width * 0.5 - ext.x_bearing
    else:
        tx = x - ext.x_bearing
    ctx.new_path()
    ctx.set_source_rgba(*color)
    ctx.move_to(tx, y)
    ctx.show_text(text)
    ctx.new_path()


def draw_orbital_arc(
    ctx: cairo.Context,
    start_deg: float,
    end_deg: float,
    color: str,
    width: float = 3.0,
    dashed: bool = False,
) -> None:
    a0 = math.radians(start_deg)
    a1 = math.radians(end_deg)
    ctx.save()
    ctx.new_path()
    ctx.set_source_rgba(*hex_rgba(color))
    ctx.set_line_width(width)
    ctx.set_line_cap(cairo.LINE_CAP_ROUND)
    if dashed:
        ctx.set_dash([7.0, 6.0])
    ctx.arc(CX, CY, RING_R, a0, a1)
    ctx.stroke()

    ctx.set_dash([])
    ctx.new_path()
    tip_x = CX + RING_R * math.cos(a1)
    tip_y = CY + RING_R * math.sin(a1)
    tangent = a1 + math.pi / 2.0
    hl = 11.0
    ctx.set_line_join(cairo.LINE_JOIN_ROUND)
    ctx.move_to(tip_x - hl * math.cos(tangent - 0.45), tip_y - hl * math.sin(tangent - 0.45))
    ctx.line_to(tip_x, tip_y)
    ctx.line_to(tip_x - hl * math.cos(tangent + 0.45), tip_y - hl * math.sin(tangent + 0.45))
    ctx.stroke()
    ctx.restore()


def render_diagram(mode: str, out_path: Path) -> None:
    th = THEMES[mode]
    surface = cairo.ImageSurface(cairo.FORMAT_ARGB32, W * SCALE, H * SCALE)
    ctx = cairo.Context(surface)
    ctx.scale(SCALE, SCALE)
    ctx.set_antialias(cairo.Antialias.GRAY)
    font_opts = cairo.FontOptions()
    font_opts.set_antialias(cairo.Antialias.GRAY)
    font_opts.set_subpixel_order(cairo.SubpixelOrder.DEFAULT)
    font_opts.set_hint_style(cairo.HintStyle.SLIGHT)
    ctx.set_font_options(font_opts)

    # Central circular hub (transparent outer canvas; zero rectangles)
    ctx.new_path()
    ctx.arc(CX, CY, 68.0, 0.0, 2.0 * math.pi)
    ctx.set_source_rgba(*th["hub_fill"])
    ctx.fill()

    ctx.save()
    ctx.new_path()
    ctx.arc(CX, CY, 68.0, 0.0, 2.0 * math.pi)
    ctx.set_source_rgba(*hex_rgba(th["hub_ring"], 0.75))
    ctx.set_line_width(1.6)
    ctx.set_dash([5.0, 5.0])
    ctx.stroke()
    ctx.restore()

    set_font(ctx, 25.0, bold=True)
    draw_text(ctx, "kit", CX, CY - 10.0, "center", hex_rgba(th["hub_title"]))
    set_font(ctx, 18.0, bold=True, mono=True)
    draw_text(ctx, ".choreo", CX, CY + 15.0, "center", hex_rgba(th["hub_sub"]))
    set_font(ctx, 14.0, bold=False)
    draw_text(ctx, "spec ⇄ verify", CX, CY + 36.0, "center", hex_rgba(th["hub_meta"]))

    # Clockwise orbital arcs along RING_R (orbs at 225°, 315°, 45°, 135°)
    draw_orbital_arc(ctx, 249.0, 291.0, th["arrow"], width=3.0)          # 1 -> 2
    draw_orbital_arc(ctx, -21.0, 21.0, th["arrow"], width=3.0)           # 2 -> 3
    draw_orbital_arc(ctx, 69.0, 111.0, th["arrow"], width=3.0)           # 3 -> 4
    draw_orbital_arc(ctx, 159.0, 201.0, th["oracle_arrow"], 3.2, True)   # 4 -> 1

    set_font(ctx, 14.5, bold=True)
    draw_text(ctx, "verify", CX - RING_R - 12.0, CY + 5.0, "right", hex_rgba(th["oracle_arrow"]))

    nodes = [
        {
            "num": "1",
            "deg": 225.0,
            "align": "right",
            "tx": 284.0,
            "title": "Specify (.choreo)",
            "lines": ["Model domain flows &", "rules as input spec."],
        },
        {
            "num": "2",
            "deg": 315.0,
            "align": "left",
            "tx": 616.0,
            "title": "Build",
            "lines": ["Implement domain behavior", "within AI Kit guardrails."],
        },
        {
            "num": "3",
            "deg": 45.0,
            "align": "left",
            "tx": 616.0,
            "title": "Check & Integrate",
            "lines": ["Boundaries, schemas &", "trace integration tests."],
        },
        {
            "num": "4",
            "deg": 135.0,
            "align": "right",
            "tx": 284.0,
            "title": "Verify & Diff",
            "lines": ["Validate traces back to", ".choreo & PR flow diffs."],
        },
    ]

    title_color = hex_rgba(th["title"])
    body_color = hex_rgba(th["body"])

    for idx, node in enumerate(nodes):
        st = th["steps"][idx]
        rad = math.radians(node["deg"])
        nx = CX + RING_R * math.cos(rad)
        ny = CY + RING_R * math.sin(rad)

        # Outer halo ring
        ctx.new_path()
        ctx.arc(nx, ny, HALO_R, 0.0, 2.0 * math.pi)
        ctx.set_source_rgba(*st["halo"])
        ctx.set_line_width(1.6)
        ctx.stroke()

        # Inner step orb
        ctx.new_path()
        ctx.arc(nx, ny, ORB_R, 0.0, 2.0 * math.pi)
        ctx.set_source_rgba(*st["fill"])
        ctx.fill_preserve()
        ctx.set_source_rgba(*hex_rgba(st["stroke"]))
        ctx.set_line_width(2.5)
        ctx.stroke()

        set_font(ctx, 26.0, bold=True)
        n_ext = ctx.text_extents(node["num"])
        ctx.new_path()
        ctx.set_source_rgba(*hex_rgba(st["num"]))
        ctx.move_to(nx - n_ext.width * 0.5 - n_ext.x_bearing, ny - n_ext.height * 0.5 - n_ext.y_bearing)
        ctx.show_text(node["num"])
        ctx.new_path()

        # Labels neatly aligned outside the circular orbit
        set_font(ctx, 25.5, bold=True)
        draw_text(ctx, node["title"], node["tx"], ny - 13.0, node["align"], title_color)
        set_font(ctx, 19.5, bold=False)
        for li, line in enumerate(node["lines"]):
            draw_text(ctx, line, node["tx"], ny + 18.0 + li * 25.0, node["align"], body_color)

    out_path.parent.mkdir(parents=True, exist_ok=True)
    surface.write_to_png(str(out_path))
    print(f"Wrote {out_path} ({out_path.stat().st_size // 1024} KB)")


def main() -> int:
    render_diagram("light", DEFAULT_OUT_DIR / "kit-architecture.png")
    render_diagram("dark", DEFAULT_OUT_DIR / "kit-architecture-dark.png")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
