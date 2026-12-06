"""dev/release-check.sh: the release workflow's first step, which refuses a tag.

A tag is released only when it is v<version.Number> and CHANGELOG.md has notes
for that version. Anything else fails here, before a binary is built -- a
release whose archives say one version and whose tag says another cannot be
fixed by re-running it, only by deleting the release and the tag after people
may have downloaded them.

Run against a stand-in tree, as test_release_packaging does: a main package
that answers --version with 9.9.9, beside the real dev/release-check.sh and
dev/release-notes.py.
"""
import os
import shutil
import subprocess
import tempfile
import unittest

from _load import ROOT
from test_release_packaging import GO_ENV, write

MAIN_GO = """\
package main

import "fmt"

func main() { fmt.Println("antler 9.9.9 (abc1234, 2026-01-01)") }
"""

CHANGELOG = "# Changelog\n\n## Unreleased\n\n## 9.9.9\n\nWhat 9.9.9 changed.\n\n## 9.9.8\n\nOlder.\n"


@unittest.skipUnless(shutil.which("go"), "go is not on PATH")
class ReleaseCheck(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="release-check-")
        self.addCleanup(shutil.rmtree, self.tmp)
        self.tree = os.path.join(self.tmp, "tree")
        write(os.path.join(self.tree, "go.mod"), "module example.com/standin\n\ngo 1.21\n")
        write(os.path.join(self.tree, "cmd", "antler", "main.go"), MAIN_GO)
        write(os.path.join(self.tree, "CHANGELOG.md"), CHANGELOG)
        os.makedirs(os.path.join(self.tree, "dev"))
        for script in ("release-check.sh", "release-notes.py"):
            shutil.copy2(os.path.join(ROOT, "dev", script), os.path.join(self.tree, "dev", script))

    def check(self, *args):
        return subprocess.run([os.path.join(self.tree, "dev", "release-check.sh"), *args],
                              capture_output=True, text=True, env=dict(os.environ, **GO_ENV),
                              cwd=self.tmp)

    def refused(self, r, *says):
        self.assertEqual(r.returncode, 1, r.stderr)
        self.assertEqual(r.stdout, "")
        for s in says:
            self.assertIn(s, r.stderr)

    def test_the_tag_of_the_built_version_with_notes_is_released(self):
        r = self.check("v9.9.9")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "9.9.9\n")

    def test_a_tag_that_is_not_the_built_version_is_refused_naming_both(self):
        # 9.9.8 has notes: it is the version, not the CHANGELOG, that refuses.
        self.refused(self.check("v9.9.8"), "v9.9.8", "9.9.9", "version.Number")

    def test_a_tag_that_is_not_v_and_a_release_version_is_refused(self):
        for tag in ("9.9.9", "v9.9", "v9.9.9-rc.1", "release-9.9.9"):
            self.refused(self.check(tag), tag)

    def test_a_version_without_notes_is_refused(self):
        write(os.path.join(self.tree, "CHANGELOG.md"), "# Changelog\n\n## Unreleased\n\n- a change\n\n## 9.9.8\n\nOlder.\n")
        self.refused(self.check("v9.9.9"), "no section for 9.9.9")

    def test_no_tag_is_a_usage_error(self):
        r = self.check()
        self.assertEqual(r.returncode, 2)
        self.assertIn("usage", r.stderr)


if __name__ == "__main__":
    unittest.main()
