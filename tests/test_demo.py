"""dev/demo/: the invented project a README GIF shows Claude reviewing.

The project is seeded into a public repository, so what is pinned here is what
the recording depends on: the default branch's tests pass, the pull request
carries one real slip (a tip truncated instead of rounded) that its own test
does not catch, and the content file names the issues and the branch the
seeding reads. Offline throughout: the project is copied to a temp directory
and run there, never from the checkout.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

from _load import ROOT

DEMO = os.path.join(ROOT, "dev", "demo")


def _copy_over(src, dst):
    shutil.copytree(src, dst, dirs_exist_ok=True,
                    ignore=shutil.ignore_patterns("__pycache__"))


def _python(cwd, *args):
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1")
    return subprocess.run([sys.executable, *args], cwd=cwd, env=env,
                          capture_output=True, text=True)


class ProjectTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.main = os.path.join(self.tmp, "main")
        _copy_over(os.path.join(DEMO, "project", "main"), self.main)
        self.combined = os.path.join(self.tmp, "combined")
        _copy_over(os.path.join(DEMO, "project", "main"), self.combined)
        _copy_over(os.path.join(DEMO, "project", "add-tip"), self.combined)

    def test_main_tests_pass(self):
        r = _python(self.main, "-m", "unittest", "discover", "-s", "tests", "-t", ".")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_the_pull_request_has_the_slip_a_reviewer_catches(self):
        code = ("from tipsplit.tip import with_tip;"
                "print(with_tip(999, 15), with_tip(1000, 15))")
        r = _python(self.combined, "-c", code)
        self.assertEqual(r.returncode, 0, r.stderr)
        # 999 * 1.15 = 1148.85: truncated to 1148, where rounding gives 1149.
        self.assertEqual(r.stdout.split(), ["1148", "1150"])

    def test_the_pull_request_tests_pass_and_miss_the_slip(self):
        r = _python(self.combined, "-m", "unittest", "discover", "-s", "tests", "-t", ".")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_content_names_three_issues_one_assigned(self):
        with open(os.path.join(DEMO, "content.json"), encoding="utf-8") as f:
            content = json.load(f)
        self.assertEqual(content["branch"], "add-tip")
        self.assertTrue(content["pr"]["title"])
        self.assertEqual(len(content["issues"]), 3)
        self.assertEqual(sum(1 for i in content["issues"] if i.get("assignToOwner")), 1)


if __name__ == "__main__":
    unittest.main()
