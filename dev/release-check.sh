#!/bin/sh
# Decide whether a tag may be released, before anything is built:
#
#   dev/release-check.sh v2.34.0
#
# It prints the version (2.34.0) when the tag is v<x.y.z>, that version is the
# one this tree's antler --version names (internal/version.Number), and
# CHANGELOG.md has notes for it (dev/release-notes.py). Otherwise it says which,
# on stderr, and exits 1.
#
# The release workflow's first step, so a tag the release could not stand
# behind fails while failing costs nothing: a release whose archives say one
# version and whose tag another can be corrected only by deleting both, after
# somebody may have downloaded it. docs/releasing.md runs it by hand before the
# tag is pushed.
#
# Dev-only, like everything in dev/: never installed.
set -eu

if [ $# -ne 1 ]; then
	echo "usage: dev/release-check.sh v<x.y.z>" >&2
	exit 2
fi
tag=$1
version=${tag#v}
# Only the v is checked here: version.Number is always x.y.z
# (TestTheNumberIsASemver), so the comparison below refuses any other shape,
# a pre-release's included.
if [ "$version" = "$tag" ]; then
	echo "dev/release-check.sh: $tag is not a release tag; one is v<x.y.z>, the version's own number" >&2
	exit 1
fi

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

# Asked of a host build, as dev/dist.sh asks it to name the archives, so the
# check and the names cannot read the version two different ways.
line=$(env -u GOOS -u GOARCH go run ./cmd/antler --version)
number=$(printf '%s\n' "$line" | awk 'NR == 1 { print $2 }')
if [ "$version" != "$number" ]; then
	echo "dev/release-check.sh: tag $tag is $version, but this tree builds antler $number" \
		"(internal/version.Number); bump the version first (docs/releasing.md), or tag v$number" >&2
	exit 1
fi

python3 dev/release-notes.py "$version" >/dev/null
echo "$version"
