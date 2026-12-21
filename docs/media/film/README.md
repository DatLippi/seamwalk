# seamwalk-Film (README), 2026-12-21

Erstellt mit cinetic-studio (https://github.com/Leonxlnx/cinetic, MIT). 20 s, 1920×1080, 60 fps, Stereo-AAC, −15 LUFS, True Peak −0,9 dBTP.

Quelle des Films oben in der README (`docs/media/seamwalk-film.gif`, Video mit Ton `docs/media/seamwalk-film.mp4`).

- `film.py`: Bild (Skia). Szenen: Maus über die Naht → Tastatur folgt (DE-Layout auf US-Laptop) →
  Strg+C / Strg+V mit Bild → `seamwalk senden … --an rechner-a` → neuer Rechner per 6-stelligem Code →
  Bildschirme werden zum Logo.
- `audio.py`: Musik und Geräusche, komplett synthetisch erzeugt (keine fremden Aufnahmen, keine Lizenzpflichten).
- Bedienoberfläche ist nachgestellt (Farben und Schrift aus `internal/gui/web/app.css`), Befehle und
  Meldungen folgen der README. Der fliegende Datei-Ausweis ist eine Veranschaulichung.

Neu bauen:

    export CINETIC_SCRIPTS=<cinetic-studio>/scripts   # https://github.com/Leonxlnx/cinetic
    PY=python   # mit numpy, scipy, skia-python, opencv-python-headless
    # Arbeitsordner mit film.py und audio.py; Ergebnis danach nach docs/media/ kopieren
    rm -f out/picture.mp4 out/seamwalk-film.mp4
    $PY film.py render out/picture.mp4 && $PY audio.py
    ffmpeg -i out/seamwalk-film.mp4 -vf "fps=20,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=sierra2_4a:diff_mode=rectangle" -loop 0 out/seamwalk-film.gif

Prüfung: `review.py --web` ohne Fehler; Tempo-Prüfung meldet ruhige Stellen bei 5,4–6,8 s und 9,3–10,7 s (Tipp- und Einfüge-Ergebnis stehen bewusst).
