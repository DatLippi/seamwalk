"""Replace this machine's real network addresses on the Pair screenshot with documentation addresses (RFC 5737).

    python scripts/gui/clean_pair.py assets/generated/gui/pair.png
Rows measured on the 1440×900 screenshot: step 2 (y 423–436, from x 459) and the second row of step 3 (y 473–482).
"""
import sys

import numpy as np
import skia

path = sys.argv[1]
img = skia.Image.open(path)
surf = skia.Surface(img.width(), img.height())
c = surf.getCanvas()
c.drawImage(img, 0, 0)
bg = skia.Paint(Color=skia.Color(23, 26, 33))
c.drawRect(skia.Rect.MakeLTRB(455, 417, 805, 442), bg)
c.drawRect(skia.Rect.MakeLTRB(320, 467, 500, 489), bg)
mono = skia.Font(skia.Typeface("JetBrainsMono Nerd Font"), 13.8)
txt = skia.Paint(Color=skia.Color(232, 234, 240), AntiAlias=True)
c.drawString("192.0.2.10:22739", 459, 434, mono, txt)
c.drawString("192.0.2.10:22739", 325, 483, mono, txt)
surf.makeImageSnapshot().save(path, skia.kPNG)
print("cleaned", path)
