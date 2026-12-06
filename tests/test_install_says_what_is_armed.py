"""A real install.sh run ends by saying what is and is not active (H3).

install.sh links the write guard into ~/.claude/hooks and never wires it into
settings.json -- that file is the person's -- and the write queue is a mod only
the plugin brings. The install output used to say neither, and the README said
the installer put "the write guard" in place. Now a short block before
doctor.sh says, per piece, what this run left active: the binary, the
completions, the skills, whether the guard is armed (and how to arm it if
not), and that the queue is the plugin's.
"""
import json
import os
import re
import unittest

from _load import ROOT
from installer_sandbox import Sandbox

HEAD = "What is active now:"
GUARD_SNIPPET = ('"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", '
                 '"command": "$HOME/.claude/hooks/antler-write-guard", "timeout": 10}]}]')


def block(out):
    """The closing block: its heading and the indented lines under it."""
    lines = out.splitlines()
    start = lines.index(HEAD)
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if not l.startswith("  ")), len(rest))
    return "\n".join(rest[:end])


def row(text, name):
    """One piece's line in the block, with any lines continuing it."""
    lines = text.splitlines()
    for i, l in enumerate(lines):
        if l.startswith("  %s " % name):
            cont = []
            for m in lines[i + 1:]:
                if not m.startswith("     "):
                    break
                cont.append(m)
            return "\n".join([l] + cont)
    return ""


class TheInstallSaysWhatItArmed(unittest.TestCase):
    def run_install(self, *args, settings=None, plugin=False, doctor=None):
        with Sandbox() as sb:
            if doctor is not None:
                sb._write(os.path.join(sb.src, "doctor.sh"), doctor)
            if settings is not None:
                os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
                with open(sb.settings, "w") as f:
                    json.dump(settings, f)
            if plugin:
                sb.set_installed_plugins({"antler@antler": [{"scope": "user", "installPath": "/nowhere"}]})
            r = sb.run("install.sh", *args)
            self.assertEqual(r.returncode, 0, r.stderr)
            return r.stdout, sb

    def test_the_guard_is_said_to_be_linked_and_not_armed_with_how_to_arm_it(self):
        out, sb = self.run_install()
        guard = row(block(out), "write guard")
        self.assertIn("linked, NOT armed", guard)
        self.assertIn(GUARD_SNIPPET, guard)
        self.assertIn("claude plugin marketplace add %s && claude plugin install antler" % sb.src, guard)
        self.assertIn("plugin only", row(block(out), "write queue"))

    def test_the_binary_completions_and_skills_are_each_said(self):
        out, sb = self.run_install("--shells", "zsh,fish")
        b = block(out)
        self.assertIn("linked into %s" % os.path.join(sb.home, ".local", "bin"), row(b, "antler"))
        self.assertIn("zsh, fish", row(b, "completions"))
        self.assertIn("3 copied into %s" % os.path.join(sb.home, ".claude", "skills"), row(b, "skills"))

    def test_settings_that_run_the_guard_arm_it(self):
        out, _ = self.run_install(settings={"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
            {"type": "command", "command": "$HOME/.claude/hooks/antler-write-guard"}]}]}})
        guard = row(block(out), "write guard")
        self.assertIn("armed", guard)
        self.assertNotIn("NOT armed", guard)

    def test_the_plugin_arms_the_guard_and_brings_the_queue(self):
        out, _ = self.run_install("--no-skills", plugin=True)
        b = block(out)
        self.assertIn("armed by the plugin", row(b, "write guard"))
        self.assertIn("the plugin's", row(b, "write queue"))
        self.assertIn("--no-skills", row(b, "skills"))

    def test_a_disabled_plugin_arms_nothing(self):
        out, _ = self.run_install(plugin=True, settings={"enabledPlugins": {"antler@antler": False}})
        self.assertIn("NOT armed", row(block(out), "write guard"))
        self.assertIn("plugin only", row(block(out), "write queue"))

    def test_no_hooks_and_no_plugin_is_not_armed(self):
        out, _ = self.run_install("--no-hooks")
        guard = row(block(out), "write guard")
        self.assertIn("NOT armed", guard)
        self.assertIn("--no-hooks", guard)

    def test_somebody_elses_antler_is_said_to_be_not_installed(self):
        with Sandbox() as sb:
            d = os.path.join(sb.home, ".local", "bin")
            os.makedirs(d)
            sb._write(os.path.join(d, "antler"), "#!/bin/sh\n")
            out = sb.run("install.sh").stdout
        self.assertIn("NOT installed", row(block(out), "antler"))

    def test_it_comes_before_doctor(self):
        out, _ = self.run_install(doctor="#!/bin/sh\necho DOCTOR RAN\n")
        self.assertLess(out.index(HEAD), out.index("DOCTOR RAN"))

    def test_a_dry_run_says_nothing_of_the_kind(self):
        out, _ = self.run_install("--dry-run")
        self.assertNotIn(HEAD, out)


class TheTwoScriptsWireAHookTheSameWay(unittest.TestCase):
    def test_install_and_doctor_carry_the_same_snippet_reader(self):
        # A deliberate copy, as PACK_FACTS_PY is: doctor.sh has to diagnose an
        # install whose installer is broken. Held equal here.
        def reader(name):
            with open(os.path.join(ROOT, name)) as f:
                m = re.search(r"^HOOK_SNIPPET_PY='(.*?)^'$", f.read(), re.S | re.M)
            self.assertIsNotNone(m, name)
            return m.group(1)
        self.assertEqual(reader("install.sh"), reader("doctor.sh"))


if __name__ == "__main__":
    unittest.main()
