# Sourced by dev/demo/run.sh, never run. It builds the isolated environment the
# README's Claude walk is recorded in: antler and Claude Code see one demo
# profile, a throwaway state/cache/Claude directory, and the person's own vault
# only by its path. Nothing here reads or prints a credential.

DEMO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEMO_CHECKOUT="$(cd "$DEMO_DIR/../.." && pwd)"

# demo_check_args REPO CRED: owner/name and a credential name, restricted to
# characters that are safe in a URL, a path and a JSON value alike.
demo_check_args() {
  local repo="${1:-}" cred="${2:-}"
  if ! [[ "$repo" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$ ]]; then
    echo "demo: REPO must look like owner/name (letters, digits, . _ -), got: $repo" >&2
    return 2
  fi
  if ! [[ "$cred" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]]; then
    echo "demo: CRED must be a credential name (letters, digits, . _ -), got: $cred" >&2
    return 2
  fi
}

# demo_real_vault: the vault the person's own antler uses. Call it before
# anything is overridden, because moving ANTLER_CONFIG moves the vault with it.
demo_real_vault() {
  if [ -n "${ANTLER_VAULT:-}" ]; then
    printf '%s\n' "$ANTLER_VAULT"
  elif [ -n "${ANTLER_CONFIG:-}" ]; then
    printf '%s\n' "$(dirname "$ANTLER_CONFIG")/credentials.enc"
  else
    printf '%s\n' "${XDG_CONFIG_HOME:-$HOME/.config}/antler/credentials.enc"
  fi
}

# demo_tree_init TREE REPO CRED: the demo profile and config, and the empty
# state, cache and Claude directories. JSON goes through an encoder; the
# values travel as argv, never inside the Python source.
demo_tree_init() {
  local tree="$1" repo="$2" cred="$3"
  mkdir -p "$tree/xdg/antler/profiles" "$tree/state" "$tree/cache" "$tree/claude"
  python3 -c '
import json, sys
template, out, repo, cred = sys.argv[1:5]
with open(template, encoding="utf-8") as f:
    p = json.load(f)
p["organisations"]["demo"]["defaults"]["github"]["repos"] = [repo]
p["sources"]["github-com"]["credentialKey"] = cred
with open(out, "w", encoding="utf-8") as f:
    json.dump(p, f, indent=2)
    f.write("\n")
' "$DEMO_DIR/profile.template.json" "$tree/xdg/antler/profiles/demo.json" "$repo" "$cred"
  python3 -c '
import json, sys
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump({"defaultOrganisation": "demo"}, f)
    f.write("\n")
' "$tree/xdg/antler/config.json"
}

# demo_check_binary BIN PLUGIN_JSON: the binary exists and is the version the
# checkout's plugin declares, so the recording shows what the checkout holds.
demo_check_binary() {
  local bin="$1" plugin="$2" have want
  if [ ! -x "$bin" ]; then
    echo "demo: $bin is missing; run ./dev/build-go.sh" >&2
    return 1
  fi
  want="$(python3 -c '
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    print(json.load(f)["version"])
' "$plugin")"
  have="$("$bin" --version 2>/dev/null | head -n 1 | awk '{print $2}')" || true
  if [ -z "$want" ] || [ "$have" != "$want" ]; then
    echo "demo: $bin is version '${have:-unknown}', the plugin is '$want'; run ./dev/build-go.sh" >&2
    return 1
  fi
}

# demo_env TREE VAULT: KEY=VALUE lines for `env`. The vault is a path only.
demo_env() {
  local tree="$1" vault="$2"
  printf '%s\n' \
    "XDG_CONFIG_HOME=$tree/xdg" \
    "ANTLER_CONFIG=$tree/xdg/antler/config.json" \
    "ANTLER_VAULT=$vault" \
    "ANTLER_STATE=$tree/state" \
    "ANTLER_CACHE=$tree/cache" \
    "CLAUDE_CONFIG_DIR=$tree/claude" \
    "PATH=$DEMO_CHECKOUT/bin:$PATH" \
    "ANTLER_WRITE_GUARD_BIN=$DEMO_CHECKOUT/bin/antler"
}
