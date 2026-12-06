#!/bin/sh
# Build bin/antler.
#
# The version is internal/version.Number, a Go constant, so this script no
# longer stamps one. It read the Python implementation's __version__ until that
# was deleted -- one number for both implementations was the
# honest reading while there were two, and `antler --version` was a graded parity
# case that compared them byte for byte.
#
# -X is still available for a build that wants to override it (a nightly, a
# fork, a bisect); an ordinary build sets nothing and the constant answers.
#
# The output is gitignored, so a fresh clone has no bin/antler until this runs.
# doctor.sh reports that rather than leaving it to surface as "antler: command not
# found" later.
#
# Dev-only, like dev/gen-completions.py: never installed.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

# go resolves a package against the module of the CURRENT directory, not of the
# path it is given: run from another checkout -- the main clone, while building
# a worktree's -- it refuses the path as outside its module, and from outside
# any module it finds no go.mod at all. So build from the root.
cd "$root"
CGO_ENABLED=0 go build -o "$root/bin/antler" ./cmd/antler

echo "bin/antler $("$root/bin/antler" --version | sed 's/^antler //')"
