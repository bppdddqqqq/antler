"""dev/gen-formula.py: the Homebrew formula a release attaches and the tap carries.

Every hash in the formula comes from the release's SHA256SUMS, and every URL
names the release's own asset, so a formula that put a hash under the wrong
platform would install -- or refuse -- the wrong binary on someone's machine
with nothing in this repository noticing. The formula is read here the way
Homebrew reads its on_* blocks, and checked with `ruby -c` where ruby is
installed. Offline throughout: the hashes are fixtures, not downloads.
"""
import hashlib
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

from _load import FIXTURES, ROOT, _load

SCRIPT = os.path.join(ROOT, "dev", "gen-formula.py")
CHECKSUMS = os.path.join(ROOT, "dev", "checksums.sh")
SUMS = os.path.join(FIXTURES, "release", "SHA256SUMS")


def fixture_hash(name):
    # How tests/fixtures/release/SHA256SUMS was made: a hash per archive name,
    # so each platform's is different and recognisable.
    return hashlib.sha256(("fixture " + name).encode()).hexdigest()


def blocks(rb):
    """{(on_os, on_cpu): {"url": ..., "sha256": ...}}, read off the formula's
    on_* nesting; a url or sha256 outside any on_* block is keyed ()."""
    stack, out = [], {}
    for line in rb.splitlines():
        s = line.strip()
        if s == "end":
            stack.pop()
        elif s.endswith(" do") or s.startswith(("class ", "def ")):
            stack.append(s.split()[0])
        else:
            m = re.match(r'^(url|sha256) "([^"]*)"$', s)
            if m:
                key = tuple(x for x in stack if x.startswith("on_"))
                out.setdefault(key, {})[m.group(1)] = m.group(2)
    return out


class GenFormula(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="gen-formula-")
        self.addCleanup(shutil.rmtree, self.tmp)

    def gen(self, *args):
        return subprocess.run([sys.executable, "-I", SCRIPT, *args], capture_output=True, text=True)

    def assertRefused(self, r, says):
        # Refused by the script, not by a traceback that happens to exit 1
        # and name the file.
        self.assertEqual(r.returncode, 1, r.stderr)
        self.assertEqual(r.stdout, "")
        self.assertTrue(r.stderr.startswith("gen-formula: "), r.stderr)
        self.assertIn(says, r.stderr)

    def sums(self, text):
        path = os.path.join(self.tmp, "SHA256SUMS")
        with open(path, "w") as f:
            f.write(text)
        return path

    def test_each_platform_gets_its_own_archive_and_hash(self):
        r = self.gen("1.2.3", SUMS)
        self.assertEqual(r.returncode, 0, r.stderr)
        base = "https://github.com/bppdddqqqq/antler/releases/download/v1.2.3/"
        want = {}
        for os_block, cpu_block, goos, goarch in (
                ("on_macos", "on_arm", "darwin", "arm64"),
                ("on_macos", "on_intel", "darwin", "amd64"),
                ("on_linux", "on_arm", "linux", "arm64"),
                ("on_linux", "on_intel", "linux", "amd64")):
            name = "antler_1.2.3_%s_%s.tar.gz" % (goos, goarch)
            want[(os_block, cpu_block)] = {"url": base + name, "sha256": fixture_hash(name)}
        self.assertEqual(blocks(r.stdout), want)
        self.assertIn('homepage "https://github.com/bppdddqqqq/antler"', r.stdout)

    def test_it_declares_the_licence_and_leaves_the_version_to_the_urls(self):
        # The repository's LICENSE is Apache-2.0, after homepage in the order
        # Homebrew's style check expects. A version line is one Homebrew's
        # audit refuses as redundant: it reads the version from the URLs.
        r = self.gen("1.2.3", SUMS)
        lines = [l.strip() for l in r.stdout.splitlines()]
        self.assertIn('license "Apache-2.0"', lines)
        self.assertEqual(lines.index('license "Apache-2.0"'),
                         lines.index('homepage "https://github.com/bppdddqqqq/antler"') + 1)
        self.assertEqual([l for l in lines if l.startswith("version ")], [])

    def test_windows_is_not_in_the_formula(self):
        r = self.gen("1.2.3", SUMS)
        self.assertNotIn("windows", r.stdout)

    def test_it_installs_the_binary_and_the_examples_and_tests_the_version(self):
        r = self.gen("1.2.3", SUMS)
        self.assertIn('bin.install "antler"', r.stdout)
        # antler setup's examples are read one directory above the binary's
        # real path: the keg's prefix, where bin/ lives.
        self.assertIn('prefix.install "examples"', r.stdout)
        self.assertRegex(r.stdout, r'shell_output\("#\{bin\}/antler --version"\)')

    def test_the_output_file_is_written_whole(self):
        out = os.path.join(self.tmp, "antler.rb")
        r = self.gen("v1.2.3", SUMS, "-o", out)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "")
        with open(out) as f:
            self.assertEqual(f.read(), self.gen("1.2.3", SUMS).stdout)

    def test_a_missing_platform_is_refused_by_name_and_writes_nothing(self):
        with open(SUMS) as f:
            text = "".join(l for l in f if "linux_arm64" not in l)
        out = os.path.join(self.tmp, "antler.rb")
        r = self.gen("1.2.3", self.sums(text), "-o", out)
        self.assertEqual(r.returncode, 1)
        self.assertRefused(r, "antler_1.2.3_linux_arm64.tar.gz")
        self.assertFalse(os.path.exists(out))

    def test_another_versions_sums_are_refused(self):
        r = self.gen("1.2.4", SUMS)
        self.assertRefused(r, "antler_1.2.4_darwin_arm64.tar.gz")

    def test_a_malformed_line_is_refused_with_its_number(self):
        with open(SUMS) as f:
            text = f.read()
        r = self.gen("1.2.3", self.sums(text + "not-a-hash  antler_1.2.3_extra.tar.gz\n"))
        self.assertRefused(r, "line 6")

    def test_a_name_listed_twice_is_refused(self):
        with open(SUMS) as f:
            first = f.readline()
        with open(SUMS) as f:
            text = f.read()
        r = self.gen("1.2.3", self.sums(text + first.replace(first[:64], "0" * 64)))
        self.assertRefused(r, "more than once")

    def test_binary_mode_lines_are_read(self):
        # sha256sum -b writes "<hex> *<name>"; the hash is the same.
        with open(SUMS) as f:
            text = f.read().replace("  antler_", " *antler_")
        r = self.gen("1.2.3", self.sums(text))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(blocks(r.stdout), blocks(self.gen("1.2.3", SUMS).stdout))

    def test_the_repository_can_be_named(self):
        r = self.gen("1.2.3", SUMS, "--repo", "someone/fork")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("bppdddqqqq", r.stdout)
        for b in blocks(r.stdout).values():
            self.assertTrue(b["url"].startswith("https://github.com/someone/fork/releases/download/v1.2.3/"), b)

    def test_a_version_or_repository_that_is_not_one_is_refused(self):
        # Both are written into Ruby string literals.
        for args in (("1.2", SUMS), ("1.2.3-rc.1", SUMS), ("1.2.3", SUMS, "--repo", 'a"b/c'),
                     ("1.2.3", SUMS, "--repo", "antler")):
            r = self.gen(*args)
            self.assertEqual(r.returncode, 2, args)
            self.assertEqual(r.stdout, "")

    def test_it_reads_what_checksums_sh_writes(self):
        names = ["antler_1.2.3_%s.tar.gz" % t for t in
                 ("darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64")]
        for n in names + ["antler_1.2.3_windows_amd64.zip"]:
            with open(os.path.join(self.tmp, n), "wb") as f:
                f.write(n.encode())
        made = subprocess.run([CHECKSUMS, self.tmp], capture_output=True, text=True)
        self.assertEqual(made.returncode, 0, made.stderr)
        r = self.gen("1.2.3", os.path.join(self.tmp, "SHA256SUMS"))
        self.assertEqual(r.returncode, 0, r.stderr)
        got = sorted(b["sha256"] for b in blocks(r.stdout).values())
        self.assertEqual(got, sorted(hashlib.sha256(n.encode()).hexdigest() for n in names))

    @unittest.skipUnless(shutil.which("ruby"), "ruby is not installed, so the formula's syntax is unchecked")
    def test_ruby_reads_the_formula(self):
        out = os.path.join(self.tmp, "antler.rb")
        self.assertEqual(self.gen("1.2.3", SUMS, "-o", out).returncode, 0)
        r = subprocess.run(["ruby", "-c", out], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("Syntax OK", r.stdout)

    def test_the_four_platforms_are_named_once(self):
        # release.yml's matrix is graded against this list
        # (test_release_workflow), so it has to be readable as data.
        mod = _load("gen_formula", SCRIPT)
        self.assertEqual(sorted(mod.TARGETS), [("darwin", "amd64"), ("darwin", "arm64"),
                                               ("linux", "amd64"), ("linux", "arm64")])


if __name__ == "__main__":
    unittest.main()
