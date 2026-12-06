#!/usr/bin/env python3
"""
Print one version's section of CHANGELOG.md: a release's notes.

    python3 dev/release-notes.py 2.34.0            # or v2.34.0, the tag
    python3 dev/release-notes.py 2.34.0 --changelog path/to/CHANGELOG.md

Dev-only, like the rest of dev/: never installed. The release workflow
(.github/workflows/release.yml) runs it twice -- once before anything is built,
to refuse a tag whose version has no notes, and once to write the GitHub
Release's -- and docs/releasing.md runs it by hand to preview them.

A section is the text under a "## <version>" heading, up to the next level-one
or level-two heading; "### " headings inside it are part of it. The version is
the heading's first word, compared whole, so 1.2.3 never reads 1.2.30's
section, and a "## 2.23.0 to 2.30.1" range answers only for its first version.
A line inside a fenced code block is never a heading: a shell example's
"## comment" does not end a section.

Refused, with exit status 1 and nothing on stdout: no section for the version,
a section that is empty (the state a bump leaves when the entries stay under
"Unreleased"), and two sections for one version.
"""

import argparse
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent

HEADING = re.compile(r"^(#{1,2}) (.*)$")
FENCE = re.compile(r"^\s*(```|~~~)")


def sections(lines):
    """Yield (heading text, body lines) for every level-two heading."""
    fence = None
    heading, body = None, []
    for line in lines:
        m = FENCE.match(line)
        if m:
            if fence is None:
                fence = m.group(1)
            elif m.group(1) == fence:
                fence = None
        elif fence is None:
            h = HEADING.match(line)
            if h:
                if heading is not None:
                    yield heading, body
                heading, body = (h.group(2) if h.group(1) == "##" else None), []
                continue
        if heading is not None:
            body.append(line)
    if heading is not None:
        yield heading, body


def notes(text, version):
    """The section's text, trimmed of blank lines at either end. Raises
    LookupError naming what is wrong when there is not exactly one, or it is
    empty."""
    found = [body for heading, body in sections(text.splitlines())
             if heading.split()[:1] == [version]]
    if not found:
        raise LookupError('has no section for %s (a "## %s" heading)' % (version, version))
    if len(found) > 1:
        raise LookupError('has more than one "## %s" section' % version)
    body = found[0]
    while body and not body[0].strip():
        body.pop(0)
    while body and not body[-1].strip():
        body.pop()
    if not body:
        raise LookupError('has an empty "## %s" section' % version)
    return "\n".join(body) + "\n"


def main(argv=None):
    p = argparse.ArgumentParser(description="Print one version's CHANGELOG.md section.")
    p.add_argument("version", help="the version, or its tag (a leading v is dropped)")
    p.add_argument("--changelog", default=str(ROOT / "CHANGELOG.md"),
                   help="the changelog to read (default: this checkout's)")
    args = p.parse_args(argv)
    version = args.version[1:] if args.version.startswith("v") else args.version
    path = pathlib.Path(args.changelog)
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as e:
        print("release-notes: cannot read %s: %s" % (path, e.strerror), file=sys.stderr)
        return 1
    try:
        out = notes(text, version)
    except LookupError as e:
        print("release-notes: %s %s; a release's notes are its version's section, "
              "moved there from \"Unreleased\" by the bump (docs/releasing.md)"
              % (path.name, e.args[0]), file=sys.stderr)
        return 1
    sys.stdout.write(out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
