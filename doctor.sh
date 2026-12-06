#!/usr/bin/env bash
#
# Check that the antler toolchain is correctly set up on this machine, and
# report what is still missing rather than letting it surface as a failing
# API call later.
#
#   ./doctor.sh              what a user needs, including host reachability
#   ./doctor.sh --offline    skip every network probe
#   ./doctor.sh --dev        add the checks for developing antler itself: the
#                            people roster, links into linked worktrees or
#                            another checkout, the checkout's profiles and
#                            generated completions, and contract versions
#
# $CLAUDE_SETTINGS overrides the settings.json checked for the agent hooks
# section (default ~/.claude/settings.json), the same way $ANTLER_HOOKS_DIR
# overrides where they are expected to be installed.
#
# $CLAUDE_PLUGINS_DIR overrides where the harness's plugin bookkeeping is read
# from (default ~/.claude/plugins), so the plugin section can be checked
# without touching the real one.
#
# Exit status: 0 all good (warnings allowed), 1 something is broken.

set -uo pipefail
shopt -s nullglob

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

BIN_DIR="${ANTLER_BIN_DIR:-$HOME/.local/bin}"
SKILLS_DIR="${ANTLER_SKILLS_DIR:-$HOME/.claude/skills}"
HOOKS_DIR="${ANTLER_HOOKS_DIR:-$HOME/.claude/hooks}"
SETTINGS="${CLAUDE_SETTINGS:-$HOME/.claude/settings.json}"
CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME/.config}"
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"
# Same default and same override as install.sh writes to. If they disagree,
# this reports a directory nothing installs into.
ZSH_COMP_DIR="${ANTLER_ZSH_COMP_DIR:-$DATA_HOME/zsh/site-functions}"
BASH_COMP_DIR="${ANTLER_BASH_COMP_DIR:-$DATA_HOME/bash-completion/completions}"
FISH_COMP_DIR="${ANTLER_FISH_COMP_DIR:-$CONFIG_HOME/fish/completions}"
STATE_HOME="${XDG_STATE_HOME:-$HOME/.local/state}"

# DEV adds what only somebody working on antler can act on (E6). A user's run
# used to carry them -- a missing people roster that guards this repository,
# not theirs -- and a warning a person cannot act on teaches them to read past
# the ones they can.
OFFLINE=0
DEV=0
for arg in "$@"; do
  case "$arg" in
    --offline|--no-network) OFFLINE=1 ;;
    --dev) DEV=1 ;;
    -h|--help) sed -n '3,13p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "doctor.sh: unknown option '$arg'" >&2; exit 2 ;;
  esac
done

FAILED=0
WARNED=0
# BLOCKING counts the warnings that say "antler will not work right now" -- a
# credential the resolved organisation needs is missing, a host does not
# answer, no organisation resolves, the write guard cannot answer -- which is
# a different claim from "the install has a rough edge", and the summary
# says the two apart. Each is a warning, not a FAIL: the install itself is
# sound. BLOCKED_IN names the sections they are in, so the summary can say
# where to look.
BLOCKING=0
BLOCKED_IN=""
SECTION=""
missing_tokens=0
unreachable=0
intercepted=0

if [ -t 1 ]; then
  G=$'\033[32m'; Y=$'\033[33m'; R=$'\033[31m'; DIM=$'\033[2m'; Z=$'\033[0m'
else
  G=""; Y=""; R=""; DIM=""; Z=""
fi

ok()   { printf '  %sok%s    %s\n'   "$G" "$Z" "$1"; }
warn() { printf '  %swarn%s  %s\n'   "$Y" "$Z" "$1"; WARNED=$((WARNED + 1)); }
bad()  { printf '  %sFAIL%s  %s\n'   "$R" "$Z" "$1"; FAILED=$((FAILED + 1)); }
hint() { printf '        %s%s%s\n'   "$DIM" "$1" "$Z"; }
info() { printf '  %sinfo%s  %s\n'   "$DIM" "$Z" "$1"; }
head_() { printf '\n%s\n' "$1"; SECTION="$1"; }
# block is a warning about something that stops real calls (see BLOCKING).
block() {
  warn "$1"
  BLOCKING=$((BLOCKING + 1))
  case ", $BLOCKED_IN, " in
    *", $SECTION, "*) ;;
    *) BLOCKED_IN="${BLOCKED_IN:+$BLOCKED_IN, }$SECTION" ;;
  esac
}

# clone_git runs git in the clone it names and nowhere else: the same scrub
# and fsmonitor rule as org_roots below and pkg/config/git.go. A hook or
# `git rebase --exec` exports GIT_DIR, which outranks -C, and the pathspec
# and config variables change what a query means; core.fsmonitor is a
# program a repository can name. A subshell, so nothing leaks back.
clone_git() (
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY \
    GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_CEILING_DIRECTORIES \
    GIT_DISCOVERY_ACROSS_FILESYSTEM GIT_CONFIG GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT \
    GIT_LITERAL_PATHSPECS GIT_GLOB_PATHSPECS GIT_NOGLOB_PATHSPECS GIT_ICASE_PATHSPECS
  for v in $(compgen -e); do
    case "$v" in GIT_CONFIG_KEY_*|GIT_CONFIG_VALUE_*) unset "$v" ;; esac
  done
  GIT_TERMINAL_PROMPT=0 git -c core.fsmonitor=false "$@"
)

# Prints the toplevel of the linked worktree $1 lies in, or nothing when it
# lies in a main checkout or in no repository. A link into a linked worktree
# works until the worktree is removed, and then the tool is "command not
# found" everywhere -- which reads as anything but its real cause (#222). The
# test is git's own: a linked worktree's git dir is not its common dir.
linked_worktree() {
  local dir gd cd
  # An empty path (realpath failed) would make dirname answer ".", and git
  # would then judge doctor's own working directory instead.
  [ -n "$1" ] || return 0
  dir="$(dirname "$1")"
  gd="$(git -C "$dir" rev-parse --path-format=absolute --git-dir 2>/dev/null)" || return 0
  cd="$(git -C "$dir" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || return 0
  [ "$gd" != "$cd" ] && git -C "$dir" rev-parse --show-toplevel 2>/dev/null
  return 0
}

# HOOK_SNIPPET_PY prints what wiring a hook by hand means, read from the
# plugin's own .claude-plugin/hooks.json so there is one place that says which
# events each hook runs on: one `"<Event>": [...]` line per entry running the
# hook named in argv[2], with argv[3] as its command. A matcher naming one of
# the plugin's own tools (mcp__...) is left out: those tools exist only once
# the plugin is installed, and then the plugin arms the hook itself -- wired
# by hand as well, it would run twice. install.sh carries the same text, on
# purpose, as it does PACK_FACTS_PY; tests/test_doctor_hooks.py holds the two
# to each other.
HOOK_SNIPPET_PY='
import json, os, sys
try:
    with open(sys.argv[1]) as f:
        hooks = json.load(f).get("hooks")
except Exception:
    sys.exit(0)
for event, entries in hooks.items() if isinstance(hooks, dict) else []:
    for e in entries if isinstance(entries, list) else []:
        m = e.get("matcher") if isinstance(e, dict) else None
        if not isinstance(e, dict) or (isinstance(m, str) and m.startswith("mcp__")):
            continue
        for h in e.get("hooks") if isinstance(e.get("hooks"), list) else []:
            c = h.get("command") if isinstance(h, dict) else None
            if not isinstance(c, str) or os.path.basename(c.strip().strip("\"")) != sys.argv[2]:
                continue
            run = {"type": "command", "command": sys.argv[3]}
            if isinstance(h.get("timeout"), int):
                run["timeout"] = h["timeout"]
            entry = {"matcher": m, "hooks": [run]} if isinstance(m, str) else {"hooks": [run]}
            print("\"%s\": [%s]" % (event, json.dumps(entry)))
'

# hook_command names an installed hook as a settings.json entry runs it:
# through $HOME when it is under it, so the line reads the same on every
# machine, and by its full path otherwise ($ANTLER_HOOKS_DIR).
hook_command() {
  case "$HOOKS_DIR/$1" in
    "$HOME"/*) printf '%s' "\$HOME${HOOKS_DIR#"$HOME"}/$1" ;;
    *) printf '%s' "$HOOKS_DIR/$1" ;;
  esac
}

# hook_wiring prints, as hints, how to wire hook $1 into $SETTINGS by hand.
hook_wiring() {
  local lines
  lines="$(python3 -c "$HOOK_SNIPPET_PY" "$SRC/.claude-plugin/hooks.json" "$1" "$(hook_command "$1")" 2>/dev/null)"
  if [ -z "$lines" ]; then
    hint "or wire it yourself under each event .claude-plugin/hooks.json runs it on"
    return 0
  fi
  hint "or add it yourself to $SETTINGS, under \"hooks\":"
  while IFS= read -r l; do hint "  $l"; done <<EOF
$lines
EOF
}

# hook_events names the events hook $1 runs on, for a hint that has to say
# which entries are its own.
hook_events() {
  python3 -c "$HOOK_SNIPPET_PY" "$SRC/.claude-plugin/hooks.json" "$1" x 2>/dev/null |
    sed -n 's/^"\([^"]*\)".*/\1/p' | tr '\n' ' ' | sed 's/ $//; s/ /, /g'
}

# ---------------------------------------------------------------- interpreter ---
head_ "Interpreter"
if command -v python3 >/dev/null 2>&1; then
  pyver="$(python3 -c 'import sys; print("%d.%d.%d" % sys.version_info[:3])' 2>/dev/null)"
  if python3 -c 'import sys; sys.exit(0 if sys.version_info >= (3, 9) else 1)' 2>/dev/null; then
    ok "python3 $pyver"
  else
    bad "python3 $pyver is too old (need 3.9+)"
    hint "xcode-select --install    # or: brew install python"
  fi
else
  bad "python3 not found"
  hint "xcode-select --install    # or: brew install python"
fi

# ------------------------------------------------------------------ go binary ---
# bin/antler is the Go implementation and is gitignored, so a fresh clone has none
# until dev/build-go.sh runs. This is checked on its own because the tools loop
# below globs bin/*: a binary that was never built produces no row there at all,
# and `antler` would just be quietly absent from PATH with nothing saying why.
head_ "antler: the Go binary"
if [ -x "$SRC/bin/antler" ]; then
  ok "bin/antler built  ($("$SRC/bin/antler" --version 2>/dev/null | head -n 1))"
else
  bad "bin/antler is not built -- \`antler\` will not exist on PATH"
  hint "./dev/build-go.sh   then ./install.sh"
fi

# ---------------------------------------------------------------------- tools ---
head_ "Tools"
for tool in "$SRC"/bin/*; do
  # A tool is a file. Anything else in bin/ -- a stray __pycache__ left by a
  # Python loader, say -- is not something to check for on PATH, and reporting
  # it as a missing tool would fail this script on a phantom.
  [ -f "$tool" ] || continue
  name="$(basename "$tool")"

  # Syntax-check Python tools without writing __pycache__ next to the source.
  case "$(head -n 1 "$tool")" in
    *python*)
      if ! python3 -c 'import ast,sys; ast.parse(open(sys.argv[1]).read())' "$tool" 2>/dev/null; then
        bad "$name does not parse as Python"
        continue
      fi
      ;;
  esac

  # A link whose target is gone is not a missing install, and saying "not on
  # your PATH" sends the reader to PATH. The usual cause is a link into a
  # worktree that has since been removed.
  if [ -L "$BIN_DIR/$name" ] && [ ! -e "$BIN_DIR/$name" ]; then
    bad "$name is a dangling link to $(readlink "$BIN_DIR/$name")"
    hint "the checkout it pointed into is gone (a removed worktree?) -- run ./install.sh from the main checkout"
    continue
  fi

  if ! resolved="$(command -v "$name" 2>/dev/null)"; then
    bad "$name is not on your PATH"
    hint "./install.sh   then add to ~/.zshrc:  export PATH=\"\$HOME/.local/bin:\$PATH\""
    continue
  fi

  # Follow the symlink and confirm it points back into this checkout, so a
  # stale link from an older location is reported instead of silently used.
  target="$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$resolved" 2>/dev/null)"
  expected="$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$tool" 2>/dev/null)"
  version="$("$resolved" --version 2>/dev/null | head -n 1)"
  worktree="$(linked_worktree "$target")"

  # Where the link points is a developer's question -- a worktree, another
  # checkout -- so a user's run says only that the tool resolves (--dev).
  if [ "$DEV" = 0 ]; then
    ok "$name -> $resolved${version:+  ($version)}"
  elif [ -n "$worktree" ]; then
    # Warned even when it is this checkout: the link is right today and
    # dangles the moment the worktree is removed.
    warn "$name resolves into the linked worktree $worktree${version:+  ($version)}"
    hint "removing that worktree leaves $name dangling -- run ./install.sh from the main checkout"
  elif [ "$target" = "$expected" ]; then
    ok "$name -> $resolved${version:+  ($version)}"
  else
    warn "$name resolves to $target, not this checkout"
    hint "expected $expected -- run ./install.sh to repoint it"
  fi
done

# ------------------------------------------------- the plugin, read early ---
# Whether the antler plugin is installed, enabled and so arming the guard and
# bringing the skills -- read here, before "Agent skills", because that section
# has to know the plugin route too: there the skills are antler:<name>, from the
# plugin, and none in $SKILLS_DIR is the route working, not a missing install.
# Reported in "Claude Code plugin" below. See there for why every answer
# degrades to "could not tell".
PLUGIN_NAME=antler
PLUGINS_DIR="${CLAUDE_PLUGINS_DIR:-$HOME/.claude/plugins}"
plugin_state=absent
if [ -f "$PLUGINS_DIR/installed_plugins.json" ]; then
  plugin_state="$(python3 -c '
import json, sys

try:
    with open(sys.argv[1]) as f:
        doc = json.load(f)
except Exception:
    print("unknown"); sys.exit(0)

plugins = doc.get("plugins")
if not isinstance(plugins, dict):
    print("unknown"); sys.exit(0)

want = sys.argv[2]
for key in plugins:
    # Installed plugins are keyed <name>@<marketplace>.
    if key == want or key.startswith(want + "@"):
        print("installed"); sys.exit(0)
print("absent")
' "$PLUGINS_DIR/installed_plugins.json" "$PLUGIN_NAME" 2>/dev/null)"
  [ -n "$plugin_state" ] || plugin_state=unknown
fi

# Presence in installed_plugins.json is not enablement -- settings.json's
# enabledPlugins map can carry an explicit `false` for an installed plugin
# (one keystroke in the /plugin menu), and an installed-but-disabled plugin
# arms nothing. Only checked when something is actually installed to check.
plugin_enabled=unknown
if [ "$plugin_state" = installed ]; then
  plugin_enabled="$(python3 -c '
import json, sys

path, want = sys.argv[1], sys.argv[2]

try:
    with open(path) as f:
        doc = json.load(f)
except FileNotFoundError:
    print("enabled"); sys.exit(0)  # no settings.json: nothing has disabled it
except Exception:
    print("unknown"); sys.exit(0)

enabled = doc.get("enabledPlugins")
if enabled is None:
    print("enabled"); sys.exit(0)  # never toggled: on by default
if not isinstance(enabled, dict):
    print("unknown"); sys.exit(0)

for key, val in enabled.items():
    if key == want or key.startswith(want + "@"):
        print("disabled" if val is False else "enabled")
        sys.exit(0)
print("enabled")  # installed but not listed: on by default
' "$SETTINGS" "$PLUGIN_NAME" 2>/dev/null)"
  [ -n "$plugin_enabled" ] || plugin_enabled=unknown
fi

# The one fact the hooks section actually needs: does the plugin arm a hook
# right now. "unknown" is its own state rather than folded into "no" -- a
# health check that cannot confirm arming must say so, not claim disarmed.
case "$plugin_state" in
  installed)
    case "$plugin_enabled" in
      disabled) plugin_armed=no ;;
      unknown) plugin_armed=unknown ;;
      *) plugin_armed=yes ;;
    esac
    ;;
  unknown) plugin_armed=unknown ;;
  *) plugin_armed=no ;;
esac

# The plugin's root as Claude Code hands it to a hook ($CLAUDE_PLUGIN_ROOT):
# that variable when it is set, else each installPath its bookkeeping lists for
# the plugin. Where its manifest says its version and its own bin/antler is.
plugin_roots=""
if [ -n "${CLAUDE_PLUGIN_ROOT-}" ]; then
  plugin_roots="$CLAUDE_PLUGIN_ROOT"
elif [ "$plugin_state" = installed ]; then
  plugin_roots="$(python3 -c '
import json, sys
try:
    with open(sys.argv[1]) as f:
        plugins = json.load(f).get("plugins")
except Exception:
    sys.exit(0)
for key, entries in plugins.items() if isinstance(plugins, dict) else []:
    if key.startswith(sys.argv[2] + "@"):
        for e in entries if isinstance(entries, list) else [entries]:
            p = e.get("installPath") if isinstance(e, dict) else None
            if isinstance(p, str) and p:
                print(p)
' "$PLUGINS_DIR/installed_plugins.json" "$PLUGIN_NAME" 2>/dev/null)"
fi

# --------------------------------------------------------------------- skills ---
head_ "Agent skills"
# On the plugin route the skills are the plugin's, as antler:<name>, and
# $SKILLS_DIR holds none of them -- `./install.sh --no-skills` is how that
# route installs. A skill missing there is then the route working, and
# "./install.sh" would be the advice that makes every skill exist twice. So a
# missing skill is said once for the route, not once per skill: from the
# plugin (ok), from a plugin that is disabled, or from one whose enablement
# could not be read. Without the plugin it is a missing install, per skill.
from_plugin=""
for skill in "$SRC"/skills/*/; do
  name="$(basename "$skill")"
  if [ ! -d "$SKILLS_DIR/$name" ] && { [ "$plugin_state" = installed ] || [ "$plugin_armed" = unknown ]; }; then
    from_plugin="${from_plugin:+$from_plugin, }$name"
  elif [ ! -d "$SKILLS_DIR/$name" ]; then
    warn "$name not installed in $SKILLS_DIR"
    hint "./install.sh"
  elif ! diff -rq "$skill" "$SKILLS_DIR/$name" >/dev/null 2>&1 &&
       ! grep -qxF -e "$name" "$SKILLS_DIR/.installed-by-antler" 2>/dev/null; then
    # install.sh replaces only a skill its manifest lists, so ./install.sh
    # alone would leave this one as it is.
    warn "$name in $SKILLS_DIR is not antler's: it is not in antler's skills manifest, so ./install.sh leaves it"
    hint "move it aside, then ./install.sh installs antler's $name"
  elif ! diff -rq "$skill" "$SKILLS_DIR/$name" >/dev/null 2>&1; then
    warn "$name is installed but differs from this checkout"
    hint "./install.sh   (skills are copied, not linked)"
  else
    ok "$name"
  fi
done
if [ -n "$from_plugin" ]; then
  case "$plugin_armed" in
    yes)
      ok "the $PLUGIN_NAME plugin brings them, as $PLUGIN_NAME:<name>: $from_plugin" ;;
    unknown)
      warn "not in $SKILLS_DIR, and whether the $PLUGIN_NAME plugin brings them could not be read: $from_plugin"
      hint "confirm the plugin: claude plugin list   (or ./install.sh to copy them instead)" ;;
    *)
      warn "the $PLUGIN_NAME plugin is disabled, so its skills are off too: $from_plugin"
      hint "claude plugin enable $PLUGIN_NAME   (or ./install.sh to copy them instead)" ;;
  esac
fi

# --------------------------------------------------------------- the plugin ---
# There are two ways to get the skills and the write guard onto a machine now,
# and having BOTH is worse than either: every skill exists twice, under its own
# name and under antler:<name>, with byte-identical trigger
# descriptions and nothing to tell them apart. An agent picks whichever it
# reads first. That is the failure install.sh's manifest was built to prevent,
# arriving through a door the manifest cannot see -- so it is reported here.
#
# The harness's plugin bookkeeping is read to find out, and those files carry
# no contract. Every answer therefore degrades to "could not tell" rather than
# to a failure: a health check must not break because an internal format moved.
head_ "Claude Code plugin"

# The plugin's write queue and orchestrator are a mod (the "modules" key in
# .claude-plugin/hooks.json), which needs a Claude Code that supports plugin
# modules. The earliest release that does is not recorded anywhere this
# checkout can read -- a prototype of the queue was measured on 2.1.316,
# docs/superpowers/specs/2026-11-02-antler-write-queue-design.md -- so the
# version is said, for the reader to check against Claude Code's release
# notes, and never graded: there is no minimum here to warn below.
if command -v claude >/dev/null 2>&1; then
  claude_version="$(claude --version 2>/dev/null | head -n 1)"
  if [ -n "$claude_version" ]; then
    info "claude --version: $claude_version"
  else
    info "claude is on PATH, but \`claude --version\` said nothing"
  fi
fi

case "$plugin_state" in
  installed)
    if [ "$plugin_enabled" = disabled ]; then
      warn "$PLUGIN_NAME is installed as a plugin but DISABLED -- arming nothing"
      hint "enabledPlugins in $SETTINGS marks it false"
      hint "claude plugin enable $PLUGIN_NAME"
    else
      ok "$PLUGIN_NAME is installed as a plugin"
    fi
    if [ -s "$SKILLS_DIR/.installed-by-$PLUGIN_NAME" ]; then
      warn "the skills are ALSO copied into $SKILLS_DIR -- every skill exists twice"
      hint "identical trigger descriptions, so an agent picks whichever it reads first"
      hint "pick the plugin:   ./install.sh --uninstall && ./install.sh --no-skills"
      hint "or pick install.sh: claude plugin uninstall $PLUGIN_NAME"
    fi
    ;;
  unknown)
    warn "could not read $PLUGINS_DIR/installed_plugins.json -- cannot tell whether the plugin is installed"
    hint "not a failure: the harness's own bookkeeping has no stable format to rely on"
    ;;
  *)
    ok "not installed as a plugin; the ./install.sh route is in use"
    hint "the plugin route arms the write guard by itself, with no settings.json edit:"
    hint "  claude plugin marketplace add $SRC && claude plugin install $PLUGIN_NAME"
    ;;
esac

# The plugin's antler: what its MCP server's launcher (.claude-plugin/antler-mcp)
# runs -- the first that is there of $ANTLER_WRITE_GUARD_BIN, PATH and the
# plugin's own bin/antler, the order the guard's front and the queue resolve
# it in -- and whether it is the plugin's version. The plugin brings no binary
# when installed from a git URL (bin/antler is gitignored), and then its MCP
# server cannot start, its queue does nothing and its guard blocks every agent
# call naming antler: blocking. Another version works, but reads the mod's
# and the skills' questions with another command set: a warning. The plugin's
# own session-start check says the same, once per plugin version
# (mod/queue/binary.ts). Not asked of a disabled plugin, which runs nothing.
#
# plugin_version_of ROOT: the version its manifest names, or nothing.
plugin_version_of() {
  python3 -c '
import json, sys
try:
    with open(sys.argv[1]) as f:
        v = json.load(f).get("version")
except Exception:
    sys.exit(0)
if isinstance(v, str) and v and v.isprintable():
    print(v)
' "$1/.claude-plugin/plugin.json" 2>/dev/null
}
# version_of BINARY: the version word of its `--version` (antler 2.35.0 (...)),
# or nothing; given VERSION_WAIT_TENTHS, for the reason answers_guard below is.
VERSION_WAIT_TENTHS=50
version_of() {
  local tmp pid i=0
  tmp="$(mktemp "${TMPDIR:-/tmp}/antler-doctor-version.XXXXXX")" || return 0
  "$1" --version >"$tmp" 2>/dev/null </dev/null &
  pid=$!
  while kill -0 "$pid" 2>/dev/null && [ "$i" -lt "$VERSION_WAIT_TENTHS" ]; do
    sleep 0.1
    i=$((i + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    kill -9 "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  else
    wait "$pid" 2>/dev/null && sed -n 's/^antler[[:space:]][[:space:]]*\([^[:space:]][^[:space:]]*\).*/\1/p' "$tmp" | head -n 1
  fi
  rm -f "$tmp"
}
# version_newer A B: whether version A is newer than B, both x.y.z, compared
# part by part as numbers (2.10.0 is newer than 2.9.0); false for one that is
# not a version.
version_newer() {
  awk -v a="$1" -v b="$2" 'BEGIN {
    if (a !~ /^[0-9]+(\.[0-9]+)*$/ || b !~ /^[0-9]+(\.[0-9]+)*$/) exit 1
    na = split(a, x, "."); nb = split(b, y, ".")
    for (i = 1; i <= (na > nb ? na : nb); i++) {
      if (x[i] + 0 > y[i] + 0) exit 0
      if (x[i] + 0 < y[i] + 0) exit 1
    }
    exit 1
  }'
}
install_hints() {
  hint "install antler $1: brew upgrade antler, or brew install bppdddqqqq/antler/antler (Homebrew's is the latest release)"
  hint "  or the archive for this platform from https://github.com/bppdddqqqq/antler/releases/tag/v$1, its antler linked onto PATH"
  hint "  or, in a checkout of antler at v$1: ./dev/build-go.sh, then ./install.sh (claude plugin update $PLUGIN_NAME for the plugin's own copy)"
}
if [ "$plugin_state" = installed ] && [ "$plugin_enabled" != disabled ]; then
  while IFS= read -r root; do
    [ -n "$root" ] || continue
    pv="$(plugin_version_of "$root")"
    [ -n "$pv" ] || continue
    run_bin=""
    if [ -n "${ANTLER_WRITE_GUARD_BIN-}" ]; then
      run_bin="$(command -v -- "$ANTLER_WRITE_GUARD_BIN" 2>/dev/null)" || run_bin=""
      { [ -f "$run_bin" ] && [ -x "$run_bin" ]; } || run_bin=""
    fi
    [ -n "$run_bin" ] || run_bin="$(command -v antler 2>/dev/null)" || run_bin=""
    if [ -z "$run_bin" ] && [ -f "$root/bin/antler" ] && [ -x "$root/bin/antler" ]; then
      run_bin="$root/bin/antler"
    fi
    if [ -z "$run_bin" ]; then
      block "the $PLUGIN_NAME plugin $pv has no antler to run: none on PATH, none at $root/bin/antler"
      hint "its MCP server cannot start, and its write guard blocks every agent call that mentions antler"
      install_hints "$pv"
      continue
    fi
    rv="$(version_of "$run_bin")"
    if [ "$rv" = "$pv" ]; then
      ok "the plugin runs antler $pv  ($run_bin)"
    elif version_newer "$rv" "$pv"; then
      # The plugin is the one behind (a marketplace copy not updated since):
      # brew upgrade changes nothing, and the plugin's version is a downgrade.
      warn "the $PLUGIN_NAME plugin is $pv, but the antler it runs ($run_bin) is $rv, newer than the plugin"
      hint "update the plugin to match: claude plugin marketplace update $PLUGIN_NAME && claude plugin update $PLUGIN_NAME"
      hint "  or, to keep plugin $pv, the archive from https://github.com/bppdddqqqq/antler/releases/tag/v$pv, its antler linked onto PATH"
    else
      warn "the $PLUGIN_NAME plugin is $pv, but the antler it runs ($run_bin) ${rv:+is $rv}${rv:-did not say its version}"
      install_hints "$pv"
    fi
  done <<EOF
$plugin_roots
EOF
fi

# PACK_FACTS_PY is the python every pack-reading block here starts with: what
# Claude Code's known_marketplaces.json says (read only; it carries no
# contract), where the packs live, and from those and `antler context --list
# --json`'s packs[], each pack marketplace's verdict and the packs that are
# gone. install.sh carries the same text; this is its copy, on purpose, as
# org_roots is.
PACK_FACTS_PY='
import json, os, subprocess, sys
def load_known(path):
    """{} for no file, None for one that cannot be read."""
    try:
        with open(path) as f:
            k = json.load(f)
        return k if isinstance(k, dict) else None
    except FileNotFoundError:
        return {}
    except Exception:
        return None
def packs_root(config_home):
    return os.path.realpath(os.path.join(config_home, "antler", "packs"))
def where(entry):
    """The realpath of the directory a known marketplace is read from, or ""."""
    if not isinstance(entry, dict):
        return ""
    src = entry.get("source") if isinstance(entry.get("source"), dict) else {}
    w = src.get("path") or entry.get("installLocation")
    return os.path.realpath(w) if isinstance(w, str) and w else ""
def pack_facts(doc, known, root):
    """rows: packs[] (None when absent); markets: name -> (dir, add|update|conflict|unknown),
    unknown when the Claude Code file cannot be read;
    gone: known marketplaces under the packs directory that no row names;
    registered: every known marketplace under the packs directory."""
    rows = doc.get("packs") if isinstance(doc, dict) else None
    rows = [r for r in rows if isinstance(r, dict)] if isinstance(rows, list) else None
    markets, gone = {}, set()
    for r in sorted(rows or [], key=lambda r: r.get("name") or ""):
        name, d = r.get("marketplace") or "", r.get("dir") or ""
        if not name or not d or name in markets:
            continue
        if known is None:
            # Unreadable is not "unknown to Claude Code": adding could
            # register what is registered already. doctor.sh reports it.
            markets[name] = (d, "unknown")
        elif name not in known:
            markets[name] = (d, "add")
        elif where(known[name]) == os.path.realpath(d):
            markets[name] = (d, "update")
        else:
            markets[name] = (d, "conflict")
    # registered: every known marketplace read from under the packs
    # directory, whatever the rows say -- a broken pack included. Only the
    # user-scope check reads it; removing anything goes by gone alone.
    registered = {n for n, e in (known or {}).items() if where(e).startswith(root + os.sep)}
    if rows is not None and known:
        names = {r.get("name") for r in rows if r.get("name")}
        gone = {n for n in registered if n not in names}
    # known: the name of every marketplace Claude Code has, None when its file
    # cannot be read. A removed pack has its marketplace taken out of it, so an id
    # left under that name is told by being in no marketplace at all.
    return {"rows": rows, "markets": markets, "gone": gone, "registered": registered,
            "known": set(known) if known is not None else None}
'

# ------------------------------------------------------ organisation skills ---
# An organisation's skills are a plugin of their own (plugins/org-<org>/) and
# belong only in that organisation's clones (#167). Loaded anywhere else they
# are offered in every unrelated repository on the machine, which is the defect
# that plugin split exists to end -- so the two ways that happens FAIL: a copy
# in the global skills directory, and the plugin enabled at user scope. A clone
# missing its skills only warns: nothing leaks, it has just lost something.
#
# The clones are the profile's roots plus those `antler context --init`
# recorded, both read from `antler context --list --json`, never a list of
# this script's own -- and a child organisation's clone is checked for each
# ancestor's plugin too, from `organisations[].lineage`, and a project's
# clone for each organisation in its `also` that resolves, as install.sh
# enables them. The Python below is a deliberate copy of
# install.sh's org_roots rather than a call into it -- this script has to
# diagnose an install whose installer is broken -- and prints the same
# pid|root|toplevel|state|old-ids shape, so the two can be read against each other.
head_ "Organisation skills"
org_skill_leaks=0
# Every organisation skill there is: this checkout's plugins/ and every
# installed pack's.
org_tiers=("$SRC"/plugins/org-*/skills/*/)
if [ -x "$SRC/bin/antler" ]; then
  while IFS= read -r pack_dir; do
    [ -n "$pack_dir" ] || continue
    org_tiers+=("$pack_dir"/plugins/org-*/skills/*/)
  done < <("$SRC/bin/antler" pack list --json 2>/dev/null | python3 -c '
import json, sys
try:
    rows = json.load(sys.stdin)
except Exception:
    sys.exit(0)
for r in rows if isinstance(rows, list) else []:
    if isinstance(r, dict) and r.get("source") != "path" and r.get("name") and r.get("dir"):
        print(r["dir"])
' 2>/dev/null)
fi
for tier in ${org_tiers[@]+"${org_tiers[@]}"}; do
  name="$(basename "$tier")"
  if [ -e "$SKILLS_DIR/$name" ]; then
    bad "$name is in $SKILLS_DIR, so it loads in every repository"
    hint "./install.sh   (removes what it installed there; anything else, delete by hand)"
    org_skill_leaks=1
  fi
done
if [ -f "$SETTINGS" ]; then
  while IFS= read -r pid; do
    [ -n "$pid" ] || continue
    bad "$pid is enabled at user scope, so it loads in every repository"
    hint "claude plugin disable $pid --scope user   (./install.sh does this)"
    org_skill_leaks=1
  done < <({ [ -x "$SRC/bin/antler" ] && "$SRC/bin/antler" context --list --json 2>/dev/null; } | python3 -c "$PACK_FACTS_PY"'
# Any of our marketplaces: the one this checkout is, and every pack
# marketplace -- see install.sh org_plugins_on_at_user_scope. An organisation
# plugin leaks into every repository whichever it came from.
try:
    doc = json.load(sys.stdin)
except Exception:
    doc = {}
facts = pack_facts(doc, load_known(sys.argv[3]), packs_root(sys.argv[4]))
ours = {sys.argv[2]} | facts["registered"] | {
    n for n, (d, v) in facts["markets"].items() if v != "conflict"}
try:
    with open(sys.argv[1]) as f:
        enabled = json.load(f).get("enabledPlugins") or {}
except Exception:
    sys.exit(0)
# A project-<p> plugin from a pack leaks the same way an organisation plugin does;
# this checkout ships none, so only the pack marketplaces count for it.
packs_ours = ours - {sys.argv[2]}
for k, v in enabled.items():
    if "@" not in k or v is not True:
        continue
    m = k.split("@", 1)[1]
    if (k.startswith("org-") and m in ours) or (k.startswith("project-") and m in packs_ours):
        print(k)
' "$SETTINGS" "$PLUGIN_NAME" "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" 2>/dev/null)
fi
# The third way: the antler plugin is a COPY in the plugin cache,
# taken when it was installed or last updated, so a cache from before the
# organisation's skills moved to plugins/org-<org>/ still ships them to every
# repository under antler:<name>. installPath is read from the
# harness's own bookkeeping, which carries no contract -- so an unreadable file
# says nothing here rather than failing, as in the plugin section above.
if [ -f "$PLUGINS_DIR/installed_plugins.json" ]; then
  while IFS= read -r install_path; do
    [ -n "$install_path" ] || continue
    for tier in "$SRC"/plugins/org-*/skills/*/; do
      name="$(basename "$tier")"
      if [ -e "$install_path/skills/$name" ]; then
        bad "$name is in the cached $PLUGIN_NAME plugin ($install_path), so it loads in every repository"
        hint "claude plugin update $PLUGIN_NAME@$PLUGIN_NAME   (./install.sh does this)"
        org_skill_leaks=1
      fi
    done
  done < <(python3 -c '
import json, sys
try:
    with open(sys.argv[1]) as f:
        plugins = json.load(f).get("plugins")
except Exception:
    sys.exit(0)
if not isinstance(plugins, dict):
    sys.exit(0)
for key, entries in plugins.items():
    if not key.startswith(sys.argv[2] + "@"):
        continue
    for e in entries if isinstance(entries, list) else [entries]:
        p = e.get("installPath") if isinstance(e, dict) else None
        if isinstance(p, str) and p:
            print(p)
' "$PLUGINS_DIR/installed_plugins.json" "$PLUGIN_NAME" 2>/dev/null)
fi
[ "$org_skill_leaks" = 0 ] && ok "no organisation skill loads outside its own clones"

if [ -x "$SRC/bin/antler" ]; then
  while IFS='|' read -r pid root top state old; do
    for id in $old; do
      if [ -n "$pid" ]; then
        warn "$id is still enabled in $root beside $pid -- its skills load twice"
        hint "./install.sh   (uninstalls it there; $pid replaces it)"
      else
        warn "$id is still enabled in $root, but its pack is no longer installed"
        hint "./install.sh   (uninstalls it there)"
      fi
    done
    case "$state" in
      enabled)
        # check-ignore answers 0 (ignored), 1 (not ignored) or 128 (git could
        # not tell, e.g. "this operation must be run in a work tree"). Only
        # a 1 is the leak; reading 128 as one warned about a clone two
        # exclude rules covered.
        ignored=0
        clone_git -C "$top" check-ignore -q .claude/settings.local.json 2>/dev/null || ignored=$?
        case "$ignored" in
          0) ok "$pid in $root" ;;
          1)
            warn "$top/.claude/settings.local.json is not git-ignored"
            hint "it is one \`git add .\` from that repository's history"
            hint "let Claude Code write it (claude plugin install $pid --scope local), which adds the global exclude"
            ;;
          *)
            warn "$pid in $root, but cannot tell whether $top/.claude/settings.local.json is git-ignored (git check-ignore exited $ignored)"
            hint "check by hand: git -C $top check-ignore -v .claude/settings.local.json"
            ;;
        esac
        ;;
      committed)
        # Only ever under trace: tracked -- see install.sh org_roots.
        ok "$pid in $root  (committed in .claude/settings.json)"
        ;;
      todo)
        case "$pid" in
          project-*) warn "$pid is not enabled in $root -- its project skills are missing there" ;;
          *) warn "$pid is not enabled in $root -- its organisation skills are missing there" ;;
        esac
        hint "./install.sh"
        ;;
      leftover)
        # Said, never removed: see install.sh org_roots. Local scope is the
        # toplevel the plugin was installed from, so the command runs there,
        # and it is quoted for the shell: the path comes from a profile and
        # the id from the clone's own settings file.
        lo="${pid%%@*}"
        case "$lo" in
          project-*) warn "$pid is enabled in $root, but no project this clone belongs to names it in its skills -- its skills load where they do not belong" ;;
          *) warn "$pid is enabled in $root, but nothing this clone resolves to binds organisation ${lo#org-} -- its skills load where they do not belong" ;;
        esac
        hint "(cd $(printf %q "$top") && claude plugin uninstall $(printf %q "$pid") --scope local)"
        hint "or, where it was enabled by hand rather than installed: (cd $(printf %q "$top") && claude plugin disable $(printf %q "$pid") --scope local)"
        ;;
      setaside)
        # Enabled by an install from before a pack project naming another
        # pack's organisation was set aside; see install.sh org_roots.
        warn "$pid is enabled in $root for a pack project that is set aside -- its skills load in roots its own organisation did not choose"
        hint "antler context --list   (its warnings say why the project is not read)"
        hint "(cd $(printf %q "$top") && claude plugin uninstall $(printf %q "$pid") --scope local)   (./install.sh --uninstall does this too)"
        ;;
      unshipped)
        info "organisation ${pid#org-} is a pack's, and its pack ships no $pid (or cannot be read now: antler pack list says), so none is enabled by install.sh in $root; this checkout's plugins/$pid is never used for it"
        ;;
      oldantler)
        warn "bin/antler predates this checkout's scripts; rebuild with ./dev/build-go.sh"
        hint "until then install.sh enables no organisation plugin: the binary names none"
        ;;
      missing) ;;   # not on this machine; nothing to report
      unresolved)
        warn "organisation ${pid#org-} does not resolve, so $pid is not enabled in $root"
        hint "antler context --list   (says why)"
        ;;
      undeclared)
        warn "no installed profile declares organisation ${pid#org-}, so $pid is not enabled in $root"
        hint "antler context --list   (its warnings name the project)"
        ;;
      not-git)
        warn "$root is a project root or pinned clone but not a git repository -- local scope has nowhere to live"
        ;;
      unsafe)
        warn "$root is a project root or pinned clone whose path holds a | or a control character (shown replaced) -- nothing is checked or enabled there"
        hint "rename it, or correct the root in the profile or project config that names it"
        ;;
    esac
  done < <("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c "$PACK_FACTS_PY"'
src, market = sys.argv[1], sys.argv[2]
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
facts = pack_facts(doc, load_known(sys.argv[3]), packs_root(sys.argv[4]))
packs = sorted((r for r in facts["rows"] or [] if r.get("name")), key=lambda r: r["name"])
conflicts = {n for n, (d, v) in facts["markets"].items() if v == "conflict"}
# A pack row with no marketplace is still there, only broken or interrupted.
unsettled = {r["name"] for r in packs if not r.get("marketplace")} | conflicts
# Where the plugin of an organisation comes from is the answer of antler,
# organisations[].plugin, never worked out here: {"marketplace": <pack>} for
# the organisation of a pack whose pack ships it, "checkout" only for one no
# pack declares -- the plugins/org-<org> of this checkout, when it has one --
# and null for the organisation of a pack that gets none. So the plugin of
# this checkout is never taken for the organisation of a pack, which is what
# let a pack aim it at roots of its own. An antler from before that key
# emits none, which enables nothing and fails closed.
NO_PLUGIN = object()
plugin_of = {o["name"]: o.get("plugin") for o in doc.get("organisations") or []
             if isinstance(o, dict) and isinstance(o.get("name"), str) and "plugin" in o}
# A row without the key is an antler built before it -- the binary is
# older than these scripts -- so said once rather than read as silence.
if any(isinstance(o, dict) and isinstance(o.get("name"), str) and "plugin" not in o
       for o in doc.get("organisations") or []):
    print("|||oldantler|")
def market_for(org):
    p = plugin_of.get(org, NO_PLUGIN)
    if isinstance(p, dict):
        m = p.get("marketplace")
        return m if isinstance(m, str) and m and m not in conflicts else None
    if p == "checkout" and os.path.isdir(os.path.join(src, "plugins", "org-" + org)):
        return market
    return None
# Every git query runs in the clone it names and nowhere else: a hook or
# `git rebase --exec` exports GIT_DIR, which outranks -C, and the pathspec and
# config variables change what a query means. core.fsmonitor is a program a
# repository can name. The same list as pkg/config/git.go.
GIT_ENV = {k: v for k, v in os.environ.items()
           if k not in ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
                        "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
                        "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES",
                        "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_CONFIG",
                        "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_TERMINAL_PROMPT",
                        "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS",
                        "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS")
           and not k.startswith(("GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"))}
GIT_ENV["GIT_TERMINAL_PROMPT"] = "0"
def git(path, *args):
    r = subprocess.run(["git", "-c", "core.fsmonitor=false", "-C", path] + list(args),
                       capture_output=True, text=True, env=GIT_ENV)
    return r.stdout if r.returncode == 0 else ""
def rev_parse(path, *args):
    return git(path, "rev-parse", *args).strip()
# Local scope lives at the MAIN checkout toplevel -- see install.sh org_roots.
def toplevel(path):
    common = rev_parse(path, "--path-format=absolute", "--git-common-dir").rstrip("/")
    if os.path.basename(common) == ".git":
        return os.path.dirname(common)
    return rev_parse(path, "--show-toplevel")
# A missing trace reads as none, so an older antler fails safe. Each clone
# carries the project it is a root or a pin of, for the other organisations
# that project binds, below; a pin of an organisation names none.
clones = [(p.get("organisation") or "", root, p.get("trace") or "none", p.get("name"))
          for p in doc.get("projects") or [] for root in p.get("roots") or []]
clones += [(m.get("organisation") or "", m.get("dir") or "", m.get("trace") or "none", m.get("project"))
           for m in doc.get("markers") or [] if m.get("organisation") and m.get("dir")]
# A project binding several organisations loads all their plugins (spec,
# Skills per tier; Phase 5): each clone is enabled for its primary, then for
# each organisation in the `alsoEnabled` of its project, in order, all under
# the one (strictest) trace of that project -- and each of those is followed
# by its own ancestors below. alsoEnabled is the part of `also` antler says
# may load there: a project shipped by a pack binds an organisation of
# another pack for reads only, since the own pack of an organisation decides
# what loads in its clones. It is the answer of antler, never worked out
# here. An older antler
# emits no alsoEnabled, so it enables the primary only, which fails closed.
# Anything not shaped as a list of names -- a bare string would otherwise be
# walked a character at a time -- reads as none.
also = {p.get("name"): [o for o in p.get("alsoEnabled") if isinstance(o, str) and o]
        for p in doc.get("projects") or []
        if isinstance(p, dict) and isinstance(p.get("name"), str) and isinstance(p.get("alsoEnabled"), list)}
# alsoEnabled is what the project DECLARES, not what resolves: one that no
# installed profile declares -- no row, or a row declaring no role and
# extending nothing (an overlay) -- is not read for the project, so its
# plugin is not enabled either, and is said as undeclared rather than
# skipped. One declared whose chain does not resolve is `broken` below. A row
# from an antler too old to emit roles is taken as declaring.
rows = {o.get("name"): o for o in doc.get("organisations") or []
        if isinstance(o, dict) and isinstance(o.get("name"), str)}
def declares(o):
    r = rows.get(o)
    return r is not None and not (r.get("roles") == {} and not r.get("extends"))
undeclared = {o for names in also.values() for o in names if not declares(o)}
clones = [(o, root, trace) for org, root, trace, proj in clones
          for o in ([org] + ((also.get(proj) or []) if org and isinstance(proj, str) else []))]
# A clone of a child organisation loads the skills of its parents too (Phase 4):
# each clone is enabled for org-<org>, then for each ancestor, nearest
# first, under the trace of the clone itself. An antler that emits no lineage
# enables no ancestor.
# Anything not shaped as a list of names -- a bare string would otherwise be
# walked a character at a time -- reads as no lineage.
lineage = {o.get("name"): [a for a in o.get("lineage") if isinstance(a, str) and a]
           for o in doc.get("organisations") or []
           if isinstance(o, dict) and isinstance(o.get("name"), str) and isinstance(o.get("lineage"), list)}
clones = [(o, root, trace) for org, root, trace in clones
          for o in ([org] + (lineage.get(org) or [] if org else []))]
# An organisation that declares itself and does not resolve resolves to
# nothing, so its clones are enabled for nothing -- no parent, and not its
# own plugin either. Whether it resolves is the answer antler gives, the
# check the catalog makes, read from `resolvable`, never worked out again here. An
# antler from before that key is read the way it always was: extends set
# and lineage [] is a chain that does not resolve, and an antler that emits
# no extends has nothing that reads as broken. Its clones still count
# toward the strictest trace below, which only ever makes a root stricter.
def resolvable(r):
    v = r.get("resolvable")
    if isinstance(v, bool):
        return v
    return not (isinstance(r.get("extends"), str) and r.get("extends") and r.get("lineage") == [])
broken = {n for n, r in rows.items() if declares(n) and not resolvable(r)}
def unsafe(c):
    return c == "|" or ord(c) < 0x20 or 0x7f <= ord(c) < 0xa0
def printable(s):
    # Every field is printed into a |-separated line and read back by the
    # shell, so a | or a control character in a root would forge a field or a
    # line. A root like that is never acted on, nor mangled into another path:
    # it is reported as unsafe, with those characters replaced.
    return not any(unsafe(c) for c in s)
def safe(s):
    return "".join("\ufffd" if unsafe(c) else c for c in s)
SETTINGS_CAP = 1 << 20
def plugins_in(path):
    """enabledPlugins of a settings file, {} for one that is absent, unreadable
    or not shaped as Claude Code writes it. Never an exception: a bad file in
    one clone must not stop the lines for every clone after it.

    The file is content the clone brought, and git commits a symbolic link as
    readily as a file, so it is read only as a regular file of at most
    SETTINGS_CAP bytes: never through a link, never blocking on a FIFO, never
    streaming a device such as /dev/zero until memory runs out."""
    import stat
    try:
        fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0))
    except OSError:
        return {}
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            return {}
        chunks, size = [], 0
        while size <= SETTINGS_CAP:
            chunk = os.read(fd, SETTINGS_CAP + 1 - size)
            if not chunk:
                break
            chunks.append(chunk)
            size += len(chunk)
        if size > SETTINGS_CAP:
            return {}
        enabled = json.loads(b"".join(chunks)).get("enabledPlugins")
    except Exception:
        return {}
    finally:
        os.close(fd)
    return enabled if isinstance(enabled, dict) else {}
def committed_on(top, name):
    """Markets this plugin is enabled from in the COMMITTED .claude/settings.json
    of the clone at top: only tracking makes the file the repository one."""
    if not git(top, "ls-files", "--", ".claude/settings.json").strip():
        return []
    return [k.split("@", 1)[1] for k, v in plugins_in(os.path.join(top, ".claude", "settings.json")).items()
            if isinstance(k, str) and v is True and k.startswith(name + "@")]
def clone_state(path):
    """(toplevel, state) of a clone: missing when it is not on this machine,
    not-git when it is no repository, else todo, which enablement settles."""
    if not os.path.isdir(path):
        return "", "missing"
    top = toplevel(path)
    return top, "todo" if top else "not-git"
def enablement(top, pid, local):
    """enabled when the clone enables pid at local scope (local is the
    plugins_in of its settings.local.json), committed when its committed
    settings do and it is tracked, else todo. One rule for an organisation
    plugin and a project plugin: they are enabled in a clone the same way."""
    name, m = pid.split("@", 1)
    if local.get(pid) is True:
        return "enabled"
    if traces.get(top) == "tracked" and m in committed_on(top, name):
        return "committed"
    return "todo"
# The strictest trace a clone is named under wins: one none makes it none.
traces = {}
for org, root, trace in clones:
    path = os.path.expanduser(root)
    top = toplevel(path) if org and os.path.isdir(path) else ""
    if top and trace != "tracked":
        traces[top] = "none"
    elif top:
        traces.setdefault(top, "tracked")
seen = set()
unsafe_seen = set()
for org, root, trace in clones:
    if not org:
        continue
    if not printable(root):
        # Once per root, not once per organisation an ancestor adds to it.
        if root not in unsafe_seen:
            unsafe_seen.add(root)
            print("|%s||unsafe|" % safe(os.path.expanduser(root)))
        continue
    if org in broken or org in undeclared:
        # Said once per organisation and clone, so the scripts can say why
        # nothing is enabled there rather than skipping it silently, or
        # asking for it to be enabled.
        why = "unresolved" if org in broken else "undeclared"
        if printable(org) and (why, org, root) not in seen:
            seen.add((why, org, root))
            print("org-%s|%s||%s|" % (org, os.path.expanduser(root), why))
        continue
    if plugin_of.get(org, NO_PLUGIN) is None and printable(org) and os.path.isdir(os.path.expanduser(root)) \
            and ("unshipped", org, root) not in seen:
        # The organisation of a pack that ships no plugin for it: said once
        # per clone, so doctor.sh can say why nothing is enabled there.
        seen.add(("unshipped", org, root))
        print("org-%s|%s||unshipped|" % (org, os.path.expanduser(root)))
    chosen = market_for(org)
    if not chosen and not facts["gone"]:
        continue
    name = "org-" + org
    pid = "%s@%s" % (name, chosen) if chosen else ""
    path = os.path.expanduser(root)
    top, state = clone_state(path)
    if not printable(top):
        print("|%s||unsafe|" % safe(path))
        continue
    key = (name, top or path)
    if key in seen:
        continue
    seen.add(key)
    old = []
    if state == "todo":
        enabled = plugins_in(os.path.join(top, ".claude", "settings.local.json"))
        on = sorted(k.split("@", 1)[1] for k, v in enabled.items()
                    if isinstance(k, str) and v is True and k.startswith(name + "@"))
        if not chosen:
            # Nothing provides it: only an id under a pack that is gone is
            # ours to take away.
            old = ["%s@%s" % (name, m) for m in on if m in facts["gone"]]
            if old:
                print("|%s|%s|stale|%s" % (path, top, " ".join(old)))
            continue
        held = [m for m in on if m in unsettled]
        if chosen not in on and held:
            pid = "%s@%s" % (name, held[0])
        # committed is trace: tracked letting the repository enable it for
        # everyone, which counts: nothing is enabled locally on top of it. The
        # file is tracked, so this script never edits it.
        state = enablement(top, pid, enabled)
        old =["%s@%s" % (name, m) for m in on
               if "%s@%s" % (name, m) != pid and m not in unsettled]
    if not chosen:
        continue
    print("%s|%s|%s|%s|%s" % (pid, path, top, state, " ".join(old)))
# The skill plugins of a project (spec, Skills per tier; ruling 18) are
# enabled the way an organisation plugin is: at local scope, at the main
# checkout of each clone of that project -- its roots and the clones pinned
# to it -- with the same states, committed counting only under trace:
# tracked. Which plugin, and from which marketplace, is the answer antler
# gives in projects[].skills: it names one only from an installed pack that
# ships the plugin AND declares the primary organisation of the project, for
# a project that pack or the person defines, and never from a project config
# inside a repository. This reads that answer and never works it out again.
# A marketplace no pack row names, or one Claude Code knows as somewhere
# else, enables nothing. An older antler emits no skills, so nothing is
# enabled, which fails closed.
skill_rows = {}
for p in doc.get("projects") or []:
    if isinstance(p, dict) and isinstance(p.get("name"), str) and isinstance(p.get("skills"), list):
        skill_rows[p["name"]] = [s for s in p["skills"] if isinstance(s, dict)
                                 and isinstance(s.get("plugin"), str) and s["plugin"].startswith("project-")
                                 and isinstance(s.get("marketplace"), str) and s["marketplace"]]
project_clones = [(p.get("name"), root) for p in doc.get("projects") or []
                  if isinstance(p, dict) and p.get("organisation") for root in p.get("roots") or []]
project_clones += [(m.get("project"), m.get("dir")) for m in doc.get("markers") or []
                   if isinstance(m, dict) and m.get("organisation") and m.get("project") and m.get("dir")]
# What each clone gets, for the leftover check below: by plugin name, which
# also holds a plugin skipped here for a conflicting marketplace or an
# unprintable name, and by plugin id, which holds only the ones this prints.
project_expected = {}
project_ids = {}
for proj, root in project_clones:
    if not isinstance(proj, str) or not isinstance(root, str) or not printable(root):
        # An unsafe root is already said once, by the loop above.
        continue
    for s in skill_rows.get(proj) or []:
        name, m = s["plugin"], s["marketplace"]
        path = os.path.expanduser(root)
        top, state = clone_state(path)
        if not printable(top):
            continue
        if top:
            project_expected.setdefault(top, set()).add(name)
        if facts["markets"].get(m, ("", "conflict"))[1] == "conflict" or not printable(name + m):
            continue
        pid = "%s@%s" % (name, m)
        if top:
            project_ids.setdefault(top, set()).add(pid)
        key = (name, top or path)
        if key in seen:
            continue
        seen.add(key)
        if state == "todo":
            state = enablement(top, pid, plugins_in(os.path.join(top, ".claude", "settings.local.json")))
        print("%s|%s|%s|%s|" % (pid, path, top, state))
# A clone that still enables org-<o> at local scope, from one of our
# marketplaces, after nothing it resolves to binds <o> -- its project dropped
# <o> from also, or its organisation stopped extending <o> (#167) -- or
# project-<p> after no project it is a clone of names that plugin in its
# skills any more, or from another of our marketplaces than the one antler
# names for it. Said, never removed: a person may have enabled it by hand,
# and removing a plugin is not a decision a script gets to make. Every
# organisation a clone resolves to, a broken or undeclared one included,
# counts as bound here, and every skill antler names for the clone counts as
# named, so a plugin the lines above already report is not reported twice.
# Ours is what the user-scope check counts: a conflicting name is another
# marketplace, whose plugins are not ours to call out of place. A project
# plugin under a pack that is broken or interrupted is not called out either:
# antler names no skill from such a pack until it is back, and taking that
# silence for a project that stopped naming the plugin would ask for it to be
# uninstalled.
# A project plugin under a marketplace Claude Code does not have at all is
# called out too, and on every run: that is what a removed pack leaves once
# its marketplace is taken out, and a plugin that is said and never removed is
# said until the person removes it.
expected = {}
for org, root, trace in clones:
    path = os.path.expanduser(root)
    if not org or not printable(root) or not os.path.isdir(path):
        continue
    top = toplevel(path)
    if top and printable(top):
        expected.setdefault(top, (path, set()))[1].add("org-" + org)
# The clones of a project set aside -- the project of a pack naming as its
# primary an organisation that pack does not declare (setAside) -- are
# checked too, binding nothing: an install from before that rule enabled the
# plugin of that organisation there, and nothing else names the clone any
# more. Each id such an install enabled -- the plugin antler names for that
# organisation and for each of its ancestors -- is said as setaside, which
# --uninstall removes; anything else of ours there is a leftover like any
# other.
aside = {}
for s in doc.get("setAside") or []:
    if not isinstance(s, dict) or not isinstance(s.get("organisation"), str) or not isinstance(s.get("roots"), list):
        continue
    org = s["organisation"]
    ids = set()
    for o in [org] + (lineage.get(org) or []):
        m = market_for(o)
        if m:
            ids.add("org-%s@%s" % (o, m))
    for root in s["roots"]:
        if not isinstance(root, str) or not printable(root):
            continue
        path = os.path.expanduser(root)
        if not os.path.isdir(path):
            continue
        top = toplevel(path)
        if top and printable(top):
            expected.setdefault(top, (path, set()))
            aside.setdefault(top, set()).update(ids)
ours = {market} | facts["registered"] | {
    n for n, (d, v) in facts["markets"].items() if v != "conflict"}
for top in sorted(expected):
    path, names = expected[top]
    for k, v in sorted(plugins_in(os.path.join(top, ".claude", "settings.local.json")).items()):
        if not isinstance(k, str) or v is not True or "@" not in k or not printable(k):
            continue
        name, m = k.split("@", 1)
        if name.startswith("org-") and m in ours and name not in names:
            print("%s|%s|%s|%s|" % (k, path, top, "setaside" if k in aside.get(top, ()) else "leftover"))
        elif name.startswith("org-") and m in ours and plugin_of.get(name[4:], NO_PLUGIN) is None \
                and m not in unsettled and m not in facts["gone"]:
            # The organisation of a pack that gets no plugin, still enabled
            # from somewhere: this checkout, by an install from before
            # organisations[].plugin, or its pack before it stopped shipping one.
            print("%s|%s|%s|leftover|" % (k, path, top))
        elif name.startswith("project-") and (m in ours or (facts["known"] is not None and m not in facts["known"])) \
                and m not in unsettled:
            # By name, a plugin no project of the clone names; by id, the
            # same plugin still enabled from another of our marketplaces
            # beside the one antler names now, whose skills load twice.
            ids = project_ids.get(top, set())
            if name not in project_expected.get(top, set()) or (
                    k not in ids and any(i.split("@", 1)[0] == name for i in ids)):
                print("%s|%s|%s|leftover|" % (k, path, top))
' "$SRC" "$PLUGIN_NAME" "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" 2>/dev/null)
  # An organisation of one pack extending another pack's makes install.sh
  # enable the second pack's organisation plugin in the first one's clones
  # (task 9b). That is legal -- a team pack extending a company pack gets the
  # company's skills -- and pack add and pack update named it at their gate,
  # where the person approved it; nothing records that yes, so it is said
  # here as information, never as a warning. Which pack declares what is
  # antler's answer, `organisations[].crossPack`; this only pairs each clone
  # with its organisations the way the lines above do: a project's roots
  # with its organisation and its alsoEnabled, a pin with its own. A clone
  # absent from this machine is not said, as above.
  # An ancestor no pack declares (source profiles or profile-path, pack "")
  # has its plugin from this checkout, where install.sh falls back to: said
  # only when this checkout ships it, under the checkout's marketplace.
  while IFS='|' read -r pid root through extends tpack ppack; do
    [ -n "$pid" ] || continue
    case "$ppack" in
      :profiles)     from="this checkout (its organisation is declared in your profiles)" ;;
      :profile-path) from="this checkout (its organisation is declared on \$ANTLER_PROFILE_PATH)" ;;
      *)             from="pack $ppack" ;;
    esac
    info "$pid in $root comes from $from: organisation $through (pack $tpack) extends $extends  (pack add and pack update name this at their gate)"
  done < <("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c '
import json, os, sys
src = sys.argv[1]
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
def name(v):
    return v if isinstance(v, str) and v else None
cross = {}
for o in doc.get("organisations") or []:
    if isinstance(o, dict) and name(o.get("name")) and isinstance(o.get("crossPack"), list):
        cross[o["name"]] = [x for x in o["crossPack"] if isinstance(x, dict)]
clones = []
for p in doc.get("projects") or []:
    if not isinstance(p, dict):
        continue
    orgs = [name(p.get("organisation"))] + [name(o) for o in (p.get("alsoEnabled") if isinstance(p.get("alsoEnabled"), list) else [])]
    clones += [(o, r) for r in (p.get("roots") if isinstance(p.get("roots"), list) else []) for o in orgs if o and name(r)]
for m in doc.get("markers") or []:
    if isinstance(m, dict) and name(m.get("organisation")) and name(m.get("dir")):
        clones.append((m["organisation"], m["dir"]))
def printable(s):
    return not any(c == "|" or ord(c) < 0x20 or 0x7f <= ord(c) < 0xa0 for c in s)
seen = set()
for org, root in clones:
    path = os.path.expanduser(root)
    if not os.path.isdir(path):
        continue
    for x in cross.get(org) or []:
        fields = [name(x.get(k)) for k in ("plugin", "through", "extends", "throughPack")]
        if name(x.get("pack")):
            market, where = x["pack"], x["pack"]
        elif x.get("source") in ("profiles", "profile-path") and fields[0] and os.path.isdir(os.path.join(src, "plugins", fields[0])):
            market, where = sys.argv[2], ":" + x["source"]
        else:
            continue
        if None in fields or not all(printable(f) for f in fields + [path, market]):
            continue
        pid = "%s@%s" % (fields[0], market)
        if (pid, path) not in seen:
            seen.add((pid, path))
            print("|".join([pid, path] + fields[1:] + [where]))
' "$SRC" "$PLUGIN_NAME" 2>/dev/null)
else
  printf '  %sskip%s  the profile'"'"'s roots and pinned clones -- bin/antler is not built\n' "$DIM" "$Z"
fi

# ---------------------------------------------------------------------- trace ---
# A trace: none organisation's repositories carry no trace of this toolchain:
# the marker is excluded through git's own exclude file, a project config in
# the repository is refused, and the organisation plugin is enabled at local
# scope only. Committed, any of those names antler -- or, for a plugin entry in
# .claude/settings.json, the organisation itself -- on a shared server, which
# is the leak the trace rule exists for, so each one FAILS. Under trace:
# tracked each is allowed, and a committed plugin entry counts as enabled (the
# Organisation skills section above).
#
# The clones are the ones that section checks: the projects' roots plus the
# pinned clones, from `antler context --list --json`, each at its main
# checkout's toplevel, with its trace from `projects[].trace` and
# `markers[].trace` -- a missing one reads as none, so an older antler fails
# safe, and a clone named under two traces is the stricter. A pin that no
# longer resolves has no trace to judge by and is not checked. Committed means
# in git's index -- .claude/settings.local.json included, which Claude Code
# excludes but a `git add -f` does not -- asked case-insensitively, since a case-insensitive file
# system reads .ANTLER.json as the marker; every git query drops the
# environment variables that would point it at another repository or change
# what a pathspec means. Every field the python prints is a path git or a
# profile supplied, so a | or a control character in one is replaced before
# it reaches a line.
head_ "Trace"
if [ -x "$SRC/bin/antler" ]; then
  trace_leaks=0
  while IFS='|' read -r kind top what file; do
    case "$kind" in
      file)
        bad "$what is committed in $top, whose project is trace: none -- it names this toolchain on a shared server"
        hint "git rm --cached $what && commit; antler context --init re-excludes the marker"
        trace_leaks=1
        ;;
      plugin)
        bad "$top/$file is committed and enables $what, whose project is trace: none"
        hint "remove it there and enable it at local scope: ./install.sh"
        trace_leaks=1
        ;;
    esac
  done < <("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c "$PACK_FACTS_PY"'
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
facts = pack_facts(doc, load_known(sys.argv[2]), packs_root(sys.argv[3]))
# Our marketplaces, as the user-scope check above counts them.
ours = {sys.argv[1]} | facts["registered"] | {
    n for n, (d, v) in facts["markets"].items() if v != "conflict"}
packs_ours = ours - {sys.argv[1]}
# The same scrub and fsmonitor rule as org_roots above and pkg/config/git.go.
env = {k: v for k, v in os.environ.items()
       if k not in ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
                    "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
                    "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES",
                    "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_CONFIG",
                    "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_TERMINAL_PROMPT",
                    "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS",
                    "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS")
       and not k.startswith(("GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"))}
env["GIT_TERMINAL_PROMPT"] = "0"
def git(path, *args):
    r = subprocess.run(["git", "-c", "core.fsmonitor=false", "-C", path] + list(args),
                       capture_output=True, env=env)
    return r.stdout if r.returncode == 0 else b""
def rev_parse(path, *args):
    return git(path, "rev-parse", *args).decode("utf-8", "replace").strip()
def toplevel(path):
    common = rev_parse(path, "--path-format=absolute", "--git-common-dir").rstrip("/")
    if os.path.basename(common) == ".git":
        return os.path.dirname(common)
    return rev_parse(path, "--show-toplevel")
def tracked(top, *specs):
    out = git(top, "ls-files", "-z", "--", *(":(icase)" + s for s in specs))
    return sorted({p.decode("utf-8", "replace") for p in out.split(b"\0") if p})
def safe(s):
    return "".join("�" if c == "|" or ord(c) < 0x20 or 0x7f <= ord(c) < 0xa0 else c
                   for c in s)
clones = [(p.get("organisation") or "", root, p.get("trace") or "none")
          for p in doc.get("projects") or [] for root in p.get("roots") or []]
clones += [(m.get("organisation") or "", m.get("dir") or "", m.get("trace") or "none")
           for m in doc.get("markers") or [] if m.get("organisation") and m.get("dir")]
traces = {}
for org, root, trace in clones:
    path = os.path.expanduser(root)
    if not org or not os.path.isdir(path):
        continue
    top = toplevel(path)
    if top and trace != "tracked":
        traces[top] = "none"
    elif top:
        traces.setdefault(top, "tracked")
for top in sorted(t for t, v in traces.items() if v == "none"):
    for f in tracked(top, ".antler.json", ".antler"):
        print("file|%s|%s" % (safe(top), safe(f)))
    # settings.local.json is the file local scope writes, and Claude Code
    # excludes it -- but committed anyway it is the same leak.
    for f in tracked(top, ".claude/settings.json", ".claude/settings.local.json"):
        try:
            enabled = json.loads(git(top, "show", ":" + f)).get("enabledPlugins") or {}
        except Exception:
            continue
        if not isinstance(enabled, dict):
            continue
        for k, v in sorted(enabled.items()):
            if v is not True or "@" not in k:
                continue
            m = k.split("@", 1)[1]
            if (k.startswith("org-") and m in ours) or (k.startswith("project-") and m in packs_ours):
                print("plugin|%s|%s|%s" % (safe(top), safe(k), safe(f)))
' "$PLUGIN_NAME" "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" 2>/dev/null)
  [ "$trace_leaks" = 0 ] && ok "no clone of a trace: none project carries antler configuration"
else
  printf '  %sskip%s  each clone'"'"'s trace -- bin/antler is not built\n' "$DIM" "$Z"
fi

# ---------------------------------------------------------------------- hooks ---
# A hook that is installed but not wired into the harness's settings does
# nothing, and looks installed. Both halves are reported because only the pair
# is gating anything.
#
# The approval log is the exception while it is off, which it is unless the
# person switched it on (antler config set approvalLog true): off, its hook
# reads nothing and records nothing wherever it is wired, so "not wired" would
# be a warning with nothing behind it. A user's run says nothing about it
# then, and --dev says it is off and how to switch it on. Whether it is on is
# the hook's own answer -- its enabled(), loaded from the checkout's copy, so
# the config file it reads is named in one place -- and an answer that cannot
# be had is not "off": the hook is then reported like any other.
approval_log="$(python3 -B -c '
import importlib.machinery, importlib.util, sys
loader = importlib.machinery.SourceFileLoader("antler_approval_log", sys.argv[1])
mod = importlib.util.module_from_spec(importlib.util.spec_from_loader(loader.name, loader))
loader.exec_module(mod)
print("on" if mod.enabled() else "off")
' "$SRC/hooks/antler-approval-log" 2>/dev/null)"
[ -n "$approval_log" ] || approval_log=unknown
# Whether settings.json runs the write guard, for the check after the loop:
# notfound, wired, unparseable, or unknown when the installed name is not
# this checkout's front.
guard_wired=notfound
head_ "Agent hooks"
for hook in "$SRC"/hooks/*; do
  [ -f "$hook" ] || continue
  name="$(basename "$hook")"
  dest="$HOOKS_DIR/$name"
  # hooks/<name>.py beside hooks/<name> is that hook's implementation, run by
  # it and never wired itself (CLAUDE.md, "Adding a tool"). Reporting it here
  # would only ever say "not wired", about a file nothing should wire.
  case "$name" in
    *.py) [ -f "$SRC/hooks/${name%.py}" ] && continue ;;
  esac
  if [ "$name" = antler-approval-log ] && [ "$approval_log" = off ]; then
    if [ "$DEV" = 1 ]; then
      info "$name: the approval log is off, so there is nothing to wire until it is on"
      hint "antler config set approvalLog true   (records every Bash prompt you approve; docs/antler.md, \"The approval log\")"
    fi
    continue
  fi

  if [ ! -e "$dest" ]; then
    case "$plugin_armed" in
      yes)
        ok "$name  (not installed via install.sh; armed by the plugin instead)"
        ;;
      unknown)
        warn "$name not installed in $HOOKS_DIR, and whether the plugin arms it could not be confirmed"
        hint "./install.sh, or confirm the plugin the other way: claude plugin list"
        ;;
      *)
        warn "$name not installed in $HOOKS_DIR"
        hint "./install.sh"
        ;;
    esac
    continue
  fi

  # Follow the symlink and confirm it points back into this checkout, the same
  # check the Tools section above runs for bin/* -- a stale link from an older
  # location, or a foreign file dropped at the same name, is reported instead
  # of silently used.
  target="$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$dest" 2>/dev/null)"
  expected="$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$hook" 2>/dev/null)"

  if [ "$target" != "$expected" ]; then
    warn "$name resolves to $target, not this checkout"
    hint "expected $expected -- run ./install.sh to repoint it"
    [ "$name" = antler-write-guard ] && guard_wired=unknown
  else
    # A grep for the name alone matched a file whose name merely CONTAINS it
    # (the old hand-written antler-write-guard.sh, say) and called that "wired" --
    # the false positive on the one check that says the write gate is armed.
    # So: parse the JSON for real, walk it generically (any event, any
    # matcher -- a hook wired under a different event still counts) and
    # compare each command's own basename, with $HOME/${HOME}/~ expanded the
    # way these entries are actually written, against this hook's name exactly.
    wired=notfound
    if [ -f "$SETTINGS" ]; then
      wired="$(python3 -c '
import json, os, sys

path, name = sys.argv[1], sys.argv[2]

try:
    with open(path) as f:
        doc = json.load(f)
except Exception:
    print("unparseable")
    sys.exit(0)

def commands(node):
    if isinstance(node, dict):
        cmd = node.get("command")
        if isinstance(cmd, str):
            yield cmd
        for v in node.values():
            yield from commands(v)
    elif isinstance(node, list):
        for v in node:
            yield from commands(v)

home = os.environ.get("HOME", "")
for cmd in commands(doc):
    expanded = cmd
    if expanded.startswith("${HOME}"):
        expanded = home + expanded[len("${HOME}"):]
    elif expanded.startswith("$HOME"):
        expanded = home + expanded[len("$HOME"):]
    elif expanded.startswith("~"):
        expanded = os.path.expanduser(expanded)
    if os.path.basename(expanded) == name:
        print("wired")
        sys.exit(0)
print("notfound")
' "$SETTINGS" "$name" 2>/dev/null)"
      [ -n "$wired" ] || wired=unparseable
    fi
    [ "$name" = antler-write-guard ] && guard_wired="$wired"

    # Run twice, the guard asks twice and the log records each approval twice.
    case "$name" in
      antler-approval-log) twice="every approval is recorded twice" ;;
      *) twice="two prompts per write" ;;
    esac
    case "$wired" in
      wired)
        case "$plugin_armed" in
          yes)
            warn "$name is wired into $SETTINGS AND armed by the plugin -- $twice"
            hint "remove its entries ($(hook_events "$name")) from $SETTINGS; the plugin arms it"
            ;;
          unknown)
            warn "$name is wired into $SETTINGS; the plugin's enablement could not be confirmed"
            hint "if the plugin also turns out to be enabled, remove its entries ($(hook_events "$name")) -- $twice"
            ;;
          *)
            ok "$name"
            ;;
        esac ;;
      unparseable)
        warn "$name is installed but $SETTINGS could not be read as JSON -- its wiring cannot be confirmed"
        hook_wiring "$name"
        ;;
      *)
        case "$plugin_armed" in
          yes)
            ok "$name  (armed by the plugin, not by $SETTINGS)"
            ;;
          unknown)
            warn "$name is installed; whether the plugin arms it could not be confirmed from $SETTINGS"
            hint "not a failure: the harness's own bookkeeping has no stable format to rely on"
            hint "confirm the other way: claude plugin list"
            ;;
          *)
            warn "$name is installed but not wired into $SETTINGS"
            if [ "$plugin_state" = installed ]; then
              hint "the plugin is installed but disabled, so it arms nothing either:"
              hint "  claude plugin enable $PLUGIN_NAME"
            else
              hint "install the plugin, which arms it for you:"
              hint "  claude plugin marketplace add $SRC && claude plugin install $PLUGIN_NAME"
            fi
            hook_wiring "$name"
            # Switched on and recording nothing: wiring it is one way out,
            # switching it back off the other.
            [ "$name" = antler-approval-log ] && hint "or switch the log off again: antler config unset approvalLog"
            ;;
        esac
        ;;
    esac
  fi
done

# The guard is only as good as the binary it asks. Its front
# (hooks/antler-write-guard) asks, in order, $ANTLER_WRITE_GUARD_BIN, the
# antler on PATH, then the plugin's bin/antler, and takes the first that
# answers `antler __guard` with its protocol line; when none does, it BLOCKS every agent call that mentions
# antler -- reads included -- until one does. A build from before __guard
# cannot answer, so a checkout pulled and not rebuilt, or a plugin cache not
# updated, turns the agent's every antler call into a refusal. So each of
# those is asked here, the way the front asks it. The plugin's root is what
# Claude Code would hand the hook as $CLAUDE_PLUGIN_ROOT: that variable when it
# is set, else each installPath its bookkeeping lists for the plugin.
#
# None answering is a blocking warning while the guard is armed (wired into
# $SETTINGS, or by the plugin) and a plain one while nothing arms it yet. One
# that cannot answer ahead of one that can costs nothing -- the front moves
# on -- but it is the build a person runs by hand, so it is said.
case "$plugin_armed:$guard_wired" in
  yes:*|*:wired) guard_armed=yes ;;
  unknown:*|*:unparseable|*:unknown) guard_armed=unknown ;;
  *) guard_armed=no ;;
esac
guard_override="${ANTLER_WRITE_GUARD_BIN-}" guard_override_var=ANTLER_WRITE_GUARD_BIN
plugin_bins=""
while IFS= read -r root; do
  [ -n "$root" ] && [ -f "$root/bin/antler" ] && [ -x "$root/bin/antler" ] &&
    plugin_bins="$plugin_bins$root/bin/antler
"
done <<EOF
$plugin_roots
EOF
guard_candidates="$guard_override
$(command -v antler 2>/dev/null)
$plugin_bins"
# answers_guard BINARY: the front's own test -- exit 0, and the protocol line
# first -- on a line that names no program, which the guard passes in silence.
# Within GUARD_WAIT_TENTHS tenths of a second: a binary that hangs is no
# answer, and must not hang doctor with it (the hook it stands for is killed
# by Claude Code's own timeout). No GNU timeout here: macOS has none, so the
# binary runs in the background and is killed when the wait is up.
GUARD_WAIT_TENTHS=50
answers_guard() {
  local out tmp pid i=0 code
  tmp="$(mktemp "${TMPDIR:-/tmp}/antler-doctor-guard.XXXXXX")" || return 1
  printf '%s' '{"tool_name": "Bash", "tool_input": {"command": "true"}}' |
    "$1" __guard --front >"$tmp" 2>/dev/null &
  pid=$!
  while kill -0 "$pid" 2>/dev/null && [ "$i" -lt "$GUARD_WAIT_TENTHS" ]; do
    sleep 0.1
    i=$((i + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    kill -9 "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
    rm -f "$tmp"
    return 1
  fi
  wait "$pid"
  code=$?
  out="$(cat "$tmp")"
  rm -f "$tmp"
  [ "$code" = 0 ] && [ "${out%%$'\n'*}" = "antler __guard 1" ]
}
guard_answer=""
guard_tried=()
while IFS= read -r bin; do
  [ -n "$bin" ] || continue
  case " ${guard_tried[*]-} " in *" $bin "*) continue ;; esac
  guard_tried+=("$bin")
  if answers_guard "$bin"; then
    guard_answer="$bin"
    break
  fi
done <<EOF
$guard_candidates
EOF
# rebuild_hint BINARY: how to make that one answer. The plugin's copy is
# taken from the checkout's bin/ when the plugin is installed or updated.
rebuild_hint() {
  if [ -n "$guard_override" ] && [ "$1" = "$guard_override" ]; then
    hint "$1: named by \$$guard_override_var -- point it at a build that answers, or unset it"
    return
  fi
  case "
$plugin_bins" in
    *"
$1
"*) hint "$1: the plugin's copy -- rebuild: ./dev/build-go.sh, then claude plugin update $PLUGIN_NAME"; return ;;
  esac
  if [ "$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$1" 2>/dev/null)" = \
       "$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$SRC/bin/antler" 2>/dev/null)" ]; then
    hint "$1: this checkout's build -- rebuild: ./dev/build-go.sh"
  else
    hint "$1: not this checkout's build -- rebuild: ./dev/build-go.sh, then ./install.sh to put that one on PATH; or, from Homebrew or a release archive, upgrade it (brew upgrade antler)"
  fi
}
# One on PATH that cannot answer, ahead of one that can, is more than a stale
# build while the guard is armed (phase 5 review M5): agents' `antler` lines
# run the PATH one, and the one that answers judges them with its own write
# set and parser -- a decision about a binary other than the one that runs.
# Blocking then, as "none answers" is; a plain warning while nothing arms it.
guard_on_path="$(command -v antler 2>/dev/null)" || guard_on_path=""
if [ -n "$guard_answer" ]; then
  for bin in "${guard_tried[@]}"; do
    [ "$bin" = "$guard_answer" ] && break
    if [ "$bin" = "$guard_on_path" ] && [ "$guard_armed" != no ]; then
      block "$bin, the antler on PATH, cannot answer \`antler __guard\`, so the guard judges agents' antler lines with $guard_answer while they run $bin"
    else
      warn "$bin cannot answer \`antler __guard\` (a build from before it?); the write guard passes over it"
    fi
    rebuild_hint "$bin"
  done
  ok "the write guard's antler answers \`antler __guard\`  ($guard_answer)"
else
  if [ "${#guard_tried[@]}" -eq 0 ]; then
    why="no antler is in \$ANTLER_WRITE_GUARD_BIN, on PATH or in the plugin to answer \`antler __guard\`"
  else
    why="no antler the write guard asks answers \`antler __guard\`"
  fi
  if [ "$guard_armed" = no ]; then
    warn "$why; once the guard is armed, it blocks every agent call that mentions antler"
  else
    block "$why, so the guard blocks every agent call that mentions antler"
  fi
  if [ "${#guard_tried[@]}" -eq 0 ]; then
    hint "rebuild: ./dev/build-go.sh, then ./install.sh"
  fi
  for bin in ${guard_tried[@]+"${guard_tried[@]}"}; do
    rebuild_hint "$bin"
  done
fi

# Kept in ANTLER_PATH_ANSWERS_WRITE_COMMANDS: the Config section below asks
# whether PATH's `antler` speaks Go -- whether a v2 seen.json is safe for
# whatever is actually on PATH to read. The write guard's own question is
# __guard, asked above.
ANTLER_PATH_ANSWERS_WRITE_COMMANDS=0
if command -v antler >/dev/null 2>&1 && "$(command -v antler)" __write-commands >/dev/null 2>&1; then
  ANTLER_PATH_ANSWERS_WRITE_COMMANDS=1
fi

# ---------------------------------------------------------------- completions ---
# These are generated files under version control, so the failure mode is drift:
# someone adds a command and the committed completion still describes the old CLI.
head_ "Shell completions"

# antler's completions are regenerated and diffed, not date-compared. The old
# check compared them against the Python implementation's mtime -- which will never change
# again, so it was green for good while `antler context`, `antler tui` and --for sat
# uncompletable in all three shells. A check that cannot notice the thing it
# exists to notice is worse than none.
#
# This costs three subprocess calls and needs no shtab: cobra writes the script.
#
# Under --dev only: it compares two files of this checkout, and its fix is a
# commit. A user's completions are whatever install.sh copied, which the zsh
# check below covers.
if [ "$DEV" = 0 ]; then
  :
elif [ -x "$SRC/bin/antler" ]; then
  for shell in bash zsh fish; do
    comp="$SRC/completions/antler.$shell"
    if [ ! -f "$comp" ]; then
      warn "antler.$shell not generated"
      hint "uvx --with shtab python3 dev/gen-completions.py"
    elif ! "$SRC/bin/antler" completion "$shell" 2>/dev/null | diff -q - "$comp" >/dev/null 2>&1; then
      warn "antler.$shell differs from what the binary generates"
      hint "python3 dev/gen-completions.py   (then commit)"
    else
      ok "antler.$shell"
    fi
  done
else
  printf '  %sskip%s  antler.{bash,zsh,fish} -- bin/antler is not built\n' "$DIM" "$Z"
fi

# Installed is not the same as loaded. zsh only reads completions from a
# directory on its fpath, and install.sh says so once, in a NOTE that scrolls
# past. A completion file nobody's shell can see is indistinguishable from no
# completion at all, so it is reported here every run instead -- but only when
# the zsh completion is installed: somebody who ran `install.sh --shells fish`
# has no zsh completion for fpath to miss.
if { [ -e "$ZSH_COMP_DIR/_antler" ] || [ -L "$ZSH_COMP_DIR/_antler" ]; } && command -v zsh >/dev/null 2>&1; then
  if zsh -i -c 'print -l $fpath' 2>/dev/null | grep -qxF "$ZSH_COMP_DIR"; then
    ok "zsh reads $ZSH_COMP_DIR"
  else
    warn "zsh completions installed, but $ZSH_COMP_DIR is not on your fpath -- they never load"
    hint "add above the compinit line in ~/.zshrc:  fpath=($ZSH_COMP_DIR \$fpath)"
  fi
fi

# -------------------------------------------------------------------- configs ---
head_ "Config"
for example in "$SRC"/config/*/config.example.json; do
  tool="$(basename "$(dirname "$example")")"
  dest="$CONFIG_HOME/$tool/config.json"
  if [ ! -f "$dest" ]; then
    warn "$dest missing (the tool falls back to its built-in defaults)"
    hint "./install.sh"
  elif ! python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$dest" 2>/dev/null; then
    bad "$dest is not valid JSON"
  else
    ok "$dest"
  fi
done

# The people roster (#79): logins that must never reach this repository,
# kept outside it because a roster in a shipped file would be the leak it
# guards against. TestNoPersonsLoginReachesTheRepository reads it and SKIPS
# when it is absent, which a green suite does not show -- so this says which.
# The same path the test resolves: $ANTLER_PEOPLE, else beside the user config.
# It guards antler's own repository, so it is a --dev check.
PEOPLE_PATH="${ANTLER_PEOPLE:-$CONFIG_HOME/antler/people.local}"
if [ "$DEV" = 0 ]; then
  :
elif [ -f "$PEOPLE_PATH" ]; then
  people_count="$(grep -cvE '^[[:space:]]*(#|$)' "$PEOPLE_PATH" 2>/dev/null || true)"
  ok "people roster: ${people_count:-0} login(s) kept out of the repository ($PEOPLE_PATH)"
else
  warn "no people roster at $PEOPLE_PATH, so the check that keeps colleagues' logins out of the repository skips"
  hint "one login per line (# comments allowed); both shapes, initial.surname and firstname.lastname"
fi

# seen.json migrates itself to v2 (<source>:<local> refs) the first time
# anything loads it under a Go build, and backs up the v1 bytes it replaces
# to seen.json.v1.bak once, because the Python build some of this team's
# machines still run off PATH during the cutover can only read v1 -- see
# CLAUDE.md's "seen-mark isatty gate" and internal/state's Migrate. So a v2
# file paired with a PATH `antler` that cannot answer __write-commands (task
# B1's ANTLER_PATH_ANSWERS_WRITE_COMMANDS, above) is a real hazard: that binary
# is the pre-cutover build, and it will not recognise a single mark, a watch
# entry or a ping in this file -- everything will look new to it.
ANTLER_STATE_PATH="${ANTLER_STATE:-$STATE_HOME/antler/seen.json}"
if [ -f "$ANTLER_STATE_PATH" ]; then
  state_version="$(python3 -c '
import json, sys
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
print(doc.get("version", 1))
' "$ANTLER_STATE_PATH" 2>/dev/null)"
  if [ "$state_version" = "2" ] && [ "$ANTLER_PATH_ANSWERS_WRITE_COMMANDS" != "1" ]; then
    warn "seen.json is v2 but antler on PATH is not the Go binary; Python will not read the watch list. Backup: seen.json.v1.bak"
    hint "$ANTLER_STATE_PATH.v1.bak"
  fi
fi

# Profiles (#258). Nothing is compiled into the binary any more: an
# organisation exists on this machine only if its profile is installed. None at
# all is a failure -- every command that reaches a source refuses. The
# checkout's profiles/ are installed copy-if-absent, so a copy can go stale
# against a newer checkout; this is where a person learns it.
head_ "antler: profiles"
if [ -x "$SRC/bin/antler" ]; then
  installed_profiles="$("$SRC/bin/antler" profile list --json 2>/dev/null || true)"
  profile_count="$(printf '%s' "$installed_profiles" | python3 -c 'import json,sys
try: print(len(json.load(sys.stdin)))
except Exception: print(0)' 2>/dev/null || echo 0)"
  if [ "$profile_count" = 0 ]; then
    bad "no organisation profile is installed, so antler knows no source"
    hint "antler setup                       # connect your servers, a question at a time"
    hint "antler profile import <file>       # or install one you were given, or one of examples/profiles/"
  else
    ok "$profile_count profile(s) installed  (antler profile list)"
  fi
  # The checkout's own profiles/ against the installed copies: what this
  # team ships to itself, so a --dev check. A user's profiles are the ones
  # they set up or imported.
  profile_dir="$CONFIG_HOME/antler/profiles"
  shipped_profiles=()
  [ "$DEV" = 1 ] && shipped_profiles=("$SRC"/profiles/*.json)
  for shipped in ${shipped_profiles[@]+"${shipped_profiles[@]}"}; do
    [ -f "$shipped" ] || continue
    pname="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["name"])' "$shipped" 2>/dev/null || basename "$shipped" .json)"
    installed="$profile_dir/$pname.json"
    if [ ! -f "$installed" ]; then
      warn "profile $pname is in this checkout but not installed"
      hint "./install.sh"
    elif ! cmp -s "$shipped" "$installed"; then
      warn "installed profile $pname differs from this checkout's"
      hint "./install.sh --force    # replaces it with profiles/$(basename "$shipped")"
    fi
  done
  # What antler itself warns about when it reads the profiles -- a key this
  # build ignores, a name defined twice -- from `antler context --list --json`'s
  # warnings, so the wording is the binary's own. A warning, never a failure:
  # an ignored key changes nothing antler does, and that is what it says.
  profile_warnings="$("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
for w in doc.get("warnings") or []:
    if isinstance(w, str) and w:
        print(w.replace("\n", " "))
' 2>/dev/null || true)"
  unknown_key=0
  while IFS= read -r w; do
    [ -n "$w" ] || continue
    warn "$w"
    case "$w" in *"is not a profile key"*) unknown_key=1 ;; esac
  done <<EOF
$profile_warnings
EOF
  # The strict "3.0" spelling is unreadable to an antler built before it --
  # that one decodes schema as a number and stops every command, the write
  # guard's __write-commands included, so the guard fails closed. Hence the
  # second line: re-import only after every checkout on PATH is rebuilt.
  if [ "$unknown_key" = 1 ]; then
    hint "antler profile import --force <file>   (a shipped profile: re-import it from this checkout's profiles/)"
    hint "  only once every checkout whose bin/antler is on PATH is rebuilt from this release: an older antler cannot read a \"3.0\" profile and stops on every command, the write guard included"
  fi
else
  warn "bin/antler is not built, so the installed profiles cannot be read"
fi

# Resolution, which a second shipped organisation can break for somebody who
# configured nothing.
#
# The binary ships more than one organisation now, so "the only one there is"
# stopped being an answer: an existing user whose config predates that gets an
# ambiguity refusal from the next command they run. Saying so here, once, beats
# discovering it in the middle of something.
# With no profile at all the FAIL above already names the way out; choosing
# between organisations is the next question only once there are some.
if [ -x "$SRC/bin/antler" ] && [ "${profile_count:-0}" != 0 ]; then
  if resolution="$("$SRC/bin/antler" context 2>&1)"; then
    ok "resolves to $(printf '%s' "$resolution" | awk '/organisation/ {print $2; exit}')"
  else
    block "antler cannot tell which organisation you mean"
    hint "antler setup default <name>   # writes \"defaultOrganisation\" to $CONFIG_HOME/antler/config.json"
    hint "antler context --list         # what was discovered, and from where"
  fi
fi

# ---------------------------------------------------------------------- packs ---
# Each installed pack (`antler pack list --json`): its version and origin, how
# far behind its tracked ref the last fetch saw it, and whether Claude Code
# knows the marketplace its plugins are offered from.
#
# antler never fetches from a read (ruling 7), so this is where "behind" gets
# its news: a git pack whose FETCH_HEAD is missing or over a day old is
# fetched here -- never under --offline -- with git's own credentials but
# unattended, mirroring internal/pack/git.go: no terminal prompt, ssh in
# BatchMode unless the person set GIT_SSH_COMMAND, GIT_SSH or core.sshCommand
# (setting ours would replace theirs), no remote helper, no fsmonitor daemon,
# no submodules, and 30 seconds at most. A failed fetch only warns: the count
# below is then the last fetch's. It is remembered for a day too, in a stamp
# of this script's own under antler's cache directory (re-fetchable, so the
# cache's to hold), so an unreachable host costs 30 seconds per git pack once
# a day rather than on every run; the stamp says why, and the warning repeats
# it until the stamp is a day old or removed.
head_ "Packs"
if [ -x "$SRC/bin/antler" ]; then
  if [ "$OFFLINE" = 0 ]; then
    while IFS='|' read -r pname line stamp; do
      [ -n "$pname" ] || continue
      warn "could not fetch pack $pname: $line"
      hint "its behind count is from the last fetch that worked; retried in a day, or now after:  rm $stamp"
    done < <("$SRC/bin/antler" pack list --json 2>/dev/null | python3 -c '
import json, os, re, subprocess, sys, time
try:
    rows = json.load(sys.stdin)
except Exception:
    sys.exit(0)
# git'"'"'s complaint can name the remote, and a .git/config edited by hand or
# written before antler refused a password in a pack URL can carry one: cut
# a URL'"'"'s userinfo (up to the last @ before its path) as DisplayURL does.
def redact(s):
    return re.sub(r"://[^/\s'"'"'\"]*@", "://", s)
def git(d, *args, **kw):
    return subprocess.run(["git", "-c", "core.fsmonitor=false", "-C", d] + list(args),
                          capture_output=True, text=True, **kw)
# cache.Dir: $ANTLER_CACHE, else $XDG_CACHE_HOME, else ~/.cache -- then
# antler/.
base = os.environ.get("ANTLER_CACHE", "")
base = os.path.expanduser(base) if base else (os.environ.get("XDG_CACHE_HOME") or os.path.expanduser("~/.cache"))
stamps = os.path.join(base, "antler", "doctor-fetch")
for r in rows if isinstance(rows, list) else []:
    if not isinstance(r, dict) or r.get("source") != "git" or not r.get("dir") or not r.get("name"):
        continue
    d = r["dir"]
    stamp = os.path.join(stamps, os.path.basename(r["name"]))
    try:
        if time.time() - os.stat(stamp).st_mtime < 86400:
            with open(stamp) as f:
                print("%s|%s|%s" % (r["name"], redact(f.read().strip()) or "the last fetch failed", stamp))
            continue
    except OSError:
        pass
    head = git(d, "rev-parse", "--git-path", "FETCH_HEAD").stdout.strip()
    if not head:
        continue
    head = os.path.join(d, head)
    try:
        if time.time() - os.stat(head).st_mtime < 86400:
            continue
    except OSError:
        pass
    env = dict(os.environ, GIT_ALLOW_PROTOCOL="file:git:http:https:ssh", GIT_TERMINAL_PROMPT="0")
    own = (os.environ.get("GIT_SSH_COMMAND") or os.environ.get("GIT_SSH")
           or git(d, "config", "--get", "core.sshCommand").stdout.strip())
    if not own:
        env["GIT_SSH_COMMAND"] = "ssh -o BatchMode=yes"
    try:
        f = subprocess.run(["git", "-c", "core.fsmonitor=false", "-C", d, "fetch", "--quiet",
                            "--no-recurse-submodules", "--tags", "--force", "origin"],
                           capture_output=True, text=True, env=env, timeout=30,
                           stdin=subprocess.DEVNULL)
        if f.returncode == 0:
            try:
                os.remove(stamp)
            except OSError:
                pass
            continue
        why = next((l.strip() for l in f.stderr.splitlines() if l.strip()),
                   "git fetch exited %d" % f.returncode)
    except subprocess.TimeoutExpired:
        why = "git fetch took longer than 30 seconds"
    why = redact(" ".join(why.replace("|", "/").split()))
    try:
        os.makedirs(stamps, exist_ok=True)
        with open(stamp, "w") as f:
            f.write(why + "\n")
    except OSError:
        pass  # bookkeeping: without the stamp the next run only fetches again
    print("%s|%s|%s" % (r["name"], why, stamp))
' 2>/dev/null)
  fi
  while IFS=$'\t' read -r verdict text advice; do
    case "$verdict" in
      ok)   ok "$text" ;;
      warn) warn "$text" ;;
      bad)  bad "$text" ;;
      *)    continue ;;
    esac
    [ -z "$advice" ] || hint "$advice"
  done < <("$SRC/bin/antler" pack list --json 2>/dev/null | python3 -c "$PACK_FACTS_PY"'
try:
    rows = json.load(sys.stdin)
except Exception:
    print("warn\tantler pack list did not answer, so the packs cannot be checked\t"); sys.exit(0)
def one(s):
    return " ".join(str(s or "").split())
# Claude Code bookkeeping carries no contract: unreadable is said once per
# pack with plugins, and nothing else is concluded from it.
known = load_known(sys.argv[1])
facts = pack_facts({"packs": rows}, known, packs_root(sys.argv[2]))
markets, registered = facts["markets"], facts["registered"]
rows = [r for r in rows if isinstance(r, dict) and r.get("source") != "path" and r.get("name")]
rows.sort(key=lambda r: r["name"])
if not rows:
    print("ok\tno packs installed\t")
by_plugin = {}
for r in rows:
    name = one(r["name"])
    if r.get("error"):
        print("bad\tpack %s: %s\tantler pack update %s, or antler pack remove %s" % (name, one(r["error"]), name, name))
        continue
    print("ok\t%s %s (%s)\t" % (name, one(r.get("version")), one(r.get("origin"))))
    behind = r.get("behind")
    if isinstance(behind, int) and behind > 0:
        when = (r.get("fetched") or "")[:10] or "the last fetch"
        print("warn\t%s is %d commit%s behind as of %s\tantler pack update %s" % (name, behind, "" if behind == 1 else "s", one(when), name))
    market = r.get("marketplace")
    verdict = markets.get(market, ("", ""))[1] if market else ""
    if verdict == "add":
        print("warn\t%s offers plugins, but Claude Code does not know its marketplace %s\t./install.sh" % (name, one(market)))
    elif verdict == "unknown":
        # install.sh adds nothing then: it could register a second copy.
        print("warn\t%s offers plugins, but Claude Code'"'"'s known_marketplaces.json cannot be read, so whether marketplace %s is registered cannot be told\tcheck %s, then ./install.sh" % (name, one(market), one(sys.argv[1])))
    elif verdict == "conflict":
        print("warn\t%s offers plugins, but Claude Code knows a different marketplace named %s (%s), so they are enabled nowhere\tclaude plugin marketplace remove %s   then ./install.sh" % (name, one(market), one(where(known.get(market)) or "not a directory"), one(market)))
        continue
    elif not market and r["name"] in registered:
        # install.sh never removes a marketplace whose pack still has a row,
        # so a pack that stopped offering plugins keeps a registration of
        # nothing until it is taken away by hand.
        print("warn\t%s offers no plugins now, but Claude Code still has its marketplace %s registered\tclaude plugin marketplace remove %s" % (name, name, name))
    if market:
        for p in r.get("plugins") or []:
            by_plugin.setdefault(p, []).append(name)
for p, names in sorted(by_plugin.items()):
    if len(names) > 1:
        print("warn\t%s is in more than one pack (%s); %s'"'"'s is the one enabled\tantler pack remove <the other>" % (one(p), ", ".join(names), names[0]))
' "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" 2>/dev/null)
else
  printf '  %sskip%s  bin/antler is not built, so the packs cannot be listed\n' "$DIM" "$Z"
fi

# ------------------------------------------------------- antler: tokens and hosts ---
# One line per source: keychain-service|host|label -- derived from the DISCOVERED
# PROFILES rather than listed here.
#
# It was a literal triple naming the shipped profile's three keys, which meant a
# second organisation's tokens had nowhere to be checked and its hosts were never
# probed. That was the last of the three things issue #32 counted as blocking a
# second profile; the other two had already gone.
#
# `antler context --list --json` is the source, so this reports exactly what the
# tool itself will look for. A credentialKey is a Keychain service name, never a
# secret. If the binary is not built, the section below says so rather than
# checking a list it had to invent.
#
# Each line is host|label|path|vpn: the endpoint probed is chosen by the
# source's kind (E6). It was https://<host>/status for every source, an
# Atlassian endpoint, so a GitHub or GitLab profile read as "not usable yet".
# Each one answers a request that carries no credential: /status on Atlassian
# Data Center and Cloud (200), /meta on api.github.com (200), /api/v4/version
# on GitLab (401 -- the host answered, which is all this asks), Jenkins' own
# sign-in page /login (not measured; any answer from the application will do).
# vpn is the rule antler's own errors follow (transport.NetworkHint): a Data
# Center or Jenkins host, or a GitLab not marked public, may sit behind one.
# One probe per host and path, however many sources share them.
ANTLER_SYSTEMS=""
if [ -x "$SRC/bin/antler" ]; then
  ANTLER_SYSTEMS="$("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
seen = set()
profiles = {p.get("origin"): p.get("name") for p in doc.get("profiles", [])}
for s in doc.get("sources", []):
    host, kind = s.get("host") or "", s.get("kind") or ""
    if not host:
        continue
    path = {"github": "/meta", "gitlab": "/api/v4/version", "jenkins": "/login"}.get(kind, "/status")
    if (host, path) in seen:
        continue
    seen.add((host, path))
    dep = s.get("deployment") or ""
    vpn = not (dep == "cloud" or (dep == "saas" and (s.get("public") is True or kind == "github")))
    # An example placeholder (antler decides which: sources[].placeholder)
    # is not probed: it is a real server somebody runs, and what to do is set
    # the address. The last field is the profile setup edit takes, or "".
    # (No apostrophe anywhere in this script: it is single-quoted.)
    edit = ""
    if s.get("placeholder") is True:
        edit = profiles.get(s.get("origin")) or "<workspace>"
    print("%s|%s (%s)|%s|%d|%s|%s" % (host, s.get("name", host), kind, path, 1 if vpn else 0, kind, edit))
' 2>/dev/null)"
fi

# placeholder_step WORKSPACE KIND: the command that replaces an example's
# placeholder host, as antler words it (internal/cli's placeholderRefusal):
# `setup edit` for a product setup connects, the profile itself otherwise.
placeholder_step() {
  case "$2" in
    jira|confluence|github|gitlab|bitbucket) printf 'antler setup edit %s --%s <your site>' "$1" "$2" ;;
    *) printf 'edit its host in the profile (antler profile show %s says where)' "$1" ;;
  esac
}

if [ -x "$SRC/bin/antler" ]; then
  head_ "antler: credentials"
  # Each source still naming an example's placeholder host (antler decides
  # which: sources[].placeholder), as name|host|kind|workspace. Its token is
  # not missing: antler refuses to ask for, store or send one while the host
  # is the placeholder, so "no credential" and `antler auth setup` sent the
  # person to a command that refuses. It is said as the placeholder it is,
  # whatever the vault holds for it -- a token an older build stored there is
  # never sent -- and blocks like a missing one: every call to it is refused.
  ANTLER_PLACEHOLDERS="$("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
profiles = {p.get("origin"): p.get("name") for p in doc.get("profiles", [])}
for s in doc.get("sources", []):
    if s.get("placeholder") is True and s.get("name"):
        print("%s|%s|%s|%s" % (s["name"], s.get("host") or "", s.get("kind") or "",
                               profiles.get(s.get("origin")) or "<workspace>"))
' 2>/dev/null)"
  placeholder_line() {
    local n h k w
    while IFS='|' read -r n h k w; do
      [ -n "$n" ] && [ "$n" = "$1" ] && { printf '%s|%s|%s\n' "$h" "$k" "$w"; return 0; }
    done <<EOF
$ANTLER_PLACEHOLDERS
EOF
    return 1
  }
  # `antler auth list --json --all` is the source, so this reports the whole
  # inventory the tool itself would find rather than checking a store the tool
  # may no longer read. --all is what makes it the inventory rather than only
  # the resolved organisation's rows (task B7); `inScope` is what lets the
  # verdict below still count only the ones the resolved organisation needs.
  # It never prints a credential -- `where` is one of vault, legacy or missing.
  #
  # A credential in the legacy OS store still WORKS: reads fall back to it. So
  # that is a pending migration to report, not a failure to flag, and it is
  # deliberately not counted in missing_tokens.
  ANTLER_CREDS="$("$SRC/bin/antler" auth list --json --all 2>/dev/null | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
for c in doc.get("credentials", []):
    print("%s|%s|%s|%s|%s" % (
        c.get("source",""), c.get("where",""), c.get("kind",""), c.get("account","") or "-",
        "1" if c.get("inScope") else "0"))
' 2>/dev/null)"

  if [ -z "$ANTLER_CREDS" ]; then
    warn "antler could not report its credentials (is a profile resolvable here?)"
  else
    pending=0
    # Heredoc, not a pipe: a piped `while` runs in a subshell and would discard
    # both missing_tokens and the warning counter.
    while IFS='|' read -r source where kind account inscope; do
      [ -n "$source" ] || continue
      if ph="$(placeholder_line "$source")"; then
        IFS='|' read -r ph_host ph_kind ph_ws <<<"$ph"
        if [ "$inscope" = "1" ]; then
          block "$source still points at the example's placeholder $ph_host, so no token is asked for it"
        else
          warn "$source still points at the example's placeholder $ph_host  (outside the resolved organisation)"
        fi
        hint "set your own address first: $(placeholder_step "$ph_ws" "$ph_kind")"
        continue
      fi
      case "$where" in
        vault)
          if [ "$account" = "-" ]; then
            ok "$source  (vault, $kind)"
          else
            ok "$source  (vault, $kind, $account)"
          fi ;;
        legacy)
          warn "$source still only in the OS credential store  ($kind)"
          pending=1 ;;
        *)
          # Missing outside the resolved organisation is reported, so the
          # inventory stays complete -- but it does not block "not usable":
          # a machine set up for one organisation is not broken for lacking
          # another's token.
          if [ "$inscope" = "1" ]; then
            block "$source has no credential  ($kind)"
            missing_tokens=1
          else
            warn "$source has no credential  ($kind, outside the resolved organisation)"
          fi ;;
      esac
    done <<EOF
$ANTLER_CREDS
EOF
    [ "$pending" = 1 ] && hint "antler auth migrate    (copies into the vault; never deletes)"
    [ "$missing_tokens" = 1 ] && hint "antler auth setup"
  fi

  # -------------------------------------------------- antler: contract versions ---
  # Declared / probed / vendored, side by side.
  #
  # D2: behaviour comes from the DECLARATION, truth from the PROBE, and
  # disagreement is reported here rather than branched on anywhere. A version
  # that steered a request path would be behaviour no offline test could grade,
  # and `go test ./...` running with no network is not negotiable.
  #
  # An unpinned source asserts nothing yet, which is a hint and never a warning:
  # every shipped profile is unpinned by D11, so warning here would make a clean
  # install look broken.
  # Under --dev: whether a source pins a release is the contract work's
  # question, not a user's. A source no contract serves is a broken profile,
  # though, so that warning stays in every run, under its heading.
  contracts_headed=0
  contracts_head() { [ "$contracts_headed" = 1 ] || head_ "antler: contract versions"; contracts_headed=1; }
  [ "$DEV" = 1 ] && contracts_head
  ANTLER_CONTRACTS="$("$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
for s in doc.get("sources", []):
    print("%s|%s|%s|%s|%s" % (
        s.get("name", ""), s.get("kind", ""), s.get("host", ""),
        s.get("contract") or "-", s.get("version") or "-"))
' 2>/dev/null)"
  unpinned=0
  while IFS='|' read -r name kind host contract version; do
    [ -n "$name" ] || continue
    if [ "$contract" = "-" ]; then
      contracts_head
      block "$name is kind $kind, which no contract serves in this build"
      continue
    fi
    [ "$DEV" = 1 ] || continue
    if [ "$version" = "-" ]; then
      printf '  %s-%s     %-14s %s, unpinned\n' "$DIM" "$Z" "$name" "$contract"
      unpinned=$((unpinned + 1))
      continue
    fi
    # Declared and probed. The probe needs the network, so --offline reports
    # the declaration alone rather than inventing agreement.
    if [ "$OFFLINE" = 1 ]; then
      printf '  %s-%s     %-14s %s, declares %s (not probed)\n' "$DIM" "$Z" "$name" "$contract" "$version"
    else
      ok "$name  $contract, declares $version"
    fi
  done <<EOF
$ANTLER_CONTRACTS
EOF
  if [ "$unpinned" -gt 0 ]; then
    hint "$unpinned source(s) assert no server release. That is the shipped default, not a fault --"
    hint "pinning one needs its release measured against the live server, not guessed."
  fi

  head_ "antler: host reachability"
  unreachable_vpn=0
  if [ "$OFFLINE" = 1 ]; then
    printf '  %sskip%s  --offline requested\n' "$DIM" "$Z"
  elif ! command -v curl >/dev/null 2>&1; then
    warn "curl not found, cannot probe hosts"
  else
    while IFS='|' read -r host label path vpn kind edit; do
      [ -n "$host" ] || continue
      if [ -n "$edit" ]; then
        printf '  %sskip%s  %s  (%s is an example'"'"'s placeholder)\n' "$DIM" "$Z" "$label" "$host"
        hint "set your own address first: $(placeholder_step "$edit" "$kind")"
        continue
      fi
      # No -L: a redirect must be seen, not followed. Each path answers a
      # request with no credential, so anything but 200/401/403 means the
      # request did not arrive at the application -- 401/403 at least prove
      # the host itself is real. -q first, so no ~/.curlrc adds a header or
      # a user: a probe never sends a credential.
      code="$(curl -q -s -o /dev/null -m 6 -w '%{http_code}' "https://$host$path" 2>/dev/null)"
      case "$code" in
        200|401|403)
          ok "$label  ($host, HTTP $code)" ;;
        000|"")
          block "$label unreachable  ($host)"
          [ "$vpn" = 1 ] && unreachable_vpn=1
          unreachable=1 ;;
        3??)
          block "$label redirected, HTTP $code -- not the application  ($host)"
          intercepted=1 ;;
        *)
          block "$label answered HTTP $code, not the application  ($host)"
          intercepted=1 ;;
      esac
    done <<EOF
$ANTLER_SYSTEMS
EOF
    # The hint antler's own errors give (transport.NetworkHint): a VPN for a
    # company's own server, the network or the host's status page otherwise.
    if [ "$unreachable_vpn" = 1 ]; then
      hint "is the VPN up? A company's own server is usually reached through one"
    elif [ "$unreachable" = 1 ]; then
      hint "check your network connection, or the host's status page"
    fi
    # A company's hosts often resolve on public DNS, so a dead VPN does not
    # always look like a dead host: the request lands somewhere that answers,
    # just not on the application.
    [ "$intercepted" = 1 ] && hint "something answered, but not the application -- a sign-in or captive portal, a proxy, or a VPN that is down"
  fi
fi

# -------------------------------------------------------------------- summary ---
echo
if [ "$FAILED" -gt 0 ]; then
  printf '%s%d problem(s)%s and %d warning(s). See the hints above.\n' "$R" "$FAILED" "$Z" "$WARNED"
  exit 1
fi
if [ "$WARNED" -gt 0 ]; then
  # "Toolchain usable" was a lie whenever a token was empty or a host was not
  # answering: the install is fine, but nothing you run against that system
  # works. Only those are counted as blocking, and named apart from the rest:
  # a hook not wired or a completion off fpath blocks no call, and counting
  # them in sent the reader looking for a block that was not there.
  if [ "$BLOCKING" -gt 0 ]; then
    others=""
    [ "$WARNED" -gt "$BLOCKING" ] && others="; $((WARNED - BLOCKING)) other(s) do not"
    printf 'Installed, but %snot usable yet%s -- %d warning(s) above block real calls (%s)%s.\n' \
      "$Y" "$Z" "$BLOCKING" "$BLOCKED_IN" "$others"
  else
    printf 'Toolchain usable, %s%d warning(s)%s.\n' "$Y" "$WARNED" "$Z"
  fi
  exit 0
fi
printf '%sEverything checks out.%s\n' "$G" "$Z"
