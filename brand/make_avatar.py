#!/usr/bin/env python3
"""Horus bot avatar and canonical eye vector generator.

Horus colorway: Ember #FF6A3D, Amber #FFB25E, Gold #E8A33D on Void #0B0710.
Output: horus-bot-avatar.png (1024x1024) + horus-eye.svg (canonical transparent vector).

Uses the exact 128-unit almond Bezier geometry scaled by 8x to 1024x1024 so every
app, site, favicon, and avatar surface shares one identical glyph.
"""
import math

from PIL import Image, ImageDraw

VOID = (0x0B, 0x07, 0x10)
BONE = (0xED, 0xE6, 0xF2)
EMBER = (0xFF, 0x6A, 0x3D)
AMBER = (0xFF, 0xB2, 0x5E)
GOLD = (0xE8, 0xA3, 0x3D)

SS = 2  # supersample factor -> draw at 2048, save at 1024
SIZE = 1024
SCALE = SIZE / 128.0  # 8.0


def cubic_bezier(p0, p1, p2, p3, n=120):
    pts = []
    for i in range(n + 1):
        t = i / n
        u = 1.0 - t
        x = (u**3) * p0[0] + 3 * (u**2) * t * p1[0] + 3 * u * (t**2) * p2[0] + (t**3) * p3[0]
        y = (u**3) * p0[1] + 3 * (u**2) * t * p1[1] + 3 * u * (t**2) * p2[1] + (t**3) * p3[1]
        pts.append((x * SCALE, y * SCALE))
    return pts


def lerp(c1, c2, t):
    return tuple(int(round(a + (b - a) * t)) for a, b in zip(c1, c2))


def scaled(pts):
    return [(x * SS, y * SS) for x, y in pts]


def draw_smooth_stroke(draw: ImageDraw.ImageDraw, pts, fill, width: int) -> None:
    """Draw a uniformly thick stroke with rounded ends and zero Pillow polyline notches."""
    r = width / 2.0
    for i in range(len(pts) - 1):
        draw.line([pts[i], pts[i + 1]], fill=fill, width=width)
    for x, y in pts:
        draw.ellipse([x - r, y - r, x + r, y + r], fill=fill)


def main() -> None:
    img = Image.new("RGB", (SIZE * SS, SIZE * SS), VOID)
    d = ImageDraw.Draw(img)

    brow = cubic_bezier((10, 48), (30, 12), (98, 12), (118, 48), n=320)
    upper_lid = cubic_bezier((6, 64), (30, 34), (98, 34), (122, 64), n=320)
    lower_lid = cubic_bezier((6, 64), (30, 94), (98, 94), (122, 64), n=320)
    stroke_w = int(round(4.5 * SCALE * SS))

    draw_smooth_stroke(d, scaled(brow), fill=GOLD, width=stroke_w)
    draw_smooth_stroke(d, scaled(upper_lid), fill=BONE, width=stroke_w)
    draw_smooth_stroke(d, scaled(lower_lid), fill=BONE, width=stroke_w)

    cx = 64.0 * SCALE
    cy = 64.0 * SCALE
    iris_r = 22.0 * SCALE
    pupil_r = 8.5 * SCALE
    hx = 57.0 * SCALE
    hy = 57.0 * SCALE
    hr = 3.2 * SCALE

    # Radial gradient highlight centered at (38%, 30%) inside iris bounding box
    gx = cx + (0.38 - 0.5) * 2.0 * iris_r
    gy = cy + (0.30 - 0.5) * 2.0 * iris_r
    max_d = math.hypot(cx - gx, cy - gy) + iris_r
    px = img.load()
    x0 = int(math.floor((cx - iris_r) * SS))
    x1 = int(math.ceil((cx + iris_r) * SS))
    y0 = int(math.floor((cy - iris_r) * SS))
    y1 = int(math.ceil((cy + iris_r) * SS))
    for py in range(y0, y1 + 1):
        for px_i in range(x0, x1 + 1):
            dx = px_i / SS - cx
            dy = py / SS - cy
            if dx * dx + dy * dy <= iris_r * iris_r:
                t = min(1.0, math.hypot(px_i / SS - gx, py / SS - gy) / (iris_r * 1.44))
                px[px_i, py] = lerp(AMBER, EMBER, t)

    d.ellipse(
        [(cx - pupil_r) * SS, (cy - pupil_r) * SS, (cx + pupil_r) * SS, (cy + pupil_r) * SS],
        fill=VOID,
    )
    d.ellipse(
        [(hx - hr) * SS, (hy - hr) * SS, (hx + hr) * SS, (hy + hr) * SS],
        fill=BONE,
    )

    img = img.resize((SIZE, SIZE), Image.LANCZOS)
    out_png = r"C:\Users\ASUS\Desktop\f3nri\horus\brand\horus-bot-avatar.png"
    img.save(out_png, "PNG")
    print("saved", out_png)

    svg = """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128" width="128" height="128" role="img" aria-label="Horus eye">
  <defs>
    <radialGradient id="horus-iris" cx="38%" cy="30%" r="72%">
      <stop offset="0%" stop-color="#FFB25E"/>
      <stop offset="100%" stop-color="#FF6A3D"/>
    </radialGradient>
  </defs>
  <path d="M10 48C30 12 98 12 118 48" fill="none" stroke="#E8A33D" stroke-width="4.5" stroke-linecap="round"/>
  <path d="M6 64C30 34 98 34 122 64" fill="none" stroke="#EDE6F2" stroke-width="4.5" stroke-linecap="round"/>
  <path d="M6 64C30 94 98 94 122 64" fill="none" stroke="#EDE6F2" stroke-width="4.5" stroke-linecap="round"/>
  <circle cx="64" cy="64" r="22" fill="url(#horus-iris)"/>
  <circle cx="64" cy="64" r="8.5" fill="#0B0710"/>
  <circle cx="57" cy="57" r="3.2" fill="#EDE6F2"/>
</svg>
"""
    out_svg = r"C:\Users\ASUS\Desktop\f3nri\horus\brand\horus-eye.svg"
    with open(out_svg, "w", encoding="utf-8") as f:
        f.write(svg)
    print("saved", out_svg)


if __name__ == "__main__":
    main()
