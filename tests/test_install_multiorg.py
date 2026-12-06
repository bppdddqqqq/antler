"""install.sh and doctor.sh enable every organisation a project binds (Phase 5).

A project binding several organisations loads all their plugins (spec, Skills
per tier): each of its clones is enabled for org-<primary>, then for each
organisation in `projects[].also`, each followed by its own ancestors, under
the project's one (strictest) trace -- at local scope only. An antler that
emits no `also` enables the primary only, which fails closed. An `also`
organisation that does not resolve is never enabled, and both scripts say so
by name rather than skipping it silently.
"""
import os
import unittest

from installer_sandbox import Sandbox

PRIMARY, ALSO, PARENT = "inhouse", "public", "company"


def pid(org):
    return "org-%s@antler" % org


def organisations(extra=()):
    # public extends company, so its ancestor follows it.
    return [{"name": PRIMARY, "roles": {"issues": "inhouse-jira"}, "extends": "", "lineage": []},
            {"name": ALSO, "roles": {"code": "public-github"}, "extends": PARENT, "lineage": [PARENT]},
            {"name": PARENT, "roles": {"issues": "company-jira"}, "extends": "", "lineage": []}] + list(extra)


def mainline(also=(ALSO,), roots=("~/work/mainline",), trace="tracked", also_enabled=None):
    # alsoEnabled is antler's answer to which of also may load: all of it
    # for the person's own project, which this is unless also_enabled says
    # otherwise. Both are absent for an antler older than also.
    p = {"name": "mainline", "organisation": PRIMARY, "roots": list(roots), "trace": trace}
    if also is not None:
        p["also"] = also if isinstance(also, str) else list(also)
        p["alsoEnabled"] = p["also"] if also_enabled is None else list(also_enabled)
    return [p]


def setup(sb, also=(ALSO,), extra=(), roots=("~/work/mainline",), also_enabled=None):
    for org in (PRIMARY, ALSO, PARENT):
        sb.add_org_plugin(org)
    root = sb.add_root("work/mainline")
    sb.set_organisations(organisations(extra))
    sb.set_projects(mainline(also=also, roots=roots, also_enabled=also_enabled))
    return root


def installs(sb, root):
    return [argv for cwd, argv in sb.calls()
            if argv[:2] == ["plugin", "install"] and cwd == os.path.realpath(root)]


def enabled(*orgs):
    return [["plugin", "install", pid(o), "--scope", "local"] for o in orgs]


class InstallEnablesEveryBoundOrganisation(unittest.TestCase):
    def test_every_bound_organisation_is_enabled_in_a_projects_clones(self):
        with Sandbox() as sb:
            root = setup(sb)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            # The primary, then the also organisation, then its ancestor.
            self.assertEqual(installs(sb, root), enabled(PRIMARY, ALSO, PARENT))
            self.assertFalse([a for _, a in sb.calls() if a[:2] == ["plugin", "install"]
                              and a[a.index("--scope") + 1] != "local"])

    def test_an_older_antler_without_also_enables_the_primary_only(self):
        with Sandbox() as sb:
            root = setup(sb, also=None)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))

    def test_a_pack_shipped_project_enables_only_its_primarys_plugin(self):
        # Fix round 2: a project a pack ships binds another pack's
        # organisation for reads, and antler leaves it out of alsoEnabled --
        # so neither it nor its ancestor is enabled, though also names it.
        with Sandbox() as sb:
            root = setup(sb, also_enabled=[])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))

    def test_an_antler_with_also_but_no_also_enabled_enables_the_primary_only(self):
        with Sandbox() as sb:
            root = setup(sb)
            projects = mainline()
            del projects[0]["alsoEnabled"]
            sb.set_projects(projects)
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))

    def test_a_marker_resolving_to_the_project_enables_its_also_organisations_too(self):
        with Sandbox() as sb:
            setup(sb, roots=())
            pinned = sb.add_root("work/pinned")
            sb.set_markers([{"dir": pinned, "file": os.path.join(pinned, ".antler.json"),
                             "for": "project:mainline", "project": "mainline",
                             "organisation": PRIMARY, "trace": "tracked"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, pinned), enabled(PRIMARY, ALSO, PARENT))

    def test_a_malformed_also_is_ignored(self):
        # A string would be walked a character at a time, naming org-p, org-u...
        with Sandbox() as sb:
            for c in "public":
                sb.add_org_plugin(c)
            root = setup(sb, also="public")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))

    def test_a_non_name_inside_also_is_skipped(self):
        with Sandbox() as sb:
            root = setup(sb, also=[["public"], "", 7, ALSO])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY, ALSO, PARENT))

    def test_an_also_organisation_nothing_declares_is_not_enabled_and_is_said(self):
        with Sandbox() as sb:
            sb.add_org_plugin("ghost")
            root = setup(sb, also=["ghost"])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))
            said = [l for l in r.stdout.splitlines() if "org-ghost" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("skipped", said[0])
            self.assertIn('organisation ghost', said[0])
            self.assertIn("no installed profile declares", said[0])

    def test_an_also_organisation_declaring_nothing_is_not_enabled(self):
        # A row with no roles and no extends is an overlay: it declares nothing.
        with Sandbox() as sb:
            sb.add_org_plugin("ghost")
            root = setup(sb, also=["ghost"],
                         extra=[{"name": "ghost", "roles": {}, "extends": "", "lineage": []}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))
            self.assertIn("no installed profile declares", r.stdout)

    def test_an_also_organisation_that_does_not_resolve_is_not_enabled_and_is_said(self):
        with Sandbox() as sb:
            sb.add_org_plugin("broken")
            root = setup(sb, also=["broken"],
                         extra=[{"name": "broken", "roles": {}, "extends": "nowhere", "lineage": []}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY))
            said = [l for l in r.stdout.splitlines() if "org-broken" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("does not resolve", said[0])

    def test_whether_an_organisation_resolves_is_read_from_antler(self):
        # resolvable is the catalog's own answer. A row whose extends and
        # lineage look whole but which antler says does not resolve is not
        # enabled; one antler says resolves is, whatever its shape suggests.
        with Sandbox() as sb:
            for org in ("odd", "fine"):
                sb.add_org_plugin(org)
            root = setup(sb, also=[ALSO, "odd", "fine"], extra=[
                {"name": "odd", "roles": {"issues": "x"}, "extends": "", "lineage": [], "resolvable": False},
                {"name": "fine", "roles": {}, "extends": "gone", "lineage": [], "resolvable": True}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY, ALSO, PARENT, "fine"))
            said = [l for l in r.stdout.splitlines() if "org-odd" in l]
            self.assertEqual(len(said), 1, r.stdout)
            self.assertIn("does not resolve", said[0])

    def test_an_undeclared_primary_is_not_said_to_be_bound_by_its_project(self):
        # ghost is one project's also and another's primary: the line for
        # either clone names what is wrong -- nothing declares it -- without
        # saying how the project binds it.
        with Sandbox() as sb:
            sb.add_org_plugin("ghost")
            root = setup(sb, also=["ghost"])
            other = sb.add_root("work/other")
            sb.set_projects(mainline(also=["ghost"]) +
                            [{"name": "other", "organisation": "ghost", "roots": ["~/work/other"], "trace": "tracked"}])
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            said = [l for l in r.stdout.splitlines() if "org-ghost" in l]
            self.assertEqual(len(said), 2, r.stdout)
            for line in said:
                self.assertIn("(no installed profile declares organisation ghost)", line)
                self.assertNotIn("binds", line)
            self.assertTrue(any(other in l for l in said), r.stdout)

    def test_an_also_organisation_committed_under_tracked_counts_as_enabled(self):
        # The project's trace covers every organisation it binds: under
        # tracked the repository may carry org-public for everyone.
        with Sandbox() as sb:
            root = setup(sb)
            os.makedirs(os.path.join(root, ".claude"))
            with open(os.path.join(root, ".claude", "settings.json"), "w") as f:
                f.write('{"enabledPlugins": {"%s": true}}' % pid(ALSO))
            sb.commit(root, ".claude/settings.json")
            r = sb.run("install.sh")
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(installs(sb, root), enabled(PRIMARY, PARENT))
            self.assertIn(pid(ALSO) + " in " + root + "  (committed", r.stdout)

    def test_uninstall_removes_every_bound_organisations_plugin(self):
        with Sandbox() as sb:
            root = setup(sb)
            sb.run("install.sh")
            r = sb.run("install.sh", "--uninstall")
            self.assertEqual(r.returncode, 0, r.stderr)
            calls = sb.calls()
            for org in (PRIMARY, ALSO, PARENT):
                self.assertIn((os.path.realpath(root), ["plugin", "uninstall", pid(org), "--scope", "local"]), calls)


def section(out):
    lines = out.splitlines()
    start = lines.index("Organisation skills")
    rest = lines[start + 1:]
    end = next((i for i, l in enumerate(rest) if l and not l.startswith(" ")), len(rest))
    return "\n".join(rest[:end])


def missing_in(org, root):
    return pid(org) + " is not enabled in " + root


class DoctorChecksEveryBoundOrganisation(unittest.TestCase):
    def doctor(self, sb):
        return section(sb.run("doctor.sh", "--offline").stdout)

    def test_every_bound_organisation_is_enabled_in_a_projects_clones(self):
        with Sandbox(real_doctor=True) as sb:
            root = setup(sb)
            out = self.doctor(sb)
            for org in (PRIMARY, ALSO, PARENT):
                self.assertIn(missing_in(org, root), out)
            self.assertNotIn("FAIL", out)

    def test_a_pack_shipped_project_checks_only_its_primarys_plugin(self):
        with Sandbox(real_doctor=True) as sb:
            root = setup(sb, also_enabled=[])
            out = self.doctor(sb)
            self.assertIn(missing_in(PRIMARY, root), out)
            self.assertNotIn(pid(ALSO), out)
            self.assertNotIn(pid(PARENT), out)

    def test_an_older_antler_without_also_enables_the_primary_only(self):
        with Sandbox(real_doctor=True) as sb:
            root = setup(sb, also=None)
            out = self.doctor(sb)
            self.assertIn(missing_in(PRIMARY, root), out)
            self.assertNotIn(pid(ALSO), out)
            self.assertNotIn(pid(PARENT), out)

    def test_a_marker_resolving_to_the_project_enables_its_also_organisations_too(self):
        with Sandbox(real_doctor=True) as sb:
            setup(sb, roots=())
            pinned = sb.add_root("work/pinned")
            sb.set_markers([{"dir": pinned, "file": os.path.join(pinned, ".antler.json"),
                             "for": "project:mainline", "project": "mainline",
                             "organisation": PRIMARY, "trace": "tracked"}])
            out = self.doctor(sb)
            for org in (PRIMARY, ALSO, PARENT):
                self.assertIn(missing_in(org, pinned), out)

    def test_a_malformed_also_is_ignored(self):
        with Sandbox(real_doctor=True) as sb:
            for c in "public":
                sb.add_org_plugin(c)
            root = setup(sb, also="public")
            out = self.doctor(sb)
            self.assertIn(missing_in(PRIMARY, root), out)
            for c in "public":
                self.assertNotIn(pid(c) + " ", out)

    def test_an_also_organisation_nothing_declares_is_reported_by_name(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("ghost")
            root = setup(sb, also=["ghost"])
            out = self.doctor(sb)
            self.assertNotIn(missing_in("ghost", root), out)
            self.assertIn("organisation ghost", out)
            self.assertIn("no installed profile declares organisation ghost, so org-ghost is not enabled in " + root, out)
            self.assertNotIn("FAIL", out)

    def test_whether_an_organisation_resolves_is_read_from_antler(self):
        with Sandbox(real_doctor=True) as sb:
            sb.add_org_plugin("odd")
            root = setup(sb, also=[ALSO, "odd"], extra=[
                {"name": "odd", "roles": {"issues": "x"}, "extends": "", "lineage": [], "resolvable": False}])
            out = self.doctor(sb)
            self.assertIn("organisation odd does not resolve, so org-odd is not enabled in " + root, out)

    def test_an_also_organisation_that_does_not_resolve_is_reported_by_name(self):
        with Sandbox(real_doctor=True) as sb:
            root = setup(sb, also=["broken"],
                         extra=[{"name": "broken", "roles": {}, "extends": "nowhere", "lineage": []}])
            out = self.doctor(sb)
            self.assertIn("organisation broken does not resolve, so org-broken is not enabled in " + root, out)


if __name__ == "__main__":
    unittest.main()
