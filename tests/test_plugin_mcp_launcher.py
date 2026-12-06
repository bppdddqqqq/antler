"""The plugin's MCP server launcher, .claude-plugin/antler-mcp (I1).

`.claude-plugin/mcp.json` ran a bare `antler`, which is PATH and nothing else:
a plugin whose binary sat only in its own bin/ had no MCP server, and one
installed from a git URL, whose bin/ is empty (bin/antler is gitignored), had
none and no word of why. The launcher resolves antler the way the write
guard's front and the write queue do -- $ANTLER_WRITE_GUARD_BIN, then PATH,
then the plugin's own bin/antler -- execs `antler mcp` with the first, and with
none says on stderr what to install, exiting 127.

Every case runs the launcher as a process, from a copy of the plugin's layout,
with a PATH built for the case. Each stand-in antler prints which one it is and
the arguments it was given, so the case reads which one ran.
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest

from _load import ROOT

LAUNCHER = os.path.join(ROOT, ".claude-plugin", "antler-mcp")

# What the launcher may run besides shell builtins and antler.
TOOLS = ("dirname",)

SHELLS = [s for s in (
    [shutil.which("dash")] if shutil.which("dash") else None,
    [shutil.which("bash"), "--posix"] if shutil.which("bash") else None,
    [shutil.which("zsh"), "--emulate", "sh"] if shutil.which("zsh") else None,
) if s]


def stand_in(name):
    """An antler that says which one it is and what it was asked."""
    return "#!/bin/sh\necho %s \"$@\"\n" % name


class LauncherCase(unittest.TestCase):
    def setUp(self):
        self.tmp = os.path.realpath(tempfile.mkdtemp(prefix="mcp-launcher-"))
        self.addCleanup(shutil.rmtree, self.tmp)
        # The plugin as Claude Code holds it: the launcher in .claude-plugin/,
        # beside the manifests, and bin/ beside that.
        self.root = os.path.join(self.tmp, "plugin")
        os.makedirs(os.path.join(self.root, ".claude-plugin"))
        os.makedirs(os.path.join(self.root, "bin"))
        self.launcher = os.path.join(self.root, ".claude-plugin", "antler-mcp")
        shutil.copy2(LAUNCHER, self.launcher)
        self.path = self.bin_dir("path")

    def bin_dir(self, name, antler=None):
        d = os.path.join(self.tmp, name)
        os.makedirs(d)
        for tool in TOOLS:
            found = shutil.which(tool)
            self.assertIsNotNone(found, "%s is not on this machine's PATH" % tool)
            os.symlink(found, os.path.join(d, tool))
        if antler is not None:
            self.plant(os.path.join(d, "antler"), antler)
        return d

    def plant(self, path, text, mode=0o755):
        with open(path, "w") as f:
            f.write(text)
        os.chmod(path, mode)
        return path

    def in_plugin(self, text=None):
        return self.plant(os.path.join(self.root, "bin", "antler"), text or stand_in("plugin"))

    def launch(self, path=None, env=None, shell=()):
        full = {"PATH": path or self.path, "HOME": self.tmp}
        full.update(env or {})
        return subprocess.run(list(shell) + [self.launcher, "--extra"], capture_output=True,
                              text=True, env=full, timeout=30, stdin=subprocess.DEVNULL)


class TheLauncherRunsTheAntlerTheGuardWouldAsk(LauncherCase):
    def test_the_antler_on_path_runs_mcp(self):
        path = self.bin_dir("withantler", stand_in("path"))
        self.in_plugin()
        r = self.launch(path)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "path mcp --extra\n")

    def test_with_none_on_path_the_plugins_own_runs(self):
        self.in_plugin()
        r = self.launch()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "plugin mcp --extra\n")

    def test_the_override_comes_first(self):
        path = self.bin_dir("withantler", stand_in("path"))
        override = self.plant(os.path.join(self.tmp, "mine"), stand_in("override"))
        r = self.launch(path, env={"ANTLER_WRITE_GUARD_BIN": override})
        self.assertEqual(r.stdout, "override mcp --extra\n", r.stderr)

    def test_an_override_that_cannot_run_is_passed_over(self):
        path = self.bin_dir("withantler", stand_in("path"))
        for override in (os.path.join(self.tmp, "absent"), "",
                         self.plant(os.path.join(self.tmp, "notexec"), stand_in("x"), mode=0o644)):
            with self.subTest(override=override):
                r = self.launch(path, env={"ANTLER_WRITE_GUARD_BIN": override})
                self.assertEqual(r.stdout, "path mcp --extra\n", r.stderr)

    def test_a_plugin_copy_that_is_not_executable_is_no_antler(self):
        self.in_plugin()
        os.chmod(os.path.join(self.root, "bin", "antler"), 0o644)
        r = self.launch()
        self.assertEqual(r.returncode, 127)

    def test_every_posix_shell_runs_it_the_same(self):
        self.in_plugin()
        for shell in SHELLS:
            with self.subTest(shell=shell[0]):
                r = self.launch(shell=shell)
                self.assertEqual(r.stdout, "plugin mcp --extra\n", r.stderr)


class WithNoAntlerItSaysWhatToInstall(LauncherCase):
    def test_none_found_exits_127_and_names_the_install_routes(self):
        r = self.launch()
        self.assertEqual(r.returncode, 127)
        self.assertEqual(r.stdout, "")
        for want in ("no antler", "PATH", os.path.join(self.root, "bin", "antler"),
                     "brew install bppdddqqqq/antler/antler", "release", "./dev/build-go.sh"):
            self.assertIn(want, r.stderr)


class TheManifestStartsTheLauncher(unittest.TestCase):
    def test_mcp_json_runs_the_launcher_from_the_plugin_root(self):
        with open(os.path.join(ROOT, ".claude-plugin", "mcp.json")) as f:
            server = json.load(f)["mcpServers"]["antler"]
        self.assertEqual(server["command"], "${CLAUDE_PLUGIN_ROOT}/.claude-plugin/antler-mcp")
        self.assertEqual(server.get("args", []), [])

    def test_the_launcher_is_executable(self):
        self.assertTrue(os.access(LAUNCHER, os.X_OK))


if __name__ == "__main__":
    unittest.main()
