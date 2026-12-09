"""dev/path-classes.py: which repository each path belongs to after the split.

The class file is what dev/check-public-tree.sh strips, what the split copies
into each repository, and what Antler's CI refuses (guard 2 of the split
design). A path it fails to claim goes public, so the matching is tested here
on planted trees, and the one claim that matters most -- this checkout, minus
everything the file claims, is a tree the refusal passes -- end to end.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

from _load import ROOT

SCRIPT = os.path.join(ROOT, "dev", "path-classes.py")

CLASSES = """\
# a comment
overlay  profiles/
overlay  plugins/org-*/
overlay  tests/fixtures/org-*/
overlay  .claude/rules/overlay-*.md
archive  docs/superpowers/
archive  docs/*handover*.md
archive  docs/*-notes/
"""

# The name an overlay path carries in a planted tree, so a test can assert
# that nothing it prints repeats it: refuse runs in a public repository's CI.
ORG = "zqxorganisation"


def write(path, body=""):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(body)


# Public files that are not UTF-8 text, each with the reason it may be one.
# The term scan reads a file with a NUL byte by its path alone, and a UTF-16
# file carries a NUL in every character, so a host in an image's metadata or
# in a UTF-16 export would pass it; a file that is not UTF-8 is read as bytes
# no term was written in. None is public today. One that has to be is listed
# here, where a reviewer sees it, never let in silently.
NOT_TEXT = {
    "docs/media/claude-walk.gif": "the README's recording of Claude Code using antler on the public "
                                  "repository; an image the term scan cannot read, checked by eye instead",
}


def why_not_text(path):
    """None for a file the term scan reads line by line: UTF-8 with no NUL.
    A symbolic link is read as its target, which is what git stores."""
    if os.path.islink(path):
        data = os.fsencode(os.readlink(path))
    else:
        with open(path, "rb") as f:
            data = f.read()
    if b"\0" in data:
        return "a NUL byte"
    try:
        data.decode("utf-8")
    except UnicodeDecodeError:
        return "not UTF-8"
    return None


class PathClasses(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="path-classes-")
        self.addCleanup(shutil.rmtree, self.tmp)
        self.classes = os.path.join(self.tmp, "classes.txt")
        write(self.classes, CLASSES)
        self.tree = os.path.join(self.tmp, "tree")

    def run_tool(self, *args, classes=None):
        return subprocess.run([sys.executable, "-I", SCRIPT, "--classes", classes or self.classes, *args],
                              capture_output=True, text=True)

    def plant(self, *paths):
        for p in paths:
            write(os.path.join(self.tree, p), "x\n")

    def listed(self, cls):
        r = self.run_tool("list", cls, self.tree)
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout.split()

    def test_each_pattern_claims_what_it_says_and_no_more(self):
        self.plant(
            f"profiles/{ORG}.json",
            f"plugins/org-{ORG}/skills/x/SKILL.md",
            f"tests/fixtures/org-{ORG}/context/a.txt",
            ".claude/rules/overlay-rules.md",
            "docs/superpowers/specs/a.md",
            "docs/x-handover.md",
            "docs/team-notes/a.md",
            # Public: a near miss for every pattern.
            "examples/profiles/example.json",
            "plugins/other/skills/x/SKILL.md",
            "tests/fixtures/orgs.txt",
            "tests/fixtures/context/org-x.txt",
            ".claude/rules/house.md",
            "docs/sub/x-handover.md",
            "docs/superpowers.md",
            # * stays inside one segment, so it cannot reach past docs/a/.
            "docs/a/b-notes/c.md",
            "README.md",
        )
        self.assertEqual(self.listed("overlay"), [
            ".claude/rules/overlay-rules.md",
            f"plugins/org-{ORG}/skills/x/SKILL.md",
            f"profiles/{ORG}.json",
            f"tests/fixtures/org-{ORG}/context/a.txt",
        ])
        self.assertEqual(self.listed("archive"),
                         ["docs/superpowers/specs/a.md", "docs/team-notes/a.md", "docs/x-handover.md"])
        self.assertEqual(len(self.listed("public")), 9)

    def test_a_directory_pattern_does_not_claim_a_file_of_its_name(self):
        self.plant("profiles", "tests/fixtures/org-x")
        self.assertEqual(self.listed("overlay"), [])

    def test_a_line_it_cannot_read_is_refused_not_skipped(self):
        # A dropped line would make everything it meant to claim public.
        for bad in ("overlay\n", "secret profiles/\n", "overlay /profiles/\n", "overlay ../x/\n"):
            with self.subTest(bad=bad):
                write(self.classes, bad)
                self.plant("README.md")
                r = self.run_tool("list", "public", self.tree)
                self.assertNotEqual(r.returncode, 0)
                self.assertIn("classes.txt:1", r.stderr)

    def test_strip_leaves_the_public_tree_and_drops_the_overlays_marketplace_entry(self):
        self.plant(f"profiles/{ORG}.json", f"plugins/org-{ORG}/skills/x/SKILL.md",
                   "docs/superpowers/plans/p.md", "README.md", "docs/antler.md")
        write(os.path.join(self.tree, ".claude-plugin", "marketplace.json"), json.dumps({
            "name": "antler",
            "plugins": [{"name": "antler", "source": "./"},
                        {"name": f"org-{ORG}", "source": f"./plugins/org-{ORG}"}],
        }))
        r = self.run_tool("strip", self.tree)
        self.assertEqual(r.returncode, 0, r.stderr)
        left = sorted(os.path.relpath(os.path.join(top, n), self.tree)
                      for top, _, names in os.walk(self.tree) for n in names)
        self.assertEqual(left, [".claude-plugin/marketplace.json", "README.md", "docs/antler.md"])
        # The emptied directories go too, so nothing in the copy names them.
        self.assertFalse(os.path.exists(os.path.join(self.tree, "plugins")))
        with open(os.path.join(self.tree, ".claude-plugin", "marketplace.json")) as f:
            self.assertEqual(json.load(f)["plugins"], [{"name": "antler", "source": "./"}])

    def test_strip_refuses_a_work_tree(self):
        # It deletes files; pointed at a checkout by mistake it would delete
        # the organisations from it.
        self.plant("README.md")
        subprocess.run(["git", "init", "-q", self.tree], check=True)
        r = self.run_tool("strip", self.tree)
        self.assertNotEqual(r.returncode, 0)
        self.assertTrue(os.path.exists(os.path.join(self.tree, "README.md")))

    def test_refuse_names_the_pattern_and_never_the_path(self):
        self.plant(f"profiles/{ORG}.json", f"tests/fixtures/org-{ORG}/x.txt", "README.md")
        write(os.path.join(self.tree, ".claude-plugin", "marketplace.json"), json.dumps({
            "plugins": [{"name": f"org-{ORG}", "source": f"./plugins/org-{ORG}"}]}))
        r = self.run_tool("refuse", self.tree)
        self.assertEqual(r.returncode, 1)
        self.assertIn("'overlay profiles/' (line 2)", r.stderr)
        self.assertIn("'overlay plugins/org-*/' (line 3)", r.stderr)
        self.assertIn("'overlay tests/fixtures/org-*/' (line 4)", r.stderr)
        self.assertNotIn(ORG, r.stdout + r.stderr)

    def test_a_file_the_term_scan_cannot_read_as_text_is_told_apart(self):
        files = {
            "img.png": b"\x89PNG\r\n\x1a\n\x00\x00 jira.zqx.example",
            "export.txt": "jira.zqx.example\n".encode("utf-16"),
            "latin.txt": "caf\xe9\n".encode("latin-1"),
            "plain.md": "café, jira.example.com\n".encode("utf-8"),
        }
        for name, data in files.items():
            os.makedirs(self.tree, exist_ok=True)
            with open(os.path.join(self.tree, name), "wb") as f:
                f.write(data)
        os.symlink("plain.md", os.path.join(self.tree, "link.md"))
        got = {name: why_not_text(os.path.join(self.tree, name)) for name in list(files) + ["link.md"]}
        self.assertEqual(got, {"img.png": "a NUL byte", "export.txt": "a NUL byte", "latin.txt": "not UTF-8",
                               "plain.md": None, "link.md": None})

    def test_refuse_passes_a_public_tree(self):
        self.plant("README.md", "examples/profiles/example.json")
        r = self.run_tool("refuse", self.tree)
        self.assertEqual(r.returncode, 0, r.stderr)


@unittest.skipUnless(os.path.isdir(os.path.join(ROOT, ".git")) or os.path.isfile(os.path.join(ROOT, ".git")),
                     "not a git checkout: the copy dev/check-public-tree.sh makes has no history to read")
class ThisCheckout(unittest.TestCase):
    def test_this_checkout_minus_what_the_file_claims_is_a_tree_antler_accepts(self):
        every = []
        for cls in ("public", "overlay", "archive"):
            every += subprocess.run([sys.executable, "-I", SCRIPT, "list", cls],
                                    capture_output=True, text=True, check=True).stdout.split()
        tmp = tempfile.mkdtemp(prefix="path-classes-copy-")
        self.addCleanup(shutil.rmtree, tmp)
        for rel in every:
            src = os.path.join(ROOT, rel)
            if os.path.isfile(src):
                write(os.path.join(tmp, rel))
                shutil.copy2(src, os.path.join(tmp, rel))
        r = subprocess.run([sys.executable, "-I", SCRIPT, "strip", tmp], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        r = subprocess.run([sys.executable, "-I", SCRIPT, "refuse", tmp], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_every_tracked_path_is_in_exactly_the_class_the_design_gives_it(self):
        # The archive keeps the history; anything else under docs/ is a reader's.
        archive = subprocess.run([sys.executable, "-I", SCRIPT, "list", "archive"],
                                 capture_output=True, text=True, check=True).stdout.split()
        for rel in archive:
            self.assertTrue(rel.startswith("docs/"), rel)
        # Nothing a public tool or test reads at run time is claimed away from
        # the public tree: the binary's sources, the suites, the scripts.
        claimed = subprocess.run([sys.executable, "-I", SCRIPT, "list", "overlay"],
                                 capture_output=True, text=True, check=True).stdout.split() + archive
        for rel in claimed:
            for public_root in ("cmd/", "internal/", "pkg/", "mod/", "dev/", "hooks/", "skills/"):
                self.assertFalse(rel.startswith(public_root), rel)

    def test_every_public_file_is_text_the_term_scan_reads_unless_listed(self):
        public = subprocess.run([sys.executable, "-I", SCRIPT, "list", "public"],
                                capture_output=True, text=True, check=True).stdout.splitlines()
        unread = []
        for rel in public:
            why = why_not_text(os.path.join(ROOT, rel))
            if why and rel not in NOT_TEXT:
                unread.append("%s: %s" % (rel, why))
        self.assertEqual(unread, [], "the term scan reads these by their path alone; make them UTF-8 text, "
                                     "or list each in NOT_TEXT with the reason it has to be public as it is")
        for rel, reason in NOT_TEXT.items():
            self.assertTrue(reason, rel)
            self.assertIn(rel, public, "NOT_TEXT lists %s, which is not a public file" % rel)
            self.assertIsNotNone(why_not_text(os.path.join(ROOT, rel)), "NOT_TEXT lists %s, which is text now" % rel)


if __name__ == "__main__":
    unittest.main()
