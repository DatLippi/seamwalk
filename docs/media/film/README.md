# seamwalk film (README), 2026-12-22

Made with cinetic-studio (https://github.com/Leonxlnx/cinetic, MIT). 40.9 s, 1920×1080, 60 fps, stereo AAC,
−15 LUFS, true peak −1.8 dBTP.

Source of the film at the top of the README (`docs/media/seamwalk-film.gif`, 15 fps, 800 px; video with sound
`docs/media/seamwalk-film.mp4`).

- `film_devices.py`: picture (Skia). A desk with a silver 13″ notebook, a desktop with keyboard and mouse and a dark
  17″ laptop. Scenes: the mouse walks across the seams → the keyboard follows and types a to-do list on the laptop,
  the first item is ticked off → Ctrl+C / Ctrl+V with an image → `seamwalk send vacation.jpg --to laptop` → the
  screens turn into the logo.
- `film.py`: shared colors, font and drawing helpers (run on its own, it still renders the earlier 20 s film).
- `audio_devices.py`: music and sounds. Clicks, keys and swooshes are synthetic; the music is our own lofi track
  (88 BPM), generated with Google Flow Music (Lyria 4). The paid plan allows its use; the credit
  "Music generated with Google Flow Music (Lyria 4)" under the film is voluntary.
- **Cut to the beat:** every event (machine change, click, copy/paste, file sent, logo) sits on the track's beat grid;
  the picture runs through a piecewise linear time map (`film_time`/`out_time` in `film_devices.py`). The groove starts
  at 0:02.7, at 0:35.5 the track calms down and the logo appears.
- The interface is a re-creation (colors and font from `internal/gui/web/app.css`).

Rebuild (the music file is not in the repo; `TRACK` picks the track from `TRACKS`, default `ai-lofi`):

    export CINETIC_SCRIPTS=<cinetic-studio>/scripts   # https://github.com/Leonxlnx/cinetic
    export MUSIC_DIR=<folder with ai-lofi.m4a>
    PY=python   # with numpy, scipy, skia-python, opencv-python-headless; Noto fonts
    $PY film_devices.py render out/picture.mp4
    PICTURE=out/picture.mp4 OUT=out/seamwalk-film.mp4 $PY audio_devices.py
    ffmpeg -i out/seamwalk-film.mp4 -vf "fps=15,scale=800:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=sierra2_4a:diff_mode=rectangle" -loop 0 out/seamwalk-film.gif

Change to cinetic-studio: `stage.finish()` pads the sound to whole seconds during loudness normalization; so that
picture and sound have the same length, our copy appends `,atrim=end=<seconds>` to the `loudnorm` filter.

Check: `review.py` without errors (−15.0 LUFS, −1.8 dBTP). The logo at the end stays calm on purpose (from 0:36.5).
