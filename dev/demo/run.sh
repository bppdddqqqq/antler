#!/usr/bin/env bash
# Start Claude Code over a clone of the demo repository, with antler and Claude
# Code cut off from the person's own setup. Usage:
#   dev/demo/run.sh REPO CRED          setup, not recorded: tree, clone, plugin, login
#   dev/demo/run.sh --again TREE       a take, recorded: claude in that tree's clone
#   dev/demo/run.sh --prepare-only TREE REPO CRED   (no clone, no claude, no network)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
. "$HERE/env.sh"

prepare_only=0
if [ "${1:-}" = "--again" ]; then
  shift
  [ "$#" -eq 1 ] || { echo "usage: run.sh --again TREE" >&2; exit 2; }
  tree="$1"
  if [ ! -f "$tree/xdg/antler/profiles/demo.json" ]; then
    echo "demo: $tree holds no xdg/antler/profiles/demo.json; run dev/demo/run.sh REPO CRED first" >&2
    exit 1
  fi
  clones=()
  for d in "$tree"/work/*/; do
    [ -d "$d" ] && clones+=("${d%/}")
  done
  if [ "${#clones[@]}" -ne 1 ]; then
    echo "demo: $tree/work must hold exactly one clone, found ${#clones[@]}" >&2
    exit 1
  fi
  tree="$(cd "$tree" && pwd)"
  demo_check_binary "$DEMO_CHECKOUT/bin/antler" "$DEMO_CHECKOUT/.claude-plugin/plugin.json" || exit 1
  vault="$(demo_real_vault)"
  cd "${clones[0]}"
  demo_env_args "$tree" "$vault"
  exec env "${DEMO_ENV_ARGS[@]}" claude
fi

if [ "${1:-}" = "--prepare-only" ]; then
  prepare_only=1
  shift
fi

if [ "$prepare_only" = 1 ]; then
  [ "$#" -eq 3 ] || { echo "usage: run.sh --prepare-only TREE REPO CRED" >&2; exit 2; }
  tree="$1"; repo="$2"; cred="$3"
else
  [ "$#" -eq 2 ] || { echo "usage: run.sh REPO CRED" >&2; exit 2; }
  repo="$1"; cred="$2"
fi

demo_check_args "$repo" "$cred" || exit 2

if [ "$prepare_only" = 1 ]; then
  if [ ! -d "$tree" ] || [ -n "$(ls -A "$tree")" ]; then
    echo "demo: $tree must be an existing, empty directory" >&2
    exit 1
  fi
fi

demo_check_binary "$DEMO_CHECKOUT/bin/antler" "$DEMO_CHECKOUT/.claude-plugin/plugin.json" || exit 1

# Before anything is overridden: moving ANTLER_CONFIG moves the vault with it.
vault="$(demo_real_vault)"

if [ "$prepare_only" = 0 ]; then
  tree="$(mktemp -d)"
fi
tree="$(cd "$tree" && pwd)"
demo_tree_init "$tree" "$repo" "$cred"

if [ "$prepare_only" = 1 ]; then
  demo_env "$tree" "$vault"
  exit 0
fi

# git runs under the person's own environment, not the demo's.
work="$tree/work/${repo##*/}"
mkdir -p "$tree/work"
git clone "https://github.com/$repo.git" "$work"

demo_run "$tree" "$vault" claude plugin marketplace add "$DEMO_CHECKOUT"
demo_run "$tree" "$vault" claude plugin install antler@antler
if ! demo_run "$tree" "$vault" antler whoami; then
  echo "demo: antler whoami failed. Check that the credential '$cred' is in the vault (it is a credentialKey in antler auth list --json) and that it is bound to api.github.com." >&2
  exit 1
fi

# Not recorded: claude starts once here so the person logs in (with an account
# whose name is fine to show); every take then reuses this tree and its login.
echo "demo: tree is $tree; claude starts now so you can log in. Check /mcp lists only antler's server, then exit."
(cd "$work" && demo_run "$tree" "$vault" claude) || true
echo "demo: for each take, record: dev/demo/run.sh --again $tree"
