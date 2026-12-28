#!/usr/bin/env python3
"""Tests for check_english.py: a planted German line is found, clean English and the marker pass."""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_english as ce  # noqa: E402


class CheckEnglishTest(unittest.TestCase):
    def test_finds_planted_german(self):
        for line in ['fmt.Println("Rechner nicht erreichbar")', "// Größe der Datei", 'return "fehler"' + " und mehr"]:
            self.assertTrue(ce.findings("x.go", line), line)

    def test_finds_german_quotes_and_words(self):
        for line in [
            "// answers \u201eunknown request\u201c in its own field names",
            "// a lone closing \u201cquote",
            'c.endSend(s, "Verbindung verloren", s.last)',
            'log.Printf("Start fehlgeschlagen: %v", err)',
            "// Wartet kurz, dann weiter",
            "const get = () => 'dark'; // lokal: immer Dark Mode",
        ]:
            self.assertTrue(ce.findings("x.go", line), line)

    def test_english_quotes_pass(self):
        self.assertEqual(ce.findings("x.js", "toast('Another \u201cname\u201d is already paired')"), [])

    def test_clean_english_passes(self):
        text = "\n".join(
            [
                "// Load reads config.json and names the file in every error.",
                'fmt.Println("machine-b is not reachable")',
                "The MIT license; a process may die; was, also, so, an, in, man, hat.",
            ]
        )
        self.assertEqual(ce.findings("x.go", text), [])

    def test_translations_keep_their_own_words(self):
        self.assertEqual(ce.findings("README.es.md", "las demás máquinas"), [])
        self.assertEqual(ce.findings("README.pt-BR.md", "as transições das máquinas"), [])
        self.assertTrue(ce.findings("README.md", "das Netz"))
        self.assertTrue(ce.findings("README.pt-BR.md", "Rechner"))

    def test_marker_allows_a_line(self):
        self.assertEqual(ce.findings("x.go", 'old := "eingabe" // german-ok: what 0.6.0 sends über'), [])

    def test_allowed_places(self):
        self.assertTrue(ce.allowed("docs/entscheidungen/2026-12-08-gui.md"))
        self.assertTrue(ce.allowed("internal/legacy/legacy.go"))
        self.assertFalse(ce.allowed("internal/node/node.go"))
        self.assertFalse(ce.allowed("docs/decisions/2026-12-08-gui.md"))


if __name__ == "__main__":
    unittest.main()
