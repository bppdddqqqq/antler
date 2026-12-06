"""The write guard as install.sh installs it and doctor.sh reports it.

hooks/antler-write-guard is the POSIX front every route runs; the guard itself
is `antler __guard`, in the binary. install.sh links the front (or copies it,
with --copy), and the copy needs nothing beside it. doctor.sh reports the hook
in "Agent hooks", and never an implementation file: a "not wired" warning
about a file nothing should wire would teach the reader to skip the section
that says whether writes are gated.
"""
import json
import os
import subprocess
import unittest

from _load import ROOT
from installer_sandbox import Sandbox
from test_antler_write_guard_front import BINARY, payload
from test_doctor_worktree_links import section

HOOKS = ("antler-write-guard", "antler-approval-log")


def link_hooks(sb, *names):
    """$HOOKS_DIR/<name> -> the sandbox checkout's hooks/<name>, as install.sh links them."""
    d = os.path.join(sb.home, ".claude", "hooks")
    os.makedirs(d, exist_ok=True)
    for n in names or HOOKS:
        os.symlink(os.path.join(sb.src, "hooks", n), os.path.join(d, n))


def approval_log_on(sb):
    """approvalLog true in the sandbox's own config.json: `antler config set approvalLog true`."""
    d = os.path.join(sb.home, ".config", "antler")
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "config.json"), "w") as f:
        json.dump({"approvalLog": True}, f)


def item(out, name):
    """The report line about one hook in "Agent hooks", with the hint lines under it."""
    lines = section(out, "Agent hooks").splitlines()
    for i, line in enumerate(lines):
        if line[:8].strip() in ("ok", "warn", "FAIL", "info") and name in line:
            rest = lines[i + 1:]
            end = next((j for j, l in enumerate(rest) if not l.startswith("        ")), len(rest))
            return "\n".join([line] + rest[:end])
    return ""


def events(name):
    """(event, matcher) for every entry .claude-plugin/hooks.json runs `name` under,
    less the matchers naming the plugin's own tools: they exist only with the
    plugin installed, and then the plugin arms the hook itself."""
    with open(os.path.join(ROOT, ".claude-plugin", "hooks.json")) as f:
        doc = json.load(f)
    found = set()
    for event, entries in doc["hooks"].items():
        for e in entries:
            if e.get("matcher", "").startswith("mcp__"):
                continue
            for h in e["hooks"]:
                if os.path.basename(h["command"].strip('"')) == name:
                    found.add((event, e.get("matcher")))
    return found


class TheWiringSnippetIsEachHooksOwn(unittest.TestCase):
    """doctor.sh printed one snippet for every hook, naming hooks.PreToolUse --
    an event the approval log does not use, so a person who pasted it wired a
    log that never records anything."""

    def report(self):
        with Sandbox(real_doctor=True) as sb:
            link_hooks(sb)
            approval_log_on(sb)
            return sb.run("doctor.sh", "--offline").stdout

    def test_each_hook_is_told_to_be_wired_under_the_events_hooks_json_runs_it_on(self):
        out = self.report()
        all_events = {e for n in HOOKS for e, _ in events(n)}
        for name in HOOKS:
            want = events(name)
            self.assertTrue(want, "hooks.json runs %s under no event" % name)
            got = item(out, name)
            self.assertIn("not wired", got)
            for event, matcher in want:
                self.assertIn('"%s": [{"matcher": "%s", "hooks": [{"type": "command", '
                              '"command": "$HOME/.claude/hooks/%s"' % (event, matcher, name), got)
            for other in all_events - {e for e, _ in want}:
                self.assertNotIn('"%s"' % other, got, "%s is told to wire %s" % (name, other))

    def test_the_approval_log_is_never_told_to_use_pre_tool_use(self):
        self.assertNotIn("PreToolUse", item(self.report(), "antler-approval-log"))

    def test_wired_beside_the_plugin_it_is_told_to_remove_its_own_entries(self):
        with Sandbox(real_doctor=True) as sb:
            link_hooks(sb)
            approval_log_on(sb)
            sb.set_installed_plugins({"antler@antler": [{"scope": "user", "installPath": "/nowhere"}]})
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"hooks": {"PostToolUse": [{"matcher": "Bash", "hooks": [
                    {"type": "command", "command": "$HOME/.claude/hooks/antler-approval-log"}]}]}}, f)
            got = item(sb.run("doctor.sh", "--offline").stdout, "antler-approval-log")
        self.assertIn("recorded twice", got)
        self.assertIn("PermissionRequest, PostToolUse, PostToolUseFailure, PermissionDenied", got)
        self.assertNotIn("PreToolUse", got)


class TheApprovalLogIsSaidOnlyWhenItIsOn(unittest.TestCase):
    """The approval log is off unless the person switches it on (P1-E), and off
    its hook reads nothing and records nothing -- so "installed but not wired"
    about it was a warning with nothing to act on."""

    def run_doctor(self, *args, on=False):
        with Sandbox(real_doctor=True) as sb:
            link_hooks(sb)
            if on:
                approval_log_on(sb)
            return sb.run("doctor.sh", "--offline", *args).stdout

    def test_off_a_users_run_says_nothing_about_it(self):
        out = self.run_doctor()
        self.assertNotIn("antler-approval-log", out)
        self.assertNotIn("approvalLog", out)
        # and the guard beside it is still reported
        self.assertIn("antler-write-guard", item(out, "antler-write-guard"))

    def test_off_dev_says_it_is_off_and_how_to_switch_it_on(self):
        got = item(self.run_doctor("--dev"), "antler-approval-log")
        self.assertTrue(got.startswith("  info  "), got)
        self.assertIn("antler config set approvalLog true", got)
        self.assertNotIn("not wired", got)

    def test_on_it_is_reported_like_any_hook_with_the_way_back_off(self):
        got = item(self.run_doctor(on=True), "antler-approval-log")
        self.assertIn("not wired", got)
        self.assertIn("antler config unset approvalLog", got)


def wire_guard(sb):
    os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
    with open(sb.settings, "w") as f:
        json.dump({"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
            {"type": "command", "command": "$HOME/.claude/hooks/antler-write-guard", "timeout": 10}]}]}}, f)


# A build from before `antler __guard`: it refuses the command, as cobra does
# an unknown one.
OLD_ANTLER = "#!/bin/sh\necho 'unknown command' >&2\nexit 1\n"
# A build that answers: the protocol line, and no decision on a line that
# names no program.
ANSWERS = "#!/bin/sh\ncat >/dev/null\nprintf 'antler __guard 1\\n'\n"


class TheGuardsAntlerAnswers(unittest.TestCase):
    """The front asks $ANTLER_WRITE_GUARD_BIN, then PATH, then the plugin's
    bin/antler, for `antler __guard`, and blocks every agent call naming
    antler when none answers -- which a build from before P5-A cannot. Each
    antler here is a stub: the answer is the protocol line or a refusal."""

    def run_doctor(self, armed=True, env=None, plugin_bin=None, plugin_enabled=True):
        from test_doctor_user import doctor, installed
        with Sandbox() as sb:
            installed(sb)
            if armed:
                wire_guard(sb)
            if plugin_bin is not None:
                root = os.path.join(sb.tmp, "plugin-cache", "antler")
                os.makedirs(os.path.join(root, "bin"))
                sb._write(os.path.join(root, "bin", "antler"), plugin_bin)
                sb.set_installed_plugins({"antler@antler": [{"scope": "user", "installPath": root}]})
                # Enabled, so the plugin arms the guard rather than the
                # settings entry this would otherwise double.
                with open(sb.settings, "w") as f:
                    json.dump({"enabledPlugins": {"antler@antler": plugin_enabled}}, f)
            old = os.path.join(sb.tmp, "old-antler")
            sb._write(old, OLD_ANTLER)
            sb.extra_env["STUB_CREDENTIALS"] = json.dumps(
                [{"source": "jira", "where": "vault", "kind": "pat", "inScope": True}])
            for k, v in (env or {}).items():
                sb.extra_env[k] = v.replace("@OLD@", old)
            r = doctor(sb, "--offline")
            return r.stdout, section(r.stdout, "Agent hooks"), r.stdout.strip().splitlines()[-1], sb.src

    def test_an_antler_that_answers_is_said_to(self):
        _, hooks, last, src = self.run_doctor()
        self.assertIn("answers `antler __guard`", hooks)
        self.assertNotIn("warn", hooks)
        self.assertNotIn("block real calls", last)

    def test_none_answering_an_armed_guard_blocks_and_says_to_rebuild(self):
        _, hooks, last, _ = self.run_doctor(env={"STUB_NO_GUARD": "1"})
        self.assertIn("blocks every agent call that mentions antler", hooks)
        self.assertIn("rebuild: ./dev/build-go.sh", hooks)
        self.assertIn("1 warning(s) above block real calls (Agent hooks)", last)

    def test_the_plugins_copy_is_told_to_update(self):
        _, hooks, last, _ = self.run_doctor(armed=False, plugin_bin=OLD_ANTLER, env={"STUB_NO_GUARD": "1"})
        self.assertIn("claude plugin update antler", hooks)
        self.assertIn("(Agent hooks)", last)

    def test_the_plugins_copy_is_asked_after_path(self):
        _, hooks, last, _ = self.run_doctor(armed=False, plugin_bin=OLD_ANTLER)
        self.assertNotIn("claude plugin update antler", hooks)
        self.assertNotIn("warn", hooks)
        self.assertNotIn("block real calls", last)

    def test_a_path_antler_that_cannot_answer_ahead_of_one_that_can_blocks_while_armed(self):
        # Phase 5 review M5: the front passes over it to the plugin's copy,
        # which then judges lines that run the PATH one -- with its own write
        # set and parser, not the binary that runs the line.
        _, hooks, last, _ = self.run_doctor(armed=False, plugin_bin=ANSWERS, env={"STUB_NO_GUARD": "1"})
        self.assertIn("cannot answer `antler __guard`", hooks)
        self.assertIn("answers `antler __guard`", hooks)
        self.assertIn("1 warning(s) above block real calls (Agent hooks)", last)

    def test_the_same_with_nothing_arming_the_guard_blocks_nothing(self):
        _, hooks, last, _ = self.run_doctor(armed=False, plugin_bin=ANSWERS, plugin_enabled=False,
                                            env={"STUB_NO_GUARD": "1"})
        self.assertIn("cannot answer `antler __guard`", hooks)
        self.assertNotIn("block real calls", last)

    def test_an_override_that_cannot_answer_is_passed_over_but_said(self):
        _, hooks, last, _ = self.run_doctor(env={"ANTLER_WRITE_GUARD_BIN": "@OLD@"})
        self.assertIn("old-antler cannot answer `antler __guard`", hooks)
        self.assertIn("named by $ANTLER_WRITE_GUARD_BIN", hooks)
        self.assertIn("answers `antler __guard`", hooks)
        self.assertNotIn("block real calls", last)

    def test_a_stand_in_that_exits_0_and_says_nothing_is_no_answer(self):
        # The front counts an answer only with its protocol line: `true`, or
        # a wrapper that swallows output, would otherwise read as "no
        # decision" -- a write let through.
        from test_doctor_user import doctor, installed
        with Sandbox() as sb:
            installed(sb)
            wire_guard(sb)
            mute = os.path.join(sb.tmp, "mute-antler")
            sb._write(mute, "#!/bin/sh\ncat >/dev/null\nexit 0\n")
            sb.extra_env.update({"ANTLER_WRITE_GUARD_BIN": mute, "STUB_NO_GUARD": "1"})
            hooks = section(doctor(sb, "--offline").stdout, "Agent hooks")
        self.assertIn("blocks every agent call that mentions antler", hooks)
        self.assertIn(mute + ": named by $ANTLER_WRITE_GUARD_BIN", hooks)

    def test_an_antler_that_hangs_is_given_up_on_and_the_next_asked(self):
        # M7: a binary that never answers would hang doctor itself. It is
        # given a bounded wait, said, and the next candidate is asked.
        from test_doctor_user import doctor, installed
        import time
        with Sandbox() as sb:
            installed(sb)
            wire_guard(sb)
            hung = os.path.join(sb.tmp, "hung-antler")
            sb._write(hung, "#!/bin/sh\nexec sleep 60\n")
            sb.extra_env["ANTLER_WRITE_GUARD_BIN"] = hung
            began = time.monotonic()
            hooks = section(doctor(sb, "--offline").stdout, "Agent hooks")
            took = time.monotonic() - began
        self.assertLess(took, 45)
        self.assertIn(hung + " cannot answer `antler __guard`", hooks)
        self.assertIn("answers `antler __guard`", hooks)

    def test_a_guard_nothing_arms_blocks_nothing_yet(self):
        _, hooks, last, _ = self.run_doctor(armed=False, env={"STUB_NO_GUARD": "1"})
        self.assertIn("rebuild: ./dev/build-go.sh", hooks)
        self.assertNotIn("block real calls", last)


class TheGuardIsInstalledAsItsFront(unittest.TestCase):
    def test_doctor_reports_the_hook(self):
        with Sandbox(real_doctor=True) as sb:
            # install.sh ends by exec'ing doctor.sh, which fails here on the
            # sandbox's stubs; what matters is what it linked.
            sb.run("install.sh")
            hooks = os.path.join(sb.home, ".claude", "hooks")
            self.assertTrue(os.path.islink(os.path.join(hooks, "antler-write-guard")))
            out = section(sb.run("doctor.sh", "--offline").stdout, "Agent hooks")
            self.assertIn("antler-write-guard", out)
            self.assertNotIn(".py", out)

    @unittest.skipUnless(os.access(BINARY, os.X_OK), "bin/antler is gitignored; run ./dev/build-go.sh")
    def test_a_copied_front_answers_with_nothing_beside_it(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--copy")
            self.assertEqual(r.returncode, 0, r.stderr)
            hooks = os.path.join(sb.home, ".claude", "hooks")
            front = os.path.join(hooks, "antler-write-guard")
            self.assertFalse(os.path.islink(front))
            proc = subprocess.run([front], input=payload("antler pr merge 1 --yes"),
                                  capture_output=True, text=True, timeout=30,
                                  env={"PATH": "/usr/bin:/bin", "HOME": sb.home,
                                       "ANTLER_WRITE_GUARD_BIN": BINARY})
            self.assertEqual(proc.returncode, 0, proc.stderr)
            decision = json.loads(proc.stdout)["hookSpecificOutput"]["permissionDecision"]
            self.assertEqual(decision, "ask")


if __name__ == "__main__":
    unittest.main()
