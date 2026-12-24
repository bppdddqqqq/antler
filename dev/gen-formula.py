#!/usr/bin/env python3
"""
Write the Homebrew formula for one release, from that release's SHA256SUMS:

    python3 dev/gen-formula.py 2.34.0 dist/SHA256SUMS -o dist/antler.rb
    python3 dev/gen-formula.py 2.34.0 dist/SHA256SUMS --repo someone/fork

Dev-only, like the rest of dev/: never installed. The release workflow runs it
after the archives are summed, attaches the formula to the GitHub Release, and
commits it to the tap when one is configured (docs/releasing.md).

The formula installs a prebuilt binary rather than building from source: a
source formula would need the newest Go on every machine (go.mod), and Homebrew
does not quarantine what it downloads, so the unsigned macOS binary runs as
installed. Each URL names the release's own asset for one platform -- macOS and
Linux, arm64 and amd64 -- and each hash is that asset's line in SHA256SUMS, so
the formula can only be written once every one of the four archives is summed.
Windows is not a Homebrew platform, and its zip is left out.

Refused, with nothing written: a version that is not x.y.z, a repository that
is not owner/name (both are written into Ruby strings), a SHA256SUMS line that
is not sha256sum's, a name listed twice, and an archive missing for any of the
four platforms.
"""

import argparse
import os
import pathlib
import re
import sys
import tempfile

# The planned public repository (the split design), which is already the Go
# module path. The release workflow passes its own repository instead, so a
# fork's formula points at the fork's assets.
DEFAULT_REPO = "bppdddqqqq/antler"

# (GOOS, GOARCH) of the archives the formula installs, the order the formula
# lists them. Each must be a target both workflows build (test_release_workflow).
TARGETS = (("darwin", "arm64"), ("darwin", "amd64"), ("linux", "arm64"), ("linux", "amd64"))

# Homebrew's names for the blocks each target sits in.
OS_BLOCK = {"darwin": "on_macos", "linux": "on_linux"}
CPU_BLOCK = {"arm64": "on_arm", "amd64": "on_intel"}

SUM_LINE = re.compile(r"^([0-9a-f]{64}) [ *](\S+)$")


class Refused(Exception):
    pass


def read_sums(text):
    """{file name: hex} from sha256sum's lines; text mode ("  ") or binary (" *")."""
    sums = {}
    for n, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        m = SUM_LINE.match(line)
        if not m:
            raise Refused("line %d is not a sha256sum line: %r" % (n, line))
        if m.group(2) in sums:
            raise Refused("%s is listed more than once" % m.group(2))
        sums[m.group(2)] = m.group(1)
    return sums


def formula(version, sums, repo):
    def archive(goos, goarch):
        return "antler_%s_%s_%s.tar.gz" % (version, goos, goarch)

    missing = [archive(*t) for t in TARGETS if archive(*t) not in sums]
    if missing:
        raise Refused("has no line for %s" % ", ".join(missing))

    base = "https://github.com/%s/releases/download/v%s/" % (repo, version)
    out = [
        "# antler %s, written by dev/gen-formula.py from the release's SHA256SUMS." % version,
        "# Every release writes it again, so an edit made here does not last.",
        "class Antler < Formula",
        '  desc "Tickets, pull requests and wiki pages from the terminal"',
        '  homepage "https://github.com/%s"' % repo,
        # No version line: Homebrew reads it from the URLs, and its audit
        # refuses a line that says the same. The licence is the repository's
        # LICENSE.
        '  license "Apache-2.0"',
    ]
    for goos in ("darwin", "linux"):
        out += ["", "  %s do" % OS_BLOCK[goos]]
        for t in TARGETS:
            if t[0] != goos:
                continue
            name = archive(*t)
            out += [
                "    %s do" % CPU_BLOCK[t[1]],
                '      url "%s%s"' % (base, name),
                '      sha256 "%s"' % sums[name],
                "    end",
            ]
        out.append("  end")
    out += [
        "",
        "  def install",
        '    bin.install "antler"',
        "    # antler setup's \"Start from an example\" reads examples/profiles one",
        "    # directory above the binary's real path: the keg's prefix, once",
        "    # Homebrew's bin/antler link is followed. README.md, CHANGELOG.md,",
        "    # LICENSE and NOTICE are installed into the prefix by Homebrew itself.",
        '    prefix.install "examples"',
        "  end",
        "",
        "  test do",
        '    assert_match "antler #{version}", shell_output("#{bin}/antler --version")',
        "  end",
        "end",
    ]
    return "\n".join(out) + "\n"


def main(argv=None):
    p = argparse.ArgumentParser(description="Write the Homebrew formula for one release.")
    p.add_argument("version", help="the release's version, x.y.z (a leading v is dropped)")
    p.add_argument("sums", help="the release's SHA256SUMS")
    p.add_argument("--repo", default=DEFAULT_REPO,
                   help="the GitHub repository whose release holds the archives (default: %(default)s)")
    p.add_argument("-o", "--output", help="write the formula here (default: stdout)")
    args = p.parse_args(argv)

    version = args.version[1:] if args.version.startswith("v") else args.version
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        p.error("%r is not a release version (x.y.z)" % args.version)
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", args.repo):
        p.error("%r is not a GitHub repository (owner/name)" % args.repo)

    path = pathlib.Path(args.sums)
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as e:
        print("gen-formula: cannot read %s: %s" % (path, e.strerror), file=sys.stderr)
        return 1
    try:
        rb = formula(version, read_sums(text), args.repo)
    except Refused as e:
        print("gen-formula: %s %s; no formula was written" % (path.name, e), file=sys.stderr)
        return 1

    if args.output is None:
        sys.stdout.write(rb)
        return 0
    # Written beside the target and renamed over it, so a failed write never
    # leaves a formula that a later step attaches half finished.
    out = pathlib.Path(args.output)
    fd, tmp = tempfile.mkstemp(prefix=".antler.rb.", dir=out.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(rb)
        os.chmod(tmp, 0o644)
        os.replace(tmp, out)
    except BaseException:
        os.unlink(tmp)
        raise
    return 0


if __name__ == "__main__":
    sys.exit(main())
