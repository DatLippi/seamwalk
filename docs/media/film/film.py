"""seamwalk – shared palette, type and drawing helpers for film_devices.py (cinetic-studio, Skia renderer).

On its own it still renders the earlier 20-second film. Scene: scene(t, frame) -> 1080x1920x3 uint8, 60 fps.
Run:  CINETIC_SCRIPTS=<cinetic-studio>/scripts python film.py render out/picture.mp4
"""
import math
import sys
from functools import lru_cache
from pathlib import Path

import numpy as np
import skia

sys.path.insert(0, __import__("os").environ.get("CINETIC_SCRIPTS", str(Path(__file__).resolve().parents[2] / "scripts" / "cinetic")))  # stage.py from cinetic-studio
import stage as st  # noqa: E402

W, H, FPS, SECONDS = 1920, 1080, 60, 20

# Product palette (internal/gui/web/app.css)
BG = 0xFF0F1115
SIDE = 0xFF12151B
SURFACE = 0xFF171A21
BORDER = 0xFF2A2F3A
BORDER2 = 0xFF3A4150
TEXT = 0xFFE8EAF0
DIM = 0xFF8D95A8
ACCENT = 0xFFF5A524
INK = 0xFF14161B
GOOD = 0xFF5FD08A

FONTS = "/usr/share/fonts/noto/"
TF = {k: skia.Typeface.MakeFromFile(FONTS + v) for k, v in {
    "reg": "NotoSans-Regular.ttf", "med": "NotoSans-Medium.ttf", "bold": "NotoSans-Bold.ttf",
    "mono": "NotoSansMono-Regular.ttf", "monom": "NotoSansMono-Medium.ttf"}.items()}


@lru_cache(None)
def font(kind, size):
    f = skia.Font(TF[kind], size)
    f.setSubpixel(True)
    f.setEdging(skia.Font.Edging.kAntiAlias)
    return f


def paint(color, alpha=1.0, stroke=None, blur=0, dash=None):
    p = skia.Paint(AntiAlias=True, Color=color)
    p.setAlphaf(max(0.0, min(1.0, alpha)) * ((color >> 24) & 255) / 255)
    if stroke:
        p.setStyle(skia.Paint.kStroke_Style)
        p.setStrokeWidth(stroke)
        p.setStrokeCap(skia.Paint.kRound_Cap)
    if blur:
        p.setMaskFilter(skia.MaskFilter.MakeBlur(skia.kNormal_BlurStyle, blur))
    if dash:
        p.setPathEffect(skia.DashPathEffect.Make(dash, 0))
    return p


def rrect(x, y, w, h, r):
    return skia.RRect.MakeRectXY(skia.Rect.MakeXYWH(x, y, w, h), r, r)


def text(c, s, x, y, kind, size, color, alpha=1.0, anchor="l"):
    if s.startswith("✓ "):  # the mono face has no check glyph: draw it
        u = size / 15
        chk = skia.Path()
        chk.moveTo(x + 1 * u, y - 5 * u)
        chk.lineTo(x + 4.5 * u, y - 1.5 * u)
        chk.lineTo(x + 11 * u, y - 10 * u)
        c.drawPath(chk, paint(color, alpha, stroke=2 * u))
        return text(c, s[2:], x + font(kind, size).measureText("  "), y, kind, size, color, alpha, anchor)
    f = font(kind, size)
    w = f.measureText(s)
    if anchor == "c":
        x -= w / 2
    elif anchor == "r":
        x -= w
    c.drawString(s, x, y, f, paint(color, alpha))
    return w


ph, trav, arr, mix = st.phase, st.travel, st.arrive, st.mix


def ease(t, a, b):
    return trav(t, a, b, 2.4)


def out_back(t, a, b, k=1.4):
    x = ph(t, a, b) - 1
    return 1 + (k + 1) * x ** 3 + k * x ** 2


# ---------------------------------------------------------------- world layout
SW, SH = 500, 312
SCR = {"machine-b": (120, 384), "machine-a": (710, 384), "laptop": (1300, 384)}
SEAM_BA, SEAM_AL = 665, 1255
LAYOUT = {"machine-b": "de", "machine-a": "de", "laptop": "us"}

# Copy (one sentence broken where an image finishes the thought)
LINES = [
    (0.15, 3.05, "Walk your mouse to the next machine."),
    (3.45, 6.85, "Your keyboard follows."),
    (7.25, 10.35, "Copy here, paste there."),
    (10.7, 13.35, "Send files across."),
    (13.7, 16.45, "Add a machine with a 6-digit code."),
]

# Pointer keys: (t, x, y, screen). Equal x on both sides of a jump = crossing.
PTR = [
    (0.00, 905, 548), (0.80, 1206, 478),      # A -> edge
    (0.82, 1304, 478), (1.55, 1478, 540),     # appears on laptop
    (2.05, 1478, 540), (2.40, 1304, 512),     # back to the seam
    (2.42, 1206, 512), (3.05, 1010, 560),     # on machine-a
    (3.30, 1206, 500), (3.32, 1304, 500),     # cross to laptop for typing
    (3.85, 1430, 568), (6.90, 1430, 568),
    (7.30, 1304, 520), (7.32, 1206, 520),     # back to A to copy
    (7.75, 925, 540), (8.10, 925, 540),
    (8.45, 1206, 500), (8.47, 1304, 500),     # cross with clipboard
    (8.85, 1540, 560), (10.70, 1540, 560),
    (10.95, 1470, 600), (13.75, 1470, 600),
    (14.05, 1304, 560), (14.07, 1206, 560),   # to A for the code
    (14.35, 960, 590), (15.75, 960, 590),
    (16.05, 712, 560), (16.07, 618, 560),     # into the new machine
    (16.45, 420, 545), (17.0, 420, 545),
]
JUMPS = [0.81, 2.41, 3.31, 7.31, 8.46, 14.06, 16.06]
JUMP_SEAM = {0.81: SEAM_AL, 2.41: SEAM_AL, 3.31: SEAM_AL, 7.31: SEAM_AL, 8.46: SEAM_AL,
             14.06: SEAM_AL, 16.06: SEAM_BA}
CLICKS = [3.9, 7.8, 8.95, 14.4]


def pointer(t):
    for (t0, x0, y0), (t1, x1, y1) in zip(PTR, PTR[1:]):
        if t <= t1:
            if t1 - t0 < 0.05:
                return (x0, y0) if t < t1 else (x1, y1)
            p = ease(t, t0, t1)
            return mix(x0, x1, p), mix(y0, y1, p)
    return PTR[-1][1:]


def camera(t):
    """(scale, cx, cy): world point (cx, cy) lands at screen (960, 588)."""
    keys = [
        (0.0, 1.75, 1255, 548), (1.45, 1.75, 1255, 548),
        (2.35, 1.55, 1255, 548), (3.4, 1.55, 1255, 548),
        (4.15, 1.85, 1420, 548), (6.9, 1.85, 1420, 548),
        (7.6, 1.58, 1255, 548), (13.45, 1.58, 1255, 548),
        (14.35, 1.08, 960, 548), (17.0, 1.08, 960, 548),
    ]
    for (t0, s0, x0, y0), (t1, s1, x1, y1) in zip(keys, keys[1:]):
        if t <= t1:
            p = ease(t, t0, t1)
            return st.zoom(s0, s1, p), mix(x0, x1, p), mix(y0, y1, p)
    return keys[-1][1:]


# ---------------------------------------------------------------- drawing
def draw_cursor(c, x, y, s=1.0, alpha=1.0):
    p = skia.Path()
    pts = [(0, 0), (0, 22), (5.5, 17), (9.5, 26), (13, 24.5), (9, 16), (16, 16)]
    p.moveTo(x + pts[0][0] * s, y + pts[0][1] * s)
    for px, py in pts[1:]:
        p.lineTo(x + px * s, y + py * s)
    p.close()
    c.drawPath(p, paint(0xFF000000, .35 * alpha, blur=2.5))
    c.drawPath(p, paint(0xFFFFFFFF, alpha))
    c.drawPath(p, paint(INK, alpha, stroke=1.4 * s))


def window(c, x, y, w, h, title, alpha=1.0):
    c.drawRRect(rrect(x, y, w, h, 7), paint(SURFACE, alpha))
    c.drawRRect(rrect(x, y, w, h, 7), paint(BORDER, alpha, stroke=1))
    for i, col in enumerate((0xFFF26D6D, 0xFFF5A524, 0xFF5FD08A)):
        c.drawCircle(x + 13 + i * 12, y + 12, 3.4, paint(col, .55 * alpha))
    text(c, title, x + w / 2, y + 16, "reg", 11, DIM, alpha, "c")
    c.drawLine(x, y + 24, x + w, y + 24, paint(BORDER, alpha, stroke=1))


def photo(c, x, y, w, h, alpha=1.0):
    """Original example picture: dusk over water."""
    r = skia.Rect.MakeXYWH(x, y, w, h)
    sh = skia.GradientShader.MakeLinear([(x, y), (x, y + h)],
                                        [0xFF2B3A67, 0xFFB5577A, 0xFFF5A524])
    p = skia.Paint(AntiAlias=True, Shader=sh)
    p.setAlphaf(alpha)
    c.save()
    c.clipRRect(rrect(x, y, w, h, 5), True)
    c.drawRect(r, p)
    c.drawCircle(x + w * .66, y + h * .58, h * .2, paint(0xFFFFE3A3, .95 * alpha))
    c.drawRect(skia.Rect.MakeXYWH(x, y + h * .68, w, h * .32), paint(0xFF1C2647, .92 * alpha))
    for i in range(4):
        yy = y + h * (.73 + i * .06)
        c.drawLine(x + w * (.55 - i * .03), yy, x + w * (.77 + i * .03), yy,
                   paint(0xFFFFD27A, (.6 - i * .12) * alpha, stroke=1.6))
    c.restore()


def screen(c, name, t, alpha=1.0, glow=0.0):
    x, y = SCR[name]
    c.drawRRect(rrect(x - 9, y - 9, SW + 18, SH + 18, 14), paint(0xFF1B1E26, alpha))
    c.drawRRect(rrect(x - 9, y - 9, SW + 18, SH + 18, 14), paint(BORDER2, alpha, stroke=1.2))
    c.drawRRect(rrect(x, y, SW, SH, 5), paint(SIDE, alpha))
    if name == "laptop":
        base = skia.Path()
        base.moveTo(x - 40, y + SH + 22)
        base.lineTo(x + SW + 40, y + SH + 22)
        base.lineTo(x + SW + 20, y + SH + 34)
        base.lineTo(x - 20, y + SH + 34)
        base.close()
        c.drawPath(base, paint(0xFF232733, alpha))
    else:
        c.drawRect(skia.Rect.MakeXYWH(x + SW / 2 - 28, y + SH + 9, 56, 22), paint(0xFF1B1E26, alpha))
        c.drawRRect(rrect(x + SW / 2 - 70, y + SH + 29, 140, 8, 4), paint(0xFF232733, alpha))
    # top bar
    c.drawRect(skia.Rect.MakeXYWH(x, y, SW, 20), paint(0xFF0B0D11, alpha))
    for i in range(4):
        c.drawCircle(x + 14 + i * 13, y + 10, 3, paint(ACCENT if i == 0 else 0xFF3A4150, alpha))
    hot = arr(t, 5.55, 5.75) * (1 - ph(t, 6.75, 7.0)) if name in ("machine-a", "laptop") else 0
    c.drawRRect(rrect(x + SW - 92, y + 3, 30, 14, 4), paint(BORDER2, alpha))
    if hot:
        c.drawRRect(rrect(x + SW - 92, y + 3, 30, 14, 4), paint(ACCENT, alpha * hot))
        c.drawRRect(rrect(x + SW - 96, y - 1, 38, 22, 6), paint(ACCENT, alpha * hot * .8, stroke=1.5))
    text(c, LAYOUT[name].upper(), x + SW - 77, y + 14, "monom", 10, TEXT, alpha, "c")
    text(c, "12:04", x + SW - 12, y + 14.5, "mono", 10.5, DIM, alpha, "r")
    text(c, name, x + SW / 2, y + SH + 70 + (14 if name == "laptop" else 0) - 8,
         "mono", 17, DIM, alpha, "c")


def seam(c, x, alpha, glow, solid=0.0, grow=1.0):
    y0, y1 = 360, 724
    y1 = y0 + (y1 - y0) * grow
    if glow > 0:
        c.drawLine(x, y0, x, y1, paint(ACCENT, .85 * glow, stroke=10, blur=14))
        c.drawLine(x, y0, x, y1, paint(0xFFFFE3A3, glow, stroke=3))
    c.drawLine(x, y0, x, y1, paint(ACCENT, alpha * (1 - solid), stroke=3, dash=[10, 12]))
    if solid:
        c.drawLine(x, y0, x, y1, paint(ACCENT, alpha * solid, stroke=3))


def jump_glow(t, seam_x):
    g = 0.0
    for j in JUMPS:
        if JUMP_SEAM[j] == seam_x and j - 0.03 <= t:
            d = t - j
            g = max(g, (d + 0.03) / 0.03 if d < 0 else math.exp(-d / 0.16))
    return min(1.0, g)


def type_out(s, t, a, rate=15):
    n = int(max(0, (t - a) * rate))
    return s[:n], n < len(s) and t >= a


# ---------------------------------------------------------------- screen contents
TYPED = "Crème brûlée in Zürich – 20 €"  # german-ok: place name; accents show that the keyboard layout travels
CODE = "481207"


def contents(c, t, frame):
    ax, ay = SCR["machine-a"]
    lx, ly = SCR["laptop"]
    bx, by = SCR["machine-b"]

    # machine-a: photo viewer (copy source), then terminal for pairing
    c.save()
    c.clipRect(skia.Rect.MakeXYWH(ax, ay + 20, SW, SH - 20))
    va = 1 - ph(t, 13.6, 13.9)
    if va > 0:
        window(c, ax + 26, ay + 40, 300, 236, "Photos – evening.jpg", va)
        photo(c, ax + 40, ay + 76, 272, 186, va)
        if 7.72 <= t < 13.6:  # selection after the click
            k = arr(t, 7.72, 7.9)
            c.drawRRect(rrect(ax + 36, ay + 72, 280, 194, 7), paint(ACCENT, k * va, stroke=2.5))
        if 7.9 <= t < 8.75:
            k = arr(t, 7.9, 8.05) * (1 - ph(t, 8.5, 8.75))
            c.drawRRect(rrect(ax + 120, ay + 274 - 6, 110, 26, 6), paint(INK, .92 * k))
            text(c, "Ctrl + C", ax + 175, ay + 286, "monom", 13, ACCENT, k, "c")
        window(c, ax + 342, ay + 40, 140, 236, "Notes", va)
        for i in range(7):
            c.drawRRect(rrect(ax + 356, ay + 76 + i * 24, 112 - (i * 17) % 50, 7, 3.5),
                        paint(BORDER2, va))
    if t >= 13.75:
        vb = arr(t, 13.75, 14.05)
        window(c, ax + 40, ay + 46, 420, 230, "Terminal", vb)
        text(c, "$ seamwalk pair machine-b", ax + 58, ay + 98, "mono", 15, TEXT, vb)
        if t >= 14.45:
            text(c, "Code from machine-b:", ax + 58, ay + 132, "mono", 15, DIM, vb)
            n = min(6, int(max(0, (t - 14.55) / 0.15)))
            s = CODE[:n]
            text(c, s[:3] + (" " + s[3:] if n > 3 else ""), ax + 252, ay + 132, "monom", 15, ACCENT, vb)
        if t >= 15.5:
            k = arr(t, 15.5, 15.7)
            text(c, "✓ paired – left: machine-b", ax + 58, ay + 168, "mono", 15, GOOD, k)
    c.restore()

    # laptop: editor (typing), document (paste), terminal (send)
    c.save()
    c.clipRect(skia.Rect.MakeXYWH(lx, ly + 20, SW, SH - 20))
    window(c, lx + 30, ly + 38, 440, 250, "note.txt – Editor")
    s, caret = type_out(TYPED, t, 4.05, 9.5)
    text(c, s, lx + 52, ly + 102, "mono", 24, TEXT)
    w = font("mono", 24).measureText(s)
    if 3.9 <= t < 10.6 and (int(t * 2.2) % 2 == 0 or caret):
        c.drawRect(skia.Rect.MakeXYWH(lx + 53 + w, ly + 80, 2, 28), paint(ACCENT))
    if t >= 8.95:  # pasted picture grows from the pointer
        k = out_back(t, 8.95, 9.35, 1.1)
        px, py = lx + 52, ly + 120
        sx, sy = 1540, 560
        ww, hh = 230 * k, 150 * k
        photo(c, mix(sx, px, ph(t, 8.95, 9.2)), mix(sy, py, ph(t, 8.95, 9.2)), max(4, ww), max(4, hh))
        if t < 9.7:
            kk = arr(t, 8.95, 9.05) * (1 - ph(t, 9.4, 9.7))
            c.drawRRect(rrect(lx + 300, ly + 248, 110, 26, 6), paint(INK, .92 * kk))
            text(c, "Ctrl + V", lx + 355, ly + 266, "monom", 13, ACCENT, kk, "c")
    if t >= 10.75:
        k = arr(t, 10.75, 11.05)
        c.drawRRect(rrect(lx + 18, ly + 150 + 80 * (1 - k), 464, 150, 7), paint(0xFF0B0D11, .97 * k))
        c.drawRRect(rrect(lx + 18, ly + 150 + 80 * (1 - k), 464, 150, 7), paint(BORDER2, k, stroke=1))
        cmd = "$ seamwalk send holiday.jpg --to machine-a"
        s, caret = type_out(cmd, t, 10.95, 46)
        text(c, s, lx + 34, ly + 186 + 80 * (1 - k), "mono", 14, TEXT, k)
        if t >= 12.75:
            text(c, "✓ holiday.jpg → machine-a  (2.4 MB)", lx + 34, ly + 214, "mono", 14, GOOD,
                 arr(t, 12.75, 12.95))
    c.restore()

    # machine-a receives the file
    if t >= 12.36 and t < 13.9:
        k = arr(t, 12.36, 12.5) * (1 - ph(t, 13.6, 13.9))
        c.save()
        c.clipRect(skia.Rect.MakeXYWH(ax, ay + 20, SW, SH - 20))
        c.drawRRect(rrect(ax + 150, ay + 196, 330, 92, 8), paint(0xFF1F232C, .98 * k))
        c.drawRRect(rrect(ax + 150, ay + 196, 330, 92, 8), paint(ACCENT, k, stroke=1.5))
        text(c, "~/Downloads/seamwalk/", ax + 166, ay + 222, "mono", 13, DIM, k)
        text(c, "holiday.jpg", ax + 166, ay + 250, "med", 16, TEXT, k)
        prog = ph(t, 12.4, 12.75)
        c.drawRRect(rrect(ax + 166, ay + 264, 298, 6, 3), paint(BORDER2, k))
        c.drawRRect(rrect(ax + 166, ay + 264, 298 * prog, 6, 3), paint(GOOD if prog >= 1 else ACCENT, k))
        c.restore()

    # machine-b: big pairing code
    if t >= 13.5:
        c.save()
        c.clipRect(skia.Rect.MakeXYWH(bx, by + 20, SW, SH - 20))
        k = 1 - ph(t, 15.55, 15.85)
        text(c, "seamwalk pair", bx + SW / 2, by + 92, "mono", 15, DIM, k, "c")
        for i, d in enumerate(CODE):
            a0 = 13.95 + i * 0.06
            if t >= a0:
                kk = arr(t, a0, a0 + 0.18)
                xx = bx + 98 + i * 54 + (24 if i > 2 else 0)
                text(c, d, xx, by + 196 + 18 * (1 - kk), "med", 64, ACCENT, kk * k, "c")
        text(c, "valid 2:00 · 192.0.2.20", bx + SW / 2, by + 246, "mono", 13, DIM, k, "c")
        if t >= 15.6:
            kk = arr(t, 15.6, 15.85)
            window(c, bx + 60, by + 60, 380, 200, "Terminal", kk)
            text(c, "✓ paired – right: machine-a", bx + 80, by + 122, "mono", 15, GOOD, kk)
        c.restore()


def flying_file(c, t):
    """File card travels laptop -> machine-a across the seam (artistic visualization)."""
    if not 11.98 <= t < 12.5:
        return
    p = ease(t, 11.98, 12.43)
    x = mix(1420, 1000, p)
    y = mix(568, 560, p) - math.sin(p * math.pi) * 60
    a = arr(t, 11.98, 12.06) * (1 - ph(t, 12.36, 12.5))
    for g in range(5, 0, -1):  # directional streak
        xx = x + g * 18 * (1 - p) * 1.0
        c.drawRRect(rrect(xx - 46, y - 30, 92, 60, 8), paint(ACCENT, .07 * a))
    c.drawRRect(rrect(x - 46, y - 30, 92, 60, 8), paint(0xFF1F232C, a))
    c.drawRRect(rrect(x - 46, y - 30, 92, 60, 8), paint(ACCENT, a, stroke=1.6))
    photo(c, x - 38, y - 22, 26, 26, a)
    text(c, "holiday", x - 6, y - 4, "med", 12, TEXT, a)
    text(c, ".jpg", x - 6, y + 12, "mono", 11, DIM, a)


def clipboard_badge(c, t, x, y):
    if 8.05 <= t < 8.97:
        k = arr(t, 8.05, 8.2) * (1 - ph(t, 8.9, 8.97))
        photo(c, x + 18, y + 22, 44, 30, k)
        c.drawRRect(rrect(x + 18, y + 22, 44, 30, 5), paint(ACCENT, k, stroke=1.5))


def click_ring(c, t, x, y):
    for a in CLICKS:
        if a <= t < a + 0.35:
            k = ph(t, a, a + 0.35)
            c.drawCircle(x + 1, y + 1, 6 + 22 * arr(t, a, a + 0.35), paint(ACCENT, (1 - k) * .9, stroke=2))


# ---------------------------------------------------------------- headline
def headline(c, t):
    y = 150
    for a, b, s in LINES:
        if a - 0.2 <= t < b + 0.25:
            k_in = arr(t, a, a + 0.22)
            k_out = 1 - ph(t, b, b + 0.18)
            k = k_in * k_out
            dy = 14 * (1 - k_in) - 10 * (1 - k_out)
            f = font("med", 64)
            w = f.measureText(s)
            p = paint(TEXT, k)
            if k_in < 1:
                p.setMaskFilter(skia.MaskFilter.MakeBlur(skia.kNormal_BlurStyle, 6 * (1 - k_in) + 0.01))
            c.drawString(s, 960 - w / 2, y + dy, f, p)


# ---------------------------------------------------------------- finale: collapse into the mark
ICON_S = 3.3
ICON_X, ICON_Y = 0, 0  # computed in finale()


def world_to_screen(t, x, y):
    s, cx, cy = camera(t)
    return 960 + (x - cx) * s, 588 + (y - cy) * s


def finale(c, t):
    m = ease(t, 16.75, 17.65)        # morph
    wm = arr(t, 17.35, 17.95)        # wordmark
    tg = arr(t, 17.7, 18.2)          # tagline
    fw = font("bold", 118)
    word_w = fw.measureText("seamwalk")
    icon = 64 * ICON_S
    gap = 46
    total = icon + gap + word_w
    gx = 960 - total / 2
    gy = 540 - icon / 2 - 10
    # sources (screen space at t)
    ax0, ay0 = world_to_screen(t, *SCR["machine-a"])
    lx0, ly0 = world_to_screen(t, *SCR["laptop"])
    s = camera(t)[0]
    srcA = (ax0, ay0, SW * s, SH * s, 5 * s)
    srcL = (lx0, ly0, SW * s, SH * s, 5 * s)
    dstA = (gx + 3 * ICON_S, gy + 14 * ICON_S, 25 * ICON_S, 36 * ICON_S, 6 * ICON_S)
    dstL = (gx + 36 * ICON_S, gy + 14 * ICON_S, 25 * ICON_S, 36 * ICON_S, 6 * ICON_S)
    for src, dst, fill in ((srcA, dstA, 1.0), (srcL, dstL, .45)):
        x, y, w, h, r = (mix(a, b, m) for a, b in zip(src, dst))
        c.drawRRect(rrect(x, y, w, h, r), paint(SIDE, 1 - m))
        c.drawRRect(rrect(x, y, w, h, r), paint(ACCENT, mix(.85, fill, ph(m, .3, 1.0)) * arr(m, 0, .22)))
        c.drawRRect(rrect(x, y, w, h, r), paint(BORDER2, 1 - m, stroke=1.2))
    sx0, _ = world_to_screen(t, SEAM_AL, 0)
    _, sy0 = world_to_screen(t, 0, 360)
    _, sy1 = world_to_screen(t, 0, 724)
    sx = mix(sx0, gx + 32 * ICON_S, m)
    y0 = mix(sy0, gy + 8 * ICON_S, m)
    y1 = mix(sy1, gy + 56 * ICON_S, m)
    d = mix(10 * s, 4 * ICON_S, m), mix(12 * s, 5 * ICON_S, m)
    c.drawLine(sx, y0, sx, y1, paint(ACCENT, 1, stroke=mix(3 * s, 3 * ICON_S, m), dash=list(d)))
    # pointer becomes the play triangle
    px, py = world_to_screen(t, *pointer(t))
    tri = skia.Path()
    tip = [(20, 26), (29, 32), (20, 38)]
    cur = [(0, 0), (16, 16), (0, 22)]
    for i, ((ux, uy), (vx, vy)) in enumerate(zip(cur, tip)):
        X = mix(px + ux * s, gx + vx * ICON_S, m)
        Y = mix(py + uy * s, gy + vy * ICON_S, m)
        (tri.moveTo if i == 0 else tri.lineTo)(X, Y)
    tri.close()
    if m < 1:
        c.drawPath(tri, paint(0xFFFFFFFF, 1 - m))
    c.drawPath(tri, paint(INK, m))
    # wordmark rises out of the icon edge
    if wm > 0:
        c.save()
        c.clipRect(skia.Rect.MakeXYWH(gx + icon + 10, 0, W, H))
        c.drawString("seamwalk", gx + icon + gap - 60 * (1 - wm), gy + icon / 2 + 40, fw, paint(TEXT, wm))
        c.restore()
    if tg > 0:
        line = "Mouse, keyboard, clipboard and files across Linux machines"
        text(c, line, 960, gy + icon + 84 + 10 * (1 - tg), "reg", 34, DIM, tg, "c")


# ---------------------------------------------------------------- scene
_surface = skia.Surface(W, H)


def scene(t, frame):
    c = _surface.getCanvas()
    c.clear(BG)
    # soft vignette
    sh = skia.GradientShader.MakeRadial((960, 600), 1100, [0xFF161A22, 0xFF0B0D11])
    c.drawPaint(skia.Paint(Shader=sh))

    if t < 16.75:
        s, cx, cy = camera(t)
        c.save()
        c.translate(960, 588)
        c.scale(s, s)
        c.translate(-cx, -cy)
        b_in = arr(t, 13.45, 14.25)
        b_on = mix(0.38, 1.0, arr(t, 15.45, 15.9))
        if b_in > 0:
            c.save()
            c.translate(-160 * (1 - b_in), 0)
            screen(c, "machine-b", t, b_in * b_on)
            c.restore()
        screen(c, "machine-a", t)
        screen(c, "laptop", t)
        contents(c, t, frame)
        seam(c, SEAM_AL, 1.0, jump_glow(t, SEAM_AL))
        if t >= 15.45:
            seam(c, SEAM_BA, 1.0, max(jump_glow(t, SEAM_BA), (1 - ph(t, 15.85, 16.2)) * 0.9),
                 grow=ease(t, 15.45, 15.85))
        flying_file(c, t)
        x, y = pointer(t)
        click_ring(c, t, x, y)
        clipboard_badge(c, t, x, y)
        draw_cursor(c, x, y)
        c.restore()
    else:
        # fade the outer machine while the pair collapses into the mark
        k = 1 - ph(t, 16.75, 17.15)
        if k > 0:
            s, cx, cy = camera(t)
            c.save()
            c.translate(960, 588)
            c.scale(s, s)
            c.translate(-cx, -cy)
            c.save()
            c.translate(-220 * (1 - k), 0)
            screen(c, "machine-b", t, k)
            c.restore()
            seam(c, SEAM_BA, k, 0)
            c.restore()
        finale(c, t)
        k2 = 1 - ph(t, 16.75, 16.98)
        if k2 > 0:
            s, cx, cy = camera(t)
            c.saveLayerAlpha(None, int(255 * k2))
            c.translate(960, 588)
            c.scale(s, s)
            c.translate(-cx, -cy)
            screen(c, "machine-a", t)
            screen(c, "laptop", t)
            contents(c, t, frame)
            c.restore()
    headline(c, t)
    img = _surface.makeImageSnapshot()
    return img.toarray(colorType=skia.kRGBA_8888_ColorType)[:, :, :3].copy()


def samples(t):
    fast = any(abs(t - j) < 0.25 for j in JUMPS) or 16.7 < t < 17.7 or 11.95 < t < 12.5
    return 3 if fast else 1


if __name__ == "__main__":
    cmd = sys.argv[1]
    if cmd == "still":
        import cv2
        out = Path("out")
        out.mkdir(exist_ok=True)
        for v in sys.argv[2:]:
            t = float(v)
            cv2.imwrite(str(out / f"still-{t:05.2f}.png"), scene(t, round(t * FPS))[:, :, ::-1])
    elif cmd == "sheet":
        import cv2
        ts = [float(v) for v in sys.argv[2:]] or [i * 0.5 for i in range(40)]
        tiles = [cv2.resize(scene(t, round(t * FPS)), (480, 270)) for t in ts]
        while len(tiles) % 5:
            tiles.append(np.zeros_like(tiles[0]))
        rows = [np.hstack(tiles[i:i + 5]) for i in range(0, len(tiles), 5)]
        Path("out").mkdir(exist_ok=True)
        cv2.imwrite("out/sheet.png", np.vstack(rows)[:, :, ::-1])
    elif cmd == "render":
        start = int(sys.argv[3]) if len(sys.argv) > 3 else 0
        stop = int(sys.argv[4]) if len(sys.argv) > 4 else None
        st.render(scene, sys.argv[2], SECONDS, fps=FPS, samples=samples, threads=6,
                  start=start, stop=stop)
