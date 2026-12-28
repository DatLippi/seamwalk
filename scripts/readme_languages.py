"""README variants of a repo: English source, translations, language bar (rule A4, since 2026-12-08).

The README of an own repo is English (`README.md`). It always comes with a German translation (`README.de.md`), and
public repos add `README.es.md` and `README.pt-BR.md`.

- `stamp`: puts the line `<!-- translated-from: README.md sha256:<12 characters> -->` into every translation and
  writes the language bar between `<!-- languages:start -->` and `<!-- languages:end -->` into every variant
  (right below the first heading). Run it after the translations are brought up to date.
- `check`: reports missing variants, stale translations (the checksum no longer matches) and missing bars.

The checksum covers `README.md` without the content of the automatic sections (`<!-- readme-ai:…:start/end -->`)
and without the language bar. A new badge or directory tree therefore does not make a translation stale.

This is a translated copy of `readme_sprachen.py` from `dev/ablage` (also in `dev/readme-vorlage` and the repos it is
built into): the GitHub workflow `readme-translate.yml` checks and stamps with it. The stamp and the language bar are
the same as in the original, and the old command names of the original (see COMMAND_ALIASES) still work.
"""
from __future__ import annotations

import hashlib
import re
from pathlib import Path

SOURCE = "README.md"
# Order of the bar; (file name, name in its own language)
LANGUAGES = [
    ("README.md", "English"),
    ("README.de.md", "Deutsch"),
    ("README.es.md", "Español"),
    ("README.pt-BR.md", "Português (BR)"),
]
REQUIRED = ["README.de.md"]
REQUIRED_PUBLIC = ["README.de.md", "README.es.md", "README.pt-BR.md"]

BAR_START = "<!-- languages:start -->"
BAR_END = "<!-- languages:end -->"
STAMP_RE = re.compile(r"<!-- translated-from: README\.md sha256:([0-9a-f]{12}) -->\n?")
BAR_RE = re.compile(re.escape(BAR_START) + r".*?" + re.escape(BAR_END) + r"\n?", re.S)
SECTION_RE = re.compile(r"(<!-- readme-ai:([\w-]+):start -->).*?(<!-- readme-ai:\2:end -->)", re.S)

# Old command names of the German original, still accepted.
COMMAND_ALIASES = {"stempeln": "stamp", "pruefen": "check"}  # german-ok: old command names of the original
PUBLIC_ALIAS = "--oeffentlich"


def checksum(text: str) -> str:
    """sha256 of the source without the language bar and without the content of the readme-ai sections, first 12
    characters."""
    t = BAR_RE.sub("", text)
    t = SECTION_RE.sub(r"\1\3", t)
    t = "\n".join(z.rstrip() for z in t.strip().splitlines())
    return hashlib.sha256(t.encode("utf-8")).hexdigest()[:12]


def variants(d: Path) -> list[str]:
    """Existing README variants in the order of the bar."""
    return [n for n, _ in LANGUAGES if (d / n).is_file()]


def bar(own: str, present: list[str]) -> str:
    parts = []
    for name, language in LANGUAGES:
        if name not in present:
            continue
        parts.append(f"**{language}**" if name == own else f"[{language}]({name})")
    return f"{BAR_START}\n{' · '.join(parts)}\n{BAR_END}\n"


def set_bar(text: str, new: str) -> str:
    """Replaces the existing bar or puts it below the first heading (otherwise at the start)."""
    if BAR_RE.search(text):
        return BAR_RE.sub(lambda _m: new, text, count=1)
    m = re.search(r"(?m)^#\s.*\n", text)
    if m:
        return text[: m.end()] + "\n" + new + text[m.end():]
    return new + "\n" + text


def set_stamp(text: str, digest: str) -> str:
    line = f"<!-- translated-from: README.md sha256:{digest} -->\n"
    if STAMP_RE.search(text):
        return STAMP_RE.sub(lambda _m: line, text, count=1)
    return line + text


def stamp(d: Path) -> list[str]:
    """Bar in every variant, stamp in every translation. Returns the changed files."""
    source = d / SOURCE
    if not source.is_file():
        return []
    present = variants(d)
    changed = []
    for name in present:
        p = d / name
        old = p.read_text(encoding="utf-8")
        new = set_bar(old, bar(name, present))
        if name != SOURCE:
            new = set_stamp(new, checksum(source.read_text(encoding="utf-8")))
        if new != old:
            p.write_text(new, encoding="utf-8")
            changed.append(name)
    return changed


def findings(d: Path, public: bool = False) -> list[str]:
    """Missing variants, stale translations, missing bars. Empty means: all fine."""
    source = d / SOURCE
    if not source.is_file():
        return [f"{SOURCE} missing"]
    b = []
    if re.search(r"(?m)^#+\s*Stand\b", source.read_text(encoding="utf-8", errors="replace")):
        b.append(f"{SOURCE} is still German (section \"Stand\" instead of \"Status\")")
    for name in REQUIRED_PUBLIC if public else REQUIRED:
        if not (d / name).is_file():
            b.append(f"{name} missing")
    digest = checksum(source.read_text(encoding="utf-8"))
    present = variants(d)
    for name in present:
        t = (d / name).read_text(encoding="utf-8", errors="replace")
        if len(present) > 1 and not BAR_RE.search(t):
            b.append(f"{name} without language bar (readme_languages.py stamp)")
        if name == SOURCE:
            continue
        m = STAMP_RE.search(t)
        if not m:
            b.append(f"{name} without stamp translated-from (translate, then readme_languages.py stamp)")
        elif m.group(1) != digest:
            b.append(f"{name} out of date: README.md changed since the translation")
    return b


def main(argv: list[str]) -> int:
    import argparse

    argv = [COMMAND_ALIASES.get(x, x) for x in argv]
    argv = ["--public" if x == PUBLIC_ALIAS else x for x in argv]
    ap = argparse.ArgumentParser(prog="readme-languages", description=__doc__.split("\n\n")[0])
    ap.add_argument("command", choices=["stamp", "check"])
    ap.add_argument("repo", nargs="?", default=".")
    ap.add_argument("--public", action="store_true", help="also require README.es.md and README.pt-BR.md")
    a = ap.parse_args(argv)
    d = Path(a.repo).resolve()
    if a.command == "stamp":
        g = stamp(d)
        print(f"stamped: {', '.join(g)}" if g else "unchanged")
        return 0
    b = findings(d, a.public)
    for x in b:
        print(f"FINDING  {x}")
    if not b:
        print("ok: README variants complete and current")
    return 1 if b else 0


if __name__ == "__main__":  # standalone as a copy in other repos (readme-vorlage, GitHub workflow)
    import sys

    sys.exit(main(sys.argv[1:]))
