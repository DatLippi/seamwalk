"""Original score and sound design for the seamwalk film (synthesized, no third-party recordings)."""
import os
import sys
import numpy as np
sys.path.insert(0, os.environ.get("CINETIC_SCRIPTS", "cinetic-studio/scripts"))  # stage.py from cinetic-studio
import stage as st
import film

R, SEC = 48000, film.SECONDS
N = R * SEC
bus = np.zeros((N, 2), "f4")
rng = np.random.default_rng(7)


def place(y, t, gain=1.0, pan=0.0):
    a = int(t * R)
    if a >= N:
        return
    y = y[: N - a]
    l, r = np.cos((pan + 1) * np.pi / 4), np.sin((pan + 1) * np.pi / 4)
    bus[a:a + len(y), 0] += y * gain * l * 1.41
    bus[a:a + len(y), 1] += y * gain * r * 1.41


def hz(n):  # midi -> Hz
    return 440 * 2 ** ((n - 69) / 12)


def env(n, a, d):
    t = np.arange(n) / R
    return np.minimum(1, t / a) * np.exp(-t / d)


def lp(x, k):
    y = np.empty_like(x); acc = 0.0
    for i, v in enumerate(x):
        acc += k * (v - acc); y[i] = acc
    return y


def onepole(x, cutoff):
    from scipy.signal import lfilter
    k = 1 - np.exp(-2 * np.pi * cutoff / R)
    return lfilter([k], [1, k - 1], x).astype("f4")


def hp(x, cutoff):
    return x - onepole(x, cutoff)


# --- music: pad + pluck arpeggio, 120 bpm, A major
CH = [(0, [57, 61, 64, 69]), (4, [54, 57, 61, 66]), (8, [50, 54, 57, 62]),
      (12, [52, 56, 59, 64]), (16.75, [45, 57, 61, 64, 69])]
for i, (t0, notes) in enumerate(CH):
    t1 = CH[i + 1][0] if i + 1 < len(CH) else SEC
    n = int((t1 - t0 + 1.2) * R)
    tt = np.arange(n) / R
    pad = sum(np.sin(2 * np.pi * hz(m) * tt + 0.3 * np.sin(2 * np.pi * 0.21 * tt)) +
              0.35 * np.sin(2 * np.pi * hz(m) * 2.003 * tt) for m in notes)
    e = np.minimum(1, tt / 0.6) * np.clip((t1 - t0 + 1.2 - tt) / 1.2, 0, 1)
    if i == len(CH) - 1:
        e = np.minimum(1, tt / 0.05) * np.exp(-tt / 2.2)
    place(onepole(pad * e, 1400).astype("f4") * .05, t0)
beat = 0.25
k = 0
t = 0.0
while t < 16.6:
    notes = [c for c in CH if c[0] <= t][-1][1]
    m = notes[[0, 2, 1, 3, 2, 1, 3, 2][k % 8]] + 12
    n = int(0.5 * R)
    tt = np.arange(n) / R
    y = (np.sin(2 * np.pi * hz(m) * tt) + .4 * np.sin(4 * np.pi * hz(m) * tt)) * env(n, .004, .12)
    place(y.astype("f4"), t, .055 * (1.0 if k % 2 == 0 else .7), pan=.25 * np.sin(k * 0.9))
    k += 1
    t += beat
# soft kick on beats 1 and 3 from 0.0, pause in the pairing tension
for b in np.arange(0, 16.6, 1.0):
    n = int(.25 * R); tt = np.arange(n) / R
    f = 50 + 70 * np.exp(-tt / .03)
    y = np.sin(2 * np.pi * np.cumsum(f) / R) * env(n, .002, .09)
    place(y.astype("f4"), b, .22)
# final bell
n = int(3 * R); tt = np.arange(n) / R
bell = sum(a * np.sin(2 * np.pi * hz(81) * r * tt) * np.exp(-tt / d)
           for a, r, d in ((1, 1, 1.4), (.5, 2.76, .5), (.3, 5.4, .25)))
place(bell.astype("f4") * .07, 17.36)

# --- sound design
def noise(n):
    return rng.standard_normal(n).astype("f4")


def whoosh(dur=.22):
    n = int(dur * R); tt = np.arange(n) / R
    y = hp(onepole(noise(n), 3500), 500) * np.sin(np.pi * tt / dur) ** 2
    return y


def tick(freq=3200, d=.012):
    n = int(.06 * R); tt = np.arange(n) / R
    return (np.sin(2 * np.pi * freq * tt) * env(n, .0005, d)).astype("f4")


def click():
    n = int(.03 * R)
    return hp(noise(n), 2000) * env(n, .0003, .004)


def thump(f=110):
    n = int(.3 * R); tt = np.arange(n) / R
    return (np.sin(2 * np.pi * f * tt) * env(n, .002, .08)).astype("f4")


def pan_of(x):
    return float(np.clip((x - 960) / 960, -1, 1))


for j in film.JUMPS:
    sx, _ = film.world_to_screen(j, film.JUMP_SEAM[j], 0)
    place(whoosh(), j - .14, .18, pan_of(sx))
    place(tick(2600, .02), j, .22, pan_of(sx))
for c in film.CLICKS:
    place(click(), c, .35, pan_of(film.world_to_screen(c, *film.pointer(c))[0]))
for i in range(len(film.TYPED)):
    place(click(), 4.05 + (i + 1) / 9.5, .2 + .06 * rng.random(), .35)
for i in range(0, 44, 2):
    place(click(), 10.95 + (i + 1) / 46, .17, .35)
for i in range(6):
    place(tick(1800 + 120 * i, .03), 13.95 + i * .06, .12, -.6)
    place(click(), 14.55 + .15 * (i + 1), .22, 0)
place(tick(2400, .03), 7.9, .2, -.2)           # copy
place(thump(140), 8.95, .5, .5)                # paste lands
place(whoosh(.45), 11.98, .14, 0)              # file in flight
place(thump(120), 12.38, .45, -.1)             # file lands
place(tick(1567, .2) + tick(2093, .25), 12.75, .1, .4)
place(tick(1318, .25), 15.5, .14, 0)           # paired
place(tick(1975, .35), 15.62, .14, 0)
place(whoosh(.5), 16.55, .2, 0)                # collapse
place(thump(90), 17.33, .6, 0)

np.save("out/mix.npy", bus)
st.finish("out/picture.mp4", "out/seamwalk-film.mp4", SEC, film.FPS, bed=bus, lufs=-15)
print("ok")
