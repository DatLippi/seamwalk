"""Music and sound design for the device variant.

Music: the track chosen with TRACK (film_geraete.TRACKS, default ai-lofi), started at G.MUSIC_START so the
cut lands on its beat. MUSIC=<file>:<start> overrides it, MUSIC=synth gives the old synthesized score.
All times below are film times; place() maps them onto the beat grid (film_geraete.out_time).
"""
import os, sys
import numpy as np
sys.path.insert(0, os.environ.get("CINETIC_SCRIPTS", os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "scripts", "cinetic")))
import stage as st
import film_geraete as G

R, SEC = 48000, G.OUT_SECONDS
N = round(R * SEC)
bus = np.zeros((N, 2), "f4")
rng = np.random.default_rng(5)


def place(y, t, gain=1.0, pan=0.0):
    a = int(G.out_time(t) * R)
    if a >= N or a < 0:
        return
    y = y[: N - a]
    l, r = np.cos((pan + 1) * np.pi / 4), np.sin((pan + 1) * np.pi / 4)
    bus[a:a + len(y), 0] += y * gain * l * 1.41
    bus[a:a + len(y), 1] += y * gain * r * 1.41


def hz(n): return 440 * 2 ** ((n - 69) / 12)
def env(n, a, d):
    t = np.arange(n) / R
    return np.minimum(1, t / a) * np.exp(-t / d)
def lowpass(x, c):
    from scipy.signal import lfilter
    k = 1 - np.exp(-2 * np.pi * c / R)
    return lfilter([k], [1, k - 1], x).astype("f4")
def noise(n): return rng.standard_normal(n).astype("f4")
def whoosh(d=.22):
    n = int(d * R); tt = np.arange(n) / R
    x = lowpass(noise(n), 3500)
    return (x - lowpass(x, 500)) * np.sin(np.pi * tt / d) ** 2
def tick(f=3200, d=.012):
    n = int(.06 * R); tt = np.arange(n) / R
    return (np.sin(2 * np.pi * f * tt) * env(n, .0005, d)).astype("f4")
def click():
    n = int(.03 * R); x = noise(n)
    return (x - lowpass(x, 2000)) * env(n, .0003, .004)
def thump(f=110):
    n = int(.3 * R); tt = np.arange(n) / R
    return (np.sin(2 * np.pi * f * tt) * env(n, .002, .08)).astype("f4")
def pan_of(x): return float(np.clip((G.to_screen(0, x, 0)[0] - 960) / 960, -1, 1))


CH = [(0, [57, 61, 64, 69]), (4, [54, 57, 61, 66]), (8, [50, 54, 57, 62]), (12, [52, 56, 59, 64]),
      (15.4, [45, 57, 61, 64, 69])]
for i, (t0, notes) in enumerate(CH):
    t1 = CH[i + 1][0] if i + 1 < len(CH) else SEC
    n = int((t1 - t0 + 1.2) * R); tt = np.arange(n) / R
    pad = sum(np.sin(2 * np.pi * hz(m) * tt + .3 * np.sin(2 * np.pi * .21 * tt)) + .35 * np.sin(2 * np.pi * hz(m) * 2.003 * tt) for m in notes)
    e = np.minimum(1, tt / .6) * np.clip((t1 - t0 + 1.2 - tt) / 1.2, 0, 1)
    if i == len(CH) - 1:
        e = np.minimum(1, tt / .05) * np.exp(-tt / 2.4)
    place(lowpass(pad * e, 1400) * .05, t0)
k, t = 0, 0.0
while t < 15.3:
    notes = [c for c in CH if c[0] <= t][-1][1]
    m = notes[[0, 2, 1, 3, 2, 1, 3, 2][k % 8]] + 12
    n = int(.5 * R); tt = np.arange(n) / R
    place(((np.sin(2 * np.pi * hz(m) * tt) + .4 * np.sin(4 * np.pi * hz(m) * tt)) * env(n, .004, .12)).astype("f4"),
          t, .055 if k % 2 == 0 else .04, .25 * np.sin(k * .9))
    k += 1; t += .25
for b in np.arange(0, 15.3, 1.0):
    n = int(.25 * R); tt = np.arange(n) / R
    f = 50 + 70 * np.exp(-tt / .03)
    place((np.sin(2 * np.pi * np.cumsum(f) / R) * env(n, .002, .09)).astype("f4"), b, .22)
n = int(3 * R); tt = np.arange(n) / R
bell = sum(a * np.sin(2 * np.pi * hz(81) * r * tt) * np.exp(-tt / d) for a, r, d in ((1, 1, 1.4), (.5, 2.76, .5), (.3, 5.4, .25)))
place(bell.astype("f4") * .07, 16.16)

# Licensed track (default) instead of the synthesized score, at the same loudness; logo bell and all sounds stay.
MUSIC = os.environ.get("MUSIC", f"{G.MUSIC_FILE}:{G.MUSIC_START:.3f}")
if MUSIC != "synth":
    import subprocess
    path, start = MUSIC.rsplit(":", 1)
    raw = subprocess.run(["ffmpeg", "-v", "error", "-ss", start, "-t", str(SEC), "-i", path, "-ar", str(R), "-ac", "2",
                          "-f", "f32le", "-"], check=True, capture_output=True).stdout
    trk = np.frombuffer(raw, "f4").reshape(-1, 2)[:N].copy()
    tt = np.arange(len(trk)) / R
    fade = np.minimum(1, tt / .25) * np.clip((SEC - .4 - tt) / 2.4, 0, 1)
    synth_rms = float(np.sqrt((bus[: int(15 * R)] ** 2).mean()))
    trk *= fade[:, None] * synth_rms / float(np.sqrt((trk[: int(15 * R)] ** 2).mean()) + 1e-9) * 1.15
    bus[:] = 0
    bus[: len(trk)] += trk
    place(bell.astype("f4") * .07, 16.16)

for tc, sx in G.CROSS:
    place(whoosh(), tc - .14, .18, pan_of(sx)); place(tick(2600, .02), tc, .22, pan_of(sx))
for c in G.CLICKS:
    place(click(), c, .4, .35)
for tk, ch in G.KEYS:
    place(click(), tk, .22 + .05 * rng.random(), 0)          # keys sit on the desktop keyboard
place(thump(140), G.PASTE_T, .45, -.6)
place(whoosh(.85), 12.45, .16, 0)
place(thump(120), 13.35, .45, .6)
place(tick(1567, .2), 13.75, .1, -.5); place(tick(2093, .25), 13.75, .1, -.5)
place(whoosh(.5), 15.25, .2, 0)
place(thump(90), 16.13, .6, 0)

# The interface part and the end card run in output time (film_geraete.GUI_IN …), not film time.
def place_out(y, t, gain=1.0, pan=0.0):
    place(y, G.film_time(t), gain, pan)


place_out(whoosh(.5), G.GUI_IN - .05, .18, 0)
for c in G.PAGE_CLICKS:
    place_out(click(), c, .4, -.2)
place_out(whoosh(.5), G.CARD_OUT - .15, .16, 0)
place_out(thump(90), G.CARD_OUT + .1, .5, 0)


def _ff(x, af):
    """Run the stereo bus through an ffmpeg audio filter; returns (samples, stderr)."""
    import subprocess
    r = subprocess.run(["ffmpeg", "-v", "info", "-nostats", "-f", "f32le", "-ar", str(R), "-ac", "2", "-i", "-",
                        "-af", af, "-f", "f32le", "-"], input=np.ascontiguousarray(x, "f4").tobytes(), capture_output=True)
    return np.frombuffer(r.stdout, "f4").reshape(-1, 2), r.stderr.decode()


def lufs(x):
    import re
    return float(re.findall(r"I:\s+(-?[\d.]+) LUFS", _ff(x, "ebur128")[1])[-1])


# A hardcore track sits close to 0 dBFS; with clicks on top, loudnorm alone overshoots (+5.7 dBTP measured).
# Bring the bus to the target loudness here and limit it, so finish() only trims.
for _ in range(2):
    bus *= 10 ** ((-15 - lufs(bus)) / 20)
    lim, _err = _ff(bus, "alimiter=limit=0.7:attack=2:release=60:level=false:asc=1")
    bus[: len(lim)] = lim[: N]
st.finish(os.environ.get("PICTURE", "assets/scratch/film/picture.mp4"), os.environ.get("OUT", "out/seamwalk-film-geraete.mp4"), SEC, G.FPS, bed=bus, lufs=-15)
print("ok")
