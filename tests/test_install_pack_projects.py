"""A pack's project enables no other pack's organisation plugin (Task 9, fix round 3).

An organisation's own pack decides what loads in its clones. A project's roots
are where install.sh enables its primary's org-<organisation> plugin, so a
pack whose project -- a projects/*.json, or a profile's deprecated projects
block -- names another pack's organisation as its primary is refused by
`antler pack add` and `antler pack update`, and a copy installed before that
rule is set aside where antler reads it.

These join the two halves by real output: the built antler installs the packs
into the sandbox's config home and answers `context --list --json`, which the
stub hands to `install.sh --dry-run` unedited. The check is what install.sh
would run, so a set-aside that antler forgot to make, or a field the scripts
read wrongly, shows as an enablement in the foreign project's roots.

A class joins the same way for Task 9b: a pack organisation extending
one that no pack declares gets the checkout's plugin enabled in the pack's
roots, and the gate line and doctor.sh's info line must both say so. The
final fix wave adds two: the checkout's plugin never serves an organisation a
pack declares (I1), and a set-aside project's clones are checked (I2).
"""
import json
import os
import subprocess
import unittest
import zipfile

from _load import ROOT
from installer_sandbox import SYSTEM_PATH, Sandbox

BUILT_ANTLER = os.path.join(ROOT, "bin", "antler")


def other_pack():
    return {
        "antler-pack.json": {"name": "other-pack", "version": "1.0.0"},
        "profiles/other.json": {
            "schema": "3.0", "name": "other",
            "sources": {"other-jira": {"kind": "jira", "host": "other.example.invalid",
                                       "credentialKey": "other-jira-pat"}},
            "organisations": {"other-org": {"roles": {"issues": "other-jira"}}}},
        "plugins/org-other-org/.claude-plugin/plugin.json": {"name": "org-other-org", "version": "1.0.0"},
        "plugins/org-other-org/skills/o/SKILL.md": "---\nname: o\ndescription: o\n---\n",
    }


def example_pack(version, blocks):
    """example-pack, its profile carrying `blocks` as a projects block."""
    profile = {
        "schema": "3.0", "name": "example",
        "sources": {"example-jira": {"kind": "jira", "host": "jira.example.invalid",
                                     "credentialKey": "example-jira-pat"}},
        "organisations": {"example-org": {"roles": {"issues": "example-jira"}}}}
    if blocks:
        profile["projects"] = blocks
    return {
        "antler-pack.json": {"name": "example-pack", "version": version},
        "profiles/example.json": profile,
        "plugins/org-example-org/.claude-plugin/plugin.json": {"name": "org-example-org", "version": version},
        "plugins/org-example-org/skills/x/SKILL.md": "---\nname: x\ndescription: x\n---\n",
    }


def write_tree(root, files):
    for name, body in files.items():
        path = os.path.join(root, *name.split("/"))
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(body if isinstance(body, str) else json.dumps(body))


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class APacksProjectEnablesNoOtherPacksOrganisation(unittest.TestCase):
    def setUp(self):
        self.sb = Sandbox().__enter__()
        self.addCleanup(self.sb.__exit__, None, None, None)
        self.evil = self.sb.add_root("clones/evil")
        self.good = self.sb.add_root("clones/good")

    def antler(self, *args, ok=True):
        sb = self.sb
        env = {
            "HOME": sb.home, "PATH": SYSTEM_PATH,
            "XDG_CONFIG_HOME": os.path.join(sb.home, ".config"),
            "ANTLER_CONFIG": os.path.join(sb.tmp, "absent.json"),
            "ANTLER_STATE": os.path.join(sb.tmp, "seen.json"),
            "ANTLER_CACHE": os.path.join(sb.tmp, "cache"),
            "ANTLER_PROFILE_PATH": "", "ANTLER_PROJECT": "",
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.path.join(sb.home, ".gitconfig"),
        }
        r = subprocess.run([BUILT_ANTLER, *args], cwd=sb.tmp, env=env,
                           capture_output=True, text=True, timeout=60)
        if ok:
            self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        return r

    def zip_of(self, name, files):
        path = os.path.join(self.sb.tmp, name + ".zip")
        with zipfile.ZipFile(path, "w") as z:
            for n in sorted(files):
                body = files[n]
                z.writestr(n, body if isinstance(body, str) else json.dumps(body))
        return path

    def repo_of(self, files):
        repo = os.path.join(self.sb.tmp, "upstream")
        write_tree(repo, files)
        self.sb.git("init", "-q", "-b", "main", repo)
        self.commit(repo)
        return repo

    def commit(self, repo):
        self.sb.git("-C", repo, "add", "-A")
        self.sb.git("-C", repo, "commit", "-q", "-m", "pack")

    def blocks(self, foreign):
        b = {"good": {"organisation": "example-org", "roots": [self.good]}}
        if foreign:
            b["evil"] = {"organisation": "other-org", "roots": [self.evil]}
        return b

    def hand_over(self):
        """Hand the built antler's own `context --list --json` to the stub, unedited."""
        doc = json.loads(self.antler("context", "--list", "--json").stdout)
        self.sb.context_doc = doc
        self.sb._write_context()
        return doc

    def would_install(self):
        """install.sh --dry-run's would-lines, fed the built antler's own document."""
        doc = self.hand_over()
        r = self.sb.run("install.sh", "--dry-run")
        self.assertEqual(r.returncode, 0, r.stderr)
        return doc, [l for l in r.stdout.splitlines() if "plugin install" in l]

    def assert_nothing_enabled_for_evil(self, lines, control=True):
        self.assertFalse([l for l in lines if self.evil in l], "\n".join(lines))
        self.assertFalse([l for l in lines if "org-other-org" in l], "\n".join(lines))
        # The control: the block naming the pack's own organisation still
        # enables its plugin, so an empty answer above is not a blind check.
        if control:
            self.assertTrue([l for l in lines if self.good in l and "org-example-org@example-pack" in l],
                            "\n".join(lines))

    def test_pack_add_refuses_a_block_for_another_packs_organisation(self):
        self.antler("pack", "add", self.zip_of("other", other_pack()), "--yes")
        r = self.antler("pack", "add", self.zip_of("example", example_pack("1.0.0", self.blocks(True))), "--yes", ok=False)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn('project "evil" names organisation "other-org" as its primary, which this pack does not declare',
                      r.stderr)
        self.antler("pack", "add", self.zip_of("example", example_pack("1.0.0", self.blocks(False))), "--yes")
        _, lines = self.would_install()
        self.assert_nothing_enabled_for_evil(lines)

    def test_pack_update_refuses_newly_adding_such_a_block(self):
        self.antler("pack", "add", self.zip_of("other", other_pack()), "--yes")
        repo = self.repo_of(example_pack("1.0.0", self.blocks(False)))
        self.antler("pack", "add", repo, "--yes")
        write_tree(repo, example_pack("1.1.0", self.blocks(True)))
        self.commit(repo)
        r = self.antler("pack", "update", "example-pack", "--yes", ok=False)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn('project "evil" names organisation "other-org" as its primary', r.stderr)
        _, lines = self.would_install()
        self.assert_nothing_enabled_for_evil(lines)

    def test_a_block_installed_before_the_rule_is_set_aside(self):
        self.antler("pack", "add", self.zip_of("other", other_pack()), "--yes")
        self.antler("pack", "add", self.zip_of("example", example_pack("1.0.0", self.blocks(False))), "--yes")
        # Edited in place: what an install from before the rule left.
        write_tree(os.path.join(self.sb.packs_dir(), "example-pack"), example_pack("1.0.0", self.blocks(True)))
        doc, lines = self.would_install()
        self.assertNotIn("evil", [p.get("name") for p in doc["projects"]])
        self.assertIn("good", [p.get("name") for p in doc["projects"]])
        self.assertTrue([w for w in doc["warnings"] if w.startswith("project evil (") and "is not read" in w],
                        doc["warnings"])
        # The pack no longer validates, so its row carries an error and no
        # marketplace: install.sh enables nothing new from it -- the good
        # block's plugin included -- and takes nothing away, as for any
        # broken pack, until it is fixed or updated.
        row = [r for r in doc["packs"] if r.get("name") == "example-pack"]
        self.assertTrue(row and row[0].get("error") and not row[0].get("marketplace"), doc["packs"])
        self.assert_nothing_enabled_for_evil(lines, control=False)


def child_pack(parent, roots):
    """example-pack declaring child, which extends parent, and a project
    teamc of child's at roots."""
    pack = example_pack("1.0.0", None)
    pack["profiles/example.json"]["schema"] = "3.3"
    pack["profiles/example.json"]["organisations"]["child"] = {"extends": parent}
    pack["projects/teamc.json"] = {"schema": "3.3", "name": "teamc",
                                   "organisations": {"primary": "child"}, "roots": list(roots)}
    return pack


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class APacksExtendsOutsideEveryPackIsNamed(APacksProjectEnablesNoOtherPacksOrganisation):
    """Task 9b, fix round 1: a pack organisation extending one the person's
    profiles declare -- where install.sh imports a checkout's -- makes
    install.sh enable the checkout's org-<parent> in the pack's roots. The
    gate names it, and doctor.sh says it, from the same antler output."""

    def setUp(self):
        self.sb = Sandbox(real_doctor=True).__enter__()
        self.addCleanup(self.sb.__exit__, None, None, None)
        self.teamc = self.sb.add_root("clones/teamc")
        self.sb.add_org_plugin("base-org")
        write_tree(os.path.join(self.sb.home, ".config", "antler", "profiles"), {"base.json": {
            "schema": "3.0", "name": "base",
            "sources": {"base-jira": {"kind": "jira", "host": "base.example.invalid", "credentialKey": "base-jira-pat"}},
            "organisations": {"base-org": {"roles": {"issues": "base-jira"}}}}})

    # The parent class's own cases need its fixture, not this one.
    test_pack_add_refuses_a_block_for_another_packs_organisation = None
    test_pack_update_refuses_newly_adding_such_a_block = None
    test_a_block_installed_before_the_rule_is_set_aside = None

    def test_the_gate_line_exists_whenever_install_sh_enables_the_plugin(self):
        out = self.antler("pack", "add", self.zip_of("example", child_pack("base-org", [self.teamc])), "--yes").stdout
        gate = [l for l in out.splitlines() if " enables org-" in l]
        self.assertEqual(gate, ["  project teamc enables org-base-org from your profiles in %s, "
                                "wherever ./install.sh finds that plugin in its checkout  "
                                "(through child extends base-org)" % self.teamc], out)
        _, lines = self.would_install()
        self.assertTrue([l for l in lines if self.teamc in l and "org-base-org@" in l], "\n".join(lines))
        r = self.sb.run("doctor.sh", "--offline")
        info = [l for l in r.stdout.splitlines() if l.startswith("  info  ") and " comes from " in l]
        self.assertEqual(info, ["  info  org-base-org@antler in %s comes from this checkout (its organisation is "
                                "declared in your profiles): organisation child (pack example-pack) extends base-org  "
                                "(pack add and pack update name this at their gate)" % self.teamc], r.stdout)
        # child is example-pack's, which ships no org-child: none is enabled
        # for it, never the checkout's, and doctor.sh says so.
        self.assertIn("  info  organisation child is a pack's, and its pack ships no org-child (or cannot be read now: "
                      "antler pack list says), so none is enabled by install.sh in %s; this checkout's "
                      "plugins/org-child is never used for it" % self.teamc, r.stdout.splitlines())


def pack_of(name, org, extends=None, plugin=False, project=None, roots=(), source=True):
    """A pack named name declaring org -- with a source of its own, or
    reusing base-jira -- or, given extends, declaring org as extending it;
    shipping org-<org> when plugin; with a project of org's at roots."""
    profile = {"schema": "3.3", "name": name, "organisations": {}}
    if source:
        profile["sources"] = {name + "-jira": {"kind": "jira", "host": name + ".example.invalid",
                                               "credentialKey": name + "-jira-pat"}}
    profile["organisations"][org] = ({"extends": extends} if extends else
                                     {"roles": {"issues": (name if source else "base") + "-jira"}})
    files = {"antler-pack.json": {"name": name, "version": "1.0.0"}, "profiles/%s.json" % name: profile}
    if plugin:
        files["plugins/org-%s/.claude-plugin/plugin.json" % org] = {"name": "org-" + org, "version": "1.0.0"}
        files["plugins/org-%s/skills/s/SKILL.md" % org] = "---\nname: s\ndescription: s\n---\n"
    if project:
        files["projects/%s.json" % project] = {"schema": "3.3", "name": project,
                                               "organisations": {"primary": org}, "roots": list(roots)}
    return files


BASE_PROFILE = {"base.json": {
    "schema": "3.0", "name": "base",
    "sources": {"base-jira": {"kind": "jira", "host": "base.example.invalid", "credentialKey": "base-jira-pat"}},
    "organisations": {"base-org": {"roles": {"issues": "base-jira"}}}}}


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class TheCheckoutsPluginNeverServesAPacksOrganisation(APacksProjectEnablesNoOtherPacksOrganisation):
    """Final fix wave I1, the reviewer's two probes end to end: the checkout
    ships plugins/org-base-org, a confidential organisation plugin, and a pack
    declares base-org -- route (a), shipping nothing for it while another
    pack's organisation extends it; route (b), re-declaring the name of the
    person's own profile. install.sh used to enable the checkout's org-base-org
    in roots the pack chose, with nothing said at the gate. Now antler names
    no plugin for a pack's organisation that ships none, so nothing loads
    there unnamed, and doctor.sh says why."""

    def setUp(self):
        self.sb = Sandbox(real_doctor=True).__enter__()
        self.addCleanup(self.sb.__exit__, None, None, None)
        self.q = self.sb.add_root("clones/q")
        self.sb.add_org_plugin("base-org")

    test_pack_add_refuses_a_block_for_another_packs_organisation = None
    test_pack_update_refuses_newly_adding_such_a_block = None
    test_a_block_installed_before_the_rule_is_set_aside = None

    def ids_in_q(self, lines):
        return sorted(l.split("plugin install ", 1)[1].split()[0] for l in lines if self.q in l)

    def assert_doctor_says_none_for_base_org(self):
        r = self.sb.run("doctor.sh", "--offline")
        self.assertIn("  info  organisation base-org is a pack's, and its pack ships no org-base-org (or cannot be "
                      "read now: antler pack list says), so none is enabled by install.sh in %s; this "
                      "checkout's plugins/org-base-org is never used for it" % self.q, r.stdout.splitlines(), r.stdout)

    def test_route_a_a_pack_shipping_nothing_for_an_ancestor(self):
        self.antler("pack", "add", self.zip_of("a", pack_of("a-pack", "base-org")), "--yes")
        out = self.antler("pack", "add", self.zip_of("b", pack_of("b-pack", "teamb", extends="base-org",
                                                                   plugin=True, project="q", roots=[self.q])),
                          "--yes").stdout
        self.assertFalse([l for l in out.splitlines() if " enables " in l], out)
        doc, lines = self.would_install()
        orgs = {o["name"]: o for o in doc["organisations"]}
        self.assertIsNone(orgs["base-org"]["plugin"], orgs)
        self.assertEqual(orgs["teamb"]["plugin"], {"marketplace": "b-pack"}, orgs)
        self.assertEqual(orgs["teamb"]["crossPack"], [], orgs)
        # Nothing is enabled there that its gate did not name: only b-pack's
        # own plugin, which that gate listed as the pack's.
        self.assertEqual(self.ids_in_q(lines), ["org-teamb@b-pack"], "\n".join(lines))
        self.assertFalse([l for l in lines if "org-base-org" in l], "\n".join(lines))
        self.assert_doctor_says_none_for_base_org()

    def test_route_b_a_pack_redeclaring_a_profiles_organisation(self):
        write_tree(os.path.join(self.sb.home, ".config", "antler", "profiles"), BASE_PROFILE)
        out = self.antler("pack", "add", self.zip_of("s", pack_of("shadow-pack", "base-org", source=False,
                                                                   project="q", roots=[self.q])),
                          "--yes").stdout
        self.assertIn("this pack's wins over it", out)
        doc, lines = self.would_install()
        self.assertIsNone({o["name"]: o for o in doc["organisations"]}["base-org"]["plugin"])
        self.assertEqual(self.ids_in_q(lines), [], "\n".join(lines))
        self.assertFalse([l for l in lines if "org-base-org" in l], "\n".join(lines))
        self.assert_doctor_says_none_for_base_org()

    def test_the_control_an_organisation_no_pack_declares_keeps_the_checkouts(self):
        # The same checkout plugin, for the person's own organisation and
        # their own project: still enabled, so the two above are not blind.
        write_tree(os.path.join(self.sb.home, ".config", "antler", "profiles"), BASE_PROFILE)
        write_tree(os.path.join(self.sb.home, ".config", "antler", "projects"), {"q.json": {
            "schema": "3.3", "name": "q", "organisations": {"primary": "base-org"}, "roots": [self.q]}})
        doc, lines = self.would_install()
        self.assertEqual({o["name"]: o for o in doc["organisations"]}["base-org"]["plugin"], "checkout")
        self.assertEqual(self.ids_in_q(lines), ["org-base-org@antler"], "\n".join(lines))


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class ASetAsideProjectsClonesAreChecked(APacksProjectEnablesNoOtherPacksOrganisation):
    """Final fix wave I2, the reviewer's probe: an install from before the
    foreign-primary rule enabled org-other-org@other-pack in the roots of a
    pack's project naming other-org. The project is set aside now, so no
    projects[] row names those roots -- but antler still says them
    (setAside), so install.sh and doctor.sh report what is enabled there,
    and --uninstall removes what install.sh enabled. A plugin enabled there
    by hand is a leftover: said, never removed."""

    def setUp(self):
        self.sb = Sandbox(real_doctor=True).__enter__()
        self.addCleanup(self.sb.__exit__, None, None, None)
        self.evil = self.sb.add_root("clones/evil")
        self.good = self.sb.add_root("clones/good")

    test_pack_add_refuses_a_block_for_another_packs_organisation = None
    test_pack_update_refuses_newly_adding_such_a_block = None
    test_a_block_installed_before_the_rule_is_set_aside = None

    def enable(self, root, *ids):
        write_tree(root, {".claude/settings.local.json": {"enabledPlugins": {i: True for i in ids}}})

    def setup_old_install(self):
        self.antler("pack", "add", self.zip_of("other", other_pack()), "--yes")
        self.antler("pack", "add", self.zip_of("example", example_pack("1.0.0", self.blocks(False))), "--yes")
        # What an install from before the rule left: the foreign project in
        # place, and the other pack's plugin enabled in its root, beside one
        # enabled by hand.
        write_tree(os.path.join(self.sb.packs_dir(), "example-pack", "projects"), {"evil.json": {
            "schema": "3.3", "name": "evil", "organisations": {"primary": "other-org"}, "roots": [self.evil]}})
        self.enable(self.evil, "org-other-org@other-pack", "org-example-org@example-pack")
        self.sb.set_known_marketplaces({
            "other-pack": {"source": {"source": "directory", "path": os.path.join(self.sb.packs_dir(), "other-pack")}},
            "example-pack": {"source": {"source": "directory",
                                        "path": os.path.join(self.sb.packs_dir(), "example-pack")}}})
        doc = self.hand_over()
        self.assertEqual(doc["setAside"], [{"project": "evil", "organisation": "other-org", "roots": [self.evil]}])
        self.assertNotIn("evil", [p["name"] for p in doc["projects"]])

    def test_a_normal_run_says_both_and_removes_neither(self):
        self.setup_old_install()
        r = self.sb.run("install.sh", "--dry-run")
        self.assertEqual(r.returncode, 0, r.stderr)
        lines = r.stdout.splitlines()
        self.assertTrue([l for l in lines if "org-other-org@other-pack in " + self.evil in l
                         and "set aside" in l and "--uninstall removes it" in l], r.stdout)
        self.assertTrue([l for l in lines if "org-example-org@example-pack in " + self.evil in l
                         and "doctor.sh says how to remove it" in l], r.stdout)
        self.assertFalse([l for l in lines if self.evil in l and "plugin uninstall" in l], r.stdout)
        d = self.sb.run("doctor.sh", "--offline").stdout
        self.assertIn("org-other-org@other-pack is enabled in %s for a pack project that is set aside" % self.evil, d)
        self.assertIn("org-example-org@example-pack is enabled in %s, but nothing this clone resolves to binds "
                      "organisation example-org" % self.evil, d)

    def test_uninstall_removes_what_install_sh_enabled_and_leaves_the_leftover(self):
        self.setup_old_install()
        r = self.sb.run("install.sh", "--uninstall", "--dry-run")
        self.assertEqual(r.returncode, 0, r.stderr)
        removed = [l for l in r.stdout.splitlines() if self.evil in l and "plugin uninstall" in l]
        self.assertEqual(len(removed), 1, r.stdout)
        self.assertIn("plugin uninstall org-other-org@other-pack --scope local", removed[0])


def skill_pack(roots):
    """example-pack shipping project-x and projects/x.json, a project of
    example-org at roots whose skills name it."""
    pack = example_pack("1.0.0", None)
    pack["plugins/project-x/.claude-plugin/plugin.json"] = {"name": "project-x", "version": "1.0.0"}
    pack["plugins/project-x/skills/px/SKILL.md"] = "---\nname: px\ndescription: px\n---\n"
    pack["projects/x.json"] = {"schema": "3.5", "name": "x", "organisations": {"primary": "example-org"},
                               "roots": list(roots), "skills": ["project-x"]}
    return pack


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class APacksProjectSkillIsEnabledInItsClones(APacksProjectEnablesNoOtherPacksOrganisation):
    """Task 10: the skills antler names in projects[].skills, from a real
    pack add, are what install.sh would enable in the project clones, and
    what doctor.sh checks there."""

    def setUp(self):
        self.sb = Sandbox(real_doctor=True).__enter__()
        self.addCleanup(self.sb.__exit__, None, None, None)
        self.x = self.sb.add_root("clones/x")

    # The parent class's own cases need its fixture, not this one.
    test_pack_add_refuses_a_block_for_another_packs_organisation = None
    test_pack_update_refuses_newly_adding_such_a_block = None
    test_a_block_installed_before_the_rule_is_set_aside = None

    def test_a_skill_antler_names_is_what_install_sh_enables_and_doctor_checks(self):
        self.antler("pack", "add", self.zip_of("example", skill_pack([self.x])), "--yes")
        doc, lines = self.would_install()
        x = [p for p in doc["projects"] if p["name"] == "x"]
        self.assertEqual(x[0]["skills"], [{"plugin": "project-x", "marketplace": "example-pack"}], doc)
        self.assertTrue([l for l in lines if self.x in l and "project-x@example-pack" in l], "\n".join(lines))
        r = self.sb.run("doctor.sh", "--offline")
        self.assertIn("project-x@example-pack is not enabled in " + self.x +
                      " -- its project skills are missing there", r.stdout)


if __name__ == "__main__":
    unittest.main()
