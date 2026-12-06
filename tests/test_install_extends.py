"""install.sh enables a parent organisation's plugin in its children's clones.

An organisation that extends another inherits its roles, and its clones load
the parent's skills too: each clone is enabled for org-<org> and then for
every ancestor in `organisations[].lineage`, nearest first, at local scope
only. An antler that emits no lineage enables no ancestor -- fail closed.
"""
import json
import os
import subprocess
import unittest

from _load import ROOT
from installer_sandbox import ORG, ORG_PLUGIN_DIR, SYSTEM_PATH, Sandbox

CHILD = "team"
PARENT_ID = ORG_PLUGIN_DIR + "@antler"
CHILD_ID = "org-" + CHILD + "@antler"


def family(child_lineage=(ORG,), extra=()):
    rows = [{"name": ORG, "extends": "", "lineage": []},
            {"name": CHILD, "extends": ORG, "lineage": list(child_lineage)}]
    return rows + list(extra)


def child_project(trace="none"):
    return [{"name": "t", "organisation": CHILD, "roots": ["~/work/t"], "trace": trace}]


def installs(sb, root=None):
    return [argv for cwd, argv in sb.calls()
            if argv[:2] == ["plugin", "install"] and (root is None or cwd == os.path.realpath(root))]


class InstallEnablesParents(unittest.TestCase):
    def test_a_childs_clone_enables_the_parents_plugin_at_local_scope_only(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations(family())
            sb.set_projects(child_project())
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            got = installs(sb, root)
            self.assertIn(["plugin", "install", CHILD_ID, "--scope", "local"], got)
            self.assertIn(["plugin", "install", PARENT_ID, "--scope", "local"], got)
            # Nearest first: the clone's own organisation, then its parent.
            self.assertLess(got.index(["plugin", "install", CHILD_ID, "--scope", "local"]),
                            got.index(["plugin", "install", PARENT_ID, "--scope", "local"]))
            everything = [argv for _, argv in sb.calls()]
            self.assertFalse([a for a in everything if "--scope" in a
                              and a[a.index("--scope") + 1] == "user" and a[1] != "disable"])
            self.assertFalse([a for a in everything if a[:2] == ["plugin", "install"] and "--scope" not in a])

    def test_a_clone_of_the_parent_and_the_child_enables_the_parent_once(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations(family())
            sb.set_projects(child_project() +
                            [{"name": "a", "organisation": ORG, "roots": ["~/work/t"], "trace": "none"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            got = installs(sb, root)
            self.assertEqual(got.count(["plugin", "install", PARENT_ID, "--scope", "local"]), 1, got)
            self.assertEqual(got.count(["plugin", "install", CHILD_ID, "--scope", "local"]), 1, got)

    def test_an_older_antler_without_lineage_enables_no_parent(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations([{"name": ORG}, {"name": CHILD, "extends": ORG}])
            sb.set_projects(child_project())
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", CHILD_ID, "--scope", "local"]])

    def test_a_chain_that_does_not_resolve_enables_nothing(self):
        # extends set, lineage [] -- the chain does not resolve, so the
        # organisation resolves to nothing: neither a parent's plugin nor its
        # own is enabled in its clones (final review 12). doctor.sh says so.
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations(family(child_lineage=()))
            sb.set_projects(child_project())
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [])

    def test_an_organisation_extending_nothing_still_enables_its_own_plugin(self):
        # The control: lineage [] with no extends is an organisation that
        # resolves and simply has no parent.
        with Sandbox() as sb:
            root = sb.add_root("work/t")
            sb.set_organisations(family())
            sb.set_projects([{"name": "a", "organisation": ORG, "roots": ["~/work/t"], "trace": "none"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", PARENT_ID, "--scope", "local"]])

    def test_a_lineage_that_is_not_a_list_enables_no_parent(self):
        # A string would be walked a character at a time, naming org-a, org-c...
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            sb.add_org_plugin("a")
            root = sb.add_root("work/t")
            sb.set_organisations([{"name": ORG, "lineage": []},
                                  {"name": CHILD, "extends": ORG, "lineage": ORG},
                                  {"name": ["x"], "lineage": [ORG]}])
            sb.set_projects(child_project())
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", CHILD_ID, "--scope", "local"]])

    def test_a_childs_unsafe_root_is_reported_once(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            sb.add_root("work/a\nb")
            sb.set_organisations(family())
            sb.set_projects([{"name": "t", "organisation": CHILD, "roots": ["~/work/a\nb"]}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb), [])
            self.assertEqual(len([l for l in r.stdout.splitlines() if "control character" in l]), 1, r.stdout)

    def test_a_pinned_clone_of_a_child_enables_the_parent(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/pinned")
            sb.set_organisations(family())
            sb.set_markers([{"dir": root, "file": os.path.join(root, ".antler.json"),
                             "for": "org:" + CHILD, "project": "", "organisation": CHILD,
                             "trace": "none"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", CHILD_ID, "--scope", "local"],
                                                  ["plugin", "install", PARENT_ID, "--scope", "local"]])

    def test_an_ancestor_without_a_plugin_is_skipped_quietly(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations(family(child_lineage=("nobody",),
                                        extra=[{"name": "nobody", "extends": "", "lineage": []}]))
            sb.set_projects(child_project())
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", CHILD_ID, "--scope", "local"]])
            self.assertNotIn("nobody", r.stdout + r.stderr)

    def test_a_parent_enabled_at_user_scope_is_disabled(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            sb.add_root("work/t")
            sb.set_organisations(family())
            sb.set_projects(child_project())
            os.makedirs(os.path.dirname(sb.settings), exist_ok=True)
            with open(sb.settings, "w") as f:
                json.dump({"enabledPlugins": {PARENT_ID: True}}, f)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertIn(["plugin", "disable", PARENT_ID, "--scope", "user"],
                          [argv for _, argv in sb.calls()])

    def test_uninstall_removes_the_parents_plugin_from_the_childs_clone(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            sb.set_organisations(family())
            sb.set_projects(child_project())
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            calls = sb.calls()
            for pid in (CHILD_ID, PARENT_ID):
                self.assertIn((os.path.realpath(root), ["plugin", "uninstall", pid, "--scope", "local"]), calls)


BUILT_ANTLER = os.path.join(ROOT, "bin", "antler")


@unittest.skipUnless(os.access(BUILT_ANTLER, os.X_OK),
                     "bin/antler is not built (./dev/build-go.sh); the join needs the real binary")
class TheRealLineageReachesInstall(unittest.TestCase):
    """The two halves joined by real output rather than by a field name: the
    built antler reads a parent and a child profile from the sandbox's config
    home, its own `context --list --json` is what the stub hands install.sh,
    and the child's clone ends up with the parent's plugin at local scope."""

    def antler_context(self, sb):
        cfg = os.path.join(sb.home, ".config", "antler")
        profiles = os.path.join(cfg, "profiles")
        projects = os.path.join(cfg, "projects")
        os.makedirs(profiles)
        os.makedirs(projects)
        docs = {
            os.path.join(profiles, ORG + ".json"): {
                "schema": "3.2", "name": ORG,
                "sources": {ORG + "-jira": {"kind": "jira", "host": "jira." + ORG + ".invalid",
                                            "credentialKey": ORG + "-jira-pat"}},
                "organisations": {ORG: {"roles": {"issues": ORG + "-jira"}}}},
            os.path.join(profiles, CHILD + ".json"): {
                "schema": "3.2", "name": CHILD,
                "organisations": {CHILD: {"extends": ORG}}},
            os.path.join(projects, "t.json"): {
                "schema": "3.1", "name": "t", "organisations": {"primary": CHILD},
                "roots": ["~/work/t"]},
        }
        for path, doc in docs.items():
            with open(path, "w") as f:
                json.dump(doc, f)
        env = {
            "HOME": sb.home, "PATH": SYSTEM_PATH,
            "XDG_CONFIG_HOME": os.path.join(sb.home, ".config"),
            "ANTLER_CONFIG": os.path.join(sb.tmp, "absent.json"),
            "ANTLER_STATE": os.path.join(sb.tmp, "seen.json"),
            "ANTLER_CACHE": os.path.join(sb.tmp, "cache"),
            "ANTLER_PROFILE_PATH": "", "ANTLER_PROJECT": "",
        }
        r = subprocess.run([BUILT_ANTLER, "context", "--list", "--json"], cwd=sb.tmp, env=env,
                           capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr)
        return json.loads(r.stdout)

    def test_the_built_antlers_lineage_enables_the_parent_in_the_childs_clone(self):
        with Sandbox() as sb:
            sb.add_org_plugin(CHILD)
            root = sb.add_root("work/t")
            doc = self.antler_context(sb)
            child = [o for o in doc["organisations"] if o.get("name") == CHILD]
            self.assertEqual([o.get("lineage") for o in child], [[ORG]], doc["organisations"])
            # Exactly what the binary said, handed to install.sh unedited.
            sb.set_organisations(doc["organisations"])
            sb.set_projects(doc["projects"])
            sb.set_markers(doc["markers"])
            sb.set_warnings(doc["warnings"])
            sb.set_packs(doc["packs"])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), [["plugin", "install", CHILD_ID, "--scope", "local"],
                                                  ["plugin", "install", PARENT_ID, "--scope", "local"]])
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]
                              and a[a.index("--scope") + 1] != "local"])


if __name__ == "__main__":
    unittest.main()
