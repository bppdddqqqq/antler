"""The write guard's POSIX front, hooks/antler-write-guard.

Claude Code runs a hook by its path, and treats a hook that exits with any
status but 0 or 2 as a non-blocking error: the call goes on to the ordinary
permission flow, where an allow rule such as `Bash(antler:*)` or an auto mode
runs `antler pr merge 1 --yes` with nobody asked. The front is what keeps the
guard's absence from being that: it asks `antler __guard` -- the override, then
PATH, then the plugin root, the next whenever one cannot answer -- and when none
answers it blocks (exit 2) every call that mentions antler and passes the rest.
It needs no Python: the guard is the binary.

Every case runs the front as a process -- through its shebang, or a shell named
for the case -- with a PATH built for the case: the four tools the front uses
and, where the case says, an antler. No python3 is ever on it.
"""
import json
import os
import shutil
import subprocess
import tempfile
import unittest

from _load import ROOT

FRONT = os.path.join(ROOT, "hooks", "antler-write-guard")
BINARY = os.path.join(ROOT, "bin", "antler")

# What the front runs besides shell builtins and antler. A PATH holding exactly
# these has no python3 and no antler on it.
TOOLS = ("cat", "sed", "tr", "grep")

# Stand-ins for a binary that is not a guard. Each must be blocked, never read
# as "no decision": an older antler refuses the unknown command, and a
# stand-in that exits 0 -- printing nothing, or its help -- says nothing that
# proves a guard answered.
CANNOT_ANSWER = "#!/bin/sh\necho 'antler: unknown command \"__guard\" for \"antler\"' >&2\nexit 1\n"
SILENT = "#!/bin/sh\ncat >/dev/null\nexit 0\n"
CHATTY = "#!/bin/sh\necho 'Usage: antler [command]'\nexit 0\n"


def payload(command=None, tool="Bash", tool_input=None, cwd="/work/repo"):
    """A PreToolUse payload, compact the way Claude Code serialises one."""
    if tool_input is None:
        tool_input = {"command": command, "description": "run it"}
    return json.dumps({
        "session_id": "0b8e1a52-0d4c-4b8e-9d2f-6c1f0e7a9b11",
        "transcript_path": os.path.join(cwd, ".transcript.jsonl"),
        "cwd": cwd,
        "permission_mode": "default",
        "hook_event_name": "PreToolUse",
        "tool_name": tool,
        "tool_input": tool_input,
        "tool_use_id": "toolu_01",
    }, separators=(",", ":"))


class FrontCase(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="guard-front-")
        self.addCleanup(shutil.rmtree, self.tmp)

    def bin_dir(self, name, antler=None, link=None):
        """A directory holding the front's tools, and an antler only if given:
        a script's text, or a path to link to."""
        d = os.path.join(self.tmp, name)
        os.makedirs(d)
        for tool in TOOLS:
            found = shutil.which(tool)
            self.assertIsNotNone(found, "%s is not on this machine's PATH" % tool)
            os.symlink(found, os.path.join(d, tool))
        if antler is not None:
            self.plant(os.path.join(d, "antler"), antler)
        if link is not None:
            os.symlink(link, os.path.join(d, "antler"))
        return d

    def plant(self, path, text):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(text)
        os.chmod(path, 0o755)
        return path

    def run_front(self, body, path, front=FRONT, args=(), env=None, shell=()):
        full = {"PATH": path, "HOME": self.tmp}
        full.update(env or {})
        return subprocess.run(list(shell) + [front] + list(args), input=body,
                              capture_output=True, text=True, env=full, timeout=60)


# Every POSIX shell this machine has, as each would run the front for /bin/sh:
# Debian's /bin/sh is dash, macOS's is bash (or whichever /private/var/select/sh
# names, zsh among the choices), so a construct one of them reads differently
# is a guard that fails open on somebody's machine. zsh is tried as itself too,
# for a settings.json that runs `zsh <hook>`.
SHELLS = [s for s in (
    [shutil.which("dash")] if shutil.which("dash") else None,
    [shutil.which("bash"), "--posix"] if shutil.which("bash") else None,
    [shutil.which("zsh"), "--emulate", "sh"] if shutil.which("zsh") else None,
    [shutil.which("zsh")] if shutil.which("zsh") else None,
) if s]


class TestWithoutAGuardThatAnswers(FrontCase):
    """No antler answers `antler __guard`: block what mentions antler, pass the
    rest."""

    def setUp(self):
        super().setUp()
        self.path = self.bin_dir("noantler")

    def assertBlocked(self, body, path=None, **kw):
        proc = self.run_front(body, path or self.path, **kw)
        self.assertEqual(proc.returncode, 2, proc.stderr)
        # Exit 2 is Claude Code's refusal, and stderr is what it shows the
        # agent: it has to say why, and what would end it.
        self.assertIn("antler __guard", proc.stderr)
        self.assertEqual(proc.stdout, "")
        return proc

    def assertPassed(self, body, path=None, **kw):
        proc = self.run_front(body, path or self.path, **kw)
        self.assertEqual((proc.returncode, proc.stdout, proc.stderr), (0, "", ""))

    def test_a_write_is_blocked(self):
        proc = self.assertBlocked(payload("antler pr merge 1 --yes"))
        self.assertIn("no antler", proc.stderr)

    def test_the_block_names_both_ways_to_lift_it(self):
        # M6: a build in a checkout and the plugin's own copy are lifted
        # differently, and a plugin-only install has no checkout to rebuild.
        proc = self.assertBlocked(payload("antler pr merge 1 --yes"))
        self.assertIn("./dev/build-go.sh", proc.stderr)
        self.assertIn("claude plugin update antler", proc.stderr)

    def test_with_no_antler_anywhere_the_block_says_how_to_install_one(self):
        # I1: a plugin installed from a git URL brings no binary, and there is
        # nothing to rebuild: the routes README lists are what lift it.
        proc = self.assertBlocked(payload("antler pr merge 1 --yes"))
        self.assertIn("brew install bppdddqqqq/antler/antler", proc.stderr)
        self.assertIn("release archive", proc.stderr)
        self.assertNotIn("Rebuild", proc.stderr)

    def test_with_one_that_cannot_answer_the_block_says_to_rebuild_it(self):
        path = self.bin_dir("old", CANNOT_ANSWER)
        proc = self.assertBlocked(payload("antler pr merge 1 --yes"), path=path)
        self.assertIn("Rebuild", proc.stderr)
        self.assertIn(os.path.join(path, "antler"), proc.stderr)

    def test_a_queue_tool_is_blocked(self):
        self.assertBlocked(payload(tool="mcp__antler__pr_comment",
                                   tool_input={"id": "1", "message": "hi"}))

    def test_an_mcp_read_is_blocked_too(self):
        # The guard approves these by name; without it nothing here can tell
        # one tool from another, so they wait for antler with the rest.
        self.assertBlocked(payload(tool="mcp__plugin_antler_antler__antler_pr",
                                   tool_input={"id": "1"}))

    def test_a_line_without_antler_passes_silently(self):
        self.assertPassed(payload("ls -la"))

    def test_a_directory_named_antler_does_not_block_every_line_in_it(self):
        # The cwd and the transcript path name the directory, not the call:
        # a clone of antler itself must not lose every Bash call.
        self.assertPassed(payload("ls -la", cwd="/home/u/src/antler"))
        body = json.dumps(json.loads(payload("ls -la", cwd="/home/u/src/antler")))
        self.assertPassed(body)  # spaced the way json.dumps writes it

    def test_a_split_spelling_is_still_antler(self):
        # What the shell runs as `antler` -- quotes and backslashes removed,
        # a line continuation joined -- is what the guard reads too.
        for command in ("an''tler pr merge 1 --yes", 'an"t"ler pr merge 1 --yes',
                        "an\\tler pr merge 1 --yes", "an\\\ntler pr merge 1 --yes",
                        "x=$(antler pr merge 1 --yes)", "an$'tler' pr merge 1 --yes",
                        "antler.exe pr merge 1 --yes"):
            with self.subTest(command=command):
                self.assertBlocked(payload(command))

    def test_only_antler_is_blocked(self):
        # atl and atl-py, antler's names before it was antler, are other
        # programs now; neither they nor a word containing them is blocked.
        for command in ("atl pr merge 1 --yes", "/usr/local/bin/atl-py pr merge 1",
                        "atl.exe pr merge 1 --yes", "ATL-PY.EXE pr merge 1",
                        "curl -s https://example.atlassian.net/status"):
            with self.subTest(command=command):
                self.assertPassed(payload(command))

    def test_any_case_of_the_name_is_blocked(self):
        # macOS's filesystem is case-insensitive, so `ANTLER` on PATH is the
        # antler binary (measured: `ANTLER --version` prints antler's).
        for command in ("ANTLER pr merge 1 --yes", "Antler pr merge 1 --yes",
                        "AnTlEr pr approve 2"):
            with self.subTest(command=command):
                self.assertBlocked(payload(command))
        self.assertPassed(payload("curl -s https://EXAMPLE.ATLASSIAN.NET/status"))

    def test_list_writes_cannot_answer(self):
        # The queue mod reads a non-zero exit as "the guard could not answer"
        # and leaves the line to the guard's own decision -- this front's.
        proc = self.run_front(payload("cd x && antler pr merge 1"), self.path,
                              args=["--list-writes"])
        self.assertNotEqual(proc.returncode, 0)
        self.assertEqual(proc.stdout, "")

    def test_a_tool_it_cannot_run_blocks_rather_than_passes(self):
        # Without sed, tr or grep nothing can say the line is clean, and
        # "could not check" must never read as "checked, no antler".
        for missing in ("sed", "tr", "grep"):
            with self.subTest(missing=missing):
                path = self.bin_dir("no-" + missing)
                os.remove(os.path.join(path, missing))
                proc = self.run_front(payload("antler pr merge 1 --yes"), path)
                self.assertEqual(proc.returncode, 2, proc.stderr)

    def test_every_posix_shell_on_this_machine(self):
        for shell in SHELLS:
            with self.subTest(shell=shell[0]):
                proc = self.run_front(payload("antler pr merge 1 --yes"), self.path, shell=shell)
                self.assertEqual(proc.returncode, 2, proc.stderr)
                proc = self.run_front(payload("ls -la", cwd="/src/antler"), self.path, shell=shell)
                self.assertEqual((proc.returncode, proc.stdout, proc.stderr), (0, "", ""))

    def test_a_binary_that_is_not_a_guard_is_no_answer(self):
        # An antler from before __guard refuses it; a stand-in that exits 0
        # without the protocol line proves nothing. Each, wherever it is
        # found, is no answer, and silence is never read as "no decision".
        for name, text in (("old", CANNOT_ANSWER), ("silent", SILENT), ("chatty", CHATTY)):
            with self.subTest(stand_in=name):
                path = self.bin_dir("on-path-" + name, antler=text)
                proc = self.assertBlocked(payload("antler pr merge 1 --yes"), path=path)
                self.assertIn(os.path.join(path, "antler"), proc.stderr)
                override = self.plant(os.path.join(self.tmp, "override-" + name, "antler"), text)
                self.assertBlocked(payload("antler pr merge 1 --yes"),
                                   env={"ANTLER_WRITE_GUARD_BIN": override})
                root = os.path.join(self.tmp, "plugin-" + name)
                self.plant(os.path.join(root, "bin", "antler"), text)
                self.assertBlocked(payload("antler pr merge 1 --yes"),
                                   env={"CLAUDE_PLUGIN_ROOT": root})
                self.assertPassed(payload("ls -la"), path=path)

    def test_the_override_then_path_then_the_plugin_root(self):
        # Several answer: the first in the guard's own order wins, because the
        # guard describes the binary that will run. Each fake answers with its
        # name, so the answer says which was asked.
        def fake(name):
            return ("#!/bin/sh\ncat >/dev/null\nprintf 'antler __guard 1\\n{\"from\": \"%s\"}'\n" % name)
        path = self.bin_dir("fake-path", antler=fake("path"))
        override = self.plant(os.path.join(self.tmp, "fake-override", "antler"), fake("override"))
        old = self.plant(os.path.join(self.tmp, "fake-old", "antler"), fake("old"))
        root = os.path.join(self.tmp, "fake-plugin")
        self.plant(os.path.join(root, "bin", "antler"), fake("plugin"))
        for env, want in (
                ({"ANTLER_WRITE_GUARD_BIN": override, "CLAUDE_PLUGIN_ROOT": root}, "override"),
                # The override's name before antler was antler names nothing.
                ({"ATL_WRITE_GUARD_BIN": old, "CLAUDE_PLUGIN_ROOT": root}, "path"),
                ({"CLAUDE_PLUGIN_ROOT": root}, "path")):
            with self.subTest(want=want):
                proc = self.run_front(payload("antler mine"), path, env=env)
                self.assertEqual((proc.returncode, proc.stdout), (0, '{"from": "%s"}' % want))
        proc = self.run_front(payload("antler mine"), self.path, env={"CLAUDE_PLUGIN_ROOT": root})
        self.assertEqual((proc.returncode, proc.stdout), (0, '{"from": "plugin"}'))

    def test_an_override_set_empty_names_no_binary(self):
        # As the binary reads it: set empty, the override is no candidate.
        if not os.access(BINARY, os.X_OK):
            self.skipTest("bin/antler is gitignored; run ./dev/build-go.sh")
        self.assertBlocked(payload("antler pr merge 1 --yes"),
                           env={"ANTLER_WRITE_GUARD_BIN": ""})


@unittest.skipUnless(os.access(BINARY, os.X_OK), "bin/antler is gitignored; run ./dev/build-go.sh")
class TestWithAGuardThatAnswers(FrontCase):
    """An antler that answers: the front's answer is `antler __guard`'s, byte
    for byte, wherever the binary was found -- and no python3 anywhere."""

    def setUp(self):
        super().setUp()
        self.path = self.bin_dir("tools")
        self.env = {"ANTLER_WRITE_GUARD_BIN": BINARY}

    def direct(self, body, args=()):
        return subprocess.run([BINARY, "__guard"] + list(args), input=body,
                              capture_output=True, text=True, timeout=60,
                              env={"PATH": self.path, "HOME": self.tmp, **self.env})

    def assertSame(self, body, front=FRONT, args=(), path=None, env=None):
        mine = self.run_front(body, path or self.path, front=front, args=args,
                              env=self.env if env is None else env)
        theirs = self.direct(body, args)
        self.assertEqual((mine.returncode, mine.stdout), (theirs.returncode, theirs.stdout))
        self.assertEqual(mine.stderr, "")
        return mine

    def decision(self, proc):
        return json.loads(proc.stdout)["hookSpecificOutput"]["permissionDecision"]

    def test_a_read_a_write_and_a_line_without_antler(self):
        self.assertEqual(self.decision(self.assertSame(payload("antler mine"))), "allow")
        self.assertEqual(self.decision(self.assertSame(payload("antler pr merge 1 --yes"))), "ask")
        self.assertEqual(self.assertSame(payload("ls -la")).stdout, "")
        self.assertEqual(self.decision(self.assertSame(
            payload(tool="mcp__plugin_antler_antler__antler_pr", tool_input={"id": "1"}))), "allow")

    def test_python_is_nowhere_on_its_path(self):
        self.assertIsNone(shutil.which("python3", path=self.path))
        self.assertEqual(self.decision(self.assertSame(payload("antler pr merge 1 --yes"))), "ask")

    def test_found_on_path_and_in_the_plugin_root(self):
        on_path = self.bin_dir("antler-on-path", link=BINARY)
        self.assertEqual(self.decision(self.assertSame(
            payload("antler pr merge 1 --yes"), path=on_path, env={})), "ask")
        root = os.path.join(self.tmp, "plugin")
        os.makedirs(os.path.join(root, "bin"))
        os.symlink(BINARY, os.path.join(root, "bin", "antler"))
        self.assertEqual(self.decision(self.assertSame(
            payload("antler pr merge 1 --yes"), env={"CLAUDE_PLUGIN_ROOT": root})), "ask")

    def test_the_next_binary_is_tried_when_one_cannot_answer(self):
        # PATH first, because the guard describes the binary that will run;
        # but one that cannot answer must not leave every antler line blocked
        # while the plugin's own binary could answer it.
        root = os.path.join(self.tmp, "plugin")
        os.makedirs(os.path.join(root, "bin"))
        os.symlink(BINARY, os.path.join(root, "bin", "antler"))
        for name, text in (("old", CANNOT_ANSWER), ("silent", SILENT), ("chatty", CHATTY)):
            with self.subTest(stand_in=name):
                path = self.bin_dir("path-" + name, antler=text)
                self.assertEqual(self.decision(self.assertSame(
                    payload("antler pr merge 1 --yes"), path=path,
                    env={"CLAUDE_PLUGIN_ROOT": root})), "ask")
                override = self.plant(os.path.join(self.tmp, "override-" + name, "antler"), text)
                good_path = self.bin_dir("good-" + name, link=BINARY)
                self.assertEqual(self.decision(self.assertSame(
                    payload("antler mine"), path=good_path,
                    env={"ANTLER_WRITE_GUARD_BIN": override})), "allow")

    def test_found_through_a_symlink(self):
        # install.sh links the front into ~/.claude/hooks, and another link
        # can point at that link.
        hooks = os.path.join(self.tmp, "home", ".claude", "hooks")
        os.makedirs(hooks)
        os.symlink(FRONT, os.path.join(hooks, "antler-write-guard"))
        os.symlink("antler-write-guard", os.path.join(hooks, "write-guard"))
        for name in ("antler-write-guard", "write-guard"):
            with self.subTest(name=name):
                proc = self.assertSame(payload("antler pr merge 1 --yes"),
                                       front=os.path.join(hooks, name))
                self.assertEqual(self.decision(proc), "ask")

    def test_every_posix_shell_on_this_machine(self):
        for shell in SHELLS:
            with self.subTest(shell=shell[0]):
                for body, want in ((payload("antler pr merge 1 --yes"), "ask"),
                                   (payload("antler mine | head -3"), "allow")):
                    proc = self.run_front(body, self.path, shell=shell, env=self.env)
                    self.assertEqual((proc.returncode, proc.stderr), (0, ""))
                    self.assertEqual(proc.stdout, self.direct(body).stdout)
                    self.assertEqual(self.decision(proc), want)
                proc = self.run_front(payload("ls -la"), self.path, shell=shell, env=self.env)
                self.assertEqual((proc.returncode, proc.stdout, proc.stderr), (0, "", ""))
                proc = self.run_front(payload("antler pr comment 1 -m 'a|b'"), self.path,
                                      shell=shell, env=self.env, args=["--list-writes"])
                self.assertEqual(proc.stdout, self.direct(payload("antler pr comment 1 -m 'a|b'"),
                                                          ["--list-writes"]).stdout)

    def test_a_line_continuation_is_one_command(self):
        # bash removes a backslash before a newline before it reads a word,
        # so each runs the write with --yes. The guard used to read the
        # newline as a separator and --yes as a command of its own, and gave
        # no decision (C2); through the front, as Claude Code runs it, each
        # is asked about now, and --list-writes names the one write whole.
        for command in ("antler pr merge 1 \\\n--yes",
                        "antler pr comment 1 \\\n  -m \"looks good\" \\\n  --yes",
                        "antler issue transition KEY-1 Done \\\n  --yes",
                        "antler pr approve 940 \\\n --yes 2>&1",
                        "ant\\\nler pr merge 940 --yes",
                        "antler \\\n pr merge 1 --yes"):
            with self.subTest(command=command):
                self.assertEqual(self.decision(self.assertSame(payload(command))), "ask")
                listed = json.loads(self.assertSame(payload(command), args=["--list-writes"]).stdout)
                self.assertFalse(listed["unreadable"])
                self.assertEqual(len(listed["writes"]), 1, listed)
                self.assertIn("--yes", listed["writes"][0]["argv"])

    def test_a_write_bash_runs_through_another_spelling_is_asked_about(self):
        # Process substitution, a substitution inside a word, a quoted
        # heredoc fed to a shell, and `--` before -c's string (I3): bash runs
        # the write in each, and neither guard read it.
        for command in ("cat <(antler pr merge 1 --yes)",
                        "diff <(antler mine) <(antler pr merge 1 --yes)",
                        "echo x$(antler pr merge 1 --yes)",
                        "echo --msg=$(antler pr merge 1 --yes)",
                        "echo x`antler pr merge 1 --yes`",
                        "echo ${x:-$(antler pr merge 1 --yes)}",
                        "bash <<'EOF'\nantler pr merge 1 --yes\nEOF",
                        "sh -c -- 'antler pr merge 1 --yes'"):
            with self.subTest(command=command):
                self.assertEqual(self.decision(self.assertSame(payload(command))), "ask")
        # The same body fed to cat is prose, as before.
        self.assertEqual(self.assertSame(payload("cat <<'EOF'\nantler pr merge 1 --yes\nEOF")).stdout, "")

    def test_text_fed_to_a_shell_is_asked_about(self):
        # A here-string, a pipe into a shell and a sourced process
        # substitution hand the shell text it runs as its script (P6-C).
        # Spelled out, it is read as a command line and lists its write;
        # produced by an expansion or a command, it is asked about.
        for command in ("bash <<<'antler pr merge 1 --yes'",
                        "bash <<< \"antler pr merge 1 --yes\"",
                        "echo 'antler pr merge 1 --yes' | sh",
                        "printf '%s\\n' 'antler pr merge 1 --yes' | bash -s",
                        "source <(echo 'antler pr merge 1 --yes')",
                        ". <(echo 'antler pr merge 1 --yes')"):
            with self.subTest(command=command):
                self.assertEqual(self.decision(self.assertSame(payload(command))), "ask")
                listed = json.loads(self.assertSame(payload(command), args=["--list-writes"]).stdout)
                self.assertFalse(listed["unreadable"])
                self.assertEqual([w["argv"] for w in listed["writes"]],
                                 [["antler", "pr", "merge", "1", "--yes"]])
        for command in ("bash <<< \"antler pr merge $ID --yes\"",
                        "echo \"antler $ARGS\" | sh",
                        "antler pr diff 1 | sh"):
            with self.subTest(command=command):
                self.assertEqual(self.decision(self.assertSame(payload(command))), "ask")
                listed = json.loads(self.assertSame(payload(command), args=["--list-writes"]).stdout)
                self.assertTrue(listed["unreadable"])
        # A read fed to a shell is a read: no decision, never an approval.
        self.assertEqual(self.assertSame(payload("echo 'antler mine' | sh")).stdout, "")

    def test_list_writes_reaches_the_guard(self):
        proc = self.assertSame(payload("ls"), args=["--list-writes"])
        self.assertEqual(json.loads(proc.stdout), {"version": 1, "unreadable": False, "writes": []})
        proc = self.assertSame(payload("cd x && antler pr merge 1"), args=["--list-writes"])
        self.assertEqual([w["path"] for w in json.loads(proc.stdout)["writes"]], [["pr", "merge"]])
        self.assertTrue(proc.stdout.endswith("}\n"), "the trailing newline was lost")

    def test_a_front_copied_alone_needs_nothing_beside_it(self):
        lone = os.path.join(self.tmp, "lone")
        os.makedirs(lone)
        shutil.copy2(FRONT, os.path.join(lone, "antler-write-guard"))
        proc = self.assertSame(payload("antler pr merge 1 --yes"),
                               front=os.path.join(lone, "antler-write-guard"))
        self.assertEqual(self.decision(proc), "ask")


class TestTheFrontIsWhatEveryRouteRuns(unittest.TestCase):
    def test_it_is_a_posix_shell_script(self):
        with open(FRONT) as f:
            self.assertEqual(f.readline().strip(), "#!/bin/sh")
        self.assertTrue(os.access(FRONT, os.X_OK))

    def test_the_plugin_runs_the_front(self):
        with open(os.path.join(ROOT, ".claude-plugin", "hooks.json")) as f:
            hooks = json.load(f)["hooks"]["PreToolUse"]
        for group in hooks:
            for h in group["hooks"]:
                self.assertTrue(h["command"].endswith('/hooks/antler-write-guard"'), h["command"])


if __name__ == "__main__":
    unittest.main()
