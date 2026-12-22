# seamwalk-Film (README), 2026-12-22

Erstellt mit cinetic-studio (https://github.com/Leonxlnx/cinetic, MIT). 40,9 s, 1920×1080, 60 fps, Stereo-AAC,
−15 LUFS, True Peak −1,8 dBTP.

Quelle des Films oben in der README (`docs/media/seamwalk-film.gif`, 15 fps, 800 px; Video mit Ton
`docs/media/seamwalk-film.mp4`).

- `film_geraete.py`: Bild (Skia). Ein Schreibtisch mit silbernem 13″-Notebook, Desktop mit Tastatur und Maus und
  dunklem 17″-Laptop. Szenen: Maus wandert über die Nähte → Tastatur folgt und tippt eine To-do-Liste auf dem Laptop,
  der erste Punkt wird abgehakt → Ctrl+C / Ctrl+V mit Bild → `seamwalk send vacation.jpg --to laptop` → die
  Bildschirme werden zum Logo.
- `film.py`: gemeinsame Farben, Schrift und Zeichenhilfen (rendert für sich allein noch den früheren 20-s-Film).
- `audio_geraete.py`: Musik und Geräusche. Klicks, Tasten und Wischgeräusche sind synthetisch; die Musik ist ein
  eigener Lofi-Track (88 BPM), erzeugt mit Google Flow Music (Lyria 4). Der bezahlte Tarif erlaubt die Nutzung; die
  Nennung „Music generated with Google Flow Music (Lyria 4)“ steht freiwillig unter dem Film.
- **Auf den Takt geschnitten:** Jedes Ereignis (Gerätewechsel, Klick, Kopieren/Einfügen, Dateiversand, Logo) liegt auf
  dem Beat-Raster des Tracks; das Bild läuft über eine stückweise lineare Zeitkarte (`film_time`/`out_time` in
  `film_geraete.py`). Der Groove setzt bei 0:02,7 ein, bei 0:35,5 wird der Track ruhig und das Logo erscheint.
- Bedienoberfläche ist nachgestellt (Farben und Schrift aus `internal/gui/web/app.css`). Der Befehl nutzt die
  englischen Aliase; deutsch lautet er `seamwalk senden vacation.jpg --an laptop`.

Neu bauen (die Musikdatei liegt nicht im Repo; `TRACK` wählt den Track aus `TRACKS`, Standard `ai-lofi`):

    export CINETIC_SCRIPTS=<cinetic-studio>/scripts   # https://github.com/Leonxlnx/cinetic
    export MUSIC_DIR=<ordner mit ai-lofi.m4a>
    PY=python   # mit numpy, scipy, skia-python, opencv-python-headless; Noto-Schriften
    $PY film_geraete.py render out/picture.mp4
    PICTURE=out/picture.mp4 OUT=out/seamwalk-film.mp4 $PY audio_geraete.py
    ffmpeg -i out/seamwalk-film.mp4 -vf "fps=15,scale=800:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=sierra2_4a:diff_mode=rectangle" -loop 0 out/seamwalk-film.gif

Anpassung an cinetic-studio: `stage.finish()` füllt den Ton beim Lautheitsausgleich auf volle Sekunden auf; damit Bild
und Ton gleich lang sind, hängt unser Stand an den `loudnorm`-Filter `,atrim=end=<sekunden>` an.

Prüfung: `review.py` ohne Fehler (−15,0 LUFS, −1,8 dBTP). Ruhig bleibt bewusst das Logo am Ende (ab 0:36,5).
