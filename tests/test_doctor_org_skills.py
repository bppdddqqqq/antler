"""doctor.sh fails when an organisation skill loads everywhere (#167).

Only this section's lines are asserted: the rest of doctor.sh runs against a
sandbox with stub binaries and may warn about anything. `FAIL` is printed only
by bad(), which is what makes doctor.sh exit 1.
"""
import json
import os
import unittest

from installer_sandbox import ORG, ORG_PLUGIN_DIR, Sandbox

PLUGIN = ORG_PLUGIN_DIR + "@antler"


def section(out):
    lines = out.splitlines()
    start = lines.index("Organisation skills")
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def org_project(*roots):
    return [{"name": "p", "organisation": ORG, "roots": list(roots)}]


def enable_locally(root):
    os.makedirs(os.path.join(root, ".claude"))
    with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
        json.dump({"enabledPlugins": {PLUGIN: True}}, f)


class DoctorReportsOrganisationSkills(unittest.TestCase):
    def doctor(self, sb):
        return sb.run("doctor.sh", "--offline")

    def test_an_organisation_skill_in_the_global_directory_fails(self):
        with Sandbox(real_doctor=True) as sb:
            os.makedirs(os.path.join(sb.home, ".claude", "skills", ORG_PLUGIN_DIR))
            r = self.doctor(sb)
            self.assertIn("FAIL", section(r.stdout))
            self.assertIn(ORG_PLUGIN_DIR, section(r.stdout))
            self.assertEqual(r.returncode, 1)

    def test_user_scope_enablement_fails(self):
        with Sandbox(real_doctor=True) as sb:
            os.makedirs(os.path.dirname(sb.settings))
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True}}, f)
            r = self.doctor(sb)
            self.assertIn("FAIL", section(r.stdout))
            self.assertIn(PLUGIN, section(r.stdout))
            self.assertEqual(r.returncode, 1)

    def test_a_root_without_the_plugin_warns(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            out = section(self.doctor(sb).stdout)
            self.assertIn("warn", out)
            self.assertIn("work/a", out)
            self.assertNotIn("FAIL", out)

    def test_a_childs_clone_without_the_parents_plugin_warns(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("team")
            root = sb.add_root("work/t")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": []},
                                  {"name": "team", "extends": ORG, "lineage": [ORG]}])
            sb.set_projects([{"name": "t", "organisation": "team", "roots": ["~/work/t"], "trace": "none"}])
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {"org-team@antler": True}}, f)
            with open(os.path.join(root, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            out = section(self.doctor(sb).stdout)
            self.assertIn(PLUGIN + " is not enabled in " + root, out)
            self.assertNotIn("org-team@antler is not enabled", out)
            self.assertNotIn("FAIL", out)

    def test_another_packs_plugin_reached_through_extends_is_said_as_information(self):
        # Task 9b: team (pack team-pack) extends ORG (pack company-pack), so
        # install.sh enables company-pack's plugin in team's clones. antler
        # says so in organisations[].crossPack; the gate named it, so it is
        # information, never a warning.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/t")
            pinned = sb.add_root("work/pinned")
            cross = [{"plugin": ORG_PLUGIN_DIR, "pack": "company-pack", "through": "team",
                      "extends": ORG, "throughPack": "team-pack"}]
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": [], "crossPack": []},
                                  {"name": "team", "extends": ORG, "lineage": [ORG], "crossPack": cross}])
            sb.set_projects([{"name": "t", "organisation": "team", "roots": ["~/work/t", "~/work/absent"],
                              "trace": "none", "alsoEnabled": []}])
            sb.set_markers([{"dir": pinned, "file": os.path.join(pinned, ".antler.json"), "for": "organisation:team",
                             "organisation": "team", "trace": "none"}])
            result = self.doctor(sb)
            out = section(result.stdout)
            for clone in (root, pinned):
                line = ("  info  %s@company-pack in %s comes from pack company-pack: organisation team (pack team-pack) "
                        "extends %s  (pack add and pack update name this at their gate)") % (ORG_PLUGIN_DIR, clone, ORG)
                self.assertIn(line, out.splitlines())
            self.assertNotIn("work/absent", out)
            self.assertEqual(out.count("  info  "), 2)

    def test_a_lineage_inside_one_pack_says_nothing_of_another(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_root("work/t")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": [], "crossPack": []},
                                  {"name": "team", "extends": ORG, "lineage": [ORG], "crossPack": []}])
            sb.set_projects([{"name": "t", "organisation": "team", "roots": ["~/work/t"], "trace": "none"}])
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("info", out)

    def test_a_clone_of_an_organisation_extending_nothing_names_no_other_plugin(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("team")
            root = sb.add_root("work/t")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": []},
                                  {"name": "team", "extends": "", "lineage": []}])
            sb.set_projects([{"name": "t", "organisation": "team", "roots": ["~/work/t"], "trace": "none"}])
            out = section(self.doctor(sb).stdout)
            self.assertIn("org-team@antler is not enabled in " + root, out)
            self.assertNotIn(PLUGIN, out)

    def test_an_unignored_local_settings_file_warns(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root)
            out = section(self.doctor(sb).stdout)
            self.assertIn("not git-ignored", out)
            self.assertNotIn("FAIL", out)

    def test_a_clone_git_cannot_answer_for_is_not_called_unignored(self):
        # 2026-10-21: in a main checkout git refused check-ignore with exit
        # 128 "this operation must be run in a work tree", and doctor read
        # that as "not ignored" although two exclude rules covered the file.
        # core.bare makes git give the same answer here.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root)
            sb.git("-C", root, "config", "core.bare", "true")
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("not git-ignored", out)
            self.assertIn("cannot tell whether " + root + "/.claude/settings.local.json is git-ignored", out)
            self.assertNotIn("FAIL", out)

    def test_an_exported_git_dir_does_not_answer_the_ignore_check(self):
        # Final review, finding 12: check-ignore runs with the same GIT_*
        # scrub as every other query here. Answered through an exported
        # GIT_DIR, the decoy's exclude file vouched for the clone.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            decoy = sb.add_root("work/decoy")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root)
            with open(os.path.join(decoy, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            sb.extra_env["GIT_DIR"] = os.path.join(decoy, ".git")
            out = section(self.doctor(sb).stdout)
            self.assertIn("not git-ignored", out)

    def cache(self, sb, *skills):
        """A cached antler plugin carrying these skills, listed in installed_plugins.json."""
        path = os.path.join(sb.tmp, "cache", "antler", "1.0.0")
        for s in skills:
            os.makedirs(os.path.join(path, "skills", s))
        os.makedirs(path, exist_ok=True)
        sb.set_installed_plugins({"antler@antler":
                                  [{"scope": "user", "installPath": path}]})
        return path

    def test_a_cached_plugin_still_carrying_an_organisation_skill_fails(self):
        with Sandbox(real_doctor=True) as sb:
            path = self.cache(sb, "antler", ORG_PLUGIN_DIR)
            r = self.doctor(sb)
            out = section(r.stdout)
            self.assertIn("FAIL", out)
            self.assertIn(ORG_PLUGIN_DIR + " is in the cached antler plugin (" + path + ")", out)
            self.assertIn("claude plugin update antler@antler", out)
            self.assertEqual(r.returncode, 1)

    def test_a_cached_plugin_without_organisation_skills_adds_no_fail(self):
        with Sandbox(real_doctor=True) as sb:
            self.cache(sb, "antler", "reviewing-a-pull-request")
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("FAIL", out)
            self.assertIn("no organisation skill loads outside its own clones", out)

    def test_unreadable_plugin_bookkeeping_says_nothing(self):
        with Sandbox(real_doctor=True) as sb:
            os.makedirs(sb.plugins_dir)
            with open(os.path.join(sb.plugins_dir, "installed_plugins.json"), "w") as f:
                f.write("{not json")
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("FAIL", out)

    def test_a_worktree_root_is_checked_at_its_main_checkout(self):
        with Sandbox(real_doctor=True) as sb:
            main = sb.add_root("work/main")
            sb.add_worktree(main, "work/wt")
            sb.set_projects(org_project("~/work/wt", "~/work/main"))
            enable_locally(main)
            with open(os.path.join(main, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("warn", out)
            self.assertEqual(out.count("ok    " + PLUGIN + " in "), 1, out)

    def test_a_root_absent_from_this_machine_is_not_reported(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_projects(org_project("~/work/missing"))
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("warn", out)
            self.assertNotIn("work/missing", out)

    def test_a_clean_enabled_root_is_ok(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root)
            with open(os.path.join(root, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("FAIL", out)
            self.assertNotIn("warn", out)
            self.assertIn("ok", out)
            self.assertIn(PLUGIN + " in " + root, out)

    def test_a_pinned_clone_without_the_plugin_warns(self):
        with Sandbox(real_doctor=True) as sb:
            clone = sb.add_root("work/pinned")
            sb.set_markers([{"dir": clone, "file": os.path.join(clone, ".antler.json"),
                             "for": "org:" + ORG, "project": "", "organisation": ORG}])
            out = section(self.doctor(sb).stdout)
            self.assertIn("is not enabled in " + clone, out)
            self.assertNotIn("FAIL", out)

    def test_a_marker_that_does_not_resolve_is_not_reported(self):
        with Sandbox(real_doctor=True) as sb:
            clone = sb.add_root("work/gone")
            sb.set_markers([{"dir": clone, "file": "", "for": "org:" + ORG, "project": "",
                             "organisation": "", "error": "no marker"}])
            out = section(self.doctor(sb).stdout)
            self.assertNotIn("work/gone", out)

    def test_profile_warnings_are_reported(self):
        with Sandbox(real_doctor=True) as sb:
            sb.set_warnings(["profile x: sources.s.api is not a profile key and is ignored; "
                             "check its spelling"])
            r = self.doctor(sb)
            warned = [l for l in r.stdout.splitlines()
                      if l.lstrip().startswith("warn") and "sources.s.api" in l]
            self.assertEqual(len(warned), 1, r.stdout)
            self.assertIn("antler profile import --force", r.stdout)
            # An older antler cannot read a "3.0" profile, so the re-import
            # hint says to rebuild every checkout on PATH first.
            self.assertIn("rebuilt from this release", r.stdout)

    def test_a_plugin_for_an_organisation_the_clone_no_longer_binds_warns(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("team")
            root = sb.add_root("work/a")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": []},
                                  {"name": "team", "extends": "", "lineage": []}])
            sb.set_projects(org_project("~/work/a"))
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True, "org-team@antler": True}}, f)
            with open(os.path.join(root, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("org-team@antler is enabled in " + root +
                          ", but nothing this clone resolves to binds organisation team", out)
            self.assertIn("(cd " + os.path.realpath(root) +
                          " && claude plugin uninstall org-team@antler --scope local)", out)
            self.assertIn("claude plugin disable org-team@antler --scope local", out)
            self.assertNotIn(PLUGIN + " is enabled in", out)
            self.assertNotIn("FAIL", out)

    def skill_pack(self, sb, error=False):
        d = sb.add_pack_plugin("example-pack", "project-p")
        r = {"name": "example-pack", "source": "git", "origin": "git x@main", "version": "1.0.0",
             "installed": "2026-10-15T00:00:00Z", "dir": d, "marketplace": "example-pack",
             "plugins": ["project-p"], "profiles": []}
        if error:
            r["marketplace"], r["plugins"], r["error"] = "", [], "broken"
        sb.set_packs([r])

    def test_a_project_root_without_its_skill_plugin_warns(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            self.skill_pack(sb)
            sb.set_projects([{"name": "p", "organisation": ORG, "roots": ["~/work/a"],
                              "skills": [{"plugin": "project-p", "marketplace": "example-pack"}]}])
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("project-p@example-pack is not enabled in " + root + " -- its project skills are missing there", out)
            self.assertNotIn("FAIL", out)

    def test_a_project_root_with_its_skill_plugin_is_ok(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            self.skill_pack(sb)
            sb.set_projects([{"name": "p", "organisation": ORG, "roots": ["~/work/a"],
                              "skills": [{"plugin": "project-p", "marketplace": "example-pack"}]}])
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True, "project-p@example-pack": True}}, f)
            with open(os.path.join(root, ".git", "info", "exclude"), "a") as f:
                f.write(".claude/settings.local.json\n")
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("project-p@example-pack in " + root, out)
            self.assertNotIn("warn", out)

    def enable_leftover(self, sb, root):
        os.makedirs(os.path.join(root, ".claude"))
        with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
            json.dump({"enabledPlugins": {PLUGIN: True, "project-p@example-pack": True}}, f)
        with open(os.path.join(root, ".git", "info", "exclude"), "a") as f:
            f.write(".claude/settings.local.json\n")

    def test_a_skill_plugin_no_project_of_the_clone_names_any_more_warns(self):
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            self.skill_pack(sb)
            sb.set_projects(org_project("~/work/a"))
            self.enable_leftover(sb, root)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("project-p@example-pack is enabled in " + root +
                          ", but no project this clone belongs to names it in its skills", out)
            self.assertIn("(cd " + os.path.realpath(root) +
                          " && claude plugin uninstall project-p@example-pack --scope local)", out)
            self.assertNotIn("FAIL", out)

    def test_a_skill_plugin_of_a_broken_pack_is_not_called_a_leftover(self):
        # antler names no skill from a pack it cannot read; that silence is
        # not the project dropping the plugin.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            self.skill_pack(sb, error=True)
            # Still registered with Claude Code, so the marketplace is ours.
            d = os.path.join(sb.packs_dir(), "example-pack")
            sb.set_known_marketplaces({"example-pack": {"source": {"source": "directory", "path": d},
                                                        "installLocation": d}})
            sb.set_projects(org_project("~/work/a"))
            self.enable_leftover(sb, root)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertNotIn("project-p@example-pack is enabled in", out)

    def test_a_project_plugin_of_a_removed_pack_is_reported_on_every_run(self):
        # Right after `pack remove` the marketplace is still registered with
        # Claude Code, and the plugin is said; ./install.sh then removes the
        # marketplace, and the id left in the clone's settings was never
        # said again -- a plugin that is said, never removed, has to be said
        # until the person removes it.
        with Sandbox(real_doctor=True) as sb:
            root = sb.add_root("work/a")
            sb.set_packs([])
            sb.set_projects(org_project("~/work/a"))
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True, "project-p@example-pack": True}}, f)
            d = os.path.join(sb.packs_dir(), "example-pack")
            registered = {"example-pack": {"source": {"source": "directory", "path": d}, "installLocation": d}}
            for known in (registered, {"someone-else": {"source": {"source": "directory", "path": "/elsewhere"}}}):
                sb.set_known_marketplaces(known)
                out = section(sb.run("doctor.sh", "--offline").stdout)
                self.assertIn("project-p@example-pack is enabled in " + root +
                              ", but no project this clone belongs to names it in its skills", out)
            # Only a marketplace Claude Code does not know is the one a
            # removed pack leaves behind: one it does know is someone else's.
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {PLUGIN: True, "project-p@someone-else": True}}, f)
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertNotIn("project-p@someone-else is enabled in", out)


if __name__ == "__main__":
    unittest.main()


class DoctorReportsABrokenChild(unittest.TestCase):
    def test_a_clone_of_an_organisation_that_does_not_resolve_warns(self):
        # extends set, lineage [] -- install.sh enables nothing there (final
        # review 12), and doctor.sh says why rather than staying quiet or
        # asking for the plugin to be enabled.
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("team")
            root = sb.add_root("work/t")
            sb.set_organisations([{"name": ORG, "extends": "", "lineage": []},
                                  {"name": "team", "extends": ORG + "-gone", "lineage": []}])
            sb.set_projects([{"name": "t", "organisation": "team", "roots": ["~/work/t"], "trace": "none"}])
            out = section(sb.run("doctor.sh", "--offline").stdout)
            self.assertIn("organisation team does not resolve, so org-team is not enabled in " + root, out)
            self.assertIn("antler context --list", out)
            self.assertNotIn("org-team@antler is not enabled", out)
            self.assertNotIn("FAIL", out)
