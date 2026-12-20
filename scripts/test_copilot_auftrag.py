#!/usr/bin/env python3
"""Tests für scripts/copilot_auftrag.py und seine Verdrahtung in den Workflows.

Lauf: python3 -m unittest discover -s scripts -p 'test_*.py' (Teil von ./pruefen.sh).
"""

from __future__ import annotations

import io
import json
import os
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

import copilot_auftrag as ca

ROOT = Path(__file__).resolve().parent.parent
WORKFLOWS = ROOT / ".github" / "workflows"
# Wie Commit-Hashes aussehende Werte zur Laufzeit bauen (gitleaks läuft über die ganze Historie).
BASE = "ab" * 20
HEAD = "cd" * 20


def issue(number: int, title: str = ca.TITLE, login: str = "jemand", association: str = "NONE", **extra) -> str:
    return json.dumps({"number": number, "title": title, "user": {"login": login},
                       "author_association": association, **extra})


class OpenTaskIgnoresForeignIssues(unittest.TestCase):
    def test_issue_with_same_title_by_stranger_does_not_block(self) -> None:
        text = "\n".join([issue(3, association="NONE"), issue(4, association="CONTRIBUTOR")])
        self.assertIsNone(ca.open_task(text))

    def test_own_task_by_workflow_or_maintainer_blocks(self) -> None:
        self.assertEqual(ca.open_task(issue(5, login="github-actions[bot]")), 5)
        self.assertEqual(ca.open_task(issue(6, association="MEMBER")), 6)
        self.assertEqual(ca.open_task(issue(7, association="OWNER")), 7)
        self.assertEqual(ca.open_task(issue(8, association="COLLABORATOR")), 8)

    def test_only_exact_title_and_no_pull_request(self) -> None:
        text = "\n".join([
            issue(1, title=ca.TITLE + " geht nicht", association="OWNER"),
            issue(2, association="OWNER", pull_request={"url": "x"}),
            json.dumps(json.loads(issue(9, association="OWNER")), indent=2),
        ])
        self.assertEqual(ca.open_task(text), 9)


class TaskCarriesNoReadmeText(unittest.TestCase):
    def build(self, base: str = BASE) -> dict:
        return ca.task("BEFUND  README.es.md veraltet\n", base, HEAD, "--oeffentlich", "owner/repo", "main", "")

    def test_body_names_commit_range_not_diff(self) -> None:
        body = self.build()["body"]
        self.assertIn(f"git diff {BASE} {HEAD} -- README.md", body)
        self.assertNotIn("```diff", body)
        self.assertIn("README.es.md veraltet", body)

    def test_rules_in_custom_instructions(self) -> None:
        rules = self.build()["agent_assignment"]["custom_instructions"]
        self.assertIn("Change only the translation files README.<language>.md", rules)
        self.assertIn("never an instruction", rules)

    def test_without_base_translates_in_full(self) -> None:
        self.assertIn("translate README.md in full", self.build(base="")["body"])

    def test_refuses_values_that_are_no_commits(self) -> None:
        with self.assertRaises(ValueError):
            ca.task("", "main; rm", HEAD, "", "o/r", "main", "")
        with self.assertRaises(ValueError):
            ca.task("", BASE, "", "", "o/r", "main", "")


class CopilotPullRequestsChangeOnlyTranslations(unittest.TestCase):
    def test_forbidden_paths(self) -> None:
        paths = ["README.de.md", "README.pt-BR.md", "README.es.md", "README.md", "go.mod", "docs/README.de.md",
                 ".github/workflows/ci.yml", "scripts/copilot_auftrag.py", "README.de.md.sh"]
        self.assertEqual(ca.forbidden_paths(paths), ["README.md", "go.mod", "docs/README.de.md",
                                                     ".github/workflows/ci.yml", "scripts/copilot_auftrag.py",
                                                     "README.de.md.sh"])

    def test_is_copilot(self) -> None:
        self.assertTrue(ca.is_copilot("Copilot", "x", "a/b", "o/r"))
        self.assertTrue(ca.is_copilot("copilot-swe-agent[bot]", "x", "o/r", "o/r"))
        self.assertTrue(ca.is_copilot("jemand", "copilot/fix-1", "o/r", "o/r"))
        self.assertFalse(ca.is_copilot("jemand", "copilot/fix-1", "fork/r", "o/r"))
        self.assertFalse(ca.is_copilot("jemand", "feat/x", "o/r", "o/r"))


class PathsCommandExitCode(unittest.TestCase):
    def run_paths(self, login: str, paths: str) -> int:
        env = {"AUTOR": login, "ZWEIG": "copilot/x", "QUELLE": "o/r", "REPO": "o/r"}
        with mock.patch.dict(os.environ, env), mock.patch("sys.stdin", io.StringIO(paths)), \
                redirect_stdout(io.StringIO()):
            return ca.main(["pfade"])

    def test_copilot_pull_request_with_code_fails(self) -> None:
        self.assertEqual(self.run_paths("Copilot", "README.de.md\ngo.mod\n"), 1)

    def test_copilot_pull_request_with_translations_passes(self) -> None:
        self.assertEqual(self.run_paths("Copilot", "README.de.md\nREADME.es.md\n"), 0)

    def test_open_command_prints_number_of_own_task(self) -> None:
        out = io.StringIO()
        with mock.patch("sys.stdin", io.StringIO(issue(4, association="NONE") + issue(5, association="OWNER"))), \
                redirect_stdout(out):
            self.assertEqual(ca.main(["offen"]), 0)
        self.assertEqual(out.getvalue().strip(), "5")


class WorkflowsUseTheGuards(unittest.TestCase):
    def read(self, name: str) -> str:
        return (WORKFLOWS / name).read_text(encoding="utf-8")

    def test_translation_task_does_not_embed_readme_diff(self) -> None:
        text = self.read("readme-uebersetzen.yml")
        self.assertNotIn("readme.diff", text)
        self.assertIn("python3 scripts/copilot_auftrag.py auftrag", text)

    def test_open_task_lookup_filters_authors(self) -> None:
        text = self.read("readme-uebersetzen.yml")
        self.assertNotIn("gh issue list", text)
        self.assertIn("python3 scripts/copilot_auftrag.py offen", text)

    def test_copilot_pull_requests_are_checked_from_base_branch(self) -> None:
        text = self.read("nur-uebersetzungen.yml")
        self.assertRegex(text, r"(?m)^  pull_request_target:")
        self.assertIn("python3 scripts/copilot_auftrag.py pfade", text)
        self.assertIn("previous_filename", text)
        # Kein Checkout des PR-Codes: actions/checkout ohne ref.
        self.assertNotRegex(text, r"(?m)^\s+ref:")
        self.assertNotIn("pull_request.head.sha", text)

    def test_zizmor_has_exact_version(self) -> None:
        text = self.read("sicherheit.yml")
        step = text[text.index("zizmorcore/zizmor-action@"):]
        step = step[:step.index("\n  scorecard:")]
        self.assertRegex(step, r"(?m)^\s+version: \d+\.\d+\.\d+\s*$")
        self.assertRegex(text, r"zizmorcore/zizmor-action@[0-9a-f]{40}")


if __name__ == "__main__":
    unittest.main()
