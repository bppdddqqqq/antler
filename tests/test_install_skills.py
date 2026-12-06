"""install.sh keeps an organisation's skills to that organisation's clones (#167).

Every assertion is about what reached the sandbox, never about the real
~/.claude: the scripts run against a copy of their inputs (installer_sandbox).
"""
import json
import os
import unittest

from installer_sandbox import ORG, ORG_PLUGIN_DIR, ORG_SKILLS, Sandbox

PLUGIN = ORG_PLUGIN_DIR + "@antler"
ROOT_PLUGIN = "antler@antler"


def org_project(*roots):
    return [{"name": "p", "organisation": ORG, "roots": list(roots)}]


def pin(clone):
    """A marker entry as context --list --json lists a clone pinned to the organisation."""
    return {"dir": clone, "file": os.path.join(clone, ".antler.json"), "for": "org:" + ORG,
            "project": "", "organisation": ORG}


def installs(sb):
    return [(cwd, argv) for cwd, argv in sb.calls() if argv[:2] == ["plugin", "install"]]


class InstallEnablesPerClone(unittest.TestCase):
    def test_no_organisation_skill_is_copied_globally(self):
        with Sandbox() as sb:
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            installed = os.listdir(os.path.join(sb.home, ".claude", "skills"))
            self.assertTrue(ORG_SKILLS)
            for s in ORG_SKILLS:
                self.assertNotIn(s, installed)

    def test_a_copy_from_an_earlier_install_is_removed(self):
        with Sandbox() as sb:
            skills = os.path.join(sb.home, ".claude", "skills")
            os.makedirs(os.path.join(skills, ORG_PLUGIN_DIR))
            with open(os.path.join(skills, ".installed-by-antler"), "w") as f:
                f.write(ORG_PLUGIN_DIR + "\n")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(os.path.exists(os.path.join(skills, ORG_PLUGIN_DIR)))

    def test_the_plugin_is_installed_at_local_scope_in_each_present_root_only(self):
        with Sandbox() as sb:
            present = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a", "~/work/missing"))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(present),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])
            self.assertIn("work/missing", r.stdout)  # reported, not silently dropped

    def test_a_root_that_is_not_a_git_repository_is_skipped(self):
        with Sandbox() as sb:
            sb.add_root("work/plain", git=False)
            sb.set_projects(org_project("~/work/plain"))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(installs(sb))
            self.assertIn("work/plain", r.stdout)

    def test_an_organisation_with_no_plugin_is_left_alone(self):
        with Sandbox() as sb:
            sb.add_root("work/b")
            sb.set_projects([{"name": "q", "organisation": "elsewhere", "roots": ["~/work/b"]}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(installs(sb))

    def test_a_second_run_asks_the_cli_nothing_new(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.run("install.sh")
            first = len(installs(sb))
            sb.run("install.sh")
            second = len(installs(sb))
            self.assertEqual((first, second), (1, 1))

    def test_user_scope_enablement_is_disabled(self):
        with Sandbox() as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "disable", PLUGIN, "--scope", "user"], [a for _, a in sb.calls()])

    def test_the_cached_plugin_is_refreshed_when_it_is_installed(self):
        with Sandbox() as sb:
            sb.set_installed_plugins({ROOT_PLUGIN: [{"scope": "user", "installPath": "/nowhere"}]})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            argvs = [a for _, a in sb.calls()]
            self.assertIn(["plugin", "marketplace", "update", "antler"], argvs)
            self.assertIn(["plugin", "update", ROOT_PLUGIN], argvs)

    def test_a_plugin_never_installed_is_not_updated(self):
        with Sandbox() as sb:  # no installed_plugins.json at all
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            argvs = [a for _, a in sb.calls()]
            self.assertIn(["plugin", "marketplace", "update", "antler"], argvs)
            self.assertNotIn(["plugin", "update", ROOT_PLUGIN], argvs)

    def test_bookkeeping_that_lists_other_plugins_only_is_not_updated(self):
        with Sandbox() as sb:
            sb.set_installed_plugins({"something@elsewhere": []})
            sb.run("install.sh")
            self.assertNotIn(["plugin", "update", ROOT_PLUGIN], [a for _, a in sb.calls()])

    def test_unreadable_bookkeeping_still_tries_the_update(self):
        with Sandbox() as sb:
            os.makedirs(sb.plugins_dir)
            with open(os.path.join(sb.plugins_dir, "installed_plugins.json"), "w") as f:
                f.write("{not json")
            sb.run("install.sh")
            self.assertIn(["plugin", "update", ROOT_PLUGIN], [a for _, a in sb.calls()])

    def test_dry_run_runs_no_claude_command(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            r = sb.run("install.sh", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(sb.calls(), [])
            self.assertIn("claude plugin install " + PLUGIN + " --scope local", r.stdout)

    def test_no_skills_still_enables_the_plugin_per_clone(self):
        # --no-skills is the README's plugin route, and the one route on which
        # an organisation's skills would otherwise never reach its clones.
        with Sandbox() as sb:
            present = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            r = sb.run("install.sh", "--no-skills")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(present),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])
            self.assertFalse(os.path.exists(os.path.join(sb.home, ".claude", "skills")))

    def test_a_failed_install_names_the_missing_marketplace(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.fail = "plugin install"
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            failed = [l for l in r.stdout.splitlines()
                      if l.startswith("failed") and "plugin install " + PLUGIN in l]
            self.assertEqual(len(failed), 1, r.stdout)
            self.assertIn("is the marketplace added?  claude plugin marketplace add " + sb.src, failed[0])
            self.assertFalse([l for l in r.stdout.splitlines() if l.startswith("enabled")], r.stdout)

    def test_a_root_below_a_repository_toplevel_installs_from_the_toplevel(self):
        with Sandbox() as sb:
            repo = sb.add_root("work/repo")
            os.makedirs(os.path.join(repo, "sub", "dir"))
            sb.set_projects(org_project("~/work/repo/sub/dir"))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(repo),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])

    def test_a_linked_worktree_resolves_to_its_main_checkout_once(self):
        with Sandbox() as sb:
            main = sb.add_root("work/main")
            sb.add_worktree(main, "work/wt")
            # Two roots, one repository: one enablement, made where Claude
            # Code keeps local scope for both -- the main checkout.
            sb.set_projects(org_project("~/work/wt", "~/work/main"))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(main),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])
            # and a second run reads it back from there
            sb.run("install.sh")
            self.assertEqual(len(installs(sb)), 1)

    def test_uninstall_runs_from_the_toplevel_too(self):
        with Sandbox() as sb:
            main = sb.add_root("work/main")
            sb.add_worktree(main, "work/wt")
            sb.set_projects(org_project("~/work/wt"))
            sb.run("install.sh")
            sb.run("install.sh", "--uninstall")
            self.assertIn((os.path.realpath(main), ["plugin", "uninstall", PLUGIN, "--scope", "local"]),
                          sb.calls())

    def test_without_claude_on_path_the_install_still_succeeds(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            r = sb.run("install.sh", claude=False)
            self.assertEqual(r.returncode, 0, r.stderr)
            # Says what it skipped. Not a bare "claude": every skill path under
            # ~/.claude/skills would satisfy that without the step existing.
            skipped = [l for l in r.stdout.splitlines()
                       if l.startswith("skipped") and "organisation plugins" in l]
            self.assertEqual(len(skipped), 1, r.stdout)
            self.assertIn("claude", skipped[0])
            self.assertEqual(sb.calls(), [])

    def test_uninstall_reverses_the_local_enablement(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(root), ["plugin", "uninstall", PLUGIN, "--scope", "local"]),
                          sb.calls())

    def test_a_marker_pinned_clone_gets_its_organisation_plugin(self):
        with Sandbox() as sb:
            pinned = sb.add_root("work/pinned")
            sb.set_markers([pin(pinned)])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(pinned),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])

    def test_a_clone_that_is_both_a_root_and_pinned_is_enabled_once(self):
        with Sandbox() as sb:
            clone = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_markers([pin(clone)])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [(os.path.realpath(clone),
                                             ["plugin", "install", PLUGIN, "--scope", "local"])])

    def test_a_marker_that_does_not_resolve_is_skipped(self):
        with Sandbox() as sb:
            clone = sb.add_root("work/gone")
            sb.set_markers([{"dir": clone, "file": "", "for": "org:" + ORG, "project": "",
                             "organisation": "", "error": "no marker"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse(installs(sb))

    def test_uninstall_reverses_a_pinned_clone_too(self):
        with Sandbox() as sb:
            pinned = sb.add_root("work/pinned")
            sb.set_markers([pin(pinned)])
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(pinned), ["plugin", "uninstall", PLUGIN, "--scope", "local"]),
                          sb.calls())


    def test_a_leftover_organisation_plugin_is_said_and_left_enabled(self):
        with Sandbox() as sb:
            sb.add_org_plugin("team")
            root = sb.add_root("work/a")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": []},
                                  {"name": "team", "extends": "", "lineage": []}])
            sb.set_projects(org_project("~/work/a"))
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True, "org-team@antler": True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("skipped org-team@antler in " + root, r.stdout)
            self.assertNotIn(["plugin", "uninstall", "org-team@antler", "--scope", "local"],
                             [a for _, a in sb.calls()])



class ASkillIsInstalledWhole(unittest.TestCase):
    """A skill is a directory, not a file: the antler skill is a core SKILL.md
    and the references/ it tells an agent to open. A copy that carried only
    SKILL.md would install a core whose index points at nothing, and the agent
    reading it would be told to open files that are not there."""

    def test_every_file_of_every_skill_reaches_the_installed_copy(self):
        with Sandbox() as sb:
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            src = os.path.join(sb.src, "skills")
            dst = os.path.join(sb.home, ".claude", "skills")
            # The case this guards is in the tree, or the walk below proves nothing.
            self.assertTrue(os.listdir(os.path.join(src, "antler", "references")))
            seen = 0
            for name in os.listdir(src):
                for root, _, files in os.walk(os.path.join(src, name)):
                    for f in files:
                        rel = os.path.relpath(os.path.join(root, f), src)
                        installed = os.path.join(dst, rel)
                        self.assertTrue(os.path.isfile(installed), "%s was not installed" % rel)
                        with open(os.path.join(src, rel), "rb") as a, open(installed, "rb") as b:
                            self.assertEqual(a.read(), b.read(), rel)
                        seen += 1
            self.assertGreater(seen, len(os.listdir(src)))


if __name__ == "__main__":
    unittest.main()
