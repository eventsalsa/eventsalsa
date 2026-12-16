#!/usr/bin/env python3
"""Procedural PyCairo renderer for eventsalsa.dev homepage choreography videos.

Generates seamless, uninterrupted 6.0s @ 60fps loops in dark (#0e1417) and light (#f5faff)
themes for two responsive aspect variants:
  - wide   (2560x1216): desktop canvas with 6 multi-directional Event Storming flows (29 stickies)
  - mobile (1080x1680): portrait canvas with 3 multi-directional flows (17 stickies)
Every element and causal annotation (intent, emits, triggers, dispatches, projects) stays
continuously visible while each sticky follows its own periodic Lissajous trajectory.

Prerequisites:
  - Python 3 with PyCairo (`cairo`)
  - `ffmpeg` (`libx264`, `libvpx-vp9`, `libwebp`)
  - `Comic Neue` font installed on the system
"""

from __future__ import annotations

import argparse
import hashlib
import math
import subprocess
from dataclasses import dataclass
from pathlib import Path

import cairo

DEFAULT_MEDIA_DIR = Path(__file__).resolve().parent.parent / "public" / "media"
FPS = 60
DURATION = 6.0
TOTAL_FRAMES = int(DURATION * FPS)  # 360 frames


def clamp(v: float, lo: float = 0.0, hi: float = 1.0) -> float:
    return lo if v < lo else hi if v > hi else v


def lerp(a: float, b: float, t: float) -> float:
    return a + (b - a) * t


def smoothstep(edge0: float, edge1: float, x: float) -> float:
    t = clamp((x - edge0) / (edge1 - edge0))
    return t * t * (3.0 - 2.0 * t)


def hex_rgba(hex_color: str, alpha: float = 1.0) -> tuple[float, float, float, float]:
    h = hex_color.lstrip("#")
    return (int(h[0:2], 16) / 255.0, int(h[2:4], 16) / 255.0, int(h[4:6], 16) / 255.0, alpha)


def cubic_point(p0, p1, p2, p3, u: float) -> tuple[float, float]:
    iu = 1.0 - u
    x = (iu**3) * p0[0] + 3 * (iu**2) * u * p1[0] + 3 * iu * (u**2) * p2[0] + (u**3) * p3[0]
    y = (iu**3) * p0[1] + 3 * (iu**2) * u * p1[1] + 3 * iu * (u**2) * p2[1] + (u**3) * p3[1]
    return (x, y)


def cubic_tangent(p0, p1, p2, p3, u: float) -> tuple[float, float]:
    iu = 1.0 - u
    dx = 3 * (iu**2) * (p1[0] - p0[0]) + 6 * iu * u * (p2[0] - p1[0]) + 3 * (u**2) * (p3[0] - p2[0])
    dy = 3 * (iu**2) * (p1[1] - p0[1]) + 6 * iu * u * (p2[1] - p1[1]) + 3 * (u**2) * (p3[1] - p2[1])
    return (dx, dy)


def set_font(ctx: cairo.Context, family: str, weight: cairo.FontWeight, size: float) -> None:
    ctx.select_font_face(family, cairo.FONT_SLANT_NORMAL, weight)
    ctx.set_font_size(size)


def unit_rand(key: str, slot: int) -> float:
    """Deterministic uniform [0, 1) seeded by element ID and slot."""
    digest = hashlib.sha256(f"{key}:{slot}".encode()).digest()
    val = int.from_bytes(digest[:4], "big")
    return val / float(1 << 32)


THEMES = {
    "dark": {
        "bg": "#0e1417",
        "grid_dot": "#344249",
        "marker": "#dce7ed",
        "ink": "#151a1d",
        "shadow_rgba": (0.0, 0.0, 0.0, 0.50),
        "glow_primary": "#009bc2",
        "glow_amber": "#c77d20",
        "paper_edge": (1.0, 1.0, 1.0, 0.14),
        "roles": {
            "actor": {"top": "#ffe86b", "mid": "#fff08a", "bot": "#ffe359", "edge": "#d4b52a"},
            "command": {"top": "#93d3ff", "mid": "#a8ddff", "bot": "#82caff", "edge": "#4ea5e0"},
            "event": {"top": "#ffac4d", "mid": "#ffb969", "bot": "#ffa036", "edge": "#d97a16"},
            "policy": {"top": "#cf8fff", "mid": "#daa6ff", "bot": "#c47dff", "edge": "#974fd9"},
            "readmodel": {"top": "#9ee87d", "mid": "#b1f095", "bot": "#8ee06a", "edge": "#5cb538"},
        },
    },
    "light": {
        "bg": "#f5faff",
        "grid_dot": "#bccad2",
        "marker": "#2b3840",
        "ink": "#161b1f",
        "shadow_rgba": (0.08, 0.16, 0.22, 0.22),
        "glow_primary": "#8ce2fa",
        "glow_amber": "#ffd7ad",
        "paper_edge": (0.0, 0.0, 0.0, 0.07),
        "roles": {
            "actor": {"top": "#ffe761", "mid": "#fff088", "bot": "#ffe14d", "edge": "#d9b823"},
            "command": {"top": "#8cd0ff", "mid": "#a3dbff", "bot": "#7cc6fc", "edge": "#4aa0db"},
            "event": {"top": "#ffa745", "mid": "#ffb663", "bot": "#fa982e", "edge": "#d47613"},
            "policy": {"top": "#cc8aff", "mid": "#d9a3ff", "bot": "#bf75fc", "edge": "#9347d6"},
            "readmodel": {"top": "#96e673", "mid": "#aaef8b", "bot": "#86dc60", "edge": "#53ad2f"},
        },
    },
}


@dataclass(frozen=True)
class VariantSpec:
    name: str
    file_prefix: str
    logical_w: int
    logical_h: int
    scale: float
    stickies: tuple[dict, ...]
    edges: tuple[tuple, ...]
    glow_1: tuple[float, float, float]
    glow_2: tuple[float, float, float]
    grid_center: tuple[float, float, float, float]
    motion_amp: tuple[float, float, float]
    font_size: float = 15.0
    label_size: float = 13.0

    @property
    def width(self) -> int:
        return int(round(self.logical_w * self.scale))

    @property
    def height(self) -> int:
        return int(round(self.logical_h * self.scale))


WIDE_VARIANT = VariantSpec(
    name="wide",
    file_prefix="hero-workflow",
    logical_w=1600,
    logical_h=760,
    scale=1.6,  # 2560x1216
    stickies=(
        # Flow 1: Customer Ordering & Billing (organic arc -> branches to Order View + center Billing)
        {"id": "cust", "role": "actor", "x": 76.0, "y": 36.0, "w": 76.0, "h": 74.0, "angle": -4.2, "title": "Customer"},
        {"id": "place_cmd", "role": "command", "x": 212.0, "y": 112.0, "w": 78.0, "h": 74.0, "angle": 3.4, "title": "Place Order"},
        {"id": "placed_evt", "role": "event", "x": 364.0, "y": 54.0, "w": 78.0, "h": 74.0, "angle": -2.7, "title": "Order Placed"},
        {"id": "order_rm", "role": "readmodel", "x": 540.0, "y": 90.0, "w": 92.0, "h": 80.0, "angle": 2.9, "title": "Read Model (Order View)"},
        {"id": "bill_pol", "role": "policy", "x": 462.0, "y": 274.0, "w": 78.0, "h": 74.0, "angle": 3.5, "title": "Billing Policy"},
        {"id": "capture_cmd", "role": "command", "x": 658.0, "y": 324.0, "w": 78.0, "h": 74.0, "angle": -3.0, "title": "Capture Funds"},
        {"id": "captured_evt", "role": "event", "x": 856.0, "y": 286.0, "w": 78.0, "h": 74.0, "angle": 2.8, "title": "Funds Captured"},
        # Flow 2: Analyst Fraud / Risk Review (Analyst tucked into left-inner pocket, flowing up & out -> Risk Log)
        {"id": "risk_actor", "role": "actor", "x": 308.0, "y": 438.0, "w": 76.0, "h": 74.0, "angle": 3.6, "title": "Analyst"},
        {"id": "flag_cmd", "role": "command", "x": 224.0, "y": 274.0, "w": 78.0, "h": 74.0, "angle": -3.2, "title": "Flag Risk"},
        {"id": "flagged_evt", "role": "event", "x": 38.0, "y": 234.0, "w": 78.0, "h": 74.0, "angle": 2.8, "title": "Risk Flagged"},
        {"id": "risk_rm", "role": "readmodel", "x": 74.0, "y": 424.0, "w": 92.0, "h": 80.0, "angle": -2.9, "title": "Read Model (Risk Log)"},
        # Flow 3: Seller Catalog Pricing (staggered diagonally top-center right-to-left)
        {"id": "seller_actor", "role": "actor", "x": 1014.0, "y": 98.0, "w": 76.0, "h": 74.0, "angle": 3.5, "title": "Seller"},
        {"id": "price_cmd", "role": "command", "x": 864.0, "y": 42.0, "w": 78.0, "h": 74.0, "angle": -3.2, "title": "Set Price"},
        {"id": "price_evt", "role": "event", "x": 712.0, "y": 134.0, "w": 78.0, "h": 74.0, "angle": 2.8, "title": "Price Updated"},
        # Flow 4: Courier Delivery & Tracking (inner-right diagonal T->B)
        {"id": "courier_actor", "role": "actor", "x": 1168.0, "y": 38.0, "w": 76.0, "h": 74.0, "angle": -3.3, "title": "Courier"},
        {"id": "deliver_cmd", "role": "command", "x": 1208.0, "y": 206.0, "w": 78.0, "h": 74.0, "angle": 3.1, "title": "Deliver Order"},
        {"id": "delivered_evt", "role": "event", "x": 1146.0, "y": 362.0, "w": 78.0, "h": 74.0, "angle": -3.1, "title": "Order Delivered"},
        {"id": "track_rm", "role": "readmodel", "x": 992.0, "y": 426.0, "w": 92.0, "h": 80.0, "angle": 2.6, "title": "Read Model (Tracking)"},
        # Flow 5: Warehouse Dispatch (organic weave down the right edge)
        {"id": "wh_actor", "role": "actor", "x": 1462.0, "y": 44.0, "w": 76.0, "h": 74.0, "angle": -3.9, "title": "Warehouse"},
        {"id": "pack_cmd", "role": "command", "x": 1424.0, "y": 184.0, "w": 78.0, "h": 74.0, "angle": 3.2, "title": "Pack Parcel"},
        {"id": "packed_evt", "role": "event", "x": 1484.0, "y": 326.0, "w": 78.0, "h": 74.0, "angle": -3.4, "title": "Parcel Packed"},
        {"id": "dispatch_rm", "role": "readmodel", "x": 1384.0, "y": 464.0, "w": 92.0, "h": 80.0, "angle": 2.7, "title": "Read Model (Dispatch)"},
        # Flow 6: Support & Refunds (organic wave along bottom right-to-left)
        {"id": "supp_actor", "role": "actor", "x": 1462.0, "y": 622.0, "w": 76.0, "h": 74.0, "angle": 3.6, "title": "Support"},
        {"id": "approve_cmd", "role": "command", "x": 1254.0, "y": 576.0, "w": 78.0, "h": 74.0, "angle": -3.1, "title": "Approve Return"},
        {"id": "approved_evt", "role": "event", "x": 1054.0, "y": 636.0, "w": 78.0, "h": 74.0, "angle": 3.3, "title": "Return Approved"},
        {"id": "refund_pol", "role": "policy", "x": 844.0, "y": 578.0, "w": 78.0, "h": 74.0, "angle": -3.4, "title": "Refund Policy"},
        {"id": "refund_cmd", "role": "command", "x": 630.0, "y": 642.0, "w": 78.0, "h": 74.0, "angle": 2.9, "title": "Issue Refund"},
        {"id": "refunded_evt", "role": "event", "x": 388.0, "y": 608.0, "w": 78.0, "h": 74.0, "angle": -3.2, "title": "Refund Issued"},
        {"id": "refund_rm", "role": "readmodel", "x": 152.0, "y": 588.0, "w": 92.0, "h": 80.0, "angle": 2.8, "title": "Read Model (Refunds)"},
    ),
    edges=(
        # Flow 1
        ("cust", "place_cmd", (0.97, 0.62), (0.03, 0.36), (12.0, 12.0), "intent", (12.0, -10.0)),
        ("place_cmd", "placed_evt", (0.97, 0.42), (0.03, 0.58), (12.0, -10.0), "emits", (-8.0, -14.0)),
        ("placed_evt", "order_rm", (0.97, 0.56), (0.03, 0.44), (12.0, 8.0), "projects", (4.0, -12.0)),
        ("placed_evt", "bill_pol", (0.58, 0.97), (0.42, 0.03), (8.0, 14.0), "triggers", (32.0, 2.0)),
        ("bill_pol", "capture_cmd", (0.97, 0.56), (0.03, 0.44), (16.0, 8.0), "dispatches", (4.0, -12.0)),
        ("capture_cmd", "captured_evt", (0.97, 0.46), (0.03, 0.54), (16.0, -8.0), "emits", (0.0, -11.0)),
        # Flow 2 (Analyst in pocket -> up-left to Risk Flagged -> down to Risk Log)
        ("risk_actor", "flag_cmd", (0.36, 0.03), (0.62, 0.97), (-10.0, -14.0), "intent", (28.0, -2.0)),
        ("flag_cmd", "flagged_evt", (0.03, 0.46), (0.97, 0.54), (-12.0, -6.0), "emits", (4.0, -13.0)),
        ("flagged_evt", "risk_rm", (0.56, 0.97), (0.44, 0.03), (10.0, 14.0), "projects", (32.0, 2.0)),
        # Flow 3 (top-center diagonal wave R->L)
        ("seller_actor", "price_cmd", (0.03, 0.40), (0.97, 0.60), (-12.0, -8.0), "intent", (8.0, -14.0)),
        ("price_cmd", "price_evt", (0.03, 0.62), (0.97, 0.36), (-12.0, 12.0), "emits", (-12.0, -14.0)),
        # Flow 4 (inner-right diagonal T->B)
        ("courier_actor", "deliver_cmd", (0.58, 0.97), (0.42, 0.03), (12.0, 12.0), "intent", (28.0, 0.0)),
        ("deliver_cmd", "delivered_evt", (0.38, 0.97), (0.60, 0.03), (-12.0, 12.0), "emits", (-26.0, -2.0)),
        ("delivered_evt", "track_rm", (0.03, 0.58), (0.97, 0.44), (-12.0, 8.0), "projects", (-12.0, -16.0)),
        # Flow 5 (far-right weave T->B)
        ("wh_actor", "pack_cmd", (0.38, 0.97), (0.62, 0.03), (-10.0, 12.0), "intent", (-28.0, 0.0)),
        ("pack_cmd", "packed_evt", (0.62, 0.97), (0.38, 0.03), (10.0, 12.0), "emits", (-26.0, 2.0)),
        ("packed_evt", "dispatch_rm", (0.38, 0.97), (0.64, 0.03), (-10.0, 12.0), "projects", (-34.0, -2.0)),
        # Flow 6 (bottom right-to-left)
        ("supp_actor", "approve_cmd", (0.03, 0.44), (0.97, 0.56), (-12.0, -8.0), "intent", (6.0, -13.0)),
        ("approve_cmd", "approved_evt", (0.03, 0.56), (0.97, 0.44), (-12.0, 8.0), "emits", (-6.0, -13.0)),
        ("approved_evt", "refund_pol", (0.03, 0.44), (0.97, 0.56), (-12.0, -8.0), "triggers", (4.0, -13.0)),
        ("refund_pol", "refund_cmd", (0.03, 0.56), (0.97, 0.44), (-12.0, 8.0), "dispatches", (-6.0, -13.0)),
        ("refund_cmd", "refunded_evt", (0.03, 0.48), (0.97, 0.54), (-16.0, -6.0), "emits", (0.0, -12.0)),
        ("refunded_evt", "refund_rm", (0.03, 0.50), (0.97, 0.52), (-16.0, -4.0), "projects", (0.0, -12.0)),
    ),
    glow_1=(360.0, 240.0, 340.0),
    glow_2=(1220.0, 480.0, 340.0),
    grid_center=(800.0, 380.0, 520.0, 260.0),
    motion_amp=(4.6, 5.2, 1.15),
    font_size=11.4,
    label_size=10.2,
)


MOBILE_VARIANT = VariantSpec(
    name="mobile",
    file_prefix="hero-workflow-mobile",
    logical_w=720,
    logical_h=1120,
    scale=1.5,  # 1080x1680 portrait
    stickies=(
        # Flow 1: Customer Ordering & Billing (top L->R + vertical Billing drop down center)
        {"id": "cust", "role": "actor", "x": 46.0, "y": 46.0, "w": 80.0, "h": 76.0, "angle": -4.0, "title": "Customer"},
        {"id": "place_cmd", "role": "command", "x": 224.0, "y": 58.0, "w": 82.0, "h": 76.0, "angle": 3.0, "title": "Place Order"},
        {"id": "placed_evt", "role": "event", "x": 414.0, "y": 48.0, "w": 82.0, "h": 76.0, "angle": -2.9, "title": "Order Placed"},
        {"id": "order_rm", "role": "readmodel", "x": 562.0, "y": 172.0, "w": 96.0, "h": 82.0, "angle": 2.4, "title": "Read Model (Order View)"},
        {"id": "bill_pol", "role": "policy", "x": 236.0, "y": 216.0, "w": 82.0, "h": 76.0, "angle": -3.3, "title": "Billing Policy"},
        {"id": "capture_cmd", "role": "command", "x": 298.0, "y": 368.0, "w": 82.0, "h": 76.0, "angle": 2.9, "title": "Capture Funds"},
        {"id": "captured_evt", "role": "event", "x": 502.0, "y": 404.0, "w": 82.0, "h": 76.0, "angle": -2.7, "title": "Funds Captured"},
        # Flow 2: Support & Refunds (VERTICAL B->T on right then across & vertical T->B down left)
        {"id": "supp_actor", "role": "actor", "x": 576.0, "y": 686.0, "w": 80.0, "h": 76.0, "angle": 3.4, "title": "Support"},
        {"id": "approve_cmd", "role": "command", "x": 546.0, "y": 524.0, "w": 82.0, "h": 76.0, "angle": -3.0, "title": "Approve Return"},
        {"id": "approved_evt", "role": "event", "x": 384.0, "y": 568.0, "w": 82.0, "h": 76.0, "angle": 3.1, "title": "Return Approved"},
        {"id": "refund_pol", "role": "policy", "x": 208.0, "y": 526.0, "w": 82.0, "h": 76.0, "angle": -3.2, "title": "Refund Policy"},
        {"id": "refund_cmd", "role": "command", "x": 54.0, "y": 628.0, "w": 82.0, "h": 76.0, "angle": 2.8, "title": "Issue Refund"},
        {"id": "refunded_evt", "role": "event", "x": 196.0, "y": 748.0, "w": 82.0, "h": 76.0, "angle": -2.9, "title": "Refund Issued"},
        # Flow 3: Warehouse Dispatch (lower canvas)
        {"id": "wh_actor", "role": "actor", "x": 48.0, "y": 866.0, "w": 80.0, "h": 76.0, "angle": -3.7, "title": "Warehouse"},
        {"id": "pack_cmd", "role": "command", "x": 256.0, "y": 896.0, "w": 82.0, "h": 76.0, "angle": 2.9, "title": "Pack Parcel"},
        {"id": "packed_evt", "role": "event", "x": 474.0, "y": 858.0, "w": 82.0, "h": 76.0, "angle": -3.1, "title": "Parcel Packed"},
        {"id": "dispatch_rm", "role": "readmodel", "x": 502.0, "y": 1002.0, "w": 96.0, "h": 82.0, "angle": 2.5, "title": "Read Model (Dispatch)"},
    ),
    edges=(
        ("cust", "place_cmd", (0.97, 0.50), (0.03, 0.48), (10.0, -5.0), "intent", (0.0, -12.0)),
        ("place_cmd", "placed_evt", (0.97, 0.48), (0.03, 0.52), (10.0, -5.0), "emits", (0.0, -12.0)),
        ("placed_evt", "order_rm", (0.76, 0.97), (0.36, 0.03), (12.0, 12.0), "projects", (32.0, 2.0)),
        ("placed_evt", "bill_pol", (0.30, 0.97), (0.74, 0.03), (-14.0, 16.0), "triggers", (-28.0, -6.0)),
        ("bill_pol", "capture_cmd", (0.56, 0.97), (0.42, 0.03), (10.0, 12.0), "dispatches", (34.0, 4.0)),
        ("capture_cmd", "captured_evt", (0.97, 0.54), (0.03, 0.46), (12.0, 6.0), "emits", (2.0, -12.0)),
        ("supp_actor", "approve_cmd", (0.48, 0.03), (0.54, 0.97), (-8.0, -12.0), "intent", (-26.0, 4.0)),
        ("approve_cmd", "approved_evt", (0.03, 0.54), (0.97, 0.46), (-12.0, 6.0), "emits", (-2.0, -12.0)),
        ("approved_evt", "refund_pol", (0.03, 0.46), (0.97, 0.54), (-12.0, -6.0), "triggers", (2.0, -12.0)),
        ("refund_pol", "refund_cmd", (0.28, 0.97), (0.76, 0.03), (-12.0, 14.0), "dispatches", (-34.0, -2.0)),
        ("refund_cmd", "refunded_evt", (0.64, 0.97), (0.32, 0.03), (12.0, 14.0), "emits", (24.0, -2.0)),
        ("wh_actor", "pack_cmd", (0.97, 0.54), (0.03, 0.46), (12.0, 8.0), "intent", (2.0, -12.0)),
        ("pack_cmd", "packed_evt", (0.97, 0.46), (0.03, 0.54), (12.0, -6.0), "emits", (0.0, -12.0)),
        ("packed_evt", "dispatch_rm", (0.54, 0.97), (0.46, 0.03), (8.0, 12.0), "projects", (-32.0, 4.0)),
    ),
    glow_1=(190.0, 180.0, 250.0),
    glow_2=(510.0, 860.0, 270.0),
    grid_center=(360.0, 560.0, 320.0, 340.0),
    motion_amp=(3.2, 3.8, 0.95),
    font_size=11.6,
    label_size=10.4,
)

VARIANTS = {"wide": WIDE_VARIANT, "mobile": MOBILE_VARIANT}


def sticky_center(s: dict) -> tuple[float, float]:
    return (s["x"] + s["w"] * 0.5, s["y"] + s["h"] * 0.5)


def sticky_anchor(s: dict, rel_x: float, rel_y: float, motion: tuple[float, float, float]) -> tuple[float, float]:
    """Compute world-space attachment point after independent float translation & tilt."""
    dx, dy, d_ang = motion
    cx, cy = sticky_center(s)
    lx = (rel_x - 0.5) * s["w"]
    ly = (rel_y - 0.5) * s["h"]
    rad = math.radians(s["angle"] + d_ang)
    c, sn = math.cos(rad), math.sin(rad)
    return (cx + dx + lx * c - ly * sn, cy + dy + lx * sn + ly * c)


def sticky_motions(variant: VariantSpec, phase: float) -> dict[str, tuple[float, float, float]]:
    """Independent per-sticky deterministic Lissajous float & subtle tilt over a 2π loop."""
    max_x, max_y, max_rot = variant.motion_amp
    out: dict[str, tuple[float, float, float]] = {}
    for s in variant.stickies:
        sid = s["id"]
        ax1 = max_x * (0.55 + 0.45 * unit_rand(sid, 1))
        ax2 = ax1 * 0.28 * (2.0 * unit_rand(sid, 2) - 1.0)
        phx1 = 2.0 * math.pi * unit_rand(sid, 3)
        phx2 = 2.0 * math.pi * unit_rand(sid, 4)

        ay1 = max_y * (0.55 + 0.45 * unit_rand(sid, 5))
        ay2 = ay1 * 0.28 * (2.0 * unit_rand(sid, 6) - 1.0)
        phy1 = 2.0 * math.pi * unit_rand(sid, 7)
        phy2 = 2.0 * math.pi * unit_rand(sid, 8)

        ar = max_rot * (0.45 + 0.55 * unit_rand(sid, 9))
        phr = 2.0 * math.pi * unit_rand(sid, 10)

        dx = ax1 * math.sin(phase + phx1) + ax2 * math.sin(2.0 * phase + phx2)
        dy = ay1 * math.cos(phase + phy1) + ay2 * math.cos(2.0 * phase + phy2)
        da = ar * math.sin(phase + phr)
        out[sid] = (dx, dy, da)
    return out


def edge_curve(
    sticky_by_id: dict[str, dict],
    motions: dict[str, tuple[float, float, float]],
    e: tuple,
) -> tuple[tuple[float, float], tuple[float, float], tuple[float, float], tuple[float, float], str, tuple[float, float]]:
    src_id, dst_id, (sx, sy), (dx, dy), (cx_off, cy_off), label, lbl_off = e
    s = sticky_by_id[src_id]
    d = sticky_by_id[dst_id]
    p0 = sticky_anchor(s, sx, sy, motions[src_id])
    p3 = sticky_anchor(d, dx, dy, motions[dst_id])
    mx = (p0[0] + p3[0]) * 0.5
    my = (p0[1] + p3[1]) * 0.5
    p1 = (lerp(p0[0], mx, 0.6) + cx_off * 0.55, lerp(p0[1], my, 0.35) + cy_off * 0.55)
    p2 = (lerp(p3[0], mx, 0.6) - cx_off * 0.25, lerp(p3[1], my, 0.35) + cy_off * 0.55)
    return p0, p1, p2, p3, label, lbl_off


def draw_backdrop(ctx: cairo.Context, variant: VariantSpec, theme: dict, phase: float, mode: str) -> None:
    r, g, b, _ = hex_rgba(theme["bg"])
    ctx.set_source_rgb(r, g, b)
    ctx.paint()

    gx1, gy1, gr1 = variant.glow_1
    bx1 = gx1 + 14.0 * math.sin(phase)
    by1 = gy1 + 10.0 * math.cos(phase)
    rad1 = cairo.RadialGradient(bx1, by1, 16.0, bx1, by1, gr1)
    alpha1 = 0.14 if mode == "dark" else 0.34
    rad1.add_color_stop_rgba(0.0, *hex_rgba(theme["glow_primary"], alpha1))
    rad1.add_color_stop_rgba(1.0, *hex_rgba(theme["glow_primary"], 0.0))
    ctx.set_source(rad1)
    ctx.paint()

    gx2, gy2, gr2 = variant.glow_2
    bx2 = gx2 + 14.0 * math.cos(phase)
    by2 = gy2 + 12.0 * math.sin(phase)
    rad2 = cairo.RadialGradient(bx2, by2, 16.0, bx2, by2, gr2)
    alpha2 = 0.11 if mode == "dark" else 0.30
    rad2.add_color_stop_rgba(0.0, *hex_rgba(theme["glow_amber"], alpha2))
    rad2.add_color_stop_rgba(1.0, *hex_rgba(theme["glow_amber"], 0.0))
    ctx.set_source(rad2)
    ctx.paint()

    spacing = 36
    dot_r, dot_g, dot_b, _ = hex_rgba(theme["grid_dot"])
    lw, lh = variant.logical_w, variant.logical_h
    mx = min(110.0, lw * 0.09)
    my = min(72.0, lh * 0.07)
    for gx in range(24, lw, spacing):
        edge_x = smoothstep(24.0, mx, gx) * (1.0 - smoothstep(lw - mx, lw - 24.0, gx))
        for gy in range(24, lh, spacing):
            edge_y = smoothstep(24.0, my, gy) * (1.0 - smoothstep(lh - my, lh - 24.0, gy))
            wave = 0.5 + 0.5 * math.sin(phase + gx * 0.012 - gy * 0.01)
            alpha = (0.10 + 0.10 * wave) * edge_x * edge_y
            if alpha < 0.03:
                continue
            ctx.set_source_rgba(dot_r, dot_g, dot_b, alpha)
            ctx.arc(gx, gy, 1.25, 0.0, 2.0 * math.pi)
            ctx.fill()


def paper_rect_path(ctx: cairo.Context, x: float, y: float, w: float, h: float) -> None:
    r = 1.5
    ctx.new_sub_path()
    ctx.move_to(x + r, y)
    ctx.line_to(x + w - r, y)
    ctx.arc(x + w - r, y + r, r, -math.pi / 2.0, 0.0)
    ctx.line_to(x + w, y + h - r)
    ctx.arc(x + w - r, y + h - r, r, 0.0, math.pi / 2.0)
    ctx.curve_to(x + w * 0.65, y + h - 0.8, x + w * 0.35, y + h - 0.4, x + r, y + h)
    ctx.arc(x + r, y + h - r, r, math.pi / 2.0, math.pi)
    ctx.line_to(x, y + r)
    ctx.arc(x + r, y + r, r, math.pi, 3.0 * math.pi / 2.0)
    ctx.close_path()


def draw_paper_cast_shadow(ctx: cairo.Context, theme: dict, x: float, y: float, w: float, h: float) -> None:
    sr, sg, sb, sa = theme["shadow_rgba"]
    for expand, off_x, off_y, a_mult in ((5.5, 4.0, 9.5, 0.32), (2.5, 2.8, 6.2, 0.48), (1.0, 1.5, 3.5, 0.40)):
        ctx.new_sub_path()
        ctx.move_to(x + 1.0, y + 2.0)
        ctx.line_to(x + w - 1.0, y + 2.0)
        ctx.line_to(x + w + expand + off_x, y + h + off_y)
        ctx.curve_to(
            x + w * 0.68, y + h + off_y * 0.62,
            x + w * 0.32, y + h + off_y * 0.62,
            x - expand + off_x * 0.4, y + h + off_y,
        )
        ctx.close_path()
        ctx.set_source_rgba(sr, sg, sb, sa * a_mult)
        ctx.fill()


def draw_stick_figure(ctx: cairo.Context, cx: float, cy: float, color: str, fig_scale: float = 1.0) -> None:
    ctx.save()
    ctx.translate(cx, cy)
    ctx.scale(fig_scale, fig_scale)
    ctx.new_path()
    ctx.set_line_cap(cairo.LINE_CAP_ROUND)
    ctx.set_line_join(cairo.LINE_JOIN_ROUND)
    ctx.set_line_width(2.5)
    ctx.set_source_rgba(*hex_rgba(color, 1.0))

    ctx.new_sub_path()
    ctx.arc(0.0, -14.5, 7.6, 0.0, 2.0 * math.pi)
    ctx.stroke()

    ctx.move_to(0.0, -6.8)
    ctx.line_to(0.0, 11.0)
    ctx.stroke()

    ctx.move_to(-12.0, 2.5)
    ctx.line_to(0.0, -2.2)
    ctx.line_to(12.0, 2.5)
    ctx.stroke()

    ctx.move_to(0.0, 11.0)
    ctx.line_to(-9.8, 25.0)
    ctx.move_to(0.0, 11.0)
    ctx.line_to(9.8, 25.0)
    ctx.stroke()
    ctx.restore()


def draw_sticky(
    ctx: cairo.Context,
    theme: dict,
    s: dict,
    font_size: float,
    motion: tuple[float, float, float],
) -> None:
    dx, dy, d_ang = motion
    role_style = theme["roles"][s["role"]]
    cx, cy = sticky_center(s)
    cx += dx
    cy += dy

    w = s["w"]
    h = s["h"]
    x = -w * 0.5
    y = -h * 0.5

    ctx.save()
    ctx.translate(cx, cy)
    ctx.rotate(math.radians(s["angle"] + d_ang))

    draw_paper_cast_shadow(ctx, theme, x, y, w, h)

    ctx.save()
    ctx.translate(2.2, 2.2)
    paper_rect_path(ctx, x, y, w, h)
    ctx.set_source_rgba(*hex_rgba(role_style["edge"], 1.0))
    ctx.fill()
    ctx.restore()

    paper_rect_path(ctx, x, y, w, h)
    grad = cairo.LinearGradient(0.0, y, 0.0, y + h)
    grad.add_color_stop_rgba(0.0, *hex_rgba(role_style["top"], 1.0))
    grad.add_color_stop_rgba(0.22, *hex_rgba(role_style["top"], 1.0))
    grad.add_color_stop_rgba(0.62, *hex_rgba(role_style["mid"], 1.0))
    grad.add_color_stop_rgba(1.0, *hex_rgba(role_style["bot"], 1.0))
    ctx.set_source(grad)
    ctx.fill_preserve()

    pr, pg, pb, pa = theme["paper_edge"]
    ctx.set_line_width(0.8)
    ctx.set_source_rgba(pr, pg, pb, pa)
    ctx.stroke()

    ctx.save()
    paper_rect_path(ctx, x, y, w, h)
    ctx.clip()
    sheen = cairo.LinearGradient(x, y, x + w, y + h)
    sheen.add_color_stop_rgba(0.0, 1.0, 1.0, 1.0, 0.0)
    sheen.add_color_stop_rgba(0.65, 1.0, 1.0, 1.0, 0.0)
    sheen.add_color_stop_rgba(1.0, 1.0, 1.0, 1.0, 0.14)
    ctx.set_source(sheen)
    ctx.paint()
    ctx.restore()

    ink = theme["ink"]
    if s["role"] == "actor":
        set_font(ctx, "Comic Neue", cairo.FONT_WEIGHT_BOLD, font_size)
        ext = ctx.text_extents(s["title"])
        ctx.set_source_rgba(*hex_rgba(ink, 1.0))
        ctx.move_to(-ext.width * 0.5, y + h * 0.27)
        ctx.show_text(s["title"])
        fig_scale = min(w / 104.0, h / 102.0)
        draw_stick_figure(ctx, 0.0, h * 0.13, ink, fig_scale=fig_scale)
    else:
        set_font(ctx, "Comic Neue", cairo.FONT_WEIGHT_BOLD, font_size)
        words = s["title"].split()
        if len(words) == 2:
            lines = [words[0], words[1]]
        elif len(words) == 4:
            lines = [f"{words[0]} {words[1]}", f"{words[2]} {words[3]}"]
        elif len(words) == 3:
            lines = [f"{words[0]} {words[1]}", words[2]]
        else:
            lines = [s["title"]]

        line_h = font_size * 1.26
        total_h = len(lines) * line_h
        start_y = -total_h * 0.5 + line_h * 0.74
        ctx.set_source_rgba(*hex_rgba(ink, 1.0))
        for li, txt in enumerate(lines):
            ext = ctx.text_extents(txt)
            ctx.move_to(-ext.width * 0.5, start_y + li * line_h)
            ctx.show_text(txt)

    ctx.restore()


def draw_edges(
    ctx: cairo.Context,
    variant: VariantSpec,
    sticky_by_id: dict[str, dict],
    motions: dict[str, tuple[float, float, float]],
    theme: dict,
) -> None:
    stroke_rgba = hex_rgba(theme["marker"], 0.78)
    label_rgba = hex_rgba(theme["marker"], 0.92)
    ek = variant.label_size / 13.0
    line_w = 2.2 * (0.3 + 0.7 * ek)
    head_len = 10.0 * (0.3 + 0.7 * ek)

    for edge in variant.edges:
        p0, p1, p2, p3, label, (lox, loy) = edge_curve(sticky_by_id, motions, edge)

        ctx.save()
        ctx.move_to(p0[0], p0[1])
        ctx.curve_to(p1[0], p1[1], p2[0], p2[1], p3[0], p3[1])
        ctx.set_line_width(line_w)
        ctx.set_line_cap(cairo.LINE_CAP_ROUND)
        ctx.set_source_rgba(*stroke_rgba)
        ctx.stroke()

        tx, ty = cubic_tangent(p0, p1, p2, p3, 1.0)
        tlen = math.hypot(tx, ty)
        if tlen > 1e-3:
            ang = math.atan2(ty, tx)
            ctx.new_sub_path()
            ctx.move_to(
                p3[0] - head_len * math.cos(ang - 0.45),
                p3[1] - head_len * math.sin(ang - 0.45),
            )
            ctx.line_to(p3[0], p3[1])
            ctx.line_to(
                p3[0] - head_len * math.cos(ang + 0.45),
                p3[1] - head_len * math.sin(ang + 0.45),
            )
            ctx.set_line_width(line_w)
            ctx.set_line_cap(cairo.LINE_CAP_ROUND)
            ctx.set_line_join(cairo.LINE_JOIN_ROUND)
            ctx.set_source_rgba(*stroke_rgba)
            ctx.stroke()
        ctx.restore()

        if label:
            lx, ly = cubic_point(p0, p1, p2, p3, 0.48)
            set_font(ctx, "Comic Neue", cairo.FONT_WEIGHT_BOLD, variant.label_size)
            ext = ctx.text_extents(label)
            ctx.set_source_rgba(*label_rgba)
            ctx.move_to(lx - ext.width * 0.5 + lox, ly + loy)
            ctx.show_text(label)


def render_frame(surface: cairo.ImageSurface, variant: VariantSpec, sticky_by_id: dict[str, dict], mode: str, t: float) -> None:
    theme = THEMES[mode]
    ctx = cairo.Context(surface)
    ctx.scale(variant.scale, variant.scale)
    ctx.set_antialias(cairo.Antialias.GRAY)
    fo = cairo.FontOptions()
    fo.set_antialias(cairo.Antialias.GRAY)
    fo.set_hint_style(cairo.HINT_STYLE_SLIGHT)
    ctx.set_font_options(fo)

    phase = 2.0 * math.pi * (t / DURATION)
    motions = sticky_motions(variant, phase)

    draw_backdrop(ctx, variant, theme, phase, mode)
    draw_edges(ctx, variant, sticky_by_id, motions, theme)

    for s in variant.stickies:
        draw_sticky(ctx, theme, s, font_size=variant.font_size, motion=motions[s["id"]])


def run_previews(out_dir: Path, variant_names: list[str]) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    for vname in variant_names:
        variant = VARIANTS[vname]
        sticky_by_id = {s["id"]: s for s in variant.stickies}
        surface = cairo.ImageSurface(cairo.FORMAT_ARGB32, variant.width, variant.height)
        for mode in ("dark", "light"):
            for t in (0.0, DURATION * 0.25):
                render_frame(surface, variant, sticky_by_id, mode, t)
                path = out_dir / f"preview_{vname}_{mode}_t{int(t*10):03d}.png"
                surface.write_to_png(str(path))
                print(f"Wrote {path}")


def encode_variant_mode(variant: VariantSpec, mode: str, out_dir: Path) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    stem = f"{variant.file_prefix}-{mode}"
    webm_path = out_dir / f"{stem}.webm"
    mp4_path = out_dir / f"{stem}.mp4"
    poster_png = out_dir / f"{stem}.png"
    poster_webp = out_dir / f"{stem}.webp"

    sticky_by_id = {s["id"]: s for s in variant.stickies}
    surface = cairo.ImageSurface(cairo.FORMAT_RGB24, variant.width, variant.height)

    render_frame(surface, variant, sticky_by_id, mode, 0.0)
    surface.write_to_png(str(poster_png))
    subprocess.run(
        [
            "ffmpeg", "-y", "-loglevel", "error", "-i", str(poster_png),
            "-c:v", "libwebp", "-quality", "94", "-preset", "drawing", str(poster_webp),
        ],
        check=True,
    )
    poster_png.unlink()
    print(f"Encoded poster: {poster_webp} ({poster_webp.stat().st_size // 1024} KB)")

    cmd = [
        "ffmpeg", "-y", "-loglevel", "warning",
        "-f", "rawvideo", "-pixel_format", "bgr0",
        "-video_size", f"{variant.width}x{variant.height}",
        "-framerate", str(FPS),
        "-i", "pipe:0",
        "-c:v", "libx264", "-pix_fmt", "yuv420p",
        "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
        "-profile:v", "high", "-level:v", "5.1", "-preset", "faster", "-crf", "17",
        "-movflags", "+faststart", "-an", str(mp4_path),
        "-c:v", "libvpx-vp9", "-pix_fmt", "yuv420p",
        "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
        "-crf", "20", "-b:v", "0", "-deadline", "good", "-cpu-used", "4", "-row-mt", "1",
        "-an", str(webm_path),
    ]

    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    assert proc.stdin is not None
    try:
        for frame_idx in range(TOTAL_FRAMES):
            t = (frame_idx / TOTAL_FRAMES) * DURATION
            render_frame(surface, variant, sticky_by_id, mode, t)
            surface.flush()
            proc.stdin.write(surface.get_data())
        proc.stdin.close()
    finally:
        rc = proc.wait()
        if rc != 0:
            raise RuntimeError(f"ffmpeg exited with status {rc}")

    print(
        f"Encoded {variant.name}/{mode}: mp4={mp4_path.stat().st_size // 1024} KB, "
        f"webm={webm_path.stat().st_size // 1024} KB"
    )


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--variant", choices=["wide", "mobile", "all"], default="all")
    parser.add_argument("--preview", type=Path, help="Render keyframe PNGs to directory")
    parser.add_argument(
        "--encode",
        nargs="?",
        const=DEFAULT_MEDIA_DIR,
        type=Path,
        help="Encode WebM/MP4/WebP videos to directory (default: docs/public/media)",
    )
    args = parser.parse_args()

    vnames = ["wide", "mobile"] if args.variant == "all" else [args.variant]
    if args.preview:
        run_previews(args.preview, vnames)
    if args.encode:
        for vname in vnames:
            for mode in ("dark", "light"):
                encode_variant_mode(VARIANTS[vname], mode, args.encode)
    if not args.preview and not args.encode:
        parser.print_help()
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
