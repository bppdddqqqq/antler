"""dev/release-notes.py: a release's notes are its version's CHANGELOG section.

The release workflow publishes what this prints as the GitHub Release's notes,
and refuses to build at all when it prints nothing -- a tag whose CHANGELOG
still holds its entries under "Unreleased" would otherwise ship with notes that
say nothing, or with the previous version's. Run as a process, the way the
workflow runs it, against CHANGELOGs written for each case.
"""
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

from _load import ROOT

SCRIPT = os.path.join(ROOT, "dev", "release-notes.py")

CHANGELOG = """\
# Changelog

Preamble a consumer reads; never part of a release's notes.

## Unreleased

## 1.3.0

### A first heading under 1.3.0

**No `--json` shape change.** The newest section.

## 1.2.30

The section whose number starts with 1.2.3 -- never 1.2.3's notes.

## 1.2.3

### What 1.2.3 changed

```sh
## not a heading: a comment inside a fence
antler status
```

The text after the fence is still 1.2.3's.

## 1.2.0 to 1.2.2

A range of versions under one heading.

## 1.0.0

The oldest section, the last in the file.
"""


class ReleaseNotes(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="release-notes-")
        self.addCleanup(shutil.rmtree, self.tmp)

    def changelog(self, text=CHANGELOG):
        path = os.path.join(self.tmp, "CHANGELOG.md")
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        return path

    def notes(self, version, text=CHANGELOG):
        return subprocess.run(
            [sys.executable, "-I", SCRIPT, version, "--changelog", self.changelog(text)],
            capture_output=True, text=True)

    def test_the_first_section_ends_at_the_next_heading(self):
        r = self.notes("1.3.0")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout,
                         "### A first heading under 1.3.0\n\n"
                         "**No `--json` shape change.** The newest section.\n")

    def test_the_last_section_runs_to_the_end_of_the_file(self):
        r = self.notes("1.0.0")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "The oldest section, the last in the file.\n")

    def test_a_section_keeps_its_subheadings_and_a_fenced_hash_line(self):
        r = self.notes("1.2.3")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("### What 1.2.3 changed\n", r.stdout)
        self.assertIn("## not a heading: a comment inside a fence\n", r.stdout)
        self.assertTrue(r.stdout.endswith("The text after the fence is still 1.2.3's.\n"), r.stdout)
        self.assertNotIn("A range of versions", r.stdout)

    def test_a_version_is_its_whole_number_never_a_prefix_of_another(self):
        r = self.notes("1.2.3", "## 1.2.30\n\nnot 1.2.3's\n")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout, "")
        r = self.notes("1.2.3")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("1.2.30", r.stdout)

    def test_a_range_heading_answers_for_its_first_version(self):
        r = self.notes("1.2.0")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "A range of versions under one heading.\n")

    def test_a_leading_v_is_the_tag_not_part_of_the_version(self):
        self.assertEqual(self.notes("v1.0.0").stdout, self.notes("1.0.0").stdout)

    def test_a_missing_version_is_refused_by_name(self):
        r = self.notes("9.9.9")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout, "")
        self.assertIn("9.9.9", r.stderr)
        self.assertIn("## 9.9.9", r.stderr)
        self.assertIn("CHANGELOG.md", r.stderr)

    def test_an_empty_section_is_refused(self):
        # The state a bump leaves when the entries stay under Unreleased: the
        # heading is there and says nothing.
        r = self.notes("2.0.0", "# Changelog\n\n## Unreleased\n\n- a change\n\n## 2.0.0\n\n\n## 1.0.0\n\nold\n")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout, "")
        self.assertIn("2.0.0", r.stderr)
        self.assertIn("empty", r.stderr)

    def test_a_version_with_two_sections_is_refused(self):
        r = self.notes("1.0.0", "## 1.0.0\n\nfirst\n\n## 1.0.0\n\nsecond\n")
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout, "")
        self.assertIn("more than one", r.stderr)


class TheTreeIsReleasable(unittest.TestCase):
    # A bump that leaves the entries under "Unreleased" is caught here, by the
    # suite, rather than by the release workflow after the tag is pushed.
    def test_the_current_version_has_notes(self):
        with open(os.path.join(ROOT, "internal", "version", "version.go"), encoding="utf-8") as f:
            number = re.search(r'^const Number = "([^"]+)"$', f.read(), re.M).group(1)
        r = subprocess.run([sys.executable, "-I", SCRIPT, number], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(r.stdout.strip())


if __name__ == "__main__":
    unittest.main()
