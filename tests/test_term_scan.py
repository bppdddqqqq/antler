"""dev/term-scan.sh: the public tree's term scan, as a person and CI run it.

The scan itself is pkg/config's TestThePublicTreeNamesNobody, and its Go tests
plant a term in every place and from every source. What is left for here is
the script around it: that a hit exits 1 and an argument error 2, that a term
handed to it on its command line or in its environment never comes back on
its output, and that its last line says when it ran without the people roster.
"""
import os
import shutil
import subprocess
import tempfile
import unittest

from _load import ROOT

SCRIPT = os.path.join(ROOT, "dev", "term-scan.sh")
PLANTED = "zqxplanted-corp"
ROSTER_LINE = "ran without the people roster: not ready to publish"


def write(path, body):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(body)


@unittest.skipUnless(shutil.which("go"), "go is not on PATH")
class TermScan(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="term-scan-")
        self.addCleanup(shutil.rmtree, self.tmp)
        self.tree = os.path.join(self.tmp, "tree")
        write(os.path.join(self.tree, "README.md"), "Antler reads trackers.\n")
        self.terms = os.path.join(self.tmp, "terms.txt")
        write(self.terms, f"# what the secret holds\n{PLANTED}\n")
        # No roster unless a test plants one, and no installed profile: this
        # machine's own would make the answer depend on whoever runs it.
        self.env = dict(os.environ, ANTLER_PEOPLE=os.path.join(self.tmp, "no-roster"))
        self.env.pop("ANTLER_TERMSCAN_TERMS", None)

    def scan(self, *args, env=None):
        return subprocess.run([SCRIPT, "--no-installed", *args], capture_output=True, text=True,
                              env=env or self.env, timeout=600)

    def assert_never_says(self, r, word):
        self.assertNotIn(word.lower(), (r.stdout + r.stderr).lower())

    def test_a_term_from_the_term_file_is_found_and_never_printed(self):
        write(os.path.join(self.tree, "docs", "a.md"), f"intro\nhosted at {PLANTED}.example\n")
        r = self.scan("--terms", self.terms, self.tree)
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("docs/a.md:2: term file, line 2", r.stdout)
        self.assert_never_says(r, PLANTED)
        self.assertEqual(r.stdout.splitlines()[-1], ROSTER_LINE)

    def test_the_term_file_may_come_from_the_environment(self):
        # CI hands it over from a secret; a variable keeps it off the command line.
        write(os.path.join(self.tree, "x.txt"), f"{PLANTED}\n")
        r = self.scan(self.tree, env=dict(self.env, ANTLER_TERMSCAN_TERMS=self.terms))
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("x.txt:1: term file, line 2", r.stdout)
        self.assert_never_says(r, PLANTED)

    def test_a_login_from_the_roster_is_found_and_the_roster_line_goes(self):
        roster = os.path.join(self.tmp, "people.local")
        write(roster, "q.zqxperson\n")
        write(os.path.join(self.tree, "CLAUDE.md"), "Measured by q.zqxperson.\n")
        r = self.scan(self.tree, env=dict(self.env, ANTLER_PEOPLE=roster))
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("CLAUDE.md:1: people roster, line 1", r.stdout)
        self.assertNotIn(ROSTER_LINE, r.stdout)
        self.assert_never_says(r, "zqxperson")

    def test_a_clean_tree_passes_and_still_says_it_ran_without_the_roster(self):
        r = self.scan("--terms", self.terms, self.tree)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        lines = r.stdout.splitlines()
        self.assertTrue(lines[-2].startswith("term scan: 0 hit(s) in 1 file(s)"), lines)
        self.assertEqual(lines[-1], ROSTER_LINE)

    def test_a_range_reads_only_the_commits_a_branch_offers(self):
        repo = os.path.join(self.tmp, "repo")
        git = ["git", "-C", repo, "-c", "user.name=Neutral", "-c", "user.email=n@example.invalid",
               "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.devnull]
        genv = dict(os.environ, GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        subprocess.run(["git", "init", "-q", repo], check=True, env=genv)
        subprocess.run(git + ["commit", "-q", "--allow-empty", "-m", f"the fork's own {PLANTED} history"], check=True, env=genv)
        subprocess.run(git + ["commit", "-q", "--allow-empty", "-m", "a neutral change"], check=True, env=genv)
        r = self.scan("--terms", self.terms, "--commits", repo, "--range", "HEAD~1..HEAD")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        r = self.scan("--terms", self.terms, "--commits", repo)
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn(": message line 1: term file, line 2", r.stdout)
        self.assert_never_says(r, PLANTED)

    def test_a_term_one_commit_added_and_the_next_removed_fails_the_scan(self):
        # The tip is clean; the history is not, and a merge publishes it.
        repo = os.path.join(self.tmp, "repo")
        git = ["git", "-C", repo, "-c", "user.name=Neutral", "-c", "user.email=n@example.invalid",
               "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.devnull]
        genv = dict(os.environ, GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        subprocess.run(["git", "init", "-q", repo], check=True, env=genv)
        write(os.path.join(repo, "docs", "a.md"), f"hosted at {PLANTED}.example\n")
        subprocess.run(git + ["add", "docs/a.md"], check=True, env=genv)
        subprocess.run(git + ["commit", "-q", "-m", "add the docs"], check=True, env=genv)
        subprocess.run(git + ["rm", "-q", "docs/a.md"], check=True, env=genv)
        subprocess.run(git + ["commit", "-q", "-m", "take them away"], check=True, env=genv)
        r = self.scan("--terms", self.terms, "--commits", repo, repo)
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertRegex(r.stdout, r"commit [0-9a-f]{12}: adds docs/a\.md:1: term file, line 2")
        self.assert_never_says(r, PLANTED)

    def test_check_public_tree_scans_its_copy_before_the_suites_write_into_it(self):
        # The suites leave a binary, caches and bytecode in the copy: scanned
        # after them, the scan read files that are not the public tree. Read
        # as text, since running the script runs every suite.
        with open(os.path.join(ROOT, "dev", "check-public-tree.sh"), encoding="utf-8") as f:
            text = f.read()
        scan = text.index('"$SRC/dev/term-scan.sh"')
        self.assertLess(text.index('path-classes.py" strip'), scan)
        for suite in ("go vet ./...", "go test ./...", "./dev/build-go.sh", "python3 -m unittest"):
            self.assertLess(scan, text.index(suite), suite)
        # And its report is still the last thing printed.
        self.assertLess(text.index("python3 -m unittest"), text.rindex("show_scan"))

    def test_a_mistake_on_its_command_line_is_refused_before_anything_runs(self):
        for args in (["--bogus"], ["--bogus", self.tree], [], ["--terms"], [self.tree, self.tree],
                     ["--range", "HEAD", self.tree]):
            with self.subTest(args=args):
                self.assertEqual(self.scan(*args).returncode, 2)
        r = self.scan("--terms", os.path.join(self.tmp, "absent.txt"), self.tree)
        self.assertEqual(r.returncode, 2)


if __name__ == "__main__":
    unittest.main()
