#!/bin/sh
# Write <dir>/SHA256SUMS over the release archives in <dir>, and print it:
#
#   dev/checksums.sh dist
#
# The lines are sha256sum's own ("<hex>  <file name>"), the names relative to
# <dir> and sorted, so a person checks a download with `sha256sum -c
# SHA256SUMS` -- or `shasum -a 256 -c SHA256SUMS` on a Mac without sha256sum,
# which writes and reads the same lines -- and dev/gen-formula.py takes the
# Homebrew formula's hashes from it. Only antler_*.tar.gz and antler_*.zip are
# summed: the notes and the formula published beside them are not archives.
#
# Dev-only, like everything in dev/: never installed.
set -eu

if [ $# -ne 1 ]; then
	echo "usage: dev/checksums.sh <dir>" >&2
	exit 2
fi
cd "$1"

# dist.sh names every archive antler_<version>_<goos>_<goarch>, so a name
# holds no space and the list can be word-split below.
files=$(for f in antler_*.tar.gz antler_*.zip; do
	if [ -f "$f" ]; then echo "$f"; fi
done | LC_ALL=C sort)
if [ -z "$files" ]; then
	echo "dev/checksums.sh: no antler_*.tar.gz or antler_*.zip in $1" >&2
	exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
	sum="sha256sum"
else
	sum="shasum -a 256"
fi
# shellcheck disable=SC2086 # $sum and $files are split on purpose (see above)
$sum $files >SHA256SUMS.tmp
mv SHA256SUMS.tmp SHA256SUMS
cat SHA256SUMS
