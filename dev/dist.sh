#!/bin/sh
# Build antler for one target and pack it as a release archive:
#
#   dev/dist.sh <goos>/<goarch> <outdir>       e.g. dev/dist.sh darwin/arm64 dist
#
# It prints the archive's file name, in <outdir>, and nothing else on stdout:
# antler_<version>_<goos>_<goarch>.tar.gz, or .zip for windows. The archive
# holds one directory of the same name, with the binary, README.md,
# CHANGELOG.md, LICENSE and NOTICE when the tree has them, and examples/.
#
# This is the one definition of how a shipped binary is built and packed. The
# go workflow's cross-compile job runs it for every target on every push, and
# the release workflow runs it for a tag, so the build a branch proves is the
# build a release ships; two copies of these lines would drift, and the drift
# would show only in a release. bin/antler (dev/build-go.sh) is the developer's
# build, and stays untrimmed.
#
# Dev-only, like everything in dev/: never installed.
set -eu

usage() {
	echo "usage: dev/dist.sh <goos>/<goarch> <outdir>" >&2
	exit 2
}
[ $# -eq 2 ] || usage
case $1 in
?*/?*) ;;
*) usage ;;
esac
goos=${1%/*}
goarch=${1#*/}

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$2"
out=$(CDPATH= cd -- "$2" && pwd)
# go resolves a package against the module of the current directory (see
# dev/build-go.sh), so everything below runs from the root.
cd "$root"

# The version is a Go constant; ask a host build for it rather than parsing the
# source, so the archive's name cannot disagree with what --version says. A
# GOOS or GOARCH left in the caller's environment would make that build one
# this machine cannot run, so neither reaches it.
line=$(env -u GOOS -u GOARCH go run ./cmd/antler --version)
version=$(printf '%s\n' "$line" | awk 'NR == 1 { print $2 }')
if [ -z "$version" ]; then
	echo "dev/dist.sh: antler --version named no version: $line" >&2
	exit 1
fi

name="antler_${version}_${goos}_${goarch}"
exe=antler
if [ "$goos" = windows ]; then
	exe=antler.exe
fi
stage="$out/$name"
rm -rf "$stage" "$out/$name.tar.gz" "$out/$name.zip"
mkdir -p "$stage"

# CGO_ENABLED=0: one static binary per target, cross-compiled from any host.
# -trimpath: the binary records module paths, never the build machine's
# directories.
GOOS=$goos GOARCH=$goarch CGO_ENABLED=0 go build -trimpath -o "$stage/$exe" ./cmd/antler
cp README.md CHANGELOG.md "$stage/"
# Apache-2.0 asks that a distribution carry the licence and, where the work
# has one, its NOTICE.
for f in LICENSE NOTICE; do
	if [ -f "$f" ]; then
		cp "$f" "$stage/"
	fi
done
# antler setup's "Start from an example" reads examples/profiles/ beside the
# executable, or one directory above it, so an archive carries it.
cp -R examples "$stage/"

cd "$out"
if [ "$goos" = windows ]; then
	archive="$name.zip"
	zip -qr "$archive" "$name"
else
	# A zip, which is also what upload-artifact makes of a bare file, drops
	# the executable bit; a tarball keeps it. COPYFILE_DISABLE keeps a Mac's
	# tar from adding AppleDouble ._ files for extended attributes.
	archive="$name.tar.gz"
	COPYFILE_DISABLE=1 tar -czf "$archive" "$name"
fi
rm -rf "$stage"
echo "$archive"
