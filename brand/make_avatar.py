#!/usr/bin/env python3
"""Horus bot avatar and canonical Diyafram eye vector generator.

Horus colorway: Ember #FF6A3D, Amber #FFB25E, Gold #E8A33D on Void #0B0710.
Output: horus-bot-avatar.png (1024x1024) + horus-eye.svg (canonical transparent vector).
"""
from PIL import Image, ImageDraw

VOID = (0x0B, 0x07, 0x10)
BONE = (0xED, 0xE6, 0xF2)
EMBER = (0xFF, 0x6A, 0x3D)
AMBER = (0xFF, 0xB2, 0x5E)
GOLD = (0xE8, 0xA3, 0x3D)

SS = 2  # supersample factor -> draw at 2048, save at 1024
SIZE = 1024
SCALE = SIZE / 128.0  # 8.0


def cubic_bezier(p0, p1, p2, p3, n=320):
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
    r = width / 2.0
    for i in range(len(pts) - 1):
        draw.line([pts[i], pts[i + 1]], fill=fill, width=width)
    for x, y in pts:
        draw.ellipse([x - r, y - r, x + r, y + r], fill=fill)


def main() -> None:
    img = Image.new("RGB", (SIZE * SS, SIZE * SS), VOID)
    d = ImageDraw.Draw(img)

    brow = cubic_bezier((22, 40), (40, 16), (88, 16), (106, 40))
    upper_lid = cubic_bezier((10, 64), (34, 30), (94, 30), (118, 64))
    lower_lid = cubic_bezier((10, 64), (34, 98), (94, 98), (118, 64))

    draw_smooth_stroke(d, scaled(brow), fill=GOLD, width=int(round(5.0 * SCALE * SS)))
    draw_smooth_stroke(d, scaled(upper_lid), fill=BONE, width=int(round(5.5 * SCALE * SS)))
    draw_smooth_stroke(d, scaled(lower_lid), fill=BONE, width=int(round(5.5 * SCALE * SS)))

    cx = 64.0 * SCALE
    cy = 64.0 * SCALE
    iris_r = 22.0 * SCALE
    pupil_r = 8.5 * SCALE
    hx = 58.0 * SCALE
    hy = 58.0 * SCALE
    hr = 2.8 * SCALE

    # Diagonal linear gradient (0,0) -> (1,1) across iris bounding box: Amber -> Ember
    px = img.load()
    x0 = int((cx - iris_r) * SS)
    x1 = int((cx + iris_r) * SS)
    y0 = int((cy - iris_r) * SS)
    y1 = int((cy + iris_r) * SS)
    span = 2.0 * iris_r * SS
    for py in range(y0, y1 + 1):
        for px_i in range(x0, x1 + 1):
            dx = px_i / SS - cx
            dy = py / SS - cy
            if dx * dx + dy * dy <= iris_r * iris_r:
                t = max(0.0, min(1.0, ((px_i - x0) + (py - y0)) / (2.0 * span)))
                px[px_i, py] = lerp(AMBER, EMBER, t)

    # Four reticle notches cut cleanly inside the iris (r=22 -> 42..86)
    notch_w = int(round(3.6 * SCALE * SS))
    for p0, p1 in (
        ((64, 42.5), (64, 50)),
        ((64, 78), (64, 85.5)),
        ((42.5, 64), (50, 64)),
        ((78, 64), (85.5, 64)),
    ):
        draw_smooth_stroke(
            d,
            [(p0[0] * SCALE * SS, p0[1] * SCALE * SS), (p1[0] * SCALE * SS, p1[1] * SCALE * SS)],
            fill=VOID,
            width=notch_w,
        )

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
    <linearGradient id="horus-iris" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#FFB25E"/>
      <stop offset="100%" stop-color="#FF6A3D"/>
    </linearGradient>
  </defs>
  <path d="M22 40C40 16 88 16 106 40" fill="none" stroke="#E8A33D" stroke-width="5" stroke-linecap="round"/>
  <path d="M10 64C34 30 94 30 118 64C94 98 34 98 10 64Z" fill="none" stroke="#EDE6F2" stroke-width="5.5" stroke-linejoin="round"/>
  <circle cx="64" cy="64" r="22" fill="url(#horus-iris)"/>
  <path d="M64 42.5V50M64 78V85.5M42.5 64H50M78 64H85.5" stroke="#0B0710" stroke-width="3.6" stroke-linecap="round"/>
  <circle cx="64" cy="64" r="8.5" fill="#0B0710"/>
  <circle cx="58" cy="58" r="2.8" fill="#EDE6F2"/>
</svg>
"""
    out_svg = r"C:\Users\ASUS\Desktop\f3nri\horus\brand\horus-eye.svg"
    with open(out_svg, "w", encoding="utf-8") as f:
        f.write(svg)
    print("saved", out_svg)


if __name__ == "__main__":
    main()
