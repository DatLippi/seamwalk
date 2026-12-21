#!/usr/bin/env python3
"""Finds German left in the tracked files of seamwalk.

seamwalk is written in English. This check reads every file git tracks (or the paths given), skips the places that
are German on purpose (the German README translation, the German originals of the docs, released changelog
entries, the migration of 0.6.0 settings), and reports each line with an umlaut, an ß, German quotation marks or a German word.

Usage:
  scripts/check_english.py            check the repository, exit 1 on a finding
  scripts/check_english.py PATH...    check only these files
  scripts/check_english.py --count    print only the number of findings per file
"""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path

# Places that are German on purpose. A pattern ends in "/" for a folder.
ALLOWED = (
    "README.de.md",
    "CHANGELOG.md",  # released entries stay as they were published
    "docs/plaene/",  # German originals, kept next to the English main variants
    "docs/entscheidungen/",
    "docs/berichte/",
    "docs/media/film/README.de.md",
    "sessions/",
    "work/",
    ".100x/",
    "internal/legacy/",  # reads the German keys of 0.6.0 settings
    "cmd/seamwalk/renamed.go",  # old command names of 0.6.0
    "verify/edits/settings-migration.json",  # mutations of internal/legacy quote its old names
    "verify/edits/settings-migration-waits.json",
    "verify/edits/command-aliases.json",  # mutations of renamed.go
    "cmd/seamwalk/renamed_test.go",
    "scripts/check_english.py",  # its own word list
    "scripts/test_check_english.py",
    "verify/history.tsv",  # past runs, as they were logged
    "verify/red/",
    "verify/mutation/",
)

# A line may carry this marker when it must quote German (a test that feeds an old peer's message, for example).
MARKER = "german-ok"

# Unambiguous German words: never English words, compared case-sensitively.
WORDS = set(
    """
    und nicht ist mit für eine einen einem einer eines wird werden wurde oder auf dem den des der das zu vom beim
    nach wenn auch noch nur sich wie über ohne dass sind kein keine keinen schon bitte jetzt gibt sonst danach damit
    weil zum zur ins aus bis hier dort beide beiden muss soll kann darf alle alles etwa sowie gleich läuft
    Der Die Das Ein Eine Wenn Für Mit Bei Nach Ohne Auch Noch Nur Sonst Damit Weil Hier Dort Alle
    Rechner Nachbar Nachbarn Kante Kanten Seite Seiten gekoppelt koppeln Kopplung entkoppeln Dienst Einstellungen
    Zwischenablage Diktat Fehler Datei Dateien Ordner Übergang Übergänge Anordnung anordnen Besuch Tastatur Maus
    Notbremse Taste Belegung Aufnahme Karte Netz Platz abseits drueben druecken loslassen wechseln umschalten
    nahtlos halten gesperrt sperren abweisen pruefen einrichten vorfuehren Vorführung kopflos Oberfläche Leiste
    erreichbar Antwort Anfrage Nachricht Grund Hinweis Prüfung prüfen
    Verbindung Verbindungen verloren Fehlversuch Fehlversuche Anmeldung Ergebnis Einstellung Rechnername Gerät Geraet
    lokal immer fehlgeschlagen wartet kurz weiter dann sonst bereits gestartet beendet gespeichert geladen
    Bildschirm Fenster Schlüssel Schluessel Zertifikat Sitzung Versuch Versuche abgebrochen Warteschlange Mikrofon
    Sprache Befehl Befehle Ausgabe Eingabe Benutzer Nutzer Anzeige Schritt Beispiel Ende Wert Werte Zustand Zeit
    Zeichen Ziel Bereich Pfad Verzeichnis Zugriff Berechtigung Rechte Hersteller Freigabe Neustart Abschnitt Abgleich
    Auftrag Vorschlag Entscheidung Bericht Meldung Warnung Richtung Bewegung Absturz Kennwort Passwort Schalter
    verbunden getrennt gefunden geschrieben gespeichert gesendet empfangen
    """.split()
)

UMLAUT = re.compile(r"[äöüÄÖÜß]")
# German quotation marks: the low opening „ (U+201E) always, and the closing “ (U+201C) when the line has no English
# closing ” (U+201D), because English writes “…” and German „…“.
LOW_QUOTE = "\u201e"
HIGH_QUOTE = "\u201c"
ENGLISH_CLOSE = "\u201d"


def german_quote(line: str) -> bool:
    return LOW_QUOTE in line or (HIGH_QUOTE in line and ENGLISH_CLOSE not in line)

# Every letter counts as part of a word, so "demás" (Spanish) stays one token instead of "dem" and "s".
TOKEN = re.compile(r"[^\W\d_]+")
# Words of the README translations that are also ordinary words of their own language (Portuguese "das" = "of the").
NOT_GERMAN_IN = {".pt-BR.md": {"das"}}
# Binary and generated files that cannot hold prose.
SKIP_SUFFIX = (".png", ".jpg", ".jpeg", ".gif", ".webp", ".mp4", ".webm", ".ico", ".woff", ".woff2", ".sum", ".pem")


def allowed(path: str) -> bool:
    return any(path == a or (a.endswith("/") and path.startswith(a)) for a in ALLOWED)


def findings(path: str, text: str) -> list[tuple[int, str]]:
    out = []
    words = WORDS - next((w for suffix, w in NOT_GERMAN_IN.items() if path.endswith(suffix)), set())
    for no, line in enumerate(text.splitlines(), 1):
        if MARKER in line:
            continue
        hit = UMLAUT.search(line) or german_quote(line)
        word = None if hit else next((t for t in TOKEN.findall(line) if t in words), None)
        if hit or word:
            out.append((no, line.strip()[:160]))
    return out


def tracked(root: Path) -> list[str]:
    res = subprocess.run(["git", "-c", "core.quotepath=off", "ls-files", "-z"], cwd=root, capture_output=True, check=True)
    return [p for p in res.stdout.decode().split("\0") if p]


def main(argv: list[str]) -> int:
    count = "--count" in argv
    args = [a for a in argv if a != "--count"]
    root = Path(__file__).resolve().parent.parent
    paths = args or tracked(root)
    total = 0
    for p in paths:
        rel = Path(p).resolve().relative_to(root).as_posix() if Path(p).is_absolute() or Path(p).exists() else p
        if not args and allowed(rel):
            continue
        if rel.endswith(SKIP_SUFFIX):
            continue
        f = root / rel
        try:
            text = f.read_text(encoding="utf-8")
        except (UnicodeDecodeError, FileNotFoundError, IsADirectoryError):
            continue
        # The file name itself counts too.
        name_hit = UMLAUT.search(rel) or any(t in WORDS for t in TOKEN.findall(Path(rel).stem))
        found = findings(rel, text)
        if name_hit:
            found.insert(0, (0, "file name"))
        if not found:
            continue
        total += len(found)
        if count:
            print(f"{len(found):6d}  {rel}")
            continue
        for no, line in found:
            print(f"{rel}:{no}: {line}")
    if total:
        print(f"check_english: {total} German lines", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
