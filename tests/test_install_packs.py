"""install.sh registers each installed pack as its own Claude Code marketplace,
and enables a pack's organisation plugin in that organisation's clones (ruling 18).

The packs come from `antler context --list --json`'s `packs` rows, which the
stub antler answers from the sandbox's context document; every claude call is
recorded by the stub claude and asserted here.
"""
import json
import os
import unittest

from installer_sandbox import Sandbox

PACK = "example-pack"
ORG = "example-org"
PLUGIN = "org-" + ORG


def row(sb, name=PACK, plugins=(PLUGIN,), **extra):
    """A pack row as context --list --json emits it, with its directory made."""
    d = os.path.join(sb.packs_dir(), name)
    for p in plugins:
        sb.add_pack_plugin(name, p)
    os.makedirs(d, exist_ok=True)
    r = {"name": name, "source": "git", "origin": "git https://example.invalid/%s.git@main" % name,
         "version": "1.0.0", "installed": "2026-10-15T00:00:00Z", "dir": d,
         "marketplace": name if plugins else "", "plugins": list(plugins), "profiles": []}
    r.update(extra)
    return r


def org_project(*roots):
    return [{"name": "p", "organisation": ORG, "roots": list(roots)}]


def marketplace_calls(sb):
    return [argv for _, argv in sb.calls() if argv[:2] == ["plugin", "marketplace"]]


def directory_marketplace(path):
    return {"source": {"source": "directory", "path": path}, "installLocation": path,
            "lastUpdated": "2026-10-15T00:00:00.000Z"}


def enable_locally(root, *ids):
    os.makedirs(os.path.join(root, ".claude"), exist_ok=True)
    with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
        json.dump({"enabledPlugins": {i: True for i in ids}}, f)


def checkout_plugin(sb, org=ORG):
    d = os.path.join(sb.src, "plugins", "org-" + org, ".claude-plugin")
    os.makedirs(d)
    with open(os.path.join(d, "plugin.json"), "w") as f:
        json.dump({"name": "org-" + org, "version": "0.0.0"}, f)


class InstallRegistersPacks(unittest.TestCase):
    def test_a_pack_with_plugins_is_added_as_a_marketplace(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "marketplace", "add", r0["dir"]], marketplace_calls(sb))
            self.assertNotIn(["plugin", "marketplace", "update", PACK], marketplace_calls(sb))

    def test_a_known_pack_marketplace_is_updated_not_added(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            sb.set_known_marketplaces({PACK: directory_marketplace(r0["dir"])})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            calls = marketplace_calls(sb)
            self.assertIn(["plugin", "marketplace", "update", PACK], calls)
            self.assertNotIn(["plugin", "marketplace", "add", r0["dir"]], calls)

    def test_an_unreadable_known_marketplaces_file_adds_nothing(self):
        # Final review finding 8: unreadable is not "unknown to Claude Code".
        # Adding then could register a second copy of a marketplace that is
        # registered already; doctor.sh says the file cannot be read.
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            os.makedirs(sb.plugins_dir, exist_ok=True)
            with open(os.path.join(sb.plugins_dir, "known_marketplaces.json"), "w") as f:
                f.write("{not json")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn(["plugin", "marketplace", "add", r0["dir"]], marketplace_calls(sb))
            self.assertIn("known_marketplaces.json cannot be read", r.stdout)

    def test_a_pack_without_plugins_is_no_marketplace(self):
        with Sandbox() as sb:
            sb.set_packs([row(sb, plugins=())])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertNotIn(PACK, json.dumps(marketplace_calls(sb)))

    def test_an_organisation_plugin_from_a_pack_is_enabled_under_the_packs_marketplace(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_packs([row(sb)])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(root),
                           ["plugin", "install", PLUGIN + "@" + PACK, "--scope", "local"]), sb.calls())
            self.assertNotIn("--scope user", " ".join(" ".join(a) for _, a in sb.calls()
                                                       if a[:2] == ["plugin", "install"]))

    def test_the_marketplace_is_added_before_its_plugin_is_installed(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            r0 = row(sb)
            sb.set_packs([r0])
            sb.run("install.sh")
            argvs = [a for _, a in sb.calls()]
            add = argvs.index(["plugin", "marketplace", "add", r0["dir"]])
            install = argvs.index(["plugin", "install", PLUGIN + "@" + PACK, "--scope", "local"])
            self.assertLess(add, install)

    def test_a_pack_plugin_replaces_the_checkouts_and_uninstalls_the_old_id(self):
        with Sandbox() as sb:
            checkout_plugin(sb)
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, PLUGIN + "@antler")
            sb.set_packs([row(sb)])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            top = os.path.realpath(root)
            calls = sb.calls()
            self.assertIn((top, ["plugin", "install", PLUGIN + "@" + PACK, "--scope", "local"]), calls)
            self.assertIn((top, ["plugin", "uninstall", PLUGIN + "@antler", "--scope", "local"]), calls)
            self.assertNotIn((top, ["plugin", "install", PLUGIN + "@antler", "--scope", "local"]), calls)

    def test_the_checkout_plugin_is_used_when_no_pack_provides_it(self):
        with Sandbox() as sb:
            checkout_plugin(sb)
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_packs([row(sb, plugins=("org-other",))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            installs = [(c, a) for c, a in sb.calls() if a[:2] == ["plugin", "install"]]
            self.assertEqual(installs, [(os.path.realpath(root),
                                         ["plugin", "install", PLUGIN + "@antler", "--scope", "local"])])

    def test_an_antler_that_names_no_plugin_enables_none(self):
        # organisations[].plugin is the whole decision (final fix wave I1):
        # an antler from before it, emitting no such key, enables nothing,
        # never the checkout's copy in its place.
        with Sandbox() as sb:
            sb.antler_emits_plugin = False
            checkout_plugin(sb)
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]], sb.calls())

    def test_an_antler_older_than_the_scripts_is_said_by_both(self):
        # A row of organisations[] without plugin is a bin/antler built
        # before the key: said once by install.sh as skipped and warned by
        # doctor.sh with the rebuild command, never read as silence.
        with Sandbox(real_doctor=True) as sb:
            sb.antler_emits_plugin = False
            checkout_plugin(sb)
            sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_organisations([{"name": ORG}])
            r = sb.run("install.sh", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            said = [l for l in r.stdout.splitlines() if "predates this checkout's scripts" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("skipped", said[0])
            self.assertIn("rebuild with ./dev/build-go.sh", said[0])
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]], sb.calls())
            d = sb.run("doctor.sh", "--offline")
            self.assertIn("bin/antler predates this checkout's scripts; rebuild with ./dev/build-go.sh", d.stdout)

    def test_the_checkouts_plugin_left_on_for_a_pack_organisation_that_gets_none_is_a_leftover(self):
        # What an install from before organisations[].plugin enabled: the
        # checkout's copy, for a pack's organisation whose pack ships none.
        # Said, never removed, and never installed again.
        with Sandbox() as sb:
            checkout_plugin(sb)
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_organisations([{"name": ORG, "plugin": None}])
            enable_locally(root, PLUGIN + "@antler")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("%s@antler in %s  (nothing this clone resolves to binds it" % (PLUGIN, os.path.realpath(root)),
                          r.stdout)
            self.assertIn("(organisation %s is a pack's, and its pack ships no %s or cannot be read now -- antler pack "
                          "list says; this checkout's is never used for it)" % (ORG, PLUGIN), r.stdout)
            self.assertFalse([a for _, a in sb.calls() if a[:2] in (["plugin", "install"], ["plugin", "uninstall"])],
                             sb.calls())

    def test_the_first_pack_by_name_wins_when_two_provide_a_plugin(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_packs([row(sb, name="b-pack"), row(sb, name="a-pack")])
            sb.run("install.sh")
            installs = [a for _, a in sb.calls() if a[:2] == ["plugin", "install"]]
            self.assertEqual(installs, [["plugin", "install", PLUGIN + "@a-pack", "--scope", "local"]])

    def test_a_broken_packs_plugin_is_left_enabled_where_it_is(self):
        # Its row carries an error and no marketplace: the pack is coming back
        # (or is the person's to fix), so neither the plugin nor the
        # marketplace may be taken away on its account.
        with Sandbox() as sb:
            checkout_plugin(sb)
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, PLUGIN + "@" + PACK)
            d = os.path.join(sb.packs_dir(), PACK)
            sb.set_packs([{"name": PACK, "dir": d, "source": "", "origin": "", "version": "",
                           "installed": "", "marketplace": "", "plugins": [], "profiles": [],
                           "error": "an interrupted update left it only as an .old- copy"}])
            sb.set_known_marketplaces({PACK: directory_marketplace(d)})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            argvs = [a for _, a in sb.calls()]
            self.assertNotIn(["plugin", "uninstall", PLUGIN + "@" + PACK, "--scope", "local"], argvs)
            self.assertNotIn(["plugin", "marketplace", "remove", PACK], argvs)
            self.assertNotIn(["plugin", "install", PLUGIN + "@antler", "--scope", "local"], argvs)

    def test_a_removed_packs_marketplace_is_unregistered(self):
        with Sandbox() as sb:
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "marketplace", "remove", "gone-pack"], marketplace_calls(sb))

    def test_a_removed_packs_plugin_is_uninstalled_before_its_marketplace_goes(self):
        with Sandbox() as sb:
            checkout_plugin(sb)
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, PLUGIN + "@gone-pack")
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            sb.run("install.sh")
            argvs = [a for _, a in sb.calls()]
            uninstall = argvs.index(["plugin", "uninstall", PLUGIN + "@gone-pack", "--scope", "local"])
            remove = argvs.index(["plugin", "marketplace", "remove", "gone-pack"])
            self.assertLess(uninstall, remove)
            self.assertIn(["plugin", "install", PLUGIN + "@antler", "--scope", "local"], argvs)

    def test_a_marketplace_outside_the_packs_dir_is_never_removed(self):
        with Sandbox() as sb:
            elsewhere = os.path.join(sb.home, "elsewhere", "gone-pack")
            sb.set_known_marketplaces({
                "gone-pack": directory_marketplace(elsewhere),
                "official": {"source": {"source": "github", "repo": "example/official"},
                             "installLocation": os.path.join(sb.plugins_dir, "marketplaces", "official")},
            })
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for a in marketplace_calls(sb) if a[2] == "remove"])

    def test_nothing_is_removed_when_antler_lists_no_packs_at_all(self):
        # An older antler, or one that failed: no packs key is not "every pack is gone".
        with Sandbox() as sb:
            del sb.context_doc["packs"]
            sb._write_context()
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for a in marketplace_calls(sb) if a[2] == "remove"])

    def test_dry_run_prints_the_marketplace_calls(self):
        with Sandbox() as sb:
            r0 = row(sb)
            sb.set_packs([r0])
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            r = sb.run("install.sh", "--dry-run")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(sb.calls(), [])
            self.assertIn("claude plugin marketplace add " + r0["dir"], r.stdout)
            self.assertIn("claude plugin marketplace remove gone-pack", r.stdout)

    def test_uninstall_reverses_a_pack_plugin(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_packs([row(sb)])
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(root),
                           ["plugin", "uninstall", PLUGIN + "@" + PACK, "--scope", "local"]), sb.calls())

    def test_an_organisation_plugin_from_a_pack_at_user_scope_is_disabled(self):
        with Sandbox() as sb:
            sb.set_packs([row(sb)])
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {PLUGIN + "@" + PACK: True,
                                              PLUGIN + "@gone-pack": True,
                                              PLUGIN + "@someone-else": True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            disabled = [a[2] for _, a in sb.calls() if a[:2] == ["plugin", "disable"]]
            self.assertEqual(sorted(disabled), [PLUGIN + "@" + PACK, PLUGIN + "@gone-pack"])

    def test_a_pack_project_plugin_at_user_scope_is_disabled(self):
        # Final review finding 7: a project plugin from a pack leaks into
        # every repository at user scope just as an organisation's does.
        with Sandbox() as sb:
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {"project-p@" + PACK: True,
                                              "project-p@someone-else": True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            disabled = [a[2] for _, a in sb.calls() if a[:2] == ["plugin", "disable"]]
            self.assertEqual(disabled, ["project-p@" + PACK])

    def conflicting(self, sb, entry):
        checkout_plugin(sb)
        root = sb.add_root("work/a")
        sb.set_projects(org_project("~/work/a"))
        r0 = row(sb)
        sb.set_packs([r0])
        sb.set_known_marketplaces({PACK: entry})
        r = sb.run("install.sh")
        self.assertEqual(r.returncode, 0, r.stderr)
        argvs = [a for _, a in sb.calls()]
        self.assertNotIn(["plugin", "marketplace", "update", PACK], argvs)
        self.assertNotIn(["plugin", "marketplace", "add", r0["dir"]], argvs)
        self.assertNotIn(["plugin", "install", PLUGIN + "@" + PACK, "--scope", "local"], argvs)
        # The checkout's copy is never a pack organisation's fallback, not
        # even while the pack's name is taken (final fix wave I1): its
        # plugin is the pack's or none.
        self.assertNotIn(["plugin", "install", PLUGIN + "@antler", "--scope", "local"], argvs)
        self.assertIn("claude plugin marketplace remove " + PACK, r.stdout)
        return root

    def test_a_github_marketplace_of_the_packs_name_is_a_conflict(self):
        with Sandbox() as sb:
            self.conflicting(sb, {"source": {"source": "github", "repo": "example/" + PACK},
                                  "installLocation": os.path.join(sb.plugins_dir, "marketplaces", PACK)})

    def test_a_directory_marketplace_of_the_packs_name_elsewhere_is_a_conflict(self):
        with Sandbox() as sb:
            self.conflicting(sb, directory_marketplace(os.path.join(sb.home, "elsewhere", PACK)))

    def test_a_conflicting_names_plugin_is_never_uninstalled(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, PLUGIN + "@" + PACK)
            sb.set_packs([row(sb)])
            sb.set_known_marketplaces({PACK: directory_marketplace(os.path.join(sb.home, "elsewhere"))})
            sb.run("install.sh")
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "uninstall"]])

    def test_a_gone_packs_plugin_with_no_other_provider_is_uninstalled(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, PLUGIN + "@gone-pack", PLUGIN + "@someone-else")
            gone = os.path.join(sb.packs_dir(), "gone-pack")
            sb.set_known_marketplaces({"gone-pack": directory_marketplace(gone)})
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            top = os.path.realpath(root)
            uninstalls = [(c, a) for c, a in sb.calls() if a[:2] == ["plugin", "uninstall"]]
            self.assertEqual(uninstalls, [(top, ["plugin", "uninstall", PLUGIN + "@gone-pack", "--scope", "local"])])
            self.assertIn("its pack is no longer installed", r.stdout)
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]])

    def test_a_broken_packs_organisation_plugin_at_user_scope_is_disabled(self):
        # The reviewer's probe: the row is there with no marketplace, and the
        # registration still points at its directory.
        with Sandbox() as sb:
            r0 = row(sb)
            r0["marketplace"], r0["error"] = "", "broken"
            sb.set_packs([r0])
            sb.set_known_marketplaces({PACK: directory_marketplace(r0["dir"])})
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {PLUGIN + "@" + PACK: True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            argvs = [a for _, a in sb.calls()]
            self.assertIn(["plugin", "disable", PLUGIN + "@" + PACK, "--scope", "user"], argvs)
            # Still not removed: its row is there.
            self.assertNotIn(["plugin", "marketplace", "remove", PACK], argvs)

    def skill_project(self, sb, *roots, marketplace=PACK, trace=None):
        p = {"name": "p", "organisation": ORG, "roots": list(roots),
             "skills": [{"plugin": "project-p", "marketplace": marketplace}]}
        if trace:
            p["trace"] = trace
        sb.set_projects([p])

    def test_a_projects_skill_plugin_is_enabled_in_its_clones_under_the_packs_marketplace(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            self.skill_project(sb, "~/work/a")
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(root),
                           ["plugin", "install", "project-p@" + PACK, "--scope", "local"]), sb.calls())
            self.assertIn("project-p@" + PACK + " in " + root + "  (local scope)", r.stdout)

    def test_a_removed_packs_project_plugin_is_said_after_its_marketplace_is_gone(self):
        # Said, never removed, so it has to be said every run: the marketplace
        # a removed pack leaves is taken out of Claude Code, and the id left in
        # the clone's settings is then under no marketplace at all.
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            sb.set_packs([row(sb)])
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.local.json"), "w") as f:
                json.dump({"enabledPlugins": {"project-p@gone-pack": True}}, f)
            sb.set_known_marketplaces({PACK: directory_marketplace(os.path.join(sb.packs_dir(), PACK))})
            for _ in range(2):
                r = sb.run("install.sh")
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertIn("project-p@gone-pack in " + root + "  (no project this clone belongs to names it", r.stdout)
            self.assertFalse([a for _, a in sb.calls() if "uninstall" in a and "project-p@gone-pack" in a])

    def test_a_skill_from_a_marketplace_no_pack_row_names_is_not_enabled(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            self.skill_project(sb, "~/work/a", marketplace="gone-pack")
            sb.set_packs([row(sb)])
            sb.run("install.sh")
            self.assertFalse([a for _, a in sb.calls() if "project-p@gone-pack" in a])

    def test_a_skill_whose_marketplace_is_somewhere_else_is_not_enabled(self):
        with Sandbox() as sb:
            sb.add_root("work/a")
            self.skill_project(sb, "~/work/a")
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            sb.set_known_marketplaces({PACK: directory_marketplace(os.path.join(sb.home, "elsewhere"))})
            sb.run("install.sh")
            self.assertFalse([a for _, a in sb.calls() if "project-p@" + PACK in a])

    def test_a_projects_skill_plugin_is_enabled_in_a_clone_pinned_to_the_project(self):
        with Sandbox() as sb:
            clone = sb.add_root("work/pinned")
            self.skill_project(sb)
            sb.set_markers([{"dir": clone, "file": os.path.join(clone, ".antler.json"), "for": "p",
                             "project": "p", "organisation": ORG, "trace": "none"}])
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(clone),
                           ["plugin", "install", "project-p@" + PACK, "--scope", "local"]), sb.calls())

    def test_an_enabled_skill_plugin_is_kept_and_installed_once(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sub = os.path.join(root, "sub")
            os.makedirs(sub)
            self.skill_project(sb, "~/work/a", "~/work/a/sub")
            enable_locally(root, "project-p@" + PACK)
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for _, a in sb.calls() if "project-p@" + PACK in a and a[1] == "install"])
            self.assertEqual(r.stdout.count("project-p@" + PACK + " in "), 1, r.stdout)
            self.assertIn("kept    project-p@" + PACK, r.stdout)

    def commit_skill(self, sb, root):
        path = os.path.join(root, ".claude", "settings.json")
        os.makedirs(os.path.dirname(path))
        with open(path, "w") as f:
            json.dump({"enabledPlugins": {"project-p@" + PACK: True}}, f)
        sb.commit(root, ".claude/settings.json")

    def test_a_skill_plugin_committed_in_a_tracked_clone_is_not_enabled_again_locally(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            self.skill_project(sb, "~/work/a", trace="tracked")
            self.commit_skill(sb, root)
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for _, a in sb.calls() if "project-p@" + PACK in a and a[1] == "install"])
            self.assertIn("project-p@" + PACK + " in " + root + "  (committed in .claude/settings.json)", r.stdout)

    def test_a_skill_plugin_committed_under_trace_none_is_still_enabled_locally(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            self.skill_project(sb, "~/work/a", trace="none")
            self.commit_skill(sb, root)
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            sb.run("install.sh")
            self.assertIn((os.path.realpath(root),
                           ["plugin", "install", "project-p@" + PACK, "--scope", "local"]), sb.calls())

    def test_uninstall_removes_a_projects_skill_plugin(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            self.skill_project(sb, "~/work/a")
            enable_locally(root, "project-p@" + PACK)
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn((os.path.realpath(root),
                           ["plugin", "uninstall", "project-p@" + PACK, "--scope", "local"]), sb.calls())

    def test_a_skill_plugin_no_project_of_the_clone_names_is_said_and_not_removed(self):
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            sb.set_projects(org_project("~/work/a"))
            enable_locally(root, "project-p@" + PACK)
            sb.set_packs([row(sb, plugins=(PLUGIN, "project-p"))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertFalse([a for _, a in sb.calls() if "project-p@" + PACK in a])
            self.assertIn("project-p@" + PACK + " in " + root +
                          "  (no project this clone belongs to names it; doctor.sh says how to remove it)", r.stdout)

    def test_a_skill_plugin_still_enabled_from_another_of_our_packs_is_said_as_a_leftover(self):
        # Task 10 fix round 1: project-p@old-pack beside the project-p@new-pack
        # antler names loads the skills twice; it is said, never removed.
        with Sandbox() as sb:
            root = sb.add_root("work/a")
            self.skill_project(sb, "~/work/a", marketplace="new-pack")
            enable_locally(root, "project-p@new-pack", "project-p@old-pack")
            sb.set_packs([row(sb, name="new-pack", plugins=("project-p",)),
                          row(sb, name="old-pack", plugins=("project-p",))])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn("project-p@old-pack in " + root +
                          "  (no project this clone belongs to names it; doctor.sh says how to remove it)", r.stdout)
            self.assertNotIn("project-p@new-pack in " + root + "  (no project", r.stdout)
            self.assertIn("kept    project-p@new-pack in " + root, r.stdout)
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "uninstall"]])


if __name__ == "__main__":
    unittest.main()
