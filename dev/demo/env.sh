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
  mkdir -p "$tree/xdg/antler/profiles" "$tree/xdg/antler/projects" "$tree/state" "$tree/cache" "$tree/claude" "$tree/work"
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
  # The clone is placed for antler (a project whose root is work/), so the
  # queue's write tools are registered when a session starts there. It is not
  # named "demo": a project and an organisation of one name make a bare key
  # ambiguous.
  python3 -c '
import json, sys
tree, out = sys.argv[1:3]
with open(out, "w", encoding="utf-8") as f:
    json.dump({"schema": "3.1", "name": "demo-walk",
               "organisations": {"primary": "demo"},
               "roots": [tree + "/work"]}, f, indent=2)
    f.write("\n")
' "$tree" "$tree/xdg/antler/projects/demo-walk.json"
  # Claude Code loads the account's claude.ai connectors (mail, calendar, ...)
  # unless told not to; a take must not be able to put them on screen. Written
  # before the plugin install, which adds to this file.
  python3 -c '
import json, sys
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump({"disableClaudeAiConnectors": True}, f)
    f.write("\n")
' "$tree/claude/settings.json"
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
    "ANTLER_STATE=$tree/state/seen.json" \
    "ANTLER_CACHE=$tree/cache" \
    "CLAUDE_CONFIG_DIR=$tree/claude" \
    "PATH=$DEMO_CHECKOUT/bin:$PATH" \
    "ANTLER_WRITE_GUARD_BIN=$DEMO_CHECKOUT/bin/antler"
}

# demo_env_args TREE VAULT: fills DEMO_ENV_ARGS for `env`: an -u for every
# ANTLER_*, ANTHROPIC_* and CLAUDE* variable of the caller's that demo_env does
# not itself set (the Claude ones would replace the login the person chose; a
# person's ANTLER_PROFILE_PATH adds profiles rather than replacing them, so it
# would show their own in the recording), then demo_env's lines. Every command
# run under the demo goes through this, so a caller cannot forget it.
demo_env_args() {
  local tree="$1" vault="$2" name line
  DEMO_ENV_ARGS=()
  while IFS= read -r name; do
    case "$name" in
      ANTLER_CONFIG|ANTLER_VAULT|ANTLER_STATE|ANTLER_CACHE|ANTLER_WRITE_GUARD_BIN) ;;
      ANTLER_*|ANTHROPIC_*) DEMO_ENV_ARGS+=(-u "$name") ;;
      CLAUDE_CONFIG_DIR) ;;
      CLAUDE*) DEMO_ENV_ARGS+=(-u "$name") ;;
    esac
  done < <(compgen -e)
  while IFS= read -r line; do DEMO_ENV_ARGS+=("$line"); done < <(demo_env "$tree" "$vault")
}

# demo_run TREE VAULT COMMAND...: COMMAND under the demo environment.
demo_run() {
  local tree="$1" vault="$2"
  shift 2
  demo_env_args "$tree" "$vault"
  env "${DEMO_ENV_ARGS[@]}" "$@"
}
