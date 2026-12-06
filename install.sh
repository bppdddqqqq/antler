#!/usr/bin/env bash
#
# Install the antler toolchain on this machine.
#
# Discovers what to install by convention, so adding a tool never means
# editing this script:
#
#   bin/<name>                        -> $BIN_DIR/<name>       (symlink, or --copy)
#   skills/<name>/                    -> $SKILLS_DIR/<name>/   (always copied)
#   plugins/org-<org>/                -> enabled per clone at Claude Code's local scope,
#                                        in each root of that organisation's projects
#   hooks/<name>                      -> $HOOKS_DIR/<name>     (symlink, or --copy)
#   config/<tool>/config.example.json -> ~/.config/<tool>/config.json  (if absent)
#   profiles/<name>.json              -> antler profile import --if-absent  (see below)
#   completions/<tool>.<shell>        -> wherever that shell looks for it
#
# bin/antler is the Go binary and is gitignored, so on a fresh clone it is not
# there yet and nothing named `antler` gets installed. That is deliberately not
# special-cased here: a real run ends by saying what is and is not active, the
# missing build included, and then execs doctor.sh, which reports it and names
# ./dev/build-go.sh. A --dry-run or --uninstall ends without either.
#
# What is already at any destination is replaced or removed only when it is
# antler's, and anything else there is said and kept (H4, phase 5 review M1):
#   a skill        when the skills manifest lists it
#   a tool, a hook, a completion
#                  when the install record lists it, or it links into this
#                  checkout (or is a copy identical to the file it came from:
#                  what an install from before the record left)
# A name of antler's own (antler-write-guard, _antler) is not proof: a
# hand-written guard or a completion from another package can sit there. See
# the manifest and the record below. settings.json is never written: the hooks
# are linked, and armed only by the person or the plugin.
#
# It never touches credentials: `antler auth setup` stores them.

set -euo pipefail
shopt -s nullglob

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

BIN_DIR="${ANTLER_BIN_DIR:-$HOME/.local/bin}"
SKILLS_DIR="${ANTLER_SKILLS_DIR:-$HOME/.claude/skills}"
HOOKS_DIR="${ANTLER_HOOKS_DIR:-$HOME/.claude/hooks}"
CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME/.config}"
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"

BASH_COMP_DIR="${ANTLER_BASH_COMP_DIR:-$DATA_HOME/bash-completion/completions}"
ZSH_COMP_DIR="${ANTLER_ZSH_COMP_DIR:-$DATA_HOME/zsh/site-functions}"
FISH_COMP_DIR="${ANTLER_FISH_COMP_DIR:-$CONFIG_HOME/fish/completions}"

SETTINGS="${CLAUDE_SETTINGS:-$HOME/.claude/settings.json}"
PLUGINS_DIR="${CLAUDE_PLUGINS_DIR:-$HOME/.claude/plugins}"
MARKETPLACE=antler

# The skills manifest: which skills in $SKILLS_DIR this script installed (see
# the skills section below). A skill it does not list is somebody else's.
MANIFEST="$SKILLS_DIR/.installed-by-$MARKETPLACE"

# The record: what this script did that the thing itself cannot tell again, so
# --uninstall undoes that and nothing else (H4). One line each:
#   tool<TAB><path>                    a tool it placed, as a link or a copy
#   hook<TAB><path><TAB><placed>       a hook it placed, and what it placed:
#   completion<TAB><path><TAB><placed> `link <target>` or `copy <cksum> <size>`
#   disabled<TAB><plugin id>           a plugin it disabled at user scope
#   marketplace<TAB><name><TAB><dir>   a pack marketplace it added
# Under $XDG_DATA_HOME, which the binary never reads, so the record is never
# mistaken for configuration. One record for every
# checkout installed from, so a link an install from a worktree made is the
# main checkout's to replace. Bookkeeping: one that cannot be written is said,
# and never stops the install.
RECORD="$DATA_HOME/antler/install-record"
TAB="$(printf '\t')"

# bin/antler is gitignored, built by ./dev/build-go.sh: a checkout ships it
# whether or not it is built yet (see shipped_tool).
BUILT_TOOL=antler

# ours_from_this_checkout says whether an installed entry is one this checkout
# put there: a symlink into $SRC (dangling or not -- the file it named was
# renamed or removed), or a regular file byte-identical to the checkout file it
# came from.
ours_from_this_checkout() {
  local dest="$1" from="$2"
  if [ -L "$dest" ]; then
    case "$(readlink "$dest")" in
      "$SRC"/*) return 0 ;;
    esac
    return 1
  fi
  [ -f "$dest" ] && [ -f "$from" ] && cmp -s "$dest" "$from"
}

# recorded LINE: whether the record holds that exact line.
# -e: a line starting with `-` is a pattern, never one of grep's options.
recorded() { [ -f "$RECORD" ] && grep -qxF -e "$1" "$RECORD"; }

# record LINE adds it once; unrecord PREFIX drops every line starting with it.
# Neither writes anything on a dry run.
record() {
  [ "$DRY_RUN" = 1 ] && return 0
  recorded "$1" && return 0
  { mkdir -p "$(dirname "$RECORD")" && printf '%s\n' "$1" >>"$RECORD"; } 2>/dev/null ||
    echo "warning: could not write $RECORD, so --uninstall will not undo: $1" >&2
  return 0
}
unrecord() {
  [ "$DRY_RUN" = 1 ] && return 0
  [ -f "$RECORD" ] || return 0
  # A temporary file of its own beside the record, so the rename stays on one
  # file system and two runs at once never write each other's.
  local tmp
  tmp="$(mktemp "$RECORD.XXXXXX" 2>/dev/null)" || return 0
  { P="$1" awk 'index($0, ENVIRON["P"]) != 1' "$RECORD" >"$tmp" &&
    mv "$tmp" "$RECORD"; } 2>/dev/null || rm -f "$tmp"
}

# tool_is_ours DEST FROM: whether the tool at DEST is antler's to replace or
# remove -- a link into this checkout or a copy identical to FROM, or one the
# record says an install put there, from whichever checkout and as a link or a
# --copy. Anything else is somebody's own `antler`, and stays (H4). A
# directory is never a tool, whatever the record says.
tool_is_ours() {
  [ -d "$1" ] && [ ! -L "$1" ] && return 1
  ours_from_this_checkout "$1" "$2" || recorded "tool$TAB$1"
}

# placed_state DEST: what is at DEST, as a hook's or completion's record line
# names it -- `link <target>` or `copy <cksum> <size>` -- or nothing.
placed_state() {
  if [ -L "$1" ]; then
    printf 'link %s' "$(readlink "$1")"
  elif [ -f "$1" ]; then
    printf 'copy %s' "$(cksum <"$1" | awk '{print $1, $2}')"
  fi
}

# placed_recorded KIND DEST: what the record says an install placed at DEST.
placed_recorded() {
  [ -f "$RECORD" ] || return 0
  K="$1" P="$2" awk -F "$TAB" '$1 == ENVIRON["K"] && $2 == ENVIRON["P"] { print $3; exit }' "$RECORD" 2>/dev/null
}

# record_placed KIND DEST: the record line for what was just placed at DEST,
# replacing any older one for it.
record_placed() {
  [ "$DRY_RUN" = 1 ] && return 0
  unrecord "$1$TAB$2$TAB"
  record "$1$TAB$2$TAB$(placed_state "$2")"
}

# placed_is_ours KIND DEST FROM: whether the hook or completion (KIND) at DEST
# is antler's to replace or remove: what is there is what the record says an
# install placed -- the same link, or a copy with the same checksum, from
# whichever checkout -- or it links into this checkout or is a copy identical
# to FROM (what an install from before the record left). Its name alone is not
# enough: somebody's own guard or another package's _antler can sit there.
# Unlike a tool's, the line says WHAT was placed, not only where: a copy edited
# since, or a file somebody put over antler's, was always kept here, and the
# record must not take that back. A directory never is.
placed_is_ours() {
  [ -d "$2" ] && [ ! -L "$2" ] && return 1
  local was
  was="$(placed_recorded "$1" "$2")"
  { [ -n "$was" ] && [ "$was" = "$(placed_state "$2")" ]; } || ours_from_this_checkout "$2" "$3"
}

# place_or_keep KIND DEST FROM: whether DEST may be written -- nothing there,
# a link to nothing (whose replacement loses nothing), or one of antler's. Else
# it is said and kept, and the caller installs nothing there.
place_or_keep() {
  { [ -e "$2" ] || [ -L "$2" ]; } || return 0
  { [ -L "$2" ] && [ ! -e "$2" ]; } && return 0
  placed_is_ours "$1" "$2" "$3" && return 0
  local what
  if [ -L "$2" ]; then what="a link to $(readlink "$2")"; else what="a file"; fi
  say skipped "$2  ($what that antler has no record of installing, so it stays; move it aside and run ./install.sh again to install antler's)"
  return 1
}

# shipped_tool NAME: whether this checkout ships a tool of that name -- a file
# in its bin/, or the binary dev/build-go.sh builds there.
shipped_tool() {
  case "$1" in ""|.|..|*/*) return 1 ;; esac
  [ "$1" = "$BUILT_TOOL" ] || [ -f "$SRC/bin/$1" ]
}

# recorded_tool_here PATH: whether a record's tool line is --uninstall's to
# act on -- a tool this checkout ships, in the $BIN_DIR of this run (I1). The
# record is read from $XDG_DATA_HOME, which a run that overrides the six
# destinations and not that one shares with the real install, and there a
# line names the real ~/.local/bin/antler: removed whatever it was, by a run
# that was meant to touch nothing outside its own directories.
recorded_tool_here() {
  local dir
  dir="$(dirname "$1")"
  [ "${dir%/}" = "${BIN_DIR%/}" ] && shipped_tool "$(basename "$1")"
}

# manifest_lists NAME: whether the skills manifest says antler installed
# skill NAME. A name that could reach outside $SKILLS_DIR is never antler's:
# the file is read back into an rm -rf.
manifest_lists() {
  case "$1" in ""|.|..|*/*) return 1 ;; esac
  [ -f "$MANIFEST" ] && grep -qxF -e "$1" "$MANIFEST"
}

# settings_run_hook says whether the harness settings run a hook of this name
# -- the same generic walk doctor.sh uses to call a hook "wired".
settings_run_hook() {
  [ -f "$SETTINGS" ] && command -v python3 >/dev/null 2>&1 || return 1
  python3 -c '
import json, os, sys
def commands(node):
    if isinstance(node, dict):
        if isinstance(node.get("command"), str):
            yield node["command"]
        for v in node.values():
            yield from commands(v)
    elif isinstance(node, list):
        for v in node:
            yield from commands(v)
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(1)
sys.exit(0 if any(os.path.basename(c.strip().strip("\"")) == sys.argv[2] for c in commands(doc)) else 1)
' "$SETTINGS" "$1" 2>/dev/null
}

# settings_hook_entries NAME prints each entry of the harness settings that
# runs a hook of this name, as "<event>: <command>", by the walk
# settings_run_hook makes. Nothing when none does, or it cannot be read.
settings_hook_entries() {
  [ -f "$SETTINGS" ] && command -v python3 >/dev/null 2>&1 || return 0
  python3 -c '
import json, os, sys
def commands(node, event):
    if isinstance(node, dict):
        if isinstance(node.get("command"), str):
            yield event, node["command"]
        for k, v in node.items():
            yield from commands(v, k if event is None and isinstance(v, list) else event)
    elif isinstance(node, list):
        for v in node:
            yield from commands(v, event)
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    sys.exit(0)
hooks = doc.get("hooks") if isinstance(doc, dict) else None
for event, c in commands(hooks if hooks is not None else doc, None):
    if os.path.basename(c.strip().strip("\"")) == sys.argv[2]:
        print("%s: %s" % (event or "hooks", " ".join(c.split())))
' "$SETTINGS" "$1" 2>/dev/null || true
}

# HOOK_SNIPPET_PY prints what wiring a hook by hand means, read from the
# plugin's own .claude-plugin/hooks.json so there is one place that says which
# events each hook runs on: one `"<Event>": [...]` line per entry running the
# hook named in argv[2], with argv[3] as its command. A matcher naming one of
# the plugin's own tools (mcp__...) is left out: those tools exist only once
# the plugin is installed, and then the plugin arms the hook itself -- wired
# by hand as well, it would run twice. doctor.sh carries the same text, on
# purpose, as it does PACK_FACTS_PY; tests/test_install_says_what_is_armed.py
# holds the two to each other.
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

# completions/<tool>.<shell> -> the filename that shell insists on.
comp_dest() {
  case "$2" in
    bash) echo "$BASH_COMP_DIR/$1" ;;
    zsh)  echo "$ZSH_COMP_DIR/_$1" ;;
    fish) echo "$FISH_COMP_DIR/$1.fish" ;;
  esac
}

MODE=link
WITH_SKILLS=1
WITH_HOOKS=1
WITH_COMPLETIONS=1
# Which shells get completions. Not read from $SHELL: the login shell is
# often not the one somebody types in, and a wrong guess installs nothing
# where it is needed.
SHELLS="${ANTLER_SHELLS:-bash,zsh,fish}"
FORCE=0
DRY_RUN=0
UNINSTALL=0

usage() {
  cat <<'EOF'
Install the antler toolchain on this machine.

  ./install.sh                 symlink the tools, copy the skills, seed the configs
  ./install.sh --copy          copy the tools instead of symlinking them
  ./install.sh --no-skills     skip the agent skills
  ./install.sh --no-hooks      skip the agent hooks
  ./install.sh --no-completions  skip the bash/zsh/fish completions
  ./install.sh --shells fish   completions for these shells only (comma-separated
                               from bash,zsh,fish; default all three)
  ./install.sh --force         overwrite existing config files and installed profiles
  ./install.sh --dry-run       print what would happen, change nothing
  ./install.sh --uninstall     remove what it installed and undo what it did to
                               Claude Code (keeps configs and credentials)

What is already at any destination is replaced or removed only when it is
antler's, and anything else there is said and left:

  a skill        when the skills manifest lists it
  a tool, a hook, a completion
                 when the install record says this script placed it there,
                 in this run's directory (a hook or completion unchanged
                 since), or it links into this checkout or is a copy
                 identical to its file

A name of antler's own (antler-write-guard, _antler) is not enough on its own.
An uninstall says which settings.json entry still runs a hook it removed.

Destinations, and the environment variables that override them:

  $ANTLER_BIN_DIR          default ~/.local/bin
  $ANTLER_SKILLS_DIR       default ~/.claude/skills
  $ANTLER_HOOKS_DIR        default ~/.claude/hooks
  $ANTLER_BASH_COMP_DIR    default ~/.local/share/bash-completion/completions
  $ANTLER_ZSH_COMP_DIR     default ~/.local/share/zsh/site-functions
  $ANTLER_FISH_COMP_DIR    default ~/.config/fish/completions
  $ANTLER_SHELLS           default bash,zsh,fish (--shells wins over it)
  $XDG_CONFIG_HOME         default ~/.config
  $XDG_DATA_HOME           default ~/.local/share -- also where the install
                           record is kept: $XDG_DATA_HOME/antler/install-record

Read, never written (the claude CLI writes Claude Code's settings):

  $CLAUDE_SETTINGS    default ~/.claude/settings.json
  $CLAUDE_PLUGINS_DIR default ~/.claude/plugins

Credentials are never touched here -- see antler auth and README.md.
EOF
}

while [ $# -gt 0 ]; do
  arg="$1"
  case "$arg" in
    --copy)                 MODE=copy ;;
    --link)                 MODE=link ;;
    --no-skills|--no-skill) WITH_SKILLS=0 ;;
    --no-hooks|--no-hook)   WITH_HOOKS=0 ;;
    --no-completions)       WITH_COMPLETIONS=0 ;;
    --shells=*)             SHELLS="${arg#--shells=}" ;;
    --shells)
      if [ $# -lt 2 ]; then
        echo "install.sh: --shells needs a value, such as --shells fish" >&2; exit 2
      fi
      SHELLS="$2"; shift ;;
    --force)                FORCE=1 ;;
    --dry-run|-n)           DRY_RUN=1 ;;
    --uninstall)            UNINSTALL=1 ;;
    -h|--help)              usage; exit 0 ;;
    *)  echo "install.sh: unknown option '$arg'" >&2; echo >&2; usage >&2; exit 2 ;;
  esac
  shift
done

# An empty or misspelt list is refused rather than read as "none": that is
# what --no-completions says, and a typo should not quietly mean it.
IFS=',' read -r -a SHELL_LIST <<<"$SHELLS"
if [ "${#SHELL_LIST[@]}" -eq 0 ]; then
  echo "install.sh: --shells is empty; use --no-completions to skip them all" >&2; exit 2
fi
for s in "${SHELL_LIST[@]}"; do
  case "$s" in
    bash|zsh|fish) ;;
    *) echo "install.sh: --shells: unknown shell '$s' (bash, zsh or fish)" >&2; exit 2 ;;
  esac
done
wants_shell() { case ",$SHELLS," in *",$1,"*) return 0 ;; esac; return 1; }

run() { [ "$DRY_RUN" = 1 ] && return 0; "$@"; }

# On a dry run the say() lines are the whole report, so mark them as intentions
# rather than letting "linked ..." read as something that happened.
say() {
  if [ "$DRY_RUN" = 1 ]; then
    printf '[dry] %-8s%s\n' "$1" "$2"
  else
    printf '%-8s%s\n' "$1" "$2"
  fi
}

# ---------------------------------------------------- organisation plugins ---
# PACK_FACTS_PY is the python every pack-reading block here starts with: what
# Claude Code's known_marketplaces.json says (read only; it carries no
# contract), where the packs live, and from those and `antler context --list
# --json`'s packs[], each pack marketplace's verdict and the packs that are
# gone. doctor.sh carries the same text, on purpose, as it does org_roots.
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

# An organisation's skills are a plugin of their own, plugins/org-<org>/, and
# are enabled only in the clones that organisation works in (#167): at Claude
# Code's LOCAL scope, which writes <repo root>/.claude/settings.local.json --
# untracked, and added to the user's global git excludes by Claude Code itself
# the first time it writes one. That is why the claude CLI does the writing and
# this script only reads: a hand-written file gets no exclude entry, and is one
# `git add .` from a work repository's history.
#
# Which clones is the profile's roots PLUS the clones `antler context --init`
# recorded, both read from `antler context --list --json` (`projects[].roots`
# and `markers[]`), so a path is written down in one place -- the rule
# doctor.sh follows too. A marker whose selection no longer resolves carries
# no organisation and is skipped: there is no plugin to name for it. And for
# a child organisation, each ancestor's plugin too, from
# `organisations[].lineage` (nearest first, under the clone's own trace): an
# organisation that extends another inherits its roles, so its clones load
# the parent's skills. An ancestor with no plugin is skipped like any other
# organisation, and an antler that emits no lineage enables no ancestor. A
# chain that does not resolve (extends set, lineage []) enables nothing at
# all, not even the organisation's own plugin: it resolves to nothing, and
# both scripts say so instead. A project binding several organisations
# enables each one in `projects[].alsoEnabled` -- the part of `also` antler
# says may load there, which leaves out another pack's organisation bound by
# a pack's project -- in its clones, each followed by its ancestors -- but
# only one that resolves: a bound organisation no installed profile declares
# is said by name and enabled nowhere.
#
# Local scope lives at the MAIN checkout's toplevel, not at the root as the
# profile spells it: Claude Code writes the file at the git repository root,
# and from inside a linked worktree that is the main checkout's -- which is
# what lets every worktree of a clone inherit it. So a root that is a
# subdirectory, or a worktree, is resolved to that toplevel first (its
# --git-common-dir, whose parent is the toplevel when it ends in /.git, else
# --show-toplevel); the file is read there, the CLI runs there, and two roots
# in one repository are one enablement, not two.
#
# Packs supply organisation plugins too, each pack under a marketplace of its
# own named after it (`antler context --list --json`'s `packs[]`), and the
# checkout's plugins/ serves the organisations no pack declares. Which one is
# antler's answer, `organisations[].plugin`, never worked out here: the
# plugin for organisation <org> is org-<org>@<pack> when it names that pack's
# marketplace, org-<org>@antler when it says "checkout" and this checkout has
# plugins/org-<org>, and none otherwise -- a pack's organisation whose pack
# ships no plugin gets none, and never the checkout's (said as unshipped),
# and an antler that emits no plugin enables none at all. Two
# kinds of pack never take anything away, and a clone still enabling a plugin
# under one is left as it is: a row with no marketplace (a broken or
# interrupted pack, which is coming back), and a pack whose name Claude Code
# already knows as a marketplace somewhere else (a conflict: the plugin
# enabled under that name is not this pack's, and installing one there would
# install the other marketplace's).
#
# The skill plugins of a project, project-<p>, are enabled the same way and
# in the clones of that project (its roots and the clones pinned to it),
# from the pack `projects[].skills` names for each. antler decides that --
# only an installed pack that ships the plugin and declares the primary
# organisation of the project -- and this script never works it out again.
#
# Prints one line per clone:
#   <plugin-id>|<root as the profile names it, or the pinned clone>|<toplevel>|<state>|<old ids>
# where state is enabled, committed, missing (not on this machine), not-git,
# todo, stale, unresolved (a clone of an organisation that does not resolve),
# undeclared (a project's `also` organisation no installed profile
# declares), unshipped (a pack's organisation whose pack ships no plugin, or
# cannot be read now) -- those three with org-<org> as the id, an empty
# toplevel and nothing enabled -- oldantler (once, every field empty: a row of
# `organisations[]` carries no plugin, so bin/antler predates these scripts
# and nothing is enabled) -- setaside (the plugin an older install enabled for a pack project
# that is now set aside, `setAside`: said, and removed only by --uninstall)
# -- or leftover (an organisation plugin our marketplaces
# provide, enabled where nothing the clone resolves to binds that
# organisation, or a project plugin enabled where no project of the clone
# names it: said, never removed), and the toplevel is empty unless the
# root is in a git repository. committed is enabled by the clone's own committed
# .claude/settings.json, which counts only where every project or pin naming
# the clone is trace: tracked (`projects[].trace`, `markers[].trace`; a
# missing one is none): there the repository may carry the plugin for
# everyone, so nothing is enabled locally on top of it, and under none it is
# a leak doctor.sh fails on, never a reason to skip the local enablement. A
# root carrying a | or a control character is skipped: it could not be
# printed into this line without forging another, so it is printed once as
# |<root, those characters replaced>||unsafe| and nothing is done there. The
# old ids, space-separated, are the same plugin under every OTHER marketplace
# this clone still enables it from -- the checkout's when a pack now provides
# it, a pack that is gone -- since left enabled, the
# organisation's skills would load twice; empty otherwise. A stale line has no
# plugin id: nothing provides the plugin any more, and its old ids are the ones
# under packs that are gone. doctor.sh carries its own copy of this on
# purpose: it has to diagnose a broken installer.
org_roots() {
  [ -x "$SRC/bin/antler" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  "$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c "$PACK_FACTS_PY"'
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
' "$SRC" "$MARKETPLACE" "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" || true
}

# pack_marketplaces prints what Claude Code has to be told about the installed
# packs, one line each, computed from `antler context --list --json`'s packs[]
# and Claude Code's known_marketplaces.json:
#   add|<dir>|<name>       a pack with plugins Claude Code does not know yet
#   update||<name>         one it knows, at this pack's directory, re-read so a
#                          new plugin is offered
#   conflict|<dir>|<name>  a pack whose name Claude Code knows as a marketplace
#                          somewhere else -- told, never updated or replaced,
#                          since that marketplace is not this script's
#   remove||<name>         a marketplace whose directory is under the packs
#                          directory and whose pack has no row at all
#   unknown|<dir>|<name>   Claude Code's known_marketplaces.json cannot be
#                          read: said, and nothing added or removed
# That file is only read and carries no contract, so unreadable adds nothing
# -- a marketplace may already be registered -- and removes nothing. A pack
# is gone ONLY when its row is: a broken or interrupted pack still has one,
# with no marketplace, and its registration is left alone -- doctor.sh
# reports it. No packs key at all (an older antler) is
# not "every pack is gone" either.
pack_marketplaces() {
  [ -x "$SRC/bin/antler" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  "$SRC/bin/antler" context --list --json 2>/dev/null | python3 -c "$PACK_FACTS_PY"'
try:
    doc = json.load(sys.stdin)
except Exception:
    sys.exit(0)
facts = pack_facts(doc, load_known(sys.argv[1]), packs_root(sys.argv[2]))
for name, (d, verdict) in sorted(facts["markets"].items()):
    print("%s|%s|%s" % (verdict, "" if verdict == "update" else d, name))
for name in sorted(facts["gone"]):
    print("remove||%s" % name)
' "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" || true
}

# org_plugins_on_at_user_scope prints each org-*@<marketplace> -- and each
# project-*@<pack marketplace> -- the user's settings.json enables: the
# contamination this section exists to undo, under this checkout's
# marketplace or any pack's, since an organisation plugin leaks into every
# repository whichever marketplace it came from. A pack's is every
# marketplace a pack row names and every one Claude Code knows under the packs
# directory, whatever its row says -- a pack that is gone, or broken,
# included -- but not a conflicting name elsewhere, whose plugins are another
# marketplace's and not this script's to switch off.
org_plugins_on_at_user_scope() {
  [ -f "$SETTINGS" ] || return 0
  command -v python3 >/dev/null 2>&1 || return 0
  { [ -x "$SRC/bin/antler" ] && "$SRC/bin/antler" context --list --json 2>/dev/null; } |
    python3 -c "$PACK_FACTS_PY"'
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
' "$SETTINGS" "$MARKETPLACE" "$PLUGINS_DIR/known_marketplaces.json" "$CONFIG_HOME" || true
}

# root_plugin_installed says whether Claude Code's own bookkeeping lists the
# plugin named $1 (default: this one) as installed: yes, no, or unknown. That file carries
# no contract, so an unreadable or unfamiliar one is "unknown", which the
# caller treats as worth trying; only no file at all, or one that parses and
# does not list it, is "no". The same discipline as doctor.sh's plugin section.
root_plugin_installed() {
  local f="$PLUGINS_DIR/installed_plugins.json"
  [ -f "$f" ] || { echo no; return 0; }
  command -v python3 >/dev/null 2>&1 || { echo unknown; return 0; }
  python3 -c '
import json, sys
try:
    with open(sys.argv[1]) as f:
        plugins = json.load(f).get("plugins")
except Exception:
    print("unknown"); sys.exit(0)
if not isinstance(plugins, dict):
    print("unknown"); sys.exit(0)
print("yes" if any(k.startswith(sys.argv[2] + "@") for k in plugins) else "no")
' "$f" "${1:-$MARKETPLACE}" 2>/dev/null || echo unknown
}

# claude_in runs one `claude ...` command from a directory, and on a dry run
# prints it instead. A failure is reported and never ends the install -- every
# other step here is still worth doing, and doctor.sh says what is left -- but
# it is RETURNED, so the caller does not go on to announce what did not happen.
# $CLAUDE_HINT, set on the call, is appended to the failure line.
claude_in() {
  local dir="$1"; shift
  if [ "$DRY_RUN" = 1 ]; then
    say would "(cd $dir && claude $*)"
    return 0
  fi
  if ! (cd "$dir" && claude "$@") >/dev/null 2>&1; then
    say failed "claude $*  (in $dir)${CLAUDE_HINT:+  -- $CLAUDE_HINT}"
    return 1
  fi
}

# user_scope_enabled PLUGIN prints true, false or absent: that plugin's entry
# in the user's enabledPlugins -- or unknown when the file cannot be read.
user_scope_enabled() {
  [ -f "$SETTINGS" ] || { echo absent; return 0; }
  command -v python3 >/dev/null 2>&1 || { echo unknown; return 0; }
  python3 -c '
import json, sys
try:
    with open(sys.argv[1]) as f:
        enabled = json.load(f).get("enabledPlugins")
except Exception:
    print("unknown"); sys.exit(0)
v = enabled.get(sys.argv[2]) if isinstance(enabled, dict) else None
print("true" if v is True else "false" if v is False else "absent")
' "$SETTINGS" "$1" 2>/dev/null || echo unknown
}

# marketplace_still_at NAME DIR prints yes when Claude Code still knows
# marketplace NAME as read from DIR, no when it does not, and unknown when its
# known_marketplaces.json cannot be read.
marketplace_still_at() {
  command -v python3 >/dev/null 2>&1 || { echo unknown; return 0; }
  python3 -c "$PACK_FACTS_PY"'
known = load_known(sys.argv[1])
if known is None:
    print("unknown")
else:
    print("yes" if sys.argv[2] in known and where(known[sys.argv[2]]) == os.path.realpath(sys.argv[3]) else "no")
' "$PLUGINS_DIR/known_marketplaces.json" "$1" "$2" 2>/dev/null || echo unknown
}

# ---------------------------------------------------------------- uninstall ---
# Only what is antler's goes, by the rules the install itself keeps: a tool
# the record names or that links into this checkout, a skill the manifest
# lists. And what the install did to Claude Code is undone by the record, and
# only that: a plugin it disabled at user scope is enabled again while it is
# still disabled -- one the person enabled since, or removed, is theirs now --
# and a pack marketplace it added is removed while Claude Code still reads it
# from the directory it was added from.
if [ "$UNINSTALL" = 1 ]; then
  gone=""
  # A tool line this run left (recorded_tool_here) belongs to another install;
  # the record keeps it for that one, so it is not removed below.
  kept_tools=0
  if [ -f "$RECORD" ]; then
    while IFS="$TAB" read -r kind path _; do
      [ "$kind" = tool ] && [ -n "$path" ] || continue
      if ! recorded_tool_here "$path"; then
        kept_tools=1
        { [ -e "$path" ] || [ -L "$path" ]; } &&
          say skipped "$path  (the install record names it, but it is not a tool of this checkout in $BIN_DIR, so it stays, and the record keeps it)"
        continue
      fi
      { [ -e "$path" ] || [ -L "$path" ]; } || continue
      [ -d "$path" ] && [ ! -L "$path" ] && continue
      run rm -f "$path"
      say removed "$path"
      gone="$gone$path
"
    done <"$RECORD"
  fi
  for tool in "$SRC"/bin/*; do
    [ -f "$tool" ] || continue     # see the install loop below
    name="$(basename "$tool")"
    dest="$BIN_DIR/$name"
    { [ -e "$dest" ] || [ -L "$dest" ]; } || continue
    case "
$gone" in *"
$dest
"*) continue ;; esac
    if ours_from_this_checkout "$dest" "$tool"; then
      run rm -f "$dest"
      say removed "$dest"
    else
      say skipped "$dest  (antler has no record of installing it, so it stays)"
    fi
  done
  # Every skill the manifest lists, one the checkout no longer ships included,
  # then the manifest itself; a skill of the same name it does not list is
  # somebody else's.
  if [ -f "$MANIFEST" ]; then
    while IFS= read -r name; do
      manifest_lists "$name" && [ -d "$SKILLS_DIR/$name" ] || continue
      run rm -rf "$SKILLS_DIR/$name"
      say removed "$SKILLS_DIR/$name/"
    done <"$MANIFEST"
  fi
  for skill in "$SRC"/skills/*/; do
    name="$(basename "$skill")"
    if [ -e "$SKILLS_DIR/$name" ] && ! manifest_lists "$name"; then
      say skipped "$SKILLS_DIR/$name/  (not in antler's skills manifest, so it stays)"
    fi
  done
  if [ -f "$MANIFEST" ]; then
    run rm -f "$MANIFEST"
    say removed "$MANIFEST"
  fi
  # Each hook and completion this checkout ships, at its destination in this
  # run's directories, goes when it is antler's (placed_is_ours) and is said
  # and kept otherwise -- an uninstall from a worktree takes the main
  # checkout's links only because the record says an install put them there.
  # `examined` is every such destination, gone or kept: a record line for one
  # of them is this run's, and not another install's to keep the record for.
  examined=""
  for hook in "$SRC"/hooks/*; do
    [ -f "$hook" ] || continue
    name="$(basename "$hook")"
    dest="$HOOKS_DIR/$name"
    examined="$examined$dest
"
    { [ -e "$dest" ] || [ -L "$dest" ]; } || continue
    if ! placed_is_ours hook "$dest" "$hook"; then
      say skipped "$dest  (antler has no record of installing it, so it stays)"
      continue
    fi
    run rm -f "$dest"
    say removed "$dest"
    unrecord "hook$TAB$dest$TAB"
    # install.sh never edits settings.json, so an entry wired there by hand
    # outlives the file it runs; a hook that cannot start fails open.
    while IFS= read -r entry; do
      [ -n "$entry" ] || continue
      say kept "$SETTINGS still runs $name ($entry): remove that entry -- with the hook gone it cannot start, and Claude Code lets a call through a hook that fails"
    done < <(settings_hook_entries "$name")
  done
  for comp in "$SRC"/completions/*.*; do
    dest="$(comp_dest "$(basename "${comp%.*}")" "${comp##*.}")"
    [ -n "$dest" ] || continue
    examined="$examined$dest
"
    { [ -e "$dest" ] || [ -L "$dest" ]; } || continue
    if ! placed_is_ours completion "$dest" "$comp"; then
      say skipped "$dest  (antler has no record of installing it, so it stays)"
      continue
    fi
    run rm -f "$dest"
    say removed "$dest"
    unrecord "completion$TAB$dest$TAB"
  done
  # A hook or completion line for anything else names another install's
  # directory, or a file this checkout no longer ships: the record keeps it
  # for that one, as it keeps a tool line (I1).
  if [ -f "$RECORD" ]; then
    while IFS="$TAB" read -r kind path _; do
      case "$kind" in hook|completion) ;; *) continue ;; esac
      [ -n "$path" ] || continue
      case "
$examined" in *"
$path
"*) continue ;; esac
      kept_tools=1
      { [ -e "$path" ] || [ -L "$path" ]; } &&
        say skipped "$path  (the install record names it, but it is not one of this checkout's in this run's directories, so it stays, and the record keeps it)"
    done <"$RECORD"
  fi
  # The organisation and project plugins, in each clone this script enabled
  # one in -- the clones of a project set aside included, where an install
  # from before that rule enabled its organisation's (setaside). A leftover is
  # said by a normal run and left alone here too: it may have been enabled by
  # hand, and this script cannot tell.
  # Then what the record says the install did to Claude Code, in the reverse
  # of the order it was done: the plugins it disabled at user scope after the
  # local ones are gone, the pack marketplaces last, once nothing enabled is
  # read from them.
  undone=1
  if command -v claude >/dev/null 2>&1; then
    while IFS='|' read -r pid root top state old; do
      for id in $({ [ "$state" = enabled ] || [ "$state" = setaside ]; } && echo "$pid") $old; do
        if claude_in "$top" plugin uninstall "$id" --scope local && [ "$DRY_RUN" = 0 ]; then
          say removed "$id from $top"
        fi
      done
    done < <(org_roots)
    if [ -f "$RECORD" ]; then
      while IFS="$TAB" read -r kind pid _; do
        [ "$kind" = disabled ] && [ -n "$pid" ] || continue
        case "$(user_scope_enabled "$pid")" in
          false)
            if claude_in "$SRC" plugin enable "$pid" --scope user; then
              [ "$DRY_RUN" = 1 ] || say enabled "$pid at user scope again  (./install.sh had disabled it there)"
            else
              undone=0
            fi ;;
          unknown) say skipped "$pid  (./install.sh disabled it at user scope; whether it still is cannot be read from $SETTINGS)" ;;
        esac
      done <"$RECORD"
      while IFS="$TAB" read -r kind name dir; do
        [ "$kind" = marketplace ] && [ -n "$name" ] || continue
        case "$(marketplace_still_at "$name" "$dir")" in
          yes)
            if claude_in "$SRC" plugin marketplace remove "$name"; then
              [ "$DRY_RUN" = 1 ] || say removed "marketplace $name  (./install.sh had added it)"
            else
              undone=0
            fi ;;
          unknown) say skipped "marketplace $name  (./install.sh added it; whether Claude Code still reads it from $dir cannot be told)" ;;
        esac
      done <"$RECORD"
    fi
  else
    say skipped "organisation plugins -- no claude CLI on PATH to uninstall them with"
    grep -qE "^(disabled|marketplace)$TAB" "$RECORD" 2>/dev/null && undone=0
  fi
  if [ ! -f "$RECORD" ]; then
    :
  elif [ "$undone" = 1 ] && [ "$kept_tools" = 1 ]; then
    say kept "$RECORD  (it names a tool, hook or completion outside this run's directories, or one this checkout does not ship, left above for the install it belongs to)"
  elif [ "$undone" = 1 ]; then
    run rm -f "$RECORD"
    say removed "$RECORD"
  else
    # What it did to Claude Code was not all undone -- no claude CLI, or a
    # call that failed -- and the record is the only place that says what
    # that was, so it stays for the next --uninstall.
    say kept "$RECORD  (not all it did to Claude Code was undone; run ./install.sh --uninstall again once claude can)"
  fi
  echo
  echo "Configs and credentials were left alone. To drop the configs too:"
  for cfg in "$SRC"/config/*/config.example.json; do
    echo "    rm -rf $CONFIG_HOME/$(basename "$(dirname "$cfg")")"
  done
  echo "Credentials: antler auth list shows them, and antler auth remove <source> removes one."
  exit 0
fi

# -------------------------------------------------------------------- tools ---
# Run from a linked worktree, every link below points into it, and removing
# the worktree leaves `antler` "command not found" everywhere -- which reads as
# anything but its real cause (#222). Said, not refused: installing a branch
# under review is sometimes the point. doctor.sh reports the same thing later.
# Under --copy the tools and the hook are copies, so nothing dangles.
if [ "$MODE" = link ] &&
   [ "$(git -C "$SRC" rev-parse --path-format=absolute --git-dir 2>/dev/null)" != \
     "$(git -C "$SRC" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" ]; then
  say warning "$SRC is a linked worktree: these links dangle once it is removed -- install from the main checkout to avoid that"
fi
#
# Whatever is already at a tool's name is replaced only when it is antler's
# (tool_is_ours), or a link to nothing -- a link into a worktree since
# removed, which doctor.sh sends the person here to fix, and whose
# replacement loses nothing. Anything else is somebody's own `antler`, from a
# package manager or a download, and is said and left (H4).
run mkdir -p "$BIN_DIR"
found_tool=0
tools_report=""
for tool in "$SRC"/bin/*; do
  # Only files are tools. A directory in bin/ -- a __pycache__ dropped there by
  # a Python loader, say -- would otherwise be symlinked into $BIN_DIR, and
  # would make --copy fail outright.
  [ -f "$tool" ] || continue
  name="$(basename "$tool")"
  found_tool=1
  dest="$BIN_DIR/$name"
  # Every file here is linked, the person's own included -- but antler is the
  # only program the write guard reads, so anything else on PATH from here
  # writes with nobody asked. A stray file is most likely a build from before
  # antler had its name, which nothing hides any more: say it, by name.
  if [ "$name" != antler ]; then
    say warning "bin/$name is not antler: it goes on PATH like any file in bin/, and the write guard gives it no decision -- remove it from $SRC/bin unless you put it there"
  fi
  if { [ -e "$dest" ] || [ -L "$dest" ]; } && ! tool_is_ours "$dest" "$tool" &&
     ! { [ -L "$dest" ] && [ ! -e "$dest" ]; }; then
    if [ -L "$dest" ]; then what="a link to $(readlink "$dest")"; else what="a file"; fi
    say skipped "$dest  ($what that antler has no record of installing, so it stays; move it aside and run ./install.sh again to install this checkout's)"
    tools_report="$tools_report$name|left|$dest
"
    continue
  fi
  run chmod +x "$tool"
  if [ "$MODE" = link ]; then
    run ln -sfn "$tool" "$dest"
    say linked "$dest -> $tool"
    tools_report="$tools_report$name|linked|$dest
"
  else
    # Removed first: cp writes THROUGH a link, so over a link into this
    # checkout it would copy the build onto itself, and over a dangling one
    # into wherever that pointed.
    run rm -f "$dest"
    run cp "$tool" "$dest"
    run chmod +x "$dest"
    say copied "$dest"
    tools_report="$tools_report$name|copied|$dest
"
  fi
  record "tool$TAB$dest"
done
[ "$found_tool" = 1 ] || echo "warning: no executables found in $SRC/bin" >&2

# ----------------------------------------------------------------- profiles ---
# Organisation profiles are configuration, not part of the binary (#258): a
# checkout's profiles/ is installed through `antler profile import`, so the
# validation, the "declares its own name" rule and the refusal to replace an
# installed profile live in one place. Copy-if-absent: an installed profile is
# the user's, and --force is what replaces it, as it does a config file.
# Before the organisation plugins below, which read the profiles' roots.
profile_files=("$SRC"/profiles/*.json)
if [ "${#profile_files[@]}" -eq 0 ]; then
  :
elif [ ! -x "$SRC/bin/antler" ]; then
  say skipped "profiles -- bin/antler is not built (./dev/build-go.sh), so nothing can install them"
else
  profile_mode=--if-absent
  [ "$FORCE" = 1 ] && profile_mode=--force
  if [ "$DRY_RUN" = 1 ]; then
    say would "antler profile import $profile_mode ${profile_files[*]#$SRC/}"
  else
    "$SRC/bin/antler" profile import "$profile_mode" "${profile_files[@]}" |
      while IFS= read -r line; do say profile "$line"; done
  fi
fi

# ------------------------------------------------------------------- skills ---
# Copied, not linked: agent harnesses discover skills by walking the directory,
# so editing a skill needs another ./install.sh to take effect.
#
# A manifest records what WE installed, so a skill that is renamed or removed
# here is removed there too. Without it a rename leaves both names on disk with
# overlapping trigger descriptions, and an agent picks whichever it reads first
# -- worse than either version alone. The manifest is what makes that removal
# safe: skills installed from anywhere else are not in it and are never touched.
# It is named for the plugin.
#
# The same list decides what is replaced. A skill of the same name the
# manifest does not list is somebody's own -- `reviewing-a-pull-request` is a
# generic name -- and stays as it is, said, with antler's not installed
# beside it: two skills of one name is the failure the manifest exists for.
skills_copied=0
skills_left=""
if [ "$WITH_SKILLS" = 1 ]; then
  run mkdir -p "$SKILLS_DIR"
  installed=""
  for skill in "$SRC"/skills/*/; do
    name="$(basename "$skill")"
    if { [ -e "$SKILLS_DIR/$name" ] || [ -L "$SKILLS_DIR/$name" ]; } && ! manifest_lists "$name"; then
      say skipped "$SKILLS_DIR/$name/  (not in antler's skills manifest, so it stays and antler's $name is not installed; move it aside and run ./install.sh again to install antler's)"
      skills_left="${skills_left:+$skills_left, }$name"
      continue
    fi
    run rm -rf "$SKILLS_DIR/$name"
    run cp -R "$skill" "$SKILLS_DIR/$name"
    say copied "$SKILLS_DIR/$name/"
    skills_copied=$((skills_copied + 1))
    installed="$installed$name
"
  done
  # Anything this repo installed before and no longer ships.
  previous="$MANIFEST"
  if [ -f "$previous" ]; then
    while IFS= read -r was; do
      manifest_lists "$was" || continue
      case "
$installed" in
        *"
$was
"*) continue ;;
      esac
      [ -d "$SKILLS_DIR/$was" ] || continue
      run rm -rf "$SKILLS_DIR/$was"
      say removed "$SKILLS_DIR/$was/  (no longer in the checkout)"
    done < "$previous"
  fi
  if [ "$DRY_RUN" = 1 ]; then
    say recorded "$MANIFEST  ($(printf '%s' "$installed" | grep -c .) skills)"
  else
    printf '%s' "$installed" > "$MANIFEST"
  fi
fi

# ----------------------------------------------------- organisation plugins ---
# See org_roots above for why local scope, and why the claude CLI writes it.
#
# NOT gated on --no-skills, which skips only the copy into $SKILLS_DIR above.
# The README's plugin route is `./install.sh --no-skills`: the plugin supplies
# the tool and process skills there, and it is exactly the route on which an
# organisation's skills would otherwise never reach its clones.
if ! command -v claude >/dev/null 2>&1; then
  say skipped "organisation plugins -- no claude CLI on PATH"
elif ! command -v python3 >/dev/null 2>&1; then
  say skipped "organisation plugins -- no python3 to read the profile's roots with"
elif [ ! -x "$SRC/bin/antler" ]; then
  say skipped "organisation plugins -- bin/antler is not built, so the profile's roots are unknown"
else
  marketplace_hint="is the marketplace added?  claude plugin marketplace add $SRC"
  # The marketplace has to be re-read before it can offer a plugin it did not
  # list before, and an installed plugin is a COPY in the plugin cache, so the
  # skills that left skills/ stay loaded until it is refreshed. A plugin that
  # was never installed has nothing to refresh -- asking would only print a
  # failure on every run of the install.sh route.
  CLAUDE_HINT="$marketplace_hint" claude_in "$SRC" plugin marketplace update "$MARKETPLACE" || true
  if [ "$(root_plugin_installed)" = no ]; then
    say skipped "plugin update $MARKETPLACE@$MARKETPLACE  (not installed as a plugin)"
  else
    claude_in "$SRC" plugin update "$MARKETPLACE@$MARKETPLACE" || true
  fi
  # Each pack is a marketplace of its own, added or re-read before the loop
  # below can install a plugin from it. Removing one waits until after that
  # loop, which uninstalls the plugins it offered first.
  pack_removals=()
  while IFS='|' read -r verb dir name; do
    case "$verb" in
      add)
        if claude_in "$SRC" plugin marketplace add "$dir" && [ "$DRY_RUN" = 0 ]; then
          say added "marketplace $name  ($dir)"
          record "marketplace$TAB$name$TAB$dir"
        fi
        ;;
      update) claude_in "$SRC" plugin marketplace update "$name" || true ;;
      conflict)
        say warning "pack $name is not registered: Claude Code already knows a marketplace $name that is not $dir"
        say ""      "  its plugins are not enabled anywhere until that one goes:  claude plugin marketplace remove $name"
        ;;
      unknown)
        say warning "pack $name is not registered: Claude Code's known_marketplaces.json cannot be read, so whether it already knows marketplace $name cannot be told"
        say ""      "  run ./install.sh again once claude can read it; ./doctor.sh says the same"
        ;;
      remove) pack_removals+=("$name") ;;
    esac
  done < <(pack_marketplaces)
  while IFS= read -r pid; do
    [ -n "$pid" ] || continue
    if claude_in "$SRC" plugin disable "$pid" --scope user && [ "$DRY_RUN" = 0 ]; then
      say disabled "$pid at user scope -- it loads only in its own clones"
      record "disabled$TAB$pid"
    fi
  done < <(org_plugins_on_at_user_scope)
  while IFS='|' read -r pid root top state old; do
    where="$root"
    [ -z "$top" ] || [ "$top" = "$root" ] || where="$root  (repository $top)"
    for id in $old; do
      if claude_in "$top" plugin uninstall "$id" --scope local && [ "$DRY_RUN" = 0 ]; then
        if [ -n "$pid" ]; then
          say removed "$id in $where  ($pid replaces it)"
        else
          say removed "$id in $where  (its pack is no longer installed)"
        fi
      fi
    done
    case "$state" in
      enabled) say kept    "$pid in $where" ;;
      committed) say kept  "$pid in $where  (committed in .claude/settings.json)" ;;
      missing) say skipped "$pid in $root  (not on this machine)" ;;
      not-git) say skipped "$pid in $root  (not a git repository)" ;;
      unsafe)  say skipped "$root  (a project root or pinned clone whose path holds a | or a control character, shown replaced)" ;;
      unresolved) say skipped "$pid in $root  (organisation ${pid#org-} does not resolve -- antler context --list says why)" ;;
      undeclared) say skipped "$pid in $root  (no installed profile declares organisation ${pid#org-})" ;;
      unshipped) say skipped "$pid in $root  (organisation ${pid#org-} is a pack's, and its pack ships no $pid or cannot be read now -- antler pack list says; this checkout's is never used for it)" ;;
      oldantler) say skipped "organisation plugins  (bin/antler predates this checkout's scripts and names none; rebuild with ./dev/build-go.sh)" ;;
      setaside) say skipped "$pid in $where  (enabled for a pack project that is set aside -- antler context --list says why; ./install.sh --uninstall removes it)" ;;
      leftover)
        case "$pid" in
          project-*) say skipped "$pid in $where  (no project this clone belongs to names it; doctor.sh says how to remove it)" ;;
          *) say skipped "$pid in $where  (nothing this clone resolves to binds it; doctor.sh says how to remove it)" ;;
        esac
        ;;
      todo)
        if CLAUDE_HINT="$marketplace_hint" claude_in "$top" plugin install "$pid" --scope local &&
           [ "$DRY_RUN" = 0 ]; then
          say enabled "$pid in $where  (local scope)"
        fi
        ;;
    esac
  done < <(org_roots)
  for name in ${pack_removals[@]+"${pack_removals[@]}"}; do
    if claude_in "$SRC" plugin marketplace remove "$name" && [ "$DRY_RUN" = 0 ]; then
      say removed "marketplace $name  (its pack is no longer installed)"
      unrecord "marketplace$TAB$name$TAB"
    fi
  done
fi

# -------------------------------------------------------------------- hooks ---
# Symlinked like the tools rather than copied like the skills: a harness runs a
# hook by the path in its settings, so a link takes an edit straight through,
# and doctor.sh can check that the installed name still resolves back into this
# checkout instead of into an older one.
#
# Wiring it into the harness's settings is NOT done here. That file is the
# user's, an agent session may be reading it at this moment, and a hook that
# appears without being asked for is how a toolchain loses trust. doctor.sh
# reports whether it is wired and prints the snippet.
#
# Whatever is already at a hook's name is replaced only when it is antler's
# (place_or_keep): a hand-written guard of the same name is somebody's own.
guard_left=""
if [ "$WITH_HOOKS" = 1 ]; then
  for hook in "$SRC"/hooks/*; do
    [ -f "$hook" ] || continue
    name="$(basename "$hook")"
    dest="$HOOKS_DIR/$name"
    if ! place_or_keep hook "$dest" "$hook"; then
      [ "$name" = antler-write-guard ] && guard_left="$dest"
      continue
    fi
    run mkdir -p "$HOOKS_DIR"
    run chmod +x "$hook"
    if [ "$MODE" = link ]; then
      run ln -sfn "$hook" "$dest"
      say linked "$dest -> $hook"
    else
      # Removed first, as a tool is: cp writes THROUGH a link, so over a link
      # into this checkout it would copy the hook onto itself, and cp refuses.
      run rm -f "$dest"
      run cp "$hook" "$dest"
      run chmod +x "$dest"
      say copied "$dest"
    fi
    record_placed hook "$dest"
  done
fi

# -------------------------------------------------------------- completions ---
# Generated from the binary's own cobra command tree by dev/gen-completions.py
# and committed, so installing here needs no Python.
if [ "$WITH_COMPLETIONS" = 1 ]; then
  for comp in "$SRC"/completions/*.*; do
    shell="${comp##*.}"
    dest="$(comp_dest "$(basename "${comp%.*}")" "$shell")"
    [ -n "$dest" ] || continue
    if ! wants_shell "$shell"; then
      # A shell dropped from the list loses what an earlier run installed, or
      # doctor.sh keeps warning about a completion nobody asked for. Only our
      # own goes (placed_is_ours): one the record lists, a symlink into this
      # checkout, or a --copy still identical to it. A file somebody else put
      # there, or edited since an install from before the record, stays.
      if { [ -e "$dest" ] || [ -L "$dest" ]; } && placed_is_ours completion "$dest" "$comp"; then
        run rm -f "$dest"
        say removed "$dest (not in --shells)"
        unrecord "completion$TAB$dest$TAB"
      fi
      continue
    fi
    # Another package's completion of the same name stays, as a hook does.
    place_or_keep completion "$dest" "$comp" || continue
    run mkdir -p "$(dirname "$dest")"
    if [ "$MODE" = link ]; then
      run ln -sfn "$comp" "$dest"
      say linked "$dest -> $comp"
    else
      # Removed first, for the hooks' reason above.
      run rm -f "$dest"
      run cp "$comp" "$dest"
      say copied "$dest"
    fi
    record_placed completion "$dest"
  done
fi

# ------------------------------------------------------------------ configs ---
for example in "$SRC"/config/*/config.example.json; do
  tool="$(basename "$(dirname "$example")")"
  dest="$CONFIG_HOME/$tool/config.json"
  run mkdir -p "$CONFIG_HOME/$tool"
  if [ -f "$dest" ] && [ "$FORCE" = 0 ]; then
    say kept "$dest (already present; --force to replace)"
  else
    run cp "$example" "$dest"
    say wrote "$dest"
  fi
done

# ------------------------------------------------------------------- verify ---
echo
if [ "$DRY_RUN" = 1 ]; then
  echo "Dry run: nothing changed."
  exit 0
fi

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *)
    echo "WARNING: $BIN_DIR is not on your PATH. Add this to ~/.zshrc:"
    echo "    export PATH=\"\$HOME/.local/bin:\$PATH\""
    echo
    ;;
esac

# fish finds its completions on its own; zsh only looks where fpath points.
if [ "$WITH_COMPLETIONS" = 1 ] && wants_shell zsh && command -v zsh >/dev/null 2>&1; then
  if ! zsh -c 'print -l $fpath' 2>/dev/null | grep -qxF "$ZSH_COMP_DIR"; then
    echo "NOTE: zsh completions installed, but $ZSH_COMP_DIR is not on your fpath."
    echo "      Add this to ~/.zshrc, above the compinit line:"
    echo "          fpath=($ZSH_COMP_DIR \$fpath)"
    echo
  fi
fi

# ------------------------------------------------------------ what is active ---
# One short block, before doctor.sh's longer report, saying what this run left
# active and what it did not (H3). Above all the write guard: this script links
# it and never wires it -- settings.json is the person's, see the hooks
# section -- so "installed" is not "armed", and without saying so a person
# reads the one as the other. Armed is settings.json running it, or the plugin
# installed and not disabled; the write queue is a mod only the plugin brings.
plugin_on=no
case "$(root_plugin_installed)" in
  yes)
    case "$(user_scope_enabled "$MARKETPLACE@$MARKETPLACE")" in
      false) plugin_on=no ;;
      unknown) plugin_on=unknown ;;
      *) plugin_on=yes ;;
    esac ;;
  unknown) plugin_on=unknown ;;
esac
active() { printf '  %-12s %s\n' "$1" "$2"; }
more() { printf '  %-12s   %s\n' "" "$1"; }
plugin_route="claude plugin marketplace add $SRC && claude plugin install $MARKETPLACE"
echo "What is active now:"
if [ -z "$tools_report" ]; then
  active antler "NOT installed: bin/antler is not built (./dev/build-go.sh, then ./install.sh)"
fi
while IFS='|' read -r name how dest; do
  case "$how" in
    linked) active "$name" "linked into $BIN_DIR" ;;
    copied) active "$name" "copied into $BIN_DIR" ;;
    left)   active "$name" "NOT installed: $dest is not antler's to replace (see above)" ;;
  esac
done <<EOF_TOOLS
$tools_report
EOF_TOOLS
if [ "$WITH_COMPLETIONS" = 1 ]; then
  active completions "$(printf '%s' "$SHELLS" | sed 's/,/, /g')"
else
  active completions "skipped (--no-completions)"
fi
if [ "$WITH_SKILLS" = 0 ]; then
  if [ "$plugin_on" = yes ]; then
    active skills "skipped (--no-skills); the plugin brings them"
  else
    active skills "skipped (--no-skills)"
  fi
else
  # Built apart: an apostrophe inside "${x:+...}" opens a quote in bash.
  left=""
  [ -z "$skills_left" ] || left="; left alone, not antler's: $skills_left"
  active skills "$skills_copied copied into $SKILLS_DIR$left"
fi
if [ -z "$guard_left" ] && settings_run_hook antler-write-guard; then
  active "write guard" "armed: $SETTINGS runs it"
elif [ "$plugin_on" = yes ]; then
  active "write guard" "armed by the plugin"
elif [ -n "$guard_left" ]; then
  # What runs under that name is not antler's, so nothing says the guard runs.
  active "write guard" "NOT installed: $guard_left is not antler's to replace (see above)"
  more "install the plugin, which arms its own: $plugin_route"
elif [ "$plugin_on" = unknown ]; then
  active "write guard" "linked; whether the plugin arms it cannot be read from Claude Code's bookkeeping -- ./doctor.sh says more"
elif [ "$WITH_HOOKS" = 1 ]; then
  active "write guard" "linked, NOT armed -- wire it into $SETTINGS, under \"hooks\":"
  snippet="$(python3 -c "$HOOK_SNIPPET_PY" "$SRC/.claude-plugin/hooks.json" antler-write-guard \
    "$(hook_command antler-write-guard)" 2>/dev/null)" || snippet=""
  if [ -n "$snippet" ]; then
    while IFS= read -r l; do more "  $l"; done <<EOF_SNIPPET
$snippet
EOF_SNIPPET
  else
    more "  (under each event .claude-plugin/hooks.json runs it on)"
  fi
  more "or install the plugin, which arms it: $plugin_route"
else
  active "write guard" "NOT armed (--no-hooks) -- install the plugin, which arms it:"
  more "$plugin_route"
fi
case "$plugin_on" in
  yes) active "write queue" "the plugin's, active with it" ;;
  *)   active "write queue" "plugin only -- not part of this install" ;;
esac
echo

exec "$SRC/doctor.sh"
