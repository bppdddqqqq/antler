#!/usr/bin/env bash
#
# Store the credentials the RESOLVED organisation's roles ask for.
#
# This script is a SHIM. What it did -- read the credential keys out of the
# profiles, prompt for each one that is missing, and store it where the tool
# looks -- is `antler auth setup` now, and lives in the binary because the store it
# writes to is an encrypted vault the shell cannot open. That command is
# scoped to the resolved organisation by default (config-security 6:
# prompting for every discovered profile's credentials failed a healthy
# machine over a token it never uses) -- `--all` is the escape hatch back to
# every profile's, which is why this shim forwards it.
#
#   ./setup-tokens.sh            add whichever of the resolved organisation's credentials are missing
#   ./setup-tokens.sh --force    re-prompt for every one of them
#   ./setup-tokens.sh --all      the same, for every discovered profile's credentials
#   ./setup-tokens.sh --remove   removed; see below
#
# It is kept rather than deleted because README, doctor.sh and an installed
# checkout all name it, and a setup step that vanishes is worse than one that
# redirects. It goes when phase 9 closes out the boundary work.

set -uo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ANTLER="$SRC/bin/antler"

ARGS=()
for arg in "$@"; do
  case "$arg" in
    --force)   ARGS+=(--force) ;;
    --all)     ARGS+=(--all) ;;
    --remove)
      cat >&2 <<'MSG'
setup-tokens.sh: --remove is gone.

Credentials live in antler's own vault now, and removing one is per-source:

    antler auth list              see what is stored and where
    antler auth remove <source>   remove one from the vault
MSG
      exit 2 ;;
    -h|--help) sed -n '2,21p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "setup-tokens.sh: unknown option '$arg'" >&2; exit 2 ;;
  esac
done

if [ ! -x "$ANTLER" ]; then
  printf 'setup-tokens.sh: %s is not built yet.\n' "$ANTLER" >&2
  printf '  run ./dev/build-go.sh first -- the credentials to ask for come from the profiles it reads.\n' >&2
  exit 1
fi

printf 'setup-tokens.sh is now a shim for `antler auth setup`; running it.\n\n'
exec "$ANTLER" auth setup "${ARGS[@]}"
