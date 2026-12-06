#!/usr/bin/env python3
"""Read dev/path-classes.txt: which repository each path of a tree belongs to.

    python3 dev/path-classes.py list {public,overlay,archive} [DIR]
    python3 dev/path-classes.py strip DIR
    python3 dev/path-classes.py refuse [DIR]

`list` prints every file of DIR (default: this checkout) in one class, one
path per line. `strip` deletes every file that is not public from DIR -- a
COPY, never a checkout -- and drops the marketplace entries an overlay
directory owns: what is left is the public tree. `refuse` exits 1 when DIR
holds any file that is not public, and is what Antler's CI runs (guard 2 of
the split design): it reports each claiming pattern and how many files it
claimed, never a path, because an overlay path can be named after the
organisation it carries.

A DIR that is a git work tree is read as git would ship it (tracked, plus
untracked and not ignored); any other DIR is walked.

This is the one reader of the class file, so dev/check-public-tree.sh, the
split and both repositories' CI cannot disagree about a path.
"""

import argparse
import fnmatch
import json
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
CLASSES = ("public", "overlay", "archive")
MARKETPLACE = ".claude-plugin/marketplace.json"


class Pattern:
    def __init__(self, cls, text, line):
        self.cls, self.text, self.line = cls, text, line
        self.directory = text.endswith("/")
        self.segments = text.rstrip("/").split("/")

    def claims(self, path):
        parts = path.split("/")
        if self.directory:
            if len(parts) <= len(self.segments):
                return False
        elif len(parts) != len(self.segments):
            return False
        return all(fnmatch.fnmatchcase(p, s) for p, s in zip(parts, self.segments))


def read_classes(path):
    """The patterns, in file order. A malformed line is refused by number:
    a class file that silently drops a line would make a path public."""
    patterns = []
    with open(path, encoding="utf-8") as f:
        for n, raw in enumerate(f, 1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            fields = line.split()
            if len(fields) != 2 or fields[0] not in CLASSES[1:]:
                sys.exit(f"{path}:{n}: want '<overlay|archive> <pattern>'")
            if fields[1].startswith("/") or ".." in fields[1].split("/"):
                sys.exit(f"{path}:{n}: a pattern is relative to the tree's top")
            patterns.append(Pattern(fields[0], fields[1], n))
    return patterns


def classify(path, patterns):
    """The class of one slash-separated path, and the pattern that decided it
    (None for public). The first matching line wins."""
    for p in patterns:
        if p.claims(path):
            return p.cls, p
    return "public", None


def files_of(tree):
    if os.path.exists(os.path.join(tree, ".git")):
        out = subprocess.run(
            ["git", "-C", tree, "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
            capture_output=True, check=True).stdout
        return sorted(p for p in out.decode().split("\0")
                      if p and os.path.lexists(os.path.join(tree, p)))
    found = []
    for top, dirs, names in os.walk(tree):
        dirs[:] = [d for d in dirs if d != ".git"]
        for name in names:
            found.append(os.path.relpath(os.path.join(top, name), tree).replace(os.sep, "/"))
    return sorted(found)


def marketplace_entries(tree, patterns):
    """The marketplace's plugin entries, each with the class of its source."""
    path = os.path.join(tree, MARKETPLACE)
    if not os.path.isfile(path):
        return None, []
    with open(path, encoding="utf-8") as f:
        doc = json.load(f)
    out = []
    for entry in doc.get("plugins", []):
        source = str(entry.get("source", "")).removeprefix("./").rstrip("/")
        cls, pattern = classify(source + "/", patterns) if source else ("public", None)
        out.append((entry, cls, pattern))
    return doc, out


def cmd_list(args, patterns):
    for f in files_of(args.dir):
        if classify(f, patterns)[0] == args.cls:
            print(f)


def cmd_strip(args, patterns):
    tree = args.dir
    if os.path.exists(os.path.join(tree, ".git")):
        sys.exit(f"{tree} is a git work tree; strip deletes files, so give it a copy")
    for f in files_of(tree):
        if classify(f, patterns)[0] != "public":
            os.remove(os.path.join(tree, f))
    for top, dirs, names in os.walk(tree, topdown=False):
        if top != tree and not os.listdir(top):
            os.rmdir(top)
    doc, entries = marketplace_entries(tree, patterns)
    if doc is not None:
        doc["plugins"] = [e for e, cls, _ in entries if cls == "public"]
        with open(os.path.join(tree, MARKETPLACE), "w", encoding="utf-8") as f:
            json.dump(doc, f, indent=2)
            f.write("\n")


def cmd_refuse(args, patterns):
    claimed = {}
    for f in files_of(args.dir):
        cls, pattern = classify(f, patterns)
        if pattern is not None:
            claimed[pattern] = claimed.get(pattern, 0) + 1
    _, entries = marketplace_entries(args.dir, patterns)
    for _, cls, pattern in entries:
        if pattern is not None:
            claimed[pattern] = claimed.get(pattern, 0) + 1
    if not claimed:
        print("path classes: every file is public")
        return 0
    for p in sorted(claimed, key=lambda p: p.line):
        print(f"path classes: {claimed[p]} file(s) or marketplace entries claimed by "
              f"'{p.cls} {p.text}' (line {p.line}); this tree must carry none",
              file=sys.stderr)
    return 1


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--classes", default=os.path.join(HERE, "path-classes.txt"),
                    help="the class file (default: dev/path-classes.txt beside this script)")
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("list", help="print every file of one class")
    p.add_argument("cls", choices=CLASSES)
    p.add_argument("dir", nargs="?", default=ROOT)
    p = sub.add_parser("strip", help="delete every file that is not public from a copy")
    p.add_argument("dir")
    p = sub.add_parser("refuse", help="exit 1 when any file is not public")
    p.add_argument("dir", nargs="?", default=ROOT)
    args = ap.parse_args(argv)
    patterns = read_classes(args.classes)
    return {"list": cmd_list, "strip": cmd_strip, "refuse": cmd_refuse}[args.cmd](args, patterns) or 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
