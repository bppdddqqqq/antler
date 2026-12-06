#!/usr/bin/env bash
# Run the whole suite in a copy of this tree that holds only what is public:
# every overlay and archive-only path dev/path-classes.txt lists is deleted --
# the organisations' profiles, plugins and goldens, a fork's own rules and CI,
# this repository's history -- and so are the marketplace entries an overlay
# directory owns. Phase 2's exit: public Antler builds and tests with no
# organisation in the tree. Copies the tracked and untracked-but-not-ignored
# files as they are on disk, so uncommitted work -- a new test file included --
# is checked too.
#
# It scans that copy for terms too (dev/term-scan.sh), before the suites
# write anything into it, and prints the scan last: the values this
# checkout's own profiles declare, read before they were deleted, plus the
# installed profiles, the people roster and the git identity where this
# machine has them. Building without an organisation proves nothing about a
# host named in prose, so a green suite is not a public tree until this
# passes too. Its flags pass through:
#
#   dev/check-public-tree.sh [--terms FILE] [--no-installed] [--commits REPO [--range REVS]]
set -euo pipefail
SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
scan=()
while [ $# -gt 0 ]; do
  case "$1" in
    --terms|--commits)
      [ $# -ge 2 ] || { echo "check-public-tree: $1 needs a value" >&2; exit 2; }
      case "$2" in /*) scan+=("$1" "$2") ;; *) scan+=("$1" "$PWD/$2") ;; esac
      shift 2 ;;
    --range)
      [ $# -ge 2 ] || { echo "check-public-tree: $1 needs a value" >&2; exit 2; }
      scan+=("$1" "$2"); shift 2 ;;
    --no-installed) scan+=("$1"); shift ;;
    *) echo "usage: dev/check-public-tree.sh [--terms FILE] [--no-installed] [--commits REPO [--range REVS]]" >&2; exit 2 ;;
  esac
done
if [ -d "$SRC/profiles" ]; then
  scan+=(--profiles "$SRC/profiles")
fi
tmp="$(mktemp -d)"; scanned="$(mktemp -d)"; printed=0
# The scan's report is printed last, and also when a suite fails first: a
# hit is worth seeing whatever else went wrong.
show_scan() { cat "$scanned/out"; cat "$scanned/err" >&2; printed=1; }
trap '[ "$printed" = 1 ] || [ ! -e "$scanned/out" ] || show_scan; rm -rf "$tmp" "$scanned"' EXIT
python3 -I - "$SRC" "$tmp" <<'EOF'
import os, shutil, subprocess, sys
src, dst = sys.argv[1], sys.argv[2]
files = subprocess.run(["git", "-C", src, "ls-files", "-z", "-co", "--exclude-standard"], capture_output=True, check=True).stdout.split(b"\0")
for f in filter(None, files):
    p = os.path.join(src, f.decode())
    if os.path.isfile(p):
        os.makedirs(os.path.dirname(os.path.join(dst, f.decode())), exist_ok=True)
        shutil.copy2(p, os.path.join(dst, f.decode()))
EOF
python3 -I "$SRC/dev/path-classes.py" strip "$tmp"
# Scanned before the suites run in the copy: they leave a binary, caches and
# bytecode in it, which are not the public tree and would only blur the count.
status=0
"$SRC/dev/term-scan.sh" ${scan[@]+"${scan[@]}"} "$tmp" >"$scanned/out" 2>"$scanned/err" || status=$?
(
  cd "$tmp"
  go vet ./...
  go test ./...
  ./dev/build-go.sh
  python3 -m unittest discover -s tests -t tests
)
echo "public tree: the suites pass with no overlay or archive path in it"
# Printed last, so its own last line -- the roster's absence, when it is
# absent -- is the last thing printed.
show_scan
exit "$status"
