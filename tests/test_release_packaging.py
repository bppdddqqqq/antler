"""dev/dist.sh and dev/checksums.sh: what a release archive holds, and its sums.

dist.sh is the one definition of how a shipped binary is built and packed --
go.yml's cross-compile job runs it on every push and release.yml for a tag --
so what it puts in an archive is what a person downloads. checksums.sh writes
the SHA256SUMS that a person checks those downloads against and that
dev/gen-formula.py reads the Homebrew formula's hashes from.

dist.sh runs here against a stand-in module in a temporary tree, not this
repository: a main package that answers --version and nothing else, so a build
takes seconds, needs no network, and the tree can have a LICENSE or not.
"""
import hashlib
import os
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import zipfile

from _load import ROOT

DIST = os.path.join(ROOT, "dev", "dist.sh")
CHECKSUMS = os.path.join(ROOT, "dev", "checksums.sh")

MAIN_GO = """\
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("antler 9.9.9 (abc1234, 2026-01-01)")
		return
	}
	os.Exit(3)
}
"""

# Offline and hermetic: the stand-in has no dependencies, so nothing is
# fetched, and a go.work or a toolchain switch above the temporary tree cannot
# reach in.
GO_ENV = {"GOWORK": "off", "GOTOOLCHAIN": "local", "GOPROXY": "off", "GOFLAGS": ""}


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)


@unittest.skipUnless(shutil.which("go"), "go is not on PATH")
class Dist(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="dist-")
        self.addCleanup(shutil.rmtree, self.tmp)
        self.tree = os.path.join(self.tmp, "tree")
        write(os.path.join(self.tree, "go.mod"), "module example.com/standin\n\ngo 1.21\n")
        write(os.path.join(self.tree, "cmd", "antler", "main.go"), MAIN_GO)
        write(os.path.join(self.tree, "README.md"), "readme\n")
        write(os.path.join(self.tree, "CHANGELOG.md"), "changelog\n")
        write(os.path.join(self.tree, "examples", "profiles", "example.json"), "{}\n")
        os.makedirs(os.path.join(self.tree, "dev"))
        shutil.copy2(DIST, os.path.join(self.tree, "dev", "dist.sh"))
        self.out = os.path.join(self.tmp, "out")

    def dist(self, *args, env=None):
        e = dict(os.environ, **GO_ENV)
        e.update(env or {})
        return subprocess.run([os.path.join(self.tree, "dev", "dist.sh"), *args],
                              capture_output=True, text=True, env=e, cwd=self.tmp)

    def members(self, archive):
        if archive.endswith(".zip"):
            with zipfile.ZipFile(archive) as z:
                return {i.filename: i for i in z.infolist() if not i.is_dir()}
        with tarfile.open(archive) as t:
            return {m.name: m for m in t.getmembers() if m.isfile()}

    def read(self, archive, name):
        if archive.endswith(".zip"):
            with zipfile.ZipFile(archive) as z:
                return z.read(name)
        with tarfile.open(archive) as t:
            return t.extractfile(name).read()

    def test_a_unix_archive_keeps_the_executable_bit_and_carries_the_docs_and_examples(self):
        r = self.dist("linux/amd64", self.out)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "antler_9.9.9_linux_amd64.tar.gz\n")
        archive = os.path.join(self.out, "antler_9.9.9_linux_amd64.tar.gz")
        got = self.members(archive)
        top = "antler_9.9.9_linux_amd64/"
        self.assertEqual(sorted(got), sorted(top + n for n in (
            "antler", "README.md", "CHANGELOG.md", "examples/profiles/example.json")))
        self.assertTrue(got[top + "antler"].mode & 0o111, oct(got[top + "antler"].mode))
        binary = self.read(archive, top + "antler")
        self.assertEqual(binary[:4], b"\x7fELF", "not built for linux")
        # -trimpath: the binary names module paths, never the build machine's.
        self.assertNotIn(self.tree.encode(), binary)

    def test_a_windows_archive_is_a_zip_holding_antler_exe(self):
        r = self.dist("windows/amd64", self.out)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "antler_9.9.9_windows_amd64.zip\n")
        archive = os.path.join(self.out, "antler_9.9.9_windows_amd64.zip")
        top = "antler_9.9.9_windows_amd64/"
        self.assertEqual(sorted(self.members(archive)), sorted(top + n for n in (
            "antler.exe", "README.md", "CHANGELOG.md", "examples/profiles/example.json")))
        self.assertEqual(self.read(archive, top + "antler.exe")[:2], b"MZ", "not built for windows")

    def test_a_licence_is_packed_when_the_tree_has_one(self):
        write(os.path.join(self.tree, "LICENSE"), "licence\n")
        r = self.dist("darwin/arm64", self.out)
        self.assertEqual(r.returncode, 0, r.stderr)
        archive = os.path.join(self.out, r.stdout.strip())
        self.assertEqual(self.read(archive, "antler_9.9.9_darwin_arm64/LICENSE"), b"licence\n")

    def test_this_trees_licence_is_the_apache_text_the_formula_declares(self):
        # dev/gen-formula.py writes license "Apache-2.0"; this holds that to
        # the file the archives carry. The hash is apache.org's LICENSE-2.0.txt,
        # byte for byte -- an edit to the licence text is not a local change.
        with open(os.path.join(ROOT, "LICENSE"), "rb") as f:
            self.assertEqual(hashlib.sha256(f.read()).hexdigest(),
                             "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30")
        with open(os.path.join(ROOT, "NOTICE"), encoding="utf-8") as f:
            self.assertEqual(f.readline(), "Antler\n")

    def test_a_notice_is_packed_when_the_tree_has_one(self):
        # Apache-2.0's section 4(d): a distribution of a work that has a
        # NOTICE file carries it.
        write(os.path.join(self.tree, "NOTICE"), "notice\n")
        r = self.dist("linux/arm64", self.out)
        self.assertEqual(r.returncode, 0, r.stderr)
        archive = os.path.join(self.out, r.stdout.strip())
        self.assertEqual(self.read(archive, "antler_9.9.9_linux_arm64/NOTICE"), b"notice\n")

    def test_only_the_archive_is_left_and_a_rerun_replaces_it(self):
        for _ in range(2):
            r = self.dist("linux/arm64", self.out)
            self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(os.listdir(self.out), ["antler_9.9.9_linux_arm64.tar.gz"])

    def test_a_target_left_in_the_environment_does_not_name_the_archive(self):
        # The version is asked of a host build; a GOOS the caller exported
        # would build one this machine cannot run.
        r = self.dist("linux/amd64", self.out, env={"GOOS": "windows", "GOARCH": "386"})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "antler_9.9.9_linux_amd64.tar.gz\n")

    def test_a_malformed_target_is_a_usage_error(self):
        for args in (("linux", self.out), ("linux/", self.out), ("/amd64", self.out), ("linux/amd64",)):
            r = self.dist(*args)
            self.assertEqual(r.returncode, 2, args)
            self.assertIn("usage", r.stderr)
            self.assertEqual(r.stdout, "")


class Checksums(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp(prefix="checksums-")
        self.addCleanup(shutil.rmtree, self.dir)

    def plant(self, name, body):
        with open(os.path.join(self.dir, name), "wb") as f:
            f.write(body)

    def run_it(self):
        return subprocess.run([CHECKSUMS, self.dir], capture_output=True, text=True)

    def test_the_sums_are_sha256sum_lines_over_the_archives_alone_sorted(self):
        # Sorted by name whatever the extension: the zip sorts first here,
        # though a glob of the tarballs and then the zips would list it last.
        self.plant("antler_1.2.3_linux_amd64.tar.gz", b"tar")
        self.plant("antler_1.2.3_darwin_amd64.zip", b"zip")
        self.plant("antler.rb", b"not an archive")
        self.plant("notes.md", b"not an archive")
        r = self.run_it()
        self.assertEqual(r.returncode, 0, r.stderr)
        with open(os.path.join(self.dir, "SHA256SUMS")) as f:
            got = f.read()
        want = "".join("%s  %s\n" % (hashlib.sha256(body).hexdigest(), name) for name, body in (
            ("antler_1.2.3_darwin_amd64.zip", b"zip"),
            ("antler_1.2.3_linux_amd64.tar.gz", b"tar")))
        self.assertEqual(got, want)
        self.assertEqual(r.stdout, want)

    @unittest.skipUnless(shutil.which("sha256sum") or shutil.which("shasum"), "no sha256sum or shasum")
    def test_the_file_checks_with_the_tools_a_person_has(self):
        self.plant("antler_1.2.3_linux_amd64.tar.gz", b"tar")
        self.assertEqual(self.run_it().returncode, 0)
        check = ["sha256sum", "-c"] if shutil.which("sha256sum") else ["shasum", "-a", "256", "-c"]
        r = subprocess.run(check + ["SHA256SUMS"], cwd=self.dir, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)

    def test_no_archive_is_refused_and_writes_nothing(self):
        self.plant("notes.md", b"x")
        r = self.run_it()
        self.assertEqual(r.returncode, 1)
        self.assertIn("no antler_", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.dir, "SHA256SUMS")))


if __name__ == "__main__":
    unittest.main()
