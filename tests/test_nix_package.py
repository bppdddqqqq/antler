"""nix/package.nix: the flake's package, and the one fact it cannot derive.

The version is not that fact. The package reads internal/version.Number from
the Go source, so a bump needs no edit there; the test below holds that, since
a number written in the package would go stale silently -- the flake would
build the new source and call it by the old name.

vendorHash is. It is the hash of the modules go.sum names, and only a Nix
build that fetched them can take it. A dependency change that leaves it behind
fails nothing here or in `go test`: it fails the next `nix build`, as a hash
mismatch, on whoever builds it next. So the package records the sha256 of the
go.sum its vendorHash was taken from, and this suite fails the moment go.sum
moves without it.
"""
import hashlib
import os
import re
import unittest

from _load import ROOT

PACKAGE = os.path.join(ROOT, "nix", "package.nix")
FLAKE = os.path.join(ROOT, "flake.nix")
STAMP = re.compile(r"^\s*# vendorHash was taken from the go\.sum whose sha256 is ([0-9a-f]{64})$", re.M)


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


class NixPackage(unittest.TestCase):
    def test_the_vendor_hash_was_taken_from_this_go_sum(self):
        stamps = STAMP.findall(read(PACKAGE))
        self.assertEqual(len(stamps), 1, "nix/package.nix records the sha256 of the go.sum its "
                                         "vendorHash was taken from, on one line of its own")
        with open(os.path.join(ROOT, "go.sum"), "rb") as f:
            now = hashlib.sha256(f.read()).hexdigest()
        self.assertEqual(stamps[0], now,
                         "go.sum changed since nix/package.nix's vendorHash was taken. Set vendorHash "
                         "to lib.fakeHash, run `nix build .#antler`, put the hash the mismatch reports "
                         "in its place, and record this go.sum's sha256 (%s) in the line above it" % now)

    def test_the_version_is_read_from_the_go_source_and_written_nowhere_else(self):
        self.assertIn("internal/version/version.go", read(PACKAGE))
        for path in (PACKAGE, FLAKE):
            self.assertIsNone(re.search(r"\b\d+\.\d+\.\d+\b", read(path)),
                              "%s writes a version number; internal/version.Number is the only one"
                              % os.path.relpath(path, ROOT))


if __name__ == "__main__":
    unittest.main()
