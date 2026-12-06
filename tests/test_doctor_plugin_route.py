"""doctor.sh on the plugin route: the skills come from the plugin, and the
plugin has an antler of its own version to run (I1, roadmap 3.7).

A person on the plugin route runs `./install.sh --no-skills` and installs the
plugin, which brings the skills as antler:<name>. doctor.sh's "Agent skills"
knew only the install.sh route, so it warned once per skill that it was not in
~/.claude/skills and said to run ./install.sh -- the one thing that would make
every skill exist twice. And the plugin brings no binary when installed from a
git URL, or one of another version from a checkout built at another commit:
"Claude Code plugin" says which antler the plugin runs, as the plugin's own
session-start check does, and how to install the matching one.

Runs the real doctor.sh in installer_sandbox with a stub antler whose
--version is the case's, and Claude Code's bookkeeping written by the test.
"""
import json
import os
import shutil
import subprocess
import unittest

from _load import ROOT
from installer_sandbox import Sandbox
from test_doctor_user import STUB_ANTLER, doctor
from test_doctor_worktree_links import section

VERSION = "2.35.0"


def plugin_route(sb, version=VERSION, plugin_bin=None, enabled=True, skills=False):
    """install.sh --no-skills (or with them) under the stub doctor, then the
    real doctor and the stub antler in the checkout, and the plugin installed
    at `version` from a cache directory of its own, enabled unless told not to."""
    r = sb.run("install.sh", *(() if skills else ("--no-skills",)))
    assert r.returncode == 0, r.stderr
    shutil.copy2(os.path.join(ROOT, "doctor.sh"), os.path.join(sb.src, "doctor.sh"))
    sb._write(os.path.join(sb.src, "bin", "antler"), STUB_ANTLER)
    root = os.path.join(sb.tmp, "plugin-cache", "antler", version)
    os.makedirs(os.path.join(root, ".claude-plugin"))
    with open(os.path.join(root, ".claude-plugin", "plugin.json"), "w") as f:
        json.dump({"name": "antler", "version": version}, f)
    if plugin_bin is not None:
        os.makedirs(os.path.join(root, "bin"))
        sb._write(os.path.join(root, "bin", "antler"), plugin_bin)
    sb.set_installed_plugins({"antler@antler": [{"scope": "user", "installPath": root, "version": version}]})
    os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
    with open(sb.settings, "w") as f:
        json.dump({"enabledPlugins": {"antler@antler": enabled}}, f)
    sb.extra_env["STUB_CREDENTIALS"] = json.dumps(
        [{"source": "jira", "where": "vault", "kind": "pat", "inScope": True}])
    return root


def run(sb, *args, path=True):
    if path:
        return doctor(sb, "--offline", *args)
    # No antler on PATH: the sandbox's system directories alone.
    return subprocess.run([os.path.join(sb.src, "doctor.sh"), "--offline", *args], env=sb.env(),
                          cwd=sb.home, capture_output=True, text=True, timeout=300)


class TheSkillsComeFromThePlugin(unittest.TestCase):
    def test_a_plugin_users_skills_section_is_clean_and_says_where_they_come_from(self):
        with Sandbox() as sb:
            plugin_route(sb)
            sb.extra_env["STUB_ANTLER_VERSION"] = VERSION
            out = run(sb).stdout
        skills = section(out, "Agent skills")
        self.assertNotIn("warn", skills)
        self.assertNotIn("./install.sh", skills)
        self.assertIn("the antler plugin brings them", skills)
        # Not one line per skill: there is nothing per skill to say.
        self.assertEqual(len([l for l in skills.splitlines() if l.startswith("  ok")]), 1, skills)

    def test_the_plugin_route_run_has_no_warning_from_either_section(self):
        with Sandbox() as sb:
            plugin_route(sb)
            sb.extra_env["STUB_ANTLER_VERSION"] = VERSION
            out = run(sb).stdout
        for title in ("Agent skills", "Claude Code plugin"):
            self.assertEqual([l for l in section(out, title).splitlines() if l.startswith("  warn")], [], title)

    def test_a_disabled_plugin_brings_no_skills_and_is_told_to_be_enabled(self):
        with Sandbox() as sb:
            plugin_route(sb, enabled=False)
            sb.extra_env["STUB_ANTLER_VERSION"] = VERSION
            skills = section(run(sb).stdout, "Agent skills")
        self.assertIn("warn", skills)
        self.assertIn("claude plugin enable antler", skills)
        self.assertEqual(len([l for l in skills.splitlines() if l.startswith("  warn")]), 1, skills)

    def test_without_the_plugin_a_missing_skill_still_says_install(self):
        with Sandbox() as sb:
            r = sb.run("install.sh", "--no-skills")
            self.assertEqual(r.returncode, 0, r.stderr)
            shutil.copy2(os.path.join(ROOT, "doctor.sh"), os.path.join(sb.src, "doctor.sh"))
            sb._write(os.path.join(sb.src, "bin", "antler"), STUB_ANTLER)
            skills = section(run(sb).stdout, "Agent skills")
        self.assertIn("not installed in", skills)
        self.assertIn("./install.sh", skills)


class ThePluginHasAnAntlerOfItsVersion(unittest.TestCase):
    """The same condition the plugin's session-start check says once: the
    antler the plugin runs ($ANTLER_WRITE_GUARD_BIN, PATH, then its own
    bin/antler -- the first there) is missing or not the plugin's version."""

    def plugin_section(self, version_on_path, **kw):
        with Sandbox() as sb:
            plugin_route(sb, **kw)
            if version_on_path is not None:
                sb.extra_env["STUB_ANTLER_VERSION"] = version_on_path
            r = run(sb, path=version_on_path is not None)
            return section(r.stdout, "Claude Code plugin"), r.stdout.strip().splitlines()[-1]

    def test_the_matching_version_is_ok(self):
        out, _ = self.plugin_section(VERSION)
        self.assertIn("ok    the plugin runs antler %s" % VERSION, out)

    def test_another_version_warns_with_what_was_found_and_how_to_install_the_match(self):
        out, last = self.plugin_section("2.34.0")
        self.assertIn("warn  the antler plugin is %s, but the antler it runs" % VERSION, out)
        self.assertIn("is 2.34.0", out)
        for want in ("brew upgrade antler", "releases/tag/v%s" % VERSION, "./dev/build-go.sh"):
            self.assertIn(want, out)
        self.assertNotIn("block real calls (Claude Code plugin", last)

    def test_an_older_antler_is_told_to_install_the_plugins_version_first(self):
        out, _ = self.plugin_section("2.34.0")
        hints = [l.strip() for l in out.splitlines() if l.startswith("        ")]
        self.assertTrue(hints and hints[0].startswith("install antler %s:" % VERSION), hints)
        self.assertNotIn("claude plugin marketplace update", out)

    def test_a_newer_antler_is_told_to_update_the_plugin_not_to_install_an_older_one(self):
        # A stale marketplace copy of the plugin under a newer Homebrew
        # antler: `brew upgrade antler` changes nothing, and installing the
        # plugin's older version would be a downgrade. The plugin is behind.
        out, _ = self.plugin_section("2.36.0")
        self.assertIn("warn  the antler plugin is %s, but the antler it runs" % VERSION, out)
        self.assertIn("is 2.36.0, newer than the plugin", out)
        hints = [l.strip() for l in out.splitlines() if l.startswith("        ")]
        self.assertTrue(hints, out)
        self.assertIn("claude plugin marketplace update antler && claude plugin update antler", hints[0])
        self.assertNotIn("brew upgrade antler", out)

    def test_none_to_run_is_said_with_the_install_routes(self):
        # The summary cannot show its blocking weight here: with no antler on
        # PATH the Tools section fails the run, as it should.
        out, _ = self.plugin_section(None)
        self.assertIn("warn  the antler plugin %s has no antler to run" % VERSION, out)
        self.assertIn("brew install bppdddqqqq/antler/antler", out)

    def test_the_plugins_own_copy_is_the_one_found_when_path_has_none(self):
        own = "#!/bin/sh\n[ \"$1\" = --version ] && echo 'antler %s (own)'\nexit 0\n" % VERSION
        out, _ = self.plugin_section(None, plugin_bin=own)
        self.assertIn("ok    the plugin runs antler %s" % VERSION, out)
        self.assertIn(os.path.join("plugin-cache", "antler", VERSION, "bin", "antler"), out)

    def test_a_disabled_plugin_is_not_asked_about(self):
        out, _ = self.plugin_section("2.34.0", enabled=False)
        self.assertNotIn("the plugin runs", out)
        self.assertNotIn("but the antler it runs", out)


if __name__ == "__main__":
    unittest.main()
