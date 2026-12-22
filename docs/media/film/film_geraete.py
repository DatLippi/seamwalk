"""seamwalk – device variant: a desk with a notebook, a desktop (keyboard + mouse) and a laptop.

The desktop's own mouse and keyboard drive all three machines. Same palette and type as film.py.
Run:  scripts/film/render.sh   (work project; stills: scripts/film/render.sh still 3.0)
      or: CINETIC_SCRIPTS=… MUSIC_DIR=… python film_geraete.py render picture.mp4, then audio_geraete.py
"""
import math
import sys
from pathlib import Path

import numpy as np
import skia

import film as F
from film import (ACCENT, BG, BORDER, BORDER2, DIM, GOOD, INK, SIDE, SURFACE, TEXT, arr, draw_cursor, ease,
                  font, mix, paint, ph, photo, rrect, st, text, window)

W, H, FPS, SECONDS = 1920, 1080, 60, 20

# ---------------------------------------------------------------- world: screens (x, y, w, h) and names
DEV = {
    "notebook": (190, 499, 340, 212),     # 13-inch, silver, slim
    "desktop": (650, 300, 620, 388),
    "laptop": (1390, 386, 520, 325),      # 17-inch, dark, chunky
}
VIRT = (440, 275)        # laptop screens are drawn at this size and scaled to their real size
SIZE = {"notebook": "13\u2033", "laptop": "17\u2033"}
LAYOUT = {"notebook": "de", "desktop": "de", "laptop": "us"}
DESK_Y = 772
SEAMS = {("notebook", "desktop"): 590, ("desktop", "laptop"): 1330}

# pointer keys: (t, device, u, v) – u/v are 0..1 inside the screen; a device change = crossing
PTR = [
    (0.00, "desktop", .52, .55), (0.85, "desktop", .995, .42),
    (0.87, "laptop", .005, .42), (1.55, "laptop", .40, .55),
    (1.95, "laptop", .40, .55), (2.25, "laptop", .005, .50),
    (2.27, "desktop", .995, .50), (2.75, "desktop", .005, .52),
    (2.77, "notebook", .995, .52), (3.35, "notebook", .55, .58),
    (3.75, "notebook", .995, .55), (3.77, "desktop", .005, .55),     # back across to the laptop
    (4.15, "desktop", .995, .55), (4.17, "laptop", .005, .55),
    (4.55, "laptop", .30, .62), (6.95, "laptop", .30, .62),
    (7.3, "laptop", .118, .335), (7.6, "laptop", .118, .335),           # to the first checkbox
    (7.85, "laptop", .005, .50), (7.87, "desktop", .995, .50),     # to the photo on the desktop
    (8.25, "desktop", .30, .52), (8.75, "desktop", .30, .52),
    (9.15, "desktop", .005, .55), (9.17, "notebook", .995, .55),   # carry the clipboard two machines over
    (9.55, "notebook", .45, .52), (11.3, "notebook", .45, .52),
    (11.5, "notebook", .55, .70), (13.85, "notebook", .55, .70),
    (14.2, "notebook", .995, .62), (14.22, "desktop", .005, .62),     # walk over to the file
    (14.6, "desktop", .995, .60), (14.62, "laptop", .005, .60),
    (14.95, "laptop", .45, .69), (15.4, "laptop", .45, .69),
]
CLICKS = [4.6, 7.42, 8.3, 9.6, 15.0]
COPY_T, PASTE_T = 8.55, 9.75


def pointer(t):
    for (t0, d0, u0, v0), (t1, d1, u1, v1) in zip(PTR, PTR[1:]):
        if t <= t1:
            if d0 != d1:
                return (d0, u0, v0) if t < t1 else (d1, u1, v1)
            p = ease(t, t0, t1)
            return d0, mix(u0, u1, p), mix(v0, v1, p)
    return PTR[-1][1:]


def crossings():
    out = []
    for (t0, d0, *_), (t1, d1, *_r) in zip(PTR, PTR[1:]):
        if d0 != d1:
            key = (d0, d1) if (d0, d1) in SEAMS else (d1, d0)
            out.append((t1, SEAMS[key]))
    return out


CROSS = crossings()

# ---------------------------------------------------------------- beat grid
# The film is cut to the music. TRACK picks the track: file, tempo, and the second in the track that lands on
# the logo (a drop or a phrase start). Every event below (crossings, clicks, copy/paste, file transfer, logo,
# bell) moves onto the nearest grid step of that track; the picture plays film time through a piecewise-linear
# map, so the length follows the grid. Grid step: the beat, halved until it is at most 0.4 s.
MUSIC_DIR = __import__("os").environ.get("MUSIC_DIR", "assets/imported/music")
TRACKS = {
    # "Purring Techno Cat C Hardcore", Anahí Clemens, CC BY 4.0; its second drop hits the logo
    "techno-cat": (f"{MUSIC_DIR}/techno-cat.mp3", 240.2, 36.074),
    # own tracks, Music generated with Google Flow Music (Lyria 4);
    # first beats measured at 0.035 s and 0.27 s. Lofi: the groove runs bars 5–16, the logo lands on bar 17 where
    # the track falls quiet (break). Deep House: logo on bar 21.
    "ai-lofi": (f"{MUSIC_DIR}/ai-lofi.m4a", 88.0, 0.035 + 64 * 60 / 88),
    "ai-deep-house": (f"{MUSIC_DIR}/ai-deep-house.m4a", 120.0, 0.27 + 80 * 60 / 120),
}
TRACK = __import__("os").environ.get("TRACK", "ai-lofi")
MUSIC_FILE, BPM, MUSIC_CARD = TRACKS[TRACK]
BEAT = 60 / BPM
STEP = BEAT
while STEP > .4:
    STEP /= 2
# Timeline (output seconds). The action (film 0–15.4) plays until LOGO_OUT, the logo reveal (15.4–17) REVEAL× slower;
# from GUI_IN the real interface is shown (three pages, clicks on PAGE_CLICKS); at CARD_OUT the end card with the
# logo, which is where the track's MUSIC_CARD second lands (lofi: bar 17, where it falls quiet); END_OUT ends it.
# Pointer moves stretch by MOVE only; pauses and typing take the rest of the action's time. All on the beat grid.
BAR = 4 * BEAT
CARD_OUT = 35.45
LOGO_OUT = CARD_OUT - round(10.9 / BAR) * BAR
GUI_IN = LOGO_OUT + round(2.0 / BEAT) * BEAT
PAGE_CLICKS = [GUI_IN + round(2.75 / BEAT) * BEAT]
PAGE_CLICKS.append(PAGE_CLICKS[0] + round(2.75 / BEAT) * BEAT)
END_OUT = CARD_OUT + round(5.45 / BAR) * BAR
MOVE, REVEAL = 1.35, 1.25
MUSIC_START = MUSIC_CARD - CARD_OUT     # second in the track at film start
_EVENTS = sorted({t for t, _ in CROSS} | set(CLICKS) | {COPY_T, PASTE_T, 12.45, 13.35, 15.4, 16.16})


def _base_map():
    """Unsnapped film→out map: stretch pauses more than pointer moves."""
    knots = sorted({t for t, *_ in PTR if t < 15.4} | {0.0, 15.4})
    moving = [pointer(a) != pointer(b) for a, b in zip(knots, knots[1:])]
    dur = np.diff(knots)
    rest = (LOGO_OUT - MOVE * dur[moving].sum()) / dur[np.logical_not(moving)].sum()
    out = np.concatenate([[0.0], np.cumsum(dur * np.where(moving, MOVE, rest))])
    film = np.array(knots + [17.0, 20.0])
    out = np.concatenate([out, [LOGO_OUT + 1.6 * REVEAL, END_OUT]])  # film 17–20: only the end card uses it
    return film, out


BASE_FILM, BASE_OUT = _base_map()


def _beat_map():
    film, out = [0.0], [0.0]
    for e in _EVENTS:
        b = float(np.interp(e, BASE_FILM, BASE_OUT))
        for step in (STEP, STEP / 2):
            o = LOGO_OUT + round((b - LOGO_OUT) / step) * step
            if o - out[-1] >= STEP / 2 - 1e-6:
                break
        film.append(e); out.append(o)
    for f in (17.0, 20.0):
        film.append(f); out.append(float(np.interp(f, BASE_FILM, BASE_OUT)))
    return np.array(film), np.array(out)


MAP_FILM, MAP_OUT = _beat_map()
OUT_SECONDS = round(MAP_OUT[-1] * FPS) / FPS   # whole frames, so picture and sound have the same length


def film_time(t_out):
    return float(np.interp(t_out, MAP_OUT, MAP_FILM))


def out_time(t_film):
    return float(np.interp(t_film, MAP_FILM, MAP_OUT))


def world_ptr(t):
    d, u, v = pointer(t)
    x, y, w, h = DEV[d]
    return x + u * w, y + v * h


def camera(t):
    keys = [
        (0.0, 1.38, 1250, 560), (1.6, 1.38, 1250, 560),
        (2.3, 1.0, 1050, 600), (3.85, 1.0, 1050, 600),
        (4.5, 1.32, 1270, 600), (7.5, 1.32, 1270, 600),
        (8.1, 1.0, 1050, 600), (15.2, 1.0, 1050, 600),
        (16.0, 0.92, 1050, 600), (20, 0.92, 1050, 600),
    ]
    for (t0, s0, x0, y0), (t1, s1, x1, y1) in zip(keys, keys[1:]):
        if t <= t1:
            p = ease(t, t0, t1)
            return st.zoom(s0, s1, p), mix(x0, x1, p), mix(y0, y1, p)
    return keys[-1][1:]


ORIGIN = (960, 620)

# ---------------------------------------------------------------- keyboard
ROWS = ["1234567890ß", "qwertzuiopü", "asdfghjklöä", "<yxcvbnm,.-"]
TODO = ["Buy bread", "Take out trash", "Call grandma"]   # typed on the laptop
TYPED = "\n".join(TODO)
TYPE_T0, TYPE_RATE = 4.85, 15
TICK_T = 7.42            # the first to-do gets ticked off with a click
CMD = "$ seamwalk send vacation.jpg --to laptop"
CMD_T0, CMD_RATE = 11.55, 40


def key_events():
    ev = []
    for i, ch in enumerate(TYPED):
        ev.append((TYPE_T0 + (i + 1) / TYPE_RATE, ch.lower()))
    for i, ch in enumerate(CMD):
        if i % 2 == 0:
            ev.append((CMD_T0 + (i + 1) / CMD_RATE, ch.lower()))
    ev += [(COPY_T, "ctrl"), (COPY_T, "c"), (PASTE_T, "ctrl"), (PASTE_T, "v")]
    return ev


KEYS = key_events()


def key_glow(t, name):
    g = 0.0
    for tk, ch in KEYS:
        if ch == name and tk - .02 <= t < tk + .22:
            g = max(g, 1 - ph(t, tk, tk + .22))
    return g


def keyboard(c, t):
    """Desktop keyboard on the desk in light perspective (front edge wider)."""
    y0, y1 = 806, 872
    xl0, xr0, xl1, xr1 = 760, 1160, 735, 1185
    body = skia.Path()
    body.moveTo(xl0 - 8, y0 - 8)
    body.lineTo(xr0 + 8, y0 - 8)
    body.lineTo(xr1 + 10, y1 + 8)
    body.lineTo(xl1 - 10, y1 + 8)
    body.close()
    c.drawPath(body, paint(0xFF1C1F27))
    c.drawPath(body, paint(BORDER2, stroke=1.2))
    rows = len(ROWS) + 1
    for r in range(rows):
        ya, yb = mix(y0, y1, r / rows), mix(y0, y1, (r + 1) / rows)
        la, ra = mix(xl0, xl1, r / rows), mix(xr0, xr1, r / rows)
        lb, rb = mix(xl0, xl1, (r + 1) / rows), mix(xr0, xr1, (r + 1) / rows)
        keys = list(ROWS[r]) if r < len(ROWS) else ["ctrl", "alt", " ", "altgr", "ctrl2"]
        widths = [1] * len(keys) if r < len(ROWS) else [1.4, 1.1, 6, 1.1, 1.4]
        tot = sum(widths)
        acc = 0
        for k, wk in zip(keys, widths):
            fa, fb = acc / tot, (acc + wk) / tot
            acc += wk
            p = skia.Path()
            gap = .9
            p.moveTo(mix(la, ra, fa) + gap, ya + gap)
            p.lineTo(mix(la, ra, fb) - gap, ya + gap)
            p.lineTo(mix(lb, rb, fb) - gap, yb - gap)
            p.lineTo(mix(lb, rb, fa) + gap, yb - gap)
            p.close()
            name = {"<": "<", " ": " "}.get(k, k)
            g = key_glow(t, name)
            if k == " ":
                g = max(g, key_glow(t, " "))
            c.drawPath(p, paint(0xFF2A2E39))
            if g > 0:
                c.drawPath(p, paint(ACCENT, g))
                c.drawPath(p, paint(ACCENT, .6 * g, blur=6))


def mouse(c, t):
    px, py = world_ptr(t)
    mx = 1238 + max(-34, min(34, (px - 1000) * 0.035))
    my = 836 + (py - 520) * 0.04
    click = any(a <= t < a + .12 for a in CLICKS)
    c.drawOval(skia.Rect.MakeXYWH(mx - 30, my + 18, 60, 14), paint(0xFF000000, .35, blur=5))
    c.drawRRect(rrect(mx - 19, my - 20, 38, 50, 18), paint(0xFF2A2E39))
    c.drawRRect(rrect(mx - 19, my - 20, 38, 50, 18), paint(BORDER2, stroke=1.2))
    c.drawLine(mx, my - 18, mx, my - 2, paint(0xFF1B1E26, stroke=1.5))
    if click:
        c.drawRRect(rrect(mx - 17, my - 18, 16, 16, 8), paint(ACCENT, .9))


# ---------------------------------------------------------------- devices
def screen_glow(c, x, y, w, h):
    sh = skia.GradientShader.MakeRadial((x + w / 2, DESK_Y + 10), w * .7, [0x33F5A524, 0x00F5A524])
    c.drawRect(skia.Rect.MakeXYWH(x - w * .3, DESK_Y - 30, w * 1.6, 160), skia.Paint(Shader=sh, AntiAlias=True))


LOOK = {  # bezel, lid, lid edge, deck, keys, deck flare, key rows, numpad
    "notebook": dict(bz=7, lid=0xFF15171C, edge=0xFFB8BEC8, deck=0xFFA9AFB9, key=0xFF5D636E, flare=26, rows=3, pad=False),
    "laptop": dict(bz=17, lid=0xFF121419, edge=0xFF3A4150, deck=0xFF1D2028, key=0xFF0F1116, flare=62, rows=4, pad=True),
}


def laptop_body(c, x, y, w, h, name):
    L = LOOK[name]
    bz = L["bz"]
    c.drawRRect(rrect(x - bz, y - bz, w + 2 * bz, h + 2 * bz, 6 + bz * .6), paint(L["lid"]))
    c.drawRRect(rrect(x - bz, y - bz, w + 2 * bz, h + 2 * bz, 6 + bz * .6), paint(L["edge"], stroke=2 if name == "notebook" else 1.2))
    if name == "laptop":   # chunky gaming lid: accent strip and a brand plate in the bottom bezel
        c.drawRRect(rrect(x + w / 2 - 34, y + h + 5, 68, 6, 3), paint(ACCENT, .75))
    else:
        c.drawCircle(x + w / 2, y - bz / 2, 1.6, paint(0xFF3A4150))   # webcam
    fl = L["flare"]
    top, bot = y + h + bz, DESK_Y + 2
    deck = skia.Path()
    deck.moveTo(x - bz - 2, top)
    deck.lineTo(x + w + bz + 2, top)
    deck.lineTo(x + w + fl, bot)
    deck.lineTo(x - fl, bot)
    deck.close()
    c.drawPath(deck, paint(L["deck"]))
    c.drawPath(deck, paint(L["edge"], stroke=1.2))
    nr = L["rows"]
    for r in range(nr):  # key rows in perspective
        f0 = .12 + r * (.72 / nr)
        f1 = f0 + .72 / nr * .78
        ya, yb = mix(top, bot, f0), mix(top, bot, f1)
        la, ra = mix(x - bz, x - fl, f0) + 22, mix(x + w + bz, x + w + fl, f0) - 22
        lb, rb = mix(x - bz, x - fl, f1) + 22, mix(x + w + bz, x + w + fl, f1) - 22
        main_r = mix(la, ra, .78) if L["pad"] else ra
        main_rb = mix(lb, rb, .78) if L["pad"] else rb
        p = skia.Path()
        p.moveTo(la, ya); p.lineTo(main_r, ya); p.lineTo(main_rb, yb); p.lineTo(lb, yb); p.close()
        c.drawPath(p, paint(L["key"]))
        if L["pad"]:  # numpad block: the tell of a 17-inch machine
            p = skia.Path()
            p.moveTo(main_r + 10, ya); p.lineTo(ra, ya); p.lineTo(rb, yb); p.lineTo(main_rb + 10, yb); p.close()
            c.drawPath(p, paint(L["key"]))
    if L["pad"]:   # accent vents on the hinge
        for i in range(6):
            c.drawRRect(rrect(x + 30 + i * 16, top + 2, 10, 3, 1.5), paint(ACCENT, .55))
            c.drawRRect(rrect(x + w - 126 + i * 16, top + 2, 10, 3, 1.5), paint(ACCENT, .55))
    c.drawRect(skia.Rect.MakeXYWH(x - fl, bot - 2, w + 2 * fl, 4), paint(L["edge"] if name == "notebook" else 0xFF2E3340))


def monitor_body(c, x, y, w, h):
    c.drawRect(skia.Rect.MakeXYWH(x + w / 2 - 22, y + h + 10, 44, DESK_Y - (y + h + 10)), paint(0xFF1B1E26))
    c.drawRRect(rrect(x + w / 2 - 120, DESK_Y - 8, 240, 14, 5), paint(0xFF232733))
    c.drawRRect(rrect(x - 12, y - 12, w + 24, h + 24, 12), paint(0xFF1B1E26))
    c.drawRRect(rrect(x - 12, y - 12, w + 24, h + 24, 12), paint(BORDER2, stroke=1.2))


def screen_base(c, name, x, y, w, h):
    c.drawRect(skia.Rect.MakeXYWH(x, y, w, h), paint(SIDE))
    c.drawRect(skia.Rect.MakeXYWH(x, y, w, 20), paint(0xFF0B0D11))
    for i in range(4):
        c.drawCircle(x + 14 + i * 13, y + 10, 3, paint(ACCENT if i == 0 else 0xFF3A4150))
    c.drawRRect(rrect(x + w - 92, y + 3, 30, 14, 4), paint(BORDER2))
    text(c, LAYOUT[name].upper(), x + w - 77, y + 14, "monom", 10, TEXT, 1, "c")
    text(c, "12:04", x + w - 12, y + 14.5, "mono", 10.5, DIM, 1, "r")


def draw_screen(c, t, name, x, y, w, h):
    if name == "desktop":
        screen_base(c, name, x, y, w, h)
        contents(c, t, name, x, y, w, h)
        return
    vw, vh = VIRT
    c.save()
    c.translate(x, y)
    c.scale(w / vw, h / vh)
    screen_base(c, name, 0, 0, vw, vh)
    contents(c, t, name, 0, 0, vw, vh)
    c.restore()


def todo_list(c, t, x, y):
    """Small to-do list typed line by line; a checkbox appears with each new line, the first one gets ticked."""
    n = max(0, min(len(TYPED), int((t - TYPE_T0) * TYPE_RATE))) if t >= TYPE_T0 else 0
    lines = TYPED[:n].split("\n") if n else []
    f = font("mono", 19)
    for i, s in enumerate(lines):
        by = y + 96 + i * 28
        bx = x + 44
        tick = arr(t, TICK_T, TICK_T + .15) if i == 0 else 0
        c.drawRRect(rrect(bx, by - 14, 15, 15, 3.5), paint(GOOD, tick))
        c.drawRRect(rrect(bx, by - 14, 15, 15, 3.5), paint(GOOD if tick else DIM, 1, stroke=1.5))
        if tick:
            m = skia.Path()
            m.moveTo(bx + 3.5, by - 6.5); m.lineTo(bx + 6.5, by - 3.5); m.lineTo(bx + 11.5, by - 10)
            c.drawPath(m, paint(INK, tick, stroke=2.2))
        text(c, s, x + 70, by, "mono", 19, DIM if tick else TEXT)
        if tick:
            c.drawLine(x + 70, by - 6, x + 70 + f.measureText(s) * tick, by - 6, paint(DIM, 1, stroke=1.5))
    if 4.6 <= t < 11 and lines and (int(t * 2.2) % 2 == 0 or 0 < n < len(TYPED)):
        i = len(lines) - 1
        ww = f.measureText(lines[-1])
        c.drawRect(skia.Rect.MakeXYWH(x + 71 + ww, y + 96 + i * 28 - 17, 2, 22), paint(ACCENT))


def contents(c, t, name, x, y, w, h):
    c.save()
    c.clipRect(skia.Rect.MakeXYWH(x, y + 20, w, h - 20))
    if name == "desktop":
        window(c, x + 28, y + 42, 360, 300, "Photos – sunset.jpg")
        photo(c, x + 44, y + 80, 328, 246)
        if t >= 8.3:
            c.drawRRect(rrect(x + 40, y + 76, 336, 254, 7), paint(ACCENT, arr(t, 8.3, 8.45), stroke=2.5))
        window(c, x + 404, y + 42, 188, 300, "Notes")
        for i in range(8):
            c.drawRRect(rrect(x + 420, y + 80 + i * 30, 150 - (i * 23) % 60, 8, 4), paint(BORDER2))
        if t >= 13.25:  # nothing here; file goes on to the laptop
            pass
    elif name == "laptop":
        window(c, x + 22, y + 36, w - 44, h - 56, "To-do – Notes")
        todo_list(c, t, x, y)
        if t >= 13.35:  # received file
            k = arr(t, 13.35, 13.5)
            c.drawRRect(rrect(x + 40, y + 160, w - 80, 86, 8), paint(0xFF1F232C, .98 * k))
            c.drawRRect(rrect(x + 40, y + 160, w - 80, 86, 8), paint(ACCENT, k, stroke=1.5))
            text(c, "~/Downloads/seamwalk/", x + 58, y + 184, "mono", 15, DIM, k)
            text(c, "vacation.jpg", x + 58, y + 212, "med", 19, TEXT, k)
            prog = ph(t, 13.4, 13.75)
            c.drawRRect(rrect(x + 58, y + 226, w - 116, 7, 3.5), paint(BORDER2, k))
            c.drawRRect(rrect(x + 58, y + 226, (w - 116) * prog, 7, 3.5), paint(GOOD if prog >= 1 else ACCENT, k))
    elif name == "notebook":
        window(c, x + 22, y + 36, w - 44, h - 56, "Letter.odt – Writer")
        for i in range(3):
            c.drawRRect(rrect(x + 44, y + 80 + i * 22, 300 - i * 60, 8, 4), paint(BORDER2))
        if t >= PASTE_T:
            k = F.out_back(t, PASTE_T, PASTE_T + .4, 1.1)
            px, py = x + 44, y + 150
            photo(c, px, py, max(4, 150 * k), max(4, 96 * k))
        if t >= 11.4:
            k = arr(t, 11.4, 11.65)
            c.drawRRect(rrect(x + 14, y + 140 + 60 * (1 - k), w - 28, 120, 7), paint(0xFF0B0D11, .97 * k))
            c.drawRRect(rrect(x + 14, y + 140 + 60 * (1 - k), w - 28, 120, 7), paint(BORDER2, k, stroke=1))
            n = max(0, min(len(CMD), int((t - CMD_T0) * CMD_RATE))) if t >= CMD_T0 else 0
            text(c, CMD[:n], x + 28, y + 178 + 60 * (1 - k), "mono", 16, TEXT, k)
            if t >= 13.75:
                text(c, "✓ vacation.jpg → laptop", x + 28, y + 210, "mono", 16, GOOD, arr(t, 13.75, 13.95))
    c.restore()


def seam(c, x, glow):
    y0, y1 = 360, 730
    if glow > 0:
        c.drawLine(x, y0, x, y1, paint(ACCENT, .85 * glow, stroke=10, blur=14))
        c.drawLine(x, y0, x, y1, paint(0xFFFFE3A3, glow, stroke=3))
    p = paint(ACCENT, 1, stroke=3)
    p.setPathEffect(skia.DashPathEffect.Make([10, 12], 0))
    p.setStrokeCap(skia.Paint.kRound_Cap)
    c.drawLine(x, y0, x, y1, p)


def seam_glow(t, x):
    g = 0.0
    for tc, sx in CROSS:
        if sx == x and t >= tc - .03:
            d = t - tc
            g = max(g, (d + .03) / .03 if d < 0 else math.exp(-d / .16))
    if x == 590 and 12.55 <= t < 13.4:      # file passes
        g = max(g, math.exp(-max(0, t - 12.7) / .16))
    if x == 1330 and 12.9 <= t < 13.6:
        g = max(g, math.exp(-max(0, t - 13.05) / .16))
    return min(1.0, g)


def flying_file(c, t):
    if not 12.45 <= t < 13.4:
        return
    p = ease(t, 12.45, 13.3)
    x = mix(360, 1650, p)
    y = 560 - math.sin(p * math.pi) * 150
    a = arr(t, 12.45, 12.55) * (1 - ph(t, 13.25, 13.4))
    for g in range(5, 0, -1):
        c.drawRRect(rrect(x - g * 20 - 52, y - 34, 104, 68, 9), paint(ACCENT, .06 * a))
    c.drawRRect(rrect(x - 52, y - 34, 104, 68, 9), paint(0xFF1F232C, a))
    c.drawRRect(rrect(x - 52, y - 34, 104, 68, 9), paint(ACCENT, a, stroke=1.8))
    photo(c, x - 42, y - 24, 30, 30, a)
    text(c, "urlaub", x - 6, y - 4, "med", 14, TEXT, a)
    text(c, ".jpg", x - 6, y + 14, "mono", 12, DIM, a)


def clipboard_badge(c, t, x, y):
    if COPY_T + .05 <= t < PASTE_T + .05:
        k = arr(t, COPY_T + .05, COPY_T + .2) * (1 - ph(t, PASTE_T - .05, PASTE_T + .05))
        photo(c, x + 18, y + 22, 46, 32, k)
        c.drawRRect(rrect(x + 18, y + 22, 46, 32, 5), paint(ACCENT, k, stroke=1.5))


def click_ring(c, t, x, y):
    for a in CLICKS:
        if a <= t < a + .35:
            c.drawCircle(x + 1, y + 1, 6 + 22 * arr(t, a, a + .35), paint(ACCENT, (1 - ph(t, a, a + .35)) * .9, stroke=2))


def key_hint(c, t, x, y, label, a0):
    if a0 <= t < a0 + .9:
        k = arr(t, a0, a0 + .12) * (1 - ph(t, a0 + .65, a0 + .9))
        c.drawRRect(rrect(x - 60, y, 120, 30, 6), paint(INK, .92 * k))
        text(c, label, x, y + 21, "monom", 15, ACCENT, k, "c")


# ---------------------------------------------------------------- headline, finale, scene
LINES = [
    (0.15, 3.6, "Walk your mouse from computer to computer."),
    (3.9, 7.5, "Your keyboard follows."),
    (7.75, 11.2, "Copy here, paste there."),
    (11.45, 15.1, "Send files across."),
]


def headline(c, t):
    for a, b, s in LINES:
        if a - .2 <= t < b + .25:
            ki, ko = arr(t, a, a + .22), 1 - ph(t, b, b + .18)
            f = font("med", 60)
            w = f.measureText(s)
            p = paint(TEXT, ki * ko)
            if ki < 1:
                p.setMaskFilter(skia.MaskFilter.MakeBlur(skia.kNormal_BlurStyle, 6 * (1 - ki) + .01))
            c.drawString(s, 960 - w / 2, 112 + 14 * (1 - ki) - 10 * (1 - ko), f, p)


def to_screen(t, x, y):
    s, cx, cy = camera(t)
    return ORIGIN[0] + (x - cx) * s, ORIGIN[1] + (y - cy) * s


def finale(c, t):
    m = ease(t, 15.4, 16.35)
    ICON_S = F.ICON_S
    fw = font("bold", 118)
    word_w = fw.measureText("seamwalk")
    icon = 64 * ICON_S
    gx = 960 - (icon + 46 + word_w) / 2
    gy = 540 - icon / 2 - 10
    s = camera(t)[0]
    srcs = []
    for name in ("desktop", "laptop"):
        x, y, w, h = DEV[name]
        sx, sy = to_screen(t, x, y)
        srcs.append((sx, sy, w * s, h * s, 4 * s))
    dsts = [(gx + 3 * ICON_S, gy + 14 * ICON_S, 25 * ICON_S, 36 * ICON_S, 6 * ICON_S),
            (gx + 36 * ICON_S, gy + 14 * ICON_S, 25 * ICON_S, 36 * ICON_S, 6 * ICON_S)]
    for src, dst, fill in zip(srcs, dsts, (1.0, .45)):
        x, y, w, h, r = (mix(a, b, m) for a, b in zip(src, dst))
        c.drawRRect(rrect(x, y, w, h, r), paint(SIDE, 1 - m))
        c.drawRRect(rrect(x, y, w, h, r), paint(ACCENT, mix(.85, fill, ph(m, .3, 1)) * arr(m, 0, .22)))
    sx0, sy0 = to_screen(t, 1330, 360)
    _, sy1 = to_screen(t, 1330, 730)
    X = mix(sx0, gx + 32 * ICON_S, m)
    p = paint(ACCENT, 1, stroke=mix(3 * s, 3 * ICON_S, m))
    p.setPathEffect(skia.DashPathEffect.Make([mix(10 * s, 4 * ICON_S, m), mix(12 * s, 5 * ICON_S, m)], 0))
    p.setStrokeCap(skia.Paint.kRound_Cap)
    c.drawLine(X, mix(sy0, gy + 8 * ICON_S, m), X, mix(sy1, gy + 56 * ICON_S, m), p)
    px, py = to_screen(t, *world_ptr(t))
    tri = skia.Path()
    for i, ((ux, uy), (vx, vy)) in enumerate(zip([(0, 0), (16, 16), (0, 22)], [(20, 26), (29, 32), (20, 38)])):
        (tri.moveTo if i == 0 else tri.lineTo)(mix(px + ux * s, gx + vx * ICON_S, m), mix(py + uy * s, gy + vy * ICON_S, m))
    tri.close()
    if m < 1:
        c.drawPath(tri, paint(0xFFFFFFFF, 1 - m))
    c.drawPath(tri, paint(INK, m))
    wm = arr(t, 16.15, 16.75)
    if wm > 0:
        c.save()
        c.clipRect(skia.Rect.MakeXYWH(gx + icon + 10, 0, W, H))
        c.drawString("seamwalk", gx + icon + 46 - 60 * (1 - wm), gy + icon / 2 + 40, fw, paint(TEXT, wm))
        c.restore()
    tg = arr(t, 16.5, 17.0)
    if tg > 0:
        text(c, "One mouse and keyboard for all your machines", 960, gy + icon + 84 + 10 * (1 - tg),
             "reg", 34, DIM, tg, "c")


_surface = skia.Surface(W, H)


def world(c, t, alpha=1.0, only_bodies=False):
    s, cx, cy = camera(t)
    c.save()
    c.translate(*ORIGIN)
    c.scale(s, s)
    c.translate(-cx, -cy)
    # desk
    sh = skia.GradientShader.MakeLinear([(0, DESK_Y), (0, DESK_Y + 400)], [0xFF1A1E27, 0xFF0D0F13])
    dp = skia.Paint(Shader=sh)
    dp.setAlphaf(alpha)
    c.drawRect(skia.Rect.MakeXYWH(-400, DESK_Y, 2800, 600), dp)
    c.drawLine(-400, DESK_Y, 2400, DESK_Y, paint(0xFF2E3340, alpha, stroke=2))
    if alpha < 1:
        c.saveLayerAlpha(None, int(255 * alpha))
    for name, (x, y, w, h) in DEV.items():
        screen_glow(c, x, y, w, h)
        if name == "desktop":
            monitor_body(c, x, y, w, h)
        else:
            laptop_body(c, x, y, w, h, name)
        draw_screen(c, t, name, x, y, w, h)
        label_y = DESK_Y + 52 if name != "desktop" else DESK_Y + 150
        label = name if name == "desktop" else f"{name} \u00b7 {SIZE[name]}"
        text(c, label, x + w / 2, label_y, "mono", 19, DIM, 1, "c")
    keyboard(c, t)
    mouse(c, t)
    for x in SEAMS.values():
        seam(c, x, seam_glow(t, x))
    flying_file(c, t)
    if t < 15.4:
        x, y = world_ptr(t)
        click_ring(c, t, x, y)
        clipboard_badge(c, t, x, y)
        key_hint(c, t, 820, 254, "Ctrl + C", COPY_T)
        key_hint(c, t, 360, 452, "Ctrl + V", PASTE_T)
        draw_cursor(c, x, y)
    if alpha < 1:
        c.restore()
    c.restore()


def backdrop(c):
    c.clear(BG)
    sh = skia.GradientShader.MakeRadial((960, 520), 1100, [0xFF161A22, 0xFF0B0D11])
    c.drawPaint(skia.Paint(Shader=sh))


def scene(t, frame):
    c = _surface.getCanvas()
    backdrop(c)
    draw_film(c, t)
    return _surface.makeImageSnapshot().toarray(colorType=skia.kRGBA_8888_ColorType)[:, :, :3].copy()


def draw_film(c, t):
    if t < 15.4:
        world(c, t)
    else:
        k = 1 - ph(t, 15.4, 15.75)
        if k > 0:
            world(c, t, k)
        finale(c, t)
    headline(c, t)


# ---------------------------------------------------------------- the interface
# Real screenshots of `seamwalk gui` (scripts/gui/screenshots.sh: three real services notebook – desktop – laptop),
# shown in a window; the pointer clicks through Overview → Pair → Files. Coordinates are screenshot pixels.
GUI_DIR = Path(__import__("os").environ.get("GUI_DIR", Path(__file__).resolve().parents[2] / "assets" / "generated" / "gui"))
GUI_PAGES = ["overview", "pair", "files"]
GUI_S, GUI_X, GUI_Y, GUI_BAR = 0.9, 312, 168, 30
GUI_CAPTION = "And all of it in one window."


@__import__("functools").lru_cache(None)
def gui_image(name):
    return skia.Image.open(str(GUI_DIR / f"{name}.png"))


def gui_pointer(t):
    """Pointer in screenshot pixels for output time t (from GUI_IN on)."""
    p1, p2 = PAGE_CLICKS
    keys = [(GUI_IN + .2, 760, 560), (GUI_IN + 1.1, 840, 372), (p1 - .8, 840, 372), (p1, 66, 140),
            (p1 + .45, 66, 140), (p1 + 1.25, 553, 290), (p2 - .8, 553, 290), (p2, 66, 186),
            (p2 + .45, 66, 186), (p2 + 1.35, 360, 536), (CARD_OUT, 360, 536)]
    for (a, x0, y0), (b, x1, y1) in zip(keys, keys[1:]):
        if t <= b:
            q = ease(t, a, b)
            return mix(x0, x1, q), mix(y0, y1, q)
    return keys[-1][1:]


def draw_gui(c, t, alpha):
    if alpha <= 0:
        return
    k_in = ease(t, GUI_IN, GUI_IN + .55)
    k_out = 1 - ph(t, CARD_OUT - .15, CARD_OUT + .35)
    sc = GUI_S * (0.94 + 0.06 * k_in) * (1 - 0.04 * (1 - k_out))
    w, h = 1440 * sc, 900 * sc
    x, y = 960 - w / 2, GUI_Y + GUI_BAR + 450 * GUI_S - h / 2 + 30 * (1 - k_in)
    c.saveLayerAlpha(None, int(255 * alpha))
    sh = paint(0xFF000000, .55, blur=28)
    c.drawRRect(rrect(x - 2, y - GUI_BAR + 14, w + 4, h + GUI_BAR, 14), sh)
    c.drawRRect(rrect(x - 1, y - GUI_BAR - 1, w + 2, h + GUI_BAR + 2, 12), paint(BORDER2))
    c.drawRRect(rrect(x, y - GUI_BAR, w, h + GUI_BAR, 11), paint(0xFF12151B))
    for i, col in enumerate((0xFFF26D6D, 0xFFF5A524, 0xFF5FD08A)):
        c.drawCircle(x + 18 + 18 * i, y - GUI_BAR / 2, 5.5, paint(col, .8))
    tf = font("med", 15)
    c.drawString("seamwalk", 960 - tf.measureText("seamwalk") / 2, y - GUI_BAR / 2 + 5, tf, paint(DIM))
    c.save()
    clip = skia.RRect()
    clip.setRectRadii(skia.Rect.MakeXYWH(x, y, w, h), [skia.Point(0, 0), skia.Point(0, 0), skia.Point(11, 11), skia.Point(11, 11)])
    c.clipRRect(clip, True)
    page = sum(t >= p + .08 for p in PAGE_CLICKS)
    prev_k = 1.0
    if page > 0:
        prev_k = 1 - ph(t, PAGE_CLICKS[page - 1] + .08, PAGE_CLICKS[page - 1] + .3)
    dst = skia.Rect.MakeXYWH(x, y, w, h)
    smp = skia.SamplingOptions(skia.FilterMode.kLinear, skia.MipmapMode.kLinear)
    c.drawImageRect(gui_image(GUI_PAGES[page]), dst, smp)
    if page > 0 and prev_k > 0:
        c.drawImageRect(gui_image(GUI_PAGES[page - 1]), dst, smp, paint(0xFFFFFFFF, prev_k))
    c.restore()
    px, py = gui_pointer(t)
    cx, cy = x + px * sc, y + py * sc
    for a in PAGE_CLICKS:
        if a <= t < a + .4:
            r = arr(t, a, a + .4)
            c.drawCircle(cx, cy, 10 + 26 * r, paint(ACCENT, .5 * (1 - r), stroke=2.5))
    draw_cursor(c, cx, cy, 1.15, arr(t, GUI_IN + .2, GUI_IN + .45) * k_out)
    c.restore()
    # caption in the style of the headlines
    ki, ko = arr(t, GUI_IN + .15, GUI_IN + .4), 1 - ph(t, CARD_OUT - .3, CARD_OUT - .1)
    f = font("med", 60)
    cw = f.measureText(GUI_CAPTION)
    p = paint(TEXT, ki * ko * alpha)
    c.drawString(GUI_CAPTION, 960 - cw / 2, 112 + 14 * (1 - ki), f, p)


def beat_scene(t, frame):
    c = _surface.getCanvas()
    backdrop(c)
    if t < GUI_IN + .6:   # action, logo, and the logo fading out under the window
        fade = 1 - ph(t, GUI_IN, GUI_IN + .5)
        if fade > 0:
            c.saveLayerAlpha(None, int(255 * fade))
            draw_film(c, film_time(min(t, GUI_IN)))
            c.restore()
    if GUI_IN <= t < CARD_OUT + .4:
        draw_gui(c, t, 1 - ph(t, CARD_OUT, CARD_OUT + .35))
    if t >= CARD_OUT:     # end card: the logo with its line, as at the end of the reveal
        c.saveLayerAlpha(None, int(255 * arr(t, CARD_OUT + .1, CARD_OUT + .55)))
        finale(c, 19.0)
        c.restore()
    return _surface.makeImageSnapshot().toarray(colorType=skia.kRGBA_8888_ColorType)[:, :, :3].copy()


def samples(t):
    if t >= GUI_IN:
        return 3 if any(abs(t - a) < .5 for a in [GUI_IN + .3, CARD_OUT + .2] + PAGE_CLICKS) else 1
    t = film_time(t)
    fast = any(abs(t - tc) < .25 for tc, _ in CROSS) or 15.3 < t < 16.4 or 12.4 < t < 13.4 or 1.5 < t < 2.4
    return 3 if fast else 1


if __name__ == "__main__":
    cmd = sys.argv[1]
    if cmd == "sheet":
        import cv2
        ts = [float(v) for v in sys.argv[2:]] or [i * .5 for i in range(40)]
        tiles = [cv2.resize(scene(t, round(t * FPS)), (480, 270)) for t in ts]
        while len(tiles) % 5:
            tiles.append(np.zeros_like(tiles[0]))
        Path("assets/scratch/film").mkdir(parents=True, exist_ok=True)
        cv2.imwrite("assets/scratch/film/sheet.png", np.vstack([np.hstack(tiles[i:i + 5]) for i in range(0, len(tiles), 5)])[:, :, ::-1])
    elif cmd == "ostill":   # stills at output times (after the beat map), with the interface part
        import cv2
        for v in sys.argv[2:]:
            cv2.imwrite(f"assets/scratch/film/ostill-{float(v):05.2f}.png", beat_scene(float(v), 0)[:, :, ::-1])
    elif cmd == "still":
        import cv2
        for v in sys.argv[2:]:
            cv2.imwrite(f"assets/scratch/film/still-{float(v):05.2f}.png", scene(float(v), round(float(v) * FPS))[:, :, ::-1])
    elif cmd == "render":
        st.render(beat_scene, sys.argv[2], OUT_SECONDS, fps=FPS, samples=samples, threads=6)
