"""A throwaway machine for install.sh and doctor.sh.

install.sh copies and links into $HOME and six override directories, and ends
by exec'ing doctor.sh, whose host probes need the network. So the scripts run
against a COPY of their inputs in a temporary directory: a stub doctor.sh
unless the test is about doctor, a stub bin/antler answering `context --list
--json`, and a stub `claude` first on PATH that records every call and plays
the one part of Claude Code's behaviour the scripts read back -- enabledPlugins
in a settings file. Every ANTLER_* override is set: without them a sandboxed run
still repoints the real shell completions and write guard.

The environment is built from nothing rather than from os.environ, so no
variable of the machine running the suite (a real CLAUDE_SETTINGS, ANTLER_CACHE,
XDG_STATE_HOME) reaches the scripts, and PATH is the system directories alone
-- which is also what makes `claude=False` mean "no claude CLI at all". That is
checked rather than assumed, because a real `claude` found there would be the
user's live Claude Code being driven by a test.
"""
import json
import os
import shutil
import subprocess
import tempfile

from _load import ROOT

SYSTEM_PATH = "/usr/bin:/bin:/usr/sbin:/sbin"

# The organisation the sandbox ships a plugin for. Invented rather than copied
# from plugins/: what the scripts do with an organisation's plugin does not
# depend on which organisation it is, and a test naming a real one would be
# one more place a company's name has to live.
ORG = "acme"
ORG_PLUGIN_DIR = "org-" + ORG
ORG_SKILLS = ("org-acme", "acme-notes")

# The six install.sh destination overrides, each pointed into the sandbox HOME.
DESTINATIONS = (
    ("ANTLER_BIN_DIR", ".local/bin"),
    ("ANTLER_SKILLS_DIR", ".claude/skills"),
    ("ANTLER_HOOKS_DIR", ".claude/hooks"),
    ("ANTLER_BASH_COMP_DIR", "comp/bash"),
    ("ANTLER_ZSH_COMP_DIR", "comp/zsh"),
    ("ANTLER_FISH_COMP_DIR", "comp/fish"),
)

STUB_CLAUDE = r'''#!/usr/bin/env python3
import json, os, sys
home = os.environ["HOME"]
with open(os.environ["STUB_CLAUDE_LOG"], "a") as f:
    f.write(json.dumps([os.getcwd(), sys.argv[1:]]) + "\n")
args = sys.argv[1:]
# STUB_CLAUDE_FAIL="plugin install" makes every call starting with those words
# fail, the way the real CLI does when the marketplace was never added.
fail = os.environ.get("STUB_CLAUDE_FAIL", "").split()
if fail and args[:len(fail)] == fail:
    sys.exit(1)
def scope():
    return args[args.index("--scope") + 1] if "--scope" in args else "user"
def path():
    if scope() == "local":
        return os.path.join(os.getcwd(), ".claude", "settings.local.json")
    return os.path.join(home, ".claude", "settings.json")
def edit(fn):
    p = path()
    doc = json.load(open(p)) if os.path.exists(p) else {}
    fn(doc.setdefault("enabledPlugins", {}))
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "w") as f:
        json.dump(doc, f)
if args[:2] == ["plugin", "install"]:
    edit(lambda e: e.__setitem__(args[2], True))
elif args[:2] == ["plugin", "uninstall"]:
    edit(lambda e: e.pop(args[2], None))
elif args[:2] == ["plugin", "disable"]:
    edit(lambda e: e.__setitem__(args[2], False))
'''

STUB_ANTLER = r'''#!/usr/bin/env python3
import json, os, sys
with open(os.environ["STUB_ANTLER_LOG"], "a") as f:
    f.write(json.dumps(sys.argv[1:]) + "\n")
if sys.argv[1:4] == ["context", "--list", "--json"]:
    sys.stdout.write(open(os.environ["STUB_ANTLER_CONTEXT"]).read())
elif sys.argv[1:4] == ["pack", "list", "--json"]:
    json.dump(json.load(open(os.environ["STUB_ANTLER_CONTEXT"])).get("packs", []), sys.stdout)
elif sys.argv[1:3] == ["profile", "import"]:
    for p in sys.argv[4:]:
        print("installed %s" % os.path.basename(p))
'''

# git, first on the stub PATH: a fetch is recorded -- with the environment the
# unattended rules set -- and never reaches a network; anything else is the
# real git. STUB_GIT_FETCH_FAIL makes every fetch fail with that stderr line.
STUB_GIT = r'''#!/bin/sh
case " $* " in
  *" fetch "*) exec python3 -c '
import json, os, sys
with open(os.environ["STUB_GIT_LOG"], "a") as f:
    f.write(json.dumps({"argv": sys.argv[1:], "env": {k: os.environ.get(k) for k in
        ("GIT_TERMINAL_PROMPT", "GIT_SSH_COMMAND", "GIT_ALLOW_PROTOCOL")}}) + "\n")
fail = os.environ.get("STUB_GIT_FETCH_FAIL", "")
if fail:
    sys.stderr.write(fail + "\nsecond line\n")
    sys.exit(128)
' "$@" ;;
esac
exec @REAL_GIT@ "$@"
'''


class Sandbox:
    def __init__(self, real_doctor=False):
        self.real_doctor = real_doctor

    def __enter__(self):
        for d in SYSTEM_PATH.split(os.pathsep):
            if os.path.exists(os.path.join(d, "claude")):
                raise RuntimeError("a real claude is on the sandbox's system PATH (%s); "
                                   "refusing to run install.sh against it" % d)
        # realpath: on macOS the temporary directory is under /var, a symlink to
        # /private/var, and the stub claude records os.getcwd(), which is resolved.
        self.tmp = os.path.realpath(tempfile.mkdtemp(prefix="dbt-sandbox-"))
        self.home = os.path.join(self.tmp, "home")
        self.src = os.path.join(self.tmp, "src")
        self.stubs = os.path.join(self.tmp, "stubs")
        self.log = os.path.join(self.tmp, "claude.log")
        self.antler_log = os.path.join(self.tmp, "antler.log")
        self.context = os.path.join(self.tmp, "context.json")
        self.settings = os.path.join(self.home, ".claude", "settings.json")
        self.plugins_dir = os.path.join(self.home, ".claude", "plugins")
        self.fail = ""
        os.makedirs(self.home)
        os.makedirs(self.stubs)
        os.makedirs(self.src)
        for name in ("install.sh", "doctor.sh"):
            shutil.copy2(os.path.join(ROOT, name), os.path.join(self.src, name))
        for d in ("skills", "hooks", "completions", "config", ".claude-plugin"):
            if os.path.isdir(os.path.join(ROOT, d)):
                shutil.copytree(os.path.join(ROOT, d), os.path.join(self.src, d),
                                ignore=shutil.ignore_patterns("__pycache__"))
        self._org_plugin()
        if not self.real_doctor:
            self._write(os.path.join(self.src, "doctor.sh"), "#!/bin/sh\nexit 0\n")
        os.makedirs(os.path.join(self.src, "bin"), exist_ok=True)
        self._write(os.path.join(self.src, "bin", "antler"), STUB_ANTLER)
        self._write(os.path.join(self.stubs, "claude"), STUB_CLAUDE)
        real_git = shutil.which("git", path=SYSTEM_PATH)
        if real_git:
            self._write(os.path.join(self.stubs, "git"), STUB_GIT.replace("@REAL_GIT@", real_git))
        self.git_log = os.path.join(self.tmp, "git.log")
        self.git_fetch_fail = ""
        self.extra_env = {}
        self.context_doc = {"profiles": [], "sources": [], "organisations": [],
                            "projects": [], "warnings": [], "markers": [], "packs": []}
        self._write_context()
        open(self.log, "w").close()
        open(self.antler_log, "w").close()
        open(self.git_log, "w").close()
        return self

    def _org_plugin(self):
        root = os.path.join(self.src, "plugins", ORG_PLUGIN_DIR)
        os.makedirs(os.path.join(root, ".claude-plugin"))
        with open(os.path.join(root, ".claude-plugin", "plugin.json"), "w") as f:
            json.dump({"name": ORG_PLUGIN_DIR, "version": "0.0.0"}, f)
        for name in ORG_SKILLS:
            os.makedirs(os.path.join(root, "skills", name))
            with open(os.path.join(root, "skills", name, "SKILL.md"), "w") as f:
                f.write("---\nname: %s\ndescription: a sandbox skill\n---\n" % name)

    @staticmethod
    def _write(path, body):
        with open(path, "w") as f:
            f.write(body)
        os.chmod(path, 0o755)

    def __exit__(self, *exc):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def add_root(self, rel, git=True):
        path = os.path.join(self.home, rel)
        os.makedirs(path)
        if git:
            self.git("init", "-q", path)
        return path

    def git(self, *args):
        """Run git with the sandbox environment, so no user config is read."""
        subprocess.run(["git", *args], check=True, env=self.env(), capture_output=True)

    def commit(self, root, *paths):
        """Commit these paths, relative to the repository at `root`. -f because a
        marker is normally excluded, and committing one anyway is the point."""
        self.git("-C", root, "add", "-f", "--", *paths)
        self.git("-C", root, "commit", "-q", "-m", "commit " + " ".join(paths))

    def add_worktree(self, main, rel):
        """A linked worktree of the repository at `main`, at $HOME/<rel>."""
        path = os.path.join(self.home, rel)
        self.git("-C", main, "commit", "-q", "--allow-empty", "-m", "base")
        self.git("-C", main, "worktree", "add", "-q", "-b", os.path.basename(rel), path)
        return path

    def set_installed_plugins(self, plugins):
        """What Claude Code's installed_plugins.json lists, keyed <name>@<marketplace>."""
        os.makedirs(self.plugins_dir, exist_ok=True)
        with open(os.path.join(self.plugins_dir, "installed_plugins.json"), "w") as f:
            json.dump({"version": 2, "plugins": plugins}, f)

    def add_profiles(self, *names):
        """profiles/<name>.json in the sandbox's checkout."""
        d = os.path.join(self.src, "profiles")
        os.makedirs(d, exist_ok=True)
        for n in names:
            with open(os.path.join(d, n + ".json"), "w") as f:
                json.dump({"schema": 3, "name": n}, f)

    def antler_calls(self):
        with open(self.antler_log) as f:
            return [json.loads(line) for line in f if line.strip()]

    def _write_context(self):
        with open(self.context, "w") as f:
            json.dump(self._with_plugins(), f)

    # A real antler names, per organisation, where its plugin comes from
    # (organisations[].plugin), and the scripts enable nothing without it.
    # So the context handed to the stub carries what antler emits for the
    # plain setups these tests fabricate -- when a test lists no
    # organisations, a row for each one a project or a pin names (a test
    # that lists some is saying which are declared), and on every row
    # without one, the marketplace of the first pack row by name listing
    # org-<org>, else "checkout" -- unless a test sets plugin on a row
    # itself, or turns this off to stand for an antler from before the key.
    # tests/test_install_pack_projects.py grades the real binary's own answer.
    antler_emits_plugin = True

    def _with_plugins(self):
        doc = json.loads(json.dumps(self.context_doc))
        if not self.antler_emits_plugin:
            return doc
        rows = doc.setdefault("organisations", [])
        if not rows:
            named = set()
            for p in list(doc.get("projects") or []) + list(doc.get("markers") or []):
                o = p.get("organisation") if isinstance(p, dict) else None
                if isinstance(o, str) and o and o not in named:
                    named.add(o)
                    rows.append({"name": o})
        packs = sorted((r for r in doc.get("packs") or [] if isinstance(r, dict) and r.get("name")),
                       key=lambda r: r["name"])
        for r in rows if isinstance(rows, list) else []:
            if not isinstance(r, dict) or "plugin" in r or not isinstance(r.get("name"), str):
                continue
            r["plugin"] = "checkout"
            for p in packs:
                if p.get("marketplace") and "org-%s" % r.get("name") in (p.get("plugins") or []):
                    r["plugin"] = {"marketplace": p["marketplace"]}
                    break
        return doc

    def set_projects(self, projects):
        self.context_doc["projects"] = projects
        self._write_context()

    def set_organisations(self, rows):
        """What context --list --json reports under organisations: name, roles, origin, trace, extends, lineage."""
        self.context_doc["organisations"] = rows
        self._write_context()

    def add_org_plugin(self, org):
        """plugins/org-<org>/ in the sandbox's checkout, like the default ORG's."""
        root = os.path.join(self.src, "plugins", "org-" + org, ".claude-plugin")
        os.makedirs(root, exist_ok=True)
        with open(os.path.join(root, "plugin.json"), "w") as f:
            json.dump({"name": "org-" + org, "version": "0.0.0"}, f)

    def set_markers(self, markers):
        """The clones `antler context --init` pinned, as context --list --json lists them."""
        self.context_doc["markers"] = markers
        self._write_context()

    def set_warnings(self, warnings):
        """What context --list --json reports under warnings: ignored profile keys and the like."""
        self.context_doc["warnings"] = warnings
        self._write_context()

    def set_packs(self, rows):
        """The rows context --list --json (and pack list --json) report under packs."""
        self.context_doc["packs"] = rows
        self._write_context()

    def packs_dir(self):
        return os.path.join(self.home, ".config", "antler", "packs")

    def add_pack_plugin(self, pack, plugin):
        """packs/<pack>/plugins/<plugin>/ with its plugin.json; answers the pack's directory."""
        d = os.path.join(self.packs_dir(), pack)
        p = os.path.join(d, "plugins", plugin, ".claude-plugin")
        os.makedirs(p, exist_ok=True)
        with open(os.path.join(p, "plugin.json"), "w") as f:
            json.dump({"name": plugin, "version": "1.0.0"}, f)
        return d

    def set_known_marketplaces(self, d):
        """What Claude Code's known_marketplaces.json lists, keyed by marketplace name."""
        os.makedirs(self.plugins_dir, exist_ok=True)
        with open(os.path.join(self.plugins_dir, "known_marketplaces.json"), "w") as f:
            json.dump(d, f)

    def fetches(self):
        """Every git fetch the scripts ran, as {"argv": [...], "env": {...}}."""
        with open(self.git_log) as f:
            return [json.loads(line) for line in f if line.strip()]

    def env(self, claude=True):
        e = {
            "HOME": self.home,
            "PATH": (self.stubs + os.pathsep if claude else "") + SYSTEM_PATH,
            "STUB_CLAUDE_LOG": self.log,
            "STUB_ANTLER_CONTEXT": self.context,
            "STUB_ANTLER_LOG": self.antler_log,
            "XDG_CONFIG_HOME": os.path.join(self.home, ".config"),
            "XDG_DATA_HOME": os.path.join(self.home, ".local", "share"),
            "XDG_STATE_HOME": os.path.join(self.home, ".local", "state"),
            "CLAUDE_SETTINGS": self.settings,
            "CLAUDE_PLUGINS_DIR": self.plugins_dir,
            "STUB_CLAUDE_FAIL": self.fail,
            "STUB_GIT_LOG": self.git_log,
            "STUB_GIT_FETCH_FAIL": self.git_fetch_fail,
            # No system or user git config: a sandbox git must not read the
            # machine's global excludes, which is exactly what doctor checks.
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.path.join(self.home, ".gitconfig"),
            # add_worktree commits, and there is no user config to name anyone.
            "GIT_AUTHOR_NAME": "sandbox", "GIT_AUTHOR_EMAIL": "sandbox@example.invalid",
            "GIT_COMMITTER_NAME": "sandbox", "GIT_COMMITTER_EMAIL": "sandbox@example.invalid",
        }
        for var, rel in DESTINATIONS:
            e[var] = os.path.join(self.home, rel)
        e.update(self.extra_env)
        return e

    def run(self, script, *args, claude=True):
        return subprocess.run([os.path.join(self.src, script), *args], env=self.env(claude),
                              capture_output=True, text=True, timeout=120)

    def calls(self):
        with open(self.log) as f:
            return [tuple(json.loads(line)) for line in f if line.strip()]
