"""Contract tests for scripts/gofmt-changed.py.

The gate exists because this repository keeps Go files that were never
formatted. The cases below are the ones that made the difference between a gate
that helps and one that goes red on day one: an old unformatted file that the
change did not touch must not count, a changed unformatted file must count, and
formatting it again must clear the gate.
"""

from __future__ import annotations

import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from ci_test_support import load

UNFORMATTED = "package demo\n\nfunc  Bad( )  int { return 1 }\n"
FORMATTED = "package demo\n\nfunc Bad() int { return 1 }\n"


def git(worktree: str, *args: str) -> None:
    subprocess.run(["git", "-C", worktree, *args], check=True, capture_output=True, text=True)


def write(worktree: str, name: str, content: str) -> None:
    path = os.path.join(worktree, name)
    os.makedirs(os.path.dirname(path), exist_ok=True) if os.path.dirname(name) else None
    with open(path, "w", encoding="utf-8") as handle:
        handle.write(content)


class GofmtChangedTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.gate = load("gofmt_changed")

    def setUp(self) -> None:
        self.dir = tempfile.mkdtemp()
        git(self.dir, "init", "-b", "main")
        git(self.dir, "config", "user.email", "test@example.com")
        git(self.dir, "config", "user.name", "Test")

    def commit(self, message: str) -> None:
        git(self.dir, "add", "-A")
        git(self.dir, "commit", "-m", message)

    def test_an_old_unformatted_file_the_change_did_not_touch_does_not_fail(self):
        write(self.dir, "old.go", UNFORMATTED)
        self.commit("Add an old file that was never formatted")
        write(self.dir, "product.go", FORMATTED)
        self.commit("Add a formatted file")
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 0)

    def test_a_changed_unformatted_file_fails_and_is_named(self):
        write(self.dir, "product.go", FORMATTED)
        self.commit("Add a formatted file")
        write(self.dir, "product.go", UNFORMATTED)
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 1)
        self.assertIn("product.go", self.gate.unformatted(["product.go"], self.dir))

    def test_formatting_the_change_again_clears_the_gate(self):
        write(self.dir, "product.go", FORMATTED)
        self.commit("Add a formatted file")
        write(self.dir, "product.go", UNFORMATTED)
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 1)
        write(self.dir, "product.go", FORMATTED)
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 0)

    def test_an_untracked_unformatted_file_fails(self):
        write(self.dir, "product.go", FORMATTED)
        self.commit("Add a formatted file")
        write(self.dir, "fresh.go", UNFORMATTED)
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 1)
        self.assertIn("fresh.go", self.gate.unformatted(["fresh.go"], self.dir))

    def test_a_file_deleted_by_the_change_is_not_reported(self):
        write(self.dir, "gone.go", UNFORMATTED)
        self.commit("Add a file")
        os.remove(os.path.join(self.dir, "gone.go"))
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 0)

    def test_a_commit_that_touches_no_go_file_passes(self):
        write(self.dir, "notes.md", "# notes\n")
        self.commit("Add notes")
        self.assertEqual(self.gate.changed_go_files(self.dir), [])
        self.assertEqual(self.gate.main(["gofmt_changed.py", self.dir]), 0)


if __name__ == "__main__":
    unittest.main()
