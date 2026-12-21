# seamwalk film (README), 2026-12-21

Made with cinetic-studio (https://github.com/Leonxlnx/cinetic, MIT). 20 s, 1920×1080, 60 fps, stereo AAC, −15 LUFS, true peak −0.9 dBTP.

Source of the film at the top of the README (`docs/media/seamwalk-film.gif`, video with sound `docs/media/seamwalk-film.mp4`).

- `film.py`: picture (Skia). Scenes: mouse across the seam → keyboard follows (DE layout on a US laptop) →
  Ctrl+C / Ctrl+V with an image → `seamwalk send … --to machine-a` → new machine by 6-digit code →
  the screens turn into the logo.
- `audio.py`: music and sounds, generated entirely synthetically (no foreign recordings, no license obligations).
- The interface is a re-creation (colors and font from `internal/gui/web/app.css`), commands and
  messages follow the README. The flying file badge is an illustration.

Rebuild:

    export CINETIC_SCRIPTS=<cinetic-studio>/scripts   # https://github.com/Leonxlnx/cinetic
    PY=python   # with numpy, scipy, skia-python, opencv-python-headless
    # working folder with film.py and audio.py; copy the result to docs/media/ afterwards
    rm -f out/picture.mp4 out/seamwalk-film.mp4
    $PY film.py render out/picture.mp4 && $PY audio.py
    ffmpeg -i out/seamwalk-film.mp4 -vf "fps=20,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=sierra2_4a:diff_mode=rectangle" -loop 0 out/seamwalk-film.gif

Check: `review.py --web` without errors; the tempo check reports calm spots at 5.4–6.8 s and 9.3–10.7 s (typing and paste results stay on purpose).
