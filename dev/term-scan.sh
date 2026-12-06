#!/usr/bin/env bash
# Scan a tree -- and, given a repository, its commits -- for every
# term that must not reach a public repository: the hosts, keys,
# repositories and names confidential profiles declare, the lines of a term
# file, the people roster's logins, and the git identity of whoever runs it.
# A hit names a location and where its term came from ("installed profile 2
# (….json), host 1", "people roster, line 14"), never the term, and the scan
# exits 1 on any. Without a roster its last line says the tree is not ready
# to publish; that line alone changes no exit.
#
#   dev/term-scan.sh [--profiles DIR]... [--terms FILE] [--no-installed]
#                    [--commits REPO [--range REVS]] [TREE]
#
#   --profiles DIR   a directory of the repository's own profiles, read before
#                    anything strips them (dev/check-public-tree.sh passes
#                    profiles/); repeatable
#   --terms FILE     one term per line, # for a comment; also read from
#                    $ANTLER_TERMSCAN_TERMS. CI writes it from a secret.
#                    A line under three characters is refused unless it
#                    starts with =, which takes the rest at any length
#                    (=zq for an organisation known by two letters)
#   --no-installed   leave out the installed profiles (~/.config/antler/
#                    profiles, each pack's, every $ANTLER_PROFILE_PATH entry)
#   --commits REPO   also scan REPO's commits -- authors, committers,
#                    messages, every line each adds and every path it
#                    changes -- with its branch and tag names, tags'
#                    messages and notes; a shallow clone is refused
#   --range REVS     only the commits REVS names
#                    (refs/remotes/upstream/master..HEAD) and the branch
#                    checked out, no other ref, tag or note: what a branch
#                    offers upstream
#
# The roster is read where the roster check reads it: $ANTLER_PEOPLE, else
# people.local beside the user config.
#
# The scan is pkg/config's TestThePublicTreeNamesNobody, run with go test, so
# its terms are derived and matched by the same code as the boundary scanner's
# (see that file); this script only names its inputs and prints its report.
set -euo pipefail
SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

usage() { sed -n '/^#   dev\/term-scan.sh/,/^# The roster/p' "${BASH_SOURCE[0]}" | sed '$d' | sed 's/^# \{0,1\}//' >&2; }
abs() { case "$1" in /*) printf '%s\n' "$1" ;; *) printf '%s/%s\n' "$PWD" "$1" ;; esac; }

profiles="" terms="${ANTLER_TERMSCAN_TERMS:-}" installed=1 commits="" range="" tree=""
while [ $# -gt 0 ]; do
  case "$1" in
    --profiles) [ $# -ge 2 ] || { usage; exit 2; }; profiles="${profiles:+$profiles:}$(abs "$2")"; shift 2 ;;
    --terms) [ $# -ge 2 ] || { usage; exit 2; }; terms="$(abs "$2")"; shift 2 ;;
    --no-installed) installed=0; shift ;;
    --commits) [ $# -ge 2 ] || { usage; exit 2; }; commits="$(abs "$2")"; shift 2 ;;
    --range) [ $# -ge 2 ] || { usage; exit 2; }; range="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    -*) echo "term-scan: unknown flag $1" >&2; usage; exit 2 ;;
    *) [ -z "$tree" ] || { echo "term-scan: one tree at a time" >&2; exit 2; }; tree="$(abs "$1")"; shift ;;
  esac
done
if [ -z "$tree$commits" ]; then
  echo "term-scan: name a tree, a repository (--commits), or both" >&2; usage; exit 2
fi
if [ -n "$range" ] && [ -z "$commits" ]; then
  echo "term-scan: --range narrows --commits, which is missing" >&2; exit 2
fi
if [ -n "$terms" ] && [ ! -r "$terms" ]; then
  echo "term-scan: cannot read the term file $terms" >&2; exit 2
fi

report="$(mktemp)"; log="$(mktemp)"; trap 'rm -f "$report" "$log"' EXIT
status=0
ANTLER_TERMSCAN_TREE="$tree" ANTLER_TERMSCAN_COMMITS="$commits" ANTLER_TERMSCAN_RANGE="$range" \
ANTLER_TERMSCAN_PROFILES="$profiles" ANTLER_TERMSCAN_TERMS="$terms" \
ANTLER_TERMSCAN_INSTALLED="$installed" ANTLER_TERMSCAN_REPORT="$report" \
  go -C "$SRC" test ./pkg/config/ -run '^TestThePublicTreeNamesNobody$' -count=1 >"$log" 2>&1 || status=$?
if [ -s "$report" ]; then
  cat "$report"
else
  # No report: the scan never ran -- a build failure, or a profile, term file
  # or roster that would not parse, which go test's words name by its path.
  cat "$log" >&2
  [ "$status" -ne 0 ] || status=1
fi
exit "$status"
