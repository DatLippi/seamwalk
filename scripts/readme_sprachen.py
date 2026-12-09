"""README-Fassungen eines Repos: englische Quelle, Übersetzungen, Sprachleiste (Regel A4, seit 2026-12-08).

Die README eines eigenen Repos ist englisch (`README.md`). Dazu gehört immer eine deutsche Übersetzung
(`README.de.md`), in öffentlichen Repos zusätzlich `README.es.md` und `README.pt-BR.md`.

- `stempeln`: setzt in jede Übersetzung die Zeile `<!-- translated-from: README.md sha256:<12 Zeichen> -->` und
  schreibt in alle Fassungen die Sprachleiste zwischen `<!-- languages:start -->` und `<!-- languages:end -->`
  (direkt unter der ersten Überschrift). Aufrufen, nachdem die Übersetzungen nachgezogen sind.
- `pruefen`: meldet fehlende Fassungen, veraltete Übersetzungen (Prüfsumme passt nicht mehr) und fehlende Leisten.

Die Prüfsumme läuft über `README.md` ohne den Inhalt der automatischen Bereiche (`<!-- readme-ai:…:start/end -->`)
und ohne die Sprachleiste. Ein neuer Badge oder Verzeichnisbaum macht eine Übersetzung also nicht veraltet.

Eine unveränderte Kopie liegt als `scripts/readme_sprachen.py` in `dev/readme-vorlage` (und den Repos, in die sie
eingebaut ist): Der GitHub-Workflow `readme-uebersetzen.yml` prüft und stempelt damit. Geändert wird nur hier.
"""
from __future__ import annotations

import hashlib
import re
from pathlib import Path

QUELLE = "README.md"
# Reihenfolge der Leiste; (Dateiname, Name in der eigenen Sprache)
SPRACHEN = [
    ("README.md", "English"),
    ("README.de.md", "Deutsch"),
    ("README.es.md", "Español"),
    ("README.pt-BR.md", "Português (BR)"),
]
PFLICHT = ["README.de.md"]
PFLICHT_OEFFENTLICH = ["README.de.md", "README.es.md", "README.pt-BR.md"]

LEISTE_START = "<!-- languages:start -->"
LEISTE_ENDE = "<!-- languages:end -->"
STEMPEL_RE = re.compile(r"<!-- translated-from: README\.md sha256:([0-9a-f]{12}) -->\n?")
LEISTE_RE = re.compile(re.escape(LEISTE_START) + r".*?" + re.escape(LEISTE_ENDE) + r"\n?", re.S)
BEREICH_RE = re.compile(r"(<!-- readme-ai:([\w-]+):start -->).*?(<!-- readme-ai:\2:end -->)", re.S)


def pruefsumme(text: str) -> str:
    """sha256 der Quelle ohne Sprachleiste und ohne den Inhalt der readme-ai-Bereiche, erste 12 Zeichen."""
    t = LEISTE_RE.sub("", text)
    t = BEREICH_RE.sub(r"\1\3", t)
    t = "\n".join(z.rstrip() for z in t.strip().splitlines())
    return hashlib.sha256(t.encode("utf-8")).hexdigest()[:12]


def fassungen(d: Path) -> list[str]:
    """Vorhandene README-Fassungen in Leistenreihenfolge."""
    return [n for n, _ in SPRACHEN if (d / n).is_file()]


def leiste(eigene: str, vorhanden: list[str]) -> str:
    teile = []
    for name, sprache in SPRACHEN:
        if name not in vorhanden:
            continue
        teile.append(f"**{sprache}**" if name == eigene else f"[{sprache}]({name})")
    return f"{LEISTE_START}\n{' · '.join(teile)}\n{LEISTE_ENDE}\n"


def leiste_setzen(text: str, neu: str) -> str:
    """Ersetzt die vorhandene Leiste oder setzt sie unter die erste Überschrift (sonst an den Anfang)."""
    if LEISTE_RE.search(text):
        return LEISTE_RE.sub(lambda _m: neu, text, count=1)
    m = re.search(r"(?m)^#\s.*\n", text)
    if m:
        return text[: m.end()] + "\n" + neu + text[m.end():]
    return neu + "\n" + text


def stempel_setzen(text: str, summe: str) -> str:
    zeile = f"<!-- translated-from: README.md sha256:{summe} -->\n"
    if STEMPEL_RE.search(text):
        return STEMPEL_RE.sub(lambda _m: zeile, text, count=1)
    return zeile + text


def stempeln(d: Path) -> list[str]:
    """Leiste in allen Fassungen, Stempel in allen Übersetzungen. Gibt die geänderten Dateien zurück."""
    quelle = d / QUELLE
    if not quelle.is_file():
        return []
    vorhanden = fassungen(d)
    geaendert = []
    for name in vorhanden:
        p = d / name
        alt = p.read_text(encoding="utf-8")
        neu = leiste_setzen(alt, leiste(name, vorhanden))
        if name != QUELLE:
            neu = stempel_setzen(neu, pruefsumme(quelle.read_text(encoding="utf-8")))
        if neu != alt:
            p.write_text(neu, encoding="utf-8")
            geaendert.append(name)
    return geaendert


def befunde(d: Path, oeffentlich: bool = False) -> list[str]:
    """Fehlende Fassungen, veraltete Übersetzungen, fehlende Leisten. Leer heißt: in Ordnung."""
    quelle = d / QUELLE
    if not quelle.is_file():
        return [f"{QUELLE} fehlt"]
    b = []
    if re.search(r"(?m)^#+\s*Stand\b", quelle.read_text(encoding="utf-8", errors="replace")):
        b.append(f"{QUELLE} ist noch deutsch (Abschnitt „Stand“ statt „Status“)")
    for name in PFLICHT_OEFFENTLICH if oeffentlich else PFLICHT:
        if not (d / name).is_file():
            b.append(f"{name} fehlt")
    summe = pruefsumme(quelle.read_text(encoding="utf-8"))
    vorhanden = fassungen(d)
    for name in vorhanden:
        t = (d / name).read_text(encoding="utf-8", errors="replace")
        if len(vorhanden) > 1 and not LEISTE_RE.search(t):
            b.append(f"{name} ohne Sprachleiste (readme-sprachen stempeln)")
        if name == QUELLE:
            continue
        m = STEMPEL_RE.search(t)
        if not m:
            b.append(f"{name} ohne Stempel translated-from (übersetzen, dann readme-sprachen stempeln)")
        elif m.group(1) != summe:
            b.append(f"{name} veraltet: README.md hat sich seit der Übersetzung geändert")
    return b


def main(argv: list[str]) -> int:
    import argparse

    ap = argparse.ArgumentParser(prog="readme-sprachen", description=__doc__.split("\n\n")[0])
    ap.add_argument("befehl", choices=["stempeln", "pruefen"])
    ap.add_argument("repo", nargs="?", default=".")
    ap.add_argument("--oeffentlich", action="store_true", help="auch README.es.md und README.pt-BR.md verlangen")
    a = ap.parse_args(argv)
    d = Path(a.repo).resolve()
    if a.befehl == "stempeln":
        g = stempeln(d)
        print(f"gestempelt: {', '.join(g)}" if g else "unverändert")
        return 0
    b = befunde(d, a.oeffentlich)
    for x in b:
        print(f"BEFUND  {x}")
    if not b:
        print("ok: README-Fassungen vollständig und aktuell")
    return 1 if b else 0


if __name__ == "__main__":  # eigenständig als Kopie in fremden Repos (readme-vorlage, GitHub-Workflow)
    import sys

    sys.exit(main(sys.argv[1:]))
