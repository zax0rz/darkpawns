#!/usr/bin/env python3
"""Render Dark Pawns Observer desktop icons for Linux, Windows, and macOS.

The artwork is the canonical Dark Pawns mark (website-astro/DESIGN.md and
website/static/favicon.svg): flat oxblood (#A8201A) field, flat cream
(#EFE7D6) five-shape pawn, no gradient, shine, or shadow. Only the container
changes by operating system:

- Linux / freedesktop (hicolor PNGs + scalable SVG): GNOME/freedesktop 128x128
  app icon grid, 104x104 tile (12px transparent margin on each side, 81.25%
  footprint) with a 16px corner radius (1/8 of canvas -> exact integer corner
  radii at 512, 256, 128, 64, 48, 32, 24, and 16 px). Linux does not mask app
  icons, so the icon supplies its own shape and breathing room.
- Windows (pawn.ico): multi-size PNG-in-ICO (256, 128, 64, 48, 32, 24, 16 px)
  using the same rounded-square tile with transparent margin and corners so
  taskbar and Start menu weight match native apps.
- macOS (icon-1024.png, pawn.icns): full-bleed square (0 margin, 0 corner
  radius) with the pawn centered in the safe zone. macOS applies its own icon
  shape, so baking in a Linux rounded square would double-round.

Run from anywhere:

    python3 observer/scripts/generate_icons.py
    python3 observer/scripts/generate_icons.py --check
"""

from __future__ import annotations

import argparse
import io
import struct
import sys
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "packaging" / "icons"
DOMAIN = "org.darkpawns.Observer"

# Canonical Dark Pawns palette (website-astro/DESIGN.md).
OXBLOOD_HEX = "#A8201A"
PAPER_HEX = "#EFE7D6"
OXBLOOD = (0xA8, 0x20, 0x1A, 0xFF)
PAPER = (0xEF, 0xE7, 0xD6, 0xFF)

# Canonical pawn placement inside a 100x100 tile (website/static/favicon.svg).
GROUP_OFFSET = 9.0
GROUP_SCALE = 0.82

# GNOME / freedesktop 128x128 app icon grid.
GRID = 128.0
LINUX_MARGIN = 12.0  # 104x104 tile (81.25% of canvas)
LINUX_RADIUS = 16.0  # 1/8 of canvas (64px at 512, 8px at 64, 6px at 48, 4px at 32)

HICOLOR_SIZES = (512, 256, 128, 64, 48, 32)
ICO_SIZES = (256, 128, 64, 48, 32, 24, 16)
ICNS_ENTRIES: tuple[tuple[int, tuple[bytes, ...]], ...] = (
    (1024, (b"ic10",)),
    (512, (b"ic14", b"ic09")),
    (256, (b"ic13", b"ic08")),
    (128, (b"ic07",)),
    (64, (b"ic12",)),
    (32, (b"ic11",)),
)


def supersample_factor(size: int) -> int:
    """Use higher supersampling at small sizes so thin gaps stay crisp."""
    if size <= 64:
        return 8
    if size <= 256:
        return 4
    return 2


def render_icon(size: int, margin_grid: float, radius_grid: float) -> Image.Image:
    """Render the mark at `size` px with supersampled anti-aliasing."""
    factor = supersample_factor(size)
    big = size * factor
    image = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    draw = ImageDraw.Draw(image)

    scale = big / GRID
    margin = margin_grid * scale
    tile = (GRID - 2.0 * margin_grid) * scale
    radius = radius_grid * scale

    x0 = margin
    y0 = margin
    x1 = big - 1.0 - margin
    y1 = big - 1.0 - margin

    if radius > 0:
        draw.rounded_rectangle([x0, y0, x1, y1], radius=radius, fill=OXBLOOD)
    else:
        draw.rectangle([x0, y0, x1, y1], fill=OXBLOOD)

    unit = tile / 100.0

    def pt(x: float, y: float) -> tuple[float, float]:
        return (
            margin + (GROUP_OFFSET + GROUP_SCALE * x) * unit,
            margin + (GROUP_OFFSET + GROUP_SCALE * y) * unit,
        )

    # Canonical five-shape pawn (website-astro/DESIGN.md).
    draw.ellipse([pt(50 - 12, 23 - 12), pt(50 + 12, 23 + 12)], fill=PAPER)
    draw.rectangle([pt(37, 38), pt(37 + 26, 38 + 5)], fill=PAPER)
    draw.polygon(
        [pt(43, 46), pt(57, 46), pt(62, 75), pt(38, 75)],
        fill=PAPER,
    )
    draw.rectangle([pt(31, 77), pt(31 + 38, 77 + 6)], fill=PAPER)
    draw.rectangle([pt(26, 85), pt(26 + 48, 85 + 7)], fill=PAPER)

    return image.resize((size, size), Image.LANCZOS)


def encode_png(image: Image.Image) -> bytes:
    """Encode deterministic RGBA PNG bytes without metadata chunks."""
    buf = io.BytesIO()
    image.save(buf, format="PNG", compress_level=9)
    return buf.getvalue()


def encode_ico(sizes: tuple[int, ...], margin_grid: float, radius_grid: float) -> bytes:
    """Write a PNG-based Windows ICO ordered largest-first (matching Wails)."""
    ordered = sorted(sizes, reverse=True)
    payloads = [
        (size, encode_png(render_icon(size, margin_grid, radius_grid)))
        for size in ordered
    ]
    header = struct.pack("<HHH", 0, 1, len(payloads))
    offset = 6 + 16 * len(payloads)
    directory = bytearray()
    body = bytearray()
    for size, data in payloads:
        dim = 0 if size == 256 else size
        directory.extend(
            struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(data), offset)
        )
        body.extend(data)
        offset += len(data)
    return bytes(header + directory + body)


def encode_icns(margin_grid: float, radius_grid: float) -> bytes:
    """Write a deterministic macOS ICNS container with PNG representations."""
    chunks = bytearray()
    for size, kinds in ICNS_ENTRIES:
        payload = encode_png(render_icon(size, margin_grid, radius_grid))
        for kind in kinds:
            chunks.extend(kind)
            chunks.extend(struct.pack(">I", len(payload) + 8))
            chunks.extend(payload)
    total = 8 + len(chunks)
    return b"icns" + struct.pack(">I", total) + bytes(chunks)


def render_svg() -> bytes:
    """Render the scalable freedesktop SVG on the 128x128 app icon grid."""
    tile = GRID - 2.0 * LINUX_MARGIN
    scale = GROUP_SCALE * (tile / 100.0)
    offset = LINUX_MARGIN + GROUP_OFFSET * (tile / 100.0)
    svg = (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128">\n'
        "  <!-- Dark Pawns Observer app icon: canonical pawn on GNOME/freedesktop 128px grid -->\n"
        f'  <rect x="{LINUX_MARGIN:g}" y="{LINUX_MARGIN:g}" width="{tile:g}" height="{tile:g}" '
        f'rx="{LINUX_RADIUS:g}" fill="{OXBLOOD_HEX}"/>\n'
        f'  <g fill="{PAPER_HEX}" transform="translate({offset:.4g} {offset:.4g}) scale({scale:.4g})">\n'
        '    <circle cx="50" cy="23" r="12"/>\n'
        '    <rect x="37" y="38" width="26" height="5"/>\n'
        '    <polygon points="43,46 57,46 62,75 38,75"/>\n'
        '    <rect x="31" y="77" width="38" height="6"/>\n'
        '    <rect x="26" y="85" width="48" height="7"/>\n'
        "  </g>\n"
        "</svg>\n"
    )
    return svg.encode("utf-8")


def build_artifacts() -> dict[Path, bytes]:
    """Compute every generated icon file and its deterministic byte payload."""
    artifacts: dict[Path, bytes] = {}
    for size in HICOLOR_SIZES:
        rel = Path("hicolor") / f"{size}x{size}" / "apps" / f"{DOMAIN}.png"
        artifacts[OUT / rel] = encode_png(render_icon(size, LINUX_MARGIN, LINUX_RADIUS))
    artifacts[OUT / "hicolor" / "scalable" / "apps" / f"{DOMAIN}.svg"] = render_svg()
    artifacts[OUT / "windows" / "pawn.ico"] = encode_ico(
        ICO_SIZES, LINUX_MARGIN, LINUX_RADIUS
    )
    artifacts[OUT / "macos" / "icon-1024.png"] = encode_png(render_icon(1024, 0.0, 0.0))
    artifacts[OUT / "macos" / "pawn.icns"] = encode_icns(0.0, 0.0)
    return artifacts


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--check",
        action="store_true",
        help="Verify committed icon files match freshly rendered output.",
    )
    args = parser.parse_args()

    artifacts = build_artifacts()
    stale: list[Path] = []
    for path, content in sorted(artifacts.items()):
        if args.check:
            if not path.is_file() or path.read_bytes() != content:
                stale.append(path)
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(content)
            print(f"wrote {path.relative_to(ROOT.parent)} ({len(content)} bytes)")

    if args.check:
        if stale:
            for path in stale:
                print(
                    f"out of date: {path.relative_to(ROOT.parent)}",
                    file=sys.stderr,
                )
            return 1
        print(f"icons up to date ({len(artifacts)} files)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
