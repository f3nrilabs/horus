#!/usr/bin/env python3
"""Horus bot avatar: flat geometric all-seeing eye sigil.

Horus colorway: Ember #FF6A3D, Amber #FFB25E, Gold #E8A33D on Void #0B0710.
Output: horus-bot-avatar.png (1024x1024) + horus-eye.svg (canonical vector).

Drawn at 2048 and downscaled for clean edges. Same geometry feeds the SVG.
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
CX, CY = SIZE / 2, SIZE / 2

# --- geometry (all in 1024-space, scaled by SS at draw time) ---
A = 340.0   # eye half-width  (tips at +/-A)
B = 200.0   # eye half-height (apexes at +/-B)
K = (A * A - B * B) / (2 * B)   # vesica circle center offset
R = K + B                      # vesica circle radius

IRIS_R = 150.0   # iris radius
PUPIL_R = 62.0
GOLD_ARC_R = 435.0  # gold crest arc above the eye


def lerp(c1, c2, t):
    return tuple(int(round(a + (b - a) * t)) for a, b in zip(c1, c2))


def upper_lid_points(n=120):
    """Circle center (0, +K), radius R; arc through (-A,0),(0,-B),(A,0)."""
    pts = []
    a0 = math.atan2(-K, -A)   # angle to left tip
    a1 = math.atan2(-K, A)    # angle to right tip
    if a1 < a0:
        a1 += 2 * math.pi
    for i in range(n + 1):
        t = a0 + (a1 - a0) * i / n
        pts.append((CX + R * math.cos(t), CY + K + R * math.sin(t)))
    return pts


def lower_lid_points(n=120):
    """Circle center (0, -K), radius R; arc through (-A,0),(0,+B),(A,0)."""
    pts = []
    a0 = math.atan2(K, -A)
    a1 = math.atan2(K, A)
    if a1 < a0:
        a1 += 2 * math.pi
    # lower half of that circle: sweep the long way through (0,+B)
    if a1 - a0 < math.pi:
        a0, a1 = a1, a0 + 2 * math.pi
    for i in range(n + 1):
        t = a0 + (a1 - a0) * i / n
        pts.append((CX + R * math.cos(t), CY - K + R * math.sin(t)))
    return pts


def gold_arc_points(a0_deg, a1_deg, n=120):
    pts = []
    for i in range(n + 1):
        t = math.radians(a0_deg + (a1_deg - a0_deg) * i / n)
        pts.append((CX + GOLD_ARC_R * math.cos(t), CY + GOLD_ARC_R * math.sin(t)))
    return pts


def scaled(pts):
    return [(x * SS, y * SS) for x, y in pts]


def main() -> None:
    img = Image.new("RGB", (SIZE * SS, SIZE * SS), VOID)
    d = ImageDraw.Draw(img)

    # gold crest arc above the eye (leaves gaps at the sides -> arc, not ring)
    d.line(scaled(gold_arc_points(-155, -25)), fill=GOLD, width=10 * SS, joint="curve")

    # lids, bone, thin and sharp
    for pts in (upper_lid_points(), lower_lid_points()):
        d.line(scaled(pts), fill=BONE, width=9 * SS, joint="curve")

    # iris: concentric-circles gradient, amber core -> ember rim
    steps = 80
    for i in range(steps, 0, -1):
        r = IRIS_R * i / steps
        col = lerp(AMBER, EMBER, 1 - i / steps)  # i=steps -> center-ish
        # i small -> outer rim. col: outer=EMBER, inner=AMBER
        col = lerp(EMBER, AMBER, i / steps)
        bbox = [ (CX - r) * SS, (CY - r) * SS, (CX + r) * SS, (CY + r) * SS ]
        d.ellipse(bbox, fill=col)

    # pupil + a single bone highlight
    d.ellipse(
        [(CX - PUPIL_R) * SS, (CY - PUPIL_R) * SS, (CX + PUPIL_R) * SS, (CY + PUPIL_R) * SS],
        fill=VOID,
    )
    hr = 24
    hx, hy = CX - 46, CY - 46
    d.ellipse([(hx - hr) * SS, (hy - hr) * SS, (hx + hr) * SS, (hy + hr) * SS], fill=BONE)

    img = img.resize((SIZE, SIZE), Image.LANCZOS)
    out_png = r"C:\Users\ASUS\Desktop\f3nri\horus\brand\horus-bot-avatar.png"
    img.save(out_png, "PNG")
    print("saved", out_png)

    # canonical SVG with the same geometry
    def path_of(pts):
        s = f"M {pts[0][0]:.2f} {pts[0][1]:.2f} " + " ".join(f"L {x:.2f} {y:.2f}" for x, y in pts[1:])
        return s + " Z"

    svg_parts = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {SIZE} {SIZE}">',
        f'<rect width="{SIZE}" height="{SIZE}" fill="#0B0710"/>',
    ]
    for pts, col, w in (
        (gold_arc_points(-155, -25), "#E8A33D", 10),
        (upper_lid_points(), "#EDE6F2", 9),
        (lower_lid_points(), "#EDE6F2", 9),
    ):
        svg_parts.append(
            f'<path d="{path_of(pts)}" fill="none" stroke="{col}" '
            f'stroke-width="{w}" stroke-linecap="round" stroke-linejoin="round"/>'
        )
    # iris gradient + pupil via SVG defs
    svg_parts += [
        "<defs><radialGradient id='iris'>",
        '<stop offset="0%" stop-color="#FFB25E"/><stop offset="100%" stop-color="#FF6A3D"/>',
        "</radialGradient></defs>",
        f'<circle cx="{CX}" cy="{CY}" r="{IRIS_R}" fill="url(#iris)"/>',
        f'<circle cx="{CX}" cy="{CY}" r="{PUPIL_R}" fill="#0B0710"/>',
        f'<circle cx="{CX - 46}" cy="{CY - 46}" r="24" fill="#EDE6F2"/>',
        "</svg>",
    ]
    out_svg = r"C:\Users\ASUS\Desktop\f3nri\horus\brand\horus-eye.svg"
    with open(out_svg, "w", encoding="utf-8") as f:
        f.write("\n".join(svg_parts))
    print("saved", out_svg)


if __name__ == "__main__":
    main()
